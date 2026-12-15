package interfaces_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/application"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/interfaces"
)

type shadowHTTPStub struct {
	actorID   string
	roles     []string
	sessionID string
	request   application.ShadowRequestInput
	decision  string
	requestID string
}

func (s *shadowHTTPStub) StartStepUp(_ context.Context, actorID string, roles []string, sessionID string) (application.MFAActionStart, error) {
	s.actorID, s.roles, s.sessionID = actorID, roles, sessionID
	return application.MFAActionStart{Challenge: "challenge", ExpiresIn: 30, Factors: []string{"totp"}}, nil
}
func (s *shadowHTTPStub) Request(_ context.Context, in application.ShadowRequestInput) (*domain.ShadowRequest, error) {
	s.request = in
	return &domain.ShadowRequest{ID: "shd_0123456789abcdef0123456789abcdef", SessionID: in.SessionID, ObserverUserID: in.ActorID,
		RequesterUserID: "requester", AccountID: "account-1", Protocol: "rdp", Status: domain.ShadowPendingConsent,
		ConsentMode: domain.ShadowConsentExplicit, Justification: in.Justification, TicketReference: in.TicketReference,
		DurationMinutes: 30, RequestedAt: time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC), ExpiresAt: time.Date(2026, 12, 15, 13, 0, 0, 0, time.UTC)}, nil
}
func (s *shadowHTTPStub) Decide(_ context.Context, actorID, sessionID, requestID, decision string) (bool, error) {
	s.actorID, s.sessionID, s.requestID, s.decision = actorID, sessionID, requestID, decision
	return true, nil
}

func TestShadowHTTP_RoutesBindCallerAndSessionToBroker(t *testing.T) {
	stub := &shadowHTTPStub{}
	h := interfaces.NewHTTPServer(nil).WithShadowService(stub).Routes()
	q := "?callerId=observer&actorRoles=auditor,operator"
	step := httptest.NewRecorder()
	h.ServeHTTP(step, httptest.NewRequest(http.MethodPost, "/sessions/sess-1/shadow-step-up"+q, nil))
	if step.Code != http.StatusOK || stub.actorID != "observer" || stub.sessionID != "sess-1" || len(stub.roles) != 2 {
		t.Fatalf("step-up status=%d caller=%q session=%q roles=%v body=%s", step.Code, stub.actorID, stub.sessionID, stub.roles, step.Body.String())
	}

	body := `{"justification":"Investigate incident INC-42","ticketReference":"INC-42","durationMinutes":30,"mfaProof":{"challenge":"challenge","factor":"totp","totp_code":"123456"}}`
	created := httptest.NewRecorder()
	h.ServeHTTP(created, httptest.NewRequest(http.MethodPost, "/sessions/sess-1/shadow-requests"+q, strings.NewReader(body)))
	if created.Code != http.StatusCreated || stub.request.SessionID != "sess-1" || stub.request.ActorID != "observer" || stub.request.ActorRoles[0] != "auditor" || stub.request.Justification != "Investigate incident INC-42" {
		t.Fatalf("create status=%d request=%+v body=%s", created.Code, stub.request, created.Body.String())
	}
	var response map[string]any
	if err := json.Unmarshal(created.Body.Bytes(), &response); err != nil || response["id"] != "shd_0123456789abcdef0123456789abcdef" {
		t.Fatalf("unexpected response: %v %v", response, err)
	}

	decision := httptest.NewRecorder()
	h.ServeHTTP(decision, httptest.NewRequest(http.MethodPost, "/sessions/sess-1/shadow-requests/shd_0123456789abcdef0123456789abcdef/decision"+q, strings.NewReader(`{"decision":"approve"}`)))
	if decision.Code != http.StatusOK || stub.requestID != "shd_0123456789abcdef0123456789abcdef" || stub.decision != domain.ShadowDecisionApprove || stub.actorID != "observer" {
		t.Fatalf("decision status=%d stub=%+v body=%s", decision.Code, stub, decision.Body.String())
	}
}

func TestShadowHTTP_RejectsUnknownRequestFieldsAndUnavailableService(t *testing.T) {
	h := interfaces.NewHTTPServer(nil).WithShadowService(&shadowHTTPStub{}).Routes()
	bad := httptest.NewRecorder()
	h.ServeHTTP(bad, httptest.NewRequest(http.MethodPost, "/sessions/sess/shadow-requests?callerId=observer", strings.NewReader(`{"justification":"ok","unknown":true}`)))
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("unknown field accepted: %d %s", bad.Code, bad.Body.String())
	}
	unavailable := interfaces.NewHTTPServer(nil).Routes()
	w := httptest.NewRecorder()
	unavailable.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/sessions/sess/shadow-step-up?callerId=observer", nil))
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("unwired Shadow service returned %d", w.Code)
	}
}
