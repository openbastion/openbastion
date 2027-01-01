// Command api-gateway runs the API Gateway (docs/architecture/system-overview.md) — the single
// public entry point in front of Authentication and Session Broker.
//
// SANDBOX NOTE: serves HTTP/JSON, same as every other service in this
// project — see /NOTES_SANDBOX.md. This is arguably the one service
// where that's simply correct rather than a stand-in: the Gateway is
// documented as an HTTP/gRPC edge in the first place (docs/architecture/system-overview.md).
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/openbastion/openbastion/pkg/buildinfo"
	"github.com/openbastion/openbastion/pkg/command"
	"github.com/openbastion/openbastion/pkg/dbpool"
	"github.com/openbastion/openbastion/pkg/migrate"
	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/services/access/api-gateway/internal/application"
	"github.com/openbastion/openbastion/services/access/api-gateway/internal/infrastructure"
	"github.com/openbastion/openbastion/services/access/api-gateway/internal/interfaces"
)

func mustEnv(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// boundedIntEnv reads a whole number between min and max. Anything else — a word,
// zero, a negative, a number above the maximum — stops the Gateway: there is no
// value that means "no limit", and a typo must not select one.
func boundedIntEnv(name string, def, min, max int) int {
	v := os.Getenv(name)
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < min || n > max {
		log.Fatalf("api-gateway: %s must be a number between %d and %d, got %q", name, min, max, v)
	}
	return n
}

func runService() {
	// The version it was built as (ADR-0063): the first line of its log.
	log.Printf("api-gateway %s", buildinfo.String())
	// Mutual TLS is required unless INTERNAL_TLS=disabled (ADR-0010). The Gateway
	// has an identity for what it calls; what calls it — users — does not.
	rt, err := mtls.Setup(mtls.APIGateway)
	if err != nil {
		log.Fatalf("%v", err)
	}

	public, err := mtls.PublicFromEnv(os.Getenv)
	if err != nil {
		log.Fatalf("api-gateway: %v", err)
	}

	port := mustEnv("PORT", "8080")
	authenticationURL := mustEnv("AUTHENTICATION_URL", rt.DefaultAddress(mtls.Authentication, "127.0.0.1:8086"))
	sessionBrokerURL := mustEnv("SESSION_BROKER_URL", rt.DefaultAddress(mtls.SessionBroker, "127.0.0.1:8084"))
	vaultURL := mustEnv("VAULT_URL", rt.DefaultAddress(mtls.PasswordVault, "127.0.0.1:8081"))
	authorizationURL := mustEnv("AUTHORIZATION_URL", rt.DefaultAddress(mtls.Authorization, "127.0.0.1:8083"))
	workflowServiceURL := mustEnv("WORKFLOW_SERVICE_URL", rt.DefaultAddress(mtls.WorkflowService, "127.0.0.1:8091"))
	commandRecorderURL := mustEnv("COMMAND_RECORDER_URL", rt.DefaultAddress(mtls.CommandRecorder, "127.0.0.1:8087"))
	auditURL := mustEnv("AUDIT_URL", rt.DefaultAddress(mtls.AuditService, "127.0.0.1:8082"))
	videoRecorderGRPCURL := mustEnv("VIDEO_RECORDER_GRPC_URL", rt.DefaultGRPCAddress(mtls.VideoRecorder, "127.0.0.1:8089"))
	videoRecorderClient, err := infrastructure.NewVideoRecorderGRPCClient(rt, videoRecorderGRPCURL)
	if err != nil {
		log.Fatalf("api-gateway: Video Recorder client: %v", err)
	}

	// Personal snippets are stored in the Gateway's own database (ADR-0203). When
	// DATABASE_URL is absent the API remains unavailable rather than falling back to
	// process-local or browser storage.
	var snippetStore interfaces.SnippetStore
	if dsn := os.Getenv("DATABASE_URL"); dsn != "" {
		poolConfig, err := dbpool.ParseEnv(os.LookupEnv)
		if err != nil {
			log.Fatalf("api-gateway: database pool configuration: %v", err)
		}
		dbContext, cancelDB := context.WithTimeout(context.Background(), 30*time.Second)
		snippetDB, err := infrastructure.OpenSnippetPostgres(dbContext, dsn, poolConfig)
		cancelDB()
		if errors.Is(err, migrate.ErrOtherInstallation) {
			log.Fatalf("api-gateway: %v — refusing to start", err) // names two installations, nothing of the DSN
		}
		if err != nil {
			log.Fatalf("api-gateway: PostgreSQL connection or schema migration failed")
		}
		defer snippetDB.Close()
		snippetStore = infrastructure.NewPostgresSnippetStore(snippetDB)
		log.Printf("api-gateway: personal snippets use PostgreSQL (pool max_open=%d max_idle=%d)", poolConfig.MaxOpenConns, poolConfig.MaxIdleConns)
	} else {
		log.Printf("api-gateway: DATABASE_URL not set; personal snippets are unavailable")
	}

	// One HTTP client for the HTTP upstreams, each known by the identity it must
	// answer with: the Gateway forwards a user's request, and a user's identity
	// header, only to the service it is meant for.
	peers := []mtls.Peer{
		{URL: authenticationURL, Service: mtls.Authentication},
		{URL: sessionBrokerURL, Service: mtls.SessionBroker},
		{URL: vaultURL, Service: mtls.PasswordVault},
		{URL: authorizationURL, Service: mtls.Authorization},
		{URL: workflowServiceURL, Service: mtls.WorkflowService},
		{URL: commandRecorderURL, Service: mtls.CommandRecorder},
		{URL: auditURL, Service: mtls.AuditService},
	}
	// Remote sites (ADR-0250): unset, this installation has none.
	agentControlURL := os.Getenv("AGENT_CONTROL_URL")
	if agentControlURL != "" {
		peers = append(peers, mtls.Peer{URL: agentControlURL, Service: mtls.AgentControl})
	}
	// The hosts a Security Agent watches (ADR-0251): unset, this installation watches none.
	hostTelemetryURL := os.Getenv("HOST_TELEMETRY_URL")
	if hostTelemetryURL != "" {
		peers = append(peers, mtls.Peer{URL: hostTelemetryURL, Service: mtls.HostTelemetry})
	}
	upstreams, err := rt.Client(peers...)
	if err != nil {
		log.Fatalf("api-gateway: %v", err)
	}
	// What the URLs of its requests begin with: a peer on a Unix socket has a name of its own (ADR-0235).
	origin := func(address, service string) string {
		o, err := rt.Origin(mtls.Peer{URL: address, Service: service})
		if err != nil {
			log.Fatalf("api-gateway: %v", err)
		}
		return o
	}
	authenticationOrigin := origin(authenticationURL, mtls.Authentication)

	authClient := &infrastructure.AuthenticationHTTPClient{BaseURL: authenticationOrigin, Client: upstreams}
	// Per client address (ADR-0015), before the token is looked at. Behind a reverse
	// proxy the "client address" is the one TRUSTED_PROXY_CIDRS lets the Gateway read
	// from X-Forwarded-For; when it is empty, or NoProxy, it is the peer's, which for everybody
	// is the proxy's.
	//   - login: a burst of 5, then ONE a minute. Deliberately much stricter than the
	//     rest, since login is the one endpoint reachable without already holding a
	//     token; this is what it has always done, whatever its comment said.
	//   - authenticated traffic: a burst of 60, then 60 a minute. (It used to be
	//     NewRateLimiter(60, time.Minute): a burst of 60 and then ONE per minute.)
	// The defaults are those; a value can be changed, never switched off.
	trust, err := application.ParseTrustedProxies(os.Getenv("TRUSTED_PROXY_CIDRS"))
	if err != nil {
		log.Fatalf("api-gateway: TRUSTED_PROXY_CIDRS cannot be used: %v", err)
	}
	loginBurst := boundedIntEnv("CLIENT_LOGIN_BURST", application.DefaultLoginBurst, 1, application.MaxLoginBurst)
	loginRate := boundedIntEnv("CLIENT_LOGIN_RATE_PER_MINUTE", application.DefaultLoginRatePerMinute, 1, application.MaxLoginRatePerMinute)
	requestBurst := boundedIntEnv("CLIENT_REQUEST_BURST", application.DefaultClientRequestBurst, 1, application.MaxClientRequestBurst)
	requestRate := boundedIntEnv("CLIENT_REQUEST_RATE_PER_MINUTE", application.DefaultClientRequestRatePerMinute, 1, application.MaxClientRequestRatePerMinute)
	requestLimiter := application.NewClientRequestLimiter(requestBurst, requestRate)
	loginLimiter := application.NewLoginLimiter(loginBurst, loginRate)

	// Per verified user, on POST /sessions only (ADR-0014): what bounds the rows and
	// the audit events a user can make the Broker write by being refused.
	sessionBurst := boundedIntEnv("SESSION_REQUEST_BURST", application.DefaultSessionBurst, 1, application.MaxSessionBurst)
	sessionRate := boundedIntEnv("SESSION_REQUEST_RATE_PER_MINUTE", application.DefaultSessionRatePerMinute, 1, application.MaxSessionRatePerMinute)

	// Per verified user, on approve, reject, connect (ADR-0016) and terminate (ADR-0017): the
	// session actions that write — an audit event, a Vault scope, a proxy ticket — on every call.
	actionBurst := boundedIntEnv("SESSION_ACTION_BURST", application.DefaultSessionActionBurst, 1, application.MaxSessionActionBurst)
	actionRate := boundedIntEnv("SESSION_ACTION_RATE_PER_MINUTE", application.DefaultSessionActionRatePerMinute, 1, application.MaxSessionActionRatePerMinute)
	scimBurst := boundedIntEnv("SCIM_REQUEST_BURST", application.DefaultSCIMBurst, 1, application.MaxSCIMBurst)
	scimRate := boundedIntEnv("SCIM_REQUEST_RATE_PER_MINUTE", application.DefaultSCIMRatePerMinute, 1, application.MaxSCIMRatePerMinute)
	vaultActionBurst := boundedIntEnv("VAULT_ACCOUNT_ACTION_BURST", application.DefaultVaultAccountActionBurst, 1, application.MaxVaultAccountActionBurst)
	vaultActionRate := boundedIntEnv("VAULT_ACCOUNT_ACTION_RATE_PER_MINUTE", application.DefaultVaultAccountActionRatePerMinute, 1, application.MaxVaultAccountActionRatePerMinute)

	screenCookieSecure := true
	switch os.Getenv("SCREEN_ATTACH_COOKIE_SECURE") {
	case "", "true":
	case "false":
		if rt.Enabled() {
			log.Fatal("api-gateway: SCREEN_ATTACH_COOKIE_SECURE=false is permitted only with INTERNAL_TLS=disabled for local development")
		}
		screenCookieSecure = false
	default:
		log.Fatal("api-gateway: SCREEN_ATTACH_COOKIE_SECURE must be true (default) or false (development only)")
	}
	srv := interfaces.NewGatewayServer(authClient, requestLimiter, loginLimiter, authenticationOrigin, origin(sessionBrokerURL, mtls.SessionBroker), origin(vaultURL, mtls.PasswordVault),
		origin(authorizationURL, mtls.Authorization), origin(commandRecorderURL, mtls.CommandRecorder)).
		WithHTTPClient(upstreams).
		WithScreenAttach(&infrastructure.ScreenWebSocketDialer{Runtime: rt}, screenCookieSecure).
		WithWorkbench(&infrastructure.WorkbenchDialer{Runtime: rt}).
		WithScreenOrigins(screenOrigins(os.Getenv("SCREEN_ALLOWED_ORIGINS"))).
		WithSessionRequestLimiter(application.NewSessionRequestLimiter(sessionBurst, sessionRate)).
		WithSessionActionLimiter(application.NewSessionActionLimiter(actionBurst, actionRate)).
		WithVaultAccountActionLimiter(application.NewVaultAccountActionLimiter(vaultActionBurst, vaultActionRate)).
		WithSCIMLimiter(application.NewSCIMLimiter(scimBurst, scimRate)).
		WithProxyTrust(trust).
		WithVideoRecorderClient(videoRecorderClient).
		WithAuditServiceURL(origin(auditURL, mtls.AuditService)).
		WithWorkflowServiceURL(origin(workflowServiceURL, mtls.WorkflowService)).
		WithSnippetStore(snippetStore)
	if agentControlURL != "" {
		srv.WithAgentControlURL(origin(agentControlURL, mtls.AgentControl))
		log.Printf("api-gateway: remote sites are administered through agent-control at %s", agentControlURL)
	}
	if hostTelemetryURL != "" {
		srv.WithHostTelemetryURL(origin(hostTelemetryURL, mtls.HostTelemetry))
		log.Printf("api-gateway: watched hosts are read through host-telemetry at %s", hostTelemetryURL)
	}

	// The screens and the workbenches: in memory for one Gateway, in Redis for several (ADR-0241 §16).
	// Redis chosen and not usable stops the start; there is no way back to memory.
	switch os.Getenv("WEB_SCREEN_ATTACH_STORE") {
	case "", "memory":
		log.Printf("api-gateway: screens and database workbenches keep their attachments in this process's memory: run ONE Gateway, or set WEB_SCREEN_ATTACH_STORE=redis")
	case "redis":
		redisConfig, err := infrastructure.LoadScreenAttachRedisConfig(os.Getenv)
		if err != nil {
			log.Fatalf("api-gateway: screen attach Redis configuration: %v", err)
		}
		redisClient, err := infrastructure.NewSSHTerminalRedisClient(context.Background(), redisConfig)
		if err != nil {
			log.Fatalf("api-gateway: screen attach Redis connection unavailable (TLS/mTLS or ACL verification failed)")
		}
		defer redisClient.Close()
		screens, workbenches, err := infrastructure.NewScreenAttachRedisStores(redisClient, redisConfig)
		if err != nil {
			log.Fatalf("api-gateway: screen attach Redis store: %v", err)
		}
		for _, store := range []*infrastructure.ScreenAttachRedisStore{screens, workbenches} {
			verifyCtx, verifyCancel := context.WithTimeout(context.Background(), 3*time.Second)
			err := store.Verify(verifyCtx)
			verifyCancel()
			if err != nil {
				log.Fatalf("api-gateway: screen attach Redis script/ACL preflight failed: %v", err)
			}
		}
		srv.WithAttachStores(screens, workbenches)
		log.Printf("api-gateway: screens and database workbenches share their attachments through Redis")
	default:
		log.Fatalf("api-gateway: invalid WEB_SCREEN_ATTACH_STORE %q (expected memory or redis)", os.Getenv("WEB_SCREEN_ATTACH_STORE"))
	}

	// Shadow app-ticket state is isolated from SSH terminal state and shared across
	// Gateway replicas when Redis is selected. Production never falls back to memory.
	switch os.Getenv("WEB_SHADOW_ATTACH_STORE") {
	case "", "disabled":
	case "memory":
		if !allowInMemoryWebSSHTerminal(os.Getenv("OPENBASTION_ENV"), "memory") {
			log.Fatal("api-gateway: WEB_SHADOW_ATTACH_STORE=memory is permitted only with OPENBASTION_ENV=test|development")
		}
		log.Printf("api-gateway: WARNING Shadow attach uses process-local memory; test/development only, never for HA or production")
		srv.WithShadowAttach(&infrastructure.ScreenWebSocketDialer{Runtime: rt}, infrastructure.NewShadowAttachRegistry(), screenCookieSecure)
	case "redis":
		redisConfig, err := infrastructure.LoadShadowAttachRedisConfig(os.Getenv)
		if err != nil {
			log.Fatalf("api-gateway: Shadow Redis configuration is incomplete or invalid")
		}
		redisClient, err := infrastructure.NewShadowAttachRedisClient(context.Background(), redisConfig)
		if err != nil {
			log.Fatalf("api-gateway: Shadow Redis connection unavailable (TLS/mTLS or ACL verification failed)")
		}
		redisStore, err := infrastructure.NewShadowAttachRedisStore(redisClient, redisConfig)
		if err != nil {
			_ = redisClient.Close()
			log.Fatalf("api-gateway: Shadow Redis store configuration is invalid")
		}
		verifyCtx, verifyCancel := context.WithTimeout(context.Background(), 3*time.Second)
		err = redisStore.Verify(verifyCtx)
		verifyCancel()
		if err != nil {
			_ = redisClient.Close()
			log.Fatalf("api-gateway: Shadow Redis Lua/ACL preflight failed")
		}
		defer redisClient.Close()
		srv.WithShadowAttach(&infrastructure.ScreenWebSocketDialer{Runtime: rt}, redisStore, screenCookieSecure)
	default:
		log.Fatalf("api-gateway: invalid WEB_SHADOW_ATTACH_STORE %q (expected disabled, memory, or redis)", os.Getenv("WEB_SHADOW_ATTACH_STORE"))
	}

	// Takeover browser tickets use a separate shared registry, Redis namespace, ACL identity
	// and encryption key. The route is disabled by default (ADR-0206; docs/administration/session-takeover.md).
	switch os.Getenv("WEB_TAKEOVER_ATTACH_STORE") {
	case "", "disabled":
	case "memory":
		if !allowInMemoryWebSSHTerminal(os.Getenv("OPENBASTION_ENV"), "memory") {
			log.Fatal("api-gateway: WEB_TAKEOVER_ATTACH_STORE=memory is permitted only with OPENBASTION_ENV=test|development")
		}
		log.Printf("api-gateway: WARNING takeover attach uses process-local memory; test/development only, never for HA or production")
		srv.WithTakeoverAttach(&infrastructure.ScreenWebSocketDialer{Runtime: rt}, infrastructure.NewShadowAttachRegistry(), screenCookieSecure)
	case "redis":
		redisConfig, err := infrastructure.LoadTakeoverAttachRedisConfig(os.Getenv)
		if err != nil {
			log.Fatalf("api-gateway: takeover Redis configuration is incomplete or invalid")
		}
		redisClient, err := infrastructure.NewSSHTerminalRedisClient(context.Background(), redisConfig)
		if err != nil {
			log.Fatalf("api-gateway: takeover Redis connection unavailable (TLS/mTLS or ACL verification failed)")
		}
		redisStore, err := infrastructure.NewShadowAttachRedisStore(redisClient, redisConfig)
		if err != nil {
			_ = redisClient.Close()
			log.Fatalf("api-gateway: takeover Redis store configuration is invalid")
		}
		verifyCtx, verifyCancel := context.WithTimeout(context.Background(), 3*time.Second)
		err = redisStore.Verify(verifyCtx)
		verifyCancel()
		if err != nil {
			_ = redisClient.Close()
			log.Fatalf("api-gateway: takeover Redis Lua/ACL preflight failed")
		}
		defer redisClient.Close()
		srv.WithTakeoverAttach(&infrastructure.ScreenWebSocketDialer{Runtime: rt}, redisStore, screenCookieSecure)
	default:
		log.Fatalf("api-gateway: invalid WEB_TAKEOVER_ATTACH_STORE %q (expected disabled, memory, or redis)", os.Getenv("WEB_TAKEOVER_ATTACH_STORE"))
	}

	// Browser SFTP is an independent opt-in layered on the browser SSH attachment.
	sftpEnabled, sftpErr := browserSSHSFTPEnabled(os.Getenv("WEB_SSH_SFTP_ENABLED"), os.Getenv("WEB_SSH_TERMINAL_ENABLED"))
	if sftpErr != nil {
		log.Fatalf("api-gateway: %v", sftpErr)
	}

	// Browser SSH remains disabled unless an operator explicitly enables the ADR-0201 route.
	switch os.Getenv("WEB_SSH_TERMINAL_ENABLED") {
	case "", "false":
	case "true":
		storeMode := os.Getenv("WEB_SSH_TERMINAL_STORE")
		switch storeMode {
		case "memory":
			if !allowInMemoryWebSSHTerminal(os.Getenv("OPENBASTION_ENV"), storeMode) {
				log.Fatal("api-gateway: the in-memory SSH terminal store is permitted only with OPENBASTION_ENV=test|development")
			}
			log.Printf("api-gateway: WARNING SSH Web terminal uses the process-local memory store; test/development only, never for HA or production")
		case "redis":
			redisConfig, err := infrastructure.LoadSSHTerminalRedisConfig(os.Getenv)
			if err != nil {
				log.Fatalf("api-gateway: SSH terminal Redis configuration: %v", err)
			}
			redisClient, err := infrastructure.NewSSHTerminalRedisClient(context.Background(), redisConfig)
			if err != nil {
				log.Fatalf("api-gateway: SSH terminal Redis connection unavailable (TLS/mTLS or ACL verification failed)")
			}
			redisStore, err := infrastructure.NewSSHTerminalRedisStore(redisClient, redisConfig)
			if err != nil {
				_ = redisClient.Close()
				log.Fatalf("api-gateway: SSH terminal Redis store configuration: %v", err)
			}
			verifyCtx, verifyCancel := context.WithTimeout(context.Background(), 3*time.Second)
			err = redisStore.Verify(verifyCtx)
			verifyCancel()
			if err != nil {
				_ = redisClient.Close()
				log.Fatalf("api-gateway: SSH terminal Redis script/ACL/PubSub preflight failed")
			}
			instance := strings.TrimSpace(os.Getenv("POD_NAME"))
			if instance == "" {
				instance = strings.TrimSpace(os.Getenv("HOSTNAME"))
			}
			if instance == "" {
				instance, _ = os.Hostname()
			}
			owner, ownerErr := infrastructure.NewSSHTerminalOwner(instance)
			if ownerErr != nil {
				_ = redisClient.Close()
				log.Fatalf("api-gateway: SSH terminal process owner identity: %v", ownerErr)
			}
			defer redisClient.Close()
			monitorCtx, stopMonitor := context.WithCancel(context.Background())
			srv.WithSSHTerminalSessionStore(redisStore).WithSSHTerminalOwner(owner).WithSSHTerminalActiveLease(redisConfig.ActiveLease).WithSSHTerminalRedisMonitor(monitorCtx, redisStore, owner)
			defer srv.WaitSSHTerminalRedisMonitor()
			defer stopMonitor()
		default:
			log.Fatal("api-gateway: WEB_SSH_TERMINAL_ENABLED=true requires WEB_SSH_TERMINAL_STORE=redis (or explicit memory for test/development)")
		}
		srv.WithSSHTerminalAttach(&infrastructure.SSHTerminalWebSocketDialer{Runtime: rt}, screenCookieSecure)
	default:
		log.Fatal("api-gateway: WEB_SSH_TERMINAL_ENABLED must be true or false")
	}

	srv.WithSSHSFTPEnabled(sftpEnabled)

	// The Admin UI (ADR-0036), same origin as the API: served only when given.
	if dir := os.Getenv("ADMIN_UI_DIR"); dir != "" {
		ui, err := interfaces.NewUIHandler(dir)
		if err != nil {
			log.Fatalf("api-gateway: ADMIN_UI_DIR: %v — refusing to start", err)
		}
		srv.WithUI(ui)
		log.Printf("api-gateway: the Admin UI is served under /ui/ from %s (strict content security policy)", dir)
	} else {
		log.Printf("api-gateway: no Admin UI (ADMIN_UI_DIR unset)")
	}
	// The User Portal (ADR-0075 § 7), same origin and same policy: served only when given — an
	// application that is not configured is not served.
	if dir := os.Getenv("USER_PORTAL_DIR"); dir != "" {
		portal, err := interfaces.NewPortalHandler(dir)
		if err != nil {
			log.Fatalf("api-gateway: USER_PORTAL_DIR: %v — refusing to start", err)
		}
		srv.WithPortal(portal)
		log.Printf("api-gateway: the User Portal is served under /portal/ from %s (strict content security policy)", dir)
	} else {
		log.Printf("api-gateway: no User Portal (USER_PORTAL_DIR unset)")
	}

	if public != nil {
		log.Printf("api-gateway listening on :%s over TLS (certificate valid until %s, read again from %s and %s)", port,
			public.NotAfter().UTC().Format(time.RFC3339), mtls.PublicCertVariable, mtls.PublicKeyVariable)
	} else {
		log.Printf("api-gateway listening on :%s in plain HTTP: whatever is between the reverse proxy and here can read the sessions of people; set %s and %s to encrypt it (ADR-0241)", port, mtls.PublicCertVariable, mtls.PublicKeyVariable)
	}
	log.Printf("  -> authentication:  %s", authenticationURL)
	log.Printf("  -> session-broker:  %s", sessionBrokerURL)
	log.Printf("  -> vault:           %s", vaultURL)
	log.Printf("  -> authorization:   %s", authorizationURL)
	log.Printf("  -> workflow-service: %s", workflowServiceURL)
	log.Printf("  -> command-recorder: %s", commandRecorderURL)
	log.Printf("  -> audit-service:    %s", auditURL)
	log.Printf("  -> video-recorder (gRPC): %s", videoRecorderGRPCURL)
	log.Printf("  POST /sessions: at most %d at once per user, then %d per minute (this process only; a request refused for it never reaches the Broker)", sessionBurst, sessionRate)
	log.Printf("  approve, reject, connect, terminate: at most %d at once per user, then %d per minute, one budget for the four, not that of POST /sessions (this process only; an action refused for it never reaches the Broker)", actionBurst, actionRate)
	log.Printf("  PUT /vault/accounts/{id}/approval: at most %d at once per user, then %d per minute (this process only; an action refused for it never reaches the Vault)", vaultActionBurst, vaultActionRate)
	if entries := trust.Entries(); len(entries) > 0 {
		log.Printf("  client address: X-Forwarded-For is believed only from %s, read from the right up to the first address that is not one of them; from any other peer it is ignored", strings.Join(entries, ", "))
	} else if trust.Declared() {
		log.Printf("  client address: the address of the peer (TRUSTED_PROXY_CIDRS says there is no reverse proxy)")
	} else {
		log.Printf("  client address: not sure, so not given to the conditions of access: a policy that names a network gives nothing until TRUSTED_PROXY_CIDRS lists the reverse proxies, or says %s (ADR-0236)", application.NoProxy)
		log.Printf("  client address: the address of the peer (TRUSTED_PROXY_CIDRS is not set): behind a reverse proxy, every user then shares one bucket of the limits below")
	}
	log.Printf("  /scim/v2/: at most %d at once per client address, then %d per minute (this process only)", scimBurst, scimRate)
	log.Printf("  per client address: login %d at once, then %d per minute; authenticated requests %d at once, then %d per minute (this process only)", loginBurst, loginRate, requestBurst, requestRate)
	// The public listener: its clients are users with bearer tokens, and no certificate is asked of them.
	serveErr := rt.ServePublic(":"+port, srv.Routes(), public)
	if closeErr := videoRecorderClient.Close(); closeErr != nil {
		log.Printf("api-gateway: closing Video Recorder connection: %v", closeErr)
	}
	if serveErr != nil {
		log.Fatal(serveErr)
	}
}

// main dispatches the common version command before entering the service lifecycle.
func main() {
	if err := command.NewServiceCommand("api-gateway", runService).Execute(); err != nil {
		log.Fatalf("api-gateway: %v", err)
	}
}

// screenOrigins reads SCREEN_ALLOWED_ORIGINS, host patterns separated by commas. Empty: the
// Gateway's own origin only. An empty item is a typing mistake that must not widen anything.
func screenOrigins(value string) []string {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	var patterns []string
	for _, part := range strings.Split(value, ",") {
		pattern := strings.TrimSpace(part)
		if pattern == "" || pattern == "*" {
			log.Fatalf("api-gateway: SCREEN_ALLOWED_ORIGINS must name origins, got %q", value)
		}
		patterns = append(patterns, pattern)
	}
	return patterns
}

// browserSSHSFTPEnabled requires both an explicit SFTP opt-in and the browser SSH
// attachment infrastructure. SFTP is never enabled implicitly with the terminal.
func browserSSHSFTPEnabled(value, terminalValue string) (bool, error) {
	switch value {
	case "", "false":
		return false, nil
	case "true":
		if terminalValue != "true" {
			return false, fmt.Errorf("WEB_SSH_SFTP_ENABLED=true requires WEB_SSH_TERMINAL_ENABLED=true")
		}
		return true, nil
	default:
		return false, fmt.Errorf("WEB_SSH_SFTP_ENABLED must be true or false")
	}
}

// allowInMemoryWebSSHTerminal is deliberately an explicit test/development opt-in.
// A production Gateway must never silently fall back from Redis to process memory.
func allowInMemoryWebSSHTerminal(environment, store string) bool {
	return store == "memory" && (environment == "test" || environment == "development")
}
