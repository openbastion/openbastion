// Package interfaces exposes SessionOrchestration
// (proto/access/v1/session_orchestration.proto) plus the Connect flow
// (docs/api/rest/openapi.yaml, POST /sessions/{id}/connect) over JSON/HTTP — see
// /NOTES_SANDBOX.md for why HTTP stands in for gRPC here.
//
// Every route under /sessions/* is safe to expose through the API Gateway
// to end clients — including /connect, now that it returns only a
// connection ticket (never the Vault scope token used to obtain it, see
// application.SessionBrokerService.Connect's doc comment). Earlier in
// this project's history this endpoint lived under /internal/v1/ for
// exactly that reason, before ssh-proxy existed to mint a real ticket —
// see NOTES_SANDBOX.md for that history.
package interfaces

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/openbastion/openbastion/pkg/accesscontext"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/application"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
)

type secretInjectionOutcomeUnknownResponse struct {
	Status      string `json:"status"`
	InjectionID string `json:"injection_id"`
	Message     string `json:"message"`
}

type HTTPServer struct {
	svc      *application.SessionBrokerService
	shadow   ShadowApplication
	takeover TakeoverApplication
	metrics  http.Handler
}

// WithMetrics installs the internal PostgreSQL pool metrics handler (ADR-0135).
func (s *HTTPServer) WithMetrics(handler http.Handler) *HTTPServer {
	s.metrics = handler
	return s
}

func NewHTTPServer(svc *application.SessionBrokerService) *HTTPServer {
	return &HTTPServer{svc: svc}
}

// WithShadowService installs the ADR-0205 application port. Shadow routes remain
// unavailable when the deployment has no durable Shadow repository.
func (s *HTTPServer) WithShadowService(service ShadowApplication) *HTTPServer {
	s.shadow = service
	return s
}

// WithTakeoverService installs the ADR-0206 application port. Routes remain unavailable
// without the durable PostgreSQL takeover repository.
func (s *HTTPServer) WithTakeoverService(service TakeoverApplication) *HTTPServer {
	s.takeover = service
	return s
}

func (s *HTTPServer) Routes() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("/sessions", s.handleSessionsCollection)
	mux.HandleFunc("/sessions/search", s.handleSearch)            // ADR-0080; more specific than /sessions/
	mux.HandleFunc("/sessions/terminate", s.handleTerminateBatch) // ADR-0224; more specific than /sessions/
	mux.HandleFunc("/sessions/on-behalf", s.handleOnBehalf)       // ADR-0207; more specific than /sessions/
	mux.HandleFunc("/sessions/mine", s.handleMine)                // ADR-0161; more specific than /sessions/
	mux.HandleFunc("/sessions/", s.handleSessionItem)             // /sessions/{id}, /sessions/{id}/connect
	mux.HandleFunc("/healthz", s.handleHealthz)
	mux.HandleFunc("/internal/v1/shadow-ended", s.handleShadowEnded)
	mux.HandleFunc("/internal/v1/takeover-ended", s.handleTakeoverProxyEnded)
	s.commandReviewRoutes(mux)
	mux.HandleFunc(reevaluatePath, s.handleReevaluateSessions)
	mux.HandleFunc(recogniseLoginPath, s.handleRecogniseLogin)
	if s.metrics != nil {
		mux.Handle("/metrics", s.metrics)
	} else {
		mux.HandleFunc("/metrics", func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet {
				http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
				return
			}
			http.Error(w, "metrics unavailable", http.StatusServiceUnavailable)
		})
	}
	return mux
}

func (s *HTTPServer) handleHealthz(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusOK)
}

// -- POST /sessions (mirrors docs/api/rest/openapi.yaml) ---------------------------------

type createSessionRequest struct {
	RequestedBy         string   `json:"requestedBy"`
	ActorRoles          []string `json:"actorRoles"`
	PrivilegedAccountID string   `json:"targetAccountId"`
	Protocol            string   `json:"protocol"`
	Justification       string   `json:"justification"`
	// DurationMinutes is nil when the field is absent or null: an ordinary session then takes the
	// contract's default, which an explicit 0 does not.
	DurationMinutes *int `json:"durationMinutes"`

	// BreakGlass asks for the right to run while the Command Recorder is down
	// (ADR-0009). It is a request: it needs a justification, a bounded duration and
	// a RBAC policy on breakglass:account:{id}, or the session is refused.
	BreakGlass bool `json:"breakGlass"`

	// Ticket is the reference an account that requires approval asks for (ADR-0067), in
	// the declared format; ignored on any other account.
	Ticket json.RawMessage `json:"ticket"`

	// OnBehalfOf has its own route (ADR-0207 §4): here it is refused rather than ignored, which would
	// open the session to the caller.
	OnBehalfOf json.RawMessage `json:"onBehalfOf"`
}

type sessionResponse struct {
	ID                  string `json:"id"`
	Status              string `json:"status"`
	Protocol            string `json:"protocol"`
	RequestedBy         string `json:"requestedBy"`
	OnBehalfOf          string `json:"onBehalfOf,omitempty"` // the holder, when it is not the requester (ADR-0207)
	PrivilegedAccountID string `json:"privilegedAccountId"`
	Justification       string `json:"justification"`
	BreakGlass          bool   `json:"breakGlass"`
	CreatedAt           string `json:"createdAt"`

	// ApprovalRequired and Ticket: an ordinary session that waited, or waits, for another
	// person's approval (ADR-0067), and the reference it was asked with.
	ApprovalRequired bool   `json:"approvalRequired,omitempty"`
	Ticket           string `json:"ticket,omitempty"`

	// ExpiresAt is the end of the session — or, while the status is
	// pending_approval, the deadline for a decision (ADR-0011).
	ExpiresAt string `json:"expiresAt"`

	// DecidedBy and DecidedAt say who approved or rejected a break-glass request,
	// and when. Absent for every session that was not decided on.
	DecidedBy string `json:"decidedBy,omitempty"`
	DecidedAt string `json:"decidedAt,omitempty"`

	// BreakGlassReview is the review a granted break-glass owes (ADR-0193): absent for every
	// other session.
	BreakGlassReview *breakGlassReviewResponse `json:"breakGlassReview,omitempty"`
}

type breakGlassReviewResponse struct {
	Owed       bool   `json:"owed"`
	ReviewedBy string `json:"reviewedBy,omitempty"`
	ReviewedAt string `json:"reviewedAt,omitempty"`
	Outcome    string `json:"outcome,omitempty"`
}

func toSessionResponse(s *domain.Session) sessionResponse {
	r := sessionResponse{
		ID: s.ID, Status: string(s.Status), Protocol: s.Protocol,
		RequestedBy: s.RequesterID, OnBehalfOf: s.OnBehalfOf, PrivilegedAccountID: s.PrivilegedAccountID,
		Justification: s.Justification, BreakGlass: s.BreakGlass,
		CreatedAt:        s.CreatedAt.UTC().Format(time.RFC3339Nano),
		ApprovalRequired: s.ApprovalRequired, Ticket: s.Ticket,
		ExpiresAt: s.ExpiresAt.UTC().Format(time.RFC3339), DecidedBy: s.DecidedBy,
	}
	if s.DecidedAt != nil {
		r.DecidedAt = s.DecidedAt.UTC().Format(time.RFC3339)
	}
	if s.ReviewOwed {
		r.BreakGlassReview = &breakGlassReviewResponse{Owed: true, ReviewedBy: s.ReviewedBy, Outcome: s.ReviewOutcome}
		if s.ReviewedAt != nil {
			r.BreakGlassReview.ReviewedAt = s.ReviewedAt.UTC().Format(time.RFC3339)
		}
	}
	return r
}

func (s *HTTPServer) handleSessionsCollection(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		s.handleListPending(w, r)
		return
	case http.MethodPost:
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req createSessionRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	if req.OnBehalfOf != nil {
		http.Error(w, "a session for somebody else is POST /sessions/on-behalf", http.StatusBadRequest)
		return
	}
	var sess *domain.Session
	var err error
	ctx := accesscontext.With(r.Context(), accesscontext.Read(r.Header)) // the Gateway's (ADR-0236)
	minutes := 0
	switch {
	case req.DurationMinutes != nil:
		minutes = *req.DurationMinutes
	case !req.BreakGlass: // a break-glass names its length: absent, it is refused
		minutes = domain.DefaultSessionMinutes
	}
	if req.BreakGlass {
		sess, err = s.svc.CreateBreakGlassSession(ctx, req.RequestedBy, req.ActorRoles, req.PrivilegedAccountID, req.Protocol, req.Justification, minutes)
	} else {
		ticket := application.ApprovalTicketInput{IsString: len(req.Ticket) == 0}
		if len(req.Ticket) > 0 && req.Ticket[0] == '"' {
			ticket.IsString = json.Unmarshal(req.Ticket, &ticket.Value) == nil
		}
		sess, err = s.svc.CreateSessionWithTicketInput(ctx, req.RequestedBy, req.ActorRoles, req.PrivilegedAccountID, req.Protocol, req.Justification, ticket, minutes)
	}
	if writeConditionsNotMet(w, err) {
		return
	}
	switch {
	case err == nil:
	case errors.Is(err, domain.ErrInvalidTicket):
		http.Error(w, domain.ErrInvalidTicket.Error(), http.StatusBadRequest)
		return
	case errors.Is(err, domain.ErrInvalidDuration):
		http.Error(w, domain.ErrInvalidDuration.Error(), http.StatusBadRequest)
		return
	case errors.Is(err, domain.ErrUnsupportedProtocol):
		http.Error(w, domain.ErrUnsupportedProtocol.Error(), http.StatusConflict)
		return
	case errors.Is(err, domain.ErrProtocolMismatch):
		http.Error(w, domain.ErrProtocolMismatch.Error(), http.StatusConflict)
		return
	case errors.Is(err, domain.ErrBreakGlassNotForDatabases):
		http.Error(w, domain.ErrBreakGlassNotForDatabases.Error(), http.StatusConflict)
		return
	case errors.Is(err, domain.ErrBreakGlassNotForKubernetes):
		http.Error(w, domain.ErrBreakGlassNotForKubernetes.Error(), http.StatusConflict)
		return
	case errors.Is(err, domain.ErrBreakGlassNotForScreens):
		http.Error(w, domain.ErrBreakGlassNotForScreens.Error(), http.StatusConflict)
		return
	case errors.Is(err, domain.ErrAccountNotFound):
		http.Error(w, domain.ErrAccountNotFound.Error(), http.StatusNotFound)
		return
	case errors.Is(err, domain.ErrAccountNotPinned):
		http.Error(w, domain.ErrAccountNotPinned.Error(), http.StatusConflict)
		return
	case errors.Is(err, domain.ErrAccountTLSNotPinned):
		http.Error(w, domain.ErrAccountTLSNotPinned.Error(), http.StatusConflict)
		return
	case errors.Is(err, domain.ErrAccountCreator):
		http.Error(w, domain.ErrAccountCreator.Error(), http.StatusConflict)
		return
	case errors.Is(err, domain.ErrTooManyPending):
		// The requester's own quota (ADR-0013): it says how many, and it frees itself.
		http.Error(w, err.Error(), http.StatusTooManyRequests)
		return
	case errors.Is(err, domain.ErrUnavailable):
		// The requests waiting could not be counted: nothing was accepted. The cause
		// stays in this process's log, not in what a client reads.
		log.Printf("session-broker: a session request was not accepted: %v", err)
		http.Error(w, "the request could not be accepted: a dependency is unavailable, try again shortly", http.StatusServiceUnavailable)
		return
	default:
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(toSessionResponse(sess))
}

// -- GET /sessions?status=pending_approval (ADR-0012) -------------------------

// listSessionsResponse follows GET /vault/accounts: items, then the page that was
// served and the total. Truncated appears only when it is true.
type listSessionsResponse struct {
	Items      []sessionResponse `json:"items"`
	Page       int               `json:"page"`
	PageSize   int               `json:"pageSize"`
	TotalItems int               `json:"totalItems"`
	Truncated  bool              `json:"truncated,omitempty"`
}

// handleListPending answers what the caller may decide. The caller is the one the
// Gateway verified (callerId) with the roles of that token (actorRoles, comma-
// separated like the Vault's and the Recorder's routes): the Gateway builds this
// query itself, and only an internal caller can reach it (ADR-0010).
func (s *HTTPServer) handleListPending(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	// Two listings are served: the requests waiting for a decision (ADR-0012, rule 2) and the
	// break-glass reviews due (ADR-0193 §6). Any other status is refused: saying so is better than
	// answering a different question than the one that was asked.
	list := s.svc.ListPendingApprovals
	switch q.Get("status") {
	case string(domain.StatusPendingApproval):
	case StatusFilterBreakGlassReview:
		list = s.svc.ListReviewsDue
	default:
		http.Error(w, "only status=pending_approval and status=breakglass_review are served", http.StatusBadRequest)
		return
	}
	var roles []string
	if raw := q.Get("actorRoles"); raw != "" {
		roles = strings.Split(raw, ",")
	}
	page, _ := strconv.Atoi(q.Get("page"))
	pageSize, _ := strconv.Atoi(q.Get("pageSize"))

	items, total, truncated, err := list(r.Context(), q.Get("callerId"), roles, page, pageSize)
	if writeMetadataError(w, err) {
		return
	}
	switch {
	case err == nil:
	case errors.Is(err, domain.ErrForbidden):
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	default:
		// A dependency did not answer; the cause stays in this process's log.
		log.Printf("session-broker: listing the pending requests failed: %v", err)
		http.Error(w, "the list could not be built: a dependency is unavailable, try again shortly", http.StatusServiceUnavailable)
		return
	}
	page, pageSize = application.ClampPage(page, pageSize) // the page SERVED, as GET /vault/accounts
	out := listSessionsResponse{Items: make([]sessionResponse, 0, len(items)), Page: page, PageSize: pageSize, TotalItems: total, Truncated: truncated}
	for _, sess := range items {
		out.Items = append(out.Items, toSessionResponse(sess))
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

// -- GET /sessions/{id}, DELETE /sessions/{id}, POST /sessions/{id}/connect|approve|reject --

func (s *HTTPServer) handleSessionItem(w http.ResponseWriter, r *http.Request) {
	rest := r.URL.Path[len("/sessions/"):]
	if rest == "" {
		http.Error(w, "missing session id", http.StatusBadRequest)
		return
	}

	if sessionID, tail, ok := strings.Cut(rest, "/takeover-requests/"); ok && strings.HasSuffix(tail, "/notification-ack") {
		requestID, valid := strings.CutSuffix(tail, "/notification-ack")
		if !valid || sessionID == "" || requestID == "" || r.Method != http.MethodPost {
			http.Error(w, "invalid takeover notification route", http.StatusBadRequest)
			return
		}
		s.handleTakeoverNotificationAck(w, r, sessionID, requestID)
		return
	}
	if sessionID, tail, ok := strings.Cut(rest, "/takeover-requests/"); ok && strings.HasSuffix(tail, "/start") {
		requestID, valid := strings.CutSuffix(tail, "/start")
		if !valid || sessionID == "" || requestID == "" || r.Method != http.MethodPost {
			http.Error(w, "invalid takeover start route", http.StatusBadRequest)
			return
		}
		s.handleTakeoverStart(w, r, sessionID, requestID)
		return
	}
	if sessionID, tail, ok := strings.Cut(rest, "/takeover-requests/"); ok && strings.HasSuffix(tail, "/restore") {
		requestID, valid := strings.CutSuffix(tail, "/restore")
		if !valid || sessionID == "" || requestID == "" || r.Method != http.MethodPost {
			http.Error(w, "invalid takeover restore route", http.StatusBadRequest)
			return
		}
		s.handleTakeoverRestore(w, r, sessionID, requestID)
		return
	}
	if sessionID, tail, ok := strings.Cut(rest, "/takeover-requests/"); ok && strings.HasSuffix(tail, "/decision") {
		requestID, valid := strings.CutSuffix(tail, "/decision")
		if !valid || sessionID == "" || requestID == "" || r.Method != http.MethodPost {
			http.Error(w, "invalid takeover decision route", http.StatusBadRequest)
			return
		}
		s.handleTakeoverDecision(w, r, sessionID, requestID)
		return
	}

	if sessionID, tail, ok := strings.Cut(rest, "/shadow-requests/"); ok && strings.HasSuffix(tail, "/end") {
		requestID, valid := strings.CutSuffix(tail, "/end")
		if !valid || sessionID == "" || requestID == "" || r.Method != http.MethodPost {
			http.Error(w, "invalid Shadow end route", http.StatusBadRequest)
			return
		}
		s.handleShadowEnd(w, r, sessionID, requestID)
		return
	}
	if sessionID, tail, ok := strings.Cut(rest, "/shadow-requests/"); ok && strings.HasSuffix(tail, "/notification-ack") {
		requestID, valid := strings.CutSuffix(tail, "/notification-ack")
		if !valid || sessionID == "" || requestID == "" {
			http.Error(w, "invalid Shadow notification route", http.StatusBadRequest)
			return
		}
		s.handleShadowNotificationAck(w, r, sessionID, requestID)
		return
	}
	if sessionID, tail, ok := strings.Cut(rest, "/shadow-requests/"); ok && strings.HasSuffix(tail, "/decision") {
		requestID, valid := strings.CutSuffix(tail, "/decision")
		if !valid || sessionID == "" || requestID == "" || r.Method != http.MethodPost {
			http.Error(w, "invalid Shadow decision route", http.StatusBadRequest)
			return
		}
		s.handleShadowDecision(w, r, sessionID, requestID)
		return
	}

	if id, ok := strings.CutSuffix(rest, "/shadow-availability"); ok {
		s.handleShadowAvailability(w, r, id)
		return
	}

	for suffix, handle := range map[string]func(http.ResponseWriter, *http.Request, string){
		"/connect":                  s.handleConnect,
		"/approve":                  s.handleApprove,
		"/reject":                   s.handleReject,
		"/review":                   s.handleReview,
		"/secret-injection-step-up": s.handleSecretInjectionStepUp,
		"/secret-injection":         s.handleSecretInjection,
		"/secret-paste-step-up":     s.handleSecretPasteStepUp,
		"/secret-paste":             s.handleSecretPaste,
		"/shadow-step-up":           s.handleShadowStepUp,
		"/shadow-requests":          s.handleShadowRequest,
		"/shadow-attach-ticket":     s.handleShadowAttachTicket,
		"/takeover-step-up":         s.handleTakeoverStepUp,
		"/takeover-requests":        s.handleTakeoverRequest,
	} {
		if id, ok := strings.CutSuffix(rest, suffix); ok {
			if suffix == "/shadow-requests" && r.Method == http.MethodGet {
				s.handleShadowCurrentRequest(w, r, id)
				return
			}
			// handleTakeoverRequest reads the current takeover too: the requester's banner is that read.
			if r.Method != http.MethodPost && (suffix != "/takeover-requests" || r.Method != http.MethodGet) {
				http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
				return
			}
			handle(w, r, id)
			return
		}
	}

	id := rest
	switch r.Method {
	case http.MethodGet:
		s.handleGetSession(w, r, id)
	case http.MethodDelete:
		s.handleTerminate(w, r, id)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

// handleGetSession answers a read of one session (ADR-0019). The caller is the one the
// Gateway verified (callerId) with the roles of that token (actorRoles, comma-separated
// like the list's): the Gateway builds this query itself, and only an internal caller can
// reach it (ADR-0010). The refusal says nothing of the session: not its account, not its
// requester.
func (s *HTTPServer) handleGetSession(w http.ResponseWriter, r *http.Request, sessionID string) {
	q := r.URL.Query()
	var roles []string
	if raw := q.Get("actorRoles"); raw != "" {
		roles = strings.Split(raw, ",")
	}
	sess, err := s.svc.GetSession(r.Context(), sessionID, q.Get("callerId"), roles)
	if writeMetadataError(w, err) {
		return
	}
	switch {
	case err == nil:
	case errors.Is(err, domain.ErrNotFound):
		http.Error(w, "session not found", http.StatusNotFound)
		return
	case errors.Is(err, domain.ErrForbidden):
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	default:
		// A dependency did not answer; the cause stays in this process's log.
		log.Printf("session-broker: reading session %s not done: %v", sessionID, err)
		http.Error(w, "the session could not be read: a dependency is unavailable, try again shortly", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(toSessionResponse(sess))
}

// terminateRequest is what the Gateway sends: who is asking, and with which roles, from
// the verified token (ADR-0017). Without a caller — or with a body that is not this —
// there is nothing to end a session on behalf of.
type terminateRequest struct {
	CallerID   string   `json:"callerId"`
	ActorRoles []string `json:"actorRoles"`
}

func (s *HTTPServer) handleTerminate(w http.ResponseWriter, r *http.Request, sessionID string) {
	var req terminateRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		// No body, or not JSON: no caller. Refused like any caller who has no authority,
		// not described (as for connect).
		req = terminateRequest{}
	}
	sess, err := s.svc.TerminateSession(r.Context(), sessionID, req.CallerID, req.ActorRoles)
	if writeMetadataError(w, err) {
		return
	}
	switch {
	case err == nil:
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(toSessionResponse(sess))
	case errors.Is(err, domain.ErrNotFound):
		http.Error(w, "session not found", http.StatusNotFound)
	case errors.Is(err, domain.ErrForbidden):
		http.Error(w, err.Error(), http.StatusForbidden)
	case errors.Is(err, domain.ErrConflict):
		http.Error(w, err.Error(), http.StatusConflict)
	default:
		// A dependency did not answer. Nothing was ended; the cause stays in this
		// process's log, not in what a client reads (it can name an address).
		log.Printf("session-broker: termination of %s not made: %v", sessionID, err)
		http.Error(w, "the session was not ended: a dependency is unavailable, try again shortly", http.StatusServiceUnavailable)
	}
}

// -- POST /sessions/{id}/connect (mirrors docs/api/rest/openapi.yaml, ConnectionTicket) --

type connectionTicketResponse struct {
	ProxyEndpoint        string                    `json:"proxyEndpoint"`
	ProxyControlEndpoint string                    `json:"proxyControlEndpoint,omitempty"`
	Ticket               string                    `json:"ticket"`
	Protocol             string                    `json:"protocol"`
	ExpiresAt            time.Time                 `json:"expiresAt"`
	BrowserSFTPPolicy    *domain.BrowserSFTPPolicy `json:"browserSftpPolicy,omitempty"`
	// DatabaseUser and DatabaseName are what a native client of a database has to name (ADR-0139).
	DatabaseUser string `json:"databaseUser,omitempty"`
	DatabaseName string `json:"databaseName,omitempty"`
}

// connectRequest is what the Gateway sends: who is asking, from the verified token.
// Without it — or with anyone but the session's requester — there is no ticket.
//
// Screen is the operator's screen choice for an RDP session (ADR-0132), relayed by the Gateway
// from the public body; absent, the account's default.
type connectRequest struct {
	CallerID  string               `json:"callerId"`
	Transport string               `json:"transport,omitempty"`
	Screen    *connectScreenChoice `json:"screen,omitempty"`
}

type connectScreenChoice struct {
	Channel    string `json:"channel,omitempty"`
	ColorDepth int    `json:"colorDepth,omitempty"`
}

// connectFailureStage maps wrapped ConnectDetails errors to a small, non-sensitive vocabulary.
func connectFailureStage(err error) string {
	if err == nil {
		return "unknown"
	}
	message := err.Error()
	switch {
	case strings.Contains(message, "reading the account's screen profile"):
		return "account_screen_profile"
	case strings.Contains(message, "resolving account"):
		return "account_lookup"
	case strings.Contains(message, "authorizing vault scope"):
		return "vault_scope"
	case strings.Contains(message, "establishing session on proxy"):
		return "proxy_establish"
	default:
		return "session_or_policy"
	}
}

func (s *HTTPServer) handleConnect(w http.ResponseWriter, r *http.Request, sessionID string) {
	var req connectRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		// No body, or not JSON: no caller. Refused like any caller who is not the
		// requester, not described.
		req = connectRequest{}
	}
	var choice domain.ScreenChoice
	if req.Screen != nil {
		choice = domain.ScreenChoice{Channel: req.Screen.Channel, ColorDepth: req.Screen.ColorDepth}
	}
	if req.Transport != "" && req.Transport != "native" && req.Transport != "web_terminal" && req.Transport != "web_sftp" && req.Transport != "workbench" {
		http.Error(w, "unsupported connect transport", http.StatusBadRequest)
		return
	}
	var proxyEndpoint, ticket, protocol string
	var expiresAt time.Time
	var proxyControlEndpoint string
	var browserSFTPPolicy *domain.BrowserSFTPPolicy
	var err error
	ctx := accesscontext.With(r.Context(), accesscontext.Read(r.Header)) // the Gateway's (ADR-0236)
	native := application.NativeDatabaseAccess{}
	isDatabase := false
	if req.Transport == "native" && req.Screen == nil {
		native, err = s.svc.ConnectNativeDatabase(ctx, sessionID, req.CallerID)
		isDatabase = !errors.Is(err, domain.ErrNotADatabase)
	}
	isKubernetes := false
	if req.Transport == "web_terminal" && req.Screen == nil {
		proxyEndpoint, ticket, protocol, expiresAt, err = s.svc.ConnectKubernetes(ctx, sessionID, req.CallerID)
		isKubernetes = !errors.Is(err, domain.ErrNotKubernetes)
	}
	if isKubernetes {
		proxyControlEndpoint = proxyEndpoint
	} else if isDatabase {
		proxyEndpoint, ticket, protocol, expiresAt = native.Endpoint, native.Ticket, native.Protocol, native.ExpiresAt
	} else if req.Transport == "workbench" {
		if req.Screen != nil {
			http.Error(w, "a screen choice is for RDP sessions only", http.StatusBadRequest)
			return
		}
		proxyEndpoint, ticket, protocol, expiresAt, err = s.svc.ConnectWorkbench(ctx, sessionID, req.CallerID)
	} else if req.Transport == "web_sftp" {
		var policy domain.BrowserSFTPPolicy
		proxyEndpoint, ticket, protocol, expiresAt, proxyControlEndpoint, policy, err = s.svc.ConnectDetailsWithBrowserSFTP(ctx, sessionID, req.CallerID, choice)
		if err == nil {
			browserSFTPPolicy = &policy
		}
	} else {
		proxyEndpoint, ticket, protocol, expiresAt, proxyControlEndpoint, err = s.svc.ConnectDetailsWithProxyControl(ctx, sessionID, req.CallerID, choice)
	}
	if err != nil {
		if errors.Is(err, domain.ErrUnavailable) || errors.Is(err, domain.ErrRecordingUnavailable) {
			// Keep diagnostics useful without logging the wrapped error, which may contain
			// internal addresses or identifiers from a dependency.
			log.Printf("session-broker: connect unavailable at stage %s", connectFailureStage(err))
		}
		if writeMetadataError(w, err) || writeConditionsNotMet(w, err) {
			return
		}
		switch {
		case errors.Is(err, domain.ErrInvalidScreenChoice):
			http.Error(w, err.Error(), http.StatusBadRequest)
		case errors.Is(err, domain.ErrForbidden):
			http.Error(w, err.Error(), http.StatusForbidden)
		case errors.Is(err, domain.ErrRecordingUnavailable):
			// Not a conflict with the session: the platform cannot record it
			// right now. The reason is generic on purpose; the proxy logs the cause.
			http.Error(w, "recording unavailable: the session was not started, try again shortly", http.StatusServiceUnavailable)
		case errors.Is(err, domain.ErrNotFound):
			http.Error(w, "session not found", http.StatusNotFound)
		case errors.Is(err, domain.ErrAccountNotPinned):
			// The account must be pinned first (ADR-0039): the operator is told, by the
			// Vault's code, not its text (ADR-0042).
			http.Error(w, domain.ErrAccountNotPinned.Error(), http.StatusConflict)
		case errors.Is(err, domain.ErrAccountTLSNotPinned):
			http.Error(w, domain.ErrAccountTLSNotPinned.Error(), http.StatusConflict)
		case errors.Is(err, domain.ErrAccountCreator):
			http.Error(w, domain.ErrAccountCreator.Error(), http.StatusConflict)
		case errors.Is(err, domain.ErrUnsupportedProtocol):
			http.Error(w, domain.ErrUnsupportedProtocol.Error(), http.StatusConflict)
		case errors.Is(err, domain.ErrConnectTransport):
			http.Error(w, domain.ErrConnectTransport.Error(), http.StatusConflict)
		case errors.Is(err, domain.ErrDatabaseEngineDisabled):
			http.Error(w, domain.ErrDatabaseEngineDisabled.Error(), http.StatusConflict)
		case errors.Is(err, domain.ErrKubernetesDisabled):
			http.Error(w, domain.ErrKubernetesDisabled.Error(), http.StatusConflict)
		case errors.Is(err, domain.ErrNativeClientsDisabled):
			http.Error(w, domain.ErrNativeClientsDisabled.Error(), http.StatusConflict)
		case errors.Is(err, domain.ErrBrowserSFTPDisabled):
			http.Error(w, "browser SFTP is not enabled for this account", http.StatusConflict)
		case errors.Is(err, domain.ErrConflict):
			http.Error(w, err.Error(), http.StatusConflict)
		default:
			// The Vault, the proxy or the network did not answer as they should. Nothing was
			// started; the cause stays in this process's log, not in what a client reads (it
			// can name an address).
			log.Printf("session-broker: connection to %s not started: %v", sessionID, err)
			http.Error(w, "the session was not started: a dependency is unavailable, try again shortly", http.StatusServiceUnavailable)
		}
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(connectionTicketResponse{ProxyEndpoint: proxyEndpoint, ProxyControlEndpoint: proxyControlEndpoint, Ticket: ticket, Protocol: protocol, ExpiresAt: expiresAt, BrowserSFTPPolicy: browserSFTPPolicy, DatabaseUser: native.Role, DatabaseName: native.Database})
}

// -- POST /sessions/{id}/secret-injection-step-up and /secret-injection (ADR-0097) --

type secretStepUpRequest struct {
	CallerID   string   `json:"callerId"`
	ActorRoles []string `json:"actorRoles"`
}

type secretInjectionRequest struct {
	CallerID         string          `json:"callerId"`
	ActorRoles       []string        `json:"actorRoles"`
	Challenge        string          `json:"challenge"`
	Factor           string          `json:"factor"`
	TOTPCode         string          `json:"totp_code,omitempty"`
	WebAuthnResponse json.RawMessage `json:"webauthn_response,omitempty"`
}

func decodeStrictBoundedJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("multiple JSON values")
		}
		return err
	}
	return nil
}

func (s *HTTPServer) handleSecretInjectionStepUp(w http.ResponseWriter, r *http.Request, sessionID string) {
	w.Header().Set("Cache-Control", "no-store")
	var req secretStepUpRequest
	if err := decodeStrictBoundedJSON(w, r, &req); err != nil || req.CallerID == "" {
		http.Error(w, "invalid secret step-up request", http.StatusBadRequest)
		return
	}
	result, err := s.svc.StartSecretActionStepUp(r.Context(), req.CallerID, req.ActorRoles, sessionID, "secret:inject")
	if err != nil {
		writeSecretActionError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(result)
}

func (s *HTTPServer) handleSecretInjection(w http.ResponseWriter, r *http.Request, sessionID string) {
	w.Header().Set("Cache-Control", "no-store")
	var req secretInjectionRequest
	if err := decodeStrictBoundedJSON(w, r, &req); err != nil || req.CallerID == "" {
		http.Error(w, "invalid secret injection request", http.StatusBadRequest)
		return
	}
	proof := application.MFAActionProof{
		Challenge: req.Challenge, Factor: req.Factor,
		TOTPCode: req.TOTPCode, WebAuthnResponse: req.WebAuthnResponse,
	}
	if err := s.svc.InjectVaultSecretWithStepUp(r.Context(), req.CallerID, req.ActorRoles, sessionID, proof); err != nil {
		var outcome *domain.SecretInjectionOutcomeUnknownError
		if errors.As(err, &outcome) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			_ = json.NewEncoder(w).Encode(secretInjectionOutcomeUnknownResponse{
				Status: "outcome_unknown", InjectionID: outcome.InjectionID,
				Message: "The target may have received the secret. Do not retry; verify the target manually.",
			})
			return
		}
		writeSecretActionError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// -- POST /sessions/{id}/secret-paste-step-up and /secret-paste (ADR-0133) ---------
// The same shapes as the Vault secret's: no text crosses either route. The second returns the
// one-use token the browser encrypts the password with, for the screen proxy.

func (s *HTTPServer) handleSecretPasteStepUp(w http.ResponseWriter, r *http.Request, sessionID string) {
	w.Header().Set("Cache-Control", "no-store")
	var req secretStepUpRequest
	if err := decodeStrictBoundedJSON(w, r, &req); err != nil || req.CallerID == "" {
		http.Error(w, "invalid secret step-up request", http.StatusBadRequest)
		return
	}
	result, err := s.svc.StartSecretActionStepUp(r.Context(), req.CallerID, req.ActorRoles, sessionID, "secret:paste")
	if err != nil {
		writeSecretActionError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(result)
}

func (s *HTTPServer) handleSecretPaste(w http.ResponseWriter, r *http.Request, sessionID string) {
	w.Header().Set("Cache-Control", "no-store")
	var req secretInjectionRequest
	if err := decodeStrictBoundedJSON(w, r, &req); err != nil || req.CallerID == "" {
		http.Error(w, "invalid secret paste request", http.StatusBadRequest)
		return
	}
	proof := application.MFAActionProof{
		Challenge: req.Challenge, Factor: req.Factor,
		TOTPCode: req.TOTPCode, WebAuthnResponse: req.WebAuthnResponse,
	}
	grant, err := s.svc.AuthorizeOperatorPasteWithStepUp(r.Context(), req.CallerID, req.ActorRoles, sessionID, proof)
	if err != nil {
		writeSecretActionError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(grant)
}

func writeSecretActionError(w http.ResponseWriter, err error) {
	if writeMetadataError(w, err) {
		return
	}
	switch {
	case errors.Is(err, domain.ErrForbidden):
		http.Error(w, "secret injection is not authorized or MFA verification failed", http.StatusForbidden)
	case errors.Is(err, domain.ErrNotFound):
		http.Error(w, "session not found", http.StatusNotFound)
	case errors.Is(err, domain.ErrNoStoredSecret):
		http.Error(w, domain.ErrNoStoredSecret.Error(), http.StatusConflict)
	case errors.Is(err, domain.ErrConflict):
		http.Error(w, "secret injection requires an active session", http.StatusConflict)
	case errors.Is(err, domain.ErrUnsupportedProtocol):
		http.Error(w, "secret injection is not supported for this protocol", http.StatusConflict)
	default:
		log.Printf("session-broker: secret injection action failed: %v", err)
		http.Error(w, "secret injection is unavailable; try again shortly", http.StatusServiceUnavailable)
	}
}

// -- POST /sessions/{id}/approve, POST /sessions/{id}/reject (ADR-0011) -------

// decisionRequest is what the Gateway sends: the verified user and the roles of the
// verified token. Whatever the client put in its own body never gets this far.
type decisionRequest struct {
	DecidedBy  string   `json:"decidedBy"`
	ActorRoles []string `json:"actorRoles"`
}

func (s *HTTPServer) handleApprove(w http.ResponseWriter, r *http.Request, sessionID string) {
	s.decide(w, r, sessionID, s.svc.ApproveBreakGlass)
}

func (s *HTTPServer) handleReject(w http.ResponseWriter, r *http.Request, sessionID string) {
	s.decide(w, r, sessionID, s.svc.RejectBreakGlass)
}

func (s *HTTPServer) decide(w http.ResponseWriter, r *http.Request, sessionID string,
	decide func(ctx context.Context, sessionID, decidedBy string, roles []string) (*domain.Session, error)) {
	var req decisionRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		http.Error(w, "invalid decision request", http.StatusBadRequest)
		return
	}
	sess, err := decide(r.Context(), sessionID, req.DecidedBy, req.ActorRoles)
	if writeMetadataError(w, err) || writeConditionsNotMet(w, err) {
		return
	}
	switch {
	case err == nil:
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(toSessionResponse(sess))
	case errors.Is(err, domain.ErrNotFound):
		http.Error(w, "session not found", http.StatusNotFound)
	case errors.Is(err, domain.ErrForbidden):
		http.Error(w, err.Error(), http.StatusForbidden)
	case errors.Is(err, domain.ErrConflict):
		http.Error(w, err.Error(), http.StatusConflict)
	default:
		// A dependency did not answer. The decision was not taken; the cause stays
		// in this process's log, not in what a client reads (it can name an address).
		log.Printf("session-broker: decision on %s not taken: %v", sessionID, err)
		http.Error(w, "the decision was not taken: a dependency is unavailable, try again shortly", http.StatusServiceUnavailable)
	}
}

// -- POST /sessions/{id}/review (ADR-0193) -------------------------------------

// StatusFilterBreakGlassReview is the listing of the break-glass reviews due (ADR-0193 §6). It is
// a filter of GET /sessions, not a status a session has.
const StatusFilterBreakGlassReview = "breakglass_review"

// reviewRequest is what the Gateway sends: the verified user and the roles of the verified token,
// with the client's outcome and note. Whatever identity the client put in its own body never gets
// this far.
type reviewRequest struct {
	ReviewedBy string   `json:"reviewedBy"`
	ActorRoles []string `json:"actorRoles"`
	Outcome    string   `json:"outcome"`
	Note       string   `json:"note"`
}

func (s *HTTPServer) handleReview(w http.ResponseWriter, r *http.Request, sessionID string) {
	var req reviewRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&req); err != nil {
		http.Error(w, "invalid review request", http.StatusBadRequest)
		return
	}
	sess, err := s.svc.ReviewBreakGlass(r.Context(), sessionID, req.ReviewedBy, req.ActorRoles, req.Outcome, req.Note)
	if writeMetadataError(w, err) {
		return
	}
	switch {
	case err == nil:
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(toSessionResponse(sess))
	case errors.Is(err, application.ErrInvalidReview):
		http.Error(w, application.ErrInvalidReview.Error(), http.StatusBadRequest)
	case errors.Is(err, domain.ErrNotFound):
		http.Error(w, "session not found", http.StatusNotFound)
	case errors.Is(err, domain.ErrForbidden):
		http.Error(w, err.Error(), http.StatusForbidden)
	case errors.Is(err, domain.ErrConflict):
		http.Error(w, err.Error(), http.StatusConflict)
	default:
		// The review was not recorded; the cause stays in this process's log.
		log.Printf("session-broker: review of %s not recorded: %v", sessionID, err)
		http.Error(w, "the review was not recorded: a dependency is unavailable, try again shortly", http.StatusServiceUnavailable)
	}
}

type sessionSearchResponse struct {
	Sessions []sessionResponse `json:"sessions"`
	// Next is the cursor of the next page; empty when there is none.
	Next string `json:"next"`
}

// encodeCursor and decodeCursor make a position opaque to the client: base64url of the
// creation time (RFC 3339, nanoseconds) and the id.
func encodeCursor(c *domain.SearchCursor) string {
	if c == nil {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString([]byte(c.CreatedAt.UTC().Format(time.RFC3339Nano) + "|" + c.ID))
}

func decodeCursor(s string) (*domain.SearchCursor, error) {
	if s == "" {
		return nil, nil
	}
	raw, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		return nil, err
	}
	at, id, ok := strings.Cut(string(raw), "|")
	t, err := time.Parse(time.RFC3339Nano, at)
	if !ok || err != nil || id == "" {
		return nil, errors.New("not a cursor")
	}
	return &domain.SearchCursor{CreatedAt: t, ID: id}, nil
}

// handleSearch is GET /sessions/search (ADR-0080): the search from the client, callerId and
// actorRoles from the Gateway.
func (s *HTTPServer) handleSearch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	q := r.URL.Query()
	from, errFrom := time.Parse(time.RFC3339, q.Get("from"))
	to, errTo := time.Parse(time.RFC3339, q.Get("to"))
	after, errCursor := decodeCursor(q.Get("cursor"))
	if errFrom != nil || errTo != nil || errCursor != nil {
		http.Error(w, "from and to are RFC 3339 times, and cursor is the one a page gave", http.StatusBadRequest)
		return
	}
	req := application.SessionSearchRequest{SessionSearch: domain.SessionSearch{
		Text: q.Get("q"), From: from, To: to, After: after,
		Protocol: q.Get("protocol"), RequestedBy: q.Get("requestedBy"), PrivilegedAccountID: q.Get("privilegedAccountId"),
	}, Status: domain.SessionStatus(q.Get("status"))}
	switch q.Get("breakGlass") {
	case "":
	case "true", "false":
		v := q.Get("breakGlass") == "true"
		req.BreakGlass = &v
	default:
		http.Error(w, "breakGlass is true or false", http.StatusBadRequest)
		return
	}
	var roles []string
	if v := q.Get("actorRoles"); v != "" {
		roles = strings.Split(v, ",")
	}
	callerID := q.Get("callerId")
	result, err := s.svc.SearchSessions(r.Context(), callerID, roles, req)
	if writeMetadataError(w, err) {
		return
	}
	switch {
	case err == nil:
	case errors.Is(err, application.ErrInvalidSearch):
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	case errors.Is(err, domain.ErrForbidden):
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	default:
		// Never the text searched, nor the cause: the Gateway relays this body.
		log.Printf("session-broker: a search of sessions for user %s not done: %v", callerID, err)
		http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
		return
	}
	out := sessionSearchResponse{Sessions: make([]sessionResponse, 0, len(result.Sessions)), Next: encodeCursor(result.Next)}
	for _, sess := range result.Sessions {
		out.Sessions = append(out.Sessions, toSessionResponse(sess))
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(out)
}

// writeConditionsNotMet answers an access refused by its conditions (ADR-0236 §14), and says whether it
// did: which kinds, never which hours, which networks, nor which policy.
func writeConditionsNotMet(w http.ResponseWriter, err error) bool {
	var refused *domain.ConditionsNotMetError
	if !errors.As(err, &refused) {
		return false
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusForbidden)
	_ = json.NewEncoder(w).Encode(struct {
		codedError
		Unmet []string `json:"unmet"`
	}{codedError{domain.CodeConditionsNotMet, "the conditions of this access are not met"}, refused.Unmet})
	return true
}

// writeMetadataError answers a session whose row was not attested (ADR-0116), and says whether it
// did. A legacy row is read-only: 409, with the reason. A row whose MAC does not verify may have been
// changed outside the Broker: 500, without detail for the client; the store's log names it.
func writeMetadataError(w http.ResponseWriter, err error) bool {
	switch {
	case errors.Is(err, domain.ErrMetadataUnverified):
		http.Error(w, domain.ErrMetadataUnverified.Error(), http.StatusConflict)
		return true
	case errors.Is(err, domain.ErrMetadataIntegrity):
		http.Error(w, "the session's metadata failed its integrity check: nothing was done", http.StatusInternalServerError)
		return true
	}
	return false
}
