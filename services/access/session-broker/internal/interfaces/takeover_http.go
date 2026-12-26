package interfaces

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"time"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/application"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
)

type TakeoverApplication interface {
	StartStepUp(ctx context.Context, actorID string, actorRoles []string, sessionID string) (application.MFAActionStart, int, error)
	Request(ctx context.Context, input application.TakeoverRequestInput) (*domain.TakeoverRequest, error)
	Decide(ctx context.Context, actorID, sessionID, requestID, decision string) (bool, error)
	Restore(ctx context.Context, actorID, sessionID, requestID string) (bool, error)
	StartTakeover(ctx context.Context, actorID string, actorRoles []string, sessionID, requestID string) (application.TakeoverAttachCapability, error)
	AcknowledgeNotification(ctx context.Context, actorID, sessionID, requestID string) (bool, error)
	EndFromProxy(ctx context.Context, sessionID, requestID, leaseID, reasonCode string) (bool, error)
	Current(ctx context.Context, actorID, sessionID string) (*domain.TakeoverRequest, error)
}

type takeoverStepUpBody struct {
	CallerID   string   `json:"callerId"`
	ActorRoles []string `json:"actorRoles"`
}

type takeoverRequestBody struct {
	CallerID        string                     `json:"callerId"`
	ActorRoles      []string                   `json:"actorRoles"`
	Mode            string                     `json:"mode"`
	Justification   string                     `json:"justification"`
	TicketReference string                     `json:"ticketReference"`
	DurationMinutes int                        `json:"durationMinutes"`
	MFAProof        application.MFAActionProof `json:"mfaProof"`
}

type takeoverDecisionBody struct {
	CallerID string `json:"callerId"`
	Decision string `json:"decision"`
}

type takeoverStepUpResponse struct {
	Challenge string          `json:"challenge"`
	ExpiresIn int             `json:"expires_in"`
	Factors   []string        `json:"factors"`
	WebAuthn  json.RawMessage `json:"webauthn,omitempty"`
	// MaxDurationMinutes is what the account allows (ADR-0206).
	MaxDurationMinutes int `json:"max_duration_minutes"`
}

type takeoverResponse struct {
	ID              string `json:"id"`
	SessionID       string `json:"sessionId"`
	AdminUserID     string `json:"adminUserId"`
	RequesterUserID string `json:"requesterUserId"`
	AccountID       string `json:"accountId"`
	Protocol        string `json:"protocol"`
	Mode            string `json:"mode"`
	Status          string `json:"status"`
	ConsentMode     string `json:"consentMode"`
	Justification   string `json:"justification"`
	TicketReference string `json:"ticketReference"`
	DurationMinutes int    `json:"durationMinutes"`
	RequestedAt     string `json:"requestedAt"`
	ExpiresAt       string `json:"expiresAt"`
}

func takeoverJSON(request *domain.TakeoverRequest) takeoverResponse {
	return takeoverResponse{
		ID: request.ID, SessionID: request.SessionID, AdminUserID: request.AdminUserID,
		RequesterUserID: request.RequesterUserID, AccountID: request.AccountID,
		Protocol: request.Protocol, Mode: request.Mode, Status: request.Status,
		ConsentMode: request.ConsentMode, Justification: request.Justification,
		TicketReference: request.TicketReference, DurationMinutes: request.DurationMinutes,
		RequestedAt: request.RequestedAt.UTC().Format("2006-01-02T15:04:05.999999999Z07:00"),
		ExpiresAt:   request.ExpiresAt.UTC().Format("2006-01-02T15:04:05.999999999Z07:00"),
	}
}

func (s *HTTPServer) handleTakeoverStepUp(w http.ResponseWriter, r *http.Request, sessionID string) {
	if s.takeover == nil {
		http.Error(w, "takeover unavailable", http.StatusServiceUnavailable)
		return
	}
	var body takeoverStepUpBody
	dec := json.NewDecoder(io.LimitReader(r.Body, 8<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil || body.CallerID == "" {
		http.Error(w, "invalid takeover step-up request", http.StatusBadRequest)
		return
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		http.Error(w, "invalid takeover step-up request", http.StatusBadRequest)
		return
	}
	challenge, maxMinutes, err := s.takeover.StartStepUp(r.Context(), body.CallerID, body.ActorRoles, sessionID)
	if err != nil {
		log.Printf("session-broker: takeover step-up failed for session %q: %v", sessionID, err)
		writeTakeoverError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(takeoverStepUpResponse{
		Challenge: challenge.Challenge, ExpiresIn: challenge.ExpiresIn,
		Factors: challenge.Factors, WebAuthn: challenge.WebAuthn, MaxDurationMinutes: maxMinutes,
	})
}

func (s *HTTPServer) handleTakeoverRequest(w http.ResponseWriter, r *http.Request, sessionID string) {
	if s.takeover == nil {
		http.Error(w, "takeover unavailable", http.StatusServiceUnavailable)
		return
	}
	if r.Method == http.MethodGet {
		actorID := r.URL.Query().Get("callerId")
		request, err := s.takeover.Current(r.Context(), actorID, sessionID)
		if err != nil {
			writeTakeoverError(w, err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Type", "application/json")
		response := struct {
			Request *takeoverResponse `json:"request"`
		}{}
		if request != nil {
			value := takeoverJSON(request)
			response.Request = &value
		}
		_ = json.NewEncoder(w).Encode(response)
		return
	}
	var body takeoverRequestBody
	dec := json.NewDecoder(io.LimitReader(r.Body, 16<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil || body.CallerID == "" {
		http.Error(w, "invalid takeover request body", http.StatusBadRequest)
		return
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		http.Error(w, "invalid takeover request body", http.StatusBadRequest)
		return
	}
	request, err := s.takeover.Request(r.Context(), application.TakeoverRequestInput{
		ActorID: body.CallerID, ActorRoles: body.ActorRoles, SessionID: sessionID, Mode: body.Mode,
		Justification: body.Justification, TicketReference: body.TicketReference,
		DurationMinutes: body.DurationMinutes, MFAProof: body.MFAProof,
	})
	if err != nil {
		log.Printf("session-broker: takeover request failed for session %q: %v", sessionID, err)
		writeTakeoverError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(takeoverJSON(request))
}

func (s *HTTPServer) handleTakeoverDecision(w http.ResponseWriter, r *http.Request, sessionID, requestID string) {
	if s.takeover == nil {
		http.Error(w, "takeover unavailable", http.StatusServiceUnavailable)
		return
	}
	var body takeoverDecisionBody
	dec := json.NewDecoder(io.LimitReader(r.Body, 4<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil ||
		(body.Decision != domain.TakeoverDecisionApprove && body.Decision != domain.TakeoverDecisionReject) ||
		body.CallerID == "" {
		http.Error(w, "invalid takeover decision body", http.StatusBadRequest)
		return
	}
	changed, err := s.takeover.Decide(r.Context(), body.CallerID, sessionID, requestID, body.Decision)
	if err != nil {
		writeTakeoverError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]bool{"changed": changed})
}

func (s *HTTPServer) handleTakeoverProxyEnded(w http.ResponseWriter, r *http.Request) {
	if s.takeover == nil {
		http.Error(w, "takeover unavailable", http.StatusServiceUnavailable)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var body struct {
		SessionID  string `json:"session_id"`
		RequestID  string `json:"request_id"`
		LeaseID    string `json:"lease_id"`
		ReasonCode string `json:"reason_code"`
	}
	dec := json.NewDecoder(io.LimitReader(r.Body, 8<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil || body.SessionID == "" || body.RequestID == "" || body.LeaseID == "" || body.ReasonCode == "" {
		http.Error(w, "invalid takeover end callback", http.StatusBadRequest)
		return
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		http.Error(w, "invalid takeover end callback", http.StatusBadRequest)
		return
	}
	changed, err := s.takeover.EndFromProxy(r.Context(), body.SessionID, body.RequestID, body.LeaseID, body.ReasonCode)
	if err != nil {
		writeTakeoverError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]bool{"changed": changed})
}

func (s *HTTPServer) handleTakeoverStart(w http.ResponseWriter, r *http.Request, sessionID, requestID string) {
	if s.takeover == nil {
		http.Error(w, "takeover unavailable", http.StatusServiceUnavailable)
		return
	}
	var body takeoverStepUpBody
	dec := json.NewDecoder(io.LimitReader(r.Body, 4<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil || body.CallerID == "" {
		http.Error(w, "invalid takeover start body", http.StatusBadRequest)
		return
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		http.Error(w, "invalid takeover start body", http.StatusBadRequest)
		return
	}
	capability, err := s.takeover.StartTakeover(r.Context(), body.CallerID, body.ActorRoles, sessionID, requestID)
	if err != nil {
		writeTakeoverError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"requestId": capability.RequestID, "proxyEndpoint": capability.ProxyEndpoint, "proxyTicket": capability.ProxyTicket, "expiresAt": capability.ExpiresAt.UTC().Format(time.RFC3339Nano)})
}

func (s *HTTPServer) handleTakeoverNotificationAck(w http.ResponseWriter, r *http.Request, sessionID, requestID string) {
	if s.takeover == nil {
		http.Error(w, "takeover unavailable", http.StatusServiceUnavailable)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var body takeoverStepUpBody
	dec := json.NewDecoder(io.LimitReader(r.Body, 4<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil || body.CallerID == "" {
		http.Error(w, "invalid takeover notification acknowledgement", http.StatusBadRequest)
		return
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		http.Error(w, "invalid takeover notification acknowledgement", http.StatusBadRequest)
		return
	}
	changed, err := s.takeover.AcknowledgeNotification(r.Context(), body.CallerID, sessionID, requestID)
	if err != nil {
		writeTakeoverError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]bool{"changed": changed})
}

func (s *HTTPServer) handleTakeoverRestore(w http.ResponseWriter, r *http.Request, sessionID, requestID string) {
	if s.takeover == nil {
		http.Error(w, "takeover unavailable", http.StatusServiceUnavailable)
		return
	}
	var body takeoverStepUpBody
	dec := json.NewDecoder(io.LimitReader(r.Body, 4<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil || body.CallerID == "" {
		http.Error(w, "invalid takeover restore body", http.StatusBadRequest)
		return
	}
	changed, err := s.takeover.Restore(r.Context(), body.CallerID, sessionID, requestID)
	if err != nil {
		writeTakeoverError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]bool{"changed": changed})
}

func writeTakeoverError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, domain.ErrNotFound):
		http.Error(w, "session or takeover request not found", http.StatusNotFound)
	case errors.Is(err, domain.ErrSecondFactorRefused):
		http.Error(w, "the second factor was refused", http.StatusForbidden)
	case errors.Is(err, domain.ErrSecondFactorRequired):
		http.Error(w, "an eligible second factor is required", http.StatusForbidden)
	case errors.Is(err, domain.ErrForbidden):
		http.Error(w, "forbidden", http.StatusForbidden)
	case errors.Is(err, domain.ErrShadowDisabled):
		http.Error(w, "takeover is disabled", http.StatusForbidden)
	case errors.Is(err, domain.ErrTakeoverTooLong):
		http.Error(w, "takeover longer than the account allows", http.StatusBadRequest)
	case errors.Is(err, domain.ErrUnsupportedProtocol), errors.Is(err, domain.ErrInvalidTakeoverRequest):
		http.Error(w, "invalid takeover request", http.StatusBadRequest)
	case errors.Is(err, domain.ErrConflict), errors.Is(err, domain.ErrTakeoverConflict):
		http.Error(w, "takeover request state conflict", http.StatusConflict)
	default:
		log.Printf("session-broker: takeover operation unavailable: %v", err) // the caller is not told why
		http.Error(w, "takeover operation unavailable", http.StatusServiceUnavailable)
	}
}
