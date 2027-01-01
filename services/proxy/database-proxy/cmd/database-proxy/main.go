// Command database-proxy opens the databases of the workbench: it alone speaks to the target, and
// records each statement before it runs it (ADR-0237).
package main

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"fmt"
	"log"
	"maps"
	"net"
	"os"
	"os/signal"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/openbastion/openbastion/pkg/agentlink"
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

	targetPolicy, err := targetdial.PolicyFromEnv(os.Getenv)
	if err != nil {
		log.Fatalf("database-proxy: %v", err)
	}
	log.Printf("database-proxy: target addresses: exceptions %s (TARGET_ALLOWED_CIDRS), also refused %s (TARGET_DENIED_CIDRS), services of the cluster %s (TARGET_CLUSTER_SERVICES)", targetPolicy.Allowed(), targetPolicy.Denied(), targetPolicy.Services())

	dial := (&targetdial.Dialer{Policy: targetPolicy, Timeout: time.Minute}).DialContext
	connectTimeout := time.Duration(boundedInt("DATABASE_CONNECT_TIMEOUT_SECONDS", 10, 1, 15)) * time.Second
	sites, err := agentlink.SitesFromEnv(rt, os.Getenv)
	if err != nil {
		log.Fatalf("database-proxy: %v — refusing to start", err)
	}
	log.Printf("database-proxy: the targets of remote sites are reached: %t (AGENT_CONTROL_URL)", sites != nil)
	postgresql := &engine.PostgreSQL{Dial: dial, Sites: sites, Timeout: connectTimeout}
	mysql := &engine.MySQL{Dial: dial, Sites: sites, Timeout: connectTimeout}
	redis := &engine.Redis{Dial: dial, Sites: sites, Timeout: connectTimeout}
	mongodb := &engine.MongoDB{Dial: dial, Sites: sites, Timeout: connectTimeout}
	sqlserver := &engine.SQLServer{Dial: dial, Sites: sites, Timeout: connectTimeout}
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
	databases := &interfaces.Databases{Listener: listener, Engines: engines, Limits: limiter, Audit: audit, Sites: sites != nil,
		Workbench: &application.Workbench{Settings: settings, Recorder: recorder, Budgets: domain.NewBudgets(nil),
			Memory: domain.NewMemory(int64(boundedInt("DATABASE_RESULT_MEMORY_MIB", 512, 16, 16384)) << 20)}}
	server := interfaces.NewHTTPServer(pending, listener.Live, endpoint, listener.Admit).WithDatabases(databases)
	native, err := nativeFrom(os.Getenv)
	if err != nil {
		log.Fatalf("database-proxy: %v", err)
	}

	drain, err := proxycore.ParseDrain(os.Getenv(proxycore.DrainVariable))
	if err != nil {
		log.Fatalf("database-proxy: %v", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go targetPolicy.Announce(ctx, audit.AuditTargetPolicy, func(format string, args ...any) { log.Printf("database-proxy: "+format, args...) })
	serveErr := make(chan error, 2)
	endpoints := map[string]string{}
	// The native doors stay open while the proxy drains: their clients are sessions like the others.
	doors, closeDoors := context.WithCancel(context.Background())
	defer closeDoors()
	people := interfaces.NewNativeServer(pending, databases, native.certificate)
	for _, door := range native.doors {
		if _, ok := engines[door.engine]; !ok {
			log.Fatalf("database-proxy: DATABASE_NATIVE_LISTEN names %s, and DATABASE_ENGINES does not", door.engine)
		}
		clients, err := net.Listen("tcp", door.listen)
		if err != nil {
			log.Fatalf("database-proxy: DATABASE_NATIVE_LISTEN: %v", err)
		}
		endpoints[door.engine] = door.endpoint
		go func() {
			if err := people.Serve(doors, door.engine, clients); err != nil {
				serveErr <- err
			}
		}()
		log.Printf("database-proxy: native %s clients on %s, sent to %s (DATABASE_NATIVE_PUBLIC_ENDPOINT)", door.engine, clients.Addr(), door.endpoint)
	}
	server.WithNativeClients(endpoints)
	if len(native.doors) == 0 {
		log.Print("database-proxy: no native client is served (DATABASE_NATIVE_LISTEN is empty)")
	}
	names := "none"
	if len(engines) > 0 {
		names = os.Getenv("DATABASE_ENGINES")
	}
	log.Printf("database-proxy: control and workbench on %s; engines served: %s (DATABASE_ENGINES)", listen, names)
	go func() { serveErr <- rt.ListenAndServe(listen, server.Routes(), interfaces.CallerRules()) }()
	select {
	case <-ctx.Done():
		// The control API goes on: the Broker's terminations do not wait for the drain (ADR-0241 §17).
		listener.Live.DrainUntilSignalled(drain, func(format string, args ...any) { log.Printf("database-proxy: "+format, args...) })
		// What runs is stopped, and its outcome recorded, before the process leaves.
		stopCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		databases.Stop(stopCtx)
		listener.Live.CutRemaining() // each client is told why it ended
	case err := <-serveErr:
		if err != nil {
			log.Fatalf("database-proxy: server stopped: %v", err)
		}
	}
}

// nativeDoor is where the native clients of an engine connect: listen here, endpoint for them.
type nativeDoor struct{ engine, listen, endpoint string }

type nativeSettings struct {
	doors       []nativeDoor
	certificate tls.Certificate
}

// nativeFrom reads where native clients connect, engine by engine, and the certificate that proves this
// proxy to them. It is not the internal one: their software knows other authorities.
func nativeFrom(get func(string) string) (nativeSettings, error) {
	var s nativeSettings
	listens, err := byEngine("DATABASE_NATIVE_LISTEN", get("DATABASE_NATIVE_LISTEN"))
	if err != nil {
		return s, err
	}
	endpoints, err := byEngine("DATABASE_NATIVE_PUBLIC_ENDPOINT", get("DATABASE_NATIVE_PUBLIC_ENDPOINT"))
	if err != nil {
		return s, err
	}
	for name := range endpoints {
		if listens[name] == "" {
			return s, fmt.Errorf("DATABASE_NATIVE_PUBLIC_ENDPOINT names %s, and DATABASE_NATIVE_LISTEN does not", name)
		}
	}
	if len(listens) == 0 {
		return s, nil
	}
	if s.certificate, err = tls.LoadX509KeyPair(get("DATABASE_NATIVE_TLS_CERT_FILE"), get("DATABASE_NATIVE_TLS_KEY_FILE")); err != nil {
		return s, fmt.Errorf("DATABASE_NATIVE_TLS_CERT_FILE and DATABASE_NATIVE_TLS_KEY_FILE: %w", err)
	}
	for _, name := range slices.Sorted(maps.Keys(listens)) {
		host, _, err := net.SplitHostPort(endpoints[name])
		if err != nil || host == "" {
			return s, fmt.Errorf("DATABASE_NATIVE_PUBLIC_ENDPOINT must give %s=host:port, the address people's clients connect to", name)
		}
		// A client that verifies the name, as it should, would refuse another one at every connection.
		if err := s.certificate.Leaf.VerifyHostname(host); err != nil {
			return s, fmt.Errorf("DATABASE_NATIVE_TLS_CERT_FILE is not for the host of DATABASE_NATIVE_PUBLIC_ENDPOINT: %w", err)
		}
		s.doors = append(s.doors, nativeDoor{name, listens[name], endpoints[name]})
	}
	return s, nil
}

// byEngine reads "engine=host:port", separated by commas.
func byEngine(variable, value string) (map[string]string, error) {
	out := map[string]string{}
	if strings.TrimSpace(value) == "" {
		return out, nil
	}
	for item := range strings.SplitSeq(value, ",") {
		name, address, _ := strings.Cut(strings.TrimSpace(item), "=")
		_, port, err := net.SplitHostPort(address)
		if n, portErr := strconv.Atoi(port); err != nil || portErr != nil || n < 1 || n > 65535 || out[name] != "" {
			return nil, fmt.Errorf("%s must be engine=host:port, once for each engine and separated by commas, got %q", variable, value)
		}
		if !slices.Contains(interfaces.NativeEngines, name) {
			return nil, fmt.Errorf("%s: native clients of %q are not served (%s are)", variable, name, strings.Join(interfaces.NativeEngines, ", "))
		}
		out[name] = address
	}
	return out, nil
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
