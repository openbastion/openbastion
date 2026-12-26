// Command authorization runs the Authorization Service (docs/architecture/system-overview.md) — the
// single policy decision point every other service defers to.
//
// SANDBOX NOTE: serves HTTP/JSON rather than gRPC — see /NOTES_SANDBOX.md.
package main

import (
	"context"
	"database/sql"
	"log"
	"os"
	_ "time/tzdata" // the time zones of the schedules (ADR-0236), whatever the image holds

	"github.com/openbastion/openbastion/pkg/buildinfo"
	"github.com/openbastion/openbastion/pkg/command"
	"github.com/openbastion/openbastion/pkg/dbpool"
	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/services/access/authorization/internal/application"
	"github.com/openbastion/openbastion/services/access/authorization/internal/domain"
	"github.com/openbastion/openbastion/services/access/authorization/internal/infrastructure"
	"github.com/openbastion/openbastion/services/access/authorization/internal/interfaces"
)

func mustEnv(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func runService() {
	// The version it was built as (ADR-0063): the first line of its log.
	log.Printf("authorization %s", buildinfo.String())
	// Mutual TLS is required unless INTERNAL_TLS=disabled (ADR-0010): without a
	// certificate of its own, this service does not start.
	rt, err := mtls.Setup(mtls.Authorization)
	if err != nil {
		log.Fatalf("%v", err)
	}

	port := mustEnv("PORT", "8083")
	bootstrapRole := mustEnv("BOOTSTRAP_ADMIN_ROLE", "platform-admin")

	var poolDB *sql.DB
	var poolConfig dbpool.Config
	var store domain.PolicyRepository
	if dsn := os.Getenv("DATABASE_URL"); dsn != "" {
		ctx := context.Background()
		config, err := dbpool.ParseEnv(os.LookupEnv)
		if err != nil {
			log.Fatalf("authorization: database pool configuration: %v", err)
		}
		db, err := infrastructure.OpenPostgresWithPoolConfig(ctx, dsn, config)
		if err != nil {
			log.Fatalf("postgres: %v", err)
		}
		poolDB, poolConfig = db, config
		store = infrastructure.NewPostgresStore(db)
		log.Printf("authorization: using PostgreSQL at %s", redactDSN(dsn))
	} else {
		store = infrastructure.NewInMemoryStore()
		log.Printf("authorization: DATABASE_URL not set, using in-memory storage (dev/test only)")
	}

	// The creation of a policy is written to the audit (ADR-0225 §9): an allow before it exists, so no
	// audit, no allow; a deny with it, then sent until it is taken. Not needed to start nor to answer.
	auditURL := mustEnv("AUDIT_URL", rt.DefaultURL("127.0.0.1:8082"))
	auditClient, err := rt.Client(mtls.Peer{URL: auditURL, Service: mtls.AuditService})
	if err != nil {
		log.Fatalf("authorization: %v", err)
	}
	// Creating an allow (ADR-0232) and withdrawing a deny (ADR-0231) need the second factor of their
	// author, which the Authentication Service checks. Not needed to start, to answer nor to create a deny.
	authnURL := mustEnv("AUTHENTICATION_URL", rt.DefaultURL("127.0.0.1:8086"))
	authnClient, err := rt.Client(mtls.Peer{URL: authnURL, Service: mtls.Authentication})
	if err != nil {
		log.Fatalf("authorization: %v", err)
	}
	svc := application.NewAuthorizationService(store, &infrastructure.AuditHTTPClient{BaseURL: auditURL, Client: auditClient}).
		WithProofs(&infrastructure.ProofHTTPClient{BaseURL: authnURL, Client: authnClient})
	log.Printf("authorization: the creation and the withdrawal of a policy are written to the audit at %s (ADR-0225, ADR-0231)", auditURL)
	log.Printf("authorization: creating an allow and withdrawing a deny ask for a second factor at %s (ADR-0231, ADR-0232)", authnURL)

	// BootstrapAdminPolicy is a deliberate no-op on any store that already
	// has at least one policy — safe to call on every single startup,
	// including every restart of an already-initialized deployment (see
	// the method's doc comment and NOTES_SANDBOX.md). This is this
	// system's one break-glass seam: the operator who controls
	// BOOTSTRAP_ADMIN_ROLE at first boot controls who can create every
	// policy thereafter.
	if created, err := svc.BootstrapAdminPolicy(context.Background(), bootstrapRole, "system-bootstrap"); err != nil {
		log.Printf("bootstrap admin policy skipped (non-fatal): %v", err)
	} else if created {
		log.Printf("authorization: bootstrapped role %q with %s (first boot of an empty policy store)", bootstrapRole, application.PolicyAdminResource)
	} else {
		log.Printf("authorization: policy store already initialized, bootstrap is a no-op")
	}

	go svc.RunOwedAudit(context.Background())

	warnInertBreakGlassAllows(context.Background(), svc, log.Printf)

	srv := interfaces.NewHTTPServer(svc)
	if poolDB != nil {
		srv.WithMetrics(dbpool.MetricsHandler("authorization", poolDB, poolConfig))
		log.Printf("authorization: PostgreSQL pool max_open=%d max_idle=%d", poolConfig.MaxOpenConns, poolConfig.MaxIdleConns)
	}
	if poolDB != nil {
		// A right that may be gone is told to the Session Broker, which asks again (ADR-0223 §4). It is
		// not needed to start nor to answer: its sweep finds the same thing later.
		brokerURL := mustEnv("SESSION_BROKER_URL", rt.DefaultURL("127.0.0.1:8084"))
		brokerClient, err := rt.Client(mtls.Peer{URL: brokerURL, Service: mtls.SessionBroker})
		if err != nil {
			log.Fatalf("authorization: %v", err)
		}
		go infrastructure.Changes.Run(context.Background(), poolDB, brokerClient, brokerURL)
		log.Printf("authorization: changes of access are told to the Session Broker at %s (ADR-0223)", brokerURL)
	}
	routes := srv.Routes()
	log.Printf("authorization listening on :%s (HTTP/JSON — see /NOTES_SANDBOX.md)", port)
	log.Fatal(rt.ListenAndServe(":"+port, routes, interfaces.CallerRules()))
}

func redactDSN(dsn string) string {
	at := -1
	for i, c := range dsn {
		if c == '@' {
			at = i
		}
	}
	if at == -1 {
		return dsn
	}
	return "***@" + dsn[at+1:]
}

// main dispatches the common version command before entering the service lifecycle.
func main() {
	root := command.NewServiceCommand("authorization", runService)
	// The healthcheck of the distroless image (deploy/docker-compose): probe the running service
	// under its own identity, so dependent services can wait for readiness.
	root.AddCommand(command.NewProbeCommand(func(ctx context.Context, port int, path string) error {
		return mtls.ProbeSelf(ctx, mtls.Authorization, port, path)
	}))
	if err := root.Execute(); err != nil {
		log.Fatalf("authorization: %v", err)
	}
}

// warnInertBreakGlassAllows names, once at startup, each stored allow that ADR-0191 makes inert
// for break-glass: whoever relied on an allow on "*" for emergency access has lost it on upgrade,
// and this line is how they learn it. Never fatal: the decision is already safe, only its
// explanation is missing; a store that cannot answer is said so.
func warnInertBreakGlassAllows(ctx context.Context, svc *application.AuthorizationService, logf func(string, ...any)) {
	inert, err := svc.InertBreakGlassAllows(ctx)
	if err != nil {
		logf("authorization: WARNING could not look for allow policies that grant no break-glass (ADR-0191): %v", err)
		return
	}
	for _, p := range inert {
		logf("authorization: WARNING policy %q (id %s, role %q, resource %q) grants no break-glass: an allow must name it, breakglass: or breakglass-approve: (ADR-0191); it still grants everything else it matches", p.Name, p.ID, p.Role, p.ResourcePattern)
	}
}
