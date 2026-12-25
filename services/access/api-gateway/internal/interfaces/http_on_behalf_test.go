package interfaces

// POST /sessions/on-behalf (ADR-0207): what the Broker is told, by whom, and what a body may not say.

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/api-gateway/internal/application"
)

const onBehalfBody = `{"targetAccountId":"acc1","protocol":"ssh","onBehalfOf":"u_dylan","justification":"vendor visit on site","ticket":"CHG0001234","durationMinutes":30}`

type onBehalfFixture struct {
	gw     *GatewayServer
	asked  []string // "METHOD path body"
	code   int
	answer string
}

func newOnBehalfFixture(t *testing.T, burst int) *onBehalfFixture {
	t.Helper()
	f := &onBehalfFixture{code: http.StatusCreated, answer: `{"id":"s1","requestedBy":"u-admin","onBehalfOf":"u_dylan"}`}
	broker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		f.asked = append(f.asked, r.Method+" "+r.URL.String()+" "+string(raw))
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(f.code)
		_, _ = io.WriteString(w, f.answer)
	}))
	t.Cleanup(broker.Close)
	f.gw = NewGatewayServer(nil, nil, nil, "", broker.URL, "", "", "").WithSessionRequestLimiter(application.NewSessionRequestLimiter(burst, 1))
	return f
}

func (f *onBehalfFixture) send(method, path, body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	handle := f.gw.handleOnBehalf
	if strings.HasPrefix(path, "/sessions?") || path == "/sessions" {
		handle = f.gw.handleSessionsCollection
	}
	handle(rec, httptest.NewRequest(method, path, strings.NewReader(body)), identity{UserID: "u-admin", Roles: []string{"ops"}})
	return rec
}

func TestOnBehalf_TheAdministratorIsTheTokens(t *testing.T) {
	f := newOnBehalfFixture(t, 10)
	rec := f.send(http.MethodPost, "/sessions/on-behalf?requestedBy=u-cto", onBehalfBody)
	if rec.Code != http.StatusCreated || rec.Body.String() != f.answer || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("%d %s %v", rec.Code, rec.Body, rec.Header())
	}
	want := "POST /sessions/on-behalf " + strings.TrimSuffix(onBehalfBody, "}") + `,"requestedBy":"u-admin","actorRoles":["ops"]}`
	if len(f.asked) != 1 || f.asked[0] != want {
		t.Fatalf("the Broker was asked %q, want %q", f.asked, want)
	}
	f.send(http.MethodPost, "/sessions/on-behalf", strings.Replace(onBehalfBody, `,"durationMinutes":30`, "", 1))
	if strings.Contains(f.asked[1], "durationMinutes") {
		t.Errorf("a length nobody gave: %s", f.asked[1])
	}
}

func TestOnBehalf_ABodyThatSaysAnythingElseIsRefused(t *testing.T) {
	for name, body := range map[string]string{
		"who asks":         `{"requestedBy":"u-cto",` + onBehalfBody[1:],
		"who asks, folded": `{"REQUESTEDBY":"u-cto",` + onBehalfBody[1:],
		"their roles":      `{"actorRoles":["platform-admin"],` + onBehalfBody[1:],
		"a holder":         `{"holder":"u-cto",` + onBehalfBody[1:],
		"a break-glass":    `{"breakGlass":true,` + onBehalfBody[1:],
		"several people":   strings.Replace(onBehalfBody, `"u_dylan"`, `["u_dylan"]`, 1),
		"a length in text": strings.Replace(onBehalfBody, "30", `"30"`, 1),
		"two bodies":       onBehalfBody + onBehalfBody,
		"past the bound":   onBehalfBody + strings.Repeat(" ", maxOnBehalfBytes),
		"nothing":          "",
	} {
		f := newOnBehalfFixture(t, 10)
		rec := f.send(http.MethodPost, "/sessions/on-behalf", body)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), `"code":"invalid_request"`) || len(f.asked) != 0 {
			t.Errorf("%s: %d %s, the Broker was asked %q", name, rec.Code, rec.Body, f.asked)
		}
	}
	f := newOnBehalfFixture(t, 10)
	if rec := f.send(http.MethodGet, "/sessions/on-behalf", ""); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET: %d", rec.Code)
	}
}

// The field is refused where an earlier Broker ignored it and opened the session to the caller.
func TestSessions_ABeneficiaryIsRefused(t *testing.T) {
	for _, name := range []string{"onBehalfOf", "onbehalfof", "OnBehalfOf", "onBehalfO\\u0066", "onBehal\\u0066Of"} {
		f := newOnBehalfFixture(t, 10)
		if rec := f.send(http.MethodPost, "/sessions", `{"targetAccountId":"acc1","protocol":"ssh","`+name+`":null}`); rec.Code != http.StatusBadRequest || len(f.asked) != 0 {
			t.Errorf("%s: %d %s, the Broker was asked %q", name, rec.Code, rec.Body, f.asked)
		}
	}
	f := newOnBehalfFixture(t, 10)
	if rec := f.send(http.MethodPost, "/sessions", `{"targetAccountId":"acc1","protocol":"ssh"}`); rec.Code != http.StatusCreated {
		t.Errorf("an ordinary request: %d %s", rec.Code, rec.Body)
	}
}

func TestOnBehalf_ItIsChargedToTheBudgetOfSessionRequests(t *testing.T) {
	f := newOnBehalfFixture(t, 1)
	if rec := f.send(http.MethodPost, "/sessions/on-behalf", onBehalfBody); rec.Code != http.StatusCreated {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	for _, path := range []string{"/sessions/on-behalf", "/sessions"} {
		if rec := f.send(http.MethodPost, path, onBehalfBody); rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" {
			t.Errorf("%s: %d %s", path, rec.Code, rec.Body)
		}
	}
	if len(f.asked) != 1 {
		t.Errorf("the Broker was asked %d times", len(f.asked))
	}
}

// A refusal is relayed with its code; a dependency's failure says nothing of itself.
func TestOnBehalf_TheBrokersRefusalIsRelayed(t *testing.T) {
	f := newOnBehalfFixture(t, 10)
	for _, code := range []int{400, 403, 404, 409} {
		f.code, f.answer = code, `{"code":"beneficiary_not_eligible","message":"no"}`
		rec := f.send(http.MethodPost, "/sessions/on-behalf", onBehalfBody)
		if rec.Code != code || rec.Body.String() != f.answer || rec.Header().Get("Content-Type") != "application/json" {
			t.Errorf("%d %s %v", rec.Code, rec.Body, rec.Header())
		}
	}
	f.code, f.answer = 503, `{"code":"unavailable","message":"at 10.0.0.4"}`
	if rec := f.send(http.MethodPost, "/sessions/on-behalf", onBehalfBody); rec.Code != 503 || strings.Contains(rec.Body.String(), "10.0.0.4") {
		t.Errorf("%d %s", rec.Code, rec.Body)
	}
}

func TestOnBehalf_NeedsAToken(t *testing.T) {
	f := newOnBehalfFixture(t, 10)
	f.gw.requestLimiter = application.NewRateLimiter(100, time.Minute)
	rec := httptest.NewRecorder()
	f.gw.Routes().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/sessions/on-behalf", strings.NewReader(onBehalfBody)))
	if rec.Code != http.StatusUnauthorized || len(f.asked) != 0 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}
