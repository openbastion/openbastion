package interfaces

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"time"

	"github.com/openbastion/openbastion/services/access/authentication/internal/application"
	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
)

type loginApprovalStartRequest struct {
	Challenge     string `json:"challenge"`
	Application   string `json:"application"`
	SourceAddress string `json:"sourceAddress"`
}
type loginApprovalStartResponse struct {
	Number    string `json:"number"`
	ExpiresIn int    `json:"expiresIn"`
}
type loginApprovalPollRequest struct {
	Challenge string `json:"challenge"`
}

func (s *HTTPServer) handleLoginApprovalStart(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", 405)
		return
	}
	var in loginApprovalStartRequest
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		http.Error(w, "the body is not a request", 400)
		return
	}
	out, err := s.svc.StartLoginApproval(r.Context(), in.Challenge, in.Application, in.SourceAddress)
	if err != nil {
		loginApprovalError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(loginApprovalStartResponse{Number: out.Number, ExpiresIn: int(out.ExpiresIn.Seconds())})
}

func (s *HTTPServer) handleLoginApprovalPoll(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", 405)
		return
	}
	var in loginApprovalPollRequest
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		http.Error(w, "the body is not a request", 400)
		return
	}
	out, err := s.svc.PollLoginApproval(r.Context(), in.Challenge)
	if err != nil {
		loginApprovalError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if out.Pending {
		w.WriteHeader(http.StatusAccepted)
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "pending"})
		return
	}
	_ = json.NewEncoder(w).Encode(loginResponse{AccessToken: out.Token, ExpiresIn: int(out.ExpiresIn.Seconds())})
}

func loginApprovalError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, domain.ErrLoginApprovalPoll):
		w.Header().Set("Retry-After", "1")
		http.Error(w, "poll too frequent", 429)
	case errors.Is(err, domain.ErrLoginApprovalLimit):
		http.Error(w, "too many approval requests", 429)
	case errors.Is(err, domain.ErrLoginApprovalDecisionInProgress):
		http.Error(w, "an approval decision is already in progress", 409)
	case errors.Is(err, application.ErrMFAOff):
		http.Error(w, "login approval is not enabled", 404)
	case errors.Is(err, application.ErrMFARejected), errors.Is(err, application.ErrLoginApprovalRejected), errors.Is(err, domain.ErrLoginApprovalGone), errors.Is(err, domain.ErrChallengeNotFound):
		http.Error(w, "the login approval was refused or expired", 401)
	default:
		log.Printf("authentication: login approval unavailable: %v", err)
		http.Error(w, "login approval unavailable", 503)
	}
}

type loginApprovalItem struct {
	ID            string    `json:"id"`
	RequestedAt   time.Time `json:"requestedAt"`
	ExpiresAt     time.Time `json:"expiresAt"`
	Application   string    `json:"application"`
	SourceAddress string    `json:"sourceAddress"`
}
type loginApprovalsResponse struct {
	Items []loginApprovalItem `json:"items"`
}

func (s *HTTPServer) handleGetLoginApprovals(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	userID := r.PathValue("user_id")
	if r.Method != http.MethodGet || !validInternalUserID(userID) || r.URL.RawQuery != "" {
		http.Error(w, "invalid request", 400)
		return
	}
	a, ok, err := s.svc.PendingLoginApproval(r.Context(), userID)
	if err != nil {
		loginApprovalError(w, err)
		return
	}
	out := loginApprovalsResponse{Items: []loginApprovalItem{}}
	if ok {
		out.Items = append(out.Items, loginApprovalItem{ID: a.ID, RequestedAt: a.RequestedAt.UTC(), ExpiresAt: a.ExpiresAt.UTC(), Application: a.Application, SourceAddress: a.SourceAddress})
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

type loginApprovalDecisionRequest struct {
	Decision string `json:"decision"`
	Number   string `json:"number,omitempty"`
}

func (s *HTTPServer) handleDecideLoginApproval(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	userID, id := r.PathValue("user_id"), r.PathValue("approval_id")
	if r.Method != http.MethodPost || !validInternalUserID(userID) {
		http.Error(w, "invalid request", 400)
		return
	}
	var in loginApprovalDecisionRequest
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil || len(in.Number) > 2 {
		http.Error(w, "the body is not a decision", 400)
		return
	}
	if err := s.svc.DecideLoginApproval(r.Context(), userID, id, in.Decision, in.Number); err != nil {
		if errors.Is(err, domain.ErrLoginApprovalGone) {
			http.Error(w, "no pending approval", http.StatusNotFound)
			return
		}
		loginApprovalError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
