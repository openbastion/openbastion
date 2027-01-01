// Command kubernetes-proxy opens shells in the pods of Kubernetes clusters: it alone speaks to a
// cluster, and asks it nothing else (ADR-0238).
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/openbastion/openbastion/pkg/agentlink"
	"github.com/openbastion/openbastion/pkg/buildinfo"
	"github.com/openbastion/openbastion/pkg/cmdguard"
	"github.com/openbastion/openbastion/pkg/command"
	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/pkg/processsecurity"
	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/pkg/targetdial"
	"github.com/openbastion/openbastion/pkg/terminalstream"
	"github.com/openbastion/openbastion/services/proxy/kubernetes-proxy/internal/domain"
	"github.com/openbastion/openbastion/services/proxy/kubernetes-proxy/internal/infrastructure"
	"github.com/openbastion/openbastion/services/proxy/kubernetes-proxy/internal/interfaces"
)

func env(key, fallback string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return fallback
}

type settings struct {
	enabled     bool
	maxSessions int
	rate        int64
}

// settingsFrom reads what the installation chose. A value written wrong stops the service rather than
// run it with one nobody chose.
func settingsFrom(get func(string) string) (settings, error) {
	s := settings{maxSessions: 100}
	switch v := get("KUBERNETES_ENABLED"); v {
	case "", "false":
	case "true":
		s.enabled = true
	default:
		return s, fmt.Errorf("KUBERNETES_ENABLED must be true or false, got %q", v)
	}
	if v := get("KUBERNETES_MAX_SESSIONS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 1000 {
			return s, fmt.Errorf("KUBERNETES_MAX_SESSIONS must be between 1 and 1000, got %q", v)
		}
		s.maxSessions = n
	}
	var err error
	s.rate, err = terminalstream.ParseRate("KUBERNETES_TERMINAL_MAX_BYTES_PER_SECOND", get("KUBERNETES_TERMINAL_MAX_BYTES_PER_SECOND"))
	return s, err
}

func runService() {
	if err := processsecurity.HardenSecretProcess(); err != nil {
		log.Fatalf("kubernetes-proxy: secret-process hardening: %v", err)
	}
	log.Printf("kubernetes-proxy %s", buildinfo.String())
	settings, err := settingsFrom(os.Getenv)
	if err != nil {
		log.Fatalf("kubernetes-proxy: %v", err)
	}
	rt, err := mtls.Setup(mtls.KubernetesProxy)
	if err != nil {
		log.Fatal(err)
	}
	listen, err := rt.ListenFromEnv("8093")
	if err != nil {
		log.Fatal(err)
	}
	endpoint := env("KUBERNETES_PROXY_PUBLIC_ENDPOINT", listen.Endpoint())
	if _, err := mtls.EndpointAddress(endpoint); err != nil {
		log.Fatalf("kubernetes-proxy: KUBERNETES_PROXY_PUBLIC_ENDPOINT must be host:port or unix:///path, not a URL: %v", err)
	}
	upstream := func(variable, fallback, service string) mtls.Upstream {
		u, err := rt.Upstream(service, env(variable, rt.DefaultAddress(service, fallback)))
		if err != nil {
			log.Fatalf("kubernetes-proxy: %v", err)
		}
		return u
	}
	vaultService := upstream("VAULT_URL", "127.0.0.1:8081", mtls.PasswordVault)
	auditService := upstream("AUDIT_URL", "127.0.0.1:8082", mtls.AuditService)
	recorderService := upstream("COMMAND_RECORDER_URL", "127.0.0.1:8087", mtls.CommandRecorder)
	brokerService := upstream("SESSION_BROKER_URL", "127.0.0.1:8084", mtls.SessionBroker)
	vault := &infrastructure.VaultClient{BaseURL: vaultService.BaseURL, Client: vaultService.Client}
	audit := &infrastructure.AuditClient{BaseURL: auditService.BaseURL, Client: auditService.Client}
	recorder := &infrastructure.RecorderClient{BaseURL: recorderService.BaseURL, Client: recorderService.Client}

	targetPolicy, err := targetdial.PolicyFromEnv(os.Getenv)
	if err != nil {
		log.Fatalf("kubernetes-proxy: %v", err)
	}
	log.Printf("kubernetes-proxy: target addresses: exceptions %s (TARGET_ALLOWED_CIDRS), also refused %s (TARGET_DENIED_CIDRS), services of the cluster %s (TARGET_CLUSTER_SERVICES)", targetPolicy.Allowed(), targetPolicy.Denied(), targetPolicy.Services())
	pending, err := domain.NewTicketStore(1024, nil)
	if err != nil {
		log.Fatalf("kubernetes-proxy: %v", err)
	}
	listener := proxycore.NewListener(proxycore.NewCredentialFetcher(vault, mtls.KubernetesProxy), proxycore.NewTerminator(audit))
	// Recorded, or refused: there is no other policy here, and no waiver (ADR-0238 §4).
	listener.Recording = proxycore.RecordingConfig{Policy: proxycore.RecordingRequired, Strict: recorder, Gate: recorder}
	server := interfaces.NewHTTPServer(pending, listener.Live, endpoint, listener.Admit)
	sites, err := agentlink.SitesFromEnv(rt, os.Getenv)
	if err != nil {
		log.Fatalf("kubernetes-proxy: %v — refusing to start", err)
	}
	log.Printf("kubernetes-proxy: the clusters of remote sites are reached: %t (AGENT_CONTROL_URL)", sites != nil)
	shells := &interfaces.Shells{Listener: listener, Audit: audit, Commands: audit,
		Reviews: &cmdguard.ReviewClient{BaseURL: brokerService.BaseURL, Client: brokerService.Client}, Max: settings.maxSessions, BytesPerSecond: settings.rate, Sites: sites,
		Dial: (&targetdial.Dialer{Policy: targetPolicy, Timeout: interfaces.DefaultOpenTimeout}).DialContext}
	if settings.enabled {
		server.WithShells(shells)
	}

	drain, err := proxycore.ParseDrain(os.Getenv(proxycore.DrainVariable))
	if err != nil {
		log.Fatalf("kubernetes-proxy: %v", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	go targetPolicy.Announce(ctx, audit.AuditTargetPolicy, func(format string, args ...any) { log.Printf("kubernetes-proxy: "+format, args...) })
	log.Printf("kubernetes-proxy: control and terminals on %s; sessions served: %t (KUBERNETES_ENABLED)", listen, settings.enabled)
	serveErr := make(chan error, 1)
	go func() { serveErr <- rt.ListenAndServe(listen, server.Routes(), interfaces.CallerRules()) }()
	select {
	case <-ctx.Done():
		// The control API goes on: the Broker's terminations do not wait for the drain (ADR-0241 §17).
		listener.Live.DrainUntilSignalled(drain, func(format string, args ...any) { log.Printf("kubernetes-proxy: "+format, args...) })
		// Each shell is told to end, and the audit says which ones may not have, before the process leaves.
		stopCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		shells.Stop(stopCtx)
	case err := <-serveErr:
		if err != nil {
			log.Fatalf("kubernetes-proxy: server stopped: %v", err)
		}
	}
}

func main() {
	root := command.NewServiceCommand("kubernetes-proxy", runService)
	root.AddCommand(command.NewProbeCommand(func(ctx context.Context, port int, path string) error {
		return mtls.ProbeSelf(ctx, mtls.KubernetesProxy, port, path)
	}))
	if err := root.Execute(); err != nil {
		log.Fatalf("kubernetes-proxy: %v", err)
	}
}
