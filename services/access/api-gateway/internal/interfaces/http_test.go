package interfaces_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/api-gateway/internal/application"
	"github.com/openbastion/openbastion/services/access/api-gateway/internal/infrastructure"
	"github.com/openbastion/openbastion/services/access/api-gateway/internal/interfaces"
)

// newFakeTokenVerifierServer stands in for a real Authentication Service —
// used to control exactly what identity the Gateway resolves for a given
// token, independent of whatever a malicious client might claim in its
// own request body.
func newFakeTokenVerifierServer(t *testing.T, validToken, userID, username string, roles []string) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/auth/v1/verify", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Token string `json:"token"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if req.Token != validToken {
			http.Error(w, "invalid token", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"userId": userID, "username": username, "roles": roles,
		})
	})
	mux.HandleFunc("/auth/v1/login", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"accessToken": validToken, "expiresIn": 3600})
	})
	return httptest.NewServer(mux)
}

// capturingSessionBroker records the exact JSON body it received for
// POST /sessions, so tests can assert on what the Gateway actually
// forwarded — the whole point being to prove the client's own claims
// about requestedBy/actorRoles never survive.
type capturingSessionBroker struct {
	srv          *httptest.Server
	lastBody     map[string]any
	responseCode int
}

func newCapturingSessionBroker(t *testing.T) *capturingSessionBroker {
	t.Helper()
	c := &capturingSessionBroker{responseCode: http.StatusCreated}
	mux := http.NewServeMux()
	mux.HandleFunc("/sessions", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		c.lastBody = body
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(c.responseCode)
		_ = json.NewEncoder(w).Encode(map[string]any{"id": "session-fake", "status": "active"})
	})
	mux.HandleFunc("/sessions/session-fake/connect", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"proxyEndpoint": "127.0.0.1:2222", "proxyControlEndpoint": "ssh-proxy.internal:8085", "ticket": "tix-fake", "protocol": "ssh", "expiresAt": time.Now().Add(time.Minute)})
	})
	c.srv = httptest.NewServer(mux)
	return c
}

// capturingVault records what the Gateway forwards to Password Vault's
// internal endpoints, and what path/query GET, DELETE, and list requests
// carry.
type capturingVault struct {
	srv             *httptest.Server
	lastOnboard     map[string]any
	lastRotate      map[string]any
	lastGetPath     string
	lastListQuery   url.Values
	lastDeletePath  string
	lastDeleteQuery url.Values
	lastPinPath     string
	lastPin         map[string]any
	pinCalls        int
}

func newCapturingVault(t *testing.T) *capturingVault {
	t.Helper()
	c := &capturingVault{}
	mux := http.NewServeMux()
	mux.HandleFunc("/vault/v1/onboard-account", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		c.lastOnboard = body
		w.WriteHeader(http.StatusCreated)
	})
	mux.HandleFunc("/vault/v1/rotate", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		c.lastRotate = body
		w.WriteHeader(http.StatusAccepted)
	})
	mux.HandleFunc("/vault/v1/accounts", func(w http.ResponseWriter, r *http.Request) {
		c.lastListQuery = r.URL.Query()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"items": []map[string]any{{"id": "acc1", "name": "fake-account", "username": "root", "targetHost": "10.0.0.9:22"}},
			"page":  1, "pageSize": 20, "totalItems": 1,
		})
	})
	mux.HandleFunc("/vault/v1/accounts/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPut || r.Method == http.MethodPost {
			c.pinCalls++
			c.lastPinPath = r.URL.Path
			_ = json.NewDecoder(r.Body).Decode(&c.lastPin)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"hostKeyFingerprint": "SHA256:fake"})
			return
		}
		if r.Method == http.MethodDelete {
			c.lastDeletePath = r.URL.Path
			c.lastDeleteQuery = r.URL.Query()
			w.WriteHeader(http.StatusNoContent)
			return
		}
		c.lastGetPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"id": "acc1", "name": "fake-account", "username": "root", "targetHost": "10.0.0.9:22"})
	})
	c.srv = httptest.NewServer(mux)
	return c
}

// capturingAuthorization records what the Gateway forwards to
// Authorization's policy-creation endpoint.
type capturingAuthorization struct {
	srv      *httptest.Server
	lastBody map[string]any
}

func newCapturingAuthorization(t *testing.T) *capturingAuthorization {
	t.Helper()
	c := &capturingAuthorization{}
	mux := http.NewServeMux()
	mux.HandleFunc("/authz/v1/policies", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		c.lastBody = body
		w.WriteHeader(http.StatusCreated)
	})
	c.srv = httptest.NewServer(mux)
	return c
}

func newTestGateway(t *testing.T, authURL, brokerURL string, extra ...string) *interfaces.GatewayServer {
	t.Helper()
	vaultURL, authorizationURL, commandRecorderURL := "", "", ""
	if len(extra) > 0 {
		vaultURL = extra[0]
	}
	if len(extra) > 1 {
		authorizationURL = extra[1]
	}
	if len(extra) > 2 {
		commandRecorderURL = extra[2]
	}
	authClient := &infrastructure.AuthenticationHTTPClient{BaseURL: authURL}
	requestLimiter := application.NewRateLimiter(1000, time.Minute)
	loginLimiter := application.NewRateLimiter(1000, time.Minute)
	return interfaces.NewGatewayServer(authClient, requestLimiter, loginLimiter, authURL, brokerURL, vaultURL, authorizationURL, commandRecorderURL)
}

func TestHandleSessionsCollection_InjectsVerifiedIdentityOverridingClientClaims(t *testing.T) {
	const validToken = "tok-real-user"
	authSrv := newFakeTokenVerifierServer(t, validToken, "user_real", "realuser", []string{"dba"})
	defer authSrv.Close()
	broker := newCapturingSessionBroker(t)
	defer broker.srv.Close()

	gw := newTestGateway(t, authSrv.URL, broker.srv.URL)

	// The client claims to be someone else entirely, with admin rights.
	maliciousBody, _ := json.Marshal(map[string]any{
		"requestedBy":     "attacker-controlled-user-id",
		"actorRoles":      []string{"admin", "super-root"},
		"targetAccountId": "acc1",
		"protocol":        "ssh",
		"justification":   "totally legitimate",
		"durationMinutes": 60,
	})
	req := httptest.NewRequest(http.MethodPost, "/sessions", bytes.NewReader(maliciousBody))
	req.Header.Set("Authorization", "Bearer "+validToken)
	rec := httptest.NewRecorder()

	gw.Routes().ServeHTTP(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	if broker.lastBody == nil {
		t.Fatal("Session Broker never received a request")
	}
	if broker.lastBody["requestedBy"] != "user_real" {
		t.Fatalf("expected requestedBy to be overridden to the verified identity 'user_real', got %v", broker.lastBody["requestedBy"])
	}
	roles, _ := broker.lastBody["actorRoles"].([]any)
	if len(roles) != 1 || roles[0] != "dba" {
		t.Fatalf("expected actorRoles to be overridden to the verified ['dba'], got %v — client-claimed admin role leaked through", roles)
	}
}

// A field the service behind reads as the verified one is removed whatever its spelling: decoded as the
// Broker decodes it, the body holds the token's identity and nothing of the client's claim.
func TestHandleSessionsCollection_NoSpellingOfAClaimedIdentityIsForwarded(t *testing.T) {
	const validToken = "tok-real-user"
	authSrv := newFakeTokenVerifierServer(t, validToken, "user_real", "realuser", []string{"dba"})
	defer authSrv.Close()
	for _, claim := range []string{
		`"requestedby":"victim","actorroles":["platform-admin"]`,
		`"REQUESTEDBY":"victim","ACTORROLES":["platform-admin"]`,
		`"reque\u017ftedBy":"victim","actorRole\u017f":["platform-admin"]`,
		`"requested_by":"victim","actor-roles":["platform-admin"]`,
	} {
		broker := newCapturingSessionBroker(t)
		gw := newTestGateway(t, authSrv.URL, broker.srv.URL)
		req := httptest.NewRequest(http.MethodPost, "/sessions", strings.NewReader(`{"targetAccountId":"acc1",`+claim+`}`))
		req.Header.Set("Authorization", "Bearer "+validToken)
		rec := httptest.NewRecorder()
		gw.Routes().ServeHTTP(rec, req)
		if rec.Code != http.StatusCreated || len(broker.lastBody) != 3 || broker.lastBody["requestedBy"] != "user_real" || broker.lastBody["targetAccountId"] != "acc1" {
			t.Errorf("%s: %d, the Broker was sent %v", claim, rec.Code, broker.lastBody)
		}
		broker.srv.Close()
	}
}

func TestHandleSessionsCollection_ABodyThatIsNoObjectIsRefused(t *testing.T) {
	authSrv := newFakeTokenVerifierServer(t, "tok", "user_real", "realuser", nil)
	defer authSrv.Close()
	broker := newCapturingSessionBroker(t)
	defer broker.srv.Close()
	gw := newTestGateway(t, authSrv.URL, broker.srv.URL)
	for _, body := range []string{"null", "[]", `"x"`, ""} {
		req := httptest.NewRequest(http.MethodPost, "/sessions", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer tok")
		rec := httptest.NewRecorder()
		gw.Routes().ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest || broker.lastBody != nil {
			t.Errorf("%q: %d, the Broker was sent %v", body, rec.Code, broker.lastBody)
		}
	}
}

func TestRequireAuth_RejectsMissingBearerToken(t *testing.T) {
	authSrv := newFakeTokenVerifierServer(t, "irrelevant", "u1", "u1", nil)
	defer authSrv.Close()
	broker := newCapturingSessionBroker(t)
	defer broker.srv.Close()
	gw := newTestGateway(t, authSrv.URL, broker.srv.URL)

	req := httptest.NewRequest(http.MethodPost, "/sessions", bytes.NewReader([]byte(`{}`)))
	rec := httptest.NewRecorder()
	gw.Routes().ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without a bearer token, got %d", rec.Code)
	}
	if broker.lastBody != nil {
		t.Fatal("Session Broker should never have been called without a valid token")
	}
}

func TestRequireAuth_RejectsInvalidToken(t *testing.T) {
	authSrv := newFakeTokenVerifierServer(t, "the-real-token", "u1", "u1", nil)
	defer authSrv.Close()
	broker := newCapturingSessionBroker(t)
	defer broker.srv.Close()
	gw := newTestGateway(t, authSrv.URL, broker.srv.URL)

	req := httptest.NewRequest(http.MethodPost, "/sessions", bytes.NewReader([]byte(`{}`)))
	req.Header.Set("Authorization", "Bearer some-forged-token")
	rec := httptest.NewRecorder()
	gw.Routes().ServeHTTP(rec, req)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 for an invalid token, got %d", rec.Code)
	}
}

func TestHandleLogin_ForwardsToAuthenticationWithoutRequiringAuth(t *testing.T) {
	authSrv := newFakeTokenVerifierServer(t, "issued-token", "u1", "u1", nil)
	defer authSrv.Close()
	broker := newCapturingSessionBroker(t)
	defer broker.srv.Close()
	gw := newTestGateway(t, authSrv.URL, broker.srv.URL)

	req := httptest.NewRequest(http.MethodPost, "/auth/login", bytes.NewReader([]byte(`{"username":"u1","password":"pw"}`)))
	rec := httptest.NewRecorder()
	gw.Routes().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var out struct {
		AccessToken string `json:"accessToken"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if out.AccessToken != "issued-token" {
		t.Fatalf("expected the token issued by Authentication to be relayed, got %q", out.AccessToken)
	}
}

func TestHandleLogin_RateLimited(t *testing.T) {
	authSrv := newFakeTokenVerifierServer(t, "tok", "u1", "u1", nil)
	defer authSrv.Close()
	broker := newCapturingSessionBroker(t)
	defer broker.srv.Close()

	authClient := &infrastructure.AuthenticationHTTPClient{BaseURL: authSrv.URL}
	requestLimiter := application.NewRateLimiter(1000, time.Minute)
	loginLimiter := application.NewRateLimiter(2, time.Minute) // deliberately tiny for this test
	gw := interfaces.NewGatewayServer(authClient, requestLimiter, loginLimiter, authSrv.URL, broker.srv.URL, "", "", "")

	body := []byte(`{"username":"u1","password":"pw"}`)
	for i := 0; i < 2; i++ {
		req := httptest.NewRequest(http.MethodPost, "/auth/login", bytes.NewReader(body))
		rec := httptest.NewRecorder()
		gw.Routes().ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("request %d: expected 200 within the limit, got %d", i+1, rec.Code)
		}
	}

	req := httptest.NewRequest(http.MethodPost, "/auth/login", bytes.NewReader(body))
	rec := httptest.NewRecorder()
	gw.Routes().ServeHTTP(rec, req)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("expected the 3rd login attempt to be rate limited (429), got %d", rec.Code)
	}
}

func TestHandleSessionItem_PassthroughForwardsToSessionBroker(t *testing.T) {
	const validToken = "tok-real-user"
	authSrv := newFakeTokenVerifierServer(t, validToken, "user_real", "realuser", []string{"dba"})
	defer authSrv.Close()
	broker := newCapturingSessionBroker(t)
	defer broker.srv.Close()
	gw := newTestGateway(t, authSrv.URL, broker.srv.URL)

	req := httptest.NewRequest(http.MethodPost, "/sessions/session-fake/connect", nil)
	req.Header.Set("Authorization", "Bearer "+validToken)
	rec := httptest.NewRecorder()
	gw.Routes().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Ticket string `json:"ticket"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if out.Ticket != "tix-fake" {
		t.Fatalf("expected the connection ticket to be relayed from Session Broker, got %q", out.Ticket)
	}
	if strings.Contains(rec.Body.String(), "proxyControlEndpoint") || strings.Contains(rec.Body.String(), "ssh-proxy.internal") {
		t.Fatalf("private proxy control endpoint leaked to the native client: %s", rec.Body.String())
	}
}

// -- admin surfaces: /vault/accounts/*, /policies --------------------------

func TestHandleVaultAccountsCollection_ForwardsOnboardingToVault(t *testing.T) {
	const validToken = "tok-admin"
	authSrv := newFakeTokenVerifierServer(t, validToken, "user_admin", "admin1", []string{"vault-admin"})
	defer authSrv.Close()
	broker := newCapturingSessionBroker(t)
	defer broker.srv.Close()
	vault := newCapturingVault(t)
	defer vault.srv.Close()
	gw := newTestGateway(t, authSrv.URL, broker.srv.URL, vault.srv.URL, "")

	body, _ := json.Marshal(map[string]any{
		"id": "acc1", "name": "prod-db-01-root", "username": "root",
		"targetHost": "10.0.4.12:22", "protocol": "ssh", "rotationPolicy": "manual",
		"initialSecret": []byte("s3cret"), "actorRoles": []string{"attacker-claimed-role"}, "actor_id": "somebody-else",
	})
	req := httptest.NewRequest(http.MethodPost, "/vault/accounts", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+validToken)
	rec := httptest.NewRecorder()
	gw.Routes().ServeHTTP(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	if vault.lastOnboard == nil || vault.lastOnboard["name"] != "prod-db-01-root" {
		t.Fatalf("expected the onboarding request to reach Vault, got %v", vault.lastOnboard)
	}
	roles, _ := vault.lastOnboard["actorRoles"].([]any)
	if len(roles) != 1 || roles[0] != "vault-admin" {
		t.Fatalf("expected actorRoles overridden to the verified ['vault-admin'], got %v", roles)
	}
	if vault.lastOnboard["actorId"] != "user_admin" || vault.lastOnboard["actor_id"] != nil {
		t.Fatalf("the audit would name %v %v", vault.lastOnboard["actorId"], vault.lastOnboard["actor_id"])
	}
}

func TestHandleVaultAccountItem_GetForwardsToVault(t *testing.T) {
	const validToken = "tok-admin"
	authSrv := newFakeTokenVerifierServer(t, validToken, "user_admin", "admin1", []string{"admin"})
	defer authSrv.Close()
	broker := newCapturingSessionBroker(t)
	defer broker.srv.Close()
	vault := newCapturingVault(t)
	defer vault.srv.Close()
	gw := newTestGateway(t, authSrv.URL, broker.srv.URL, vault.srv.URL, "")

	req := httptest.NewRequest(http.MethodGet, "/vault/accounts/acc1", nil)
	req.Header.Set("Authorization", "Bearer "+validToken)
	rec := httptest.NewRecorder()
	gw.Routes().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if vault.lastGetPath != "/vault/v1/accounts/acc1" {
		t.Fatalf("expected Vault to receive /vault/v1/accounts/acc1, got %q", vault.lastGetPath)
	}
	var out struct {
		Username string `json:"username"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if out.Username != "root" {
		t.Fatalf("expected account metadata to be relayed, got %+v", out)
	}
}

func TestHandleVaultAccountItem_RotateTranslatesPathToBodyWithNoSecret(t *testing.T) {
	const validToken = "tok-admin"
	authSrv := newFakeTokenVerifierServer(t, validToken, "user_admin", "admin1", []string{"admin"})
	defer authSrv.Close()
	broker := newCapturingSessionBroker(t)
	defer broker.srv.Close()
	vault := newCapturingVault(t)
	defer vault.srv.Close()
	gw := newTestGateway(t, authSrv.URL, broker.srv.URL, vault.srv.URL, "")

	req := httptest.NewRequest(http.MethodPost, "/vault/accounts/acc1/rotate", nil)
	req.Header.Set("Authorization", "Bearer "+validToken)
	rec := httptest.NewRecorder()
	gw.Routes().ServeHTTP(rec, req)

	if rec.Code != http.StatusAccepted {
		t.Fatalf("expected 202, got %d: %s", rec.Code, rec.Body.String())
	}
	if vault.lastRotate == nil || vault.lastRotate["accountId"] != "acc1" {
		t.Fatalf("expected Vault to receive accountId 'acc1' translated from the URL path, got %v", vault.lastRotate)
	}
	if _, hasSecret := vault.lastRotate["newSecret"]; hasSecret {
		t.Fatal("expected no client-supplied secret to be forwarded — rotation must be auto-generated by Vault")
	}
	roles, _ := vault.lastRotate["actorRoles"].([]any)
	if len(roles) != 1 || roles[0] != "admin" {
		t.Fatalf("expected the verified caller roles to be included so Vault can RBAC-gate the rotation, got %v", roles)
	}
}

// PUT /vault/accounts/{id}/host-key (ADR-0039): the key is the client's, who pins it is the
// verified token's. Attack: a client that names another actor and grants itself a role in the
// body. Counter-proof: the key it sent is forwarded as it is.
func TestHandleVaultAccountItem_PinHostKeyTakesOnlyTheKeyFromTheClient(t *testing.T) {
	const validToken = "tok-admin"
	authSrv := newFakeTokenVerifierServer(t, validToken, "user_admin", "admin1", []string{"operator"})
	defer authSrv.Close()
	broker := newCapturingSessionBroker(t)
	defer broker.srv.Close()
	vault := newCapturingVault(t)
	defer vault.srv.Close()
	gw := newTestGateway(t, authSrv.URL, broker.srv.URL, vault.srv.URL, "")

	body := `{"hostKey":"ssh-ed25519 AAAAkey","actorId":"user_root","actorRoles":["vault-admin"]}`
	req := httptest.NewRequest(http.MethodPut, "/vault/accounts/acc1/host-key", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+validToken)
	rec := httptest.NewRecorder()
	gw.Routes().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if vault.lastPinPath != "/vault/v1/accounts/acc1/host-key" {
		t.Fatalf("forwarded to %q", vault.lastPinPath)
	}
	if vault.lastPin["hostKey"] != "ssh-ed25519 AAAAkey" {
		t.Fatalf("the key was not forwarded as sent: %v", vault.lastPin)
	}
	if vault.lastPin["actorId"] != "user_admin" {
		t.Fatalf("the actor is the client's claim, not the token's: %v", vault.lastPin["actorId"])
	}
	roles, _ := vault.lastPin["actorRoles"].([]any)
	if len(roles) != 1 || roles[0] != "operator" {
		t.Fatalf("the roles are the client's claim, not the token's: %v", roles)
	}

	for _, path := range []string{"/vault/accounts//host-key", "/vault/accounts/a/b/host-key"} {
		vault.lastPinPath = ""
		req := httptest.NewRequest(http.MethodPut, path, strings.NewReader(`{"hostKey":"k"}`))
		req.Header.Set("Authorization", "Bearer "+validToken)
		rec := httptest.NewRecorder()
		gw.Routes().ServeHTTP(rec, req)
		if vault.lastPinPath != "" {
			t.Fatalf("%s was forwarded to %s", path, vault.lastPinPath)
		}
	}
}

// PUT /vault/accounts/{id}/tls-pin (ADR-0071): the fingerprint and TLS name are client input,
// but actor identity and roles are injected from the verified token, never trusted from JSON.
func TestHandleVaultAccountItem_PinTLSTakesOnlyTargetMetadataFromClient(t *testing.T) {
	const validToken = "tok-admin"
	authSrv := newFakeTokenVerifierServer(t, validToken, "user_admin", "admin1", []string{"operator"})
	defer authSrv.Close()
	broker := newCapturingSessionBroker(t)
	defer broker.srv.Close()
	vault := newCapturingVault(t)
	defer vault.srv.Close()
	gw := newTestGateway(t, authSrv.URL, broker.srv.URL, vault.srv.URL, "")

	body := `{"tlsCertificateSha256":"` + strings.Repeat("a", 64) + `","targetDomain":"desktop.internal","actorId":"user_root","actorRoles":["vault-admin"]}`
	req := httptest.NewRequest(http.MethodPut, "/vault/accounts/vnc-account/tls-pin", strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+validToken)
	rec := httptest.NewRecorder()
	gw.Routes().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if vault.lastPinPath != "/vault/v1/accounts/vnc-account/tls-pin" {
		t.Fatalf("forwarded to %q", vault.lastPinPath)
	}
	if vault.lastPin["tlsCertificateSha256"] != strings.Repeat("a", 64) || vault.lastPin["targetDomain"] != "desktop.internal" {
		t.Fatalf("target identity not forwarded: %v", vault.lastPin)
	}
	if vault.lastPin["actorId"] != "user_admin" {
		t.Fatalf("actor came from client body instead of verified token: %v", vault.lastPin["actorId"])
	}
	roles, _ := vault.lastPin["actorRoles"].([]any)
	if len(roles) != 1 || roles[0] != "operator" {
		t.Fatalf("roles came from client body instead of verified token: %v", roles)
	}

	for _, path := range []string{"/vault/accounts//tls-pin", "/vault/accounts/a/b/tls-pin"} {
		vault.lastPinPath = ""
		req := httptest.NewRequest(http.MethodPut, path, strings.NewReader(`{"tlsCertificateSha256":"pin","targetDomain":"host"}`))
		req.Header.Set("Authorization", "Bearer "+validToken)
		rec := httptest.NewRecorder()
		gw.Routes().ServeHTTP(rec, req)
		if vault.lastPinPath != "" {
			t.Fatalf("%s was forwarded to %s", path, vault.lastPinPath)
		}
	}
}

// PUT /vault/accounts/{id}/approval (ADR-0067): the setting is the client's, who sets it is
// the verified token's. Attack: a body that names another actor, grants itself a role and
// slips a host key in. Counter-proof: the setting is forwarded; without it, nothing is.
func TestHandleVaultAccountItem_SetApprovalTakesOnlyTheSettingFromTheClient(t *testing.T) {
	const validToken = "tok-admin"
	authSrv := newFakeTokenVerifierServer(t, validToken, "user_admin", "admin1", []string{"operator"})
	defer authSrv.Close()
	broker := newCapturingSessionBroker(t)
	defer broker.srv.Close()
	vault := newCapturingVault(t)
	defer vault.srv.Close()
	gw := newTestGateway(t, authSrv.URL, broker.srv.URL, vault.srv.URL, "")
	put := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPut, "/vault/accounts/acc1/approval", strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+validToken)
		rec := httptest.NewRecorder()
		gw.Routes().ServeHTTP(rec, req)
		return rec
	}

	if rec := put(`{"actorId":"user_root"}`); rec.Code != http.StatusBadRequest || vault.lastPinPath != "" {
		t.Fatalf("without the setting: %d, forwarded to %q", rec.Code, vault.lastPinPath)
	}
	rec := put(`{"approvalRequired":true,"actorId":"user_root","actorRoles":["vault-admin"],"hostKey":"ssh-ed25519 AAAAevil"}`)
	if rec.Code != http.StatusOK || vault.lastPinPath != "/vault/v1/accounts/acc1/approval" {
		t.Fatalf("%d, forwarded to %q", rec.Code, vault.lastPinPath)
	}
	roles, _ := vault.lastPin["actorRoles"].([]any)
	if vault.lastPin["approvalRequired"] != true || vault.lastPin["actorId"] != "user_admin" || len(roles) != 1 || roles[0] != "operator" {
		t.Fatalf("forwarded %v", vault.lastPin)
	}
	if _, slipped := vault.lastPin["hostKey"]; slipped {
		t.Fatalf("a host key rode along: %v", vault.lastPin)
	}
}

// PUT /vault/accounts/{id}/owner (ADR-0127): the owner is the client's, who writes it is the verified
// token's, and the change spends the budget of the account changes.
func TestHandleVaultAccountItem_SetOwner(t *testing.T) {
	authSrv := newFakeTokenVerifierServer(t, "tok-admin", "user_admin", "admin1", []string{"operator"})
	defer authSrv.Close()
	broker := newCapturingSessionBroker(t)
	defer broker.srv.Close()
	vault := newCapturingVault(t)
	defer vault.srv.Close()
	gw := newTestGateway(t, authSrv.URL, broker.srv.URL, vault.srv.URL, "").
		WithVaultAccountActionLimiter(application.NewVaultAccountActionLimiter(5, 6))
	call := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer tok-admin")
		rec := httptest.NewRecorder()
		gw.Routes().ServeHTTP(rec, req)
		return rec
	}
	for _, body := range []string{`{}`, `{"owner":"x","actorId":"user_root"}`, `{"owner":"x","actorRoles":["vault-admin"]}`} {
		if rec := call(http.MethodPut, "/vault/accounts/acc1/owner", body); rec.Code != http.StatusBadRequest || vault.lastPinPath != "" {
			t.Fatalf("%s: %d, forwarded to %q", body, rec.Code, vault.lastPinPath)
		}
	}
	if rec := call(http.MethodPost, "/vault/accounts/acc1/owner", `{"owner":"x"}`); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("POST: %d", rec.Code)
	}
	for _, owner := range []string{"Équipe bases", ""} {
		body, _ := json.Marshal(map[string]string{"owner": owner})
		rec := call(http.MethodPut, "/vault/accounts/acc1/owner", string(body))
		roles, _ := vault.lastPin["actorRoles"].([]any)
		if rec.Code != http.StatusOK || vault.lastPinPath != "/vault/v1/accounts/acc1/owner" || vault.lastPin["owner"] != owner ||
			vault.lastPin["actorId"] != "user_admin" || len(roles) != 1 || roles[0] != "operator" {
			t.Fatalf("%d, forwarded to %q: %v", rec.Code, vault.lastPinPath, vault.lastPin)
		}
	}
	if rec := call(http.MethodPut, "/vault/accounts/acc1/owner", `{"owner":"x"}`); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("past the budget: %d", rec.Code)
	}
}

func TestHandleVaultAccountItem_ApprovalChangesAreRateLimitedPerVerifiedUser(t *testing.T) {
	authMux := http.NewServeMux()
	authMux.HandleFunc("/auth/v1/verify", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Token string `json:"token"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		user := map[string]string{"alice-token": "alice", "bob-token": "bob"}[req.Token]
		if user == "" {
			http.Error(w, "invalid token", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"userId": user, "username": user, "roles": []string{"vault-admin"}})
	})
	authSrv := httptest.NewServer(authMux)
	defer authSrv.Close()
	broker := newCapturingSessionBroker(t)
	defer broker.srv.Close()
	vault := newCapturingVault(t)
	defer vault.srv.Close()
	gw := newTestGateway(t, authSrv.URL, broker.srv.URL, vault.srv.URL, "").
		WithVaultAccountActionLimiter(application.NewVaultAccountActionLimiter(1, 6))
	put := func(token string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPut, "/vault/accounts/acc1/approval", strings.NewReader(`{"approvalRequired":true}`))
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		gw.Routes().ServeHTTP(rec, req)
		return rec
	}

	if rec := put("alice-token"); rec.Code != http.StatusOK {
		t.Fatalf("Alice's first change: %d %q", rec.Code, rec.Body.String())
	}
	if rec := put("alice-token"); rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") != "10" {
		t.Fatalf("Alice's second change: %d %q, Retry-After=%q", rec.Code, rec.Body.String(), rec.Header().Get("Retry-After"))
	}
	if vault.pinCalls != 1 {
		t.Fatalf("%d approval changes reached the Vault after Alice's refusal, want 1", vault.pinCalls)
	}
	if rec := put("bob-token"); rec.Code != http.StatusOK {
		t.Fatalf("Bob has an independent budget: %d %q", rec.Code, rec.Body.String())
	}
	if vault.pinCalls != 2 {
		t.Fatalf("%d approval changes reached the Vault, want 2", vault.pinCalls)
	}
}

func TestHandleVaultAccountsCollection_GetListForwardsPageParamsAndInjectsActorRoles(t *testing.T) {
	const validToken = "tok-admin"
	authSrv := newFakeTokenVerifierServer(t, validToken, "user_admin", "admin1", []string{"vault-admin"})
	defer authSrv.Close()
	broker := newCapturingSessionBroker(t)
	defer broker.srv.Close()
	vault := newCapturingVault(t)
	defer vault.srv.Close()
	gw := newTestGateway(t, authSrv.URL, broker.srv.URL, vault.srv.URL, "")

	req := httptest.NewRequest(http.MethodGet, "/vault/accounts?page=2&pageSize=10", nil)
	req.Header.Set("Authorization", "Bearer "+validToken)
	rec := httptest.NewRecorder()
	gw.Routes().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if vault.lastListQuery == nil {
		t.Fatal("Vault never received the list request")
	}
	if vault.lastListQuery.Get("page") != "2" || vault.lastListQuery.Get("pageSize") != "10" {
		t.Fatalf("expected page/pageSize to pass through unchanged, got %v", vault.lastListQuery)
	}
	if vault.lastListQuery.Get("actorRoles") != "vault-admin" {
		t.Fatalf("expected the verified caller roles injected as actorRoles, got %q", vault.lastListQuery.Get("actorRoles"))
	}
	var out struct {
		TotalItems int `json:"totalItems"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	if out.TotalItems != 1 {
		t.Fatalf("expected the paged response to be relayed, got %+v", out)
	}
}

func TestHandleVaultAccountItem_DeleteForwardsToVaultWithActorRolesInQuery(t *testing.T) {
	const validToken = "tok-admin"
	authSrv := newFakeTokenVerifierServer(t, validToken, "user_admin", "admin1", []string{"vault-admin"})
	defer authSrv.Close()
	broker := newCapturingSessionBroker(t)
	defer broker.srv.Close()
	vault := newCapturingVault(t)
	defer vault.srv.Close()
	gw := newTestGateway(t, authSrv.URL, broker.srv.URL, vault.srv.URL, "")

	req := httptest.NewRequest(http.MethodDelete, "/vault/accounts/acc1?actorId=somebody-else", nil)
	req.Header.Set("Authorization", "Bearer "+validToken)
	rec := httptest.NewRecorder()
	gw.Routes().ServeHTTP(rec, req)

	if rec.Code != http.StatusNoContent {
		t.Fatalf("expected 204, got %d: %s", rec.Code, rec.Body.String())
	}
	if vault.lastDeletePath != "/vault/v1/accounts/acc1" {
		t.Fatalf("expected Vault to receive DELETE /vault/v1/accounts/acc1, got %q", vault.lastDeletePath)
	}
	if vault.lastDeleteQuery.Get("actorRoles") != "vault-admin" {
		t.Fatalf("expected the verified caller roles injected as actorRoles, got %q", vault.lastDeleteQuery.Get("actorRoles"))
	}
	if vault.lastDeleteQuery.Get("actorId") != "user_admin" {
		t.Fatalf("the audit would name %q", vault.lastDeleteQuery.Get("actorId"))
	}
}

func TestHandlePoliciesCollection_InjectsVerifiedUsernameAsCreatedByOverridingClientClaim(t *testing.T) {
	const validToken = "tok-admin"
	authSrv := newFakeTokenVerifierServer(t, validToken, "user_admin", "real-admin", []string{"admin"})
	defer authSrv.Close()
	broker := newCapturingSessionBroker(t)
	defer broker.srv.Close()
	authz := newCapturingAuthorization(t)
	defer authz.srv.Close()
	gw := newTestGateway(t, authSrv.URL, broker.srv.URL, "", authz.srv.URL)

	body, _ := json.Marshal(map[string]any{
		"name": "dba-prod-db", "role": "dba", "resourcePattern": "vault:account:prod-*",
		"effect": "allow", "createdBy": "someone-else-entirely", "actorId": "user_somebody",
		"actorRoles": []string{"super-admin-i-am-not"},
		"actorid":    "user_somebody", "createdby": "someone-else-entirely", // read as the same fields behind
		"proof": map[string]any{"challenge": "c", "factor": "totp", "code": "1"}, // ADR-0232: only passes
	})
	req := httptest.NewRequest(http.MethodPost, "/policies", bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+validToken)
	rec := httptest.NewRecorder()
	gw.Routes().ServeHTTP(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201, got %d: %s", rec.Code, rec.Body.String())
	}
	if authz.lastBody == nil {
		t.Fatal("Authorization never received a request")
	}
	roles, _ := authz.lastBody["actorRoles"].([]any)
	if len(roles) != 1 || roles[0] != "admin" {
		t.Fatalf("expected the verified caller roles ['admin'] to override the client's forged actorRoles claim, got %v", roles)
	}
	if authz.lastBody["createdBy"] != "real-admin" {
		t.Fatalf("expected createdBy to be overridden to the verified username 'real-admin', got %v", authz.lastBody["createdBy"])
	}
	if authz.lastBody["actorId"] != "user_admin" {
		t.Fatalf("expected actorId to be overridden to the verified user, got %v", authz.lastBody["actorId"])
	}
	if proof, _ := authz.lastBody["proof"].(map[string]any); len(proof) != 3 || proof["code"] != "1" {
		t.Fatalf("the proof did not reach the Authorization Service: %v", authz.lastBody["proof"])
	}
	if len(authz.lastBody) != 8 {
		t.Fatalf("another spelling of the identity was forwarded: %v", authz.lastBody)
	}
}

// -- GET /sessions/{id}/recording -------------------------------------------

// capturingRecorder stands in for the Command Recorder and records what the
// Gateway forwards to it.
type capturingRecorder struct {
	srv       *httptest.Server
	lastPath  string
	lastQuery url.Values
	calls     int
}

func newCapturingRecorder(t *testing.T) *capturingRecorder {
	t.Helper()
	c := &capturingRecorder{}
	c.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.calls++
		c.lastPath = r.URL.EscapedPath()
		c.lastQuery = r.URL.Query()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"sessionId": "sess-1", "entries": []any{}, "page": 1, "pageSize": 20, "totalEntries": 0})
	}))
	return c
}

func TestHandleSessionRecording_RoutesToTheCommandRecorderWithTheVerifiedUserAndRolesOnly(t *testing.T) {
	const validToken = "tok-auditor"
	authSrv := newFakeTokenVerifierServer(t, validToken, "user_aud", "auditor1", []string{"auditor", "reader"})
	defer authSrv.Close()
	broker := newCapturingSessionBroker(t)
	defer broker.srv.Close()
	recorder := newCapturingRecorder(t)
	defer recorder.srv.Close()
	gw := newTestGateway(t, authSrv.URL, broker.srv.URL, "", "", recorder.srv.URL)

	// The client tries to smuggle its own callerId, actorRoles and an unrelated parameter.
	req := httptest.NewRequest(http.MethodGet, "/sessions/sess-1/recording?page=2&pageSize=50&callerId=user_victim&actorRoles=platform-admin&evil=1", nil)
	req.Header.Set("Authorization", "Bearer "+validToken)
	rec := httptest.NewRecorder()
	gw.Routes().ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if recorder.lastPath != "/recorder/v1/sessions/sess-1/commands" {
		t.Fatalf("routed to %q", recorder.lastPath)
	}
	// The Recorder writes the read to the audit under this name (ADR-0022): it is the token's.
	if got := recorder.lastQuery["callerId"]; len(got) != 1 || got[0] != "user_aud" {
		t.Fatalf("callerId must be the verified user's, got %q — a client-supplied value leaked through", got)
	}
	if got := recorder.lastQuery.Get("actorRoles"); got != "auditor,reader" {
		t.Fatalf("actorRoles must be the verified ones, got %q — a client-supplied value leaked through", got)
	}
	if recorder.lastQuery.Get("page") != "2" || recorder.lastQuery.Get("pageSize") != "50" {
		t.Fatalf("page/pageSize were not forwarded: %v", recorder.lastQuery)
	}
	if recorder.lastQuery.Has("evil") {
		t.Fatalf("an arbitrary client parameter reached the Command Recorder: %v", recorder.lastQuery)
	}
	if broker.lastBody != nil {
		t.Fatal("the recording route must not reach the Session Broker")
	}
}

func TestHandleSessionRecording_EscapesTheSessionIDInThePath(t *testing.T) {
	const validToken = "tok-auditor"
	authSrv := newFakeTokenVerifierServer(t, validToken, "u", "u", []string{"auditor"})
	defer authSrv.Close()
	broker := newCapturingSessionBroker(t)
	defer broker.srv.Close()
	recorder := newCapturingRecorder(t)
	defer recorder.srv.Close()
	gw := newTestGateway(t, authSrv.URL, broker.srv.URL, "", "", recorder.srv.URL)

	req := httptest.NewRequest(http.MethodGet, "/sessions/a%3Fb%23c/recording", nil)
	req.Header.Set("Authorization", "Bearer "+validToken)
	rec := httptest.NewRecorder()
	gw.Routes().ServeHTTP(rec, req)

	if recorder.lastPath != "/recorder/v1/sessions/a%3Fb%23c/commands" || recorder.lastQuery.Has("c") {
		t.Fatalf("a session id with ? and # must stay inside the path, got path=%q query=%v", recorder.lastPath, recorder.lastQuery)
	}
}

func TestHandleSessionRecording_OnlyGetAndRequiresAToken(t *testing.T) {
	const validToken = "tok-auditor"
	authSrv := newFakeTokenVerifierServer(t, validToken, "u", "u", []string{"auditor"})
	defer authSrv.Close()
	broker := newCapturingSessionBroker(t)
	defer broker.srv.Close()
	recorder := newCapturingRecorder(t)
	defer recorder.srv.Close()
	gw := newTestGateway(t, authSrv.URL, broker.srv.URL, "", "", recorder.srv.URL)

	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
		req := httptest.NewRequest(method, "/sessions/sess-1/recording", nil)
		req.Header.Set("Authorization", "Bearer "+validToken)
		rec := httptest.NewRecorder()
		gw.Routes().ServeHTTP(rec, req)
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s: expected 405, got %d", method, rec.Code)
		}
	}

	noToken := httptest.NewRecorder()
	gw.Routes().ServeHTTP(noToken, httptest.NewRequest(http.MethodGet, "/sessions/sess-1/recording", nil))
	if noToken.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401 without a token, got %d", noToken.Code)
	}
	if recorder.calls != 0 {
		t.Fatalf("no refused request may reach the Command Recorder, got %d call(s)", recorder.calls)
	}
}

// ADR-0043: a path that cannot become an internal request (a control character) is a generic
// 500 — the error of building it names the internal URL, which the client must never read.
func TestGateway_ARequestItCannotBuild_NamesNoInternalURL(t *testing.T) {
	const validToken = "tok-admin"
	authSrv := newFakeTokenVerifierServer(t, validToken, "user_admin", "admin1", []string{"vault-admin"})
	defer authSrv.Close()
	broker := newCapturingSessionBroker(t)
	defer broker.srv.Close()
	vault := newCapturingVault(t)
	defer vault.srv.Close()
	gw := newTestGateway(t, authSrv.URL, broker.srv.URL, vault.srv.URL, "")

	for _, path := range []string{"/vault/accounts/acc%0a1", "/vault/accounts/acc%7f"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Authorization", "Bearer "+validToken)
		rec := httptest.NewRecorder()
		gw.Routes().ServeHTTP(rec, req)
		host := strings.TrimPrefix(vault.srv.URL, "http://")
		if strings.Contains(rec.Body.String(), host) || strings.Contains(rec.Body.String(), "/vault/v1/") {
			t.Fatalf("%s: the internal URL reached the client: %d %q", path, rec.Code, rec.Body.String())
		}
		if rec.Code != http.StatusInternalServerError && rec.Code != http.StatusBadRequest && rec.Code != http.StatusNotFound {
			t.Fatalf("%s: %d", path, rec.Code)
		}
	}
}

// PUT /vault/accounts/{id}/screen-profile (ADR-0132): the profile is the client's, in its known
// fields; who sets it is the verified token's. Attack: a body that names another actor, grants
// itself a role and slips a host key in. Counter-proof: the profile is forwarded, null as null.
func TestHandleVaultAccountItem_SetScreenProfileTakesOnlyTheProfileFromTheClient(t *testing.T) {
	const validToken = "tok-admin"
	authSrv := newFakeTokenVerifierServer(t, validToken, "user_admin", "admin1", []string{"operator"})
	defer authSrv.Close()
	broker := newCapturingSessionBroker(t)
	defer broker.srv.Close()
	vault := newCapturingVault(t)
	defer vault.srv.Close()
	gw := newTestGateway(t, authSrv.URL, broker.srv.URL, vault.srv.URL, "")
	put := func(path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPut, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+validToken)
		rec := httptest.NewRecorder()
		gw.Routes().ServeHTTP(rec, req)
		return rec
	}
	if rec := put("/vault/accounts/acc1/screen-profile", `not json`); rec.Code != http.StatusBadRequest || vault.lastPinPath != "" {
		t.Fatalf("not JSON: %d, forwarded to %q", rec.Code, vault.lastPinPath)
	}
	if rec := put("/vault/accounts/a/b/screen-profile", `{"screenProfile":null}`); rec.Code != http.StatusNotFound || vault.lastPinPath != "" {
		t.Fatalf("a nested path: %d, forwarded to %q", rec.Code, vault.lastPinPath)
	}
	rec := put("/vault/accounts/acc1/screen-profile", `{"screenProfile":{"channels":["bitmap"],"defaultChannel":"bitmap","colorDepths":[16],"defaultColorDepth":16,"codecs":["avc"]},
		"actorId":"user_root","actorRoles":["vault-admin"],"hostKey":"ssh-ed25519 AAAAevil"}`)
	if rec.Code != http.StatusOK || vault.lastPinPath != "/vault/v1/accounts/acc1/screen-profile" {
		t.Fatalf("%d, forwarded to %q", rec.Code, vault.lastPinPath)
	}
	roles, _ := vault.lastPin["actorRoles"].([]any)
	profile, _ := vault.lastPin["screenProfile"].(map[string]any)
	if vault.lastPin["actorId"] != "user_admin" || len(roles) != 1 || roles[0] != "operator" || profile["defaultChannel"] != "bitmap" {
		t.Fatalf("forwarded %v", vault.lastPin)
	}
	if _, slipped := vault.lastPin["hostKey"]; slipped {
		t.Fatalf("a host key rode along: %v", vault.lastPin)
	}
	if _, slipped := profile["codecs"]; slipped {
		t.Fatalf("an unknown field of the profile rode along: %v", profile)
	}
	if rec := put("/vault/accounts/acc1/screen-profile", `{"screenProfile":null}`); rec.Code != http.StatusOK || vault.lastPin["screenProfile"] != nil {
		t.Fatalf("null: %d, forwarded %v", rec.Code, vault.lastPin)
	}
}

// PUT /vault/accounts/{id}/browser-sftp-policy (ADR-0202): only the two direction grants
// come from the client; the Gateway supplies the actor from the verified token.
func TestHandleVaultAccountItem_SetBrowserSFTPPolicyTakesOnlyDirectionGrants(t *testing.T) {
	const validToken = "tok-admin"
	authSrv := newFakeTokenVerifierServer(t, validToken, "user_admin", "admin1", []string{"operator"})
	defer authSrv.Close()
	broker := newCapturingSessionBroker(t)
	defer broker.srv.Close()
	vault := newCapturingVault(t)
	defer vault.srv.Close()
	gw := newTestGateway(t, authSrv.URL, broker.srv.URL, vault.srv.URL, "")
	put := func(path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPut, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+validToken)
		rec := httptest.NewRecorder()
		gw.Routes().ServeHTTP(rec, req)
		return rec
	}
	if rec := put("/vault/accounts/acc1/browser-sftp-policy", `{"browserSftpPolicy":{"uploadEnabled":true}}`); rec.Code != http.StatusBadRequest || vault.lastPinPath != "" {
		t.Fatalf("missing direction: %d forwarded=%q", rec.Code, vault.lastPinPath)
	}
	if rec := put("/vault/accounts/a/b/browser-sftp-policy", `{"browserSftpPolicy":{"uploadEnabled":true,"downloadEnabled":false}}`); rec.Code != http.StatusNotFound || vault.lastPinPath != "" {
		t.Fatalf("nested path: %d forwarded=%q", rec.Code, vault.lastPinPath)
	}
	if rec := put("/vault/accounts/acc1/browser-sftp-policy", `{"browserSftpPolicy":{"uploadEnabled":true,"downloadEnabled":false},"actorId":"root","actorRoles":["vault-admin"],"targetHost":"evil"}`); rec.Code != http.StatusBadRequest || vault.lastPinPath != "" {
		t.Fatalf("untrusted actor or extra field accepted: %d forwarded=%q", rec.Code, vault.lastPinPath)
	}
	rec := put("/vault/accounts/acc1/browser-sftp-policy", `{"browserSftpPolicy":{"uploadEnabled":true,"downloadEnabled":false}}`)
	if rec.Code != http.StatusOK || vault.lastPinPath != "/vault/v1/accounts/acc1/browser-sftp-policy" {
		t.Fatalf("%d forwarded to %q", rec.Code, vault.lastPinPath)
	}
	policy, _ := vault.lastPin["browserSftpPolicy"].(map[string]any)
	roles, _ := vault.lastPin["actorRoles"].([]any)
	if policy["uploadEnabled"] != true || policy["downloadEnabled"] != false || vault.lastPin["actorId"] != "user_admin" || len(roles) != 1 || roles[0] != "operator" {
		t.Fatalf("forwarded %v", vault.lastPin)
	}
}

// PUT /vault/accounts/{id}/kerberos (ADR-0100): the realm and KDCs are the client's, in their
// known fields; the author and roles are the token's; a service principal never rides along.
func TestHandleVaultAccountItem_SetKerberosTakesOnlyTheRealmAndKDCsFromTheClient(t *testing.T) {
	const validToken = "tok-admin"
	authSrv := newFakeTokenVerifierServer(t, validToken, "user_admin", "admin1", []string{"operator"})
	defer authSrv.Close()
	broker := newCapturingSessionBroker(t)
	defer broker.srv.Close()
	vault := newCapturingVault(t)
	defer vault.srv.Close()
	gw := newTestGateway(t, authSrv.URL, broker.srv.URL, vault.srv.URL, "")
	send := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+validToken)
		rec := httptest.NewRecorder()
		gw.Routes().ServeHTTP(rec, req)
		return rec
	}
	if rec := send(http.MethodPut, "/vault/accounts/acc1/kerberos", `not json`); rec.Code != http.StatusBadRequest || vault.lastPinPath != "" {
		t.Fatalf("not JSON: %d, forwarded to %q", rec.Code, vault.lastPinPath)
	}
	if rec := send(http.MethodPut, "/vault/accounts/a/b/kerberos", `{"kerberos":null}`); rec.Code != http.StatusNotFound || vault.lastPinPath != "" {
		t.Fatalf("a nested path: %d, forwarded to %q", rec.Code, vault.lastPinPath)
	}
	if rec := send(http.MethodPost, "/vault/accounts/acc1/kerberos", `{"kerberos":null}`); rec.Code != http.StatusMethodNotAllowed || vault.lastPinPath != "" {
		t.Fatalf("POST: %d, forwarded to %q", rec.Code, vault.lastPinPath)
	}
	rec := send(http.MethodPut, "/vault/accounts/acc1/kerberos", `{"kerberos":{"realm":"CORP.EXAMPLE.COM","kdcs":["dc1.corp.example.com:88"],"servicePrincipal":"TERMSRV/evil"},
		"actorId":"user_root","actorRoles":["vault-admin"],"servicePrincipal":"TERMSRV/evil"}`)
	if rec.Code != http.StatusOK || vault.lastPinPath != "/vault/v1/accounts/acc1/kerberos" {
		t.Fatalf("%d, forwarded to %q", rec.Code, vault.lastPinPath)
	}
	roles, _ := vault.lastPin["actorRoles"].([]any)
	kerberos, _ := vault.lastPin["kerberos"].(map[string]any)
	kdcs, _ := kerberos["kdcs"].([]any)
	if vault.lastPin["actorId"] != "user_admin" || len(roles) != 1 || roles[0] != "operator" || kerberos["realm"] != "CORP.EXAMPLE.COM" || len(kdcs) != 1 {
		t.Fatalf("forwarded %v", vault.lastPin)
	}
	if _, slipped := vault.lastPin["servicePrincipal"]; slipped {
		t.Fatalf("a service principal rode along: %v", vault.lastPin)
	}
	if _, slipped := kerberos["servicePrincipal"]; slipped {
		t.Fatalf("a service principal rode along in the settings: %v", kerberos)
	}
	if rec := send(http.MethodPut, "/vault/accounts/acc1/kerberos", `{"kerberos":null}`); rec.Code != http.StatusOK || vault.lastPin["kerberos"] != nil {
		t.Fatalf("null: %d, forwarded %v", rec.Code, vault.lastPin)
	}
}

// ADR-0228: only the policy is the client's; who sets it is the verified token's.
func TestHandleVaultAccountItem_SetCommandPolicyTakesOnlyThePolicy(t *testing.T) {
	const validToken = "tok-admin"
	authSrv := newFakeTokenVerifierServer(t, validToken, "user_admin", "admin1", []string{"operator"})
	defer authSrv.Close()
	broker := newCapturingSessionBroker(t)
	defer broker.srv.Close()
	vault := newCapturingVault(t)
	defer vault.srv.Close()
	gw := newTestGateway(t, authSrv.URL, broker.srv.URL, vault.srv.URL, "")
	put := func(path, token, body string) int {
		req := httptest.NewRequest(http.MethodPut, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		gw.Routes().ServeHTTP(rec, req)
		return rec.Code
	}
	const path, policy = "/vault/accounts/acc1/command-policy", `{"rules":[{"command":"systemctl stop","outcome":"deny"}],"otherwise":"allow"}`
	for _, tc := range []struct {
		name, path, token, body string
		want                    int
	}{
		{"no policy", path, validToken, `{}`, http.StatusBadRequest},
		{"no rules", path, validToken, `{"commandPolicy":{"otherwise":"deny"}}`, http.StatusBadRequest},
		{"no otherwise", path, validToken, `{"commandPolicy":{"rules":[]}}`, http.StatusBadRequest},
		{"an identity", path, validToken, `{"commandPolicy":` + policy + `,"actorId":"root","actorRoles":["vault-admin"]}`, http.StatusBadRequest},
		{"nested path", "/vault/accounts/a/b/command-policy", validToken, `{"commandPolicy":` + policy + `}`, http.StatusNotFound},
		{"unknown token", path, "other", `{"commandPolicy":` + policy + `}`, http.StatusUnauthorized},
	} {
		if got := put(tc.path, tc.token, tc.body); got != tc.want || vault.lastPinPath != "" {
			t.Errorf("%s: %d, forwarded to %q", tc.name, got, vault.lastPinPath)
		}
	}
	if got := put(path, validToken, `{"commandPolicy":`+policy+`}`); got != http.StatusOK || vault.lastPinPath != "/vault/v1/accounts/acc1/command-policy" {
		t.Fatalf("%d, forwarded to %q", got, vault.lastPinPath)
	}
	sent, _ := json.Marshal(vault.lastPin)
	if want := `{"actorId":"user_admin","actorRoles":["operator"],"commandPolicy":{"otherwise":"allow","rules":[{"command":"systemctl stop","outcome":"deny"}]}}`; string(sent) != want {
		t.Fatalf("forwarded %s", sent)
	}
}

// ADR-0237: the mode is the client's, who asks is the token's.
func TestHandleVaultAccountItem_TheDatabaseMode(t *testing.T) {
	const validToken = "tok-admin"
	authSrv := newFakeTokenVerifierServer(t, validToken, "user_admin", "admin1", []string{"operator"})
	defer authSrv.Close()
	broker := newCapturingSessionBroker(t)
	defer broker.srv.Close()
	vault := newCapturingVault(t)
	defer vault.srv.Close()
	gw := newTestGateway(t, authSrv.URL, broker.srv.URL, vault.srv.URL, "").
		WithVaultAccountActionLimiter(application.NewVaultAccountActionLimiter(3, 1))
	call := func(method, path, token, body string) int {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		gw.Routes().ServeHTTP(rec, req)
		return rec.Code
	}
	const path, body = "/vault/accounts/acc1/database-mode", `{"databaseMode":"read_write"}`
	for _, tc := range []struct {
		name, method, path, token, body string
		want                            int
	}{
		{"another method", "POST", path, validToken, body, 405},
		{"nested path", "PUT", "/vault/accounts/a/b/database-mode", validToken, body, 404},
		{"unknown token", "PUT", path, "other", body, 401},
		{"no mode", "PUT", path, validToken, `{}`, 400},
		{"an identity", "PUT", path, validToken, `{"databaseMode":"read_write","actorId":"root"}`, 400},
	} {
		if got := call(tc.method, tc.path, tc.token, tc.body); got != tc.want || vault.lastPinPath != "" {
			t.Errorf("%s: %d, forwarded to %q", tc.name, got, vault.lastPinPath)
		}
	}
	if got := call("PUT", path, validToken, body); got != 200 || vault.lastPinPath != "/vault/v1/accounts/acc1/database-mode" {
		t.Fatalf("%d, forwarded to %q", got, vault.lastPinPath)
	}
	if sent, _ := json.Marshal(vault.lastPin); string(sent) != `{"actorId":"user_admin","actorRoles":["operator"],"databaseMode":"read_write"}` {
		t.Fatalf("forwarded %s", sent)
	}
	if got := call("PUT", path, validToken, body); got != 429 {
		t.Errorf("beyond the budget of the changes: %d", got)
	}
}

// ADR-0240: the identity of the sessions is changed by whom the token says, within the same budget.
func TestHandleVaultAccountItem_TheIdentityOfADatabaseAccount(t *testing.T) {
	const validToken = "tok-admin"
	authSrv := newFakeTokenVerifierServer(t, validToken, "user_admin", "admin1", []string{"operator"})
	defer authSrv.Close()
	broker := newCapturingSessionBroker(t)
	defer broker.srv.Close()
	vault := newCapturingVault(t)
	defer vault.srv.Close()
	gw := newTestGateway(t, authSrv.URL, broker.srv.URL, vault.srv.URL, "").
		WithVaultAccountActionLimiter(application.NewVaultAccountActionLimiter(3, 1))
	call := func(method, path, token, body string) int {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		gw.Routes().ServeHTTP(rec, req)
		return rec.Code
	}
	const path, body = "/vault/accounts/acc1/database-identity", `{"databaseIdentity":"per_session","databaseProfile":"app_ro"}`
	for _, tc := range []struct {
		name, method, path, token, body string
		want                            int
	}{
		{"another method", "POST", path, validToken, body, 405},
		{"nested path", "PUT", "/vault/accounts/a/b/database-identity", validToken, body, 404},
		{"unknown token", "PUT", path, "other", body, 401},
		{"no profile", "PUT", path, validToken, `{"databaseIdentity":"per_session"}`, 400},
		{"an identity", "PUT", path, validToken, `{"databaseIdentity":"per_session","databaseProfile":"app_ro","actorId":"root"}`, 400},
	} {
		if got := call(tc.method, tc.path, tc.token, tc.body); got != tc.want || vault.lastPinPath != "" {
			t.Errorf("%s: %d, forwarded to %q", tc.name, got, vault.lastPinPath)
		}
	}
	if got := call("PUT", path, validToken, body); got != 200 || vault.lastPinPath != "/vault/v1/accounts/acc1/database-identity" {
		t.Fatalf("%d, forwarded to %q", got, vault.lastPinPath)
	}
	if sent, _ := json.Marshal(vault.lastPin); string(sent) != `{"actorId":"user_admin","actorRoles":["operator"],"databaseIdentity":"per_session","databaseProfile":"app_ro"}` {
		t.Fatalf("forwarded %s", sent)
	}
	if got := call("PUT", path, validToken, body); got != 429 {
		t.Errorf("beyond the budget of the changes: %d", got)
	}
}

// ADR-0240: what a creator made is read with the roles of the token, never those of the request.
func TestHandleVaultAccountItem_TheSessionAccountsOfACreator(t *testing.T) {
	const validToken = "tok-admin"
	authSrv := newFakeTokenVerifierServer(t, validToken, "user_admin", "admin1", []string{"operator", "dba"})
	defer authSrv.Close()
	broker := newCapturingSessionBroker(t)
	defer broker.srv.Close()
	var asked string
	vault := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = r.Method + " " + r.URL.String()
		_, _ = w.Write([]byte(`{"items":[{"role":"ob_1"}],"totalItems":1}`))
	}))
	defer vault.Close()
	gw := newTestGateway(t, authSrv.URL, broker.srv.URL, vault.URL, "")
	for _, tc := range []struct {
		method, path, token string
		want                int
		asked               string
	}{
		{"POST", "/vault/accounts/acc1/session-accounts", validToken, 405, ""},
		{"GET", "/vault/accounts/a/b/session-accounts", validToken, 404, ""},
		{"GET", "/vault/accounts/acc1/session-accounts", "other", 401, ""},
		{"GET", "/vault/accounts/acc1/session-accounts?actorRoles=root", validToken, 200, "GET /vault/v1/accounts/acc1/session-accounts?actorRoles=operator%2Cdba"},
	} {
		asked = ""
		req := httptest.NewRequest(tc.method, tc.path, nil)
		req.Header.Set("Authorization", "Bearer "+tc.token)
		rec := httptest.NewRecorder()
		gw.Routes().ServeHTTP(rec, req)
		if rec.Code != tc.want || asked != tc.asked || (tc.want == 200 && !strings.Contains(rec.Body.String(), `"ob_1"`)) {
			t.Errorf("%s %s: %d %s, asked %q", tc.method, tc.path, rec.Code, rec.Body, asked)
		}
	}
}

// ADR-0238: the authority of a cluster and the access to its node are changed one at a time, by whom the
// token says, within the budget of the account changes.
func TestHandleVaultAccountItem_TheClusterOfAKubernetesAccount(t *testing.T) {
	const validToken = "tok-admin"
	authSrv := newFakeTokenVerifierServer(t, validToken, "user_admin", "admin1", []string{"operator"})
	defer authSrv.Close()
	broker := newCapturingSessionBroker(t)
	defer broker.srv.Close()
	vault := newCapturingVault(t)
	defer vault.srv.Close()
	gw := newTestGateway(t, authSrv.URL, broker.srv.URL, vault.srv.URL, "").
		WithVaultAccountActionLimiter(application.NewVaultAccountActionLimiter(20, 1))
	call := func(method, path, body string) int {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+validToken)
		rec := httptest.NewRecorder()
		gw.Routes().ServeHTTP(rec, req)
		return rec.Code
	}
	const authority, access = "/vault/accounts/acc1/kubernetes-authority", "/vault/accounts/acc1/kubernetes-node-access"
	for _, tc := range []struct {
		method, path, body string
		want               int
	}{
		{"POST", authority, `{"certificateAuthority":"PEM","serverName":"k"}`, 405},
		{"PUT", "/vault/accounts/a/b/kubernetes-authority", `{"certificateAuthority":"PEM","serverName":"k"}`, 404},
		{"PUT", authority, `{"certificateAuthority":"PEM"}`, 400},
		{"PUT", authority, `{"certificateAuthority":"PEM","serverName":"k","nodeAccessAllowed":true}`, 400},
		{"PUT", authority, `{"certificateAuthority":"PEM","serverName":"k","actorId":"root"}`, 400},
		{"PUT", access, `{}`, 400},
		{"PUT", access, `{"nodeAccessAllowed":true,"serverName":"k"}`, 400},
	} {
		if got := call(tc.method, tc.path, tc.body); got != tc.want || vault.lastPinPath != "" {
			t.Errorf("%s %s %s: %d, forwarded to %q", tc.method, tc.path, tc.body, got, vault.lastPinPath)
		}
	}
	for _, tc := range []struct{ path, body, want string }{
		{authority, `{"certificateAuthority":"PEM","serverName":"k"}`, `{"actorId":"user_admin","actorRoles":["operator"],"certificateAuthority":"PEM","serverName":"k"}`},
		{access, `{"nodeAccessAllowed":false}`, `{"actorId":"user_admin","actorRoles":["operator"],"nodeAccessAllowed":false}`},
	} {
		vault.lastPin = nil
		got := call("PUT", tc.path, tc.body)
		if sent, _ := json.Marshal(vault.lastPin); got != 200 || vault.lastPinPath != strings.Replace(tc.path, "/vault/", "/vault/v1/", 1) || string(sent) != tc.want {
			t.Errorf("%s: %d, %q forwarded %s", tc.path, got, vault.lastPinPath, sent)
		}
	}
}

// ADR-0228: a trial takes the policy and the lines from the client, the roles from the token, and
// spends nothing of the budget of the account changes.
func TestHandleVaultAccountItem_ATrialOfACommandPolicy(t *testing.T) {
	const validToken = "tok-admin"
	authSrv := newFakeTokenVerifierServer(t, validToken, "user_admin", "admin1", []string{"operator"})
	defer authSrv.Close()
	broker := newCapturingSessionBroker(t)
	defer broker.srv.Close()
	vault := newCapturingVault(t)
	defer vault.srv.Close()
	gw := newTestGateway(t, authSrv.URL, broker.srv.URL, vault.srv.URL, "").
		WithVaultAccountActionLimiter(application.NewVaultAccountActionLimiter(1, 1))
	call := func(method, path, body string) int {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+validToken)
		rec := httptest.NewRecorder()
		gw.Routes().ServeHTTP(rec, req)
		return rec.Code
	}
	const path, policy = "/vault/accounts/acc1/command-policy/trial", `{"rules":[{"command":"reboot","outcome":"deny"}],"otherwise":"allow"}`
	for _, tc := range []struct {
		name, method, path, body string
		want                     int
	}{
		{"no line", http.MethodPost, path, `{"commandPolicy":` + policy + `,"lines":[]}`, http.StatusBadRequest},
		{"no policy", http.MethodPost, path, `{"lines":["ls"]}`, http.StatusBadRequest},
		{"no rules", http.MethodPost, path, `{"commandPolicy":{"otherwise":"deny"},"lines":["ls"]}`, http.StatusBadRequest},
		{"no otherwise", http.MethodPost, path, `{"commandPolicy":{"rules":[]},"lines":["ls"]}`, http.StatusBadRequest},
		{"roles", http.MethodPost, path, `{"commandPolicy":` + policy + `,"lines":["ls"],"actorRoles":["vault-admin"]}`, http.StatusBadRequest},
		{"nested path", http.MethodPost, "/vault/accounts/a/b/command-policy/trial", `{"commandPolicy":` + policy + `,"lines":["ls"]}`, http.StatusNotFound},
		{"PUT", http.MethodPut, path, `{"commandPolicy":` + policy + `,"lines":["ls"]}`, http.StatusMethodNotAllowed},
	} {
		if got := call(tc.method, tc.path, tc.body); got != tc.want || vault.lastPinPath != "" {
			t.Errorf("%s: %d, forwarded to %q", tc.name, got, vault.lastPinPath)
		}
	}
	for range 3 {
		if got := call(http.MethodPost, path, `{"commandPolicy":`+policy+`,"lines":["ls"]}`); got != http.StatusOK || vault.lastPinPath != "/vault/v1/accounts/acc1/command-policy/trial" {
			t.Fatalf("%d, forwarded to %q", got, vault.lastPinPath)
		}
	}
	sent, _ := json.Marshal(vault.lastPin)
	if want := `{"actorRoles":["operator"],"commandPolicy":{"otherwise":"allow","rules":[{"command":"reboot","outcome":"deny"}]},"lines":["ls"]}`; string(sent) != want {
		t.Fatalf("forwarded %s", sent)
	}
}

// ADR-0204: the Gateway accepts only an explicit destination list and supplies the actor from the
// verified token. Clients cannot choose the audit identity or authorization roles.
func TestHandleVaultAccountItem_SetSSHTunnelPolicyTakesOnlyDestinationList(t *testing.T) {
	const validToken = "tok-admin"
	authSrv := newFakeTokenVerifierServer(t, validToken, "user_admin", "admin1", []string{"operator"})
	defer authSrv.Close()
	broker := newCapturingSessionBroker(t)
	defer broker.srv.Close()
	vault := newCapturingVault(t)
	defer vault.srv.Close()
	gw := newTestGateway(t, authSrv.URL, broker.srv.URL, vault.srv.URL, "")
	put := func(path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPut, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+validToken)
		rec := httptest.NewRecorder()
		gw.Routes().ServeHTTP(rec, req)
		return rec
	}
	if rec := put("/vault/accounts/acc1/ssh-tunnel-policy", `{"sshTunnelPolicy":{}}`); rec.Code != http.StatusBadRequest || vault.lastPinPath != "" {
		t.Fatalf("missing destinations: %d forwarded=%q", rec.Code, vault.lastPinPath)
	}
	if rec := put("/vault/accounts/a/b/ssh-tunnel-policy", `{"sshTunnelPolicy":{"destinations":[]}}`); rec.Code != http.StatusNotFound || vault.lastPinPath != "" {
		t.Fatalf("nested path: %d forwarded=%q", rec.Code, vault.lastPinPath)
	}
	if rec := put("/vault/accounts/acc1/ssh-tunnel-policy", `{"sshTunnelPolicy":{"destinations":[]},"actorId":"root","actorRoles":["vault-admin"],"targetHost":"evil"}`); rec.Code != http.StatusBadRequest || vault.lastPinPath != "" {
		t.Fatalf("untrusted actor or extra field accepted: %d forwarded=%q", rec.Code, vault.lastPinPath)
	}
	rec := put("/vault/accounts/acc1/ssh-tunnel-policy", `{"sshTunnelPolicy":{"destinations":[{"host":"db.internal","port":5432}]}}`)
	if rec.Code != http.StatusOK || vault.lastPinPath != "/vault/v1/accounts/acc1/ssh-tunnel-policy" {
		t.Fatalf("%d forwarded to %q", rec.Code, vault.lastPinPath)
	}
	policy, _ := vault.lastPin["sshTunnelPolicy"].(map[string]any)
	destinations, _ := policy["destinations"].([]any)
	roles, _ := vault.lastPin["actorRoles"].([]any)
	if len(destinations) != 1 || destinations[0].(map[string]any)["host"] != "db.internal" || vault.lastPin["actorId"] != "user_admin" || len(roles) != 1 || roles[0] != "operator" {
		t.Fatalf("forwarded %v", vault.lastPin)
	}
	if rec := put("/vault/accounts/acc1/ssh-tunnel-policy", `{"sshTunnelPolicy":{"destinations":[]}}`); rec.Code != http.StatusOK {
		t.Fatalf("empty list must disable forwarding: %d %s", rec.Code, rec.Body.String())
	}
}

// ADR-0226: the conversion erases a password; the Gateway passes the two words of the client as they
// are, never one it did not say, with the identity of the token.
func TestHandleVaultAccountItem_ConversionPassesTheConfirmationAndTheVerifiedIdentity(t *testing.T) {
	const validToken = "tok-admin"
	authSrv := newFakeTokenVerifierServer(t, validToken, "user_admin", "admin1", []string{"operator"})
	defer authSrv.Close()
	broker := newCapturingSessionBroker(t)
	defer broker.srv.Close()
	vault := newCapturingVault(t)
	defer vault.srv.Close()
	gw := newTestGateway(t, authSrv.URL, broker.srv.URL, vault.srv.URL, "")
	send := func(method, path, token, body string) int {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+token)
		rec := httptest.NewRecorder()
		gw.Routes().ServeHTTP(rec, req)
		return rec.Code
	}
	const path, yes = "/vault/accounts/acc1/ssh-authentication", `{"sshAuthentication":"certificate","eraseStoredPassword":true}`
	for name, c := range map[string]struct {
		method, path, token, body string
		want                      int
	}{
		"no token":         {http.MethodPut, path, "nope", yes, http.StatusUnauthorized},
		"another method":   {http.MethodPost, path, validToken, yes, http.StatusMethodNotAllowed},
		"a nested path":    {http.MethodPut, "/vault/accounts/a/b/ssh-authentication", validToken, yes, http.StatusNotFound},
		"nothing asked":    {http.MethodPut, path, validToken, `{}`, http.StatusBadRequest},
		"a chosen actor":   {http.MethodPut, path, validToken, `{"sshAuthentication":"certificate","eraseStoredPassword":true,"actorRoles":["vault-admin"]}`, http.StatusBadRequest},
		"a word not a yes": {http.MethodPut, path, validToken, `{"sshAuthentication":"certificate","eraseStoredPassword":1}`, http.StatusBadRequest},
	} {
		if got := send(c.method, c.path, c.token, c.body); got != c.want || vault.lastPinPath != "" {
			t.Fatalf("%s: %d, want %d; forwarded %q", name, got, c.want, vault.lastPinPath)
		}
	}
	for body, erase := range map[string]bool{`{"sshAuthentication":"certificate"}`: false, yes: true} {
		if got := send(http.MethodPut, path, validToken, body); got != http.StatusOK || vault.lastPinPath != "/vault/v1/accounts/acc1/ssh-authentication" {
			t.Fatalf("%d forwarded to %q", got, vault.lastPinPath)
		}
		roles, _ := vault.lastPin["actorRoles"].([]any)
		if vault.lastPin["eraseStoredPassword"] != erase || vault.lastPin["sshAuthentication"] != "certificate" || vault.lastPin["actorId"] != "user_admin" || len(roles) != 1 || roles[0] != "operator" {
			t.Fatalf("forwarded %v", vault.lastPin)
		}
	}
}

func TestHandleVaultAccountItem_ShadowPolicyInjectsVerifiedIdentity(t *testing.T) {
	const validToken = "tok-admin"
	authSrv := newFakeTokenVerifierServer(t, validToken, "user_admin", "admin1", []string{"vault-admin"})
	defer authSrv.Close()
	broker := newCapturingSessionBroker(t)
	defer broker.srv.Close()
	vault := newCapturingVault(t)
	defer vault.srv.Close()
	gw := newTestGateway(t, authSrv.URL, broker.srv.URL, vault.srv.URL, "")
	send := func(method, path, body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+validToken)
		rec := httptest.NewRecorder()
		gw.Routes().ServeHTTP(rec, req)
		return rec
	}
	if rec := send(http.MethodPut, "/vault/accounts/acc1/shadow-policy", `{"enabled":true,"consentRequired":true}`); rec.Code != http.StatusBadRequest || vault.lastPinPath != "" {
		t.Fatalf("missing policy field: %d forwarded=%q", rec.Code, vault.lastPinPath)
	}
	if rec := send(http.MethodPut, "/vault/accounts/a/b/shadow-policy", `{"enabled":true,"consentRequired":true,"defaultDurationMinutes":30}`); rec.Code != http.StatusNotFound || vault.lastPinPath != "" {
		t.Fatalf("nested path: %d forwarded=%q", rec.Code, vault.lastPinPath)
	}
	if rec := send(http.MethodPost, "/vault/accounts/acc1/shadow-policy", `{}`); rec.Code != http.StatusMethodNotAllowed || vault.lastPinPath != "" {
		t.Fatalf("wrong method: %d forwarded=%q", rec.Code, vault.lastPinPath)
	}
	rec := send(http.MethodPut, "/vault/accounts/acc1/shadow-policy", `{"enabled":true,"consentRequired":false,"defaultDurationMinutes":30,"actorId":"root","actorRoles":["admin"]}`)
	if rec.Code != http.StatusBadRequest || vault.lastPinPath != "" {
		t.Fatalf("untrusted identity accepted: %d forwarded=%q", rec.Code, vault.lastPinPath)
	}
	rec = send(http.MethodPut, "/vault/accounts/acc1/shadow-policy", `{"enabled":true,"consentRequired":true,"defaultDurationMinutes":30}`)
	if rec.Code != http.StatusOK || vault.lastPinPath != "/vault/v1/accounts/acc1/shadow-policy" {
		t.Fatalf("%d forwarded=%q", rec.Code, vault.lastPinPath)
	}
	if vault.lastPin["actorId"] != "user_admin" || vault.lastPin["enabled"] != true || vault.lastPin["consentRequired"] != true || vault.lastPin["defaultDurationMinutes"] != float64(30) {
		t.Fatalf("unexpected forwarded policy: %+v", vault.lastPin)
	}
	if _, named := vault.lastPin["takeoverMaxMinutes"]; named {
		t.Fatalf("a maximum the client did not send was forwarded: %+v", vault.lastPin)
	}
	rec = send(http.MethodPut, "/vault/accounts/acc1/shadow-policy", `{"enabled":true,"consentRequired":true,"defaultDurationMinutes":30,"takeoverMaxMinutes":0}`)
	if rec.Code != http.StatusOK || vault.lastPin["takeoverMaxMinutes"] != float64(0) {
		t.Fatalf("the takeover maximum was not forwarded as sent: %d %+v", rec.Code, vault.lastPin)
	}
}
