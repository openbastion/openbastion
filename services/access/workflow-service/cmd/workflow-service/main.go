package main

import (
	"context"
	"database/sql"
	"log"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/openbastion/openbastion/pkg/buildinfo"
	"github.com/openbastion/openbastion/pkg/command"
	"github.com/openbastion/openbastion/pkg/dbpool"
	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/services/access/workflow-service/internal/application"
	"github.com/openbastion/openbastion/services/access/workflow-service/internal/domain"
	"github.com/openbastion/openbastion/services/access/workflow-service/internal/infrastructure"
	"github.com/openbastion/openbastion/services/access/workflow-service/internal/interfaces"
)

func runService() {
	log.Printf("workflow-service %s", buildinfo.String())
	rt, err := mtls.Setup(mtls.WorkflowService)
	if err != nil {
		log.Fatalf("workflow-service: %v", err)
	}

	listen, err := rt.ListenFromEnv("8091")
	if err != nil {
		log.Fatal(err)
	}
	upstream := func(service, address string) mtls.Upstream {
		u, err := rt.Upstream(service, address)
		if err != nil {
			log.Fatalf("workflow-service: upstream mTLS clients: %v", err)
		}
		return u
	}
	authentication := upstream(mtls.Authentication, env("AUTHENTICATION_URL", rt.DefaultAddress(mtls.Authentication, "127.0.0.1:8086")))
	authorization := upstream(mtls.Authorization, env("AUTHORIZATION_URL", rt.DefaultAddress(mtls.Authorization, "127.0.0.1:8083")))
	auditService := upstream(mtls.AuditService, env("AUDIT_URL", rt.DefaultAddress(mtls.AuditService, "127.0.0.1:8082")))

	var poolDB *sql.DB
	var poolConfig dbpool.Config
	var store interface {
		domain.HierarchyRepository
		domain.ApprovalRepository
		domain.AuditOutboxRepository
	}
	if dsn := os.Getenv("DATABASE_URL"); dsn != "" {
		poolConfig, err = dbpool.ParseEnv(os.LookupEnv)
		if err != nil {
			log.Fatalf("workflow-service: database pool configuration: %v", err)
		}
		poolDB, err = infrastructure.OpenPostgres(context.Background(), dsn, poolConfig)
		if err != nil {
			log.Fatalf("workflow-service: postgres: %v", err)
		}
		store = infrastructure.NewPostgresStore(poolDB)
		log.Printf("workflow-service: using PostgreSQL at %s", redactDSN(dsn))
	} else {
		store = infrastructure.NewMemoryStore()
		log.Printf("workflow-service: DATABASE_URL not set, using in-memory storage (development/test only)")
	}

	audit := &infrastructure.AuditHTTPClient{BaseURL: auditService.BaseURL, Client: auditService.Client}
	users := &infrastructure.UserDirectoryHTTPClient{BaseURL: authentication.BaseURL, Client: authentication.Client}
	authorizer := &infrastructure.AuthorizationHTTPClient{BaseURL: authorization.BaseURL, Client: authorization.Client}
	svc := application.NewHierarchyService(store, users, authorizer, audit)
	approvals := application.NewApprovalService(store, store, users, authorizer, audit)
	dispatcher := application.NewAuditOutboxDispatcher(store, audit)
	expiryWorker := application.NewApprovalExpiryWorker(approvals)
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go dispatcher.Run(ctx)
	go expiryWorker.Run(ctx)

	srv := interfaces.NewHTTPServer(svc).WithApprovalService(approvals)
	if poolDB != nil {
		srv.WithMetrics(dbpool.MetricsHandler("workflow-service", poolDB, poolConfig))
		log.Printf("workflow-service: PostgreSQL pool max_open=%d max_idle=%d", poolConfig.MaxOpenConns, poolConfig.MaxIdleConns)
	}
	log.Printf("workflow-service listening on %s", listen)
	if err := rt.ListenAndServe(listen, srv.Routes(), interfaces.CallerRules()); err != nil {
		log.Fatalf("workflow-service: %v", err)
	}
}

func env(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func redactDSN(dsn string) string {
	if at := strings.LastIndex(dsn, "@"); at >= 0 {
		return "***@" + dsn[at+1:]
	}
	return dsn
}

func main() {
	root := command.NewServiceCommand("workflow-service", runService)
	// The healthcheck of the distroless image (deploy/docker-compose): probe the running service
	// under its own identity, so dependent services can wait for readiness.
	root.AddCommand(command.NewProbeCommand(func(ctx context.Context, port int, path string) error {
		return mtls.ProbeSelf(ctx, mtls.WorkflowService, port, path)
	}))
	if err := root.Execute(); err != nil {
		log.Fatalf("workflow-service: %v", err)
	}
}
