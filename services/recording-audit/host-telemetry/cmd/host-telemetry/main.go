// Command host-telemetry is where the Security Agents say who enters their hosts, and where that is read
// (ADR-0251). It holds no secret of the Vault, and nothing it keeps is proof.
package main

import (
	"context"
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
	"github.com/openbastion/openbastion/services/recording-audit/host-telemetry/internal/application"
	"github.com/openbastion/openbastion/services/recording-audit/host-telemetry/internal/domain"
	"github.com/openbastion/openbastion/services/recording-audit/host-telemetry/internal/infrastructure"
	"github.com/openbastion/openbastion/services/recording-audit/host-telemetry/internal/interfaces"
)

type settings struct {
	agentListen string // where the agents come
	server      string // the same, as the hosts reach it
	days        int    // what the agents said is kept
	bastion     application.Bastion
}

// settingsFrom reads what the installation chose. A value written wrong stops the service.
func settingsFrom(get func(string) string) (settings, error) {
	s := settings{agentListen: get("HOST_AGENT_LISTEN"), server: get("HOST_AGENT_PUBLIC_ENDPOINT"), days: 30}
	if s.agentListen == "" {
		s.agentListen = ":8444"
	}
	if _, _, err := net.SplitHostPort(s.agentListen); err != nil {
		return s, fmt.Errorf("HOST_AGENT_LISTEN: %w", err)
	}
	host, port, err := net.SplitHostPort(s.server)
	if n, perr := strconv.Atoi(port); err != nil || host == "" || perr != nil || n < 1 || n > 65535 {
		return s, fmt.Errorf("HOST_AGENT_PUBLIC_ENDPOINT must be host:port, the address the agents reach this service at, got %q", s.server)
	}
	if value := get("HOST_TELEMETRY_RETENTION_DAYS"); value != "" {
		n, err := strconv.Atoi(value)
		if err != nil || n < 1 || n > 365 {
			return s, fmt.Errorf("HOST_TELEMETRY_RETENTION_DAYS must be between 1 and 365, got %q", value)
		}
		s.days = n
	}
	if s.bastion, err = application.ParseBastion(get("HOST_TELEMETRY_BASTION_ADDRESSES")); err != nil {
		return s, fmt.Errorf("HOST_TELEMETRY_BASTION_ADDRESSES: %w", err)
	}
	return s, nil
}

func runService() {
	if err := processsecurity.HardenSecretProcess(); err != nil {
		log.Fatalf("host-telemetry: process hardening: %v", err)
	}
	log.Printf("host-telemetry %s", buildinfo.String())
	s, err := settingsFrom(os.Getenv)
	if err != nil {
		log.Fatalf("host-telemetry: %v — refusing to start", err)
	}
	rt, err := mtls.Setup(mtls.HostTelemetry)
	if err != nil {
		log.Fatal(err)
	}
	if !rt.Enabled() {
		log.Fatal("host-telemetry: INTERNAL_TLS=disabled leaves it without the identity the agents recognise it by — refusing to start")
	}
	listen, err := rt.ListenFromEnv("8095")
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
			log.Fatalf("host-telemetry: %v", err)
		}
		return u
	}
	authorization := upstream("AUTHORIZATION_URL", mtls.Authorization, "127.0.0.1:8083")
	auditService := upstream("AUDIT_URL", mtls.AuditService, "127.0.0.1:8082")
	broker := upstream("SESSION_BROKER_URL", mtls.SessionBroker, "127.0.0.1:8084")
	if len(s.bastion) == 0 {
		log.Print("host-telemetry: HOST_TELEMETRY_BASTION_ADDRESSES is empty: a session without an ephemeral certificate will be taken for a login outside OpenBastion")
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	var store domain.Store
	if dsn := os.Getenv("DATABASE_URL"); dsn != "" {
		pool, err := dbpool.ParseEnv(os.LookupEnv)
		if err != nil {
			log.Fatalf("host-telemetry: database pool configuration: %v", err)
		}
		postgres, err := infrastructure.OpenPostgres(ctx, dsn, pool)
		if err != nil {
			log.Fatalf("host-telemetry: PostgreSQL: %v", err)
		}
		defer postgres.Close()
		store = postgres
	} else {
		store = infrastructure.NewMemoryStore()
		log.Printf("host-telemetry: DATABASE_URL not set, using in-memory storage (development/test only)")
	}

	audit := &infrastructure.AuditHTTPClient{BaseURL: auditService.BaseURL, Client: auditService.Client}
	service := application.NewService(store, &infrastructure.AuthorizationHTTPClient{BaseURL: authorization.BaseURL, Client: authorization.Client}, audit,
		&infrastructure.BrokerHTTPClient{BaseURL: broker.BaseURL, Client: broker.Client}, s.bastion, s.days)
	internal := interfaces.NewHTTPServer(service, interfaces.Joining{Server: s.server, TrustDomain: rt.Credentials().TrustDomain(),
		Authority: func() (string, error) {
			pem, err := os.ReadFile(os.Getenv("TLS_CA_FILE"))
			return string(pem), err
		}})
	agents := &interfaces.AgentServer{Credentials: rt.Credentials(), Service: service}
	ln, err := net.Listen("tcp", s.agentListen)
	if err != nil {
		log.Fatalf("host-telemetry: %v", err)
	}
	go service.Run(ctx, 15*time.Second)
	go func() {
		log.Printf("host-telemetry: agents on %s (reached at %s), services on %s, events kept %d days", s.agentListen, s.server, listen, s.days)
		log.Fatal(rt.ListenAndServe(listen, internal.Routes(), interfaces.CallerRules()))
	}()
	if err := agents.Serve(ctx, ln); err != nil {
		log.Fatalf("host-telemetry: the port of the agents: %v", err)
	}
}

func main() {
	root := command.NewServiceCommand("host-telemetry", runService)
	root.AddCommand(command.NewProbeCommand(func(ctx context.Context, port int, path string) error {
		return mtls.ProbeSelf(ctx, mtls.HostTelemetry, port, path)
	}))
	if err := root.Execute(); err != nil {
		log.Fatalf("host-telemetry: %v", err)
	}
}
