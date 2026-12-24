package interfaces

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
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
	Current(ctx context.Context, actorID, sessionID string) (*domain.ShadowRequest, error)
	Availability(ctx context.Context, actorID string, actorRoles []string, sessionID string) (bool, error)
	StartObservation(ctx context.Context, actorID string, actorRoles []string, sessionID string) (application.ShadowAttachCapability, error)
	ReportEnded(ctx context.Context, sessionID, requestID, reasonCode string) (domain.ShadowEndResult, bool, error)
	EndByActor(ctx context.Context, actorID string, actorRoles []string, sessionID, requestID string) (bool, error)
	AcknowledgeNotification(ctx context.Context, actorID, sessionID, requestID string) (bool, error)
}

type shadowStepUpBody struct {
	CallerID   string   `json:"callerId"`
	ActorRoles []string `json:"actorRoles"`
}

type shadowRequestBody struct {
	CallerID        string                     `json:"callerId"`
	ActorRoles      []string                   `json:"actorRoles"`
	Justification   string                     `json:"justification"`
	TicketReference string                     `json:"ticketReference"`
	DurationMinutes int                        `json:"durationMinutes"`
	MFAProof        application.MFAActionProof `json:"mfaProof"`
}

type shadowDecisionBody struct {
	CallerID string `json:"callerId"`
	Decision string `json:"decision"`
}

type shadowAttachTicketResponse struct {
	ProxyTicket   string    `json:"proxy_ticket"`
	ProxyEndpoint string    `json:"proxy_endpoint"`
	RequestID     string    `json:"request_id"`
	ExpiresAt     time.Time `json:"expires_at"`
}

type shadowStepUpResponse struct {
	Challenge string          `json:"challenge"`
	ExpiresIn int             `json:"expiresIn"`
	Factors   []string        `json:"factors"`
	WebAuthn  json.RawMessage `json:"webauthn,omitempty"`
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

func (s *HTTPServer) handleShadowCurrentRequest(w http.ResponseWriter, r *http.Request, sessionID string) {
	if s.shadow == nil {
		http.Error(w, "Shadow observation unavailable", http.StatusServiceUnavailable)
		return
	}
	actorID := r.URL.Query().Get("callerId")
	request, err := s.shadow.Current(r.Context(), actorID, sessionID)
	if err != nil {
		log.Printf("session-broker: Shadow current request lookup failed: %v", err)
		writeShadowError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	response := struct {
		Request *shadowRequestResponse `json:"request"`
	}{}
	if request != nil {
		projection := shadowResponse(request)
		response.Request = &projection
	}
	_ = json.NewEncoder(w).Encode(response)
}

func (s *HTTPServer) handleShadowStepUp(w http.ResponseWriter, r *http.Request, sessionID string) {
	if s.shadow == nil {
		http.Error(w, "Shadow observation unavailable", http.StatusServiceUnavailable)
		return
	}
	var body shadowStepUpBody
	dec := json.NewDecoder(io.LimitReader(r.Body, 8<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil || body.CallerID == "" {
		http.Error(w, "invalid Shadow step-up request", http.StatusBadRequest)
		return
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		http.Error(w, "invalid Shadow step-up request", http.StatusBadRequest)
		return
	}
	challenge, err := s.shadow.StartStepUp(r.Context(), body.CallerID, body.ActorRoles, sessionID)
	if err != nil {
		log.Printf("session-broker: Shadow step-up failed for session %q: %v", sessionID, err)
		writeShadowError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(shadowStepUpResponse{Challenge: challenge.Challenge, ExpiresIn: challenge.ExpiresIn, Factors: challenge.Factors, WebAuthn: challenge.WebAuthn})
}

func (s *HTTPServer) handleShadowAttachTicket(w http.ResponseWriter, r *http.Request, sessionID string) {
	w.Header().Set("Cache-Control", "no-store")
	if s.shadow == nil {
		http.Error(w, "Shadow observation unavailable", http.StatusServiceUnavailable)
		return
	}
	var body shadowStepUpBody
	dec := json.NewDecoder(io.LimitReader(r.Body, 8<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil || body.CallerID == "" {
		http.Error(w, "invalid Shadow attachment request", http.StatusBadRequest)
		return
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		http.Error(w, "invalid Shadow attachment request", http.StatusBadRequest)
		return
	}
	capability, err := s.shadow.StartObservation(r.Context(), body.CallerID, body.ActorRoles, sessionID)
	if err != nil {
		log.Printf("session-broker: Shadow attach ticket could not be issued: %v", err)
		writeShadowError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(shadowAttachTicketResponse{ProxyTicket: capability.ProxyTicket, ProxyEndpoint: capability.ProxyEndpoint, RequestID: capability.RequestID, ExpiresAt: capability.ExpiresAt.UTC()})
}

func (s *HTTPServer) handleShadowRequest(w http.ResponseWriter, r *http.Request, sessionID string) {
	if s.shadow == nil {
		http.Error(w, "Shadow observation unavailable", http.StatusServiceUnavailable)
		return
	}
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
	if body.CallerID == "" {
		http.Error(w, "invalid Shadow request body", http.StatusBadRequest)
		return
	}
	request, err := s.shadow.Request(r.Context(), application.ShadowRequestInput{ActorID: body.CallerID, ActorRoles: body.ActorRoles,
		SessionID: sessionID, Justification: body.Justification, TicketReference: body.TicketReference,
		DurationMinutes: body.DurationMinutes, MFAProof: body.MFAProof})
	if err != nil {
		// Keep the public error generic, but retain the dependency/domain cause for
		// process-level recovery diagnostics (MFA, Audit, PostgreSQL or policy).
		log.Printf("session-broker: Shadow request failed for session %q: %v", sessionID, err)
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
	var body shadowDecisionBody
	dec := json.NewDecoder(io.LimitReader(r.Body, 4<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil || (body.Decision != domain.ShadowDecisionApprove && body.Decision != domain.ShadowDecisionReject) {
		http.Error(w, "invalid Shadow decision body", http.StatusBadRequest)
		return
	}
	if body.CallerID == "" {
		http.Error(w, "invalid Shadow decision body", http.StatusBadRequest)
		return
	}
	changed, err := s.shadow.Decide(r.Context(), body.CallerID, sessionID, requestID, body.Decision)
	if err != nil {
		log.Printf("session-broker: Shadow decision failed for session %q (request %q): %v", sessionID, requestID, err)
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
	case errors.Is(err, domain.ErrSecondFactorRefused):
		http.Error(w, "the second factor was refused", http.StatusForbidden)
	case errors.Is(err, domain.ErrSecondFactorRequired):
		http.Error(w, "an eligible second factor is required", http.StatusForbidden)
	case errors.Is(err, domain.ErrForbidden):
		http.Error(w, "forbidden", http.StatusForbidden)
	case errors.Is(err, domain.ErrShadowDisabled):
		http.Error(w, "Shadow observation is disabled", http.StatusForbidden)
	case errors.Is(err, domain.ErrUnsupportedProtocol), errors.Is(err, domain.ErrInvalidShadowRequest):
		http.Error(w, "invalid Shadow request", http.StatusBadRequest)
	case errors.Is(err, domain.ErrConflict), errors.Is(err, domain.ErrShadowConflict), errors.Is(err, domain.ErrInvalidShadowBudget):
		http.Error(w, "Shadow request state conflict", http.StatusConflict)
	default:
		http.Error(w, "Shadow operation unavailable", http.StatusServiceUnavailable)
	}
}

type shadowEndedBody struct {
	SessionID  string `json:"session_id"`
	RequestID  string `json:"request_id"`
	ReasonCode string `json:"reason_code"`
}

// handleShadowEnded is reachable only from the RDP/VNC Proxy's mTLS identity.
// The proxy confirms closure, never a duration or user-supplied actor.
func (s *HTTPServer) handleShadowEnded(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.shadow == nil {
		http.Error(w, "Shadow closure reporting unavailable", http.StatusServiceUnavailable)
		return
	}
	var body shadowEndedBody
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil || body.SessionID == "" || body.RequestID == "" || (body.ReasonCode != "observer_closed" && body.ReasonCode != "lease_expired") {
		http.Error(w, "invalid Shadow closure report", http.StatusBadRequest)
		return
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		http.Error(w, "invalid Shadow closure report", http.StatusBadRequest)
		return
	}
	result, changed, err := s.shadow.ReportEnded(r.Context(), body.SessionID, body.RequestID, body.ReasonCode)
	if err != nil {
		log.Printf("session-broker: Shadow closure report failed for session %q (request %q): %v", body.SessionID, body.RequestID, err)
		writeShadowError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"changed": changed, "consumedSeconds": result.ConsumedSeconds, "overrunSeconds": result.OverrunSeconds})
}

type shadowNotificationAckBody struct {
	CallerID string `json:"callerId"`
}

type shadowEndBody struct {
	CallerID   string   `json:"callerId"`
	ActorRoles []string `json:"actorRoles"`
}

func (s *HTTPServer) handleShadowNotificationAck(w http.ResponseWriter, r *http.Request, sessionID, requestID string) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.shadow == nil {
		http.Error(w, "Shadow notification acknowledgement unavailable", http.StatusServiceUnavailable)
		return
	}
	var body shadowNotificationAckBody
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil || body.CallerID == "" {
		http.Error(w, "invalid Shadow notification acknowledgement", http.StatusBadRequest)
		return
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		http.Error(w, "invalid Shadow notification acknowledgement", http.StatusBadRequest)
		return
	}
	changed, err := s.shadow.AcknowledgeNotification(r.Context(), body.CallerID, sessionID, requestID)
	if err != nil {
		log.Printf("session-broker: Shadow notification acknowledgement failed for session %q (request %q): %v", sessionID, requestID, err)
		writeShadowError(w, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]bool{"changed": changed})
}

func (s *HTTPServer) handleShadowEnd(w http.ResponseWriter, r *http.Request, sessionID, requestID string) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.shadow == nil {
		http.Error(w, "Shadow closure unavailable", http.StatusServiceUnavailable)
		return
	}
	var body shadowEndBody
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil || body.CallerID == "" {
		http.Error(w, "invalid Shadow closure request", http.StatusBadRequest)
		return
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		http.Error(w, "invalid Shadow closure request", http.StatusBadRequest)
		return
	}
	changed, err := s.shadow.EndByActor(r.Context(), body.CallerID, body.ActorRoles, sessionID, requestID)
	if err != nil {
		// Keep the public response deliberately generic, but retain the dependency failure
		// in Broker logs so a 503 can be attributed to Proxy, PostgreSQL, or Audit.
		log.Printf("session-broker: Shadow end failed (session=%s request=%s): %v", sessionID, requestID, err)
		writeShadowError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]bool{"changed": changed})
}

func (s *HTTPServer) handleShadowAvailability(w http.ResponseWriter, r *http.Request, sessionID string) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.shadow == nil {
		http.Error(w, "Shadow availability unavailable", http.StatusServiceUnavailable)
		return
	}
	actorID := r.URL.Query().Get("callerId")
	var roles []string
	if raw := r.URL.Query().Get("actorRoles"); raw != "" {
		roles = strings.Split(raw, ",")
	}
	available, err := s.shadow.Availability(r.Context(), actorID, roles, sessionID)
	if err != nil {
		log.Printf("session-broker: Shadow availability check failed for session %q: %v", sessionID, err)
		writeShadowError(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]bool{"available": available})
}
