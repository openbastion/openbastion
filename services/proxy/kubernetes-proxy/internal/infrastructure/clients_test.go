package infrastructure

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/proxycore"
)

// peer answers each request with the next of its answers, and keeps what it was sent.
type peer struct {
	*httptest.Server
	mu  sync.Mutex
	got []string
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
	entries := []proxycore.CommandEntry{{SessionID: "s1", Timestamp: time.Unix(1, 0).UTC(), Command: "id"}, {SessionID: "s1", Timestamp: time.Unix(2, 0).UTC(), Command: "ls"}}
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
		err := (&RecorderClient{BaseURL: p.URL, Client: &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}}).RecordBatch(context.Background(), entries)
		if (err == nil) != tc.ok || len(p.sent()) != tc.calls {
			t.Errorf("%s: %v after %d call(s)", name, err, len(p.sent()))
		}
		if want := `POST /recorder/v1/command-entries {"entries":[{"session_id":"s1","ts":"1970-01-01T00:00:01Z","command":"id"},{"session_id":"s1","ts":"1970-01-01T00:00:02Z","command":"ls"}],"request_id":"`; !strings.HasPrefix(p.sent()[0], want) {
			t.Errorf("%s: sent %s", name, p.sent()[0])
		}
		// Sent again, it is the same request to the byte (ADR-0245); the next batch is another one.
		if n := len(p.sent()); n > 1 && p.sent()[0] != p.sent()[1] {
			t.Errorf("%s: sent again as %s", name, p.sent()[1])
		}
		requests[p.sent()[0]] = true
	}
	if len(requests) != 6 {
		t.Errorf("%d request ids for 6 batches", len(requests))
	}
	// The rank by which a review names a line; without it the line is recorded all the same.
	for body, rank := range map[string]int64{`{"last_sequences":{"s1":7}}`: 7, "": 0, "<html>": 0} {
		if last, err := (&RecorderClient{BaseURL: answers(t, []int{202}, body).URL}).RecordSequencedBatch(context.Background(), entries); err != nil || last["s1"] != rank {
			t.Errorf("%q: %v %v", body, last, err)
		}
	}
	gone := answers(t, []int{202}, "")
	gone.Close()
	if err := (&RecorderClient{BaseURL: gone.URL}).RecordBatch(context.Background(), entries); err == nil {
		t.Error("nobody answers, and the lines are said recorded")
	}
	for status, ready := range map[int]bool{200: true, 503: false, 202: false} {
		p := answers(t, []int{status}, "")
		if err := (&RecorderClient{BaseURL: p.URL}).Ready(context.Background()); (err == nil) != ready || p.sent()[0] != "GET /readyz " {
			t.Errorf("%d: %v, %v", status, err, p.sent())
		}
	}
}

// ADR-0245: a line waits for a recorder that knows request ids, and for no other.
func TestRecorder_WaitsForARecorderThatKnowsRequestIDs(t *testing.T) {
	entries := []proxycore.CommandEntry{{SessionID: "s1", Command: "id"}}
	for name, tc := range map[string]struct {
		header  string
		asked   bool // the recorder answers when it is asked, and not only when the session began
		answers []int
		calls   int
		ok      bool
	}{
		"back at the fourth attempt": {"1", true, []int{503, 0, 502, 202}, 4, true},
		"known since the session":    {"1", false, []int{503, 0, 502, 202}, 4, true},
		"refused":                    {"1", true, []int{503, 409, 202}, 2, false},
		"an earlier recorder":        {"", true, []int{503, 503, 202}, 2, false},
	} {
		var bodies []string
		began := false
		p := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/readyz" {
				if began && !tc.asked {
					panic(http.ErrAbortHandler)
				}
				if tc.header != "" {
					w.Header().Set(proxycore.RequestIDsHeader, tc.header)
				}
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			body, _ := io.ReadAll(r.Body)
			bodies = append(bodies, string(body))
			if status := tc.answers[len(bodies)-1]; status != 0 {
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
		_, err := c.RecordPatiently(context.Background(), entries)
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

func TestVault_TakesAWholeCredentialOrNone(t *testing.T) {
	const whole = `{"credential_type":"kubernetes-token","credential_material":"czNjcjN0","target_host":"k:6443","kubernetes":{"pod":"web-0"}}`
	p := answers(t, []int{200}, whole)
	got, err := (&VaultClient{BaseURL: p.URL}).FetchCredential(context.Background(), "scope", "kubernetes-proxy")
	if err != nil || string(got.Material) != "s3cr3t" || got.Type != "kubernetes-token" || got.TargetHost != "k:6443" || string(got.TargetSpec) != `{"pod":"web-0"}` {
		t.Fatalf("%+v, %v", got, err)
	}
	if p.sent()[0] != `POST /vault/v1/fetch-credential {"scope_token":"scope","calling_proxy_id":"kubernetes-proxy"}` {
		t.Errorf("sent %s", p.sent()[0])
	}
	for name, tc := range map[string]struct {
		status int
		body   string
	}{
		"refused":       {403, whole},
		"no material":   {200, `{"credential_type":"kubernetes-token","target_host":"k:6443"}`},
		"unreadable":    {200, `{"credential_material":"czNjcjN0","target_host":5}`},
		"without bound": {200, whole + strings.Repeat(" ", maxCredentialResponse)},
	} {
		p := answers(t, []int{tc.status}, tc.body)
		if got, err := (&VaultClient{BaseURL: p.URL}).FetchCredential(context.Background(), "scope", "kubernetes-proxy"); err == nil || got.Material != nil {
			t.Errorf("%s: %+v, %v", name, got, err)
		} else if strings.Contains(err.Error(), "czNj") || strings.Contains(err.Error(), "s3cr3t") || strings.Contains(err.Error(), "scope") {
			t.Errorf("%s: the error tells %v", name, err)
		}
	}
}

func TestAudit_AnEventThatIsNotStoredIsAnError(t *testing.T) {
	ctx := context.Background()
	p := answers(t, []int{200}, "")
	c, pod := &AuditClient{BaseURL: p.URL}, map[string]string{"pod": "web-0"}
	for _, err := range []error{c.EmitEvent(ctx, "session.revoked", "session", "s1", true), c.AuditOpened(ctx, "s1", pod), c.AuditRefused(ctx, "s1", map[string]string{"reason": "node_access"}),
		c.AuditProcessMayRemain(ctx, "s1", pod), c.AuditTargetRefused(ctx, "s1", map[string]string{"category": "loopback"}), c.AuditTargetPolicy(ctx, nil),
		c.EmitEventWithDetails(ctx, "ann", "session.command_refused", "session", "s1", map[string]string{"rule": "1"}, false)} {
		if err != nil {
			t.Fatal(err)
		}
	}
	want := []string{
		`{"actor_id":"","action":"session.revoked","resource_type":"session","resource_id":"s1","success":true}`,
		`{"actor_id":"","action":"session.kubernetes_opened","resource_type":"session","resource_id":"s1","success":true,"details":{"pod":"web-0"}}`,
		`{"actor_id":"","action":"session.kubernetes_refused","resource_type":"session","resource_id":"s1","success":false,"details":{"reason":"node_access"}}`,
		`{"actor_id":"","action":"session.process_may_remain","resource_type":"session","resource_id":"s1","success":false,"details":{"pod":"web-0"}}`,
		`{"actor_id":"","action":"session.target_refused","resource_type":"session","resource_id":"s1","success":false,"details":{"category":"loopback"}}`,
		`{"actor_id":"","action":"proxy.target_policy_loaded","resource_type":"service","resource_id":"kubernetes-proxy","success":true}`,
		`{"actor_id":"ann","action":"session.command_refused","resource_type":"session","resource_id":"s1","success":false,"details":{"rule":"1"}}`,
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
