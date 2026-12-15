package interfaces

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/application"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
)

// ShadowApplication is the narrow HTTP-facing application port. It cannot issue a
// target connection, retrieve credentials, or send input to an observer.
type ShadowApplication interface {
	StartStepUp(ctx context.Context, actorID string, actorRoles []string, sessionID string) (application.MFAActionStart, error)
	Request(ctx context.Context, input application.ShadowRequestInput) (*domain.ShadowRequest, error)
	Decide(ctx context.Context, actorID, sessionID, requestID, decision string) (bool, error)
}

type shadowRequestBody struct {
	Justification   string                     `json:"justification"`
	TicketReference string                     `json:"ticketReference"`
	DurationMinutes int                        `json:"durationMinutes"`
	MFAProof        application.MFAActionProof `json:"mfaProof"`
}

type shadowDecisionBody struct {
	Decision string `json:"decision"`
}

type shadowRequestResponse struct {
	ID              string `json:"id"`
	SessionID       string `json:"sessionId"`
	ObserverUserID  string `json:"observerUserId"`
	RequesterUserID string `json:"requesterUserId"`
	AccountID       string `json:"accountId"`
	Protocol        string `json:"protocol"`
	Status          string `json:"status"`
	ConsentMode     string `json:"consentMode"`
	Justification   string `json:"justification"`
	TicketReference string `json:"ticketReference"`
	DurationMinutes int    `json:"durationMinutes"`
	RequestedAt     string `json:"requestedAt"`
	ExpiresAt       string `json:"expiresAt"`
}

func shadowResponse(request *domain.ShadowRequest) shadowRequestResponse {
	return shadowRequestResponse{ID: request.ID, SessionID: request.SessionID, ObserverUserID: request.ObserverUserID,
		RequesterUserID: request.RequesterUserID, AccountID: request.AccountID, Protocol: request.Protocol,
		Status: request.Status, ConsentMode: request.ConsentMode, Justification: request.Justification,
		TicketReference: request.TicketReference, DurationMinutes: request.DurationMinutes,
		RequestedAt: request.RequestedAt.UTC().Format(time.RFC3339Nano), ExpiresAt: request.ExpiresAt.UTC().Format(time.RFC3339Nano)}
}

func (s *HTTPServer) shadowCaller(r *http.Request) (string, []string) {
	q := r.URL.Query()
	roles := []string(nil)
	if raw := q.Get("actorRoles"); raw != "" {
		roles = strings.Split(raw, ",")
	}
	return q.Get("callerId"), roles
}

func (s *HTTPServer) handleShadowStepUp(w http.ResponseWriter, r *http.Request, sessionID string) {
	if s.shadow == nil {
		http.Error(w, "Shadow observation unavailable", http.StatusServiceUnavailable)
		return
	}
	actorID, roles := s.shadowCaller(r)
	challenge, err := s.shadow.StartStepUp(r.Context(), actorID, roles, sessionID)
	if err != nil {
		writeShadowError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(challenge)
}

func (s *HTTPServer) handleShadowRequest(w http.ResponseWriter, r *http.Request, sessionID string) {
	if s.shadow == nil {
		http.Error(w, "Shadow observation unavailable", http.StatusServiceUnavailable)
		return
	}
	actorID, roles := s.shadowCaller(r)
	var body shadowRequestBody
	dec := json.NewDecoder(io.LimitReader(r.Body, 16<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil {
		http.Error(w, "invalid Shadow request body", http.StatusBadRequest)
		return
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		http.Error(w, "invalid Shadow request body", http.StatusBadRequest)
		return
	}
	request, err := s.shadow.Request(r.Context(), application.ShadowRequestInput{ActorID: actorID, ActorRoles: roles,
		SessionID: sessionID, Justification: body.Justification, TicketReference: body.TicketReference,
		DurationMinutes: body.DurationMinutes, MFAProof: body.MFAProof})
	if err != nil {
		writeShadowError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(shadowResponse(request))
}

func (s *HTTPServer) handleShadowDecision(w http.ResponseWriter, r *http.Request, sessionID, requestID string) {
	if s.shadow == nil {
		http.Error(w, "Shadow observation unavailable", http.StatusServiceUnavailable)
		return
	}
	actorID, _ := s.shadowCaller(r)
	var body shadowDecisionBody
	dec := json.NewDecoder(io.LimitReader(r.Body, 4<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil || (body.Decision != domain.ShadowDecisionApprove && body.Decision != domain.ShadowDecisionReject) {
		http.Error(w, "invalid Shadow decision body", http.StatusBadRequest)
		return
	}
	changed, err := s.shadow.Decide(r.Context(), actorID, sessionID, requestID, body.Decision)
	if err != nil {
		writeShadowError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]bool{"changed": changed})
}

func writeShadowError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, domain.ErrNotFound):
		http.Error(w, "session or Shadow request not found", http.StatusNotFound)
	case errors.Is(err, domain.ErrForbidden):
		http.Error(w, "forbidden", http.StatusForbidden)
	case errors.Is(err, domain.ErrShadowDisabled):
		http.Error(w, "Shadow observation is disabled", http.StatusForbidden)
	case errors.Is(err, domain.ErrUnsupportedProtocol), errors.Is(err, domain.ErrInvalidShadowRequest):
		http.Error(w, "invalid Shadow request", http.StatusBadRequest)
	case errors.Is(err, domain.ErrConflict), errors.Is(err, domain.ErrShadowConflict):
		http.Error(w, "Shadow request state conflict", http.StatusConflict)
	default:
		http.Error(w, "Shadow operation unavailable", http.StatusServiceUnavailable)
	}
}
