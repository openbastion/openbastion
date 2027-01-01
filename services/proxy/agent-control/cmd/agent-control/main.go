// Command agent-control is where the agents of remote sites connect, and where the proxies ask them for
// a connection to a target (ADR-0250). It holds no secret of the Vault: what it relays is encrypted
// between the proxy and the target.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/openbastion/openbastion/pkg/buildinfo"
	"github.com/openbastion/openbastion/pkg/command"
	"github.com/openbastion/openbastion/pkg/dbpool"
	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/pkg/processsecurity"
	"github.com/openbastion/openbastion/services/proxy/agent-control/internal/application"
	"github.com/openbastion/openbastion/services/proxy/agent-control/internal/domain"
	"github.com/openbastion/openbastion/services/proxy/agent-control/internal/infrastructure"
	"github.com/openbastion/openbastion/services/proxy/agent-control/internal/interfaces"
)

type settings struct {
	agentListen string // where the agents come
	server      string // the same, as the sites reach it
	instance    string
	drain       time.Duration // what the open tunnels are left to finish when it stops
}

// settingsFrom reads what the installation chose. A value written wrong stops the service.
func settingsFrom(get func(string) string, hostname func() (string, error)) (settings, error) {
	s := settings{agentListen: get("AGENT_LISTEN"), server: get("AGENT_PUBLIC_ENDPOINT"), instance: get("AGENT_CONTROL_INSTANCE")}
	if s.agentListen == "" {
		s.agentListen = ":8443"
	}
	if _, _, err := net.SplitHostPort(s.agentListen); err != nil {
		return s, fmt.Errorf("AGENT_LISTEN: %w", err)
	}
	host, port, err := net.SplitHostPort(s.server)
	if n, perr := strconv.Atoi(port); err != nil || host == "" || perr != nil || n < 1 || n > 65535 {
		return s, fmt.Errorf("AGENT_PUBLIC_ENDPOINT must be host:port, the address the agents reach this service at, got %q", s.server)
	}
	if s.instance == "" {
		if s.instance, err = hostname(); err != nil {
			return s, fmt.Errorf("AGENT_CONTROL_INSTANCE is not set, and the host has no name: %w", err)
		}
	}
	if value := get("PROXY_DRAIN_SECONDS"); value != "" { // the proxies' own, whose sessions these are
		n, err := strconv.Atoi(value)
		if err != nil || n < 0 || n > 3600 {
			return s, fmt.Errorf("PROXY_DRAIN_SECONDS must be between 0 and 3600, got %q", value)
		}
		s.drain = time.Duration(n) * time.Second
	}
	if len(s.instance) > 128 {
		return s, errors.New("AGENT_CONTROL_INSTANCE is at most 128 bytes")
	}
	return s, nil
}

func runService() {
	if err := processsecurity.HardenSecretProcess(); err != nil {
		log.Fatalf("agent-control: process hardening: %v", err)
	}
	log.Printf("agent-control %s", buildinfo.String())
	s, err := settingsFrom(os.Getenv, os.Hostname)
	if err != nil {
		log.Fatalf("agent-control: %v — refusing to start", err)
	}
	rt, err := mtls.Setup(mtls.AgentControl)
	if err != nil {
		log.Fatal(err)
	}
	if !rt.Enabled() {
		log.Fatal("agent-control: INTERNAL_TLS=disabled leaves it without the identity the agents recognise it by — refusing to start")
	}
	listen, err := rt.ListenFromEnv("8094")
	if err != nil {
		log.Fatal(err)
	}
	upstream := func(variable, service, hostPort string) mtls.Upstream {
		address := os.Getenv(variable)
		if address == "" {
			address = rt.DefaultAddress(service, hostPort)
		}
		u, err := rt.Upstream(service, address)
		if err != nil {
			log.Fatalf("agent-control: %v", err)
		}
		return u
	}
	authorization := upstream("AUTHORIZATION_URL", mtls.Authorization, "127.0.0.1:8083")
	auditService := upstream("AUDIT_URL", mtls.AuditService, "127.0.0.1:8082")

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	context.AfterFunc(ctx, stop) // a second signal does not wait for the tunnels
	defer stop()

	var store domain.Store
	if dsn := os.Getenv("DATABASE_URL"); dsn != "" {
		pool, err := dbpool.ParseEnv(os.LookupEnv)
		if err != nil {
			log.Fatalf("agent-control: database pool configuration: %v", err)
		}
		postgres, err := infrastructure.OpenPostgres(ctx, dsn, pool)
		if err != nil {
			log.Fatalf("agent-control: PostgreSQL: %v", err)
		}
		defer postgres.Close()
		store = postgres
	} else {
		store = infrastructure.NewMemoryStore()
		log.Printf("agent-control: DATABASE_URL not set, using in-memory storage (development/test only)")
	}

	audit := &infrastructure.AuditHTTPClient{BaseURL: auditService.BaseURL, Client: auditService.Client}
	hub := application.NewHub(s.instance, store, audit)
	hub.Drain = s.drain
	service := application.NewService(store, &infrastructure.AuthorizationHTTPClient{BaseURL: authorization.BaseURL, Client: authorization.Client}, audit, hub)
	internal := interfaces.NewHTTPServer(service, hub, interfaces.Joining{Server: s.server, TrustDomain: rt.Credentials().TrustDomain(),
		Authority: func() (string, error) {
			pem, err := os.ReadFile(os.Getenv("TLS_CA_FILE"))
			return string(pem), err
		}})
	agents := &interfaces.AgentServer{Credentials: rt.Credentials(), Service: service, Hub: hub}
	ln, err := net.Listen("tcp", s.agentListen)
	if err != nil {
		log.Fatalf("agent-control: %v", err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		hub.Run(ctx)
	}()
	go func() {
		if err := agents.Serve(ctx, ln); err != nil {
			log.Fatalf("agent-control: the port of the agents: %v", err)
		}
	}()
	log.Printf("agent-control: instance %s, agents on %s (reached at %s), services on %s", s.instance, s.agentListen, s.server, listen)
	go func() { log.Fatal(rt.ListenAndServe(listen, internal.Routes(), interfaces.CallerRules())) }()
	<-done // every tunnel has ended and is accounted for
}

func main() {
	root := command.NewServiceCommand("agent-control", runService)
	root.AddCommand(command.NewProbeCommand(func(ctx context.Context, port int, path string) error {
		return mtls.ProbeSelf(ctx, mtls.AgentControl, port, path)
	}))
	if err := root.Execute(); err != nil {
		log.Fatalf("agent-control: %v", err)
	}
}
