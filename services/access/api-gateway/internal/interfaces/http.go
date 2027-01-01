// Package interfaces implements the API Gateway's HTTP surface — the
// single public entry point (docs/architecture/system-overview.md) in front of Authentication,
// Session Broker, Password Vault, and Authorization.
//
// Every route requires a valid bearer token except /auth/login. Password
// Vault enforces real RBAC on its own write operations (onboarding,
// rotation) via Authorization.CheckAccess, and Authorization enforces the
// same discipline on itself for POST /policies (authz:policy-admin) — the
// Gateway's job in both cases is only to inject the caller's verified
// roles, never to duplicate that decision for service-owned operations. Cross-service
// operator projections explicitly owned by the Gateway (such as session alerts) are
// checked here before the Gateway calls their private read API; see their ADRs.
package interfaces

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	neturl "net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/coder/websocket"
	"github.com/openbastion/openbastion/pkg/accesscontext"
	"github.com/openbastion/openbastion/pkg/cmdpolicy"
	"github.com/openbastion/openbastion/pkg/screenstream"
	"github.com/openbastion/openbastion/pkg/sshtunnel"
	"github.com/openbastion/openbastion/pkg/terminalstream"
	recordingv1 "github.com/openbastion/openbastion/proto/recording/v1"
	"github.com/openbastion/openbastion/services/access/api-gateway/internal/application"
	gatewayinfra "github.com/openbastion/openbastion/services/access/api-gateway/internal/infrastructure"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// VideoRecorderClient reads video segments and timeline events after the Gateway verifies the user's token.
type VideoRecorderClient interface {
	GetVideoSegment(ctx context.Context, sessionID string, firstSequence int64, actorID string, roles []string) (*recordingv1.GetVideoSegmentResponse, error)
	GetVideoEvents(ctx context.Context, sessionID, cursor string, limit int32, markersOnly bool, actorID string, roles []string) (*recordingv1.GetVideoEventsResponse, error)
	GetVideoInputAuthors(ctx context.Context, sessionID, cursor string, limit int32, actorID string, roles []string) (*recordingv1.GetVideoInputAuthorsResponse, error)
}

type GatewayServer struct {
	authClient     application.TokenVerifier
	requestLimiter *application.RateLimiter
	loginLimiter   *application.RateLimiter
	ui             http.Handler
	portal         http.Handler
	// sessionLimiter is the per-user budget of POST /sessions (ADR-0014). It is
	// never nil: a Gateway built by hand has the strict default.
	sessionLimiter *application.RateLimiter
	// actionLimiter is the per-user budget of approve, reject, connect and terminate, the
	// session actions that write on every call (ADR-0016, ADR-0017). Never nil either.
	actionLimiter             *application.RateLimiter
	vaultAccountActionLimiter *application.RateLimiter
	// scimLimiter is the per-address budget of the SCIM routes (ADR-0244), never nil either.
	scimLimiter *application.RateLimiter
	// proxyTrust says whose X-Forwarded-For is believed when the per-address limiters
	// look for the client (ADR-0015). It is never nil: a Gateway built by hand trusts
	// nobody, and keys on the address of the peer.
	proxyTrust         *application.ProxyTrust
	authenticationURL  string
	sessionBrokerURL   string
	workflowServiceURL string
	agentControlURL    string // empty: no remote sites (ADR-0250)
	hostTelemetryURL   string // empty: no watched hosts (ADR-0251)
	vaultURL           string
	authorizationURL   string
	// commandRecorderURL is where GET /sessions/{id}/recording is routed.
	commandRecorderURL     string
	auditURL               string
	videoRecorder          VideoRecorderClient
	httpClient             *http.Client
	screenAttaches         gatewayinfra.ScreenAttachStore
	workbenchAttaches      gatewayinfra.ScreenAttachStore
	shadowAttaches         gatewayinfra.ShadowAttachStore
	takeoverAttaches       gatewayinfra.ShadowAttachStore
	sshTerminalSessions    gatewayinfra.SSHTerminalSessionStore
	sshTerminalRelays      *gatewayinfra.SSHTerminalRelayRegistry
	sshTerminalOwner       string
	sshTerminalActiveLease time.Duration
	sshTerminalMonitorDone chan struct{}
	sshSFTPEnabled         bool
	snippets               SnippetStore
	sshTerminalDialer      interface {
		Dial(context.Context, string, string) (*websocket.Conn, error)
	}
	workbenchDialer interface {
		Dial(context.Context, string, string) (*websocket.Conn, error)
	}
	screenDialer interface {
		Dial(context.Context, string, string) (*websocket.Conn, error)
	}
	shadowDialer interface {
		DialShadow(context.Context, string, string) (*websocket.Conn, error)
	}
	takeoverDialer interface {
		DialTakeover(context.Context, string, string) (*websocket.Conn, error)
	}
	screenCookieSecure bool
	screenOrigins      []string
	// ldapInfo remembers, a short while, whether directory login is on (ADR-0061).
	ldapInfo providersCache
	// oidcInfo remembers, a short while, which OIDC providers are on (ADR-0076).
	oidcInfo providersCache
	samlInfo providersCache // ADR-0243
	// passkeyInfo remembers, a short while, whether a passkey signs in (ADR-0176).
	passkeyInfo flagCache
}

func NewGatewayServer(authClient application.TokenVerifier, requestLimiter, loginLimiter *application.RateLimiter, authenticationURL, sessionBrokerURL, vaultURL, authorizationURL, commandRecorderURL string) *GatewayServer {
	return &GatewayServer{
		authClient: authClient, requestLimiter: requestLimiter, loginLimiter: loginLimiter,
		sessionLimiter:            application.NewSessionRequestLimiter(0, 0),
		actionLimiter:             application.NewSessionActionLimiter(0, 0),
		vaultAccountActionLimiter: application.NewVaultAccountActionLimiter(0, 0),
		scimLimiter:               application.NewSCIMLimiter(0, 0),
		proxyTrust:                &application.ProxyTrust{},
		authenticationURL:         authenticationURL, sessionBrokerURL: sessionBrokerURL,
		vaultURL: vaultURL, authorizationURL: authorizationURL, commandRecorderURL: commandRecorderURL,
		httpClient:     http.DefaultClient,
		screenAttaches: gatewayinfra.NewScreenAttachRegistry(), workbenchAttaches: gatewayinfra.NewWorkbenchAttachRegistry(), sshTerminalSessions: gatewayinfra.NewSSHTerminalSessionRegistry(), sshTerminalRelays: gatewayinfra.NewSSHTerminalRelayRegistry(), sshTerminalOwner: "gateway-single-process", sshTerminalActiveLease: gatewayinfra.SSHTerminalRedisDefaultActiveLease, screenCookieSecure: true,
	}
}

// WithSessionRequestLimiter sets the per-user budget of POST /sessions (ADR-0014).
// A nil limiter keeps the default; there is no way to switch the limit off.
func (g *GatewayServer) WithSessionRequestLimiter(l *application.RateLimiter) *GatewayServer {
	if l != nil {
		g.sessionLimiter = l
	}
	return g
}

// WithSessionActionLimiter sets the per-user budget of approve, reject, connect and
// terminate (ADR-0016, ADR-0017). A nil limiter keeps the default; there is no way to switch the limit off.
func (g *GatewayServer) WithSessionActionLimiter(l *application.RateLimiter) *GatewayServer {
	if l != nil {
		g.actionLimiter = l
	}
	return g
}

func (g *GatewayServer) WithVaultAccountActionLimiter(l *application.RateLimiter) *GatewayServer {
	if l != nil {
		g.vaultAccountActionLimiter = l
	}
	return g
}

// WithSCIMLimiter sets the per-address budget of the SCIM routes (ADR-0244). A nil limiter keeps the default.
func (g *GatewayServer) WithSCIMLimiter(l *application.RateLimiter) *GatewayServer {
	if l != nil {
		g.scimLimiter = l
	}
	return g
}

// WithProxyTrust declares which peers are reverse proxies whose X-Forwarded-For is
// believed (ADR-0015). A nil value keeps the default, which trusts nobody.
func (g *GatewayServer) WithProxyTrust(t *application.ProxyTrust) *GatewayServer {
	if t != nil {
		g.proxyTrust = t
	}
	return g
}

// WithPortal serves the User Portal under /portal/ (ADR-0075 § 7); nil serves nothing there.
func (g *GatewayServer) WithPortal(h http.Handler) *GatewayServer {
	g.portal = h
	return g
}

// WithUI serves the Admin UI under /ui/ (ADR-0036); nil serves nothing there.
func (g *GatewayServer) WithUI(h http.Handler) *GatewayServer {
	g.ui = h
	return g
}

// WithHTTPClient sets the client the Gateway uses to reach its upstreams. Under
// INTERNAL_TLS it is the mutual-TLS client that knows every upstream by identity
// (ADR-0010); by default it is http.DefaultClient.
func (g *GatewayServer) WithHTTPClient(c *http.Client) *GatewayServer {
	g.httpClient = c
	return g
}

// WithWorkflowServiceURL configures the mTLS-protected Workflow Service used by hierarchy administration.
func (g *GatewayServer) WithWorkflowServiceURL(url string) *GatewayServer {
	g.workflowServiceURL = strings.TrimRight(url, "/")
	return g
}

// WithAuditServiceURL configures the mTLS-protected Audit Service used by the operator alert reads and acknowledgements.
func (g *GatewayServer) WithAuditServiceURL(url string) *GatewayServer {
	g.auditURL = strings.TrimRight(url, "/")
	return g
}

// WithVideoRecorderClient installs the internal reader; a nil client keeps replay fail-closed.
func (g *GatewayServer) WithVideoRecorderClient(client VideoRecorderClient) *GatewayServer {
	g.videoRecorder = client
	return g
}

// WithScreenOrigins names the other origins a screen WebSocket may come from
// (SCREEN_ALLOWED_ORIGINS, ADR-0071 §10). Without any, only the Gateway's own origin may: the
// cookie that attaches a session must not be usable from another site's page.
func (g *GatewayServer) WithScreenOrigins(patterns []string) *GatewayServer {
	g.screenOrigins = append([]string(nil), patterns...)
	return g
}

// WithScreenAttach wires the one-use Gateway-to-proxy WebSocket relay. Cookie Secure
// defaults to true; development over plain HTTP must explicitly opt out by name.
func (g *GatewayServer) WithScreenAttach(d interface {
	Dial(context.Context, string, string) (*websocket.Conn, error)
}, secureCookie bool) *GatewayServer {
	g.screenDialer = d
	g.screenCookieSecure = secureCookie
	return g
}

// WithSSHTerminalSessionStore installs the attach-state store. Production HA
// deployments must provide a shared implementation; the default in-memory
// registry exists for unit tests and single-process development only.
// WithShadowAttach wires the server-side app-ticket exchange and read-only WebSocket relay.
func (g *GatewayServer) WithShadowAttach(d interface {
	DialShadow(context.Context, string, string) (*websocket.Conn, error)
}, store gatewayinfra.ShadowAttachStore, secureCookie bool) *GatewayServer {
	g.shadowDialer = d
	g.shadowAttaches = store
	g.screenCookieSecure = secureCookie
	return g
}

// WithTakeoverAttach wires the admin-only, input-capable WebSocket exchange. Its registry must
// use an isolated Redis namespace/key in HA; the feature remains disabled when no store is set.
func (g *GatewayServer) WithTakeoverAttach(d interface {
	DialTakeover(context.Context, string, string) (*websocket.Conn, error)
}, store gatewayinfra.ShadowAttachStore, secureCookie bool) *GatewayServer {
	g.takeoverDialer = d
	g.takeoverAttaches = store
	g.screenCookieSecure = secureCookie
	return g
}

func (g *GatewayServer) WithSSHTerminalSessionStore(store gatewayinfra.SSHTerminalSessionStore) *GatewayServer {
	if store != nil {
		g.sshTerminalSessions = store
	}
	return g
}

// WithSSHTerminalAttach enables the browser SSH relay only when explicitly configured.
// WithSSHTerminalRedisMonitor starts fail-closed cross-replica revocation delivery
// and periodic owner-lease/generation reconciliation for this Gateway process.
func (g *GatewayServer) WithSSHTerminalRedisMonitor(ctx context.Context, store *gatewayinfra.SSHTerminalRedisStore, owner string) *GatewayServer {
	if ctx != nil && store != nil && owner != "" {
		done := make(chan struct{})
		g.sshTerminalMonitorDone = done
		go func() {
			defer close(done)
			gatewayinfra.RunSSHTerminalRedisMonitor(ctx, store, g.sshTerminalRelays, owner)
		}()
	}
	return g
}

// WaitSSHTerminalRedisMonitor waits until the revocation watcher has closed its
// Pub/Sub connection after the monitor context is cancelled.
func (g *GatewayServer) WaitSSHTerminalRedisMonitor() {
	if g != nil && g.sshTerminalMonitorDone != nil {
		<-g.sshTerminalMonitorDone
	}
}

// WithSSHTerminalActiveLease configures the shared active-owner lease duration.
func (g *GatewayServer) WithSSHTerminalActiveLease(lease time.Duration) *GatewayServer {
	if lease >= 15*time.Second && lease <= 2*time.Minute {
		g.sshTerminalActiveLease = lease
	}
	return g
}

// WithSSHTerminalOwner identifies this Gateway replica in shared attach leases.
func (g *GatewayServer) WithSSHTerminalOwner(owner string) *GatewayServer {
	if owner != "" {
		g.sshTerminalOwner = owner
	}
	return g
}

func (g *GatewayServer) WithSSHTerminalAttach(d interface {
	Dial(context.Context, string, string) (*websocket.Conn, error)
}, secureCookie bool) *GatewayServer {
	g.sshTerminalDialer = d
	g.screenCookieSecure = secureCookie
	return g
}

// WithSSHSFTPEnabled explicitly enables the browser SFTP channel. It is off
// by default and remains independent from the browser terminal feature flag.
func (g *GatewayServer) WithSSHSFTPEnabled(enabled bool) *GatewayServer {
	g.sshSFTPEnabled = enabled
	return g
}

func (g *GatewayServer) handleSessionRoute(w http.ResponseWriter, r *http.Request) {
	if sessionID, action, ok := splitSessionPath(r.URL.Path); ok {
		if action == "screen" {
			g.handleScreenAttach(w, r, sessionID)
			return
		}
		if action == "workbench" {
			g.handleWorkbenchAttach(w, r, sessionID)
			return
		}
		if action == "shadow" {
			g.handleShadowAttach(w, r, sessionID)
			return
		}
		if action == "takeover" {
			g.handleTakeoverAttach(w, r, sessionID)
			return
		}
		if action == "terminal" {
			g.handleSSHTerminalAttach(w, r, sessionID, "terminal")
			return
		}
		if action == "sftp" {
			g.handleSSHTerminalAttach(w, r, sessionID, "sftp")
			return
		}
	}
	g.requireAuth(g.handleSessionItem)(w, r)
}

func (g *GatewayServer) Routes() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("/auth/login", g.handleLogin) // public
	// Federated login (ADR-0035), public and in the login budget.
	mux.HandleFunc("/auth/oidc", g.handleOIDCInfo) // which providers (ADR-0076), public, from a short cache
	mux.HandleFunc("/auth/oidc/start", g.handleOIDC("/auth/v1/oidc/start"))
	mux.HandleFunc("/auth/discover", g.handleDiscover) // ADR-0180, public, in the request budget
	mux.HandleFunc("/auth/oidc/callback", g.handleOIDC("/auth/v1/oidc/callback"))
	// Login with a SAML provider (ADR-0243), public; every step but the listing in the login budget.
	mux.HandleFunc("/auth/saml", g.handleSAMLInfo)
	mux.HandleFunc("POST /auth/saml/start", g.handleSAMLStart)
	mux.HandleFunc("POST /auth/saml/{provider}/acs", g.handleSAMLResponse)
	mux.HandleFunc("POST /auth/saml/finish", g.handleSAMLFinish)
	g.scimRoutes(mux) // ADR-0244, public, in a budget of its own
	// Directory login (ADR-0061): the login is public and in the login budget; whether it is on,
	// public, answered from a short cache.
	mux.HandleFunc("/auth/ldap/login", g.handleLDAPLogin)
	mux.HandleFunc("/auth/ldap", g.handleLDAPInfo)
	// The second factor (ADR-0062): each step is public and in the login budget.
	mux.HandleFunc("/auth/mfa/verify", g.handleMFA("/auth/v1/mfa/verify", "challenge", "code", "trustDevice", "deviceName"))
	mux.HandleFunc("/auth/mfa/push/start", g.handleLoginApprovalStart)                                            // ADR-0179
	mux.HandleFunc("/auth/mfa/push/poll", g.handleLoginApprovalPoll)                                              // ADR-0179
	mux.HandleFunc("/auth/mfa/recovery/verify", g.handleMFA("/auth/v1/mfa/recovery/verify", "challenge", "code")) // ADR-0177
	mux.HandleFunc("/auth/mfa/enroll", g.handleMFA("/auth/v1/mfa/enroll", "challenge", "enrollmentCode", "factor", "kind"))
	mux.HandleFunc("/auth/mfa/enroll/confirm", g.handleMFA("/auth/v1/mfa/enroll/confirm", "challenge", "code"))
	// WebAuthn (ADR-0065): the browser's answer is an object, forwarded as it is, bounded.
	mux.HandleFunc("/auth/mfa/webauthn/verify", g.handleMFA("/auth/v1/mfa/webauthn/verify", "challenge", "{credential}", "trustDevice", "deviceName"))
	mux.HandleFunc("/auth/mfa/webauthn/enroll/confirm", g.handleMFA("/auth/v1/mfa/webauthn/enroll/confirm", "challenge", "{credential}", "deviceName"))
	// One more key (ADR-0066): the current key's signature and an administrator's code.
	mux.HandleFunc("/auth/mfa/webauthn/keys/add", g.handleMFA("/auth/v1/mfa/webauthn/keys/add", "challenge", "{credential}", "enrollmentCode", "kind"))
	// A passkey signs in without a password (ADR-0176): both steps public, in the login budget; the
	// start takes nothing, the answer only the challenge and the browser's assertion.
	mux.HandleFunc("/auth/passkey", g.handlePasskeyInfo) // whether the login page offers it, public, from a short cache
	mux.HandleFunc("/auth/passkey/start", g.handleMFA("/auth/v1/passkey/start"))
	mux.HandleFunc("/auth/passkey/verify", g.handleMFA("/auth/v1/passkey/verify", "challenge", "{credential}"))
	mux.HandleFunc("/auth/me/capabilities", g.requireAuth(g.handleCapabilities))                // ADR-0131
	mux.HandleFunc("/auth/me/login-approvals", g.requireAuth(g.handleMeLoginApprovals))         // ADR-0179
	mux.HandleFunc("/auth/me/login-approvals/", g.requireAuth(g.handleMeLoginApprovalDecision)) // ADR-0179
	mux.HandleFunc("/auth/me/devices", g.requireAuth(g.handleMeDevices))                        // ADR-0175
	mux.HandleFunc("/auth/me/devices/", g.requireAuth(g.handleMeDevice))                        // ADR-0175
	mux.HandleFunc("/auth/me/recovery-codes/start", g.requireAuth(g.handleMeRecoveryStart))     // ADR-0177
	mux.HandleFunc("/auth/me/recovery-codes", g.requireAuth(g.handleMeRecoveryCodes))           // ADR-0177
	mux.HandleFunc("/me/accounts", g.requireAuth(g.handleMeAccounts))                           // ADR-0161
	mux.HandleFunc("/me/sessions", g.requireAuth(g.handleMeSessions))                           // ADR-0161
	mux.HandleFunc("/me/activity", g.requireAuth(g.handleMeActivity))                           // ADR-0163
	mux.HandleFunc("/me/profile", g.requireAuth(g.handleMeProfile))                             // ADR-0163
	mux.HandleFunc("GET /command-reviews", g.requireAuth(g.handleCommandReviews))               // ADR-0228
	mux.HandleFunc("GET /command-reviews/{reviewId}", g.requireAuth(g.handleCommandReview))
	mux.HandleFunc("POST /command-reviews/{reviewId}/approve", g.requireAuth(g.decideCommandReview("approve")))
	mux.HandleFunc("POST /command-reviews/{reviewId}/reject", g.requireAuth(g.decideCommandReview("reject")))
	mux.HandleFunc("/snippets", g.requireAuth(g.handleSnippets)) // ADR-0203
	mux.HandleFunc("/snippets/", g.requireAuth(g.handleSnippet)) // ADR-0203
	mux.HandleFunc("/directory/users", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.Method == http.MethodPost { // ADR-0229
			g.requireAuth(g.handleCreateUser)(w, r)
			return
		}
		g.requireAuth(g.handleDirectoryUsers)(w, r)
	}) // ADR-0214
	mux.HandleFunc("GET /directory/scim", g.requireAuth(g.handleSCIMStatus))                           // ADR-0244
	mux.HandleFunc("/directory/users/", g.requireAuth(g.handleUserAccounts))                           // ADR-0229
	mux.HandleFunc("/auth/activate", g.handleMFA("/auth/v1/activate", "username", "code", "password")) // ADR-0229, public
	mux.HandleFunc("/sessions", g.requireAuth(g.handleSessionsCollection))
	mux.HandleFunc("/approval-hierarchy", g.requireAuth(g.handleApprovalHierarchyCollection))
	mux.HandleFunc("/approval-hierarchy/", g.requireAuth(g.handleApprovalHierarchyItem))
	// The search of recorded commands (ADR-0080), served by the Command Recorder.
	mux.HandleFunc("/recordings/search", g.requireAuth(g.handleRecordingSearch))
	// Cross-session injection audit is a separate permission, never implied by session or platform roles (ADR-0113).
	mux.HandleFunc("/audit/secret-injections", g.requireAuth(g.handleSecretInjectionReconciliation))
	// The audit journal (ADR-0212): its own permission, and each read on the record.
	mux.HandleFunc("/audit/events", g.requireAuth(g.handleAuditEvents))
	mux.HandleFunc("/audit/events/", g.requireAuth(g.handleAuditEvent))
	// The privileged-activity report (ADR-0160): its own permission, and the reader on the record.
	mux.HandleFunc("/reports/privileged-activity", g.requireAuth(g.handlePrivilegedActivityReport))
	// Operator session alert projection (ADR-0117/0122): distinct ABAC permission.
	mux.HandleFunc("/session-alerts", g.requireAuth(g.handleSessionAlerts))
	mux.HandleFunc("/session-alerts/", g.requireAuth(g.handleSessionAlerts))
	// The search of sessions (ADR-0080), more specific than /sessions/{id}.
	mux.HandleFunc("/sessions/search", g.requireAuth(g.handleSessionSearch))
	mux.HandleFunc("/sessions/terminate", g.requireAuth(g.handleTerminateBatch)) // ADR-0224
	mux.HandleFunc("/sessions/on-behalf", g.requireAuth(g.handleOnBehalf))       // ADR-0207
	mux.HandleFunc("/sessions/", g.handleSessionRoute)
	mux.HandleFunc("/vault/accounts", g.requireAuth(g.handleVaultAccountsCollection))
	mux.HandleFunc("/vault/accounts/", g.requireAuth(g.handleVaultAccountItem))
	mux.HandleFunc("/sites", g.requireAuth(g.handleSites))
	mux.HandleFunc("/sites/{site}/agents", g.requireAuth(g.handleSiteAgents))
	mux.HandleFunc("/sites/{site}/agents/{agent}/{action}", g.requireAuth(g.handleSiteAgents))
	mux.HandleFunc("/hosts", g.requireAuth(g.handleHosts))
	mux.HandleFunc("/hosts/{host}/{action}", g.requireAuth(g.handleHost))
	mux.HandleFunc("/host-events", g.requireAuth(g.handleHostEvents))
	mux.HandleFunc("/vault/target-declarations", g.requireAuth(g.handleTargetDeclarations))
	mux.HandleFunc("/vault/target-declarations/{namespace}/{name}/{decision}", g.requireAuth(g.handleTargetDeclarationDecision))
	mux.HandleFunc("/policies", g.requireAuth(g.handlePoliciesCollection))
	mux.HandleFunc("/policies/explain", g.requireAuth(g.handleExplainPolicies))            // ADR-0225
	mux.HandleFunc("/policies/simulate", g.requireAuth(g.handleSimulatePolicy))            // ADR-0225
	mux.HandleFunc("/policies/{policyId}/withdraw", g.requireAuth(g.handleWithdrawPolicy)) // ADR-0231
	mux.HandleFunc("/healthz", g.handleHealthz)
	if g.ui != nil {
		mux.Handle("/ui/", g.ui) // the Admin UI, same origin (ADR-0036)
	}
	if g.portal != nil {
		mux.Handle("/portal/", g.portal) // the User Portal, same origin (ADR-0075 § 7)
	}
	return mux
}

func (g *GatewayServer) handleHealthz(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusOK)
}

// -- POST /auth/login (public, mirrors docs/api/rest/openapi.yaml) ------------------------

func (g *GatewayServer) handleLogin(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	// Rate limited by IP, independently of the authenticated-request
	// limiter below — brute-force protection on the login endpoint
	// specifically (docs/security/authentication.md), since it's the one endpoint an
	// unauthenticated attacker can hammer at all.
	if d := g.loginLimiter.Take(g.clientKey(r)); !d.Allowed {
		w.Header().Set("Retry-After", strconv.Itoa(d.RetryAfterSeconds()))
		http.Error(w, "too many login attempts", http.StatusTooManyRequests)
		return
	}

	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, g.authenticationURL+"/auth/v1/login", r.Body)
	if err != nil {
		internalError(w, err)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	forwardTrustedDeviceCookie(r, req)
	resp, err := g.httpClient.Do(req)
	if err != nil {
		http.Error(w, "upstream unavailable", http.StatusServiceUnavailable)
		return
	}
	defer resp.Body.Close()
	if rejectUpstreamError(w, resp) {
		return
	}
	if !g.setTrustedDeviceCookie(w, resp.Header) {
		http.Error(w, "upstream unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

// -- POST /auth/oidc/start, /auth/oidc/callback (public, ADR-0035) -------

// handleOIDC forwards one end of a federated login to the Authentication Service. Each call
// takes from the same per-address budget as a password login: both are what an attacker who
// holds nothing can hammer. Only the provider (start, ADR-0076), or code and state (callback), are
// forwarded, rebuilt, never the raw body.
// oidcApplication: the applications a federated login returns to (ADR-0169); none named is the
// Admin UI. The return URL itself is never read from the request: the Authentication Service
// chooses it from its configuration and the attempt.
func oidcApplication(name string) bool {
	return name == "" || name == "admin-ui" || name == "user-portal"
}

func (g *GatewayServer) handleOIDC(upstream string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if d := g.loginLimiter.Take(g.clientKey(r)); !d.Allowed {
			w.Header().Set("Retry-After", strconv.Itoa(d.RetryAfterSeconds()))
			http.Error(w, "too many login attempts", http.StatusTooManyRequests)
			return
		}
		body := []byte("{}")
		if strings.HasSuffix(upstream, "/start") {
			var in struct {
				Provider    string `json:"provider,omitempty"`
				Application string `json:"application,omitempty"`
				// The identifier typed, the provider's login_hint (ADR-0180 §4).
				LoginHint string `json:"loginHint,omitempty"`
				// The digest of the browser tab's secret (ADR-0243 rule 6), checked by the service.
				BrowserChallenge string `json:"browserChallenge,omitempty"`
			}
			if err := json.NewDecoder(io.LimitReader(r.Body, 4<<10)).Decode(&in); err != nil && !errors.Is(err, io.EOF) {
				http.Error(w, "the body is not a start", http.StatusBadRequest)
				return
			}
			if !oidcApplication(in.Application) {
				http.Error(w, "unknown application", http.StatusBadRequest)
				return
			}
			if !validLoginHint(in.LoginHint) {
				http.Error(w, "the login hint is longer than 256 bytes or holds a control character", http.StatusBadRequest)
				return
			}
			body, _ = json.Marshal(in)
		}
		if strings.HasSuffix(upstream, "/callback") {
			var in struct {
				Code        string `json:"code"`
				State       string `json:"state"`
				Application string `json:"application,omitempty"`
				// The browser tab's secret (ADR-0243 rule 6).
				BrowserSecret string `json:"browserSecret,omitempty"`
			}
			if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&in); err != nil {
				http.Error(w, "the body is not a callback", http.StatusBadRequest)
				return
			}
			if !oidcApplication(in.Application) {
				http.Error(w, "unknown application", http.StatusBadRequest)
				return
			}
			body, _ = json.Marshal(in)
		}
		req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, g.authenticationURL+upstream, bytes.NewReader(body))
		if err != nil {
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}
		req.Header.Set("Content-Type", "application/json")
		resp, err := g.httpClient.Do(req)
		if err != nil {
			http.Error(w, "upstream unavailable", http.StatusServiceUnavailable)
			return
		}
		defer resp.Body.Close()
		if rejectUpstreamError(w, resp) {
			return
		}
		w.Header().Set("Content-Type", resp.Header.Get("Content-Type"))
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, io.LimitReader(resp.Body, 64<<10))
	}
}

// -- auth middleware -------------------------------------------------------

// identity is the Gateway's own verified view of the caller — resolved
// exclusively from AuthClient.VerifyToken, never from anything the
// client's request body claims about itself.
type identity struct {
	UserID   string
	Username string
	Roles    []string
	// Access is what the conditions of access are judged on (ADR-0236 §4): the address this Gateway is
	// sure of, and what the token says of the second factor.
	Access accesscontext.Facts
}

func (g *GatewayServer) requireAuth(next func(w http.ResponseWriter, r *http.Request, id identity)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if d := g.requestLimiter.Take(g.clientKey(r)); !d.Allowed {
			w.Header().Set("Retry-After", strconv.Itoa(d.RetryAfterSeconds()))
			http.Error(w, "rate limit exceeded", http.StatusTooManyRequests)
			return
		}

		authHeader := r.Header.Get("Authorization")
		token, ok := strings.CutPrefix(authHeader, "Bearer ")
		if !ok || token == "" {
			http.Error(w, "missing bearer token", http.StatusUnauthorized)
			return
		}

		userID, username, roles, secondFactor, err := g.authClient.VerifyToken(r.Context(), token)
		if errors.Is(err, application.ErrVerifierUnavailable) {
			log.Printf("api-gateway: a request is refused: %v", err)
			http.Error(w, "the token cannot be checked now", http.StatusServiceUnavailable)
			return
		}
		if err != nil {
			http.Error(w, "invalid or expired token", http.StatusUnauthorized)
			return
		}

		next(w, r, identity{UserID: userID, Username: username, Roles: roles, Access: accesscontext.Facts{
			SourceAddress: g.proxyTrust.ClientAddress(r.RemoteAddr, r.Header.Values("X-Forwarded-For")), SecondFactor: secondFactor}})
	}
}

// clientKey is what the per-address limiters call the client: the address of the peer,
// or — when that peer is a declared reverse proxy — the first address on its
// X-Forwarded-For chain that is not one (ADR-0015). It is never anything a client was
// free to choose.
func (g *GatewayServer) clientKey(r *http.Request) string {
	return g.proxyTrust.ClientKey(r.RemoteAddr, r.Header.Values("X-Forwarded-For"))
}

// -- shared forwarding helpers ---------------------------------------------

// forwardJSON marshals body itself, letting a handler rewrite fields
// (identity injection) before anything is sent downstream.
func (g *GatewayServer) forwardJSON(w http.ResponseWriter, ctx context.Context, method, url string, body any) {
	_ = g.forwardJSONStatus(w, ctx, method, url, body)
}

// forwardJSONStatus is used by lifecycle operations whose successful completion
// must trigger local cleanup only after the authoritative Broker accepts the change.
func (g *GatewayServer) forwardJSONStatus(w http.ResponseWriter, ctx context.Context, method, url string, body any) int {
	encoded, err := json.Marshal(body)
	if err != nil {
		internalError(w, err)
		return http.StatusInternalServerError
	}
	req, err := http.NewRequestWithContext(ctx, method, url, bytes.NewReader(encoded))
	if err != nil {
		internalError(w, err)
		return http.StatusInternalServerError
	}
	req.Header.Set("Content-Type", "application/json")
	return g.doAndRelayStatus(w, req)
}

// forwardJSONStatusBuffered obtains the Broker response without committing it to the
// caller. Session termination uses it so shared Redis revocation must succeed before
// a Broker 2xx can be reported as a completed operation.
func (g *GatewayServer) forwardJSONStatusBuffered(w http.ResponseWriter, ctx context.Context, method, url string, body any) (*http.Response, bool) {
	encoded, err := json.Marshal(body)
	if err != nil {
		internalError(w, err)
		return nil, false
	}
	req, err := http.NewRequestWithContext(ctx, method, url, bytes.NewReader(encoded))
	if err != nil {
		internalError(w, err)
		return nil, false
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := g.httpClient.Do(req)
	if err != nil {
		http.Error(w, "upstream unavailable", http.StatusBadGateway)
		return nil, false
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		http.Error(w, "upstream unavailable", http.StatusBadGateway)
		return nil, false
	}
	resp.Body = io.NopCloser(bytes.NewReader(data))
	return resp, true
}

// forwardPassthrough relays a request's method/body as-is to url — used
// where there is nothing for the Gateway to inject, only a valid token to
// have required to reach this far.
func (g *GatewayServer) forwardPassthrough(w http.ResponseWriter, r *http.Request, method, url string) {
	req, err := http.NewRequestWithContext(r.Context(), method, url, r.Body)
	if err != nil {
		internalError(w, err)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	g.doAndRelay(w, req)
}

// internalError answers an error of the Gateway's own (ADR-0043): a request it could not
// build — its message names the internal URL, which may hold what the client put in its path.
// The client reads a generic 500; the cause stays in this log.
func internalError(w http.ResponseWriter, err error) {
	log.Printf("api-gateway: internal error: %v", err)
	http.Error(w, "internal error", http.StatusInternalServerError)
}

func (g *GatewayServer) doAndRelay(w http.ResponseWriter, req *http.Request) {
	_ = g.doAndRelayStatus(w, req)
}

func (g *GatewayServer) doAndRelayStatus(w http.ResponseWriter, req *http.Request) int {
	resp, err := g.httpClient.Do(req)
	if err != nil {
		// A transport failure is a Bad Gateway, not an upstream HTTP response.
		// Keep the public body generic so the internal address is never exposed.
		http.Error(w, "upstream unavailable", http.StatusBadGateway)
		return http.StatusBadGateway
	}
	defer resp.Body.Close()
	if rejectUpstreamError(w, resp) {
		return resp.StatusCode
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
	return resp.StatusCode
}

// admitSessionRequest charges one request to the budget of the user the token
// proves — not to the address it came from (behind the reverse proxy that is the
// same for everybody), and not to anything the body says. A request is counted
// whatever happens to it next: it is the attempts that cost the Broker a row and an
// audit event, not the successes (ADR-0014).
func (g *GatewayServer) admitSessionRequest(w http.ResponseWriter, id identity) bool {
	return admitFromBudget(w, id, g.sessionLimiter, "session requests")
}

// admitSessionAction charges the shared per-user budget for session writes (approve,
// reject, connect and terminate) and the session-alert acknowledgement (ADR-0117).
// Changing write route does not create a new budget; it is separate from POST /sessions.
func (g *GatewayServer) admitSessionAction(w http.ResponseWriter, id identity) bool {
	return admitFromBudget(w, id, g.actionLimiter, "session actions")
}

func (g *GatewayServer) admitVaultAccountAction(w http.ResponseWriter, id identity) bool {
	return admitFromBudget(w, id, g.vaultAccountActionLimiter, "vault account actions")
}

// admitFromBudget takes one token of the user's bucket. What it says when it
// refuses names the budget (`what`), so that a client knows which one it spent.
func admitFromBudget(w http.ResponseWriter, id identity, limiter *application.RateLimiter, what string) bool {
	d := limiter.Take(id.UserID)
	if d.Allowed {
		return true
	}
	refuseFromBudget(w, id, limiter, what, d)
	return false
}

// refuseFromBudget answers what the budget refused, with the wait of d.
func refuseFromBudget(w http.ResponseWriter, id identity, limiter *application.RateLimiter, what string, d application.Decision) {
	wait := d.RetryAfterSeconds()
	if d.NewEpisode {
		// One line per episode of refusals, not one per refused request: the log
		// must not become the thing a flood fills. %q: the identifier is not trusted
		// to be a plain word.
		log.Printf("api-gateway: the %s of user %q are refused: more than %d at once, then one every %s (written once per episode, not per refused request)",
			what, id.UserID, limiter.Capacity(), limiter.Refill().Round(time.Millisecond))
	}
	w.Header().Set("Retry-After", strconv.Itoa(wait))
	http.Error(w, fmt.Sprintf("too many %s from this user (at most %d at once, then one every %s): retry in %d s",
		what, limiter.Capacity(), limiter.Refill().Round(time.Millisecond), wait), http.StatusTooManyRequests)
}

// -- POST /sessions — the identity-injection case -------------------------
// -- GET  /sessions — the requests the caller may decide (ADR-0012) ---------

func (g *GatewayServer) handleSessionsCollection(w http.ResponseWriter, r *http.Request, id identity) {
	switch r.Method {
	case http.MethodGet:
		g.handleListPending(w, r, id)
		return
	case http.MethodPost:
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	// Before anything is read or forwarded: a request refused here never reaches the
	// Broker, so it writes no row and no audit event (ADR-0014).
	if !g.admitSessionRequest(w, id) {
		return
	}
	// The whole point of doing this at the Gateway: whatever the client put in these two
	// fields, in any spelling, is discarded and replaced with the Gateway's own verified
	// identity (docs/architecture/system-overview.md, "injection de contexte d'identité"). A
	// client cannot request a session as another user or grant itself extra roles by editing its
	// request body.
	body, ok := bodyWithIdentity(w, r, map[string]any{"requestedBy": id.UserID, "actorRoles": id.Roles})
	if !ok {
		return
	}
	// A session for somebody else has its own route (ADR-0207 §4). Refused here as well as at the
	// Broker, whose earlier versions ignored the field and opened the session to the caller.
	for name := range body {
		if strings.EqualFold(name, "onBehalfOf") {
			http.Error(w, "a session for somebody else is POST /sessions/on-behalf", http.StatusBadRequest)
			return
		}
	}

	encoded, err := json.Marshal(body)
	if err != nil {
		internalError(w, err)
		return
	}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, g.sessionBrokerURL+"/sessions", bytes.NewReader(encoded))
	if err != nil {
		internalError(w, err)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	id.Access.Write(req.Header)
	g.doAndRelay(w, req)
}

// forwardRead reads one session for the user the token proves (ADR-0019). The Broker's
// query is built from nothing the client sent: a callerId or actorRoles in the client's
// own query string never gets past here, so a client cannot read as the requester of a
// session, nor with the roles of somebody who may read them; nothing of its body is
// relayed either. It costs nothing at the Gateway, which writes nothing for it (ADR-0016,
// rule 1); what the Broker records of a read is the Broker's (ADR-0020, ADR-0021).
func (g *GatewayServer) forwardRead(w http.ResponseWriter, r *http.Request, brokerPath string, id identity) {
	q := neturl.Values{}
	q.Set("callerId", id.UserID)
	q.Set("actorRoles", strings.Join(id.Roles, ","))
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, brokerPath+"?"+q.Encode(), nil)
	if err != nil {
		internalError(w, err)
		return
	}
	g.doAndRelay(w, req)
}

// handleListPending builds the Broker's query from nothing the client sent but the
// three parameters of the listing. Who is asking, and with which roles, is the verified
// token's: a callerId or actorRoles in the client's own query string never gets past
// here, so a client cannot list as an approver, nor as someone who is not its author
// (ADR-0012, rule 3). Nothing of the client's body is relayed either.
func (g *GatewayServer) handleListPending(w http.ResponseWriter, r *http.Request, id identity) {
	q := neturl.Values{}
	for _, key := range []string{"status", "page", "pageSize"} {
		if v := r.URL.Query().Get(key); v != "" {
			q.Set(key, v)
		}
	}
	q.Set("callerId", id.UserID)
	q.Set("actorRoles", strings.Join(id.Roles, ","))

	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, g.sessionBrokerURL+"/sessions?"+q.Encode(), nil)
	if err != nil {
		internalError(w, err)
		return
	}
	g.doAndRelay(w, req)
}

// -- /sessions/{id}[/connect|/approve|/reject|/recording] -------------------
//
// The session routes the Gateway knows, and only those. Anything else under
// /sessions/ is a 404 that never reaches the Session Broker: a route added to the
// Broker is therefore not relayed raw by default — it is exposed when someone
// writes its case here, with its identity injection (ADR-0011).
//
//	GET        /sessions/{id}      the Gateway states who is asking, and with which roles
//	                               (ADR-0019); reading is free of the action budget
//	DELETE     /sessions/{id}      the Gateway states who is asking, and with which roles
//	                               (ADR-0017); charged to the user's action budget
//	POST       …/connect           the Gateway states who is asking (callerId)
//	POST       …/approve|reject    the Gateway states who decides, and with which roles
//	POST       …/review            the Gateway states who reviews a break-glass, and with which
//	                               roles; the client says only its outcome and note (ADR-0193)
//	GET        …/recording         served by the Command Recorder
//	GET        …/recording/video/segments/{sequence} served by the Video Recorder
//	GET        …/recording/video/events served by the Video Recorder
//	GET        …/recording/video/authors served by the Video Recorder (ADR-0206)

func (g *GatewayServer) handleSessionItem(w http.ResponseWriter, r *http.Request, id identity) {
	if sessionID, timeline, matched := splitVideoTimelinePath(r.URL.EscapedPath()); matched {
		if !usableVideoSessionID(sessionID) {
			writeVideoRecordingAPIError(w, http.StatusBadRequest, "VIDEO_RECORDING_INVALID_REQUEST", "invalid video recording path")
			return
		}
		if timeline == "authors" {
			g.handleSessionVideoAuthors(w, r, id, sessionID)
			return
		}
		g.handleSessionVideoEvents(w, r, id, sessionID)
		return
	}
	if sessionID, firstSequence, matched := splitVideoRecordingPath(r.URL.EscapedPath()); matched {
		if !usableVideoSessionID(sessionID) || firstSequence < 1 {
			writeVideoRecordingAPIError(w, http.StatusBadRequest, "VIDEO_RECORDING_INVALID_REQUEST", "invalid video recording path")
			return
		}
		g.handleSessionVideoRecording(w, r, id, sessionID, firstSequence)
		return
	}
	sessionID, action, ok := splitSessionPath(r.URL.Path)
	if !ok {
		http.NotFound(w, r)
		return
	}
	brokerPath := g.sessionBrokerURL + "/sessions/" + neturl.PathEscape(sessionID)

	if action == "shadow-availability" {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		g.forwardRead(w, r, brokerPath+"/shadow-availability", id)
		return
	}

	if action == "shadow-attach-ticket" {
		g.handleShadowAttachTicket(w, r, id, sessionID)
		return
	}

	if strings.HasPrefix(action, "shadow-requests/") && strings.HasSuffix(action, "/end") {
		w.Header().Set("Cache-Control", "no-store")
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !g.admitSessionAction(w, id) {
			return
		}
		parts := strings.Split(action, "/")
		if len(parts) != 3 || parts[0] != "shadow-requests" || parts[1] == "" || parts[2] != "end" {
			http.NotFound(w, r)
			return
		}
		var empty map[string]any
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&empty); err != io.EOF {
			http.Error(w, "Shadow end body must be empty", http.StatusBadRequest)
			return
		}
		g.forwardJSON(w, r.Context(), http.MethodPost, brokerPath+"/shadow-requests/"+neturl.PathEscape(parts[1])+"/end", map[string]any{"callerId": id.UserID, "actorRoles": id.Roles})
		return
	}
	if strings.HasPrefix(action, "shadow-requests/") && strings.HasSuffix(action, "/notification-ack") {
		w.Header().Set("Cache-Control", "no-store")
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !g.admitSessionAction(w, id) {
			return
		}
		parts := strings.Split(action, "/")
		if len(parts) != 3 || parts[0] != "shadow-requests" || parts[1] == "" || parts[2] != "notification-ack" {
			http.NotFound(w, r)
			return
		}
		var empty map[string]any
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&empty); err != io.EOF {
			http.Error(w, "notification acknowledgement body must be empty", http.StatusBadRequest)
			return
		}
		g.forwardJSON(w, r.Context(), http.MethodPost, brokerPath+"/shadow-requests/"+neturl.PathEscape(parts[1])+"/notification-ack", map[string]any{"callerId": id.UserID})
		return
	}
	if strings.HasPrefix(action, "shadow-requests/") && strings.HasSuffix(action, "/decision") {
		w.Header().Set("Cache-Control", "no-store")
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !g.admitSessionAction(w, id) {
			return
		}
		parts := strings.Split(action, "/")
		if len(parts) != 3 || parts[0] != "shadow-requests" || parts[1] == "" || parts[2] != "decision" {
			http.NotFound(w, r)
			return
		}
		var decision shadowDecisionPublicRequest
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&decision); err != nil || (decision.Decision != "approve" && decision.Decision != "reject") {
			http.Error(w, "invalid Shadow decision", http.StatusBadRequest)
			return
		}
		var extra any
		if err := dec.Decode(&extra); err != io.EOF {
			http.Error(w, "invalid Shadow decision", http.StatusBadRequest)
			return
		}
		g.forwardJSON(w, r.Context(), http.MethodPost, brokerPath+"/shadow-requests/"+neturl.PathEscape(parts[1])+"/decision", map[string]any{"callerId": id.UserID, "decision": decision.Decision})
		return
	}

	if strings.HasPrefix(action, "takeover-requests/") {
		w.Header().Set("Cache-Control", "no-store")
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !g.admitSessionAction(w, id) {
			return
		}
		parts := strings.Split(action, "/")
		if len(parts) != 3 || parts[0] != "takeover-requests" || parts[1] == "" ||
			(parts[2] != "decision" && parts[2] != "restore" && parts[2] != "attach" && parts[2] != "notification-ack") {
			http.NotFound(w, r)
			return
		}
		if parts[2] == "attach" {
			g.handleTakeoverAttachTicket(w, r, id, sessionID, parts[1])
			return
		}
		if parts[2] == "notification-ack" {
			var empty map[string]any
			dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&empty); err != io.EOF {
				http.Error(w, "takeover notification acknowledgement body must be empty", http.StatusBadRequest)
				return
			}
			g.forwardJSON(w, r.Context(), http.MethodPost, brokerPath+"/takeover-requests/"+neturl.PathEscape(parts[1])+"/notification-ack", map[string]any{"callerId": id.UserID})
			return
		}
		if parts[2] == "decision" {
			var decision takeoverDecisionPublicRequest
			dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&decision); err != nil ||
				(decision.Decision != "approve" && decision.Decision != "reject") {
				http.Error(w, "invalid takeover decision", http.StatusBadRequest)
				return
			}
			var extra any
			if err := dec.Decode(&extra); err != io.EOF {
				http.Error(w, "invalid takeover decision", http.StatusBadRequest)
				return
			}
			g.forwardJSON(w, r.Context(), http.MethodPost,
				brokerPath+"/takeover-requests/"+neturl.PathEscape(parts[1])+"/decision",
				map[string]any{"callerId": id.UserID, "decision": decision.Decision})
			return
		}
		var empty map[string]any
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&empty); (err != nil && err != io.EOF) || (err == nil && len(empty) != 0) {
			http.Error(w, "takeover restore body must be empty", http.StatusBadRequest)
			return
		}
		g.forwardJSON(w, r.Context(), http.MethodPost,
			brokerPath+"/takeover-requests/"+neturl.PathEscape(parts[1])+"/restore",
			map[string]any{"callerId": id.UserID})
		return
	}

	switch action {
	case "":
		switch r.Method {
		case http.MethodGet:
			g.forwardRead(w, r, brokerPath, id)
		case http.MethodDelete:
			// A refusal of somebody who may not end this session is an audit event, each
			// time: it is charged to the user's action budget first (ADR-0017), like the
			// other actions that write on every call.
			if !g.admitSessionAction(w, id) {
				return
			}
			// Who ends a session is the verified user, with the roles of that token: the
			// body is built here from nothing the client sent, so a client cannot end a
			// session as somebody else, nor give itself the role that may (ADR-0017).
			upstream, ok := g.forwardJSONStatusBuffered(w, r.Context(), http.MethodDelete, brokerPath,
				map[string]any{"callerId": id.UserID, "actorRoles": id.Roles})
			if !ok {
				return
			}
			defer upstream.Body.Close()
			if rejectUpstreamError(w, upstream) {
				return
			}
			revokeCtx, cancelRevoke := context.WithTimeout(context.WithoutCancel(r.Context()), 3*time.Second)
			revoked := g.revokeWebTerminals(revokeCtx, sessionID)
			cancelRevoke()
			if !revoked {
				http.Error(w, "session termination is pending access revocation", http.StatusServiceUnavailable)
				return
			}
			if contentType := upstream.Header.Get("Content-Type"); contentType != "" {
				w.Header().Set("Content-Type", contentType)
			}
			w.WriteHeader(upstream.StatusCode)
			if upstream.StatusCode != http.StatusNoContent && upstream.StatusCode != http.StatusNotModified {
				_, _ = io.Copy(w, upstream.Body)
			}
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}

	case "recording":
		g.handleSessionRecording(w, r, id, sessionID)

	case "attach-ticket":
		// One route for every browser stream (ADR-0201): the cookie of the session says whether it
		// is a screen; anything else is the SSH terminal's.
		if cookie, err := r.Cookie("ob_session_attach"); err == nil {
			for _, channel := range []struct {
				name  string
				store gatewayinfra.ScreenAttachStore
			}{{"screen", g.screenAttaches}, {workbenchChannel, g.workbenchAttaches}} {
				held, err := channel.store.HoldsCookie(r.Context(), cookie.Value, sessionID, time.Now())
				if err != nil {
					http.Error(w, "attach ticket unavailable", http.StatusServiceUnavailable)
					return
				}
				if held {
					g.handleScreenAttachTicket(w, r, channel.store, channel.name, id, sessionID, cookie.Value)
					return
				}
			}
		}
		g.handleSSHTerminalAttachTicket(w, r, id, sessionID, "terminal")

	case "sftp/attach-ticket":
		g.handleSSHTerminalAttachTicket(w, r, id, sessionID, "sftp")

	case "connect":
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		// Each call by the requester of an active session makes a Vault scope, a proxy
		// ticket and an audit event: it is charged to the user's action budget first
		// (ADR-0016), whatever the Broker will say.
		if !g.admitSessionAction(w, id) {
			return
		}
		// Only the requester may connect (ADR-0011, rule 7). The Gateway parses only
		// transport/screen choices; callerId and roles are always injected from the
		// verified token and are never accepted from the client's body.
		g.handleConnectAction(w, r, brokerPath+"/connect", sessionID, id)

	case "secret-injection-step-up":
		w.Header().Set("Cache-Control", "no-store")
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !g.admitSessionAction(w, id) {
			return
		}
		// The challenge request has no client-controlled fields. The verified identity
		// and roles are injected here; the Broker derives account/protocol from storage.
		data, readErr := io.ReadAll(io.LimitReader(r.Body, 1))
		if readErr != nil || len(data) != 0 {
			http.Error(w, "step-up request body must be empty", http.StatusBadRequest)
			return
		}
		g.forwardJSON(w, r.Context(), http.MethodPost, brokerPath+"/secret-injection-step-up",
			map[string]any{"callerId": id.UserID, "actorRoles": id.Roles})

	case "secret-injection":
		w.Header().Set("Cache-Control", "no-store")
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !g.admitSessionAction(w, id) {
			return
		}
		var proof secretInjectionProofRequest
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&proof); err != nil || proof.Challenge == "" || proof.Factor == "" {
			http.Error(w, "invalid secret injection proof", http.StatusBadRequest)
			return
		}
		var extra any
		if err := dec.Decode(&extra); err != io.EOF {
			http.Error(w, "invalid secret injection proof", http.StatusBadRequest)
			return
		}
		g.forwardJSON(w, r.Context(), http.MethodPost, brokerPath+"/secret-injection", secretInjectionBrokerRequest{
			CallerID: id.UserID, ActorRoles: id.Roles,
			Challenge: proof.Challenge, Factor: proof.Factor,
			TOTPCode: proof.TOTPCode, WebAuthnResponse: proof.WebAuthnResponse,
		})

	case "secret-paste-step-up":
		// An operator's password (ADR-0133): the factor for secret:paste, as the Vault secret's.
		w.Header().Set("Cache-Control", "no-store")
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !g.admitSessionAction(w, id) {
			return
		}
		data, readErr := io.ReadAll(io.LimitReader(r.Body, 1))
		if readErr != nil || len(data) != 0 {
			http.Error(w, "step-up request body must be empty", http.StatusBadRequest)
			return
		}
		g.forwardJSON(w, r.Context(), http.MethodPost, brokerPath+"/secret-paste-step-up",
			map[string]any{"callerId": id.UserID, "actorRoles": id.Roles})

	case "shadow-step-up":
		w.Header().Set("Cache-Control", "no-store")
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !g.admitSessionAction(w, id) {
			return
		}
		data, readErr := io.ReadAll(io.LimitReader(r.Body, 1))
		if readErr != nil || len(data) != 0 {
			http.Error(w, "step-up request body must be empty", http.StatusBadRequest)
			return
		}
		g.forwardJSON(w, r.Context(), http.MethodPost, brokerPath+"/shadow-step-up", map[string]any{"callerId": id.UserID, "actorRoles": id.Roles})

	case "shadow-requests":
		w.Header().Set("Cache-Control", "no-store")
		if r.Method == http.MethodGet {
			g.forwardRead(w, r, brokerPath+"/shadow-requests", id)
			return
		}
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !g.admitSessionAction(w, id) {
			return
		}
		var request shadowPublicRequest
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&request); err != nil || request.MFAProof.Challenge == "" || request.MFAProof.Factor == "" {
			http.Error(w, "invalid Shadow request", http.StatusBadRequest)
			return
		}
		var extra any
		if err := dec.Decode(&extra); err != io.EOF {
			http.Error(w, "invalid Shadow request", http.StatusBadRequest)
			return
		}
		g.forwardJSON(w, r.Context(), http.MethodPost, brokerPath+"/shadow-requests", shadowBrokerRequest{
			CallerID: id.UserID, ActorRoles: id.Roles, Justification: request.Justification,
			TicketReference: request.TicketReference, DurationMinutes: request.DurationMinutes, MFAProof: request.MFAProof,
		})

	case "takeover-step-up":
		w.Header().Set("Cache-Control", "no-store")
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !g.admitSessionAction(w, id) {
			return
		}
		data, readErr := io.ReadAll(io.LimitReader(r.Body, 1))
		if readErr != nil || len(data) != 0 {
			http.Error(w, "step-up request body must be empty", http.StatusBadRequest)
			return
		}
		g.forwardJSON(w, r.Context(), http.MethodPost, brokerPath+"/takeover-step-up",
			map[string]any{"callerId": id.UserID, "actorRoles": id.Roles})

	case "takeover-requests":
		w.Header().Set("Cache-Control", "no-store")
		if r.Method == http.MethodGet {
			g.forwardRead(w, r, brokerPath+"/takeover-requests", id)
			return
		}
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !g.admitSessionAction(w, id) {
			return
		}
		var request takeoverPublicRequest
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 32<<10))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&request); err != nil || request.MFAProof.Challenge == "" ||
			request.MFAProof.Factor == "" || (request.Mode != "shared" && request.Mode != "exclusive") {
			http.Error(w, "invalid takeover request", http.StatusBadRequest)
			return
		}
		var extra any
		if err := dec.Decode(&extra); err != io.EOF {
			http.Error(w, "invalid takeover request", http.StatusBadRequest)
			return
		}
		g.forwardJSON(w, r.Context(), http.MethodPost, brokerPath+"/takeover-requests",
			takeoverBrokerRequest{
				CallerID: id.UserID, ActorRoles: id.Roles, Mode: request.Mode,
				Justification: request.Justification, TicketReference: request.TicketReference,
				DurationMinutes: request.DurationMinutes, MFAProof: request.MFAProof,
			})

	case "secret-paste":
		// The proof of the factor only: no text crosses the Gateway here. The password goes later,
		// over the screen stream, encrypted for the proxy with the token this returns (ADR-0133).
		w.Header().Set("Cache-Control", "no-store")
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !g.admitSessionAction(w, id) {
			return
		}
		var proof secretInjectionProofRequest
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&proof); err != nil || proof.Challenge == "" || proof.Factor == "" {
			http.Error(w, "invalid secret paste proof", http.StatusBadRequest)
			return
		}
		var extra any
		if err := dec.Decode(&extra); err != io.EOF {
			http.Error(w, "invalid secret paste proof", http.StatusBadRequest)
			return
		}
		g.forwardJSON(w, r.Context(), http.MethodPost, brokerPath+"/secret-paste", secretInjectionBrokerRequest{
			CallerID: id.UserID, ActorRoles: id.Roles,
			Challenge: proof.Challenge, Factor: proof.Factor,
			TOTPCode: proof.TOTPCode, WebAuthnResponse: proof.WebAuthnResponse,
		})

	case "approve", "reject":
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		// A refusal that says something about the caller is an audit event: every
		// attempt is charged to the user's action budget first (ADR-0016).
		if !g.admitSessionAction(w, id) {
			return
		}
		// The decision is the verified user's, with the roles of the verified token.
		// The body is built here from nothing the client sent: a client cannot decide
		// as someone else, nor grant itself the approval role (ADR-0011, rule 5).
		g.forwardJSON(w, r.Context(), http.MethodPost, brokerPath+"/"+action,
			map[string]any{"decidedBy": id.UserID, "actorRoles": id.Roles})

	case "review":
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		// A refused review is an audit event, like a refused decision: charged first (ADR-0193).
		if !g.admitSessionAction(w, id) {
			return
		}
		// The client says what it concludes, and nothing else: an unknown field — a reviewedBy
		// or actorRoles of its own — is refused, and the reviewer is the verified user, with the
		// roles of the verified token (ADR-0193 §5, as ADR-0011 rule 5).
		var review struct {
			Outcome string `json:"outcome"`
			Note    string `json:"note"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&review); err != nil {
			http.Error(w, "invalid review", http.StatusBadRequest)
			return
		}
		var extra any
		if err := dec.Decode(&extra); err != io.EOF {
			http.Error(w, "invalid review", http.StatusBadRequest)
			return
		}
		g.forwardJSON(w, r.Context(), http.MethodPost, brokerPath+"/review", map[string]any{
			"reviewedBy": id.UserID, "actorRoles": id.Roles, "outcome": review.Outcome, "note": review.Note,
		})

	default:
		http.NotFound(w, r)
	}
}

// splitVideoTimelinePath: the metadata beside the frames, its events or its input authors.
func splitVideoTimelinePath(escapedPath string) (sessionID, timeline string, matched bool) {
	if !strings.HasPrefix(escapedPath, "/sessions/") {
		return "", "", false
	}
	parts := strings.Split(strings.TrimPrefix(escapedPath, "/sessions/"), "/")
	if len(parts) != 4 || parts[1] != "recording" || parts[2] != "video" || (parts[3] != "events" && parts[3] != "authors") {
		return "", "", false
	}
	sessionID, err := neturl.PathUnescape(parts[0])
	return sessionID, parts[3], err == nil
}

// readVideoTimelinePage checks a page request and says which page was asked; it has answered when
// ok is false.
func (g *GatewayServer) readVideoTimelinePage(w http.ResponseWriter, r *http.Request, kindAllowed bool) (cursor string, limit int32, markersOnly, ok bool) {
	refuse := func(message string) (string, int32, bool, bool) {
		writeVideoRecordingAPIError(w, http.StatusBadRequest, "VIDEO_RECORDING_INVALID_REQUEST", message)
		return "", 0, false, false
	}
	if r.Method != http.MethodGet {
		writeVideoRecordingAPIError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "method not allowed")
		return "", 0, false, false
	}
	if r.Body != nil && r.Body != http.NoBody {
		return refuse("video event requests do not accept a body")
	}
	query := r.URL.Query()
	for key, values := range query {
		if (key != "cursor" && key != "limit" && (key != "kind" || !kindAllowed)) || len(values) != 1 {
			return refuse("invalid video event query")
		}
	}
	if query.Has("kind") && query.Get("kind") != "markers" {
		return refuse("invalid video event kind")
	}
	cursor = query.Get("cursor")
	if len(cursor) > 1024 {
		return refuse("invalid video event cursor")
	}
	limit = 50
	if raw := query.Get("limit"); raw != "" {
		parsed, err := strconv.ParseInt(raw, 10, 32)
		if err != nil || parsed < 1 || parsed > 100 {
			return refuse("invalid video event limit")
		}
		limit = int32(parsed)
	}
	if g.videoRecorder == nil {
		writeVideoRecordingAPIError(w, http.StatusServiceUnavailable, "VIDEO_RECORDER_UNAVAILABLE", "video recording unavailable")
		return "", 0, false, false
	}
	return cursor, limit, query.Has("kind"), true
}

func writeVideoTimelinePage(w http.ResponseWriter, page any) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(page); err != nil {
		log.Printf("api-gateway: writing video event response failed: %v", err)
	}
}

func (g *GatewayServer) handleSessionVideoEvents(w http.ResponseWriter, r *http.Request, id identity, sessionID string) {
	cursor, limit, markersOnly, ok := g.readVideoTimelinePage(w, r, true)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	response, err := g.videoRecorder.GetVideoEvents(ctx, sessionID, cursor, limit, markersOnly, id.UserID, id.Roles)
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		writeVideoEventsError(w, err)
		return
	}
	result, err := toVideoEventsResponse(response, sessionID)
	if err != nil {
		log.Printf("api-gateway: Video Recorder returned invalid video event page: %v", err)
		writeVideoRecordingAPIError(w, http.StatusBadGateway, "VIDEO_RECORDER_INVALID_RESPONSE", "video recording unavailable")
		return
	}
	writeVideoTimelinePage(w, result)
}

func (g *GatewayServer) handleSessionVideoAuthors(w http.ResponseWriter, r *http.Request, id identity, sessionID string) {
	cursor, limit, _, ok := g.readVideoTimelinePage(w, r, false)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	response, err := g.videoRecorder.GetVideoInputAuthors(ctx, sessionID, cursor, limit, id.UserID, id.Roles)
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		writeVideoEventsError(w, err)
		return
	}
	result, err := toVideoAuthorsResponse(response)
	if err != nil {
		log.Printf("api-gateway: Video Recorder returned invalid video authors page: %v", err)
		writeVideoRecordingAPIError(w, http.StatusBadGateway, "VIDEO_RECORDER_INVALID_RESPONSE", "video recording unavailable")
		return
	}
	writeVideoTimelinePage(w, result)
}

type videoInputRunResponse struct {
	ActorUserID       string    `json:"actorUserId"`
	ActorKind         string    `json:"actorKind"`
	TakeoverRequestID string    `json:"takeoverRequestId,omitempty"`
	TakeoverMode      string    `json:"takeoverMode,omitempty"`
	FirstSequence     uint64    `json:"firstSequence"`
	LastSequence      uint64    `json:"lastSequence"`
	StartedAt         time.Time `json:"startedAt"`
	EndedAt           time.Time `json:"endedAt"`
	InputCount        uint64    `json:"inputCount"`
	KeyCount          uint64    `json:"keyCount"`
	PointerCount      uint64    `json:"pointerCount"`
}

type videoAuthorsResponse struct {
	Runs       []videoInputRunResponse `json:"runs"`
	NextCursor string                  `json:"nextCursor,omitempty"`
}

func toVideoAuthorsResponse(response *recordingv1.GetVideoInputAuthorsResponse) (videoAuthorsResponse, error) {
	if response == nil || len(response.GetRuns()) > 100 || !usableVideoCursor(response.GetNextCursor()) {
		return videoAuthorsResponse{}, fmt.Errorf("invalid video authors page bounds")
	}
	result := videoAuthorsResponse{Runs: make([]videoInputRunResponse, 0, len(response.GetRuns())), NextCursor: response.GetNextCursor()}
	var previous uint64
	for i, run := range response.GetRuns() {
		if run == nil || !validVideoInputAuthor(run.GetActorKind(), run.GetActorUserId(), run.GetTakeoverRequestId(), run.GetTakeoverMode()) ||
			run.GetFirstSequence() <= previous || run.GetLastSequence() < run.GetFirstSequence() || run.GetLastSequence() > uint64(math.MaxInt64) ||
			run.GetInputCount() == 0 || run.GetInputCount() > run.GetLastSequence()-run.GetFirstSequence()+1 ||
			run.GetKeyCount() > run.GetInputCount() || run.GetPointerCount() > run.GetInputCount()-run.GetKeyCount() ||
			run.GetStartedAt().CheckValid() != nil || run.GetEndedAt().CheckValid() != nil {
			return videoAuthorsResponse{}, fmt.Errorf("run %d is invalid", i)
		}
		previous = run.GetLastSequence()
		result.Runs = append(result.Runs, videoInputRunResponse{
			ActorUserID: run.GetActorUserId(), ActorKind: run.GetActorKind(), TakeoverRequestID: run.GetTakeoverRequestId(), TakeoverMode: run.GetTakeoverMode(),
			FirstSequence: run.GetFirstSequence(), LastSequence: run.GetLastSequence(), StartedAt: run.GetStartedAt().AsTime(), EndedAt: run.GetEndedAt().AsTime(),
			InputCount: run.GetInputCount(), KeyCount: run.GetKeyCount(), PointerCount: run.GetPointerCount(),
		})
	}
	return result, nil
}

func usableVideoCursor(cursor string) bool {
	if len(cursor) > 1024 {
		return false
	}
	for _, character := range cursor {
		if !((character >= 'a' && character <= 'z') || (character >= 'A' && character <= 'Z') ||
			(character >= '0' && character <= '9') || character == '_' || character == '-') {
			return false
		}
	}
	return true
}

// validVideoInputAuthor: who an input is attributed to (ADR-0206). Only the session's own user
// types outside a takeover.
func validVideoInputAuthor(kind, userID, requestID, mode string) bool {
	if !usableVideoSessionID(userID) || len(userID) > 256 ||
		(requestID != "" && (len(requestID) > 128 || !usableVideoSessionID(requestID))) {
		return false
	}
	switch kind {
	case "administrator", "system":
		return requestID != "" && (mode == "shared" || mode == "exclusive")
	case "requester":
		if requestID == "" {
			return mode == ""
		}
		return mode == "shared" || mode == "exclusive"
	}
	return false
}

type videoRecordingEventResponse struct {
	EventID    string    `json:"eventId"`
	SessionID  string    `json:"sessionId"`
	EventType  string    `json:"eventType"`
	Protocol   string    `json:"protocol"`
	Source     string    `json:"source"`
	AccountID  string    `json:"accountId"`
	OccurredAt time.Time `json:"occurredAt"`
	// An operator's password (ADR-0133): its size and salted fingerprint, never its text.
	PasteBytes        int    `json:"pasteBytes,omitempty"`
	PasteSalt         string `json:"pasteSalt,omitempty"`
	PasteSHA256       string `json:"pasteSha256,omitempty"`
	ActorUserID       string `json:"actorUserId,omitempty"`
	ActorKind         string `json:"actorKind,omitempty"`
	TakeoverRequestID string `json:"takeoverRequestId,omitempty"`
	InputSequence     uint64 `json:"inputSequence,omitempty"`
	InputKind         string `json:"inputKind,omitempty"`
	InputSHA256       string `json:"inputSha256,omitempty"`
	TakeoverMode      string `json:"takeoverMode,omitempty"`
}

type videoEventsResponse struct {
	Events     []videoRecordingEventResponse `json:"events"`
	NextCursor string                        `json:"nextCursor,omitempty"`
}

func toVideoEventsResponse(response *recordingv1.GetVideoEventsResponse, sessionID string) (videoEventsResponse, error) {
	if response == nil || len(response.GetEvents()) > 100 || !usableVideoCursor(response.GetNextCursor()) {
		return videoEventsResponse{}, fmt.Errorf("invalid video event page bounds")
	}
	result := videoEventsResponse{Events: make([]videoRecordingEventResponse, 0, len(response.GetEvents())), NextCursor: response.GetNextCursor()}
	var previous time.Time
	var previousID string
	for i, event := range response.GetEvents() {
		if event == nil || event.GetSessionId() != sessionID || len(event.GetEventId()) > 128 || !usableVideoSessionID(event.GetEventId()) ||
			!validVideoEventKind(event) || (event.GetProtocol() != "vnc" && event.GetProtocol() != "rdp") ||
			len(event.GetAccountId()) > 256 || !usableVideoSessionID(event.GetAccountId()) ||
			event.GetOccurredAt() == nil || event.GetOccurredAt().CheckValid() != nil {
			return videoEventsResponse{}, fmt.Errorf("event %d is invalid", i)
		}
		occurred := event.GetOccurredAt().AsTime()
		if i > 0 && (occurred.Before(previous) || (occurred.Equal(previous) && event.GetEventId() <= previousID)) {
			return videoEventsResponse{}, fmt.Errorf("event order is invalid")
		}
		previous, previousID = occurred, event.GetEventId()
		result.Events = append(result.Events, videoRecordingEventResponse{EventID: event.GetEventId(), SessionID: sessionID, EventType: event.GetEventType(), Protocol: event.GetProtocol(), Source: event.GetSource(), AccountID: event.GetAccountId(), OccurredAt: occurred,
			PasteBytes: int(event.GetPasteBytes()), PasteSalt: event.GetPasteSalt(), PasteSHA256: event.GetPasteSha256(),
			ActorUserID: event.GetActorUserId(), ActorKind: event.GetActorKind(), TakeoverRequestID: event.GetTakeoverRequestId(),
			InputSequence: event.GetInputSequence(), InputKind: event.GetInputKind(), InputSHA256: event.GetInputSha256(), TakeoverMode: event.GetTakeoverMode()})
	}
	return result, nil
}

// validVideoEventKind: a Vault secret's marker (no fingerprint), or an operator's password's (its
// size, salt and salted fingerprint, ADR-0133), as the Video Recorder writes them.
func validVideoEventKind(event *recordingv1.VideoRecordingEvent) bool {
	hex := func(value string, length int) bool {
		if len(value) != length {
			return false
		}
		for _, c := range value {
			if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
				return false
			}
		}
		return true
	}
	noInput := event.GetActorUserId() == "" && event.GetActorKind() == "" && event.GetTakeoverRequestId() == "" &&
		event.GetInputSequence() == 0 && event.GetInputKind() == "" && event.GetInputSha256() == "" && event.GetTakeoverMode() == ""
	switch {
	case event.GetEventType() == "secret_injection_started" && event.GetSource() == "vault":
		return event.GetPasteBytes() == 0 && event.GetPasteSalt() == "" && event.GetPasteSha256() == "" && noInput
	case event.GetEventType() == "secret_paste_started" && event.GetSource() == "operator":
		return event.GetPasteBytes() >= 1 && event.GetPasteBytes() <= 512 && hex(event.GetPasteSalt(), 32) && hex(event.GetPasteSha256(), 64) && noInput
	case event.GetEventType() == "screen_input" && (event.GetSource() == "requester" || event.GetSource() == "administrator" || event.GetSource() == "system"):
		return event.GetActorKind() == event.GetSource() &&
			validVideoInputAuthor(event.GetActorKind(), event.GetActorUserId(), event.GetTakeoverRequestId(), event.GetTakeoverMode()) &&
			event.GetInputSequence() != 0 && event.GetInputSequence() <= uint64(math.MaxInt64) &&
			(event.GetInputKind() == "key" || event.GetInputKind() == "pointer" || event.GetInputKind() == "release_all" || event.GetInputKind() == "resize") &&
			hex(event.GetInputSha256(), 64) && event.GetPasteBytes() == 0 && event.GetPasteSalt() == "" && event.GetPasteSha256() == ""
	}
	return false
}

func splitVideoRecordingPath(escapedPath string) (string, int64, bool) {
	if !strings.HasPrefix(escapedPath, "/sessions/") {
		return "", 0, false
	}
	parts := strings.Split(strings.TrimPrefix(escapedPath, "/sessions/"), "/")
	if len(parts) < 3 || parts[1] != "recording" || parts[2] != "video" {
		return "", 0, false
	}
	if len(parts) != 5 || parts[3] != "segments" {
		return "", 0, true
	}
	sessionID, err := neturl.PathUnescape(parts[0])
	if err != nil {
		return "", 0, true
	}
	sequence, err := strconv.ParseInt(parts[4], 10, 64)
	if err != nil {
		return sessionID, 0, true
	}
	return sessionID, sequence, true
}

func usableVideoSessionID(sessionID string) bool {
	if sessionID == "" || len(sessionID) > 256 || !utf8.ValidString(sessionID) {
		return false
	}
	for _, character := range sessionID {
		if unicode.IsControl(character) {
			return false
		}
	}
	return true
}

func (g *GatewayServer) handleSessionVideoRecording(w http.ResponseWriter, r *http.Request, id identity, sessionID string, firstSequence int64) {
	if r.Method != http.MethodGet {
		writeVideoRecordingAPIError(w, http.StatusMethodNotAllowed, "METHOD_NOT_ALLOWED", "method not allowed")
		return
	}
	if r.URL.RawQuery != "" || (r.Body != nil && r.Body != http.NoBody) {
		writeVideoRecordingAPIError(w, http.StatusBadRequest, "VIDEO_RECORDING_INVALID_REQUEST", "video recording requests do not accept a body or query parameters")
		return
	}
	if g.videoRecorder == nil {
		log.Printf("api-gateway: Video Recorder client is not configured")
		writeVideoRecordingAPIError(w, http.StatusServiceUnavailable, "VIDEO_RECORDER_UNAVAILABLE", "video recording unavailable")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	response, err := g.videoRecorder.GetVideoSegment(ctx, sessionID, firstSequence, id.UserID, id.Roles)
	if err != nil {
		if r.Context().Err() != nil {
			return
		}
		writeVideoRecordingError(w, err)
		return
	}
	result, err := toVideoSegmentResponse(response, sessionID, firstSequence)
	if err != nil {
		log.Printf("api-gateway: Video Recorder returned an invalid segment: %v", err)
		writeVideoRecordingAPIError(w, http.StatusBadGateway, "VIDEO_RECORDER_INVALID_RESPONSE", "video recording unavailable")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(result); err != nil {
		log.Printf("api-gateway: writing video segment response failed: %v", err)
	}
}

type videoSegmentResponse struct {
	SessionID     string               `json:"sessionId"`
	FirstSequence int64                `json:"firstSequence"`
	LastSequence  int64                `json:"lastSequence"`
	Frames        []videoFrameResponse `json:"frames"`
	Complete      bool                 `json:"complete"`
}

type videoFrameResponse struct {
	Timestamp time.Time `json:"timestamp"`
	FrameData []byte    `json:"frameData"`
	Codec     string    `json:"codec"`
}

func toVideoSegmentResponse(response *recordingv1.GetVideoSegmentResponse, sessionID string, firstSequence int64) (videoSegmentResponse, error) {
	if response == nil || response.GetSessionId() != sessionID ||
		response.GetFirstSequence() != firstSequence ||
		response.GetLastSequence() < firstSequence ||
		response.GetLastSequence()-firstSequence != int64(len(response.GetFrames()))-1 ||
		len(response.GetFrames()) == 0 {
		return videoSegmentResponse{}, fmt.Errorf("segment identity or sequence bounds do not match")
	}
	result := videoSegmentResponse{
		SessionID: sessionID, FirstSequence: firstSequence,
		LastSequence: response.GetLastSequence(), Complete: response.GetComplete(),
		Frames: make([]videoFrameResponse, 0, len(response.GetFrames())),
	}
	var totalBytes int64
	var lastTimestamp time.Time
	for index, frame := range response.GetFrames() {
		if frame == nil || frame.GetTs() == nil || frame.GetTs().CheckValid() != nil ||
			(frame.GetCodec() != "png" && frame.GetCodec() != "png-delta-v1" && frame.GetCodec() != "clipboard-text-v1") ||
			len(frame.GetFrameData()) == 0 || len(frame.GetFrameData()) > 4<<20 {
			return videoSegmentResponse{}, fmt.Errorf("frame %d is invalid", index)
		}
		// A partial frame (ADR-0092) is the FRAME_DELTA message of its own sequence, as the Recorder
		// validated it: checked again here, as the Recorder is a trust boundary.
		if frame.GetCodec() == "png-delta-v1" {
			message, err := screenstream.Decode(frame.GetFrameData())
			if err != nil || message.Type != screenstream.TypeFrameDelta || int64(message.Sequence) != firstSequence+int64(index) {
				return videoSegmentResponse{}, fmt.Errorf("frame %d is not the partial frame of its sequence", index)
			}
		}
		// A clipboard text (ADR-0096 §4) is the CLIPBOARD message of its own sequence, likewise.
		if frame.GetCodec() == "clipboard-text-v1" {
			message, err := screenstream.Decode(frame.GetFrameData())
			if err != nil || message.Type != screenstream.TypeClipboard || int64(message.Sequence) != firstSequence+int64(index) {
				return videoSegmentResponse{}, fmt.Errorf("frame %d is not the clipboard text of its sequence", index)
			}
		}
		totalBytes += int64(len(frame.GetFrameData()))
		if totalBytes > 4<<20 {
			return videoSegmentResponse{}, fmt.Errorf("segment exceeds the frame data limit")
		}
		timestamp := frame.GetTs().AsTime()
		if index > 0 && timestamp.Before(lastTimestamp) {
			return videoSegmentResponse{}, fmt.Errorf("frame timestamps are not ordered")
		}
		lastTimestamp = timestamp
		result.Frames = append(result.Frames, videoFrameResponse{
			Timestamp: timestamp, FrameData: frame.GetFrameData(), Codec: frame.GetCodec(),
		})
	}
	return result, nil
}

func writeVideoEventsError(w http.ResponseWriter, err error) {
	if status.Code(err) == codes.NotFound {
		writeVideoRecordingAPIError(w, http.StatusNotFound, "VIDEO_RECORDING_NOT_FOUND", "video recording not found")
		return
	}
	writeVideoRecordingError(w, err)
}

func writeVideoRecordingError(w http.ResponseWriter, err error) {
	switch status.Code(err) {
	case codes.InvalidArgument:
		writeVideoRecordingAPIError(w, http.StatusBadRequest, "VIDEO_RECORDING_INVALID_REQUEST", "invalid video recording request")
	case codes.PermissionDenied:
		writeVideoRecordingAPIError(w, http.StatusForbidden, "VIDEO_RECORDING_ACCESS_DENIED", "video recording access denied")
	case codes.NotFound:
		writeVideoRecordingAPIError(w, http.StatusNotFound, "VIDEO_SEGMENT_NOT_FOUND", "video segment not found")
	case codes.FailedPrecondition:
		writeVideoRecordingAPIError(w, http.StatusConflict, "VIDEO_RECORDING_CONFLICT", "video recording state conflict")
	case codes.Unavailable, codes.DeadlineExceeded:
		log.Printf("api-gateway: Video Recorder unavailable (gRPC status %s)", status.Code(err))
		writeVideoRecordingAPIError(w, http.StatusServiceUnavailable, "VIDEO_RECORDER_UNAVAILABLE", "video recording unavailable")
	default:
		log.Printf("api-gateway: Video Recorder request failed (gRPC status %s)", status.Code(err))
		writeVideoRecordingAPIError(w, http.StatusBadGateway, "VIDEO_RECORDER_ERROR", "video recording unavailable")
	}
}

type videoRecordingAPIError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func writeVideoRecordingAPIError(w http.ResponseWriter, statusCode int, code, message string) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(statusCode)
	if err := json.NewEncoder(w).Encode(videoRecordingAPIError{Code: code, Message: message}); err != nil {
		log.Printf("api-gateway: writing video recording error response failed: %v", err)
	}
}

// splitSessionPath splits "/sessions/{id}" or "/sessions/{id}/{action}". Any other
// shape — an empty id, a third segment — is not a session route.
type browserSFTPPolicy struct {
	UploadEnabled   bool `json:"uploadEnabled"`
	DownloadEnabled bool `json:"downloadEnabled"`
}

type brokerConnectionTicket struct {
	ProxyEndpoint        string             `json:"proxyEndpoint"`
	ProxyControlEndpoint string             `json:"proxyControlEndpoint"`
	Ticket               string             `json:"ticket"`
	Protocol             string             `json:"protocol"`
	ExpiresAt            time.Time          `json:"expiresAt"`
	BrowserSFTPPolicy    *browserSFTPPolicy `json:"browserSftpPolicy,omitempty"`
	DatabaseUser         string             `json:"databaseUser,omitempty"`
	DatabaseName         string             `json:"databaseName,omitempty"`
}

// databaseProtocols are the ones the Database Proxy opens (ADR-0237).
var databaseProtocols = []string{"postgresql", "mysql", "redis", "mongodb", "sqlserver"}

// nativeDatabaseResponse is what a person's own database client needs (ADR-0139).
type nativeDatabaseResponse struct {
	Protocol      string    `json:"protocol"`
	ProxyEndpoint string    `json:"proxyEndpoint"`
	Ticket        string    `json:"ticket"`
	ExpiresAt     time.Time `json:"expiresAt"`
	DatabaseUser  string    `json:"databaseUser"`
	DatabaseName  string    `json:"databaseName"`
}

type secretInjectionProofRequest struct {
	Challenge        string          `json:"challenge"`
	Factor           string          `json:"factor"`
	TOTPCode         string          `json:"totp_code,omitempty"`
	WebAuthnResponse json.RawMessage `json:"webauthn_response,omitempty"`
}

type secretInjectionBrokerRequest struct {
	CallerID         string          `json:"callerId"`
	ActorRoles       []string        `json:"actorRoles"`
	Challenge        string          `json:"challenge"`
	Factor           string          `json:"factor"`
	TOTPCode         string          `json:"totp_code,omitempty"`
	WebAuthnResponse json.RawMessage `json:"webauthn_response,omitempty"`
}

type shadowPublicRequest struct {
	Justification   string                      `json:"justification"`
	TicketReference string                      `json:"ticketReference"`
	DurationMinutes int                         `json:"durationMinutes"`
	MFAProof        secretInjectionProofRequest `json:"mfaProof"`
}
type shadowBrokerRequest struct {
	CallerID        string                      `json:"callerId"`
	ActorRoles      []string                    `json:"actorRoles"`
	Justification   string                      `json:"justification"`
	TicketReference string                      `json:"ticketReference"`
	DurationMinutes int                         `json:"durationMinutes"`
	MFAProof        secretInjectionProofRequest `json:"mfaProof"`
}
type shadowDecisionPublicRequest struct {
	Decision string `json:"decision"`
}
type takeoverPublicRequest struct {
	Mode            string                      `json:"mode"`
	Justification   string                      `json:"justification"`
	TicketReference string                      `json:"ticketReference"`
	DurationMinutes int                         `json:"durationMinutes"`
	MFAProof        secretInjectionProofRequest `json:"mfaProof"`
}
type takeoverBrokerRequest struct {
	CallerID        string                      `json:"callerId"`
	ActorRoles      []string                    `json:"actorRoles"`
	Mode            string                      `json:"mode"`
	Justification   string                      `json:"justification"`
	TicketReference string                      `json:"ticketReference"`
	DurationMinutes int                         `json:"durationMinutes"`
	MFAProof        secretInjectionProofRequest `json:"mfaProof"`
}
type takeoverDecisionPublicRequest struct {
	Decision string `json:"decision"`
}
type terminalAttachResponse struct {
	Protocol          string             `json:"protocol"`
	Channel           string             `json:"channel"`
	Attach            string             `json:"attach"`
	AttachID          string             `json:"attachId"`
	ExpiresAt         time.Time          `json:"expiresAt"`
	BrowserSFTPPolicy *browserSFTPPolicy `json:"browserSftpPolicy,omitempty"`
}
type screenAttachResponse struct {
	Protocol  string    `json:"protocol"`
	Attach    string    `json:"attach"`
	AttachID  string    `json:"attachId"`
	ExpiresAt time.Time `json:"expiresAt"`
}

// connectBody is the public body of POST /sessions/{id}/connect, optional (ADR-0132): the
// operator's screen choice for an RDP session. The Broker resolves it against the account's
// profile; the Gateway only checks its shape.
type connectBody struct {
	Screen    *connectScreenChoice `json:"screen,omitempty"`
	Transport string               `json:"transport,omitempty"`
}

type connectScreenChoice struct {
	Channel    string `json:"channel,omitempty"`
	ColorDepth int    `json:"colorDepth,omitempty"`
}

// brokerConnectRequest is what the Broker reads: the caller from the verified token, never
// from the body, and the screen choice as it came.
type brokerConnectRequest struct {
	CallerID  string               `json:"callerId"`
	Transport string               `json:"transport,omitempty"`
	Screen    *connectScreenChoice `json:"screen,omitempty"`
}

// readConnectBody reads the optional body: none, or one JSON object. Other fields are ignored, as
// they were before the body had any (a client's "callerId" never survives: the caller is the
// token's); a screen of the wrong shape is refused.
func readConnectBody(w http.ResponseWriter, r *http.Request) (connectBody, error) {
	var body connectBody
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4<<10))
	if err != nil {
		return body, err
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return body, nil
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(&body); err != nil {
		return body, err
	}
	if dec.More() {
		return body, errors.New("trailing data")
	}
	return body, nil
}

func (g *GatewayServer) handleConnectAction(w http.ResponseWriter, r *http.Request, url, sessionID string, id identity) {
	callerID := id.UserID
	choice, err := readConnectBody(w, r)
	if err != nil {
		http.Error(w, "invalid connect request", http.StatusBadRequest)
		return
	}
	if choice.Transport != "" && choice.Transport != "native" && choice.Transport != "web_terminal" && choice.Transport != "web_sftp" && choice.Transport != "workbench" {
		http.Error(w, "unsupported connect transport", http.StatusBadRequest)
		return
	}
	if choice.Transport == "web_terminal" && (choice.Screen != nil || g.sshTerminalSessions == nil || g.sshTerminalDialer == nil) {
		http.Error(w, "SSH web terminal unavailable", http.StatusServiceUnavailable)
		return
	}
	if choice.Transport == "workbench" && (choice.Screen != nil || g.workbenchDialer == nil) {
		http.Error(w, "database workbench unavailable", http.StatusServiceUnavailable)
		return
	}
	if choice.Transport == "web_sftp" {
		_, supportsChannel := g.sshTerminalDialer.(interface {
			DialChannel(context.Context, string, string, string) (*websocket.Conn, error)
		})
		if !g.sshSFTPEnabled || choice.Screen != nil || g.sshTerminalSessions == nil || g.sshTerminalDialer == nil || !supportsChannel {
			http.Error(w, "SSH browser SFTP unavailable", http.StatusServiceUnavailable)
			return
		}
	}
	body, _ := json.Marshal(brokerConnectRequest{CallerID: callerID, Transport: choice.Transport, Screen: choice.Screen})
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		internalError(w, err)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	id.Access.Write(req.Header)
	resp, err := g.httpClient.Do(req)
	if err != nil {
		http.Error(w, "upstream unavailable", http.StatusServiceUnavailable)
		return
	}
	defer resp.Body.Close()
	if rejectUpstreamError(w, resp) {
		return
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		http.Error(w, "upstream unavailable", http.StatusServiceUnavailable)
		return
	}
	if resp.StatusCode != http.StatusOK {
		w.WriteHeader(resp.StatusCode)
		_, _ = w.Write(data)
		return
	}
	var ticket brokerConnectionTicket
	if err := json.Unmarshal(data, &ticket); err != nil {
		http.Error(w, "invalid connection response", http.StatusBadGateway)
		return
	}
	if choice.Transport == "web_terminal" || choice.Transport == "web_sftp" {
		channel := "terminal"
		if choice.Transport == "web_sftp" {
			channel = "sftp"
			if ticket.BrowserSFTPPolicy == nil || (!ticket.BrowserSFTPPolicy.UploadEnabled && !ticket.BrowserSFTPPolicy.DownloadEnabled) {
				http.Error(w, "SSH browser SFTP unavailable", http.StatusServiceUnavailable)
				return
			}
		}
		stored := channel
		if ticket.Protocol == kubernetesProtocol && channel == "terminal" {
			stored = gatewayinfra.KubernetesAttachChannel // the same terminal, another proxy (ADR-0238)
		}
		if (ticket.Protocol != "ssh" && stored != gatewayinfra.KubernetesAttachChannel) || g.sshTerminalSessions == nil || g.sshTerminalDialer == nil || ticket.Ticket == "" || ticket.ProxyControlEndpoint == "" || !ticket.ExpiresAt.After(time.Now()) {
			http.Error(w, "SSH browser channel unavailable", http.StatusServiceUnavailable)
			return
		}
		attachID, err := g.sshTerminalSessions.RegisterConnection(r.Context(), gatewayinfra.SSHTerminalAttach{SessionID: sessionID, UserID: callerID, Channel: stored, Endpoint: ticket.ProxyControlEndpoint, Ticket: ticket.Ticket, ExpiresAt: ticket.ExpiresAt})
		if err != nil {
			http.Error(w, "SSH web terminal unavailable", http.StatusServiceUnavailable)
			return
		}
		cookieExpires := ticket.ExpiresAt
		cookie, cookieExpires, err := g.sshTerminalSessions.EnsureSessionCookie(r.Context(), sessionID, callerID, cookieExpires)
		if err != nil {
			http.Error(w, "SSH web terminal unavailable", http.StatusServiceUnavailable)
			return
		}
		attachPath := "/sessions/" + neturl.PathEscape(sessionID) + "/" + channel
		w.Header().Set("Cache-Control", "no-store")
		maxAge := int(time.Until(cookieExpires).Seconds())
		if maxAge < 1 {
			http.Error(w, "SSH connection expired", http.StatusConflict)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "ob_session_attach", Value: cookie, Path: "/sessions/" + neturl.PathEscape(sessionID), Expires: cookieExpires, MaxAge: maxAge, HttpOnly: true, Secure: g.screenCookieSecure, SameSite: http.SameSiteStrictMode})
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(terminalAttachResponse{Protocol: ticket.Protocol, Channel: channel, Attach: attachPath, AttachID: attachID, ExpiresAt: ticket.ExpiresAt, BrowserSFTPPolicy: ticket.BrowserSFTPPolicy})
		return
	}
	if choice.Transport == "workbench" {
		g.attachWorkbench(w, r, sessionID, callerID, ticket)
		return
	}
	// Asked for, and only then: the Broker says who to connect as when the ticket is one of the proxy's
	// native listener, and never otherwise. Nothing else of its answer is passed on.
	if choice.Transport == "native" && slices.Contains(databaseProtocols, ticket.Protocol) && ticket.DatabaseUser != "" && ticket.DatabaseName != "" && ticket.Ticket != "" && ticket.ProxyEndpoint != "" && ticket.ExpiresAt.After(time.Now()) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(nativeDatabaseResponse{Protocol: ticket.Protocol, ProxyEndpoint: ticket.ProxyEndpoint, Ticket: ticket.Ticket, ExpiresAt: ticket.ExpiresAt, DatabaseUser: ticket.DatabaseUser, DatabaseName: ticket.DatabaseName})
		return
	}
	// The internal proxy-control endpoint is never returned to a native client. A native SSH
	// client receives only its public TCP endpoint and one-use SSH ticket.
	if ticket.Protocol != "vnc" && ticket.Protocol != "rdp" {
		if ticket.Protocol != "" && ticket.Protocol != "ssh" {
			// No other client is given the proxy's own ticket.
			http.Error(w, "invalid connection response", http.StatusBadGateway)
			return
		}
		// Preserve the Broker's public response contract while removing the one
		// internal routing field that must never cross the Gateway boundary.
		var publicResponse map[string]json.RawMessage
		if err := json.Unmarshal(data, &publicResponse); err != nil || publicResponse == nil {
			http.Error(w, "invalid connection response", http.StatusBadGateway)
			return
		}
		delete(publicResponse, "proxyControlEndpoint")
		sanitized, err := json.Marshal(publicResponse)
		if err != nil {
			http.Error(w, "invalid connection response", http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(resp.StatusCode)
		_, _ = w.Write(sanitized)
		return
	}
	if g.screenDialer == nil || ticket.Ticket == "" || ticket.ProxyEndpoint == "" || !ticket.ExpiresAt.After(time.Now()) {
		// Do not leak a screen ticket to the browser when the secure attach path is unavailable.
		http.Error(w, "screen attach unavailable", http.StatusServiceUnavailable)
		return
	}
	attachPath := "/sessions/" + neturl.PathEscape(sessionID) + "/screen"
	expires := time.Now().Add(30 * time.Second)
	if ticket.ExpiresAt.Before(expires) {
		expires = ticket.ExpiresAt
	}
	attachID, err := g.screenAttaches.Register(r.Context(), gatewayinfra.ScreenAttach{SessionID: sessionID, UserID: callerID, Protocol: ticket.Protocol, Endpoint: ticket.ProxyEndpoint, Ticket: ticket.Ticket, ExpiresAt: expires})
	if err != nil {
		http.Error(w, "screen attach unavailable", http.StatusServiceUnavailable)
		return
	}
	// The cookie attaches nothing by itself: each connection also needs its own one-use ticket
	// (POST /sessions/{id}/attach-ticket, ADR-0201).
	cookie, cookieExpires, err := g.screenAttaches.EnsureSessionCookie(r.Context(), sessionID, callerID, ticket.ExpiresAt)
	if err != nil {
		http.Error(w, "screen attach unavailable", http.StatusServiceUnavailable)
		return
	}
	maxAge := int(time.Until(cookieExpires).Seconds())
	if maxAge < 1 {
		http.Error(w, "screen attach expired", http.StatusConflict)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: "ob_session_attach", Value: cookie, Path: "/sessions/" + neturl.PathEscape(sessionID), Expires: cookieExpires, MaxAge: maxAge, HttpOnly: true, Secure: g.screenCookieSecure, SameSite: http.SameSiteStrictMode})
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(screenAttachResponse{Protocol: ticket.Protocol, Attach: attachPath, AttachID: attachID, ExpiresAt: expires})
}

func (g *GatewayServer) handleScreenAttach(w http.ResponseWriter, r *http.Request, sessionID string) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if r.URL.RawQuery != "" {
		http.Error(w, "query parameters are not accepted", http.StatusBadRequest)
		return
	}
	if g.screenDialer == nil {
		http.Error(w, "screen attach unavailable", http.StatusServiceUnavailable)
		return
	}
	cookie, err := r.Cookie("ob_session_attach")
	if err != nil {
		http.Error(w, "screen attach expired or unavailable", http.StatusUnauthorized)
		return
	}
	if !g.admitAttachCookie(w, r, g.screenAttaches, cookie.Value, sessionID, "screen attach expired or unavailable") {
		return
	}
	client, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{"openbastion.screen.v1"}, OriginPatterns: g.screenOrigins})
	if err != nil {
		return
	}
	defer client.Close(websocket.StatusNormalClosure, "screen session ended")
	// The first message carries the one-use ticket (ADR-0201). Until it is spent, nothing is dialled
	// and nothing larger than that message is read.
	client.SetReadLimit(terminalstream.MaxControlBytes)
	ticket, err := readAttachTicket(r.Context(), client)
	var attach gatewayinfra.ScreenAttach
	if err == nil {
		attach, err = g.screenAttaches.Consume(r.Context(), cookie.Value, ticket, sessionID, time.Now())
	}
	if errors.Is(err, gatewayinfra.ErrAttachStoreUnavailable) {
		_ = client.Close(websocket.StatusTryAgainLater, "screen attach unavailable")
		return
	}
	if err != nil {
		writeScreenEnd(client, screenstream.EndCodeTicketInvalid, "ticket_invalid")
		_ = client.Close(websocket.StatusPolicyViolation, "invalid attach")
		return
	}
	ctx, giveBack := holdPlace(r.Context(), g.screenAttaches, sessionID, attach.AttachID)
	defer giveBack()
	if allowed, err := g.screenAttaches.AllowUpgrade(ctx, attach.UserID, time.Now()); err != nil || !allowed {
		_ = client.Close(websocket.StatusTryAgainLater, "screen upgrade rate limit")
		return
	}
	upstream, err := g.screenDialer.Dial(ctx, attach.Endpoint, attach.Ticket)
	if err != nil {
		_ = client.Close(websocket.StatusTryAgainLater, "screen proxy unavailable")
		return
	}
	defer upstream.Close(websocket.StatusNormalClosure, "gateway relay ended")
	// A clipboard text is the longest thing a client sends (ADR-0096 §6); the proxy holds a session
	// that may not paste to 64 bytes.
	client.SetReadLimit(screenstream.MaxClipboardInputBytes)
	upstream.SetReadLimit(screenstream.MaxPNGBytes + screenstream.HeaderSize + screenstream.MaxSessionIDBytes + 1024)
	if err := relayScreenWebSockets(ctx, client, upstream); err != nil {
		log.Printf("api-gateway: screen relay ended for session %s", sessionID)
	}
}

// validScreenInput reads a client's message as strictly as the proxy reads it: an input of 16
// bytes, a clipboard text (ADR-0096 §6), or an operator's password encrypted for the proxy
// (ADR-0133), which the Gateway checks for its form only: it cannot open it.
func validScreenInput(data []byte) error {
	if screenstream.IsClipboardInput(data) {
		_, err := screenstream.DecodeClipboardInput(data)
		return err
	}
	if screenstream.IsPasteInput(data) {
		_, err := screenstream.DecodePasteInput(data)
		return err
	}
	if len(data) != screenstream.InputMessageSize {
		return screenstream.ErrMalformedMessage
	}
	_, err := screenstream.DecodeInput(data, screenstream.MaxPixels, screenstream.MaxPixels)
	return err
}

func writeScreenEnd(conn *websocket.Conn, code uint16, text string) {
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	data, err := screenstream.Encode(screenstream.Message{Type: screenstream.TypeEnd, Sequence: 1, Timestamp: time.Now().UTC(), EndCode: code, Text: text})
	if err != nil {
		return
	}
	_ = conn.Write(ctx, websocket.MessageBinary, data)
}

func relayScreenWebSockets(ctx context.Context, client, upstream *websocket.Conn) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	errs := make(chan error, 2)
	go func() {
		for {
			typ, data, err := client.Read(ctx)
			if err != nil {
				errs <- err
				return
			}
			if typ != websocket.MessageBinary {
				errs <- screenstream.ErrMalformedMessage
				return
			}
			// An input of 16 bytes, a clipboard text (ADR-0096 §6) or an encrypted paste (ADR-0133):
			// each read as strictly as the proxy reads it, before it goes on.
			if err := validScreenInput(data); err != nil {
				errs <- err
				return
			}
			if err := upstream.Write(ctx, websocket.MessageBinary, data); err != nil {
				errs <- err
				return
			}
		}
	}()
	go func() {
		for {
			typ, data, err := upstream.Read(ctx)
			if err != nil {
				errs <- err
				return
			}
			if typ != websocket.MessageBinary {
				errs <- screenstream.ErrUnsupported
				return
			}
			if _, err := screenstream.Decode(data); err != nil {
				errs <- err
				return
			}
			if err := client.Write(ctx, websocket.MessageBinary, data); err != nil {
				errs <- err
				return
			}
		}
	}()
	err := <-errs
	cancel()
	return err
}

func splitSessionPath(path string) (sessionID, action string, ok bool) {
	rest := strings.TrimPrefix(path, "/sessions/")
	sessionID, action, hasAction := strings.Cut(rest, "/")
	// "/sessions/s1/" has a slash and no action: not a route either.
	shadowDecisionPath := strings.HasPrefix(action, "shadow-requests/") && strings.HasSuffix(action, "/decision") && strings.Count(action, "/") == 2
	shadowNotificationAckPath := strings.HasPrefix(action, "shadow-requests/") && strings.HasSuffix(action, "/notification-ack") && strings.Count(action, "/") == 2
	shadowEndPath := strings.HasPrefix(action, "shadow-requests/") && strings.HasSuffix(action, "/end") && strings.Count(action, "/") == 2
	takeoverNestedPath := strings.HasPrefix(action, "takeover-requests/") &&
		(strings.HasSuffix(action, "/decision") || strings.HasSuffix(action, "/restore") ||
			strings.HasSuffix(action, "/attach") || strings.HasSuffix(action, "/notification-ack")) &&
		strings.Count(action, "/") == 2
	if sessionID == "" || (strings.Contains(action, "/") && action != "sftp/attach-ticket" &&
		!shadowDecisionPath && !shadowNotificationAckPath && !shadowEndPath && !takeoverNestedPath) ||
		(hasAction && action == "") {
		return "", "", false
	}
	return sessionID, action, true
}

// -- GET /sessions/{id}/recording (docs/api/rest/openapi.yaml) ---------------------------------
//
// The text recording of a session, served by the Command Recorder. The
// Gateway's part is to say who reads, and with which roles: both are the
// verified token's (ADR-0022), and the Recorder writes the read to the audit
// under that name before it serves it. The access decision itself
// (recording:session:read, RBAC) is the Recorder's. Only page and pageSize are
// taken from the client's query — nothing else reaches the Recorder, so a
// client-supplied callerId or actorRoles cannot either.

func (g *GatewayServer) handleSessionRecording(w http.ResponseWriter, r *http.Request, id identity, sessionID string) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	q := neturl.Values{}
	for _, key := range []string{"page", "pageSize"} {
		if v := r.URL.Query().Get(key); v != "" {
			q.Set(key, v)
		}
	}
	q.Set("callerId", id.UserID)
	q.Set("actorRoles", strings.Join(id.Roles, ","))
	g.forwardPassthrough(w, r, http.MethodGet,
		g.commandRecorderURL+"/recorder/v1/sessions/"+neturl.PathEscape(sessionID)+"/commands?"+q.Encode())
}

// handleSessionSearch relays GET /sessions/search (ADR-0080): the search from the client, the
// caller and its roles from the verified token, nothing else.
func (g *GatewayServer) handleSessionSearch(w http.ResponseWriter, r *http.Request, id identity) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	q := neturl.Values{}
	for _, key := range []string{"q", "from", "to", "status", "protocol", "requestedBy", "privilegedAccountId", "breakGlass", "cursor"} {
		if v := r.URL.Query().Get(key); v != "" {
			q.Set(key, v)
		}
	}
	q.Set("callerId", id.UserID)
	q.Set("actorRoles", strings.Join(id.Roles, ","))
	g.forwardPassthrough(w, r, http.MethodGet, g.sessionBrokerURL+"/sessions/search?"+q.Encode())
}

// handleRecordingSearch relays GET /recordings/search (ADR-0080): q, from and to from the client,
// the caller and its roles from the verified token, nothing else.
func (g *GatewayServer) handleRecordingSearch(w http.ResponseWriter, r *http.Request, id identity) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	q := neturl.Values{}
	for _, key := range []string{"q", "from", "to"} {
		q.Set(key, r.URL.Query().Get(key))
	}
	q.Set("callerId", id.UserID)
	q.Set("actorRoles", strings.Join(id.Roles, ","))
	g.forwardPassthrough(w, r, http.MethodGet, g.commandRecorderURL+"/recorder/v1/search?"+q.Encode())
}

// -- GET/POST /vault/accounts (mirrors docs/api/rest/openapi.yaml) --------------------------
//
// GET lists accounts; POST onboards one. Neither has (yet) been seen
// enforcing the caller's role at this layer beyond requireAuth — real
// RBAC is Password Vault's own job (CheckAccess against
// "vault:account-admin:*"), consistent with the package doc comment: the
// Gateway's role here is identity injection, not the access decision
// itself.

func (g *GatewayServer) handleVaultAccountsCollection(w http.ResponseWriter, r *http.Request, id identity) {
	switch r.Method {
	case http.MethodGet:
		// List — page/pageSize pass through from the client's own query
		// string unchanged; actorRoles is appended here since a GET
		// carries no body for the Gateway to inject identity into (the
		// same reasoning, and the same query-string mechanism, as the
		// DELETE branch of handleVaultAccountItem below).
		q := r.URL.Query()
		q.Set("actorRoles", strings.Join(id.Roles, ","))
		g.forwardPassthrough(w, r, http.MethodGet, g.vaultURL+"/vault/v1/accounts?"+q.Encode())

	case http.MethodPost:
		// The Vault writes the creation, and who asked for it, to the audit first (ADR-0242).
		body, ok := bodyWithIdentity(w, r, map[string]any{"actorRoles": id.Roles, "actorId": id.UserID})
		if !ok || !g.siteExists(w, r.Context(), body) {
			return
		}
		g.forwardJSON(w, r.Context(), http.MethodPost, g.vaultURL+"/vault/v1/onboard-account", body)

	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// -- GET/DELETE /vault/accounts/{id}, POST /vault/accounts/{id}/rotate ----
//
// This is the one route in this increment that translates docs/api/rest/openapi.yaml's
// public REST shape into Password Vault's actual internal contract
// rather than passing the path straight through: docs/api/rest/openapi.yaml puts the account
// id in the URL for rotate; Password Vault's /vault/v1/rotate expects it
// in the JSON body instead (it predates this routing work). The Gateway
// bridges that here rather than changing Password Vault's already-tested
// internal contract to match a REST shape that was never exercised
// end-to-end until now.

func (g *GatewayServer) handleVaultAccountItem(w http.ResponseWriter, r *http.Request, id identity) {
	rest := strings.TrimPrefix(r.URL.Path, "/vault/accounts/")

	if accountID, ok := strings.CutSuffix(rest, "/rotate"); ok {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		// No secret is forwarded — Password Vault auto-generates one when
		// none is supplied (application.VaultService.Rotate), which is
		// the whole point of this endpoint taking no request body in
		// docs/api/rest/openapi.yaml: an operator triggers rotation, never invents the value.
		g.forwardJSON(w, r.Context(), http.MethodPost, g.vaultURL+"/vault/v1/rotate", map[string]any{
			// Who asked, as verified here: the actor of the rotation's audit events (ADR-0037).
			"accountId": accountID, "actorRoles": id.Roles, "actorId": id.UserID,
		})
		return
	}

	// PUT /vault/accounts/{id}/host-key pins (or re-pins) the target's host key (ADR-0039).
	// Only the key is taken from the client: who pins, and with which roles, are the
	// verified token's — the Vault audits the change under that name.
	if accountID, ok := strings.CutSuffix(rest, "/host-key"); ok {
		if r.Method != http.MethodPut {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if accountID == "" || strings.Contains(accountID, "/") {
			http.NotFound(w, r)
			return
		}
		var body struct {
			HostKey string `json:"hostKey"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&body); err != nil {
			http.Error(w, "the body is not a host key", http.StatusBadRequest)
			return
		}
		g.forwardJSON(w, r.Context(), http.MethodPut, g.vaultURL+"/vault/v1/accounts/"+neturl.PathEscape(accountID)+"/host-key", map[string]any{
			"hostKey": body.HostKey, "actorRoles": id.Roles, "actorId": id.UserID,
		})
		return
	}

	// PUT /vault/accounts/{id}/tls-pin pins the graphical target certificate and TLS name (ADR-0071).
	// The client supplies only the target identity; actor ID and roles always come from the verified token.
	if accountID, ok := strings.CutSuffix(rest, "/tls-pin"); ok {
		if r.Method != http.MethodPut {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if accountID == "" || strings.Contains(accountID, "/") {
			http.NotFound(w, r)
			return
		}
		var body struct {
			TLSCertificateSHA256 string `json:"tlsCertificateSha256"`
			TargetDomain         string `json:"targetDomain"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&body); err != nil {
			http.Error(w, "invalid TLS pin request", http.StatusBadRequest)
			return
		}
		g.forwardJSON(w, r.Context(), http.MethodPut, g.vaultURL+"/vault/v1/accounts/"+neturl.PathEscape(accountID)+"/tls-pin", map[string]any{
			"tlsCertificateSha256": body.TLSCertificateSHA256,
			"targetDomain":         body.TargetDomain,
			"actorRoles":           id.Roles,
			"actorId":              id.UserID,
		})
		return
	}

	// PUT /vault/accounts/{id}/screen-profile sets what a session on an RDP account may use for its
	// screen (ADR-0132). Only the profile is the client's, in its known fields; who sets it, and with
	// which roles, are the verified token's — the Vault checks, validates and audits.
	if accountID, ok := strings.CutSuffix(rest, "/screen-profile"); ok {
		if r.Method != http.MethodPut {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if accountID == "" || strings.Contains(accountID, "/") {
			http.NotFound(w, r)
			return
		}
		// The same per-user budget as the approval setting (ADR-0067): an account action.
		if !g.admitVaultAccountAction(w, id) {
			return
		}
		var body struct {
			ScreenProfile *struct {
				Channels          []string `json:"channels"`
				DefaultChannel    string   `json:"defaultChannel"`
				ColorDepths       []int    `json:"colorDepths"`
				DefaultColorDepth int      `json:"defaultColorDepth"`
			} `json:"screenProfile"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&body); err != nil {
			http.Error(w, "the body is {\"screenProfile\": {...} | null}", http.StatusBadRequest)
			return
		}
		g.forwardJSON(w, r.Context(), http.MethodPut, g.vaultURL+"/vault/v1/accounts/"+neturl.PathEscape(accountID)+"/screen-profile", map[string]any{
			"screenProfile": body.ScreenProfile, "actorRoles": id.Roles, "actorId": id.UserID,
		})
		return
	}

	// PUT /vault/accounts/{id}/browser-sftp-policy grants browser uploads/downloads independently.
	// Only the two booleans are client-controlled; actor identity and roles come from the verified token.
	if accountID, ok := strings.CutSuffix(rest, "/browser-sftp-policy"); ok {
		if r.Method != http.MethodPut {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if accountID == "" || strings.Contains(accountID, "/") {
			http.NotFound(w, r)
			return
		}
		if !g.admitVaultAccountAction(w, id) {
			return
		}
		var body struct {
			BrowserSFTPPolicy *struct {
				UploadEnabled   *bool `json:"uploadEnabled"`
				DownloadEnabled *bool `json:"downloadEnabled"`
			} `json:"browserSftpPolicy"`
		}
		dec := json.NewDecoder(io.LimitReader(r.Body, 16<<10))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&body); err != nil || body.BrowserSFTPPolicy == nil || body.BrowserSFTPPolicy.UploadEnabled == nil || body.BrowserSFTPPolicy.DownloadEnabled == nil {
			http.Error(w, "the body requires browserSftpPolicy.uploadEnabled and browserSftpPolicy.downloadEnabled booleans", http.StatusBadRequest)
			return
		}
		g.forwardJSON(w, r.Context(), http.MethodPut, g.vaultURL+"/vault/v1/accounts/"+neturl.PathEscape(accountID)+"/browser-sftp-policy", map[string]any{
			"browserSftpPolicy": body.BrowserSFTPPolicy, "actorRoles": id.Roles, "actorId": id.UserID,
		})
		return
	}

	// PUT /vault/accounts/{id}/ssh-tunnel-policy declares the exact destinations reachable by
	// local SSH forwarding (ADR-0204). Only the allowlist is client-controlled; actor and roles
	// are reconstructed from the verified token and the Vault audits before persisting.
	if accountID, ok := strings.CutSuffix(rest, "/ssh-tunnel-policy"); ok {
		if r.Method != http.MethodPut {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if accountID == "" || strings.Contains(accountID, "/") {
			http.NotFound(w, r)
			return
		}
		if !g.admitVaultAccountAction(w, id) {
			return
		}
		var body struct {
			SSHTunnelPolicy *sshtunnel.Policy `json:"sshTunnelPolicy"`
		}
		dec := json.NewDecoder(io.LimitReader(r.Body, 16<<10))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&body); err != nil || body.SSHTunnelPolicy == nil || body.SSHTunnelPolicy.Destinations == nil {
			http.Error(w, "the body requires sshTunnelPolicy.destinations (an empty list disables tunnels)", http.StatusBadRequest)
			return
		}
		g.forwardJSON(w, r.Context(), http.MethodPut, g.vaultURL+"/vault/v1/accounts/"+neturl.PathEscape(accountID)+"/ssh-tunnel-policy", map[string]any{
			"sshTunnelPolicy": body.SSHTunnelPolicy, "actorRoles": id.Roles, "actorId": id.UserID,
		})
		return
	}

	// POST /vault/accounts/{id}/command-policy/trial says what the SSH Proxy would do with a few lines
	// under a policy, stored or not (ADR-0228). It changes nothing, so it spends none of the budget of
	// the account changes; the Vault asks for the same right as the change.
	if accountID, ok := strings.CutSuffix(rest, "/command-policy/trial"); ok {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if accountID == "" || strings.Contains(accountID, "/") {
			http.NotFound(w, r)
			return
		}
		var body struct {
			CommandPolicy *cmdpolicy.Policy `json:"commandPolicy"`
			Lines         []string          `json:"lines"`
		}
		dec := json.NewDecoder(io.LimitReader(r.Body, 256<<10))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&body); err != nil || body.CommandPolicy == nil || body.CommandPolicy.Rules == nil || body.CommandPolicy.Otherwise == "" || len(body.Lines) == 0 {
			http.Error(w, "the body requires commandPolicy.rules, commandPolicy.otherwise and lines", http.StatusBadRequest)
			return
		}
		g.forwardJSON(w, r.Context(), http.MethodPost, g.vaultURL+"/vault/v1/accounts/"+neturl.PathEscape(accountID)+"/command-policy/trial", map[string]any{
			"commandPolicy": body.CommandPolicy, "lines": body.Lines, "actorRoles": id.Roles,
		})
		return
	}

	// PUT /vault/accounts/{id}/command-policy says which commands of an SSH session are permitted,
	// signalled or refused (ADR-0228). Only the policy is the client's; the Vault validates it, and
	// audits before persisting.
	if accountID, ok := strings.CutSuffix(rest, "/command-policy"); ok {
		if r.Method != http.MethodPut {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if accountID == "" || strings.Contains(accountID, "/") {
			http.NotFound(w, r)
			return
		}
		if !g.admitVaultAccountAction(w, id) {
			return
		}
		var body struct {
			CommandPolicy *cmdpolicy.Policy `json:"commandPolicy"`
		}
		dec := json.NewDecoder(io.LimitReader(r.Body, 64<<10))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&body); err != nil || body.CommandPolicy == nil || body.CommandPolicy.Rules == nil || body.CommandPolicy.Otherwise == "" {
			http.Error(w, "the body requires commandPolicy.rules and commandPolicy.otherwise (no rule and allow: every command is permitted)", http.StatusBadRequest)
			return
		}
		g.forwardJSON(w, r.Context(), http.MethodPut, g.vaultURL+"/vault/v1/accounts/"+neturl.PathEscape(accountID)+"/command-policy", map[string]any{
			"commandPolicy": body.CommandPolicy, "actorRoles": id.Roles, "actorId": id.UserID,
		})
		return
	}

	// PUT /vault/accounts/{id}/database-mode says whether the sessions of a database account may write
	// (ADR-0237). Only the mode is the client's; the Vault validates it, and audits before persisting.
	if accountID, ok := strings.CutSuffix(rest, "/database-mode"); ok {
		if r.Method != http.MethodPut {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if accountID == "" || strings.Contains(accountID, "/") {
			http.NotFound(w, r)
			return
		}
		if !g.admitVaultAccountAction(w, id) {
			return
		}
		var body struct {
			DatabaseMode string `json:"databaseMode"`
		}
		dec := json.NewDecoder(io.LimitReader(r.Body, 16<<10))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&body); err != nil || body.DatabaseMode == "" {
			http.Error(w, "the body requires databaseMode, read_only or read_write", http.StatusBadRequest)
			return
		}
		g.forwardJSON(w, r.Context(), http.MethodPut, g.vaultURL+"/vault/v1/accounts/"+neturl.PathEscape(accountID)+"/database-mode", map[string]any{
			"databaseMode": body.DatabaseMode, "actorRoles": id.Roles, "actorId": id.UserID,
		})
		return
	}

	// PUT /vault/accounts/{id}/database-identity makes a PostgreSQL account the creator of one account for
	// each session (ADR-0240). The Vault asks the target whether it may, and audits before persisting.
	if accountID, ok := strings.CutSuffix(rest, "/database-identity"); ok {
		if r.Method != http.MethodPut {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if accountID == "" || strings.Contains(accountID, "/") {
			http.NotFound(w, r)
			return
		}
		if !g.admitVaultAccountAction(w, id) {
			return
		}
		var body struct {
			DatabaseIdentity string `json:"databaseIdentity"`
			DatabaseProfile  string `json:"databaseProfile"`
		}
		dec := json.NewDecoder(io.LimitReader(r.Body, 16<<10))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&body); err != nil || body.DatabaseIdentity == "" || body.DatabaseProfile == "" {
			http.Error(w, "the body requires databaseIdentity, per_session, and databaseProfile", http.StatusBadRequest)
			return
		}
		g.forwardJSON(w, r.Context(), http.MethodPut, g.vaultURL+"/vault/v1/accounts/"+neturl.PathEscape(accountID)+"/database-identity", map[string]any{
			"databaseIdentity": body.DatabaseIdentity, "databaseProfile": body.DatabaseProfile, "actorRoles": id.Roles, "actorId": id.UserID,
		})
		return
	}

	// GET /vault/accounts/{id}/session-accounts lists the accounts a creator made on its database that are
	// still there, or may be (ADR-0240). The Vault decides who may read it, by the roles of the token.
	if accountID, ok := strings.CutSuffix(rest, "/session-accounts"); ok {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if accountID == "" || strings.Contains(accountID, "/") {
			http.NotFound(w, r)
			return
		}
		q := neturl.Values{"actorRoles": {strings.Join(id.Roles, ",")}}
		g.forwardPassthrough(w, r, http.MethodGet, g.vaultURL+"/vault/v1/accounts/"+neturl.PathEscape(accountID)+"/session-accounts?"+q.Encode())
		return
	}

	// PUT /vault/accounts/{id}/kubernetes-authority pins the authority and the name of the cluster of a
	// kubernetes account, and .../kubernetes-node-access says whether its container may reach the node
	// (ADR-0238). The Vault checks both, and audits before persisting.
	for _, action := range []string{"kubernetes-authority", "kubernetes-node-access"} {
		accountID, ok := strings.CutSuffix(rest, "/"+action)
		if !ok {
			continue
		}
		if r.Method != http.MethodPut {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if accountID == "" || strings.Contains(accountID, "/") {
			http.NotFound(w, r)
			return
		}
		if !g.admitVaultAccountAction(w, id) {
			return
		}
		var body struct {
			CertificateAuthority string `json:"certificateAuthority"`
			ServerName           string `json:"serverName"`
			NodeAccessAllowed    *bool  `json:"nodeAccessAllowed"`
		}
		dec := json.NewDecoder(io.LimitReader(r.Body, 80<<10))
		dec.DisallowUnknownFields()
		err := dec.Decode(&body)
		sent := map[string]any{"actorRoles": id.Roles, "actorId": id.UserID}
		authority := body.CertificateAuthority != "" && body.ServerName != ""
		switch {
		case err == nil && action == "kubernetes-authority" && authority && body.NodeAccessAllowed == nil:
			sent["certificateAuthority"], sent["serverName"] = body.CertificateAuthority, body.ServerName
		case err == nil && action == "kubernetes-node-access" && body.NodeAccessAllowed != nil && body.CertificateAuthority == "" && body.ServerName == "":
			sent["nodeAccessAllowed"] = *body.NodeAccessAllowed
		default:
			http.Error(w, "the body requires certificateAuthority and serverName, or nodeAccessAllowed", http.StatusBadRequest)
			return
		}
		g.forwardJSON(w, r.Context(), http.MethodPut, g.vaultURL+"/vault/v1/accounts/"+neturl.PathEscape(accountID)+"/"+action, sent)
		return
	}

	// PUT /vault/accounts/{id}/kerberos sets the realm and KDCs of an RDP account, whose sessions
	// then authenticate with Kerberos alone (ADR-0100). Only the realm and KDCs are the client's;
	// who sets them, and with which roles, are the verified token's — the Vault checks, normalizes
	// and audits. The service principal is never the client's: the proxy derives it from the
	// account's pinned target name.
	if accountID, ok := strings.CutSuffix(rest, "/kerberos"); ok {
		if r.Method != http.MethodPut {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if accountID == "" || strings.Contains(accountID, "/") {
			http.NotFound(w, r)
			return
		}
		if !g.admitVaultAccountAction(w, id) {
			return
		}
		var body struct {
			Kerberos *struct {
				Realm string   `json:"realm"`
				KDCs  []string `json:"kdcs"`
			} `json:"kerberos"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&body); err != nil {
			http.Error(w, "the body is {\"kerberos\": {\"realm\": ..., \"kdcs\": [...]} | null}", http.StatusBadRequest)
			return
		}
		g.forwardJSON(w, r.Context(), http.MethodPut, g.vaultURL+"/vault/v1/accounts/"+neturl.PathEscape(accountID)+"/kerberos", map[string]any{
			"kerberos": body.Kerberos, "actorRoles": id.Roles, "actorId": id.UserID,
		})
		return
	}

	// GET/PUT /vault/accounts/{id}/shadow-policy controls whether RDP/VNC sessions
	// may be observed. The caller identity and roles are always reconstructed from the JWT.
	if accountID, ok := strings.CutSuffix(rest, "/shadow-policy"); ok {
		if accountID == "" || strings.Contains(accountID, "/") {
			http.NotFound(w, r)
			return
		}
		switch r.Method {
		case http.MethodGet:
			q := r.URL.Query()
			q.Set("actorRoles", strings.Join(id.Roles, ","))
			g.forwardPassthrough(w, r, http.MethodGet, g.vaultURL+"/vault/v1/accounts/"+neturl.PathEscape(accountID)+"/shadow-policy?"+q.Encode())
		case http.MethodPut:
			if !g.admitVaultAccountAction(w, id) {
				return
			}
			var body struct {
				Enabled                *bool `json:"enabled"`
				ConsentRequired        *bool `json:"consentRequired"`
				DefaultDurationMinutes *int  `json:"defaultDurationMinutes"`
				TakeoverMaxMinutes     *int  `json:"takeoverMaxMinutes"`
			}
			dec := json.NewDecoder(io.LimitReader(r.Body, 16<<10))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&body); err != nil || body.Enabled == nil || body.ConsentRequired == nil || body.DefaultDurationMinutes == nil {
				http.Error(w, "the body requires enabled, consentRequired and defaultDurationMinutes", http.StatusBadRequest)
				return
			}
			policy := map[string]any{"enabled": *body.Enabled, "consentRequired": *body.ConsentRequired, "defaultDurationMinutes": *body.DefaultDurationMinutes, "actorRoles": id.Roles, "actorId": id.UserID}
			if body.TakeoverMaxMinutes != nil { // absent: the Vault keeps the stored value (ADR-0206)
				policy["takeoverMaxMinutes"] = *body.TakeoverMaxMinutes
			}
			g.forwardJSON(w, r.Context(), http.MethodPut, g.vaultURL+"/vault/v1/accounts/"+neturl.PathEscape(accountID)+"/shadow-policy", policy)
		default:
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		}
		return
	}

	// PUT /vault/accounts/{id}/ssh-authentication makes an SSH account open with a certificate and
	// erases its stored password for good (ADR-0226). The two fields are the client's, the second its
	// explicit word; who asks is the token's, and the Vault decides.
	if accountID, ok := strings.CutSuffix(rest, "/ssh-authentication"); ok {
		if r.Method != http.MethodPut {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if accountID == "" || strings.Contains(accountID, "/") {
			http.NotFound(w, r)
			return
		}
		if !g.admitVaultAccountAction(w, id) {
			return
		}
		var body struct {
			SSHAuthentication   string `json:"sshAuthentication"`
			EraseStoredPassword bool   `json:"eraseStoredPassword"`
		}
		dec := json.NewDecoder(io.LimitReader(r.Body, 16<<10))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&body); err != nil || body.SSHAuthentication == "" {
			http.Error(w, "the body is {\"sshAuthentication\": \"certificate\", \"eraseStoredPassword\": true}", http.StatusBadRequest)
			return
		}
		g.forwardJSON(w, r.Context(), http.MethodPut, g.vaultURL+"/vault/v1/accounts/"+neturl.PathEscape(accountID)+"/ssh-authentication", map[string]any{
			"sshAuthentication": body.SSHAuthentication, "eraseStoredPassword": body.EraseStoredPassword, "actorRoles": id.Roles, "actorId": id.UserID,
		})
		return
	}

	// PUT /vault/accounts/{id}/owner says who answers for the account, as the screens show it (ADR-0127).
	// Only the owner is the client's; the Vault checks it, and audits before persisting.
	if accountID, ok := strings.CutSuffix(rest, "/owner"); ok {
		if r.Method != http.MethodPut {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if accountID == "" || strings.Contains(accountID, "/") {
			http.NotFound(w, r)
			return
		}
		if !g.admitVaultAccountAction(w, id) {
			return
		}
		var body struct {
			Owner *string `json:"owner"`
		}
		dec := json.NewDecoder(io.LimitReader(r.Body, 16<<10))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&body); err != nil || body.Owner == nil {
			http.Error(w, "the body requires owner, empty for nobody", http.StatusBadRequest)
			return
		}
		g.forwardJSON(w, r.Context(), http.MethodPut, g.vaultURL+"/vault/v1/accounts/"+neturl.PathEscape(accountID)+"/owner", map[string]any{
			"owner": *body.Owner, "actorRoles": id.Roles, "actorId": id.UserID,
		})
		return
	}

	// PUT /vault/accounts/{id}/approval says whether a session on the account waits for another
	// person's approval (ADR-0067). The setting only is the client's; who sets it is the token's.
	if accountID, ok := strings.CutSuffix(rest, "/approval"); ok {
		if r.Method != http.MethodPut {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if accountID == "" || strings.Contains(accountID, "/") {
			http.NotFound(w, r)
			return
		}
		if !g.admitVaultAccountAction(w, id) {
			return
		}
		var body struct {
			ApprovalRequired *bool `json:"approvalRequired"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 16<<10)).Decode(&body); err != nil || body.ApprovalRequired == nil {
			http.Error(w, "the body is {\"approvalRequired\": true|false}", http.StatusBadRequest)
			return
		}
		g.forwardJSON(w, r.Context(), http.MethodPut, g.vaultURL+"/vault/v1/accounts/"+neturl.PathEscape(accountID)+"/approval", map[string]any{
			"approvalRequired": *body.ApprovalRequired, "actorRoles": id.Roles, "actorId": id.UserID,
		})
		return
	}

	switch r.Method {
	case http.MethodGet:
		g.forwardPassthrough(w, r, http.MethodGet, g.vaultURL+"/vault/v1/accounts/"+rest)

	case http.MethodDelete:
		// Same query-string identity injection as the GET-list branch of
		// handleVaultAccountsCollection — DELETE carries no body either.
		q := make(neturl.Values)
		q.Set("actorRoles", strings.Join(id.Roles, ","))
		q.Set("actorId", id.UserID)
		g.forwardPassthrough(w, r, http.MethodDelete, g.vaultURL+"/vault/v1/accounts/"+rest+"?"+q.Encode())

	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// -- /policies — GET lists them (ADR-0225), POST injects the identity on createdBy ----------------------

func (g *GatewayServer) handlePoliciesCollection(w http.ResponseWriter, r *http.Request, id identity) {
	if r.Method == http.MethodGet {
		g.listPolicies(w, r, id)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	// Same principle as session creation (docs/architecture/system-overview.md): who created a
	// policy is an audit-relevant fact, and it comes from the Gateway's
	// verified identity, never from what the client's own request body
	// claims. actorRoles is the same identity injection already applied
	// to vault account onboarding/rotation (handleVaultAccountsCollection
	// below) — Authorization now RBAC-gates CreatePolicy itself
	// (authz:policy-admin), so the Gateway must stop any caller from
	// claiming a role it doesn't actually hold here too.
	// actorId is whom the audit names (ADR-0225).
	body, ok := bodyWithIdentity(w, r, map[string]any{"createdBy": id.Username, "actorId": id.UserID, "actorRoles": id.Roles})
	if !ok {
		return
	}
	// The second factor of an allow only passes here, as for a withdrawal (ADR-0232 §4).
	ctx, cancel := policyChange(r)
	defer cancel()
	w.Header().Set("Cache-Control", "no-store")
	// An Authorization Service of before ADR-0236 ignores a field it does not know, and would write the
	// policy without its conditions. It has no such route: it refuses.
	route := "/authz/v1/policies"
	given := 0
	for name, value := range body {
		if sameField(name, "conditions") {
			given++
			if value != nil {
				route = "/authz/v1/policies/conditional"
			}
		}
	}
	if given > 1 { // which one is meant is nobody's guess to make
		http.Error(w, "conditions is given more than once", http.StatusBadRequest)
		return
	}
	g.forwardJSON(w, ctx, http.MethodPost, g.authorizationURL+route, body)
}
