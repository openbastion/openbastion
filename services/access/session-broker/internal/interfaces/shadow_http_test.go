package interfaces_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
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
	actorID                          string
	roles                            []string
	sessionID                        string
	request                          application.ShadowRequestInput
	decision                         string
	requestID                        string
	reportedSession                  string
	reportedRequest                  string
	reportedReason                   string
	ackActor                         string
	ackSession                       string
	ackRequest                       string
	endActor, endSession, endRequest string
	availabilityActor                string
	availabilityRoles                []string
	availabilitySession              string
	// failWith, when set, is what Decide, ReportEnded and AcknowledgeNotification return.
	failWith error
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
func (s *shadowHTTPStub) StartObservation(_ context.Context, actorID string, actorRoles []string, sessionID string) (application.ShadowAttachCapability, error) {
	s.actorID = actorID
	s.roles = append([]string(nil), actorRoles...)
	s.sessionID = sessionID
	return application.ShadowAttachCapability{ProxyTicket: "proxy-only-capability", ExpiresAt: time.Date(2026, 12, 15, 12, 0, 30, 0, time.UTC)}, nil
}
func (s *shadowHTTPStub) Current(_ context.Context, actorID, sessionID string) (*domain.ShadowRequest, error) {
	s.actorID, s.sessionID = actorID, sessionID
	return nil, nil
}
func (s *shadowHTTPStub) Decide(_ context.Context, actorID, sessionID, requestID, decision string) (bool, error) {
	s.actorID, s.sessionID, s.requestID, s.decision = actorID, sessionID, requestID, decision
	if s.failWith != nil {
		return false, s.failWith
	}
	return true, nil
}

func TestShadowHTTP_RoutesBindCallerAndSessionToBroker(t *testing.T) {
	stub := &shadowHTTPStub{}
	h := interfaces.NewHTTPServer(nil).WithShadowService(stub).Routes()
	step := httptest.NewRecorder()
	h.ServeHTTP(step, httptest.NewRequest(http.MethodPost, "/sessions/sess-1/shadow-step-up", strings.NewReader(`{"callerId":"observer","actorRoles":["auditor","operator"]}`)))
	if step.Code != http.StatusOK || stub.actorID != "observer" || stub.sessionID != "sess-1" || len(stub.roles) != 2 {
		t.Fatalf("step-up status=%d caller=%q session=%q roles=%v body=%s", step.Code, stub.actorID, stub.sessionID, stub.roles, step.Body.String())
	}

	body := `{"justification":"Investigate incident INC-42","ticketReference":"INC-42","durationMinutes":30,"mfaProof":{"challenge":"challenge","factor":"totp","totp_code":"123456"}}`
	created := httptest.NewRecorder()
	h.ServeHTTP(created, httptest.NewRequest(http.MethodPost, "/sessions/sess-1/shadow-requests", strings.NewReader(strings.Replace(body, "{", `{"callerId":"observer","actorRoles":["auditor","operator"],`, 1))))
	if created.Code != http.StatusCreated || stub.request.SessionID != "sess-1" || stub.request.ActorID != "observer" || stub.request.ActorRoles[0] != "auditor" || stub.request.Justification != "Investigate incident INC-42" {
		t.Fatalf("create status=%d request=%+v body=%s", created.Code, stub.request, created.Body.String())
	}
	var response map[string]any
	if err := json.Unmarshal(created.Body.Bytes(), &response); err != nil || response["id"] != "shd_0123456789abcdef0123456789abcdef" {
		t.Fatalf("unexpected response: %v %v", response, err)
	}

	attach := httptest.NewRecorder()
	h.ServeHTTP(attach, httptest.NewRequest(http.MethodPost, "/sessions/sess-1/shadow-attach-ticket", strings.NewReader(`{"callerId":"observer","actorRoles":["auditor"]}`)))
	if attach.Code != http.StatusOK || attach.Header().Get("Cache-Control") != "no-store" || !strings.Contains(attach.Body.String(), "proxy_ticket") || stub.actorID != "observer" || stub.roles[0] != "auditor" {
		t.Fatalf("attach ticket: status=%d actor=%q roles=%v body=%s", attach.Code, stub.actorID, stub.roles, attach.Body.String())
	}

	current := httptest.NewRecorder()
	h.ServeHTTP(current, httptest.NewRequest(http.MethodGet, "/sessions/sess-1/shadow-requests?callerId=observer", nil))
	if current.Code != http.StatusOK || current.Header().Get("Cache-Control") != "no-store" || stub.actorID != "observer" || stub.sessionID != "sess-1" {
		t.Fatalf("current request status=%d caller=%q session=%q body=%s", current.Code, stub.actorID, stub.sessionID, current.Body.String())
	}

	decision := httptest.NewRecorder()
	h.ServeHTTP(decision, httptest.NewRequest(http.MethodPost, "/sessions/sess-1/shadow-requests/shd_0123456789abcdef0123456789abcdef/decision", strings.NewReader(`{"callerId":"observer","decision":"approve"}`)))
	if decision.Code != http.StatusOK || stub.requestID != "shd_0123456789abcdef0123456789abcdef" || stub.decision != domain.ShadowDecisionApprove || stub.actorID != "observer" {
		t.Fatalf("decision status=%d stub=%+v body=%s", decision.Code, stub, decision.Body.String())
	}
}

func TestShadowHTTP_RejectsUnknownRequestFieldsAndUnavailableService(t *testing.T) {
	h := interfaces.NewHTTPServer(nil).WithShadowService(&shadowHTTPStub{}).Routes()
	bad := httptest.NewRecorder()
	h.ServeHTTP(bad, httptest.NewRequest(http.MethodPost, "/sessions/sess/shadow-requests", strings.NewReader(`{"callerId":"observer","justification":"ok","unknown":true}`)))
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("unknown field accepted: %d %s", bad.Code, bad.Body.String())
	}
	unavailable := interfaces.NewHTTPServer(nil).Routes()
	w := httptest.NewRecorder()
	unavailable.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/sessions/sess/shadow-step-up", strings.NewReader(`{"callerId":"observer"}`)))
	if w.Code != http.StatusServiceUnavailable {
		t.Fatalf("unwired Shadow service returned %d", w.Code)
	}
}

func (s *shadowHTTPStub) ReportEnded(_ context.Context, sessionID, requestID, reason string) (domain.ShadowEndResult, bool, error) {
	s.reportedSession = sessionID
	s.reportedRequest = requestID
	s.reportedReason = reason
	if s.failWith != nil {
		return domain.ShadowEndResult{}, false, s.failWith
	}
	return domain.ShadowEndResult{ConsumedSeconds: 42}, true, nil
}

func TestShadowHTTP_ProxyClosureReportHasNoDurationInput(t *testing.T) {
	stub := &shadowHTTPStub{}
	h := interfaces.NewHTTPServer(nil).WithShadowService(stub).Routes()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/internal/v1/shadow-ended", strings.NewReader(`{"session_id":"session-1","request_id":"shd-1","reason_code":"observer_closed"}`)))
	if w.Code != http.StatusOK || stub.reportedSession != "session-1" || stub.reportedRequest != "shd-1" || stub.reportedReason != "observer_closed" || !strings.Contains(w.Body.String(), `"consumedSeconds":42`) {
		t.Fatalf("closure report status=%d stub=%+v body=%s", w.Code, stub, w.Body.String())
	}
	leaseExpired := httptest.NewRecorder()
	h.ServeHTTP(leaseExpired, httptest.NewRequest(http.MethodPost, "/internal/v1/shadow-ended", strings.NewReader(`{"session_id":"session-1","request_id":"shd-1","reason_code":"lease_expired"}`)))
	if leaseExpired.Code != http.StatusOK || stub.reportedReason != "lease_expired" {
		t.Fatalf("lease-expiry report status=%d reason=%q body=%s", leaseExpired.Code, stub.reportedReason, leaseExpired.Body.String())
	}
	bad := httptest.NewRecorder()
	h.ServeHTTP(bad, httptest.NewRequest(http.MethodPost, "/internal/v1/shadow-ended", strings.NewReader(`{"session_id":"session-1","request_id":"shd-1","reason_code":"observer_closed","duration_seconds":999}`)))
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("duration field accepted: %d %s", bad.Code, bad.Body.String())
	}
}

func (s *shadowHTTPStub) AcknowledgeNotification(_ context.Context, actor, session, request string) (bool, error) {
	s.ackActor = actor
	s.ackSession = session
	s.ackRequest = request
	if s.failWith != nil {
		return false, s.failWith
	}
	return true, nil
}
func TestShadowHTTP_NotificationAcknowledgementBindsVerifiedRequesterAndRequest(t *testing.T) {
	stub := &shadowHTTPStub{}
	h := interfaces.NewHTTPServer(nil).WithShadowService(stub).Routes()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/sessions/session-1/shadow-requests/shd-1/notification-ack", strings.NewReader(`{"callerId":"requester"}`)))
	if w.Code != http.StatusOK || stub.ackActor != "requester" || stub.ackSession != "session-1" || stub.ackRequest != "shd-1" || !strings.Contains(w.Body.String(), `"changed":true`) {
		t.Fatalf("notification ack status=%d stub=%+v body=%s", w.Code, stub, w.Body.String())
	}
}

func (s *shadowHTTPStub) Availability(_ context.Context, actor string, roles []string, session string) (bool, error) {
	s.availabilityActor, s.availabilitySession = actor, session
	s.availabilityRoles = append([]string(nil), roles...)
	return true, nil
}

func TestShadowHTTP_AvailabilityBindsGatewayIdentityAndRoles(t *testing.T) {
	stub := &shadowHTTPStub{}
	h := interfaces.NewHTTPServer(nil).WithShadowService(stub).Routes()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/sessions/session-1/shadow-availability?callerId=observer&actorRoles=auditor,operator", nil))
	if w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "no-store" || !strings.Contains(w.Body.String(), `"available":true`) || stub.availabilityActor != "observer" || stub.availabilitySession != "session-1" || len(stub.availabilityRoles) != 2 {
		t.Fatalf("availability status=%d stub=%+v body=%s", w.Code, stub, w.Body.String())
	}
}

func (s *shadowHTTPStub) EndByActor(_ context.Context, actor string, roles []string, session, request string) (bool, error) {
	s.endActor, s.endSession, s.endRequest = actor, session, request
	_ = roles
	return true, nil
}

func TestShadowHTTP_EndBindsVerifiedActorSessionAndRequest(t *testing.T) {
	stub := &shadowHTTPStub{}
	h := interfaces.NewHTTPServer(nil).WithShadowService(stub).Routes()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/sessions/session-1/shadow-requests/shd-1/end", strings.NewReader(`{"callerId":"requester"}`)))
	if w.Code != http.StatusOK || stub.endActor != "requester" || stub.endSession != "session-1" || stub.endRequest != "shd-1" || !strings.Contains(w.Body.String(), `"changed":true`) {
		t.Fatalf("end status=%d stub=%+v body=%s", w.Code, stub, w.Body.String())
	}
	bad := httptest.NewRecorder()
	h.ServeHTTP(bad, httptest.NewRequest(http.MethodPost, "/sessions/session-1/shadow-requests/shd-1/end", strings.NewReader(`{"callerId":"requester","reason":"forged"}`)))
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("caller supplied reason accepted: %d", bad.Code)
	}
}

// A Shadow operation that fails in the Broker answers 503 without its cause, and the cause
// lands in the Broker's log: a 503 at approval once left no trace at all (PR #561).
func TestShadowHTTP_FailuresThatBecomeA503_AreInTheBrokerLog(t *testing.T) {
	var logged bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(previous) })

	cause := fmt.Errorf("%w: decided_at differs from its attested value", domain.ErrMetadataIntegrity)
	h := interfaces.NewHTTPServer(nil).WithShadowService(&shadowHTTPStub{failWith: cause}).Routes()
	for _, tc := range []struct{ name, path, body, inLog string }{
		{"decision", "/sessions/sess-decide/shadow-requests/shd-decide/decision", `{"callerId":"requester","decision":"approve"}`, "Shadow decision failed"},
		{"notification acknowledgement", "/sessions/sess-ack/shadow-requests/shd-ack/notification-ack", `{"callerId":"requester"}`, "Shadow notification acknowledgement failed"},
		{"closure report", "/internal/v1/shadow-ended", `{"session_id":"sess-ended","request_id":"shd-ended","reason_code":"observer_closed"}`, "Shadow closure report failed"},
	} {
		logged.Reset()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(tc.body)))
		if w.Code != http.StatusServiceUnavailable || strings.Contains(w.Body.String(), "attested") {
			t.Fatalf("%s: status=%d body=%q, want a 503 without its cause", tc.name, w.Code, w.Body.String())
		}
		line := logged.String()
		if !strings.Contains(line, tc.inLog) || !strings.Contains(line, "decided_at differs from its attested value") || !strings.Contains(line, "shd-") || !strings.Contains(line, "sess-") {
			t.Fatalf("%s: the cause, the session and the request belong in the Broker's log: %q", tc.name, line)
		}
	}
}
