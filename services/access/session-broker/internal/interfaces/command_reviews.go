package interfaces

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strconv"
	"time"

	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/application"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
)

// The review of a command line (ADR-0228 (c)): what the proxy of a shell asks, and what the Gateway asks for
// the people who decide. No answer ever carries a line, or anything to run.
const commandReviewsInternal = "/internal/v1/command-reviews"

func (s *HTTPServer) commandReviewRoutes(mux *http.ServeMux) {
	mux.HandleFunc("POST "+commandReviewsInternal, s.handleRequestCommandReview)
	mux.HandleFunc("POST "+commandReviewsInternal+"/{review_id}/claim", s.handleClaimCommandReview)
	mux.HandleFunc("POST "+commandReviewsInternal+"/{review_id}/cancel", s.handleCancelCommandReview)
	mux.HandleFunc("GET /command-reviews", s.handleListCommandReviews)
	mux.HandleFunc("GET /command-reviews/{review_id}", s.handleGetCommandReview)
	mux.HandleFunc("POST /command-reviews/{review_id}/approve", func(w http.ResponseWriter, r *http.Request) { s.decideCommandReview(w, r, true) })
	mux.HandleFunc("POST /command-reviews/{review_id}/reject", func(w http.ResponseWriter, r *http.Request) { s.decideCommandReview(w, r, false) })
}

type commandReviewCreateRequest struct {
	ReviewID      string `json:"review_id"`
	SessionID     string `json:"session_id"`
	Rule          int    `json:"rule"`
	Program       string `json:"program"`
	PolicySHA256  string `json:"policy_sha256"`
	FirstSequence int64  `json:"first_sequence"`
	LastSequence  int64  `json:"last_sequence"`
}

type commandReviewStatusResponse struct {
	Status            string     `json:"status"`
	DecisionExpiresAt *time.Time `json:"decision_expires_at,omitempty"`
}

type commandReviewClaimRequest struct {
	SessionID string `json:"session_id"`
}

type commandReviewCancelRequest struct {
	SessionID  string `json:"session_id"`
	ReasonCode string `json:"reason_code"`
}

// reviewsItsOwn answers a proxy that names a session it does not relay as if there were no such session:
// one that is compromised neither uses nor cancels the approvals of another.
func (s *HTTPServer) reviewsItsOwn(w http.ResponseWriter, r *http.Request, sessionID string) bool {
	caller, named := mtls.CallerFrom(r.Context())
	if !named { // without mutual TLS (development only) nobody is
		return true
	}
	proxy, err := s.svc.ProxyOf(r.Context(), sessionID)
	if err == nil && proxy != caller {
		log.Printf("session-broker: %s asked for a command review in a session it does not relay: refused", caller)
		err = domain.ErrNotFound
	}
	return !writeCommandReviewError(w, err)
}

func (s *HTTPServer) handleRequestCommandReview(w http.ResponseWriter, r *http.Request) {
	var req commandReviewCreateRequest
	if decodeStrictBoundedJSON(w, r, &req) != nil {
		http.Error(w, "invalid command review", http.StatusBadRequest)
		return
	}
	if !s.reviewsItsOwn(w, r, req.SessionID) {
		return
	}
	expiresAt, err := s.svc.RequestCommandReview(r.Context(), application.CommandReviewRequest{ReviewID: req.ReviewID, PolicySHA256: req.PolicySHA256,
		CommandReview: domain.CommandReview{SessionID: req.SessionID, Rule: req.Rule, Program: req.Program, FirstSequence: req.FirstSequence, LastSequence: req.LastSequence}})
	if writeCommandReviewError(w, err) {
		return
	}
	writeCommandReview(w, http.StatusAccepted, commandReviewStatusResponse{Status: application.ReviewPending, DecisionExpiresAt: &expiresAt})
}

func (s *HTTPServer) handleClaimCommandReview(w http.ResponseWriter, r *http.Request) {
	var req commandReviewClaimRequest
	if decodeStrictBoundedJSON(w, r, &req) != nil {
		http.Error(w, "invalid command review", http.StatusBadRequest)
		return
	}
	if !s.reviewsItsOwn(w, r, req.SessionID) {
		return
	}
	status, err := s.svc.ClaimCommandReview(r.Context(), r.PathValue("review_id"), req.SessionID)
	if writeCommandReviewError(w, err) {
		return
	}
	writeCommandReview(w, http.StatusOK, commandReviewStatusResponse{Status: status})
}

func (s *HTTPServer) handleCancelCommandReview(w http.ResponseWriter, r *http.Request) {
	var req commandReviewCancelRequest
	if decodeStrictBoundedJSON(w, r, &req) != nil {
		http.Error(w, "invalid command review", http.StatusBadRequest)
		return
	}
	if !s.reviewsItsOwn(w, r, req.SessionID) {
		return
	}
	if writeCommandReviewError(w, s.svc.CancelCommandReview(r.Context(), r.PathValue("review_id"), req.SessionID, req.ReasonCode)) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// commandReviewResponse is a review as the Gateway reads it. The ranks are for the Command Recorder,
// which has the lines.
type commandReviewResponse struct {
	ID            string    `json:"id"`
	SessionID     string    `json:"sessionId"`
	AccountID     string    `json:"accountId"`
	RequesterID   string    `json:"requesterId"`
	InitiatorID   string    `json:"initiatorId,omitempty"`
	Rule          int       `json:"rule"`
	Program       string    `json:"program"`
	FirstSequence int64     `json:"firstSequence"`
	LastSequence  int64     `json:"lastSequence"`
	Status        string    `json:"status"`
	CreatedAt     time.Time `json:"createdAt"`
	ExpiresAt     time.Time `json:"expiresAt"`
	Revision      uint64    `json:"revision"`
}

type commandReviewListResponse struct {
	Items      []commandReviewResponse `json:"items"`
	Page       int                     `json:"page"`
	PageSize   int                     `json:"pageSize"`
	TotalItems int                     `json:"totalItems"`
	Truncated  bool                    `json:"truncated"`
}

// commandReviewDecision: the Gateway says who decides, from their token.
type commandReviewDecision struct {
	DecidedBy string `json:"decidedBy"`
	Revision  uint64 `json:"revision"`
}

func toCommandReview(r *domain.WorkflowApprovalRequest) commandReviewResponse {
	return commandReviewResponse{ID: r.RequestID, SessionID: r.Command.SessionID, AccountID: r.AccountID, RequesterID: r.RequesterUserID, InitiatorID: r.InitiatorUserID,
		Rule: r.Command.Rule, Program: r.Command.Program, FirstSequence: r.Command.FirstSequence, LastSequence: r.Command.LastSequence,
		Status: string(r.Status), CreatedAt: r.CreatedAt, ExpiresAt: r.DecisionExpiresAt, Revision: r.Revision}
}

func (s *HTTPServer) handleListCommandReviews(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	page, _ := strconv.Atoi(q.Get("page"))
	pageSize, _ := strconv.Atoi(q.Get("pageSize"))
	list, err := s.svc.ListCommandReviews(r.Context(), q.Get("callerId"), page, pageSize)
	if writeCommandReviewError(w, err) {
		return
	}
	out := commandReviewListResponse{Items: make([]commandReviewResponse, 0, len(list.Items)), Page: list.Page, PageSize: list.PageSize, TotalItems: list.TotalItems, Truncated: list.Truncated}
	for i := range list.Items {
		out.Items = append(out.Items, toCommandReview(&list.Items[i]))
	}
	writeCommandReview(w, http.StatusOK, out)
}

func (s *HTTPServer) handleGetCommandReview(w http.ResponseWriter, r *http.Request) {
	review, err := s.svc.CommandReview(r.Context(), r.PathValue("review_id"), r.URL.Query().Get("callerId"))
	if writeCommandReviewError(w, err) {
		return
	}
	writeCommandReview(w, http.StatusOK, toCommandReview(review))
}

func (s *HTTPServer) decideCommandReview(w http.ResponseWriter, r *http.Request, approve bool) {
	var req commandReviewDecision
	if decodeStrictBoundedJSON(w, r, &req) != nil {
		http.Error(w, "invalid decision", http.StatusBadRequest)
		return
	}
	review, err := s.svc.DecideCommandReview(r.Context(), r.PathValue("review_id"), req.DecidedBy, req.Revision, approve)
	if writeCommandReviewError(w, err) {
		return
	}
	writeCommandReview(w, http.StatusOK, toCommandReview(review))
}

func writeCommandReview(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

// writeCommandReviewError answers err, if there is one. The cause of an outage stays in the log.
func writeCommandReviewError(w http.ResponseWriter, err error) bool {
	if err == nil || writeMetadataError(w, err) {
		return err != nil
	}
	status, message := http.StatusServiceUnavailable, "a dependency is unavailable, try again shortly"
	switch {
	case errors.Is(err, application.ErrInvalidCommandReview):
		status, message = http.StatusBadRequest, "invalid command review"
	case errors.Is(err, domain.ErrNotFound):
		status, message = http.StatusNotFound, "command review not found"
	case errors.Is(err, domain.ErrConflict):
		status, message = http.StatusConflict, "the command review is not in the expected state"
	case errors.Is(err, domain.ErrForbidden):
		status, message = http.StatusForbidden, "forbidden"
	default:
		log.Printf("session-broker: command review: %v", err)
	}
	http.Error(w, message, status)
	return true
}
