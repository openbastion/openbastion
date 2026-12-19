package interfaces_test

import (
	"net/http"
	neturl "net/url"
	"testing"
)

func TestSessionShadowStepUp_GatewayInjectsVerifiedIdentity(t *testing.T) {
	gw, broker := sessionGateway(t)
	rec := do(gw, http.MethodPost, "/sessions/s-1/shadow-step-up", "", true)
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("step-up: %d %q %s", rec.Code, rec.Header().Get("Cache-Control"), rec.Body.String())
	}
	got := broker.requests()
	if len(got) != 1 || got[0].path != "/sessions/s-1/shadow-step-up" || got[0].body["callerId"] != "u-alice" {
		t.Fatalf("Broker requests: %+v", got)
	}
	roles, _ := got[0].body["actorRoles"].([]any)
	if len(roles) != 2 || roles[0] != "sre" || roles[1] != "breakglass-requester" {
		t.Fatalf("roles: %#v", roles)
	}
}

func TestSessionShadowRequest_GatewayForwardsOnlyApprovedFields(t *testing.T) {
	gw, broker := sessionGateway(t)
	body := `{"justification":"Investigate INC-42","ticketReference":"INC-42","durationMinutes":30,"mfaProof":{"challenge":"opaque","factor":"totp","totp_code":"123456"}}`
	rec := do(gw, http.MethodPost, "/sessions/s-1/shadow-requests", body, true)
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("request: %d %q %s", rec.Code, rec.Header().Get("Cache-Control"), rec.Body.String())
	}
	got := broker.requests()
	if len(got) != 1 || got[0].path != "/sessions/s-1/shadow-requests" {
		t.Fatalf("Broker requests: %+v", got)
	}
	b := got[0].body
	if b["callerId"] != "u-alice" || b["justification"] != "Investigate INC-42" || b["ticketReference"] != "INC-42" || b["durationMinutes"] != float64(30) {
		t.Fatalf("unexpected Broker body: %#v", b)
	}
	proof, ok := b["mfaProof"].(map[string]any)
	if !ok || proof["challenge"] != "opaque" || proof["totp_code"] != "123456" {
		t.Fatalf("MFA proof not preserved: %#v", b["mfaProof"])
	}
}

func TestSessionShadowCurrent_GatewayInjectsVerifiedIdentityAndDiscardsClientQuery(t *testing.T) {
	gw, broker := sessionGateway(t)
	rec := do(gw, http.MethodGet, "/sessions/s-1/shadow-requests?callerId=u-victim&actorRoles=platform-admin", "", true)
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("current request: %d %q %s", rec.Code, rec.Header().Get("Cache-Control"), rec.Body.String())
	}
	got := broker.requests()
	if len(got) != 1 || got[0].path != "/sessions/s-1/shadow-requests" || got[0].query == "" {
		t.Fatalf("Broker requests: %+v", got)
	}
	values, err := neturl.ParseQuery(got[0].query)
	if err != nil || values.Get("callerId") != "u-alice" || values.Get("actorRoles") != "sre,breakglass-requester" {
		t.Fatalf("Gateway forwarded client identity instead of verified identity: %q %v", got[0].query, err)
	}
}

func TestSessionShadowDecision_GatewayInjectsVerifiedIdentity(t *testing.T) {
	gw, broker := sessionGateway(t)
	path := "/sessions/s-1/shadow-requests/shd_0123456789abcdef0123456789abcdef/decision"
	rec := do(gw, http.MethodPost, path, `{"decision":"approve"}`, true)
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("decision: %d %q %s", rec.Code, rec.Header().Get("Cache-Control"), rec.Body.String())
	}
	got := broker.requests()
	if len(got) != 1 || got[0].path != path || got[0].body["callerId"] != "u-alice" || got[0].body["decision"] != "approve" {
		t.Fatalf("Broker requests: %+v", got)
	}
}

func TestSessionShadow_GatewayRejectsForgedIdentityAndRequiresAuthentication(t *testing.T) {
	gw, broker := sessionGateway(t)
	forged := `{"callerId":"u-victim","justification":"Investigate INC-42","ticketReference":"INC-42","durationMinutes":30,"mfaProof":{"challenge":"c","factor":"totp","totp_code":"123456"}}`
	if rec := do(gw, http.MethodPost, "/sessions/s-1/shadow-requests", forged, true); rec.Code != http.StatusBadRequest {
		t.Fatalf("forged identity accepted: %d", rec.Code)
	}
	if rec := do(gw, http.MethodPost, "/sessions/s-1/shadow-step-up", "", false); rec.Code != http.StatusUnauthorized {
		t.Fatalf("missing bearer accepted: %d", rec.Code)
	}
	if got := broker.requests(); len(got) != 0 {
		t.Fatalf("invalid request reached Broker: %+v", got)
	}
}

func TestSessionShadowStepUp_UsesSharedSessionActionBudget(t *testing.T) {
	gw, broker, _ := actionGateway(t, 1, 6, 100)
	first := doAs(gw, "tok-alice", http.MethodPost, "/sessions/s-1/shadow-step-up", "")
	second := doAs(gw, "tok-alice", http.MethodPost, "/sessions/s-1/shadow-step-up", "")
	if first.Code != http.StatusOK || second.Code != http.StatusTooManyRequests {
		t.Fatalf("statuses: %d, %d", first.Code, second.Code)
	}
	if got := broker.reached(http.MethodPost, "/shadow-step-up"); got != 1 {
		t.Fatalf("%d attempts reached Broker; refused action must not", got)
	}
}

func TestSessionShadowEnd_GatewayInjectsVerifiedIdentityAndRejectsClientBody(t *testing.T) {
	gw, broker := sessionGateway(t)
	path := "/sessions/s-1/shadow-requests/shd_0123456789abcdef0123456789abcdef/end"
	rec := do(gw, http.MethodPost, path, "", true)
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("end: %d %q %s", rec.Code, rec.Header().Get("Cache-Control"), rec.Body.String())
	}
	got := broker.requests()
	if len(got) != 1 || got[0].path != path || got[0].body["callerId"] != "u-alice" {
		t.Fatalf("Broker requests: %+v", got)
	}
	if bad := do(gw, http.MethodPost, path, `{"callerId":"forged"}`, true); bad.Code != http.StatusBadRequest {
		t.Fatalf("client body accepted: %d", bad.Code)
	}
}

func TestSessionShadowAvailability_GatewayInjectsVerifiedIdentity(t *testing.T) {
	gw, broker := sessionGateway(t)
	rec := do(gw, http.MethodGet, "/sessions/s-1/shadow-availability?callerId=forged&actorRoles=admin", "", true)
	if rec.Code != http.StatusOK {
		t.Fatalf("availability: %d %s", rec.Code, rec.Body.String())
	}
	got := broker.requests()
	if len(got) != 1 || got[0].path != "/sessions/s-1/shadow-availability" {
		t.Fatalf("Broker requests: %+v", got)
	}
	q, err := neturl.ParseQuery(got[0].query)
	if err != nil || q.Get("callerId") != "u-alice" || q.Get("actorRoles") != "sre,breakglass-requester" {
		t.Fatalf("Gateway forwarded unverified identity: %q %v", got[0].query, err)
	}
}
