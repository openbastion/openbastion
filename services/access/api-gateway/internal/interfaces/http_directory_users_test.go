package interfaces_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/api-gateway/internal/application"
	"github.com/openbastion/openbastion/services/access/api-gateway/internal/infrastructure"
	"github.com/openbastion/openbastion/services/access/api-gateway/internal/interfaces"
)

func directoryGateway(t *testing.T, authz, auth, audit *httptest.Server) *interfaces.GatewayServer {
	t.Helper()
	return interfaces.NewGatewayServer(&infrastructure.AuthenticationHTTPClient{BaseURL: auth.URL},
		application.NewRateLimiter(100, time.Minute), application.NewRateLimiter(100, time.Minute),
		auth.URL, "", "", authz.URL, "").WithHTTPClient(http.DefaultClient).WithAuditServiceURL(audit.URL)
}

func TestDirectoryUsers_ResolvesOneBoundedBatchAndAuditsBeforeReturningNames(t *testing.T) {
	var order []string
	var authzRequest map[string]any
	var upstreamRequest map[string]any
	var auditRequest map[string]any
	auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/auth/v1/verify":
			_ = json.NewEncoder(w).Encode(map[string]any{"userId": "user_operator", "username": "operator", "roles": []string{"directory-reader"}})
		case "/auth/v1/internal/users/profiles/resolve":
			order = append(order, "authentication")
			if r.Method != http.MethodPost {
				t.Errorf("Authentication method %s", r.Method)
			}
			_ = json.NewDecoder(r.Body).Decode(&upstreamRequest)
			w.Header().Set("Cache-Control", "no-store")
			_ = json.NewEncoder(w).Encode(map[string]any{"users": []any{map[string]string{"id": "user_alice", "display_name": "Alice A."}, map[string]string{"id": "user_bob", "display_name": "Bob B."}}})
		default:
			t.Errorf("unexpected Authentication route %s", r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	defer auth.Close()
	authz := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		order = append(order, "authorization")
		_ = json.NewDecoder(r.Body).Decode(&authzRequest)
		_ = json.NewEncoder(w).Encode(map[string]any{"allowed": true, "requires_approval": false, "decision_reason": "policy"})
	}))
	defer authz.Close()
	audit := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		order = append(order, "audit")
		if r.Method != http.MethodPost || r.URL.Path != "/audit/v1/emit-event" {
			t.Errorf("Audit request %s %s", r.Method, r.URL.Path)
		}
		_ = json.NewDecoder(r.Body).Decode(&auditRequest)
		_, _ = w.Write([]byte(`{"event_id":"event_123"}`))
	}))
	defer audit.Close()

	gw := directoryGateway(t, authz, auth, audit)
	req := httptest.NewRequest(http.MethodGet, "/directory/users?ids=user_alice&ids=user_bob", nil)
	req.Header.Set("Authorization", "Bearer verified-token")
	rec := httptest.NewRecorder()
	gw.Routes().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("status=%d headers=%v body=%s", rec.Code, rec.Header(), rec.Body.String())
	}
	if !reflect.DeepEqual(order, []string{"authorization", "authentication", "audit"}) {
		t.Fatalf("downstream order %v", order)
	}
	if authzRequest["resource"] != "directory:users:*" || authzRequest["action"] != "directory:users:read" {
		t.Fatalf("wrong permission request: %#v", authzRequest)
	}
	roles, _ := authzRequest["actor_roles"].([]any)
	if !reflect.DeepEqual(roles, []any{"directory-reader"}) {
		t.Fatalf("roles not from verified token: %#v", authzRequest)
	}
	ids, _ := upstreamRequest["ids"].([]any)
	if !reflect.DeepEqual(ids, []any{"user_alice", "user_bob"}) {
		t.Fatalf("Authentication batch %#v", upstreamRequest)
	}
	if auditRequest["actor_id"] != "user_operator" || auditRequest["action"] != "directory.users.read" || auditRequest["resource_type"] != "directory" || auditRequest["resource_id"] != "users" || auditRequest["success"] != true {
		t.Fatalf("wrong audit event: %#v", auditRequest)
	}
	details, _ := auditRequest["details"].(map[string]any)
	if !reflect.DeepEqual(details, map[string]any{"requested_count": "2"}) || len(auditRequest) != 6 {
		t.Fatalf("audit contains unexpected details: %#v", auditRequest)
	}
	var response map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	users, _ := response["users"].([]any)
	if len(users) != 2 {
		t.Fatalf("response %#v", response)
	}
	for _, raw := range users {
		if len(raw.(map[string]any)) != 2 {
			t.Fatalf("public response contains non-allowlisted fields: %#v", raw)
		}
	}
}

func TestDirectoryUsers_DenialAndDependencyFailuresFailClosed(t *testing.T) {
	for _, tc := range []struct {
		name                     string
		authzStatus, auditStatus int
		allowed                  bool
		want                     int
	}{
		{name: "denied", authzStatus: http.StatusOK, allowed: false, want: http.StatusForbidden},
		{name: "authorization unavailable", authzStatus: http.StatusServiceUnavailable, want: http.StatusServiceUnavailable},
		{name: "audit unavailable", authzStatus: http.StatusOK, allowed: true, auditStatus: http.StatusServiceUnavailable, want: http.StatusServiceUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			profileCalls, auditCalls := 0, 0
			auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/auth/v1/verify" {
					_ = json.NewEncoder(w).Encode(map[string]any{"userId": "user_operator", "username": "operator", "roles": []string{"reader"}})
					return
				}
				profileCalls++
				w.Header().Set("Cache-Control", "no-store")
				_, _ = w.Write([]byte(`{"users":[{"id":"user_alice","display_name":"Alice"}]}`))
			}))
			defer auth.Close()
			authz := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.authzStatus)
				if tc.authzStatus == http.StatusOK {
					_ = json.NewEncoder(w).Encode(map[string]any{"allowed": tc.allowed, "requires_approval": false, "decision_reason": "test"})
				}
			}))
			defer authz.Close()
			audit := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { auditCalls++; w.WriteHeader(tc.auditStatus) }))
			defer audit.Close()
			req := httptest.NewRequest(http.MethodGet, "/directory/users?ids=user_alice", nil)
			req.Header.Set("Authorization", "Bearer verified-token")
			rec := httptest.NewRecorder()
			directoryGateway(t, authz, auth, audit).Routes().ServeHTTP(rec, req)
			if rec.Code != tc.want || rec.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("status=%d headers=%v body=%q", rec.Code, rec.Header(), rec.Body.String())
			}
			if tc.want != http.StatusOK && rec.Body.String() != "directory users unavailable\n" && tc.want == http.StatusServiceUnavailable {
				t.Fatalf("non-generic error: %q", rec.Body.String())
			}
			if !tc.allowed && (profileCalls != 0 || auditCalls != 0) {
				t.Fatalf("denied request reached downstream: profiles=%d audit=%d", profileCalls, auditCalls)
			}
			if tc.auditStatus != 0 && profileCalls != 1 {
				t.Fatalf("audit failure should happen after resolution: profiles=%d", profileCalls)
			}
		})
	}
}

func TestDirectoryUsers_RejectsMalformedQueriesBeforeDownstreamCalls(t *testing.T) {
	profileCalls, authzCalls, auditCalls := 0, 0, 0
	auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/auth/v1/verify" {
			_ = json.NewEncoder(w).Encode(map[string]any{"userId": "user_operator", "username": "operator", "roles": []string{"reader"}})
			return
		}
		profileCalls++
	}))
	defer auth.Close()
	authz := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { authzCalls++ }))
	defer authz.Close()
	audit := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { auditCalls++ }))
	defer audit.Close()
	tooMany := "?"
	for i := 0; i < 51; i++ {
		if i > 0 {
			tooMany += "&"
		}
		tooMany += "ids=user_" + string(rune('a'+i%26)) + string(rune('A'+i/26))
	}
	for _, path := range []string{"/directory/users", "/directory/users?ids=", "/directory/users?ids=user_a&ids=user_a", "/directory/users?ids=user_a&other=x", "/directory/users?ids=user.bad", "/directory/users?ids=user_alice&actor_id=attacker", "/directory/users" + tooMany} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Header.Set("Authorization", "Bearer verified-token")
		rec := httptest.NewRecorder()
		directoryGateway(t, authz, auth, audit).Routes().ServeHTTP(rec, req)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: status=%d body=%q", path, rec.Code, rec.Body.String())
		}
	}
	req := httptest.NewRequest(http.MethodGet, "/directory/users/extra/more?ids=user_alice", nil)
	req.Header.Set("Authorization", "Bearer verified-token")
	rec := httptest.NewRecorder()
	directoryGateway(t, authz, auth, audit).Routes().ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("subpath status=%d body=%q", rec.Code, rec.Body.String())
	}
	if profileCalls != 0 || authzCalls != 0 || auditCalls != 0 {
		t.Fatalf("invalid requests reached downstream: authz=%d profiles=%d audit=%d", authzCalls, profileCalls, auditCalls)
	}
}

func TestDirectoryUsers_RejectsMalformedAuthenticationProjectionWithoutAuditingOrReturningPartialNames(t *testing.T) {
	for _, answer := range []string{
		`{"users":[{"id":"user_other","display_name":"Other User"}]}`,
		`{"users":[{"id":"user_alice","display_name":"Alice"},{"id":"user_alice","display_name":"Alice Again"}]}`,
		`{"users":[{"id":"user_alice","display_name":"Alice","email":"alice@example.test"}]}`,
		`{"users":[{"id":"user_alice","display_name":"   "}]}`,
	} {
		auditCalls := 0
		auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/auth/v1/verify" {
				_ = json.NewEncoder(w).Encode(map[string]any{"userId": "user_operator", "username": "operator", "roles": []string{"reader"}})
				return
			}
			w.Header().Set("Cache-Control", "no-store")
			_, _ = w.Write([]byte(answer))
		}))
		authz := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_ = json.NewEncoder(w).Encode(map[string]any{"allowed": true, "requires_approval": false, "decision_reason": "test"})
		}))
		audit := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { auditCalls++ }))
		req := httptest.NewRequest(http.MethodGet, "/directory/users?ids=user_alice", nil)
		req.Header.Set("Authorization", "Bearer verified-token")
		rec := httptest.NewRecorder()
		directoryGateway(t, authz, auth, audit).Routes().ServeHTTP(rec, req)
		auth.Close()
		authz.Close()
		audit.Close()
		if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("answer %s: status=%d body=%q", answer, rec.Code, rec.Body.String())
		}
		if auditCalls != 0 || strings.Contains(rec.Body.String(), "Alice") {
			t.Fatalf("malformed profile was audited or disclosed: audit=%d body=%q", auditCalls, rec.Body.String())
		}
	}
}

func TestDirectoryUsers_AuthenticationFailureIsNeverCacheable(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "invalid", http.StatusUnauthorized) }))
	defer server.Close()
	authz := httptest.NewServer(http.NotFoundHandler())
	defer authz.Close()
	audit := httptest.NewServer(http.NotFoundHandler())
	defer audit.Close()
	req := httptest.NewRequest(http.MethodGet, "/directory/users?ids=user_alice", nil)
	req.Header.Set("Authorization", "Bearer bad-token")
	rec := httptest.NewRecorder()
	directoryGateway(t, authz, server, audit).Routes().ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("status=%d headers=%v body=%q", rec.Code, rec.Header(), rec.Body.String())
	}
}

func TestDirectoryUsers_MaximumPageIsOneAuthenticationBatchAndOneAuditEvent(t *testing.T) {
	ids := make([]string, 50)
	profiles := make([]map[string]string, 50)
	for i := range ids {
		ids[i] = fmt.Sprintf("user_%02d", i)
		profiles[i] = map[string]string{"id": ids[i], "display_name": fmt.Sprintf("User %02d", i)}
	}
	values := url.Values{}
	for _, id := range ids {
		values.Add("ids", id)
	}
	authCalls, auditCalls := 0, 0
	auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/auth/v1/verify" {
			_ = json.NewEncoder(w).Encode(map[string]any{"userId": "user_operator", "username": "operator", "roles": []string{"reader"}})
			return
		}
		if r.URL.Path != "/auth/v1/internal/users/profiles/resolve" {
			http.NotFound(w, r)
			return
		}
		authCalls++
		var request map[string][]string
		_ = json.NewDecoder(r.Body).Decode(&request)
		if !reflect.DeepEqual(request["ids"], ids) {
			t.Errorf("Authentication IDs mismatch: %v", request["ids"])
		}
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(map[string]any{"users": profiles})
	}))
	defer auth.Close()
	authz := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"allowed": true, "requires_approval": false, "decision_reason": "test"})
	}))
	defer authz.Close()
	audit := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auditCalls++
		var event map[string]any
		_ = json.NewDecoder(r.Body).Decode(&event)
		details, _ := event["details"].(map[string]any)
		if details["requested_count"] != "50" {
			t.Errorf("audit count %#v", details)
		}
	}))
	defer audit.Close()
	req := httptest.NewRequest(http.MethodGet, "/directory/users?"+values.Encode(), nil)
	req.Header.Set("Authorization", "Bearer verified-token")
	rec := httptest.NewRecorder()
	directoryGateway(t, authz, auth, audit).Routes().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || authCalls != 1 || auditCalls != 1 {
		t.Fatalf("status=%d Authentication calls=%d Audit calls=%d", rec.Code, authCalls, auditCalls)
	}
	var response map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &response)
	users, _ := response["users"].([]any)
	if len(users) != 50 {
		t.Fatalf("returned %d users", len(users))
	}
}
