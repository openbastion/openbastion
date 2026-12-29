// Command session-broker runs the Session Broker (docs/architecture/system-overview.md) — the
// orchestrator that never sees a secret (ADR-0003).
//
// SANDBOX NOTE: serves HTTP/JSON rather than gRPC — see /NOTES_SANDBOX.md.
package main

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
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
	"github.com/openbastion/openbastion/pkg/webhook"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/application"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/infrastructure"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/interfaces"
)

func mustEnv(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// boundedIntEnv reads a number that has a default and bounds. Anything else — not a number,
// zero, a negative, above the maximum — stops the Broker: there is no value that means
// "unlimited" or "off", and a typo must not select one.
func boundedIntEnv(name string, def, min, max int) int {
	v := os.Getenv(name)
	if v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < min || n > max {
		log.Fatalf("session-broker: %s must be a number between %d and %d, got %q", name, min, max, v)
	}
	return n
}

func runService() {
	// The version it was built as (ADR-0063): the first line of its log.
	log.Printf("session-broker %s", buildinfo.String())
	// Mutual TLS is required unless INTERNAL_TLS=disabled (ADR-0010).
	rt, err := mtls.Setup(mtls.SessionBroker)
	if err != nil {
		log.Fatalf("%v", err)
	}

	listen, err := rt.ListenFromEnv("8084")
	if err != nil {
		log.Fatalf("%v", err)
	}
	authzURL := mustEnv("AUTHORIZATION_URL", rt.DefaultAddress(mtls.Authorization, "127.0.0.1:8083"))
	authenticationURL := mustEnv("AUTHENTICATION_URL", rt.DefaultAddress(mtls.Authentication, "127.0.0.1:8086"))
	vaultURL := mustEnv("VAULT_URL", rt.DefaultAddress(mtls.PasswordVault, "127.0.0.1:8081"))
	auditURL := mustEnv("AUDIT_URL", rt.DefaultAddress(mtls.AuditService, "127.0.0.1:8082"))
	workflowURL := mustEnv("WORKFLOW_SERVICE_URL", rt.DefaultAddress(mtls.WorkflowService, "127.0.0.1:8091"))
	sshProxyURLs := proxyURLsFor(rt, mtls.SSHProxy, "SSH_PROXY_URLS", "SSH_PROXY_URL", rt.DefaultAddress(mtls.SSHProxy, "127.0.0.1:8085"))
	vncProxyURLs := proxyURLsFor(rt, mtls.RDPVNCProxy, "RDP_VNC_PROXY_URLS", "RDP_VNC_PROXY_URL", rt.DefaultAddress(mtls.RDPVNCProxy, "127.0.0.1:8090"))
	databaseProxyURLs := proxyURLsFor(rt, mtls.DatabaseProxy, "DATABASE_PROXY_URLS", "DATABASE_PROXY_URL", rt.DefaultAddress(mtls.DatabaseProxy, "127.0.0.1:8092"))
	kubernetesProxyURLs := proxyURLsFor(rt, mtls.KubernetesProxy, "KUBERNETES_PROXY_URLS", "KUBERNETES_PROXY_URL", rt.DefaultAddress(mtls.KubernetesProxy, "127.0.0.1:8093"))

	var poolDB *sql.DB
	var poolConfig dbpool.Config
	var store domain.SessionRepository
	var reevaluations domain.ReevaluationRepository
	var pgStore *infrastructure.PostgresStore
	var previousKeys []domain.MetadataKey
	if dsn := os.Getenv("DATABASE_URL"); dsn != "" {
		// ADR-0116: every row is signed under a key PostgreSQL never holds. Read before the database
		// is opened: without it, nothing is written.
		current, previous, err := metadataKeys()
		previousKeys = previous
		if err != nil {
			log.Fatalf("session-broker: %v", err)
		}
		ctx := context.Background()
		config, err := dbpool.ParseEnv(os.LookupEnv)
		if err != nil {
			log.Fatalf("session-broker: database pool configuration: %v", err)
		}
		db, err := infrastructure.OpenPostgresWithPoolConfig(ctx, dsn, config)
		if err != nil {
			log.Fatalf("postgres: %v", err)
		}
		poolDB, poolConfig = db, config
		pgStore = infrastructure.NewPostgresStore(db, current, previous...)
		store, reevaluations = pgStore, pgStore
		log.Printf("session-broker: session metadata signed under key %q (ADR-0116)", current.ID)
		log.Printf("session-broker: using PostgreSQL at %s", redactDSN(dsn))
	} else {
		memory := infrastructure.NewInMemoryStore()
		store, reevaluations = memory, memory
		log.Printf("session-broker: DATABASE_URL not set, using in-memory storage (dev/test only)")
	}

	// Each client is pinned to the identity of the one service it calls: the
	// Broker never hands a scope to anything but the Vault, nor a break-glass
	// flag to anything but the SSH Proxy (ADR-0009, ADR-0010).
	upstream := func(address, service string) mtls.Upstream {
		u, err := rt.Upstream(service, address)
		if err != nil {
			log.Fatalf("session-broker: %v", err)
		}
		return u
	}
	passwordVault, authentication := upstream(vaultURL, mtls.PasswordVault), upstream(authenticationURL, mtls.Authentication)
	authorization, auditService, workflowService := upstream(authzURL, mtls.Authorization), upstream(auditURL, mtls.AuditService), upstream(workflowURL, mtls.WorkflowService)
	authz := &infrastructure.AuthorizationHTTPClient{BaseURL: authorization.BaseURL, Client: authorization.Client}
	users := &infrastructure.UserDirectoryHTTPClient{BaseURL: authentication.BaseURL, Client: authentication.Client}
	mfaAction := &infrastructure.MFAActionClient{BaseURL: authentication.BaseURL, Client: authentication.Client}
	vault := &infrastructure.VaultAuthorizationHTTPClient{BaseURL: passwordVault.BaseURL, Client: passwordVault.Client}
	audit := &infrastructure.AuditHTTPClient{BaseURL: auditService.BaseURL, Client: auditService.Client}
	workflow := &infrastructure.WorkflowHTTPClient{BaseURL: workflowService.BaseURL, Client: workflowService.Client}
	if pgStore != nil {
		// ADR-0116 §3, §6: each committed change of a session's row moves its independent head in
		// the Audit Service, and is confirmed only once it has; every read a decision rests on
		// compares the row with that head.
		pgStore.WithAttestor(audit).WithHeads(audit)
	}
	accounts := &infrastructure.AccountLookupHTTPClient{BaseURL: passwordVault.BaseURL, Client: passwordVault.Client}
	// Every instance of the SSH proxy, each addressed directly and pinned to the proxy's
	// identity (ADR-0046): a ticket is issued by one, a revocation is asked of all.
	sshInstances := proxyInstances(sshProxyURLs, mtls.SSHProxy, upstream)
	sshPool, err := infrastructure.NewProxyPool(sshInstances)
	if err != nil {
		log.Fatalf("session-broker: SSH_PROXY_URLS: %v", err)
	}
	vncInstances := proxyInstances(vncProxyURLs, mtls.RDPVNCProxy, upstream)
	vncPool, err := infrastructure.NewProxyPool(vncInstances)
	if err != nil {
		log.Fatalf("session-broker: RDP_VNC_PROXY_URLS: %v", err)
	}
	databasePool, err := infrastructure.NewProxyPool(proxyInstances(databaseProxyURLs, mtls.DatabaseProxy, upstream))
	if err != nil {
		log.Fatalf("session-broker: DATABASE_PROXY_URLS: %v", err)
	}
	kubernetesPool, err := infrastructure.NewProxyPool(proxyInstances(kubernetesProxyURLs, mtls.KubernetesProxy, upstream))
	if err != nil {
		log.Fatalf("session-broker: KUBERNETES_PROXY_URLS: %v", err)
	}
	// RDP and VNC share the same RDP/VNC Proxy fleet. The protocol key remains
	// explicit so policy, audit and session metadata retain the negotiated protocol.
	proxy, err := infrastructure.NewProtocolProxyRouter(map[string]*infrastructure.ProxyPool{"ssh": sshPool, "rdp": vncPool, "vnc": vncPool, "postgresql": databasePool, "mysql": databasePool, "redis": databasePool, "mongodb": databasePool, "sqlserver": databasePool, "kubernetes": kubernetesPool})
	if err != nil {
		log.Fatalf("session-broker: proxy router: %v", err)
	}
	log.Printf("session-broker: proxy pools configured: SSH=%d, RDP=%d, VNC=%d, databases=%d, Kubernetes=%d", sshPool.Size(), vncPool.Size(), vncPool.Size(), databasePool.Size(), kubernetesPool.Size())

	svc := application.NewSessionBrokerService(store, authz, vault, audit, accounts, proxy, users).
		// A granted session ended: the Vault rotates the account if it is post_use (ADR-0037).
		WithAfterUseRotation(vault).
		WithMFAActionClient(mfaAction).
		// An operator's password, encrypted for the screen proxy (ADR-0133): its token goes there.
		WithPasteProxy(proxy).
		WithWorkflowApprovalClient(workflow)

	// Sessions and requests past their end are expired, once, and each expiry is written to
	// the audit (ADR-0034). Always on: an end is a fact, not an option.
	if pgStore != nil {
		metadataRotation(pgStore, len(previousKeys) > 0)
	}
	sweep := boundedIntEnv("SESSION_EXPIRY_SWEEP_SECONDS", 30, 1, 3600)
	go expireEvery(svc, time.Duration(sweep)*time.Second)
	if pgStore != nil {
		go attestEvery(infrastructure.NewAttestationSweep(pgStore, time.Minute), time.Duration(sweep)*time.Second)
	}
	ctx, stopWorkflowDispatch := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stopWorkflowDispatch()
	go svc.RunWorkflowDispatch(ctx)
	// An open session is reevaluated, and cut when the right that opened it is gone (ADR-0223).
	// Always on, like the expiry: a value out of bounds stops the Broker.
	seconds := func(d time.Duration) int { return int(d / time.Second) }
	reevaluate := boundedIntEnv("SESSION_REEVALUATION_SECONDS", seconds(application.DefaultReevaluationInterval),
		seconds(application.MinReevaluationInterval), seconds(application.MaxReevaluationInterval))
	grace := boundedIntEnv("SESSION_REEVALUATION_GRACE_SECONDS", seconds(application.DefaultReevaluationGrace),
		seconds(application.MinReevaluationGrace), seconds(application.MaxReevaluationGrace))
	svc.WithReevaluation(reevaluations, time.Duration(reevaluate)*time.Second, time.Duration(grace)*time.Second)
	go svc.RunReevaluation(ctx)
	log.Printf("session-broker: open sessions are reevaluated every %ds and cut when their right is gone; without an answer for %ds, ordinary sessions are cut too, break-glass ones are not (ADR-0223)", reevaluate, grace)
	if pgStore != nil {
		shadowAuditOutbox := application.NewShadowAuditOutboxDispatcher(pgStore, pgStore, audit)
		go shadowAuditOutbox.Run(ctx)
		log.Printf("session-broker: durable Shadow and takeover audit outbox enabled (at-least-once delivery)")
	}
	log.Printf("session-broker: sessions and requests past their end are expired every %ds, each expiry written to the audit", sweep)

	// What the refused reads of one user may write to the audit (ADR-0020): a burst, then a
	// steady rate. Read whether or not anyone is ever refused, so that a bad value is found
	// on the day it is written.
	svc.WithReadRefusalAudit(
		boundedIntEnv("SESSION_READ_AUDIT_BURST", application.DefaultReadAuditBurst, 1, application.MaxReadAuditBurst),
		boundedIntEnv("SESSION_READ_AUDIT_RATE_PER_MINUTE", application.DefaultReadAuditRatePerMinute, 1, application.MaxReadAuditRatePerMinute))
	readBurst, readRate := svc.ReadRefusalAudit()
	log.Printf("session-broker: the refusals of reads of a session are written to the audit per user: a burst of %d, then %d a minute (per process; a refusal is the same whatever the budget says)", readBurst, readRate)

	// Break-glass (ADR-0009) is off unless a limit is given: the maximum number of
	// minutes a break-glass session may last. A value that is not a number is an
	// error, not a quiet "off" — or worse, a quiet "on".
	breakGlassMax := 0
	if v := os.Getenv("BREAKGLASS_MAX_MINUTES"); v != "" {
		max, err := strconv.Atoi(v)
		if err != nil || max < 0 {
			log.Fatalf("session-broker: BREAKGLASS_MAX_MINUTES must be a number of minutes (0 disables break-glass), got %q", v)
		}
		breakGlassMax = max
		svc.WithBreakGlass(max)
	}

	// The double validation (ADR-0011) is required unless it is turned off by name:
	// anything else than the two known words is an error, so that a typo does not pick
	// a side — and it is read whether or not break-glass is on, so that a bad value
	// is found on the day it is written, not on the day break-glass is enabled.
	approvalWindow := application.DefaultBreakGlassApprovalWindow
	if v := os.Getenv("BREAKGLASS_APPROVAL_WINDOW_MINUTES"); v != "" {
		minutes, err := strconv.Atoi(v)
		if err != nil || minutes < 1 || minutes > 1440 {
			log.Fatalf("session-broker: BREAKGLASS_APPROVAL_WINDOW_MINUTES must be a number of minutes between 1 and 1440, got %q", v)
		}
		approvalWindow = time.Duration(minutes) * time.Minute
	}
	svc.WithBreakGlassApprovalWindow(approvalWindow)
	// How long a break-glass that is over may wait for its review before the alert (ADR-0193 §7).
	// There is no value for "never": a number out of range stops the start.
	reviewDue := application.DefaultBreakGlassReviewDue
	if v := os.Getenv("BREAKGLASS_REVIEW_DUE_HOURS"); v != "" {
		hours, err := strconv.Atoi(v)
		if err != nil || hours < 1 || hours > 720 {
			log.Fatalf("session-broker: BREAKGLASS_REVIEW_DUE_HOURS must be a number of hours between 1 and 720, got %q", v)
		}
		reviewDue = time.Duration(hours) * time.Hour
	}
	svc.WithBreakGlassReviewDue(reviewDue)
	log.Printf("session-broker: a break-glass not reviewed %s after its end is written to the audit as late, once (BREAKGLASS_REVIEW_DUE_HOURS, ADR-0193)", reviewDue)
	// How many requests one requester may have waiting (ADR-0013). There is no value
	// for "unlimited": a number out of range is a mistake to be found at start-up,
	// not a way to switch the protection off.
	maxPending := application.DefaultMaxPendingPerRequester
	if v := os.Getenv("BREAKGLASS_MAX_PENDING_PER_REQUESTER"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 100 {
			log.Fatalf("session-broker: BREAKGLASS_MAX_PENDING_PER_REQUESTER must be a number between 1 and 100, got %q", v)
		}
		maxPending = n
	}
	svc.WithMaxPendingPerRequester(maxPending)
	// RDP (ADR-0088): on unless said "false" (the owner's decision, 13 November 2026, once five
	// Windows targets were proven); only "true" and "false", anything else stops the service.
	rdpEnabled, err := switchFromEnv("RDP_ENABLED", os.Getenv("RDP_ENABLED"), true)
	if err != nil {
		log.Fatalf("session-broker: %v", err)
	}
	svc.WithRDP(rdpEnabled)
	log.Printf("session-broker: RDP sessions %s (RDP_ENABLED, ADR-0088)", map[bool]string{true: "can be connected", false: "are refused at connect"}[rdpEnabled])
	// The format of the ticket an account that requires approval asks for (ADR-0067). A
	// pattern that does not compile stops the service: a typo must not turn into the
	// default format, nor into refusing every request without saying why.
	ticketPattern, err := application.CompileTicketPattern(os.Getenv("APPROVAL_TICKET_PATTERN"))
	if err != nil {
		log.Fatalf("session-broker: %v", err)
	}
	svc.WithApprovalTicketPattern(ticketPattern)
	approvalRequired := true
	switch v := os.Getenv("BREAKGLASS_APPROVAL"); v {
	case "", "required":
	case "disabled":
		approvalRequired = false
		svc.WithoutBreakGlassApproval()
	default:
		log.Fatalf("session-broker: BREAKGLASS_APPROVAL must be %q (the default) or %q, got %q", "required", "disabled", v)
	}

	switch {
	case breakGlassMax > 0 && approvalRequired:
		log.Printf("session-broker: BREAK-GLASS ENABLED (at most %d minutes) — a request needs the approval of a second user, within %s, and a requester may have at most %d waiting; an approved session runs while the Command Recorder is down", breakGlassMax, approvalWindow, maxPending)
	case breakGlassMax > 0:
		log.Printf("session-broker: BREAK-GLASS ENABLED (at most %d minutes) WITHOUT APPROVAL (BREAKGLASS_APPROVAL=disabled) — a single actor with a policy on breakglass:account:* can obtain a session that runs while the Command Recorder is down", breakGlassMax)
	}

	// Who is told of a break-glass request (ADR-0012): nobody, unless a webhook is
	// given. The URL is a secret — it is checked here, and never written: a URL that
	// cannot be used stops the Broker, whose message does not repeat it, rather than
	// leaving approvers to believe they would be told.
	notifyChannel := ""
	notifySigned := false
	notifySecret := os.Getenv("BREAKGLASS_NOTIFY_SECRET")
	if os.Getenv("BREAKGLASS_NOTIFY_URL") == "" && notifySecret != "" {
		// A secret with nobody to sign for: the operator would believe a channel is
		// protected that does not exist. Never repeated, like the URL (ADR-0013).
		log.Fatalf("session-broker: BREAKGLASS_NOTIFY_SECRET is set but BREAKGLASS_NOTIFY_URL is not: there is nothing to sign")
	}
	if os.Getenv("BREAKGLASS_NOTIFY_URL") == "" && os.Getenv("BREAKGLASS_NOTIFY_FORMAT") != "" {
		log.Fatalf("session-broker: BREAKGLASS_NOTIFY_FORMAT is set but BREAKGLASS_NOTIFY_URL is not: there is no channel to shape for")
	}
	notifyFormat, err := webhook.ParseFormat(os.Getenv("BREAKGLASS_NOTIFY_FORMAT"))
	if err != nil {
		log.Fatalf("session-broker: BREAKGLASS_NOTIFY_FORMAT cannot be used: %v", err)
	}
	if v := os.Getenv("BREAKGLASS_NOTIFY_URL"); v != "" {
		n, err := infrastructure.NewWebhookNotifier(v)
		if err != nil {
			log.Fatalf("session-broker: BREAKGLASS_NOTIFY_URL cannot be used: %v", err)
		}
		n.WithFormat(notifyFormat)
		if notifySecret != "" {
			if _, err := n.WithSecret(notifySecret); err != nil {
				log.Fatalf("session-broker: BREAKGLASS_NOTIFY_SECRET cannot be used: %v", err)
			}
			notifySigned = true
		}
		svc.WithApprovalNotifier(n)
		notifyChannel = n.Where()
	}
	switch {
	case notifyChannel != "":
		signing := "not signed"
		if notifySigned {
			signing = "signed: " + infrastructure.WebhookSignatureHeader + " is a v1 HMAC-SHA256"
		}
		log.Printf("session-broker: break-glass notifications are sent to %s (format %s; %s; best effort; the rest of the URL is a secret and is not logged)", notifyChannel, notifyFormat, signing)
	case breakGlassMax > 0 && approvalRequired:
		log.Printf("session-broker: no notification channel (BREAKGLASS_NOTIFY_URL is not set): approvers have to look at GET /sessions?status=pending_approval")
	}
	srv := interfaces.NewHTTPServer(svc)
	takeoverEnabled, err := switchFromEnv("SESSION_TAKEOVER_ENABLED", os.Getenv("SESSION_TAKEOVER_ENABLED"), false)
	if err != nil {
		log.Fatalf("session-broker: %v", err)
	}
	if takeoverEnabled && pgStore == nil {
		log.Fatal("session-broker: SESSION_TAKEOVER_ENABLED=true requires the attested PostgreSQL session repository")
	}
	if pgStore != nil {
		// Shadow observation is enabled only with the durable, attested PostgreSQL repository.
		shadowSvc := application.NewShadowService(store, pgStore, accounts, authz, mfaAction, audit).WithProxy(proxy)
		srv.WithShadowService(shadowSvc)
		go shadowSvc.RunExpiry(ctx)
		go shadowSvc.RunLeaseRenewal(ctx)
		log.Printf("session-broker: ADR-0205 Shadow request, consent, closure callback and deadline reconciliation enabled (RDP/VNC only)")

		// ADR-0206: an administrator typing in someone else's session is opt-in, in every deployment.
		if takeoverEnabled {
			takeoverSvc := application.NewTakeoverService(store, pgStore, accounts, authz, mfaAction, audit).WithProxy(proxy)
			srv.WithTakeoverService(takeoverSvc)
			go takeoverSvc.RunExpiry(ctx)
			log.Printf("session-broker: ADR-0206 takeover service ENABLED (needs RDPVNC_TAKEOVER_ENABLED at the screen proxy and WEB_TAKEOVER_ATTACH_STORE at the Gateway)")
		} else {
			log.Printf("session-broker: ADR-0206 takeover DISABLED (SESSION_TAKEOVER_ENABLED=false; Broker routes fail closed with 503)")
		}
	}

	log.Printf("session-broker listening on %s (HTTP/JSON — see /NOTES_SANDBOX.md)", listen)
	log.Printf("  -> authorization: %s", authzURL)
	log.Printf("  -> authentication: %s (mTLS action step-up, a user's current roles)", authenticationURL)
	log.Printf("  -> vault:         %s", vaultURL)
	log.Printf("  -> audit:         %s", auditURL)
	log.Printf("  -> workflow:      %s", workflowURL)
	log.Printf("  -> ssh-proxy:     %s", strings.Join(sshProxyURLs, ", "))
	if poolDB != nil {
		pool := dbpool.MetricsHandler("session-broker", poolDB, poolConfig)
		srv.WithMetrics(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			pool.ServeHTTP(w, r)
			if r.Method == http.MethodGet {
				svc.WriteReevaluationMetrics(w)
			}
		}))
		log.Printf("session-broker: PostgreSQL pool max_open=%d max_idle=%d", poolConfig.MaxOpenConns, poolConfig.MaxIdleConns)
	}
	routes := srv.Routes()
	log.Fatal(rt.ListenAndServe(listen, routes, interfaces.CallerRules()))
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

// attestEvery attests the changes an outage of the Audit Service left behind (ADR-0234 §7), a batch a
// tick: after a long outage, they do not reach it all at once. A failure is written once per episode.
func attestEvery(sweep *infrastructure.AttestationSweep, every time.Duration) {
	failing := false
	for range time.Tick(every) {
		attested, err := sweep.Run(context.Background(), 200)
		if attested > 0 {
			log.Printf("session-broker: ADR-0234: the changes of %d session(s) left without attestation are attested", attested)
		}
		switch {
		case err != nil && !failing:
			log.Printf("session-broker: ADR-0234: changes wait for their attestation, tried again at each sweep (written once until it works again): %v", err)
			failing = true
		case err == nil && failing:
			log.Printf("session-broker: ADR-0234: attesting the changes left behind works again")
			failing = false
		}
	}
}

// expireEvery runs the expiry sweep at every tick (ADR-0034). A failure is written once per
// episode: what is expired stays expired, the expiries not written wait for the next sweep.
func expireEvery(svc *application.SessionBrokerService, every time.Duration) {
	failing, overdueFailing := false, false
	for range time.Tick(every) {
		// Notices of sessions that ended, owed to the Vault and not yet delivered (ADR-0044).
		if delivered, failed, err := svc.DeliverAfterUse(context.Background()); delivered > 0 || failed > 0 || err != nil {
			log.Printf("session-broker: rotation-after-use notices sent again: %d delivered, %d still owed (%v)", delivered, failed, err)
		}
		expired, written, err := svc.ExpireDue(context.Background())
		if expired > 0 || written > 0 {
			log.Printf("session-broker: %d session(s) expired, %d expiry event(s) written to the audit", expired, written)
		}
		switch {
		case err != nil && !failing:
			log.Printf("session-broker: writing expiries to the audit failed, they wait for the next sweep (written once until it works again): %v", err)
			failing = true
		case err == nil && failing:
			log.Printf("session-broker: writing expiries to the audit works again")
			failing = false
		}
		// Break-glass sessions over and still not reviewed (ADR-0193 §7).
		raised, err := svc.RaiseOverdueReviews(context.Background())
		if raised > 0 {
			log.Printf("session-broker: %d late break-glass review alert(s) written to the audit", raised)
		}
		switch {
		case err != nil && !overdueFailing:
			log.Printf("session-broker: writing late-review alerts to the audit failed, they wait for the next sweep (written once until it works again): %v", err)
			overdueFailing = true
		case err == nil && overdueFailing:
			log.Printf("session-broker: writing late-review alerts to the audit works again")
			overdueFailing = false
		}
	}
}

// proxyURLsFor reads a proxy-family pool: the plural variable is a comma-separated list of
// 1 to 16 distinct addresses; the singular form names one instance; never both. A typo fails startup.
func proxyURLsFor(rt *mtls.Runtime, service, listName, oneName, def string) []string {
	list, one := os.Getenv(listName), os.Getenv(oneName)
	switch {
	case list != "" && one != "":
		log.Fatalf("session-broker: %s and %s are both set: use only %s", oneName, listName, listName)
	case list == "" && one != "":
		return []string{one}
	case list == "":
		return []string{def}
	}
	seen := map[string]bool{}
	var out []string
	for _, raw := range strings.Split(list, ",") {
		u := strings.TrimSpace(raw)
		instance, err := rt.Upstream(service, u)
		if err != nil {
			log.Fatalf("session-broker: %s must be the addresses of the proxy instances separated by commas (https://host:port or unix:///path,…): %v", listName, err)
		}
		name := instanceName(instance)
		key := name
		if !strings.HasPrefix(name, "unix://") {
			key = strings.ToLower(name) // a host's case says nothing, a path's does
		}
		if seen[key] {
			log.Fatalf("session-broker: %s names %s twice: each instance once", listName, name)
		}
		seen[key] = true
		out = append(out, u)
	}
	if len(out) > infrastructure.MaxProxyInstances {
		log.Fatalf("session-broker: %s names %d instances, at most %d: every termination asks each of them", listName, len(out), infrastructure.MaxProxyInstances)
	}
	return out
}

// proxyInstances is one client per address, each under the name the pool knows it by.
func proxyInstances(addresses []string, service string, upstream func(address, service string) mtls.Upstream) []infrastructure.ProxyInstance {
	instances := make([]infrastructure.ProxyInstance, 0, len(addresses))
	for _, address := range addresses {
		u := upstream(address, service)
		client := &infrastructure.ProxyClientHTTPClient{BaseURL: u.BaseURL, Client: u.Client}
		if strings.HasPrefix(u.Address, "unix://") {
			client.Socket = u.Address
		}
		instances = append(instances, infrastructure.ProxyInstance{Name: instanceName(u), Client: client})
	}
	return instances
}

// instanceName is what the pool chooses a session's proxy by (ADR-0046), and what the log says of
// it: the scheme and host of its URL, or its socket. tcp:// and https:// name the same instance.
func instanceName(u mtls.Upstream) string {
	if strings.HasPrefix(u.Address, "unix://") {
		return u.Address
	}
	parsed, err := url.Parse(u.BaseURL)
	if err != nil {
		return "?"
	}
	return parsed.Scheme + "://" + parsed.Host
}

// main dispatches the common version command before entering the service lifecycle.
func main() {
	root := command.NewServiceCommand("session-broker", runService)
	// The healthcheck of the distroless image and the exec probe of a pod: probe the running
	// service under its own identity, over mutual TLS (ADR-0072, ADR-0190).
	root.AddCommand(command.NewProbeCommand(func(ctx context.Context, port int, path string) error {
		return mtls.ProbeSelf(ctx, mtls.SessionBroker, port, path)
	}))
	if err := root.Execute(); err != nil {
		log.Fatalf("session-broker: %v", err)
	}
}

// switchFromEnv reads an on/off setting: empty is def, "true" and "false" are themselves, and
// anything else is an error that stops the service rather than guessing.
func switchFromEnv(name, value string, def bool) (bool, error) {
	switch value {
	case "":
		return def, nil
	case "true":
		return true, nil
	case "false":
		return false, nil
	}
	return false, fmt.Errorf("%s must be true or false, got %q", name, value)
}

// metadataKeys reads the HMAC key of ADR-0116 (SESSION_METADATA_HMAC_KEY_FILE, identified by
// SESSION_METADATA_HMAC_KEY_ID, "k1" by default) and, during a rotation, the previous one
// (SESSION_METADATA_HMAC_PREVIOUS_KEY_FILE and _ID), which still verifies the rows it signed.
func metadataKeys() (domain.MetadataKey, []domain.MetadataKey, error) {
	path := os.Getenv("SESSION_METADATA_HMAC_KEY_FILE")
	if path == "" {
		return domain.MetadataKey{}, nil, errors.New("SESSION_METADATA_HMAC_KEY_FILE must name the 32-byte HMAC key of the session metadata (ADR-0116) when DATABASE_URL is set")
	}
	id := os.Getenv("SESSION_METADATA_HMAC_KEY_ID")
	if id == "" {
		id = "k1"
	}
	current, err := infrastructure.LoadMetadataKey("SESSION_METADATA_HMAC_KEY_FILE", path, id)
	if err != nil {
		return domain.MetadataKey{}, nil, err
	}
	previousPath := os.Getenv("SESSION_METADATA_HMAC_PREVIOUS_KEY_FILE")
	if previousPath == "" {
		return current, nil, nil
	}
	previous, err := infrastructure.LoadMetadataKey("SESSION_METADATA_HMAC_PREVIOUS_KEY_FILE", previousPath, os.Getenv("SESSION_METADATA_HMAC_PREVIOUS_KEY_ID"))
	if err != nil {
		return domain.MetadataKey{}, nil, err
	}
	if previous.ID == current.ID {
		return domain.MetadataKey{}, nil, errors.New("SESSION_METADATA_HMAC_PREVIOUS_KEY_ID must differ from the current key's identifier")
	}
	return current, []domain.MetadataKey{previous}, nil
}

// metadataRotation says, at startup, which keys sign the session rows (ADR-0116 §7): rows under a key
// this process does not hold are refused, and that is said. During a rotation (a previous key set),
// the rows still under it are re-signed under the current one, a batch a minute, until none is left,
// and then the previous key can be withdrawn.
func metadataRotation(store *infrastructure.PostgresStore, rotating bool) {
	census, err := store.MetadataKeyCensus(context.Background())
	if err != nil {
		log.Printf("session-broker: the census of the session metadata keys failed: %v", err)
	}
	for id, n := range census {
		if !store.HoldsMetadataKey(id) {
			log.Printf("session-broker: WARNING %d session row(s) are signed under key %q, which this process does not hold: they are refused (ADR-0116 §7)", n, id)
		}
	}
	if !rotating {
		return
	}
	go func() {
		for {
			done, remaining, err := store.Reattest(context.Background(), 200)
			switch {
			case err != nil:
				log.Printf("session-broker: re-signing session rows under the current key: %v", err)
			case done > 0 || remaining > 0:
				log.Printf("session-broker: %d session row(s) re-signed under the current key, %d row(s) or unattested change(s) still under another", done, remaining)
			}
			if err == nil && remaining == 0 {
				log.Printf("session-broker: every session row is signed under the current key: SESSION_METADATA_HMAC_PREVIOUS_KEY_FILE can be withdrawn (ADR-0116 §7)")
				return
			}
			time.Sleep(time.Minute)
		}
	}()
}
