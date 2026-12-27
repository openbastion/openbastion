// Command database-proxy opens the databases of the workbench: it alone speaks to the target, and
// records each statement before it runs it (ADR-0237).
package main

import (
	"context"
	"crypto/x509"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/openbastion/openbastion/pkg/buildinfo"
	"github.com/openbastion/openbastion/pkg/command"
	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/pkg/processsecurity"
	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/pkg/targetdial"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/application"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/domain"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/engine"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/infrastructure"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/interfaces"
)

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

// boundedInt reads an integer: absent is the default, anything else out of its bounds stops the
// service rather than run it with a value nobody chose.
func boundedInt(name string, fallback, low, high int) int {
	value := os.Getenv(name)
	if value == "" {
		return fallback
	}
	n, err := strconv.Atoi(value)
	if err != nil || n < low || n > high {
		log.Fatalf("database-proxy: %s must be between %d and %d, got %q", name, low, high, value)
	}
	return n
}

// enginesFrom reads DATABASE_ENGINES: the protocols this instance serves, separated by commas. Empty,
// it serves none.
func enginesFrom(value string, known map[string]engine.Engine) (map[string]engine.Engine, error) {
	served := map[string]engine.Engine{}
	if strings.TrimSpace(value) == "" {
		return served, nil
	}
	for name := range strings.SplitSeq(value, ",") {
		name = strings.TrimSpace(name)
		e, ok := known[name]
		if !ok {
			return nil, fmt.Errorf("DATABASE_ENGINES names an unknown engine %q", name)
		}
		served[name] = e
	}
	return served, nil
}

func runService() {
	if err := processsecurity.HardenSecretProcess(); err != nil {
		log.Fatalf("database-proxy: secret-process hardening: %v", err)
	}
	log.Printf("database-proxy %s", buildinfo.String())
	rt, err := mtls.Setup(mtls.DatabaseProxy)
	if err != nil {
		log.Fatal(err)
	}
	listen, err := rt.ListenFromEnv("8092")
	if err != nil {
		log.Fatal(err)
	}
	endpoint := env("DATABASE_PROXY_PUBLIC_ENDPOINT", listen.Endpoint())
	if _, err := mtls.EndpointAddress(endpoint); err != nil {
		log.Fatalf("database-proxy: DATABASE_PROXY_PUBLIC_ENDPOINT must be host:port or unix:///path, not a URL: %v", err)
	}
	upstream := func(variable, fallback, service string) mtls.Upstream {
		u, err := rt.Upstream(service, env(variable, rt.DefaultAddress(service, fallback)))
		if err != nil {
			log.Fatalf("database-proxy: %v", err)
		}
		return u
	}
	vaultService := upstream("VAULT_URL", "127.0.0.1:8081", mtls.PasswordVault)
	auditService := upstream("AUDIT_URL", "127.0.0.1:8082", mtls.AuditService)
	recorderService := upstream("COMMAND_RECORDER_URL", "127.0.0.1:8087", mtls.CommandRecorder)
	vault := &infrastructure.VaultClient{BaseURL: vaultService.BaseURL, Client: vaultService.Client}
	audit := &infrastructure.AuditClient{BaseURL: auditService.BaseURL, Client: auditService.Client}
	recorder := &infrastructure.RecorderClient{BaseURL: recorderService.BaseURL, Client: recorderService.Client}

	targetPolicy, err := targetdial.ParsePolicy(os.Getenv("TARGET_ALLOWED_CIDRS"), os.Getenv("TARGET_DENIED_CIDRS"))
	if err != nil {
		log.Fatalf("database-proxy: %v", err)
	}
	log.Printf("database-proxy: target addresses: exceptions %s (TARGET_ALLOWED_CIDRS), also refused %s (TARGET_DENIED_CIDRS)", targetPolicy.Allowed(), targetPolicy.Denied())

	dial := (&targetdial.Dialer{Policy: targetPolicy, Timeout: time.Minute}).DialContext
	connectTimeout := time.Duration(boundedInt("DATABASE_CONNECT_TIMEOUT_SECONDS", 10, 1, 15)) * time.Second
	postgresql := &engine.PostgreSQL{Dial: dial, Timeout: connectTimeout}
	mysql := &engine.MySQL{Dial: dial, Timeout: connectTimeout}
	redis := &engine.Redis{Dial: dial, Timeout: connectTimeout}
	mongodb := &engine.MongoDB{Dial: dial, Timeout: connectTimeout}
	sqlserver := &engine.SQLServer{Dial: dial, Timeout: connectTimeout}
	engines, err := enginesFrom(os.Getenv("DATABASE_ENGINES"), map[string]engine.Engine{"postgresql": postgresql, "mysql": mysql, "redis": redis, "mongodb": mongodb, "sqlserver": sqlserver})
	if err != nil {
		log.Fatalf("database-proxy: %v", err)
	}
	if len(engines) > 0 {
		roots := targetRoots()
		postgresql.Roots, mysql.Roots, redis.Roots, mongodb.Roots, sqlserver.Roots = roots, roots, roots, roots, roots
	}

	settings := application.DefaultSettings()
	settings.Rows = boundedInt("DATABASE_MAX_ROWS", settings.Rows, 1, 10_000)
	settings.Timeout = time.Duration(boundedInt("DATABASE_STATEMENT_TIMEOUT_SECONDS", 60, 1, 900)) * time.Second
	settings.MaxTimeout = time.Duration(boundedInt("DATABASE_STATEMENT_TIMEOUT_MAX_SECONDS", 900, 1, 900)) * time.Second
	settings.IdleTransaction = time.Duration(boundedInt("DATABASE_IDLE_TRANSACTION_SECONDS", 300, 1, 3600)) * time.Second
	if settings.MaxTimeout < settings.Timeout {
		log.Fatal("database-proxy: DATABASE_STATEMENT_TIMEOUT_MAX_SECONDS is shorter than DATABASE_STATEMENT_TIMEOUT_SECONDS")
	}
	limits := domain.DefaultConnectionLimits()
	limits.MaxTotal = boundedInt("DATABASE_MAX_CONNECTIONS", limits.MaxTotal, 1, domain.MaxConnectionsHardLimit)
	limits.MaxPerTarget = min(boundedInt("DATABASE_MAX_CONNECTIONS_PER_TARGET", limits.MaxPerTarget, 1, domain.MaxConnectionsPerTargetHardLimit), limits.MaxTotal)
	limits.MaxPerActor = min(boundedInt("DATABASE_MAX_CONNECTIONS_PER_USER", limits.MaxPerActor, 1, domain.MaxConnectionsPerActorHardLimit), limits.MaxTotal)
	limiter, err := domain.NewConnectionLimiter(limits)
	if err != nil {
		log.Fatalf("database-proxy: %v", err)
	}
	pending, err := domain.NewTicketStore(1024, nil)
	if err != nil {
		log.Fatalf("database-proxy: %v", err)
	}

	listener := proxycore.NewListener(proxycore.NewCredentialFetcher(vault, mtls.DatabaseProxy), proxycore.NewTerminator(audit))
	// Recorded, or refused: there is no other policy here, and no waiver (ADR-0237 §21).
	listener.Recording = proxycore.RecordingConfig{Policy: proxycore.RecordingRequired, Strict: recorder, Gate: recorder}
	databases := &interfaces.Databases{Listener: listener, Engines: engines, Limits: limiter, Audit: audit,
		Workbench: &application.Workbench{Settings: settings, Recorder: recorder, Budgets: domain.NewBudgets(nil),
			Memory: domain.NewMemory(int64(boundedInt("DATABASE_RESULT_MEMORY_MIB", 512, 16, 16384)) << 20)}}
	server := interfaces.NewHTTPServer(pending, listener.Live, endpoint, listener.Admit).WithDatabases(databases)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go targetPolicy.Announce(ctx, audit.AuditTargetPolicy, func(format string, args ...any) { log.Printf("database-proxy: "+format, args...) })
	serveErr := make(chan error, 1)
	go func() { serveErr <- rt.ListenAndServe(listen, server.Routes(), interfaces.CallerRules()) }()
	names := "none"
	if len(engines) > 0 {
		names = os.Getenv("DATABASE_ENGINES")
	}
	log.Printf("database-proxy: control and workbench on %s; engines served: %s (DATABASE_ENGINES)", listen, names)
	select {
	case <-ctx.Done():
		// What runs is stopped, and its outcome recorded, before the process leaves.
		stopCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		databases.Stop(stopCtx)
	case err := <-serveErr:
		if err != nil {
			log.Fatalf("database-proxy: server stopped: %v", err)
		}
	}
}

// targetRoots reads the authorities a database's certificate may come from: the system's are never used.
func targetRoots() *x509.CertPool {
	file := os.Getenv("TARGET_TLS_ROOTS_FILE")
	if file == "" {
		log.Fatal("database-proxy: TARGET_TLS_ROOTS_FILE must name the PEM authorities of the targets")
	}
	pem, err := os.ReadFile(file)
	if err != nil {
		log.Fatalf("database-proxy: reading TARGET_TLS_ROOTS_FILE: %v", err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(pem) {
		log.Fatal("database-proxy: TARGET_TLS_ROOTS_FILE contains no usable PEM certificate")
	}
	return roots
}

func main() {
	root := command.NewServiceCommand("database-proxy", runService)
	root.AddCommand(command.NewProbeCommand(func(ctx context.Context, port int, path string) error {
		return mtls.ProbeSelf(ctx, mtls.DatabaseProxy, port, path)
	}))
	if err := root.Execute(); err != nil {
		log.Fatalf("database-proxy: %v", err)
	}
}
