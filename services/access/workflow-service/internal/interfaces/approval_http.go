package interfaces

import (
	"io"
	"net/http"
	"time"

	"github.com/openbastion/openbastion/services/access/workflow-service/internal/domain"
)

type createApprovalHTTPRequest struct {
	Context         *requestContext `json:"context"`
	RequestID       string          `json:"request_id"`
	ResourceType    string          `json:"resource_type"`
	ResourceID      string          `json:"resource_id"`
	RequesterUserID string          `json:"requester_user_id"`
	// InitiatorUserID is who opened the session for the requester (ADR-0207), absent otherwise.
	InitiatorUserID   string    `json:"initiator_user_id"`
	AccountID         string    `json:"account_id"`
	TicketReference   string    `json:"ticket_reference"`
	DecisionExpiresAt time.Time `json:"decision_expires_at"`
	IdempotencyKey    string    `json:"idempotency_key"`
	// The review of a command line (ADR-0228 (c)); absent for a session.
	SessionID     string `json:"session_id,omitempty"`
	Rule          int    `json:"rule,omitempty"`
	Program       string `json:"program,omitempty"`
	FirstSequence int64  `json:"first_sequence,omitempty"`
	LastSequence  int64  `json:"last_sequence,omitempty"`
}

// review is what the request says of a command line, or nil when it says nothing.
func (r createApprovalHTTPRequest) review() *domain.CommandReview {
	c := domain.CommandReview{SessionID: r.SessionID, Rule: r.Rule, Program: r.Program, FirstSequence: r.FirstSequence, LastSequence: r.LastSequence}
	if c == (domain.CommandReview{}) {
		return nil
	}
	return &c
}

type decideApprovalHTTPRequest struct {
	Context          *requestContext `json:"context"`
	ExpectedRevision *uint64         `json:"expected_revision"`
	Reason           string          `json:"reason"`
}

type cancelApprovalHTTPRequest struct {
	Context          *requestContext `json:"context"`
	ExpectedRevision *uint64         `json:"expected_revision"`
	ReasonCode       string          `json:"reason_code"`
}

type approvalRequestResponse struct {
	RequestID         string     `json:"request_id"`
	ResourceType      string     `json:"resource_type"`
	ResourceID        string     `json:"resource_id"`
	RequesterUserID   string     `json:"requester_user_id"`
	AccountID         string     `json:"account_id"`
	TicketReference   string     `json:"ticket_reference"`
	ApproverUserID    string     `json:"approver_user_id"`
	HierarchyRevision uint64     `json:"hierarchy_revision"`
	Status            string     `json:"status"`
	DecisionExpiresAt time.Time  `json:"decision_expires_at"`
	CreatedAt         time.Time  `json:"created_at"`
	DecidedBy         string     `json:"decided_by"`
	DecidedAt         *time.Time `json:"decided_at"`
	DecisionReason    string     `json:"decision_reason"`
	Revision          uint64     `json:"revision"`
	// InitiatorUserID is left out when there is none: a Broker that does not know it refuses an
	// answer with a field it cannot read, and only for these requests (ADR-0207).
	InitiatorUserID string     `json:"initiator_user_id,omitempty"`
	ConsumedAt      *time.Time `json:"consumed_at,omitempty"`
	// The review of a command line (ADR-0228 (c)); absent for a session.
	SessionID     string `json:"session_id,omitempty"`
	Rule          int    `json:"rule,omitempty"`
	Program       string `json:"program,omitempty"`
	FirstSequence int64  `json:"first_sequence,omitempty"`
	LastSequence  int64  `json:"last_sequence,omitempty"`
}

type approvalPageResponse struct {
	Items      []approvalRequestResponse `json:"items"`
	Page       int                       `json:"page"`
	PageSize   int                       `json:"page_size"`
	TotalItems int                       `json:"total_items"`
	Truncated  bool                      `json:"truncated"`
}

func (s *HTTPServer) handleCreateApprovalRequest(w http.ResponseWriter, r *http.Request) {
	if s.approvals == nil {
		http.Error(w, "workflow service unavailable", http.StatusServiceUnavailable)
		return
	}
	var req createApprovalHTTPRequest
	if !decodeBody(w, r, &req) {
		return
	}
	// The Broker worker is a system caller. The requester is copied from its
	// durable session row and is never accepted as the actor of this RPC.
	if req.Context == nil || req.Context.ActorUserID != "" || len(req.Context.ActorRoles) != 0 {
		http.Error(w, "invalid system request context", http.StatusBadRequest)
		return
	}
	created, err := s.approvals.CreateApprovalRequest(r.Context(), domain.CreateApprovalInput{
		RequestID: req.RequestID, ResourceType: req.ResourceType, ResourceID: req.ResourceID,
		RequesterUserID: req.RequesterUserID, InitiatorUserID: req.InitiatorUserID, AccountID: req.AccountID, TicketReference: req.TicketReference,
		DecisionExpiresAt: req.DecisionExpiresAt, IdempotencyKey: req.IdempotencyKey,
		Command: req.review(),
	})
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, approvalResponse(created))
}

// handleApproverOf tells the Broker who would approve a request of this user (ADR-0207 §9).
func (s *HTTPServer) handleApproverOf(w http.ResponseWriter, r *http.Request) {
	if s.approvals == nil {
		http.Error(w, "workflow service unavailable", http.StatusServiceUnavailable)
		return
	}
	if r.URL.RawQuery != "" {
		http.Error(w, "invalid query", http.StatusBadRequest)
		return
	}
	if !approvalBodyAbsent(w, r) {
		return
	}
	relation, revision, err := s.approvals.ApproverOf(r.Context(), r.PathValue("user_id"))
	if err != nil {
		writeError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, managerRelationResponse{UserID: relation.SubordinateUserID, ManagerUserID: relation.ManagerUserID, Revision: revision, UpdatedAt: relation.UpdatedAt})
}

func (s *HTTPServer) handleGetApprovalRequest(w http.ResponseWriter, r *http.Request) {
	if s.approvals == nil {
		http.Error(w, "workflow service unavailable", http.StatusServiceUnavailable)
		return
	}
	if !approvalBodyAbsent(w, r) {
		return
	}
	var request *domain.ApprovalRequest
	var err error
	if r.URL.RawQuery == "" {
		request, err = s.approvals.GetApprovalRequest(r.Context(), r.PathValue("request_id"))
	} else {
		// With an actor, only what this person may decide now (ADR-0228).
		ctx, ok := contextFromQuery(w, r)
		if !ok {
			return
		}
		request, err = s.approvals.DecidableCommandReview(r.Context(), r.PathValue("request_id"), ctx.ActorUserID)
	}
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, approvalResponse(request))
}

func (s *HTTPServer) handleListPendingApprovals(w http.ResponseWriter, r *http.Request) {
	if s.approvals == nil {
		http.Error(w, "workflow service unavailable", http.StatusServiceUnavailable)
		return
	}
	ctx, ok := contextFromQuery(w, r, "page", "page_size", "resource_type")
	if !ok {
		return
	}
	if !approvalBodyAbsent(w, r) {
		return
	}
	query := r.URL.Query()
	list := s.approvals.ListPendingApprovals
	switch kinds := query["resource_type"]; {
	case len(kinds) == 0, len(kinds) == 1 && kinds[0] == domain.ResourceSession:
	case len(kinds) == 1 && kinds[0] == domain.ResourceCommand:
		list = s.approvals.ListPendingCommandReviews
	default:
		http.Error(w, "invalid resource_type", http.StatusBadRequest)
		return
	}
	query.Del("resource_type")
	page, pageSize, _, ok := hierarchyQuery(w, query, false)
	if !ok {
		return
	}
	result, err := list(r.Context(), ctx.ActorUserID, ctx.ActorRoles, page, pageSize)
	if err != nil {
		writeError(w, err)
		return
	}
	items := make([]approvalRequestResponse, 0, len(result.Items))
	for i := range result.Items {
		items = append(items, approvalResponse(&result.Items[i]))
	}
	writeJSON(w, http.StatusOK, approvalPageResponse{Items: items, Page: result.Page, PageSize: result.PageSize, TotalItems: result.TotalItems, Truncated: result.Truncated})
}

func (s *HTTPServer) handleApproveRequest(w http.ResponseWriter, r *http.Request) {
	s.handleDecideApprovalRequest(w, r, domain.ApprovalApproved)
}
func (s *HTTPServer) handleRejectRequest(w http.ResponseWriter, r *http.Request) {
	s.handleDecideApprovalRequest(w, r, domain.ApprovalRejected)
}

func (s *HTTPServer) handleDecideApprovalRequest(w http.ResponseWriter, r *http.Request, decision domain.ApprovalStatus) {
	if s.approvals == nil {
		http.Error(w, "workflow service unavailable", http.StatusServiceUnavailable)
		return
	}
	var req decideApprovalHTTPRequest
	if !decodeBody(w, r, &req) {
		return
	}
	if req.ExpectedRevision == nil || req.Context == nil || req.Context.ActorUserID == "" {
		http.Error(w, "context.actor_user_id and expected_revision are required", http.StatusBadRequest)
		return
	}
	updated, err := s.approvals.DecideApprovalRequest(r.Context(), r.PathValue("request_id"), req.Context.ActorUserID, req.Context.ActorRoles, *req.ExpectedRevision, decision, req.Reason)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, approvalResponse(updated))
}

func (s *HTTPServer) handleCancelApprovalRequest(w http.ResponseWriter, r *http.Request) {
	if s.approvals == nil {
		http.Error(w, "workflow service unavailable", http.StatusServiceUnavailable)
		return
	}
	var req cancelApprovalHTTPRequest
	if !decodeBody(w, r, &req) {
		return
	}
	if req.ExpectedRevision == nil || req.Context == nil || req.Context.ActorUserID != "" || len(req.Context.ActorRoles) != 0 {
		http.Error(w, "expected_revision and system request context are required", http.StatusBadRequest)
		return
	}
	updated, err := s.approvals.CancelApprovalRequest(r.Context(), r.PathValue("request_id"), *req.ExpectedRevision, req.ReasonCode)
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, approvalResponse(updated))
}

// handleConsumeApprovalRequest uses the approval of a command line, once (ADR-0228 § 8).
func (s *HTTPServer) handleConsumeApprovalRequest(w http.ResponseWriter, r *http.Request) {
	if s.approvals == nil {
		http.Error(w, "workflow service unavailable", http.StatusServiceUnavailable)
		return
	}
	if r.URL.RawQuery != "" {
		http.Error(w, "invalid query", http.StatusBadRequest)
		return
	}
	if !approvalBodyAbsent(w, r) {
		return
	}
	consumed, err := s.approvals.ConsumeCommandReview(r.Context(), r.PathValue("request_id"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, approvalResponse(consumed))
}

func approvalBodyAbsent(w http.ResponseWriter, r *http.Request) bool {
	if r.Body == nil {
		return true
	}
	data, err := io.ReadAll(io.LimitReader(r.Body, 1))
	_ = r.Body.Close()
	if err != nil || len(data) != 0 {
		http.Error(w, "request body is not allowed", http.StatusBadRequest)
		return false
	}
	return true
}

func approvalResponse(request *domain.ApprovalRequest) approvalRequestResponse {
	out := approvalRequestResponse{
		RequestID: request.ID, ResourceType: request.ResourceType, ResourceID: request.ResourceID,
		RequesterUserID: request.RequesterUserID, InitiatorUserID: request.InitiatorUserID, AccountID: request.AccountID, TicketReference: request.TicketReference,
		ApproverUserID: request.ApproverUserID, HierarchyRevision: request.HierarchyRevision, Status: string(request.Status),
		DecisionExpiresAt: request.DecisionExpiresAt, CreatedAt: request.CreatedAt, DecidedBy: request.DecidedBy,
		DecidedAt: request.DecidedAt, DecisionReason: request.DecisionReason, Revision: request.Revision, ConsumedAt: request.ConsumedAt,
	}
	if c := request.Command; c != nil {
		out.SessionID, out.Rule, out.Program, out.FirstSequence, out.LastSequence = c.SessionID, c.Rule, c.Program, c.FirstSequence, c.LastSequence
	}
	return out
}
