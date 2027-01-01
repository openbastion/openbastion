package infrastructure

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/application"
)

// peer answers each request with the next of its answers, and keeps what it was sent.
type peer struct {
	*httptest.Server
	mu      sync.Mutex
	got     []string
	earlier bool // a recorder that does not know request ids
}

// sent is what the peer received so far. A connection cut without an answer leaves its handler running.
func (p *peer) sent() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.got)
}

func answers(t *testing.T, statuses []int, body string) *peer {
	p := &peer{}
	p.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		if r.URL.Path == "/readyz" && p.earlier {
			return // it says nothing of request ids
		}
		p.mu.Lock()
		p.got = append(p.got, r.Method+" "+r.URL.Path+" "+string(data))
		status := statuses[min(len(p.got), len(statuses))-1]
		p.mu.Unlock()
		if status == 0 { // answers nothing: the caller cannot know
			panic(http.ErrAbortHandler)
		}
		w.WriteHeader(status)
		_, _ = io.WriteString(w, body)
	}))
	t.Cleanup(p.Close)
	return p
}

func TestRecorder_SendsAgainOnlyWhatWasNotStored(t *testing.T) {
	entry := application.Entry{SessionID: "s1", At: time.Unix(1, 0).UTC(), Number: 3, Statement: "SELECT 1"}
	requests := map[string]bool{}
	for name, tc := range map[string]struct {
		statuses []int
		calls    int
		ok       bool
	}{
		"stored":              {[]int{202}, 1, true},
		"refused, then taken": {[]int{503, 202}, 2, true},
		"refused twice":       {[]int{503, 500, 202}, 2, false},
		"not a valid entry":   {[]int{400, 202}, 1, false},
		"the answer was lost": {[]int{0, 202}, 1, false},
		"not acknowledged":    {[]int{200}, 1, false},
	} {
		p := answers(t, tc.statuses, "")
		p.earlier = true
		err := (&RecorderClient{BaseURL: p.URL, Client: &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}}).Record(context.Background(), entry)
		if (err == nil) != tc.ok || len(p.sent()) != tc.calls {
			t.Errorf("%s: %v after %d call(s)", name, err, len(p.sent()))
		}
		// Sent again, it is the same request to the byte (ADR-0245); the next entry is another one.
		if n := len(p.sent()); n > 1 && p.sent()[0] != p.sent()[1] {
			t.Errorf("%s: %s, sent again as %s", name, p.sent()[0], p.sent()[1])
		}
		requests[p.sent()[0]] = true
	}
	if len(requests) != 6 {
		t.Errorf("%d request ids for 6 entries", len(requests))
	}
	gone := answers(t, []int{202}, "")
	gone.Close()
	if err := (&RecorderClient{BaseURL: gone.URL}).Record(context.Background(), entry); err == nil {
		t.Error("nobody answers, and the entry is said recorded")
	}

	p := answers(t, []int{202}, "")
	c := &RecorderClient{BaseURL: p.URL}
	_ = c.Record(context.Background(), entry)
	entry.Statement, entry.Outcome = "", &application.Outcome{State: "error", Took: 1500 * time.Millisecond, Rows: 2, Code: "42601"}
	_ = c.Record(context.Background(), entry)
	want := []string{
		`POST /recorder/v1/command-entries {"entries":[{"session_id":"s1","ts":"1970-01-01T00:00:01Z","command":"SELECT 1","kind":"statement","statement":3}],"request_id":"X"}`,
		`POST /recorder/v1/command-entries {"entries":[{"session_id":"s1","ts":"1970-01-01T00:00:01Z","command":"","kind":"outcome","statement":3,"outcome":{"state":"error","duration_ms":1500,"rows":2,"code":"42601"}}],"request_id":"X"}`,
	}
	sent := regexp.MustCompile(`"request_id":"[0-9a-f]{32}"`).ReplaceAllString(strings.Join(p.sent(), "\n"), `"request_id":"X"`)
	if sent != strings.Join(want, "\n") {
		t.Errorf("sent\n%s", sent)
	}
	if c.RecordBatch(context.Background(), nil) == nil {
		t.Error("a line of a shell was taken")
	}
}

// A recorder that knows request ids is waited for, whatever stopped the answer, unless it refuses (ADR-0245).
func TestRecorder_WaitsForARecorderThatKnowsRequestIDs(t *testing.T) {
	entry := application.Entry{SessionID: "s1", Number: 3, Statement: "SELECT 1"}
	for name, tc := range map[string]struct {
		asked    bool // the recorder answers when it is asked, and not only when the session began
		statuses []int
		calls    int
		ok       bool
	}{
		"back at the fourth attempt": {true, []int{503, 0, 502, 202}, 4, true},
		"known since the session":    {false, []int{503, 0, 502, 202}, 4, true},
		"refused":                    {true, []int{503, 409, 202}, 2, false},
	} {
		var bodies []string
		began := false
		p := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/readyz" {
				if began && !tc.asked {
					panic(http.ErrAbortHandler)
				}
				w.Header().Set(proxycore.RequestIDsHeader, "1")
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			body, _ := io.ReadAll(r.Body)
			bodies = append(bodies, string(body))
			if status := tc.statuses[len(bodies)-1]; status != 0 {
				w.WriteHeader(status)
				return
			}
			panic(http.ErrAbortHandler)
		}))
		c := &RecorderClient{BaseURL: p.URL, Client: &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}, Wait: 20 * time.Second}
		if !tc.asked {
			_ = c.Ready(context.Background())
		}
		began = true
		err := c.Record(context.Background(), entry)
		p.Close()
		if (err == nil) != tc.ok || len(bodies) != tc.calls {
			t.Errorf("%s: %v after %d call(s)", name, err, len(bodies))
		}
		for _, body := range bodies {
			if body != bodies[0] {
				t.Errorf("%s: another request was sent: %s", name, body)
			}
		}
	}
}

func TestRecorder_ReadyOnlyWhenItSaysSo(t *testing.T) {
	for status, ready := range map[int]bool{200: true, 503: false, 202: false} {
		p := answers(t, []int{status}, "")
		if err := (&RecorderClient{BaseURL: p.URL}).Ready(context.Background()); (err == nil) != ready || p.sent()[0] != "GET /readyz " {
			t.Errorf("%d: %v, %v", status, err, p.sent())
		}
	}
}

func TestVault_TakesAWholeCredentialOrNone(t *testing.T) {
	const whole = `{"credential_type":"password","credential_material":"czNjcjN0","target_host":"db:5432","target_user":"app","tls_certificate_sha256":"ab","target_domain":"db","database_name":"crm","database_mode":"read_only"}`
	p := answers(t, []int{200}, whole)
	got, err := (&VaultClient{BaseURL: p.URL}).FetchCredential(context.Background(), "scope", "database-proxy")
	if err != nil || string(got.Material) != "s3cr3t" || got.Type != "password" || got.TargetHost != "db:5432" || got.TargetUser != "app" || got.TLSCertificateSHA256 != "ab" ||
		got.TargetDomain != "db" || got.TargetDatabase != "crm" || got.DatabaseMode != "read_only" {
		t.Fatalf("%+v, %v", got, err)
	}
	if p.sent()[0] != `POST /vault/v1/fetch-credential {"scope_token":"scope","calling_proxy_id":"database-proxy"}` {
		t.Errorf("sent %s", p.sent()[0])
	}
	for name, tc := range map[string]struct {
		status int
		body   string
	}{
		"refused":       {403, whole},
		"no material":   {200, `{"credential_type":"password","target_host":"db:5432"}`},
		"unreadable":    {200, `{"credential_material":"czNjcjN0","target_host":5}`},
		"without bound": {200, whole + strings.Repeat(" ", maxCredentialResponse)},
	} {
		p := answers(t, []int{tc.status}, tc.body)
		if got, err := (&VaultClient{BaseURL: p.URL}).FetchCredential(context.Background(), "scope", "database-proxy"); err == nil || got.Material != nil {
			t.Errorf("%s: %+v, %v", name, got, err)
		} else if strings.Contains(err.Error(), "czNj") || strings.Contains(err.Error(), "s3cr3t") || strings.Contains(err.Error(), "scope") {
			t.Errorf("%s: the error tells %v", name, err)
		}
	}
}

// What a person can act upon has a code of its own (ADR-0240); any other refusal has none.
func TestVault_SaysWhyTheAccountOfASessionWasNotMade(t *testing.T) {
	fetch := func(status int, body string) error {
		_, err := (&VaultClient{BaseURL: answers(t, []int{status}, body).URL}).FetchCredential(context.Background(), "scope", "database-proxy")
		if err == nil || strings.Contains(err.Error(), "10.1.2.3") {
			t.Fatalf("%d %s: %v", status, body, err)
		}
		return err
	}
	var coded *proxycore.ScreenFailure
	for _, code := range []string{"session_account_failed", "session_accounts_pending", "session_accounts_limit"} {
		if err := fetch(409, `{"code":"`+code+`","error":"at 10.1.2.3"}`); !errors.As(err, &coded) || coded.Code != code {
			t.Errorf("%s: %v", code, err)
		}
	}
	if err := fetch(409, `{"code":"session_ended","error":"x"}`); !errors.Is(err, proxycore.ErrSessionRevoked) {
		t.Errorf("session_ended: %v", err)
	}
	for body, status := range map[string]int{`{"code":"session_account_failed"}`: 403, `{"code":"at 10.1.2.3"}`: 409, "session_account_failed": 409, `{"code":"session_ended"}`: 503} {
		if err := fetch(status, body); errors.As(err, &coded) || errors.Is(err, proxycore.ErrSessionRevoked) {
			t.Errorf("%d %s: %v", status, body, err)
		}
	}
	got, err := (&VaultClient{BaseURL: answers(t, []int{200}, `{"credential_type":"password","credential_material":"czNjcjN0","target_user":"ob_1","client_user":"app_ro"}`).URL}).FetchCredential(context.Background(), "scope", "database-proxy")
	if err != nil || got.TargetUser != "ob_1" || got.ClientUser != "app_ro" {
		t.Errorf("%+v, %v", got, err)
	}
}

func TestAudit_AnEventThatIsNotStoredIsAnError(t *testing.T) {
	ctx := context.Background()
	p := answers(t, []int{200}, "")
	c := &AuditClient{BaseURL: p.URL}
	for _, err := range []error{c.EmitEvent(ctx, "session.revoked", "session", "s1", true), c.AuditOpened(ctx, "s1", "postgresql", "read_only", ""),
		c.AuditOpened(ctx, "s1", "postgresql", "read_only", "native"), c.AuditIdentityRefused(ctx, "s1"),
		c.AuditTargetRefused(ctx, "s1", map[string]string{"rule": "loopback"}), c.AuditTargetPolicy(ctx, nil)} {
		if err != nil {
			t.Fatal(err)
		}
	}
	want := []string{
		`{"actor_id":"","action":"session.revoked","resource_type":"session","resource_id":"s1","success":true}`,
		`{"actor_id":"","action":"session.database_opened","resource_type":"session","resource_id":"s1","success":true,"details":{"mode":"read_only","protocol":"postgresql"}}`,
		`{"actor_id":"","action":"session.database_opened","resource_type":"session","resource_id":"s1","success":true,"details":{"client":"native","mode":"read_only","protocol":"postgresql"}}`,
		`{"actor_id":"","action":"session.database_identity_refused","resource_type":"session","resource_id":"s1","success":false}`,
		`{"actor_id":"","action":"session.target_refused","resource_type":"session","resource_id":"s1","success":false,"details":{"rule":"loopback"}}`,
		`{"actor_id":"","action":"proxy.target_policy_loaded","resource_type":"service","resource_id":"database-proxy","success":true}`,
	}
	for i, body := range want {
		if p.sent()[i] != "POST /audit/v1/emit-event "+body {
			t.Errorf("sent %s", p.sent()[i])
		}
	}
	for _, status := range []int{503, 202, 403} {
		if (&AuditClient{BaseURL: answers(t, []int{status}, "").URL}).EmitEvent(ctx, "a", "session", "s1", true) == nil {
			t.Errorf("%d was taken for a stored event", status)
		}
	}
}
