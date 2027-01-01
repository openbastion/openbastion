// Package application implements SessionOrchestration
// (proto/access/v1/session_orchestration.proto, docs/api/grpc/README.md §3) plus the
// "Vault Authorizer" responsibility from the Session Broker's component
// diagram (docs/architecture/components.md, « Accès & Session »).
package application

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"maps"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/openbastion/openbastion/pkg/accesscontext"
	"github.com/openbastion/openbastion/pkg/cmdpolicy"
	"github.com/openbastion/openbastion/pkg/refusalbudget"
	"github.com/openbastion/openbastion/pkg/sshtunnel"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
)

// AuthorizationClient is the port to the Authorization Service
// (proto/authz/v1/authorization.proto, docs/api/grpc/README.md §8).
type AuthorizationClient interface {
	CheckAccess(ctx context.Context, actorRoles []string, resource, action string) (allowed bool, reason string, err error)
	// CheckAccessUnder is asked for the two actions whose policies may have conditions (ADR-0236).
	CheckAccessUnder(ctx context.Context, known accesscontext.Facts, actorRoles []string, resource, action string) (AccessDecision, error)
}

// VaultAuthorizer is the port to VaultAuthorization ONLY
// (proto/vault/v1/vault.proto, docs/api/grpc/README.md §5) — note there is no
// FetchCredential method on this interface. The Session Broker is
// structurally incapable of fetching a credential; that capability
// belongs to VaultCredentialIssuance, callable only by a proxy
// (ADR-0003). This is the invariant enforced at the Go type level, not
// just in documentation.
type VaultAuthorizer interface {
	AuthorizeScope(ctx context.Context, request ScopeRequest) (scopeToken string, expiresAt time.Time, err error)
}

// ScopeRequest is the connection a scope is asked for.
type ScopeRequest struct {
	SessionID, AccountID, ProxyServiceID string
	TTL                                  time.Duration
	// OperatorID and SessionEndsAt are for an account that makes one for each session (ADR-0240): who it
	// is made for, and when it must be gone. Without both, the Vault refuses such an account.
	OperatorID    string
	SessionEndsAt time.Time
	// Site the session goes through (ADR-0250); the Vault refuses another than the account's.
	Site string
}

// AuditEmitter is the port to AuditIngestion (proto/audit/v1/audit.proto). Every session
// lifecycle event carries details (its protocol, ADR-0160), so an emitter that cannot write
// them is not an emitter the Broker can run with.
type AuditEmitter interface {
	EmitEvent(ctx context.Context, actorID, action, resourceType, resourceID string, success bool) error
	EmitEventWithDetails(ctx context.Context, actorID, action, resourceType, resourceID string, details map[string]string, success bool) error
}

// ApprovalTicketInput distinguishes a string ticket from another JSON value. A malformed
// ticket type must be refused and audited just like a malformed ticket string.
type ApprovalTicketInput struct {
	Value    string
	IsString bool
}

func (s *SessionBrokerService) emitAudit(ctx context.Context, actorID, action, resourceType, resourceID string, details map[string]string, success bool) error {
	if len(details) == 0 {
		return s.audit.EmitEvent(ctx, actorID, action, resourceType, resourceID, success)
	}
	return s.audit.EmitEventWithDetails(ctx, actorID, action, resourceType, resourceID, details, success)
}

// protocolDetail is the detail every session lifecycle event carries (ADR-0160): the
// privileged-activity report counts sessions per protocol from it, and an event without it
// counts under "unknown". The protocol is never the caller's free text: a requested one has
// passed the proxy registry (proxies.Select) before any event is written, and a stored one
// is in a signed row (ADR-0116).
func protocolDetail(protocol string) map[string]string {
	return map[string]string{"protocol": protocol}
}

// AccountLookup resolves a privileged account's connection metadata —
// target host and username — never a secret (docs/api/rest/openapi.yaml: "GET
// /vault/accounts/{id}... métadonnées, jamais le secret"). The Broker
// needs this to tell a proxy where and as whom to connect; it has no
// other way to learn it, and this port cannot return secret material by
// construction (its return type has no field for it).
type AccountLookup interface {
	GetAccount(ctx context.Context, accountID string) (targetHost, targetUser, site string, err error)
	// CheckAccount returns the stored protocol, checks that protocol's target identity is
	// pinned, and reports whether another person must approve the session.
	CheckAccount(ctx context.Context, accountID string) (approvalRequired bool, accountProtocol string, err error)
	// GetScreenProfile is the screen profile of an RDP account (ADR-0132); nil: none, everything
	// allowed.
	GetScreenProfile(ctx context.Context, accountID string) (*domain.ScreenProfile, error)
	// GetBrowserSFTPPolicy returns per-direction browser transfer grants (ADR-0202).
	GetBrowserSFTPPolicy(ctx context.Context, accountID string) (domain.BrowserSFTPPolicy, error)
	// GetSSHTunnelPolicy returns the account allowlist for SSH local forwarding (ADR-0204).
	GetSSHTunnelPolicy(ctx context.Context, accountID string) (sshtunnel.Policy, error)
	// GetCommandPolicy returns the command policy of an SSH or Kubernetes account (ADR-0228). A Vault that does
	// not say is an error, never "no policy".
	GetCommandPolicy(ctx context.Context, accountID string) (cmdpolicy.Policy, error)
	// GetDatabaseIdentity returns what a native client has to name (ADR-0139): the database, and the role
	// of the account, or its profile when an account is made for each session (ADR-0240).
	GetDatabaseIdentity(ctx context.Context, accountID string) (role, database string, err error)
}

// ProxyClient is the port to a single proxy's ProxyControl.EstablishSession
// (proto/proxy/v1/proxy_control.proto, docs/api/grpc/README.md §4). It returns a
// connection_ticket — safe to hand to a client — never the scope token
// that was used to obtain it.
type BrowserSFTPProxyClient interface {
	EstablishSessionWithBrowserSFTPPolicy(ctx context.Context, sessionID, protocol, targetHost, targetUser, scopeToken string, ttl time.Duration, breakGlass bool, clipboard domain.ClipboardRights, screen domain.ScreenChoice, policy domain.BrowserSFTPPolicy) (proxyEndpoint, connectionTicket string, err error)
}

type BrowserSFTPProxyPolicySupport interface {
	SupportsBrowserSFTPPolicy(sessionID string) bool
}

// SSHTunnelProxyClient establishes an SSH session with the policies its account carries: tunnels
// (ADR-0204) and commands (ADR-0228). It fails when the proxy does not say it applies the latter.
type SSHTunnelProxyClient interface {
	EstablishSessionWithSSHTunnelPolicy(ctx context.Context, sessionID, protocol, targetHost, targetUser, scopeToken string, ttl time.Duration, breakGlass bool, clipboard domain.ClipboardRights, screen domain.ScreenChoice, browserSFTP domain.BrowserSFTPPolicy, actorID, accountID string, allowed bool, policy sshtunnel.Policy, commands cmdpolicy.Policy, site string) (proxyEndpoint, connectionTicket string, err error)
}

type SSHTunnelProxyPolicySupport interface {
	SupportsSSHTunnelPolicy(sessionID string) bool
}

// ScreenActorProxyClient is required for RDP/VNC admission: the proxy must receive the
// server-resolved requester identity so every later input can be attributed without trusting
// a browser-supplied actor field.
type ScreenActorProxyClient interface {
	EstablishScreenSession(ctx context.Context, sessionID, requesterID, accountID, protocol, targetHost, targetUser, site, scopeToken string, ttl time.Duration, clipboard domain.ClipboardRights, screen domain.ScreenChoice) (proxyEndpoint, connectionTicket string, err error)
}

// VaultTargetProxyClient opens the sessions whose proxy is told who they are for, to bound what one
// person holds, and nothing of the target: it learns that from the Vault. They are those of databases
// (ADR-0237 §18) and of Kubernetes (ADR-0238 §5). It is told the site of the target (ADR-0250), and fails
// when it does not say that it goes through it.
type VaultTargetProxyClient interface {
	// The command policy is that of an account whose proxy applies one, and is sent as for SSH.
	EstablishVaultTargetSession(ctx context.Context, sessionID, holderID, protocol, site, scopeToken string, ttl time.Duration, commands domain.AccountCommands) (proxyEndpoint, connectionTicket string, err error)
}

// NativeDatabaseProxyClient gives the ticket of a native client, for the public address of the proxy
// (ADR-0139). expiresAt is the ticket's end, not the session's.
type NativeDatabaseProxyClient interface {
	EstablishNativeDatabaseSession(ctx context.Context, sessionID, holderID, protocol, site, scopeToken string, ttl time.Duration) (proxyEndpoint, connectionTicket string, expiresAt time.Time, err error)
}

type ProxyClient interface {
	// breakGlass is the Broker's authorisation for a recording waiver (ADR-0009).
	// The proxy honours it only if it was itself configured to.
	EstablishSession(ctx context.Context, sessionID, protocol, targetHost, targetUser, scopeToken string, ttl time.Duration, breakGlass bool, clipboard domain.ClipboardRights, screen domain.ScreenChoice) (proxyEndpoint, connectionTicket string, err error)

	// RevokeSession tells the proxy that a session is ended (ADR-0018): its open
	// connections are cut, its unused tickets refused and it is never established
	// again. remaining is the time the session had left — what the proxy has to
	// remember. A nil error means the session can carry nothing any more; any other
	// answer means it may still be open, and the Broker must not say it was ended.
	// It is idempotent: asking again for a session already cut is not an error.
	RevokeSession(ctx context.Context, protocol, sessionID string, remaining time.Duration) error

	// InjectVaultSecret sends only a one-use scope to the proxy; credential material is fetched there.
	InjectVaultSecret(ctx context.Context, protocol, sessionID, accountID, scopeToken string) error
}

// RevocationMargin is added to the time a session has left when the Broker tells the
// proxy to remember its revocation: a ticket issued a moment before the end of the
// session, or a clock that is a little off, must not outlive the memory.
const RevocationMargin = time.Minute

// ApprovalNotifier tells whoever should know that a break-glass request is waiting,
// or has been decided (ADR-0012). It is a courtesy, not a control: it has no return
// value because nothing may depend on it — an implementation that cannot deliver logs
// and goes on, and must not block the caller. The Broker calls it only once the thing
// being announced has really happened (the request is saved; the decision has won
// its compare-and-swap).
type ApprovalNotifier interface {
	Notify(ctx context.Context, n domain.ApprovalNotification)
}

// WorkflowApprovalClient is the Session Broker's only route to ordinary
// approval requests. The Broker persists the session and its outbox before
// invoking this port; the Workflow Service owns approver resolution and decisions.
type WorkflowApprovalClient interface {
	CreateApprovalRequest(ctx context.Context, input domain.WorkflowApprovalInput) (*domain.WorkflowApprovalRequest, error)
	GetApprovalRequest(ctx context.Context, requestID string) (*domain.WorkflowApprovalRequest, error)
	ListPendingApprovals(ctx context.Context, actorID string, actorRoles []string, page, pageSize int) (domain.WorkflowApprovalPage, error)
	DecideApprovalRequest(ctx context.Context, requestID, actorID string, actorRoles []string, expectedRevision uint64, decision domain.WorkflowApprovalStatus, reason string) (*domain.WorkflowApprovalRequest, error)
	CancelApprovalRequest(ctx context.Context, requestID string, expectedRevision uint64, reasonCode string) (*domain.WorkflowApprovalRequest, error)
	// The review of a command line (ADR-0228 (c)). Both reads answer for actorID now, by the roles
	// they hold now: ErrNotFound for what is not theirs to decide, ErrConflict for what is over.
	ListPendingCommandReviews(ctx context.Context, actorID string, page, pageSize int) (domain.WorkflowApprovalPage, error)
	DecidableCommandReview(ctx context.Context, reviewID, actorID string) (*domain.WorkflowApprovalRequest, error)
	// ConsumeCommandReview uses an approval, once: ErrConflict when it cannot be, or no more.
	ConsumeCommandReview(ctx context.Context, reviewID string) (*domain.WorkflowApprovalRequest, error)
	// ResolveApprover is the manager who would decide for userID now, or domain.ErrNotFound.
	ResolveApprover(ctx context.Context, userID string) (string, error)
}

// ProxySelector resolves which proxy family serves a given protocol. ConnectDetails refuses RDP
// before issuing a Vault scope unless RDP_ENABLED turned it on (ADR-0088); the family owns
// revocation for that session either way.
type ProxySelector struct{}

const (
	databaseProxy   = "database-proxy"
	kubernetesProxy = "kubernetes-proxy"
)

func (ProxySelector) Select(protocol string) (proxyServiceID string, err error) {
	switch protocol {
	case "ssh":
		return "ssh-proxy", nil
	case "vnc", "rdp":
		return "rdp-vnc-proxy", nil
	case "postgresql", "mysql", "redis", "mongodb", "sqlserver":
		return databaseProxy, nil
	case "kubernetes":
		return kubernetesProxy, nil
	default:
		return "", fmt.Errorf("no proxy available for protocol %q", protocol)
	}
}

type SessionBrokerService struct {
	sessions domain.SessionRepository
	authz    AuthorizationClient
	vault    VaultAuthorizer
	audit    AuditEmitter
	accounts AccountLookup
	users    UserDirectory
	// proxy routes each admitted protocol to its own pool; protocol is resolved from
	// the stored session, never supplied by the operator at attach time.
	proxy     ProxyClient
	proxies   ProxySelector
	workflow  WorkflowApprovalClient
	mfaAction MFAActionClient
	// pasteProxy hands an operator's paste token to the screen proxy (ADR-0133); nil, no paste.
	pasteProxy PasteProxy

	// breakGlassMaxMinutes is both the switch and the limit of break-glass
	// (ADR-0009): zero — the default — means the platform does not grant it at all.
	breakGlassMaxMinutes int

	// breakGlassWithoutApproval is the weak mode (ADR-0011). Its zero value is the
	// strict one: a service wired by hand and never told anything about approval
	// asks for a second person rather than granting break-glass to one.
	breakGlassWithoutApproval bool
	approvalWindow            time.Duration
	maxPendingPerRequester    int

	// ticketPattern is the format of a ticket (ADR-0067); nil is the default one.
	ticketPattern *regexp.Regexp

	// now is the clock: injectable so that the deadline of a pending request and
	// the start of an approved session can be tested without waiting.
	now func() time.Time

	// notifier is optional (ADR-0012): nil means nobody is told, and the approvers
	// look at the list.
	notifier ApprovalNotifier

	// readRefusals bounds what the refused reads of one identity write to the audit
	// (ADR-0020). Never nil: the constructor gives the strict default.
	readRefusals *refusalbudget.Budget

	// unwritten are the expiries this process made and could not yet write (ADR-0034).
	unwritten unwrittenExpiries
	// unwrittenOverdue are the late-review alerts this process claimed and could not yet write,
	// and reviewDue how long a break-glass may wait for its review once over (ADR-0193 §7).
	unwrittenOverdue unwrittenExpiries
	reviewDue        time.Duration

	// rotator is told when a granted session ends, for a rotation after use (ADR-0037);
	// nil: nobody is.
	rotator AfterUseRotator
	logf    func(format string, args ...any)
	// reevaluation is the sweep of open sessions (ADR-0223); nil only in a service that never runs it.
	reevaluation *reevaluation
	// batchTiming bounds a batch of terminations (ADR-0224); zero is the default.
	batchTiming batchTiming
	// rdpEnabled opens connect to RDP sessions (ADR-0088); off by default.
	rdpEnabled bool
}

// BreakGlassResourcePrefix prefixes the RBAC resource that governs break-glass:
// "breakglass:account:{accountId}". A distinct resource, not a distinct action,
// because the Authorization Service matches policies on role and resource only.
// Having session:create on an account, or administering policies, grants nothing
// here: a policy on this resource has to exist, and be written for the purpose.
const BreakGlassResourcePrefix = "breakglass:account:"

// BreakGlassApproveResourcePrefix prefixes the RBAC resource that governs the
// approval of a break-glass request: "breakglass-approve:account:{accountId}"
// (ADR-0011). Its prefix differs from BreakGlassResourcePrefix on purpose: a policy
// "breakglass:*" — the requesters' — does not cover it, so being allowed to ask is
// not being allowed to approve.
const BreakGlassApproveResourcePrefix = "breakglass-approve:account:"

// SessionTerminateResourcePrefix prefixes the RBAC resource that lets somebody other
// than the requester end a session: "session-terminate:account:{accountId}"
// (ADR-0017). Its prefix differs from the others on purpose: being allowed to ask for
// access, or to approve an emergency, is not being allowed to cut somebody's session.
const SessionTerminateResourcePrefix = "session-terminate:account:"

// DefaultMaxPendingPerRequester is how many break-glass requests one requester may
// have waiting for a decision at once (ADR-0013): enough for an on-call person with a
// few incidents at the same time, few enough that one identity cannot drown the list
// and the channel the approvers read.
const DefaultMaxPendingPerRequester = 3

// DefaultBreakGlassApprovalWindow is how long a break-glass request waits for a
// decision when the platform says nothing: long enough for an on-call to be
// reached, short enough that a forgotten request does not linger as an open offer.
const DefaultBreakGlassApprovalWindow = 15 * time.Minute

// wellFormedAccountID says whether id has the shape of an identifier the platform
// issues: letters, digits and . _ : - only, starting with a letter or a digit, at most
// 128 characters.
func wellFormedAccountID(id string) bool {
	if id == "" || len(id) > 128 {
		return false
	}
	for i, r := range id {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		case i > 0 && (r == '.' || r == '_' || r == ':' || r == '-'):
		default:
			return false
		}
	}
	return true
}

// MinBreakGlassJustification is a floor against an accidental blank or a lone
// punctuation mark, not a judgement of quality: the justification is for the human
// who reviews the session afterwards.
const MinBreakGlassJustification = 10

// WithBreakGlass enables break-glass sessions of at most maxMinutes minutes.
// Zero or negative leaves it disabled.
func (s *SessionBrokerService) WithBreakGlass(maxMinutes int) *SessionBrokerService {
	if maxMinutes < 0 {
		maxMinutes = 0
	}
	s.breakGlassMaxMinutes = maxMinutes
	return s
}

// WithoutBreakGlassApproval is the weak mode of ADR-0011: a break-glass request that
// passes ADR-0009's locks is granted at once, as it was before the double validation
// existed. It has to be asked for by name, and the Broker announces it at start-up.
func (s *SessionBrokerService) WithoutBreakGlassApproval() *SessionBrokerService {
	s.breakGlassWithoutApproval = true
	return s
}

// WithBreakGlassApprovalWindow sets how long a request waits for its decision.
// Zero or negative keeps DefaultBreakGlassApprovalWindow.
func (s *SessionBrokerService) WithBreakGlassApprovalWindow(d time.Duration) *SessionBrokerService {
	if d > 0 {
		s.approvalWindow = d
	}
	return s
}

// WithMaxPendingPerRequester sets how many break-glass requests one requester may
// have waiting for a decision (ADR-0013). Zero or negative keeps
// DefaultMaxPendingPerRequester: there is no way to ask for "no limit", and a Broker
// built by hand without this call is strict, like it is for the approval itself.
func (s *SessionBrokerService) WithMaxPendingPerRequester(n int) *SessionBrokerService {
	if n > 0 {
		s.maxPendingPerRequester = n
	}
	return s
}

func (s *SessionBrokerService) maxPending() int {
	if s.maxPendingPerRequester > 0 {
		return s.maxPendingPerRequester
	}
	return DefaultMaxPendingPerRequester
}

// WithApprovalNotifier sets who is told of break-glass requests and decisions
// (ADR-0012). Nil, the default, tells nobody.
func (s *SessionBrokerService) WithApprovalNotifier(n ApprovalNotifier) *SessionBrokerService {
	s.notifier = n
	return s
}

func (s *SessionBrokerService) notify(ctx context.Context, n domain.ApprovalNotification) {
	if s.notifier != nil {
		s.notifier.Notify(ctx, n)
	}
}

// WithClock replaces the clock; for tests.
// WithRDP opens connect to RDP sessions (ADR-0088, RDP_ENABLED). Off by default.
func (s *SessionBrokerService) WithRDP(enabled bool) *SessionBrokerService {
	s.rdpEnabled = enabled
	return s
}

func (s *SessionBrokerService) WithClock(now func() time.Time) *SessionBrokerService {
	s.now = now
	s.readRefusals.WithClock(now)
	return s
}

// What a user's refused reads of a session may write to the audit (ADR-0020): the shared
// budget's strict defaults and bounds (pkg/refusalbudget).
const (
	DefaultReadAuditBurst         = refusalbudget.DefaultBurst
	DefaultReadAuditRatePerMinute = refusalbudget.DefaultRatePerMinute
	MaxReadAuditBurst             = refusalbudget.MaxBurst
	MaxReadAuditRatePerMinute     = refusalbudget.MaxRatePerMinute
)

// WithReadRefusalAudit sets the budget of what the refused reads of one identity write to
// the audit (ADR-0020): `burst` at once, then `perMinute` a minute. Zero or negative keeps
// the default: there is no way to ask for "everything" or for "nothing", and a Broker built
// by hand without this call is strict.
func (s *SessionBrokerService) WithReadRefusalAudit(burst, perMinute int) *SessionBrokerService {
	s.readRefusals = refusalbudget.New(burst, perMinute)
	if s.now != nil {
		s.readRefusals.WithClock(s.now)
	}
	return s
}

// ReadRefusalAudit says the budget the Broker really applies, for its start-up line.
func (s *SessionBrokerService) ReadRefusalAudit() (burst, perMinute int) {
	return s.readRefusals.Burst(), s.readRefusals.RatePerMinute()
}

func (s *SessionBrokerService) clock() time.Time {
	if s.now != nil {
		return s.now().UTC()
	}
	return time.Now().UTC()
}

func (s *SessionBrokerService) approvalRequired() bool { return !s.breakGlassWithoutApproval }

// checkPendingQuota is the early answer to "has this requester room for another
// request waiting?" (ADR-0013). It is asked after the Authorization Service, so that
// only someone with the authority to request learns anything from it, and it only
// applies when requests wait at all. SaveIfUnderPendingLimit holds the limit itself;
// this makes the common refusal exact and audited before anything is written.
func (s *SessionBrokerService) checkPendingQuota(ctx context.Context, requestedBy string, now time.Time, waits bool) error {
	if !waits {
		return nil
	}
	return s.countPending(ctx, requestedBy, now)
}

func (s *SessionBrokerService) tooManyPending() error {
	return fmt.Errorf("%w (at most %d per requester; one frees itself when it is decided or expires)", domain.ErrTooManyPending, s.maxPending())
}

func (s *SessionBrokerService) window() time.Duration {
	if s.approvalWindow > 0 {
		return s.approvalWindow
	}
	return DefaultBreakGlassApprovalWindow
}

func NewSessionBrokerService(sessions domain.SessionRepository, authz AuthorizationClient, vault VaultAuthorizer, audit AuditEmitter, accounts AccountLookup, proxy ProxyClient, users UserDirectory) *SessionBrokerService {
	return &SessionBrokerService{sessions: sessions, authz: authz, vault: vault, audit: AuditWithParties(sessions, audit), accounts: accounts, proxy: proxy, users: users,
		readRefusals: refusalbudget.New(0, 0), logf: log.Printf}
}

func (s *SessionBrokerService) WithWorkflowApprovalClient(client WorkflowApprovalClient) *SessionBrokerService {
	s.workflow = client
	return s
}

// CreateSession implements SessionOrchestration.CreateSession. A request that passes
// CheckAccess is granted immediately — unless the account requires another person's
// approval (ADR-0067): then ticket must follow the declared format, and the session waits
// as pending_approval for somebody holding session-approve:account:{id}. ticket is
// ignored on an account that requires no approval.
//
// Audit emission is fail-closed (docs/deployment/high-availability.md §1: "fail-closed sur tout ce qui
// touche... à l'audit"): if the audit event cannot be recorded, the
// session is not left active — an unauditable grant is not a valid grant.
func (s *SessionBrokerService) CreateSession(ctx context.Context, requestedBy string, actorRoles []string, privilegedAccountID, protocol, justification, ticket string, durationMinutes int) (*domain.Session, error) {
	return s.CreateSessionWithTicketInput(ctx, requestedBy, actorRoles, privilegedAccountID, protocol, justification, ApprovalTicketInput{Value: ticket, IsString: true}, durationMinutes)
}

func (s *SessionBrokerService) CreateSessionWithTicketInput(ctx context.Context, requestedBy string, actorRoles []string, privilegedAccountID, protocol, justification string, ticket ApprovalTicketInput, durationMinutes int) (*domain.Session, error) {
	return s.createSession(ctx, requestedBy, actorRoles, privilegedAccountID, protocol, justification, ticket, durationMinutes, false)
}

// CreateBreakGlassSession is CreateSession for an emergency (ADR-0009): the
// session, if granted, may run while the Command Recorder is down. It needs
// everything CreateSession needs, and on top of that a justification, a duration
// within the platform's limit, and a RBAC policy on breakglass:account:{id} — each
// refusal is audited as session.breakglass_requested, success=false.
func (s *SessionBrokerService) CreateBreakGlassSession(ctx context.Context, requestedBy string, actorRoles []string, privilegedAccountID, protocol, justification string, durationMinutes int) (*domain.Session, error) {
	return s.createSession(ctx, requestedBy, actorRoles, privilegedAccountID, protocol, justification, ApprovalTicketInput{IsString: true}, durationMinutes, true)
}

// authorizeBreakGlass says why a break-glass request is refused, or nil. The
// cheap, local conditions come first; the Authorization Service is asked last.
func (s *SessionBrokerService) authorizeBreakGlass(ctx context.Context, actorRoles []string, accountID, justification string, durationMinutes int) (AccessDecision, error) {
	refused := AccessDecision{}
	if s.breakGlassMaxMinutes <= 0 {
		return refused, fmt.Errorf("break-glass is not enabled on this platform")
	}
	// The account identifier is the requester's own input, and it ends up in what
	// approvers read — in the list, and in a chat channel (ADR-0012). A real
	// identifier is a plain word; anything else is not a request for a real account.
	if !wellFormedAccountID(accountID) {
		return refused, fmt.Errorf("the account identifier is not well-formed")
	}
	if utf8.RuneCountInString(strings.TrimSpace(justification)) < MinBreakGlassJustification {
		return refused, fmt.Errorf("a justification of at least %d characters is required", MinBreakGlassJustification)
	}
	if durationMinutes < 1 || durationMinutes > s.breakGlassMaxMinutes {
		return refused, fmt.Errorf("break-glass sessions last between 1 and %d minutes", s.breakGlassMaxMinutes)
	}
	d, err := s.authz.CheckAccessUnder(ctx, accesscontext.Of(ctx), actorRoles, BreakGlassResourcePrefix+accountID, "session:breakglass")
	if err != nil {
		// Fail closed: a waiver nobody could authorise is not granted.
		return refused, fmt.Errorf("%w: the Authorization Service could not be asked: %w", domain.ErrUnavailable, err)
	}
	if err := d.unmetError(); err != nil {
		return d, err
	}
	if !d.Allowed {
		return d, fmt.Errorf("no break-glass policy allows this: %s", d.Reason)
	}
	return d, nil
}

func (s *SessionBrokerService) createSession(ctx context.Context, requestedBy string, actorRoles []string, privilegedAccountID, protocol, justification string, ticket ApprovalTicketInput, durationMinutes int, breakGlass bool) (*domain.Session, error) {
	if _, err := s.proxies.Select(protocol); err != nil {
		return nil, fmt.Errorf("%w: %s", domain.ErrUnsupportedProtocol, protocol)
	}
	resource := "vault:account:" + privilegedAccountID
	right, err := s.authz.CheckAccessUnder(ctx, accesscontext.Of(ctx), actorRoles, resource, "session:create")
	if err != nil {
		return nil, fmt.Errorf("%w: checking access: %w", domain.ErrUnavailable, err)
	}

	now := s.clock()
	sess := &domain.Session{
		ID: randomID("session"), Protocol: protocol, RequesterID: requestedBy,
		PrivilegedAccountID: privilegedAccountID, Justification: justification, BreakGlass: breakGlass,
		CreatedAt: now, DurationMinutes: durationMinutes,
		ExpiresAt: now.Add(time.Duration(durationMinutes) * time.Minute),
	}

	if right.Conditional {
		sess.Access = domain.TakeAccessContext(accesscontext.Of(ctx))
	}
	// An emergency does not wait for the hours nor the network of the ordinary access (ADR-0236 §10): what
	// session:breakglass asks for is asked below, on its own. No policy at all, or a deny, refuses it.
	var waived []string
	if breakGlass {
		waived = right.Unmet
	}
	if !right.Allowed && len(waived) == 0 {
		sess.Status = domain.StatusDenied
		_ = s.sessions.Save(ctx, sess) // a denied attempt is still recorded — Full Auditability, docs/architecture/principles.md
		_ = s.emitAudit(ctx, requestedBy, "session.create", "session", sess.ID, right.explain(sess, protocolDetail(protocol)), false)
		if err := right.unmetError(); err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("access denied: %s", right.Reason)
	}

	// A session on an account that does not exist, or whose target's host key is not pinned,
	// could never start (ADR-0039): refused now, recorded and audited like any refusal, rather
	// than granted — or approved, for a break-glass — to fail at connect (ADR-0043).
	accountRequiresApproval, accountProtocol, err := s.accounts.CheckAccount(ctx, privilegedAccountID)
	if err != nil {
		if !errors.Is(err, domain.ErrAccountNotFound) && !errors.Is(err, domain.ErrAccountNotPinned) && !errors.Is(err, domain.ErrAccountTLSNotPinned) && !errors.Is(err, domain.ErrAccountCreator) && !errors.Is(err, domain.ErrUnsupportedProtocol) {
			return nil, fmt.Errorf("%w: checking the account: %w", domain.ErrUnavailable, err)
		}
		sess.Status = domain.StatusDenied
		_ = s.sessions.Save(ctx, sess)
		_ = s.emitAudit(ctx, requestedBy, "session.create", "session", sess.ID, protocolDetail(protocol), false)
		return nil, err
	}
	if protocol != accountProtocol {
		sess.Status = domain.StatusDenied
		_ = s.sessions.Save(ctx, sess)
		_ = s.emitAudit(ctx, requestedBy, "session.create", "session", sess.ID, protocolDetail(protocol), false)
		return nil, fmt.Errorf("%w: requested %s, account is %s", domain.ErrProtocolMismatch, protocol, accountProtocol)
	}
	// The contract's bounds, before anybody is asked to approve the request. A break-glass is held
	// to the platform's own limit instead, by authorizeBreakGlass.
	if !breakGlass && !domain.ValidSessionMinutes(durationMinutes) {
		// A refused length is not kept: it may not even fit the column.
		sess.DurationMinutes, sess.ExpiresAt = 0, now
		sess.Status = domain.StatusDenied
		_ = s.sessions.Save(ctx, sess)
		_ = s.emitAudit(ctx, requestedBy, "session.create", "session", sess.ID, protocolDetail(protocol), false)
		return nil, domain.ErrInvalidDuration
	}
	// A screen's recording cannot be waived (ADR-0069 rule 5, ADR-0071 §8): a break-glass request
	// on an RDP or VNC account could never start, so it is refused now, recorded and audited like
	// any refused waiver, before anybody is asked to approve it (ADR-0043).
	if breakGlass && (protocol == "rdp" || protocol == "vnc") {
		sess.Status = domain.StatusDenied
		_ = s.sessions.Save(ctx, sess)
		_ = s.audit.EmitEvent(ctx, requestedBy, "session.breakglass_requested", "session", sess.ID, false)
		return nil, domain.ErrBreakGlassNotForScreens
	}
	if family, _ := s.proxies.Select(protocol); breakGlass && (family == databaseProxy || family == kubernetesProxy) {
		sess.Status = domain.StatusDenied
		_ = s.sessions.Save(ctx, sess)
		_ = s.audit.EmitEvent(ctx, requestedBy, "session.breakglass_requested", "session", sess.ID, false)
		if family == kubernetesProxy {
			return nil, domain.ErrBreakGlassNotForKubernetes
		}
		return nil, domain.ErrBreakGlassNotForDatabases
	}
	if breakGlass {
		// A break-glass request keeps its own rules and its own approvers (ADR-0011). It
		// waits when the platform says break-glass waits — and, whatever the platform
		// says, when the account requires approval (ADR-0067): an emergency waives the
		// recording, not the second person the account asks for.
		waits := s.approvalRequired() || accountRequiresApproval
		// A refused waiver is a denied session, and an audited one. It is recorded
		// under its own action so a reviewer can list every break-glass attempt,
		// granted or not, without sifting ordinary session.create events.
		emergency, refusal := s.authorizeBreakGlass(ctx, actorRoles, privilegedAccountID, justification, durationMinutes)
		if refusal == nil {
			refusal = s.checkPendingQuota(ctx, requestedBy, now, waits)
		}
		right = emergency // whose end is the session's, not that of the ordinary access
		if right.Conditional {
			sess.Access = domain.TakeAccessContext(accesscontext.Of(ctx))
		}
		details := right.explain(sess, nil)
		if len(waived) > 0 {
			details["conditions_waived"] = strings.Join(waived, ",")
		}
		if err := refusal; err != nil {
			sess.Status = domain.StatusDenied
			_ = s.sessions.Save(ctx, sess)
			_ = s.emitAudit(ctx, requestedBy, "session.breakglass_requested", "session", sess.ID, details, false)
			return nil, fmt.Errorf("break-glass refused: %w", err)
		}
		s.grantCapabilities(ctx, sess, actorRoles)
		// Fail-closed like the grant itself: an emergency access that cannot be
		// audited is not granted.
		if err := s.emitAudit(ctx, requestedBy, "session.breakglass_requested", "session", sess.ID, details, true); err != nil {
			sess.Status = domain.StatusDenied
			_ = s.sessions.Save(ctx, sess)
			return nil, fmt.Errorf("%w: cannot grant break-glass: audit emission failed (fail-closed, docs/deployment/high-availability.md §1): %w", domain.ErrUnavailable, err)
		}
		if waits {
			// Not granted: waiting for a second person (ADR-0011). Nothing is
			// audited as session.create, because nothing has been created that
			// anyone could connect to; the approval is what grants.
			sess, err := s.savePending(ctx, sess, now, "session.breakglass_requested", domain.NotifyBreakGlassRequested, details)
			if err != nil {
				return nil, fmt.Errorf("break-glass refused: %w", err)
			}
			return sess, nil
		}
	} else if accountRequiresApproval {
		s.grantCapabilities(ctx, sess, actorRoles)
		return s.requestApproval(ctx, sess, ticket, now)
	}
	if !breakGlass {
		s.grantCapabilities(ctx, sess, actorRoles)
	}
	sess.ExpiresAt = right.bound(sess.ExpiresAt)
	return s.grant(ctx, sess)
}

// grantCapabilities asks for what the holder's roles let them do in the session, now that they are
// known: the clipboard of an RDP session, each direction its own right (ADR-0096), carried to the
// proxy at connect, or the tunnel of an SSH one (ADR-0204).
func (s *SessionBrokerService) grantCapabilities(ctx context.Context, sess *domain.Session, roles []string) {
	switch sess.Protocol {
	case "rdp":
		sess.ClipboardToTarget, sess.ClipboardFromTarget = s.clipboardRights(ctx, roles, sess.PrivilegedAccountID)
	case "ssh":
		allowed, _, err := s.authz.CheckAccess(ctx, roles, SSHTunnelResourcePrefix+sess.PrivilegedAccountID, "session:tunnel:open")
		sess.SSHTunnelAllowed = err == nil && allowed
		if err != nil {
			log.Printf("session-broker: SSH tunnel capability denied for session %s: Authorization unavailable", sess.ID)
		}
	}
}

// keepDenied keeps the row of a request that was refused. One made for somebody else leaves its event
// only: its row would show among the sessions of a person who asked for nothing (ADR-0207).
func (s *SessionBrokerService) keepDenied(ctx context.Context, sess *domain.Session) error {
	sess.Status = domain.StatusDenied
	if sess.OnBehalfOf != "" {
		return nil
	}
	return s.sessions.Save(ctx, sess)
}

// grant makes sess active, once its session.create event is written.
func (s *SessionBrokerService) grant(ctx context.Context, sess *domain.Session) (*domain.Session, error) {
	sess.Status = domain.StatusActive
	// A break-glass granted without a second person owes its review all the more (ADR-0193 §1):
	// the debt is written by the very write that grants.
	sess.ReviewOwed = sess.BreakGlass
	details := accessDetails(sess.Access, protocolDetail(sess.Protocol))
	if sess.Protocol == "ssh" {
		details["ssh_tunnel_allowed"] = strconv.FormatBool(sess.SSHTunnelAllowed)
	}
	if err := s.emitAudit(ctx, sess.RequesterID, "session.create", "session", sess.ID, details, true); err != nil {
		_ = s.keepDenied(ctx, sess)
		return nil, fmt.Errorf("%w: cannot grant session: audit emission failed (fail-closed, docs/deployment/high-availability.md §1): %w", domain.ErrUnavailable, err)
	}
	if err := s.sessions.Save(ctx, sess); err != nil {
		return nil, fmt.Errorf("%w: saving session: %w", domain.ErrUnavailable, err)
	}
	return sess, nil
}

// The Authorization Service resources a policy names to let somebody use the clipboard of an RDP
// session on an account (ADR-0096), one per direction, with the action session:clipboard:
// clipboard:to-target:{accountId} to paste on the target, clipboard:from-target:{accountId} to copy
// from it.
const (
	SSHTunnelResourcePrefix           = "ssh-tunnel:account:"
	ClipboardToTargetResourcePrefix   = "clipboard:to-target:"
	ClipboardFromTargetResourcePrefix = "clipboard:from-target:"
)

// clipboardRights asks the Authorization Service for both directions. A direction it does not
// grant, or that it could not be asked about, is refused: the session opens all the same, without
// it (ADR-0096 §1, refused by default).
func (s *SessionBrokerService) clipboardRights(ctx context.Context, actorRoles []string, accountID string) (toTarget, fromTarget bool) {
	toTarget, _, err := s.authz.CheckAccess(ctx, actorRoles, ClipboardToTargetResourcePrefix+accountID, "session:clipboard")
	if err != nil {
		toTarget = false
	}
	fromTarget, _, err = s.authz.CheckAccess(ctx, actorRoles, ClipboardFromTargetResourcePrefix+accountID, "session:clipboard")
	if err != nil {
		fromTarget = false
	}
	return toTarget, fromTarget
}

// SessionReadResourcePrefix is the Authorization Service resource a policy names to let
// somebody READ the sessions of an account (ADR-0019): session-read:account:{accountId}.
// It is distinct from vault:, breakglass:, breakglass-approve: and session-terminate: —
// being allowed to open, approve or end a session is not being allowed to read the
// justification and the requester of somebody else's.
const SessionReadResourcePrefix = "session-read:account:"

// GetSession implements SessionOrchestration.GetSession (ADR-0019). The returned
// status reflects expiry lazily (domain.Session.EffectiveStatus) without
// mutating the stored record — a stand-in for the Scheduler's not-yet-
// implemented expiration sweep (docs/roadmap.md §2).
//
// callerID and actorRoles are the Gateway's — the verified user, never the request's.
// A session is read by its requester, always; by the person who decided it, which is the
// record of their own decision; and by somebody holding a policy on
// session-read:account:{privilegedAccountId}, refused by default. Anybody else is refused.
// The order is the session (ErrNotFound), then the caller (ErrForbidden): a caller with no
// right learns nothing of the session, and the refusal does not name the account, the
// requester or anything else in the record.
//
// Reading changes nothing in the session store, and what it writes to the audit depends on
// what it did. A read by the requester or by the person who decided the session writes
// nothing: they are given nothing they did not have. A read served on the strength of a
// policy is an event, written BEFORE it is served, and not served without it (ADR-0021). A
// refusal is an event too, but best effort and within the caller's own budget (ADR-0020):
// it discloses nothing, so a refusal that could not be recorded is still the same refusal.
func (s *SessionBrokerService) GetSession(ctx context.Context, id, callerID string, actorRoles []string) (*domain.Session, error) {
	if callerID == "" {
		return nil, fmt.Errorf("%w: reading a session needs an authenticated user", domain.ErrForbidden)
	}
	sess, err := s.sessions.Get(ctx, id)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) || errors.Is(err, domain.ErrMetadataIntegrity) {
			return nil, err
		}
		return nil, fmt.Errorf("%w (reading the session: %v)", domain.ErrUnavailable, err)
	}
	if !sess.IsParty(callerID) && (sess.DecidedBy == "" || callerID != sess.DecidedBy) {
		allowed, _, err := s.authz.CheckAccess(ctx, actorRoles, SessionReadResourcePrefix+sess.PrivilegedAccountID, "session:read")
		if err != nil {
			// Fail closed: a read nobody could authorise is not served.
			return nil, fmt.Errorf("%w (asking the Authorization Service: %v)", domain.ErrUnavailable, err)
		}
		if !allowed {
			// The refusal is on the record (ADR-0020), within the caller's budget, and it is
			// the same refusal whatever the budget says.
			s.auditRefusedRead(ctx, callerID, sess.ID)
			// No reason from the Authorization Service: it names the resource, and the resource
			// carries the account of a session this caller may not know exists.
			return nil, fmt.Errorf("%w: only the requester of a session, the person who decided it, or somebody with a policy to read sessions on this account, can read it", domain.ErrForbidden)
		}
		// A read served on the strength of a policy is on the record BEFORE it is served
		// (ADR-0021): serving it is what discloses the requester, the account and the
		// justification of the session, so a read that could not be recorded is not served —
		// not a refusal, a dependency that is unavailable. The requester and the person who
		// decided the session do not come through here: they are not given anything new.
		if err := s.audit.EmitEvent(ctx, callerID, "session.read", "session", sess.ID, true); err != nil {
			return nil, fmt.Errorf("%w (recording the read: %v)", domain.ErrUnavailable, err)
		}
	}
	reflected := *sess
	reflected.Status = sess.EffectiveStatus(s.clock())
	return &reflected, nil
}

// auditRefusedRead writes the refusal of a read to the audit, under the name of the one who
// asked — the verified identity the Gateway named, never the requester of the session —
// when that identity's budget allows it (ADR-0020). It is best effort, like the refusals of
// ADR-0017: there is nothing for an audit that is down to prevent, the read is refused
// anyway; the failure is in the Broker's log, which the caller is not told.
func (s *SessionBrokerService) auditRefusedRead(ctx context.Context, callerID, sessionID string) {
	write, firstUnwritten := s.readRefusals.Take(callerID)
	if !write {
		if firstUnwritten {
			log.Printf("session-broker: refused reads by user %s are no longer written to the audit one by one (budget spent)", callerID)
		}
		return
	}
	if err := s.audit.EmitEvent(ctx, callerID, "session.read", "session", sessionID, false); err != nil {
		log.Printf("session-broker: the refusal of a read of %s by user %s could not be audited: %v", sessionID, callerID, err)
	}
}

// TerminateSession implements SessionOrchestration.TerminateSession (ADR-0017).
//
// callerID and actorRoles are the Gateway's — the verified user, never the request
// body's. A session is ended by its requester, always, or by somebody holding a policy
// on session-terminate:account:{accountId}; anybody else is refused, and the refusal is
// audited under the caller's own name. The order is the session, then the caller, then
// the state: a caller with no authority is told "forbidden" whatever the state is.
//
// The requester is never made to ask the Authorization Service: ending one's own access
// does not depend on a remote service. The success event is emitted after the change, at
// best, as it always was: this action reduces access, and refusing to reduce it because
// the audit is down would do more harm than a missing event (the opposite of a grant,
// ADR-0011).
func (s *SessionBrokerService) TerminateSession(ctx context.Context, id, callerID string, actorRoles []string) (*domain.Session, error) {
	return s.terminateSession(ctx, id, callerID, actorRoles, nil, 0)
}

// terminateSession is TerminateSession, for one session or for one of a batch (ADR-0224): extra goes
// with every event it writes, and revokeTimeout, unless zero, bounds the wait for the proxies.
func (s *SessionBrokerService) terminateSession(ctx context.Context, id, callerID string, actorRoles []string, extra map[string]string, revokeTimeout time.Duration) (*domain.Session, error) {
	if callerID == "" {
		return nil, fmt.Errorf("%w: ending a session needs an authenticated user", domain.ErrForbidden)
	}
	sess, err := s.sessions.Get(ctx, id)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) || errors.Is(err, domain.ErrMetadataIntegrity) {
			return nil, err
		}
		return nil, fmt.Errorf("%w (reading the session: %v)", domain.ErrUnavailable, err)
	}
	// ADR-0116 §8: a row nobody attested is never acted on.
	if err := sess.RequireAttested(); err != nil {
		return nil, err
	}
	details := protocolDetail(sess.Protocol)
	maps.Copy(details, extra)
	if !sess.IsParty(callerID) {
		allowed, reason, err := s.authz.CheckAccess(ctx, actorRoles, SessionTerminateResourcePrefix+sess.PrivilegedAccountID, "session:terminate")
		if err != nil {
			// Fail closed: a termination nobody could authorise is not made.
			return nil, fmt.Errorf("%w (asking the Authorization Service: %v)", domain.ErrUnavailable, err)
		}
		if !allowed {
			_ = s.emitAudit(ctx, callerID, "session.terminate", "session", sess.ID, details, false)
			return nil, fmt.Errorf("%w: only the requester of a session, or somebody with a policy to terminate on this account, can end it: %s", domain.ErrForbidden, reason)
		}
	}
	if status := sess.EffectiveStatus(s.clock()); status != domain.StatusActive {
		return nil, fmt.Errorf("%w: cannot terminate a session in status %q", domain.ErrConflict, status)
	}
	// Ending a session is cutting it: the proxy is told BEFORE the record changes
	// (ADR-0018). If it cannot be told, nothing is ended and the caller is told so — a
	// session the Broker calls terminated while a connection is still open is the
	// lie this order exists to prevent. If it is told and the record then fails to
	// change, the session is cut but still marked active: the safe direction, and the
	// same call, which is idempotent, finishes it.
	now := s.clock()
	revokeCtx, cancel := ctx, context.CancelFunc(func() {})
	if revokeTimeout > 0 {
		revokeCtx, cancel = context.WithTimeout(ctx, revokeTimeout)
	}
	err = s.proxy.RevokeSession(revokeCtx, sess.Protocol, sess.ID, sess.ExpiresAt.Sub(now)+RevocationMargin)
	cancel()
	if err != nil {
		// The attempt is on the record, under the caller's name: it did not end the session.
		_ = s.emitAudit(ctx, callerID, "session.terminate", "session", sess.ID, details, false)
		return nil, fmt.Errorf("%w (revoking at the proxy: %v)", domain.ErrUnavailable, err)
	}
	now = s.clock()
	ended := *sess
	ended.Status = domain.StatusTerminated
	ended.TerminatedAt = &now
	ended.AfterUseOwed = true // it was active: the Vault is to be told (ADR-0044)
	// A compare-and-swap, as for a decision: of two people who end the same session at
	// once, one wins and is the one the audit names; the other is told it is already over.
	swapped, err := s.sessions.SaveIfStatus(ctx, &ended, domain.StatusActive)
	if err != nil {
		return nil, fmt.Errorf("%w (saving the termination: %v)", domain.ErrUnavailable, err)
	}
	if !swapped {
		return nil, fmt.Errorf("%w: the session was changed first", domain.ErrConflict)
	}
	_ = s.emitAudit(ctx, callerID, "session.terminate", "session", ended.ID, details, true)
	s.afterUse(&ended, now)
	return &ended, nil
}

// Connect implements the flow behind POST /sessions/{id}/connect
// (docs/api/rest/openapi.yaml): for an active, non-expired session, it resolves the
// account's target host/username, obtains a single-use Vault scope token,
// then exchanges that token with the resolved proxy for a client-facing
// connection ticket. The scope token itself never leaves this method —
// it is constructed here and handed to ProxyClient.EstablishSession, and
// nowhere else; only the connection ticket the proxy returns is safe to
// give back to a client, and is the only thing this method returns.
//
// Only the person who requested the session may connect to it (ADR-0011, rule 7):
// callerID is the user the Gateway verified, and anyone else — the approver of a
// break-glass included — is refused before anything about the session is said.
func (s *SessionBrokerService) Connect(ctx context.Context, sessionID, callerID string) (proxyEndpoint, connectionTicket string, expiresAt time.Time, err error) {
	proxyEndpoint, connectionTicket, _, expiresAt, err = s.ConnectDetails(ctx, sessionID, callerID, domain.ScreenChoice{})
	return
}

// ProxyControlEndpointResolver exposes the selected proxy's private HTTP
// listener separately from the native protocol endpoint returned to clients.
// A Gateway must use this endpoint for the private WebSocket relay (ADR-0201).
type ProxyControlEndpointResolver interface {
	ProxyControlEndpoint(protocol, sessionID string) (string, error)
}

// ConnectDetailsWithProxyControl is ConnectDetails plus the private HTTP
// endpoint of the same deterministic proxy instance that issued the ticket.
// The public/native endpoint remains unchanged for SSH clients.
func (s *SessionBrokerService) ConnectDetailsWithProxyControl(ctx context.Context, sessionID, callerID string, choice domain.ScreenChoice) (proxyEndpoint, connectionTicket, protocol string, expiresAt time.Time, proxyControlEndpoint string, err error) {
	proxyEndpoint, connectionTicket, protocol, expiresAt, proxyControlEndpoint, _, err = s.connectDetailsWithProxyControl(ctx, sessionID, callerID, choice, false)
	return
}

// ConnectDetailsWithBrowserSFTP requires an explicit per-account grant for at least one
// direction, then carries that exact policy to the selected proxy before it issues a ticket.
func (s *SessionBrokerService) ConnectDetailsWithBrowserSFTP(ctx context.Context, sessionID, callerID string, choice domain.ScreenChoice) (proxyEndpoint, connectionTicket, protocol string, expiresAt time.Time, proxyControlEndpoint string, policy domain.BrowserSFTPPolicy, err error) {
	proxyEndpoint, connectionTicket, protocol, expiresAt, proxyControlEndpoint, policy, err = s.connectDetailsWithProxyControl(ctx, sessionID, callerID, choice, true)
	return
}

func (s *SessionBrokerService) connectDetailsWithProxyControl(ctx context.Context, sessionID, callerID string, choice domain.ScreenChoice, browserSFTP bool) (proxyEndpoint, connectionTicket, protocol string, expiresAt time.Time, proxyControlEndpoint string, policy domain.BrowserSFTPPolicy, err error) {
	var checked *ruling
	// Resolve and validate the session before reading account policy: an unauthorised caller
	// must not learn whether a target has browser transfers enabled.
	if browserSFTP {
		sess, lookupErr := s.sessions.Get(ctx, sessionID)
		if lookupErr != nil {
			err = lookupErr
			return
		}
		if lookupErr = sess.RequireAttested(); lookupErr != nil {
			err = lookupErr
			return
		}
		if callerID == "" || callerID != sess.Holder() {
			err = fmt.Errorf("%w: only the person a session is for can connect to it", domain.ErrForbidden)
			return
		}
		if status := sess.EffectiveStatus(s.clock()); status != domain.StatusActive {
			err = fmt.Errorf("%w: cannot connect a session in status %q", domain.ErrConflict, status)
			return
		}
		if checked, err = s.requireRightToConnect(ctx, sess); err != nil {
			return
		}
		policy, err = s.accounts.GetBrowserSFTPPolicy(ctx, sess.PrivilegedAccountID)
		if err != nil {
			err = fmt.Errorf("%w (reading the account's browser SFTP policy: %v)", domain.ErrUnavailable, err)
			return
		}
		if !policy.UploadEnabled && !policy.DownloadEnabled {
			err = domain.ErrBrowserSFTPDisabled
			return
		}
	}

	// Resolve the private route before ConnectDetails issues a Vault scope or proxy ticket.
	// A malformed pool entry must not leave an otherwise valid, unreachable ticket behind.
	if sess, lookupErr := s.sessions.Get(ctx, sessionID); lookupErr == nil && sess.Protocol == "ssh" &&
		sess.RequireAttested() == nil && callerID != "" && callerID == sess.Holder() && sess.EffectiveStatus(s.clock()) == domain.StatusActive {
		if resolver, ok := s.proxy.(ProxyControlEndpointResolver); ok {
			proxyControlEndpoint, err = resolver.ProxyControlEndpoint(sess.Protocol, sessionID)
			if err != nil {
				err = fmt.Errorf("resolving SSH proxy control endpoint: %w", err)
				return
			}
		}
	}
	proxyEndpoint, connectionTicket, protocol, expiresAt, err = s.connectDetails(ctx, sessionID, callerID, choice, policy, checked, nil)
	return
}

// ConnectDetails is Connect with the stored protocol included for the Gateway's
// screen-attach contract. Protocol is read from the persisted session, never the request.
//
// choice is the operator's screen choice for an RDP session (ADR-0132): resolved against the
// account's screen profile before any Vault scope is issued — a value that does not exist is
// domain.ErrInvalidScreenChoice, one the profile does not allow domain.ErrForbidden — then
// carried to the proxy and written to the audit with the connection. Any other protocol takes no
// choice.
func (s *SessionBrokerService) ConnectDetails(ctx context.Context, sessionID, callerID string, choice domain.ScreenChoice) (proxyEndpoint, connectionTicket, protocol string, expiresAt time.Time, err error) {
	return s.connectDetails(ctx, sessionID, callerID, choice, domain.BrowserSFTPPolicy{}, nil, nil)
}

// ConnectWorkbench opens one connection of a database session (ADR-0237). A session may have several:
// each has its own Vault scope and its own ticket.
func (s *SessionBrokerService) ConnectWorkbench(ctx context.Context, sessionID, callerID string) (proxyEndpoint, connectionTicket, protocol string, expiresAt time.Time, err error) {
	return s.connectDetails(ctx, sessionID, callerID, domain.ScreenChoice{}, domain.BrowserSFTPPolicy{}, nil, &vaultTargetConnection{service: databaseProxy})
}

// NativeDatabaseAccess is what a native client needs to connect: every field goes to the person.
type NativeDatabaseAccess struct {
	Endpoint, Ticket, Protocol string
	ExpiresAt                  time.Time // of the ticket
	Role, Database             string
}

// ConnectNativeDatabase gives the ticket of a native client of the session's engine (ADR-0139). A session
// that is not a database's is domain.ErrNotADatabase: its native clients have another door.
func (s *SessionBrokerService) ConnectNativeDatabase(ctx context.Context, sessionID, callerID string) (NativeDatabaseAccess, error) {
	sess, err := s.sessions.Get(ctx, sessionID)
	if err != nil {
		return NativeDatabaseAccess{}, err
	}
	if service, err := s.proxies.Select(sess.Protocol); err != nil || service != databaseProxy {
		return NativeDatabaseAccess{}, domain.ErrNotADatabase
	}
	connection := &vaultTargetConnection{service: databaseProxy, native: true}
	endpoint, ticket, protocol, expiresAt, err := s.connectDetails(ctx, sessionID, callerID, domain.ScreenChoice{}, domain.BrowserSFTPPolicy{}, nil, connection)
	if err != nil {
		return NativeDatabaseAccess{}, err
	}
	return NativeDatabaseAccess{Endpoint: endpoint, Ticket: ticket, Protocol: protocol, ExpiresAt: expiresAt, Role: connection.role, Database: connection.database}, nil
}

// ConnectKubernetes opens the shell of a Kubernetes session, in the web terminal and nowhere else
// (ADR-0238 §1). A session that is not one is domain.ErrNotKubernetes. The endpoint is the internal one
// of the proxy that gave the ticket.
func (s *SessionBrokerService) ConnectKubernetes(ctx context.Context, sessionID, callerID string) (proxyEndpoint, connectionTicket, protocol string, expiresAt time.Time, err error) {
	sess, err := s.sessions.Get(ctx, sessionID)
	if err != nil {
		return "", "", "", time.Time{}, err
	}
	if service, err := s.proxies.Select(sess.Protocol); err != nil || service != kubernetesProxy {
		return "", "", "", time.Time{}, domain.ErrNotKubernetes
	}
	return s.connectDetails(ctx, sessionID, callerID, domain.ScreenChoice{}, domain.BrowserSFTPPolicy{}, nil, &vaultTargetConnection{service: kubernetesProxy})
}

// vaultTargetConnection is a connection whose proxy learns the target from the Vault. Of a native client
// of a database, the account is read into it.
type vaultTargetConnection struct {
	service        string // the only one that may serve it
	native         bool
	role, database string
}

// connectDetails opens the session. right is what the caller has just asked for the holder's right; nil,
// it is asked here. connection is nil unless its proxy learns the target from the Vault.
func (s *SessionBrokerService) connectDetails(ctx context.Context, sessionID, callerID string, choice domain.ScreenChoice, browserSFTPPolicy domain.BrowserSFTPPolicy, right *ruling, connection *vaultTargetConnection) (proxyEndpoint, connectionTicket, protocol string, expiresAt time.Time, err error) {
	sess, err := s.sessions.Get(ctx, sessionID)
	if err != nil {
		return "", "", "", time.Time{}, err
	}
	// ADR-0116 §8: a row nobody attested is never connected to.
	if err := sess.RequireAttested(); err != nil {
		return "", "", "", time.Time{}, err
	}
	if callerID == "" || callerID != sess.Holder() {
		return "", "", "", time.Time{}, fmt.Errorf("%w: only the person a session is for can connect to it", domain.ErrForbidden)
	}
	status := sess.EffectiveStatus(s.clock())
	if status != domain.StatusActive {
		return "", "", "", time.Time{}, fmt.Errorf("%w: cannot connect a session in status %q", domain.ErrConflict, status)
	}
	// RDP is opened by the operator of the installation, not by default (ADR-0088): off, it is
	// refused here, before any Vault scope is issued.
	if sess.Protocol == "rdp" && !s.rdpEnabled {
		return "", "", "", time.Time{}, domain.ErrUnsupportedProtocol
	}
	proxyServiceID, err := s.proxies.Select(sess.Protocol)
	if err != nil {
		return "", "", "", time.Time{}, err
	}
	learnsTarget := proxyServiceID == databaseProxy || proxyServiceID == kubernetesProxy
	if (connection != nil) != learnsTarget || (connection != nil && connection.service != proxyServiceID) {
		return "", "", "", time.Time{}, domain.ErrConnectTransport
	}
	// The right that opened the session may be gone since (ADR-0223 §2).
	if right == nil {
		if right, err = s.requireRightToConnect(ctx, sess); err != nil {
			return "", "", "", time.Time{}, err
		}
	}

	var screen domain.ScreenChoice
	if sess.Protocol == "rdp" {
		profile, err := s.accounts.GetScreenProfile(ctx, sess.PrivilegedAccountID)
		if err != nil {
			return "", "", "", time.Time{}, fmt.Errorf("%w: reading the account's screen profile: %v", domain.ErrUnavailable, err)
		}
		if screen, err = domain.ResolveScreen(profile, choice); err != nil {
			return "", "", "", time.Time{}, err
		}
	} else if choice != (domain.ScreenChoice{}) {
		return "", "", "", time.Time{}, fmt.Errorf("%w: a screen choice is for RDP sessions only", domain.ErrInvalidScreenChoice)
	}

	var targetHost, targetUser, targetSite string
	if connection != nil && connection.native {
		if connection.role, connection.database, err = s.accounts.GetDatabaseIdentity(ctx, sess.PrivilegedAccountID); err != nil {
			return "", "", "", time.Time{}, fmt.Errorf("resolving account: %w", err)
		}
	}
	if targetHost, targetUser, targetSite, err = s.accounts.GetAccount(ctx, sess.PrivilegedAccountID); err != nil {
		return "", "", "", time.Time{}, fmt.Errorf("resolving account: %w", err)
	}
	if connection != nil {
		targetHost, targetUser = "", "" // its proxy has them from the Vault; the site is said by both
	}
	var sshTunnelPolicy sshtunnel.Policy
	var sshTunnelPolicyDigest string
	var commandPolicy cmdpolicy.Policy
	var commandPolicyDigest string
	if sess.Protocol == "ssh" {
		// Ordinary SSH sessions do not depend on the optional tunnel allowlist. Only fetch it
		// when Authorization granted the separate session capability; a Vault outage must not
		// disable an SSH session that has no tunnel permission.
		if sess.SSHTunnelAllowed {
			sshTunnelPolicy, err = s.accounts.GetSSHTunnelPolicy(ctx, sess.PrivilegedAccountID)
			if err != nil {
				return "", "", "", time.Time{}, fmt.Errorf("%w: reading the account's SSH tunnel policy: %v", domain.ErrUnavailable, err)
			}
		}
		sshTunnelPolicy, err = sshTunnelPolicy.Normalized()
		if err != nil {
			return "", "", "", time.Time{}, fmt.Errorf("%w: stored SSH tunnel policy is invalid", domain.ErrUnavailable)
		}
		sshTunnelPolicyDigest, err = sshTunnelPolicy.Digest()
		if err != nil {
			return "", "", "", time.Time{}, fmt.Errorf("%w: cannot fingerprint the SSH tunnel policy", domain.ErrUnavailable)
		}
	}
	if sess.Protocol == "ssh" || sess.Protocol == "kubernetes" {
		// Every session of a shell is under the command policy of its account, break-glass included
		// (ADR-0228 § 7, ADR-0238 § 15): one that cannot be read refuses the connection.
		if commandPolicy, err = s.accounts.GetCommandPolicy(ctx, sess.PrivilegedAccountID); err != nil {
			return "", "", "", time.Time{}, fmt.Errorf("%w: reading the account's command policy: %v", domain.ErrUnavailable, err)
		}
		if commandPolicyDigest, err = commandPolicy.Digest(); err != nil {
			return "", "", "", time.Time{}, fmt.Errorf("%w: the account's command policy is invalid", domain.ErrUnavailable)
		}
	}

	ttl := sess.ExpiresAt.Sub(s.clock())
	if ttl <= 0 {
		return "", "", "", time.Time{}, fmt.Errorf("%w: session has no time remaining", domain.ErrConflict)
	}

	// Fail before issuing a Vault scope if the deterministic proxy cannot enforce the
	// account's per-direction grant. Check the selected instance, not only the router type.
	if browserSFTPPolicy.UploadEnabled || browserSFTPPolicy.DownloadEnabled {
		if _, ok := s.proxy.(BrowserSFTPProxyClient); !ok {
			return "", "", "", time.Time{}, fmt.Errorf("%w: proxy cannot enforce browser SFTP account policy", domain.ErrUnavailable)
		}
		if support, ok := s.proxy.(BrowserSFTPProxyPolicySupport); ok && !support.SupportsBrowserSFTPPolicy(sess.ID) {
			return "", "", "", time.Time{}, fmt.Errorf("%w: selected proxy cannot enforce browser SFTP account policy", domain.ErrUnavailable)
		}
	}
	if sess.Protocol == "ssh" {
		if _, ok := s.proxy.(SSHTunnelProxyClient); !ok {
			return "", "", "", time.Time{}, fmt.Errorf("%w: proxy cannot enforce SSH tunnel policy", domain.ErrUnavailable)
		}
		support, ok := s.proxy.(SSHTunnelProxyPolicySupport)
		if !ok || !support.SupportsSSHTunnelPolicy(sess.ID) {
			return "", "", "", time.Time{}, fmt.Errorf("%w: selected proxy cannot enforce SSH tunnel policy", domain.ErrUnavailable)
		}
	}

	scopeToken, _, err := s.vault.AuthorizeScope(ctx, ScopeRequest{SessionID: sess.ID, AccountID: sess.PrivilegedAccountID, ProxyServiceID: proxyServiceID, TTL: ttl,
		OperatorID: sess.Holder(), SessionEndsAt: sess.ExpiresAt, Site: targetSite})
	if err != nil {
		return "", "", "", time.Time{}, fmt.Errorf("authorizing vault scope: %w", err)
	}

	// The waiver is passed on only while the platform still grants break-glass:
	// switching it off takes effect at once, even for sessions already created.
	// The same goes for approval (ADR-0011, rule 7): where it is required, a
	// break-glass session nobody approved — granted before the requirement, say —
	// runs under "record or refuse" like any other.
	approved := !s.approvalRequired() || sess.DecidedBy != ""
	waiver := sess.BreakGlass && s.breakGlassMaxMinutes > 0 && approved
	clipboard := domain.ClipboardRights{ToTarget: sess.ClipboardToTarget, FromTarget: sess.ClipboardFromTarget}
	expiresAt = s.clock().Add(ttl)
	if connection != nil && connection.native {
		proxy, ok := s.proxy.(NativeDatabaseProxyClient)
		if !ok {
			return "", "", "", time.Time{}, fmt.Errorf("%w: no database proxy", domain.ErrUnavailable)
		}
		proxyEndpoint, connectionTicket, expiresAt, err = proxy.EstablishNativeDatabaseSession(ctx, sess.ID, sess.Holder(), sess.Protocol, targetSite, scopeToken, ttl)
	} else if connection != nil {
		proxy, ok := s.proxy.(VaultTargetProxyClient)
		if !ok {
			return "", "", "", time.Time{}, fmt.Errorf("%w: no proxy", domain.ErrUnavailable)
		}
		proxyEndpoint, connectionTicket, err = proxy.EstablishVaultTargetSession(ctx, sess.ID, sess.Holder(), sess.Protocol, targetSite, scopeToken, ttl, domain.AccountCommands{AccountID: sess.PrivilegedAccountID, Policy: commandPolicy})
	} else if sess.Protocol == "ssh" {
		proxy := s.proxy.(SSHTunnelProxyClient)
		proxyEndpoint, connectionTicket, err = proxy.EstablishSessionWithSSHTunnelPolicy(ctx, sess.ID, sess.Protocol, targetHost, targetUser, scopeToken, ttl, waiver, clipboard, screen, browserSFTPPolicy, sess.Holder(), sess.PrivilegedAccountID, sess.SSHTunnelAllowed, sshTunnelPolicy, commandPolicy, targetSite)
	} else if browserSFTPPolicy.UploadEnabled || browserSFTPPolicy.DownloadEnabled {
		proxy := s.proxy.(BrowserSFTPProxyClient)
		proxyEndpoint, connectionTicket, err = proxy.EstablishSessionWithBrowserSFTPPolicy(ctx, sess.ID, sess.Protocol, targetHost, targetUser, scopeToken, ttl, waiver, clipboard, screen, browserSFTPPolicy)
	} else if sess.Protocol == domain.TakeoverProtocolRDP || sess.Protocol == domain.TakeoverProtocolVNC {
		screenProxy, ok := s.proxy.(ScreenActorProxyClient)
		if !ok {
			return "", "", "", time.Time{}, fmt.Errorf("%w: screen proxy cannot bind requester identity", domain.ErrUnavailable)
		}
		proxyEndpoint, connectionTicket, err = screenProxy.EstablishScreenSession(ctx, sess.ID, sess.Holder(), sess.PrivilegedAccountID, sess.Protocol, targetHost, targetUser, targetSite, scopeToken, ttl, clipboard, screen)
	} else if targetSite != "" {
		return "", "", "", time.Time{}, domain.ErrUnsupportedProtocol // this way says nothing of a site
	} else {
		proxyEndpoint, connectionTicket, err = s.proxy.EstablishSession(ctx, sess.ID, sess.Protocol, targetHost, targetUser, scopeToken, ttl, waiver, clipboard, screen)
	}
	if err != nil {
		return "", "", "", time.Time{}, fmt.Errorf("establishing session on proxy: %w", err)
	}

	// The screen the session was opened with is on the record (ADR-0132).
	details := right.explain(sess, protocolDetail(sess.Protocol))
	if sess.Protocol == "ssh" {
		details["ssh_tunnel_allowed"] = strconv.FormatBool(sess.SSHTunnelAllowed)
		details["ssh_tunnel_destination_count"] = strconv.Itoa(len(sshTunnelPolicy.Destinations))
		details["ssh_tunnel_policy_sha256"] = sshTunnelPolicyDigest
	}
	if targetSite != "" {
		details["site"] = targetSite
	}
	if commandPolicyDigest != "" {
		details["account_id"] = sess.PrivilegedAccountID
		details["command_rule_count"] = strconv.Itoa(len(commandPolicy.Rules))
		details["command_policy_sha256"] = commandPolicyDigest
	}
	if connection != nil && connection.native {
		details["transport"] = "native"
	}
	if screen != (domain.ScreenChoice{}) {
		details["screen_channel"], details["color_depth"] = screen.Channel, strconv.Itoa(screen.ColorDepth)
	}
	if browserSFTPPolicy.UploadEnabled || browserSFTPPolicy.DownloadEnabled {
		details["browser_sftp_upload"] = strconv.FormatBool(browserSFTPPolicy.UploadEnabled)
		details["browser_sftp_download"] = strconv.FormatBool(browserSFTPPolicy.DownloadEnabled)
	}
	_ = s.emitAudit(ctx, sess.Holder(), "session.connect", "session", sess.ID, details, true)
	return proxyEndpoint, connectionTicket, sess.Protocol, expiresAt, nil
}

// ApproveBreakGlass is the second person's yes (ADR-0011): the pending request
// becomes an active session, for the duration asked, starting now.
//
// decidedBy and actorRoles are the Gateway's — the verified user, never the
// request body's. The refusals that say something about the caller are audited
// (session.breakglass_approved, success=false); a request that is simply not pending
// any more is a conflict, not an event.
func (s *SessionBrokerService) ApproveBreakGlass(ctx context.Context, sessionID, decidedBy string, actorRoles []string) (*domain.Session, error) {
	return s.decide(ctx, sessionID, decidedBy, actorRoles, true)
}

// RejectBreakGlass is the second person's no: the request becomes denied and can
// never be connected to. It needs the same authority as approval — a stranger must
// not be able to kill someone's emergency request — but not a different person: to
// withdraw one's own request is not an escalation.
func (s *SessionBrokerService) RejectBreakGlass(ctx context.Context, sessionID, decidedBy string, actorRoles []string) (*domain.Session, error) {
	return s.decide(ctx, sessionID, decidedBy, actorRoles, false)
}

func (s *SessionBrokerService) decide(ctx context.Context, sessionID, decidedBy string, actorRoles []string, approve bool) (*domain.Session, error) {
	if decidedBy == "" {
		return nil, fmt.Errorf("%w: a decision needs an authenticated user", domain.ErrForbidden)
	}
	sess, err := s.sessions.Get(ctx, sessionID)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) || errors.Is(err, domain.ErrMetadataIntegrity) {
			return nil, err
		}
		return nil, fmt.Errorf("%w (reading the session: %v)", domain.ErrUnavailable, err)
	}
	// ADR-0116 §8: a row nobody attested is never acted on.
	if err := sess.RequireAttested(); err != nil {
		return nil, err
	}
	if !sess.BreakGlass && sess.ApprovalRequired {
		return s.decideOrdinaryApproval(ctx, sess, decidedBy, actorRoles, approve)
	}

	// A break-glass request is decided under its own rules and by its own approvers
	// (ADR-0011); a request on an account that requires approval, by the account's
	// (ADR-0067). Anything else is decided by nobody: it is asked of the break-glass
	// approvers, so that the answer to anyone else is still "forbidden".
	resource, action, kind := BreakGlassApproveResourcePrefix, "session.breakglass_rejected", "break-glass request"
	if approve {
		action = "session.breakglass_approved"
	}
	if !sess.BreakGlass && sess.ApprovalRequired {
		resource, action, kind = SessionApproveResourcePrefix, "session.approval_rejected", "request"
		if approve {
			action = "session.approval_approved"
		}
	}
	details := map[string]string(nil)
	if !sess.BreakGlass && sess.ApprovalRequired && sess.Ticket != "" {
		details = map[string]string{"ticket": sess.Ticket}
	}

	// A refusal that says something about the caller is on the record, with the
	// caller's name on it.
	refuse := func(reason string) error {
		if err := s.emitAudit(ctx, decidedBy, action, "session", sess.ID, details, false); err != nil {
			return fmt.Errorf("%w (auditing the refused decision: %v)", domain.ErrUnavailable, err)
		}
		return fmt.Errorf("%w: %s", domain.ErrForbidden, reason)
	}

	// Who the caller is comes first, and the state of the request only afterwards:
	// a caller with no authority is told "forbidden" whatever the request is, so the
	// answer does not describe sessions to someone who may not decide on them.
	if !sess.BreakGlass && sess.ApprovalRequired && sess.IsParty(decidedBy) {
		return nil, refuse("an approval request cannot be decided by the person who made it")
	}
	if approve && sess.IsParty(decidedBy) {
		return nil, refuse("a " + kind + " cannot be approved by the person who made it")
	}
	allowed, reason, err := s.authz.CheckAccess(ctx, actorRoles, resource+sess.PrivilegedAccountID, "session:approve")
	if err != nil {
		// Fail closed: a decision nobody could authorise is not taken.
		return nil, fmt.Errorf("%w (asking the Authorization Service: %v)", domain.ErrUnavailable, err)
	}
	if !allowed {
		return nil, refuse("no approval policy allows this: " + reason)
	}

	now := s.clock()
	if !sess.BreakGlass && !sess.ApprovalRequired {
		return nil, fmt.Errorf("%w: this session does not wait for a decision", domain.ErrConflict)
	}
	if status := sess.EffectiveStatus(now); status != domain.StatusPendingApproval {
		return nil, fmt.Errorf("%w: the request is %s, not pending approval", domain.ErrConflict, status)
	}
	if approve && sess.BreakGlass {
		// Approval takes today's rules, not those of the day of the request: switching
		// break-glass off, or lowering its limit, reaches the requests already waiting.
		if s.breakGlassMaxMinutes <= 0 {
			return nil, refuse("break-glass is not enabled on this platform")
		}
		if sess.DurationMinutes < 1 || sess.DurationMinutes > s.breakGlassMaxMinutes {
			return nil, refuse(fmt.Sprintf("break-glass sessions now last at most %d minutes", s.breakGlassMaxMinutes))
		}
	}

	// The requester's right may have gone while the request waited (ADR-0223 §2).
	var right *ruling
	if approve {
		if right, err = s.requireRight(ctx, sess, sess.Access, decidedBy, action); err != nil {
			return nil, err
		}
		details = right.explainWaiver(details)
	}

	// The decision is audited BEFORE it takes effect, and the audit is fail-closed:
	// a grant nobody could record is not made (docs/deployment/high-availability.md §1).
	if err := s.emitAudit(ctx, decidedBy, action, "session", sess.ID, details, true); err != nil {
		return nil, fmt.Errorf("%w (audit: %v)", domain.ErrUnavailable, err)
	}

	decided := *sess
	decided.DecidedBy = decidedBy
	decided.DecidedAt = &now
	if approve {
		decided.Status = domain.StatusActive
		decided.ExpiresAt = right.bound(now.Add(time.Duration(sess.DurationMinutes) * time.Minute))
		// The grant and the debt of its review are one write (ADR-0193 §1).
		decided.ReviewOwed = sess.BreakGlass
	} else {
		decided.Status = domain.StatusDenied
	}
	swapped, err := s.sessions.SaveIfStatus(ctx, &decided, domain.StatusPendingApproval)
	if err != nil {
		return nil, fmt.Errorf("%w (saving the decision: %v)", domain.ErrUnavailable, err)
	}
	if !swapped {
		return nil, fmt.Errorf("%w: another decision was taken first", domain.ErrConflict)
	}
	// Told only of the decision that was taken: not of one that was refused, and not
	// of one that lost the race (ADR-0012).
	event := domain.NotifyBreakGlassRejected
	switch {
	case approve && sess.BreakGlass:
		event = domain.NotifyBreakGlassApproved
	case approve:
		event = domain.NotifyApprovalApproved
	case !sess.BreakGlass:
		event = domain.NotifyApprovalRejected
	}
	s.notify(ctx, domain.ApprovalNotification{
		Event: event, SessionID: decided.ID, AccountID: decided.PrivilegedAccountID,
		RequestedBy: decided.RequesterID, DecidedBy: decidedBy, Ticket: decided.Ticket,
		DurationMinutes: decided.DurationMinutes, ExpiresAt: decided.ExpiresAt, At: now,
	})
	return &decided, nil
}

// MaxPendingScanned bounds how many pending requests one listing reads (ADR-0012):
// each distinct account among them costs a question to the Authorization Service.
const MaxPendingScanned = 100

// The page sizes of a listing, as for GET /vault/accounts.
const (
	defaultPageSize = 20
	maxPageSize     = 100
)

// ClampPage returns the page and size a listing actually serves: page at least 1, a
// size in [1, 100] or else the default of 20.
func ClampPage(page, pageSize int) (int, int) {
	if page < 1 {
		page = 1
	}
	if pageSize < 1 || pageSize > maxPageSize {
		pageSize = defaultPageSize
	}
	return page, pageSize
}

// ListPendingApprovals is what a person who may approve requests sees of them
// (ADR-0012, ADR-0067): the requests that ApproveBreakGlass would not refuse for a
// reason that is the caller's or today's rules' — still pending, not the caller's
// own, on an account whose approval policy the caller's roles hold (breakglass-approve
// for a break-glass request, with the platform still granting break-glass for that long;
// session-approve for a request on an account that requires approval). Whoever holds no authority sees
// an empty list, not a refusal: the answer does not say whether requests exist.
//
// callerID and actorRoles are the Gateway's. The Authorization Service is asked once
// per distinct account; if it cannot answer, nothing is returned — a list that
// silently lacks a request is worse than none. truncated says the store held more
// pending requests than MaxPendingScanned.
//
// Every request in the page served discloses what a read of it would (ADR-0021) — who
// asked, on which account, and why — and is served on the strength of a policy: each one
// is an event, AuditActionListed, under the caller's name, written BEFORE the page is
// served, and a page whose events could not all be written is not served (ADR-0023).
// Only the requests of the page served are events, not those counted in totalItems; an
// empty page discloses nothing and writes nothing. There is no budget.
func (s *SessionBrokerService) ListPendingApprovals(ctx context.Context, callerID string, actorRoles []string, page, pageSize int) (items []*domain.Session, totalItems int, truncated bool, err error) {
	if callerID == "" {
		return nil, 0, false, fmt.Errorf("%w: a listing needs an authenticated user", domain.ErrForbidden)
	}
	if s.workflow == nil {
		return nil, 0, false, domain.ErrUnavailable
	}
	page, pageSize = ClampPage(page, pageSize)
	items = []*domain.Session{}
	// Do not return a partial approval queue while a durable ordinary-request
	// dispatch is unresolved: the missing approver assignment could change who
	// is entitled to see and decide the queue (ADR-0138).
	pendingDispatch, err := s.sessions.HasPendingWorkflowDispatches(ctx)
	if err != nil || pendingDispatch {
		return nil, 0, false, fmt.Errorf("%w: Workflow dispatch is not fully provisioned", domain.ErrUnavailable)
	}

	const perSourceLimit = MaxPendingScanned
	breakGlassPending, breakGlassMore, err := s.sessions.ListPending(ctx, s.clock(), perSourceLimit)
	if err != nil {
		return nil, 0, false, fmt.Errorf("%w (listing break-glass requests: %v)", domain.ErrUnavailable, err)
	}
	workflowPage, err := s.workflow.ListPendingApprovals(ctx, callerID, actorRoles, 1, perSourceLimit)
	if err != nil {
		return nil, 0, false, fmt.Errorf("%w (listing Workflow approvals: %v)", domain.ErrUnavailable, err)
	}

	authority := map[string]bool{}
	visible := make([]*domain.Session, 0, len(breakGlassPending)+len(workflowPage.Items))
	for _, sess := range breakGlassPending {
		if sess.IsParty(callerID) || sess.DurationMinutes < 1 || sess.DurationMinutes > s.breakGlassMaxMinutes {
			continue
		}
		resource := BreakGlassApproveResourcePrefix + sess.PrivilegedAccountID
		allowed, known := authority[resource]
		if !known {
			allowed, _, err = s.authz.CheckAccess(ctx, actorRoles, resource, "session:approve")
			if err != nil {
				return nil, 0, false, fmt.Errorf("%w (asking Authorization for break-glass: %v)", domain.ErrUnavailable, err)
			}
			authority[resource] = allowed
		}
		if allowed {
			visible = append(visible, sess)
		}
	}
	for _, request := range workflowPage.Items {
		if request.ApproverUserID != callerID || request.RequesterUserID == callerID || request.Status != domain.WorkflowApprovalPending {
			return nil, 0, false, fmt.Errorf("%w: Workflow returned an inconsistent approval assignment", domain.ErrUnavailable)
		}
		sess, getErr := s.sessions.Get(ctx, request.ResourceID)
		if getErr != nil {
			return nil, 0, false, fmt.Errorf("%w: resolving a Workflow approval session: %v", domain.ErrUnavailable, getErr)
		}
		if sess.Status != domain.StatusPendingApproval || sess.BreakGlass || !sess.ApprovalRequired || sess.Holder() != request.RequesterUserID || sess.PrivilegedAccountID != request.AccountID || sess.Ticket != request.TicketReference || !sess.ExpiresAt.After(s.clock()) {
			return nil, 0, false, fmt.Errorf("%w: Workflow approval and Session Broker state disagree", domain.ErrUnavailable)
		}
		visible = append(visible, sess)
	}
	sort.Slice(visible, func(i, j int) bool {
		if !visible[i].ExpiresAt.Equal(visible[j].ExpiresAt) {
			return visible[i].ExpiresAt.Before(visible[j].ExpiresAt)
		}
		return visible[i].ID < visible[j].ID
	})
	truncated = breakGlassMore || workflowPage.Truncated || workflowPage.TotalItems > len(workflowPage.Items) || len(visible) > MaxPendingScanned
	if len(visible) > MaxPendingScanned {
		visible = visible[:MaxPendingScanned]
	}
	totalItems = len(visible)
	start := (page - 1) * pageSize
	if start >= len(visible) {
		return items, totalItems, truncated, nil
	}
	end := start + pageSize
	if end > len(visible) {
		end = len(visible)
	}
	served := visible[start:end]
	for _, sess := range served {
		if err := s.audit.EmitEvent(ctx, callerID, AuditActionListed, "session", sess.ID, true); err != nil {
			return nil, 0, false, fmt.Errorf("%w (recording the listing of %s: %v)", domain.ErrUnavailable, sess.ID, err)
		}
	}
	return served, totalItems, truncated, nil
}

// AuditActionListed is the audit action of a request served in a listing of the requests
// that wait for a decision (ADR-0023). It is not session.read: a search for one session
// tells whom it was shown to in a list apart from who opened it by its identifier.
const AuditActionListed = "session.listed"

func randomID(prefix string) string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return prefix + "_" + hex.EncodeToString(b)
}
