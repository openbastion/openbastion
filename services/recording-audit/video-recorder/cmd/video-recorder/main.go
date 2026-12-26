package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/openbastion/openbastion/pkg/buildinfo"
	"github.com/openbastion/openbastion/pkg/command"
	"github.com/openbastion/openbastion/pkg/dbpool"
	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/pkg/transit"
	"github.com/openbastion/openbastion/services/recording-audit/video-recorder/internal/application"
	"github.com/openbastion/openbastion/services/recording-audit/video-recorder/internal/domain"
	"github.com/openbastion/openbastion/services/recording-audit/video-recorder/internal/infrastructure"
	"github.com/openbastion/openbastion/services/recording-audit/video-recorder/internal/interfaces"
	"github.com/spf13/cobra"
)

func runService() {
	log.Printf("video-recorder %s", buildinfo.String())
	runtime, err := mtls.Setup(mtls.VideoRecorder)
	if err != nil {
		log.Fatalf("%v", err)
	}

	httpPort := boundedIntEnv("PORT", 8088, 1, 65535)
	grpcPort := boundedIntEnv("GRPC_PORT", 8089, 1, 65535)
	listen, err := runtime.ListenFromEnv(strconv.Itoa(httpPort))
	if err != nil {
		log.Fatalf("%v", err)
	}
	grpcListen, err := runtime.GRPCListenFromEnv(strconv.Itoa(grpcPort))
	if err != nil {
		log.Fatalf("%v", err)
	}
	if listen.String() == grpcListen.String() {
		log.Fatalf("video-recorder: HTTP and gRPC would both listen on %s: PORT and GRPC_PORT, or INTERNAL_LISTEN and GRPC_LISTEN, must be different", listen)
	}
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		log.Fatal("video-recorder: DATABASE_URL is required; refusing to start without durable metadata")
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	poolConfig, err := dbpool.ParseEnv(os.LookupEnv)
	if err != nil {
		log.Fatalf("video-recorder: database pool configuration: %v", err)
	}
	dbCtx, cancelDB := context.WithTimeout(ctx, 10*time.Second)
	db, err := infrastructure.OpenPostgresWithPoolConfig(dbCtx, dsn, poolConfig)
	cancelDB()
	if err != nil {
		log.Fatalf("video-recorder: postgres: %v", err)
	}
	defer db.Close()
	log.Printf("video-recorder: using PostgreSQL at %s", redactDSN(dsn))

	trustDomain := mtls.DefaultTrustDomain
	if runtime.Credentials() != nil {
		trustDomain = runtime.Credentials().TrustDomain()
	}
	objects, err := infrastructure.NewS3ObjectStore(
		os.Getenv("S3_ENDPOINT"), os.Getenv("S3_BUCKET"), os.Getenv("S3_ACCESS_KEY"),
		os.Getenv("S3_SECRET_KEY"), os.Getenv("S3_CA_FILE"), os.Getenv("S3_TLS_SERVICE"),
		trustDomain, runtime.Credentials(), strictBoolEnv("S3_ALLOW_HTTP", false),
	)
	if err != nil {
		log.Fatalf("video-recorder: object store configuration: %v", err)
	}
	retentionDays, err := strconv.ParseUint(envOr("S3_RETENTION_DAYS", "365"), 10, 16)
	if err != nil || retentionDays == 0 || retentionDays > 36500 {
		log.Fatal("video-recorder: S3_RETENTION_DAYS must be between 1 and 36500")
	}
	if err := objects.RequireDefaultRetention(uint(retentionDays)); err != nil {
		log.Fatalf("video-recorder: object retention configuration: %v", err)
	}
	if strictBoolEnv("S3_CREATE_BUCKET", false) {
		createCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		err := objects.EnsureBucket(createCtx)
		cancel()
		if err != nil {
			log.Fatalf("video-recorder: creating S3 bucket: %v", err)
		}
		log.Printf("video-recorder: created or confirmed the configured S3 bucket")
	}

	keys := recordingKeyWrapper(ctx)
	authzURL := envOr("AUTHORIZATION_URL", runtime.DefaultAddress(mtls.Authorization, "127.0.0.1:8083"))
	auditURL := envOr("AUDIT_URL", runtime.DefaultAddress(mtls.AuditService, "127.0.0.1:8082"))
	authorization, err := serviceUpstream(runtime, mtls.Authorization, authzURL)
	if err != nil {
		log.Fatalf("video-recorder: authorization client: %v", err)
	}
	audit, err := serviceUpstream(runtime, mtls.AuditService, auditURL)
	if err != nil {
		log.Fatalf("video-recorder: audit client: %v", err)
	}

	svc := application.NewRecorderService(
		infrastructure.NewPostgresStore(db), objects, keys,
		&infrastructure.AuthorizationHTTPClient{BaseURL: authorization.BaseURL, Client: authorization.Client},
		&infrastructure.AuditHTTPClient{BaseURL: audit.BaseURL, Client: audit.Client},
	).WithReadRefusalAudit(
		boundedIntEnv("RECORDING_READ_AUDIT_BURST", application.DefaultReadAuditBurst, 1, application.MaxReadAuditBurst),
		boundedIntEnv("RECORDING_READ_AUDIT_RATE_PER_MINUTE", application.DefaultReadAuditRatePerMinute, 1, application.MaxReadAuditRatePerMinute),
	)
	go videoCheckpointEvery(ctx, svc, time.Second)
	log.Printf("video-recorder: external video manifest checkpoints are mandatory; durable outbox dispatcher active")
	intentGrace := boundedDurationEnv("RECORDING_INTENT_GRACE", 10*time.Minute, time.Minute, 24*time.Hour)
	go videoIntentRecoveryEvery(ctx, svc, 5*time.Second, intentGrace)
	log.Printf("video-recorder: durable S3 write-intent recovery active (grace=%s)", intentGrace)
	readyCtx, cancelReady := context.WithTimeout(ctx, 15*time.Second)
	err = svc.Ready(readyCtx)
	cancelReady()
	if err != nil {
		log.Fatalf("video-recorder: dependencies are not ready: %v", err)
	}

	httpApplication := interfaces.NewHTTPServer(svc)
	httpApplication.WithMetrics(dbpool.MetricsHandler("video-recorder", db, poolConfig))
	httpRoutes := httpApplication.Routes()
	log.Printf("video-recorder: PostgreSQL pool max_open=%d max_idle=%d", poolConfig.MaxOpenConns, poolConfig.MaxIdleConns)
	httpServer := runtime.Server("", httpRoutes, interfaces.HTTPCallerRules())
	grpcServer := interfaces.NewGRPCServer(svc, runtime)
	log.Printf("video-recorder: HTTP health on %s; gRPC on %s", listen, grpcListen)
	log.Printf("  -> authorization: %s", authzURL)
	log.Printf("  -> audit: %s (every read, a run of segments, is audited before decryption)", auditURL)
	log.Printf("  -> S3 endpoint: %s; bucket: %q", safeEndpoint(os.Getenv("S3_ENDPOINT")), os.Getenv("S3_BUCKET"))
	if err := serve(ctx, runtime, httpServer, grpcServer, listen, grpcListen); err != nil {
		log.Fatal(err)
	}
}

func serve(ctx context.Context, runtime *mtls.Runtime, httpServer *http.Server, grpcServer interface {
	Serve(net.Listener) error
	Stop()
}, listen, grpcListen mtls.Listen) error {
	httpListeners, err := listen.Open()
	if err != nil {
		return fmt.Errorf("listening for HTTP health: %w", err)
	}
	defer closeAll(httpListeners)
	grpcListeners, err := grpcListen.Open()
	if err != nil {
		return fmt.Errorf("listening for gRPC: %w", err)
	}
	defer closeAll(grpcListeners)

	serveErrors := make(chan error, 1+len(grpcListeners))
	go func() { serveErrors <- runtime.Serve(httpServer, httpListeners) }()
	for _, l := range grpcListeners {
		go func(l net.Listener) { serveErrors <- grpcServer.Serve(l) }(l)
	}

	var serveErr error
	select {
	case <-ctx.Done():
	case serveErr = <-serveErrors:
		if errors.Is(serveErr, http.ErrServerClosed) || serveErr == nil {
			serveErr = errors.New("listener stopped unexpectedly")
		}
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := httpServer.Shutdown(shutdownCtx); err != nil {
		log.Printf("video-recorder: HTTP shutdown: %v", err)
	}
	grpcServer.Stop()
	return serveErr
}

func closeAll(listeners []net.Listener) {
	for _, l := range listeners {
		_ = l.Close()
	}
}

func recordingKeyWrapper(ctx context.Context) domain.KeyWrapper {
	client, configured, err := transit.FromEnv(os.Getenv)
	if err != nil {
		log.Fatalf("video-recorder: Transit configuration: %v — refusing to start", err)
	}
	if configured {
		probeCtx, cancel := context.WithTimeout(ctx, 2*transit.Timeout)
		err := client.Probe(probeCtx)
		cancel()
		if err != nil {
			log.Fatalf("video-recorder: Transit cannot wrap and unwrap with %s: %v — refusing to start", client.KeyID(), err)
		}
		go client.KeepAlive(ctx, func(format string, args ...any) { log.Printf("video-recorder: "+format, args...) })
		reload := boundedIntEnv("TRANSIT_TOKEN_RELOAD_SECONDS", int(transit.DefaultTokenReload/time.Second), 1, 3600)
		go client.WatchTokenFile(ctx, time.Duration(reload)*time.Second, func(format string, args ...any) { log.Printf("video-recorder: "+format, args...) })
		log.Printf("video-recorder: data keys are wrapped by %s at %s (Transit; token is not logged)", client.KeyID(), client.Where())
		return infrastructure.NewTransitKEK(client)
	}
	key, err := infrastructure.NewLocalKEKFromHexKey(os.Getenv("VIDEO_RECORDER_KMS_KEY_HEX"))
	if err != nil {
		log.Fatalf("video-recorder: durable recordings require Transit or VIDEO_RECORDER_KMS_KEY_HEX — refusing to start: %v", err)
	}
	log.Printf("video-recorder: data keys are wrapped by %s (local KEK; use Transit outside development)", key.KeyID())
	return key
}

func serviceUpstream(runtime *mtls.Runtime, service, address string) (mtls.Upstream, error) {
	upstream, err := runtime.Upstream(service, address)
	if err != nil {
		return mtls.Upstream{}, err
	}
	client := *upstream.Client
	client.Timeout = 5 * time.Second
	upstream.Client = &client
	return upstream, nil
}

func boundedIntEnv(name string, fallback, min, max int) int {
	value := os.Getenv(name)
	if value == "" {
		return fallback
	}
	number, err := strconv.Atoi(value)
	if err != nil || number < min || number > max {
		log.Fatalf("video-recorder: %s must be between %d and %d, got %q", name, min, max, value)
	}
	return number
}

func strictBoolEnv(name string, fallback bool) bool {
	value := os.Getenv(name)
	if value == "" {
		return fallback
	}
	switch value {
	case "true":
		return true
	case "false":
		return false
	default:
		log.Fatalf("video-recorder: %s must be true or false, got %q", name, value)
		return false
	}
}

func envOr(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}

func redactDSN(dsn string) string {
	at := strings.LastIndexByte(dsn, '@')
	if at < 0 {
		return dsn
	}
	return "***@" + dsn[at+1:]
}

func safeEndpoint(endpoint string) string {
	u, err := url.Parse(endpoint)
	if err != nil || u.Host == "" {
		return "<invalid>"
	}
	return u.Scheme + "://" + u.Host
}

// main dispatches version before entering the recorder lifecycle.
func main() {
	root := command.NewServiceCommand("video-recorder", runService)
	// The healthcheck of the distroless image (deploy/docker-compose): the running service, asked
	// under its own identity.
	root.AddCommand(command.NewProbeCommand(func(ctx context.Context, port int, path string) error {
		return mtls.ProbeSelf(ctx, mtls.VideoRecorder, port, path)
	}))
	root.AddCommand(newOrphanInventoryCommand())
	root.AddCommand(newValidateRestoreCommand())
	if err := root.Execute(); err != nil {
		log.Fatalf("video-recorder: %v", err)
	}
}

func newOrphanInventoryCommand() *cobra.Command {
	var grace time.Duration
	var maxVersions int
	cmd := &cobra.Command{
		Use:   "inventory-orphans",
		Short: "Inventorie en lecture seule les versions S3 sans référence PostgreSQL",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if grace < application.MinOrphanGracePeriod {
				return fmt.Errorf("--grace-period must be at least %s", application.MinOrphanGracePeriod)
			}
			if maxVersions < 1 || maxVersions > application.MaxInventoryVersions {
				return fmt.Errorf("--max-versions must be between 1 and %d", application.MaxInventoryVersions)
			}
			return runOrphanInventory(cmd.Context(), cmd.OutOrStdout(), grace, maxVersions)
		},
	}
	cmd.Flags().DurationVar(&grace, "grace-period", 24*time.Hour, "Âge minimal avant de classer une version comme candidate à une revue")
	cmd.Flags().IntVar(&maxVersions, "max-versions", 100000, "Nombre maximal de versions S3 ; un inventaire tronqué échoue")
	return cmd
}

// runOrphanInventory opens only the read dependencies and emits a complete JSON report.
// It intentionally has no delete, retention-bypass, or write path.
func runOrphanInventory(parent context.Context, output interface{ Write([]byte) (int, error) }, grace time.Duration, maxVersions int) error {
	ctx, cancel := context.WithTimeout(parent, 30*time.Minute)
	defer cancel()
	runtime, err := mtls.Setup(mtls.VideoRecorder)
	if err != nil {
		return fmt.Errorf("initializing Video Recorder identity: %w", err)
	}
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		return errors.New("DATABASE_URL is required for orphan inventory")
	}
	poolConfig, err := dbpool.ParseEnv(os.LookupEnv)
	if err != nil {
		return fmt.Errorf("database pool configuration: %w", err)
	}
	db, err := infrastructure.OpenPostgresWithPoolConfig(ctx, dsn, poolConfig)
	if err != nil {
		return fmt.Errorf("opening PostgreSQL for orphan inventory: %w", err)
	}
	defer db.Close()
	trustDomain := mtls.DefaultTrustDomain
	if runtime.Credentials() != nil {
		trustDomain = runtime.Credentials().TrustDomain()
	}
	objects, err := infrastructure.NewS3ObjectStore(
		os.Getenv("S3_ENDPOINT"), os.Getenv("S3_BUCKET"), os.Getenv("S3_ACCESS_KEY"),
		os.Getenv("S3_SECRET_KEY"), os.Getenv("S3_CA_FILE"), os.Getenv("S3_TLS_SERVICE"),
		trustDomain, runtime.Credentials(), strictBoolEnv("S3_ALLOW_HTTP", false),
	)
	if err != nil {
		return fmt.Errorf("configuring S3 inventory: %w", err)
	}
	retentionDays, err := strconv.ParseUint(envOr("S3_RETENTION_DAYS", "365"), 10, 16)
	if err != nil || retentionDays == 0 || retentionDays > 36500 {
		return errors.New("S3_RETENTION_DAYS must be between 1 and 36500")
	}
	if err := objects.RequireDefaultRetention(uint(retentionDays)); err != nil {
		return err
	}
	readyCtx, readyCancel := context.WithTimeout(ctx, 15*time.Second)
	err = objects.Ready(readyCtx)
	readyCancel()
	if err != nil {
		return fmt.Errorf("S3 WORM readiness check: %w", err)
	}
	report, err := application.InventoryOrphanVersions(ctx, objects, infrastructure.NewPostgresStore(db), time.Now().UTC(), grace, maxVersions)
	if err != nil {
		return fmt.Errorf("orphan inventory failed; no complete report produced: %w", err)
	}
	encoder := json.NewEncoder(output)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(report); err != nil {
		return fmt.Errorf("encoding orphan inventory report: %w", err)
	}
	return nil
}

func boundedDurationEnv(name string, fallback, min, max time.Duration) time.Duration {
	value := os.Getenv(name)
	if value == "" {
		return fallback
	}
	parsed, err := time.ParseDuration(value)
	if err != nil || parsed < min || parsed > max {
		log.Fatalf("video-recorder: %s must be between %s and %s, got %q", name, min, max, value)
	}
	return parsed
}

func videoIntentRecoveryEvery(ctx context.Context, service *application.RecorderService, interval, grace time.Duration) {
	run := func() {
		workCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		recoveryErr := service.RecoverPendingSegmentWriteIntents(workCtx, 32, grace)
		auditErr := service.FlushSegmentIntentAuditEvents(workCtx, 64)
		cancel()
		if recoveryErr != nil {
			log.Printf("video-recorder: segment write-intent recovery: %v", recoveryErr)
		}
		if auditErr != nil {
			log.Printf("video-recorder: segment write-intent audit outbox: %v", auditErr)
		}
	}
	run()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			run()
		}
	}
}

func videoCheckpointEvery(ctx context.Context, svc *application.RecorderService, every time.Duration) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		flushCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		err := svc.FlushPendingManifestCheckpoints(flushCtx, 100)
		cancel()
		if err != nil {
			log.Printf("video-recorder: pending manifest checkpoints remain unconfirmed: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
