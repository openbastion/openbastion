package interfaces_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

// ADR-0251: who administers the hosts and who reads what happens there is the verified user.
func TestHosts_AreForwardedUnderTheVerifiedIdentity(t *testing.T) {
	const token = "tok-admin"
	authSrv := newFakeTokenVerifierServer(t, token, "user_admin", "admin1", []string{"ops"})
	defer authSrv.Close()
	broker := newCapturingSessionBroker(t)
	defer broker.srv.Close()
	var got *http.Request
	var body map[string]any
	telemetry := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, body = r, nil
		_ = json.NewDecoder(r.Body).Decode(&body)
	}))
	defer telemetry.Close()
	gateway := newTestGateway(t, authSrv.URL, broker.srv.URL, broker.srv.URL, "")
	call := func(method, path, sent, bearer string) *httptest.ResponseRecorder {
		got, body = nil, nil
		req := httptest.NewRequest(method, path, strings.NewReader(sent))
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		rec := httptest.NewRecorder()
		gateway.Routes().ServeHTTP(rec, req)
		return rec
	}
	for _, r := range [][2]string{{"GET", "/hosts"}, {"POST", "/hosts"}, {"POST", "/hosts/web/revocation"}, {"GET", "/host-events"}} {
		if rec := call(r[0], r[1], "{}", token); rec.Code != http.StatusNotImplemented {
			t.Errorf("%s %s without Host Telemetry: %d", r[0], r[1], rec.Code)
		}
	}
	gateway.WithHostTelemetryURL(telemetry.URL)

	call("GET", "/hosts?actorRoles=root", "", token)
	if got == nil || got.URL.Path != "/host-telemetry/v1/hosts" || got.URL.Query().Encode() != "actorRoles=ops" {
		t.Fatalf("%+v", got)
	}
	me := map[string]any{"actorId": "user_admin", "actorRoles": []any{"ops"}}
	for _, tc := range []struct {
		method, path, sent, to string
		more                   map[string]any
	}{
		{"POST", "/hosts", `{"name":"web","ActorID":"somebody","actor_roles":["root"]}`, "/hosts", map[string]any{"name": "web"}},
		{"POST", "/hosts/web/enrollment", `{"actorId":"x"}`, "/hosts/web/enrollment", nil},
		{"POST", "/hosts/web/revocation", "", "/hosts/web/revocation", nil},
		{"GET", "/host-events", "", "/events/search", nil},
		{"GET", "/host-events?host=web&kind=ssh.login&account=alice&address=2001:db8::1&origin=outside&limit=10&cursor=1.2&from=2027-01-01T00:00:00Z&to=2027-01-01T02:00:00%2B01:00", "", "/events/search",
			map[string]any{"host": "web", "kind": "ssh.login", "account": "alice", "address": "2001:db8::1", "origin": "outside", "limit": 10.0, "cursor": "1.2", "from": "2027-01-01T00:00:00Z", "to": "2027-01-01T02:00:00+01:00"}},
	} {
		rec := call(tc.method, tc.path, tc.sent, token)
		want := map[string]any{}
		for _, m := range []map[string]any{me, tc.more} {
			for k, v := range m {
				want[k] = v
			}
		}
		if got == nil || got.Method != "POST" || got.URL.Path != "/host-telemetry/v1"+tc.to || !reflect.DeepEqual(body, want) {
			t.Errorf("%s %s: %+v %v", tc.method, tc.path, got, body)
		}
		if rec.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s %s can be cached", tc.method, tc.path)
		}
	}
	for _, tc := range []struct {
		method, path, bearer string
		want                 int
	}{
		{"DELETE", "/hosts", token, 405}, {"GET", "/hosts/web/enrollment", token, 405}, {"POST", "/hosts/web/other", token, 404}, {"POST", "/host-events", token, 405},
		{"GET", "/hosts", "", 401}, {"POST", "/hosts/web/revocation", "", 401}, {"GET", "/host-events", "", 401},
		{"GET", "/host-events?actorId=root", token, 400}, {"GET", "/host-events?host=a&host=b", token, 400}, {"GET", "/host-events?host=", token, 400},
		{"GET", "/host-events?from=yesterday", token, 400}, {"GET", "/host-events?limit=0", token, 400}, {"GET", "/host-events?limit=x", token, 400},
	} {
		if rec := call(tc.method, tc.path, "{}", tc.bearer); rec.Code != tc.want || got != nil {
			t.Errorf("%s %s: %d, want %d; reached Host Telemetry: %t", tc.method, tc.path, rec.Code, tc.want, got != nil)
		}
	}
}
