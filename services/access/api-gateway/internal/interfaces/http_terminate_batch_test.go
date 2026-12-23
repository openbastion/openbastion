package interfaces

// POST /sessions/terminate (ADR-0224): what the Broker is told, what the batch costs, and what the
// Gateway adds to the Broker's answer.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/api-gateway/internal/application"
	gatewayinfra "github.com/openbastion/openbastion/services/access/api-gateway/internal/infrastructure"
)

type batchFixture struct {
	gw     *GatewayServer
	asked  []map[string]any
	answer func(ids []string) (int, string) // nil: everything is terminated
	now    time.Time
}

func batchAnswer(ids []string, outcome string) string {
	out := terminateBatchJSON{BatchID: "batch_1"}
	for _, id := range ids {
		out.Results = append(out.Results, terminateBatchResultJSON{id, outcome})
	}
	raw, _ := json.Marshal(out)
	return string(raw)
}

func newBatchFixture(t *testing.T, burst int) *batchFixture {
	t.Helper()
	f := &batchFixture{now: time.Date(2026, 12, 23, 9, 0, 0, 0, time.UTC)}
	broker := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		if r.Method != http.MethodPost || r.URL.String() != "/sessions/terminate" || json.Unmarshal(raw, &body) != nil {
			t.Errorf("the Broker saw %s %s %s", r.Method, r.URL, raw)
		}
		f.asked = append(f.asked, body)
		var ids []string
		for _, id := range body["sessionIds"].([]any) {
			ids = append(ids, id.(string))
		}
		code, answer := http.StatusOK, batchAnswer(ids, "terminated")
		if f.answer != nil {
			code, answer = f.answer(ids)
		}
		w.WriteHeader(code)
		_, _ = io.WriteString(w, answer)
	}))
	t.Cleanup(broker.Close)
	f.gw = NewGatewayServer(nil, nil, nil, "", broker.URL, "", "", "").
		WithSessionActionLimiter(application.NewSessionActionLimiter(burst, 6).WithClock(func() time.Time { return f.now }))
	return f
}

func (f *batchFixture) post(body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	f.gw.handleTerminateBatch(rec, httptest.NewRequest(http.MethodPost, "/sessions/terminate?callerId=u-cto", strings.NewReader(body)), identity{UserID: "u-alice", Roles: []string{"oncall"}})
	return rec
}

func batchOf(n int) string {
	ids := make([]string, n)
	for i := range ids {
		ids[i] = fmt.Sprintf("s%d", i)
	}
	raw, _ := json.Marshal(map[string]any{"sessionIds": ids, "reason": "incident 42, access cut"})
	return string(raw)
}

func TestTerminateBatch_TheBrokerIsToldWhoAsks_ByTheTokenAlone(t *testing.T) {
	f := newBatchFixture(t, 10)
	rec := f.post(batchOf(2))
	if rec.Code != 200 || rec.Header().Get("Cache-Control") != "no-store" || strings.TrimSpace(rec.Body.String()) != batchAnswer([]string{"s0", "s1"}, "terminated") {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	want := map[string]any{"sessionIds": []any{"s0", "s1"}, "reason": "incident 42, access cut", "callerId": "u-alice", "actorRoles": []any{"oncall"}}
	if len(f.asked) != 1 || fmt.Sprint(f.asked[0]) != fmt.Sprint(want) {
		t.Fatalf("the Broker was told %v", f.asked)
	}
}

func TestTerminateBatch_ABodyOutOfTheContractNeverReachesTheBroker(t *testing.T) {
	f := newBatchFixture(t, 1000)
	for name, body := range map[string]string{
		"a caller":      `{"sessionIds":["s1"],"reason":"incident 42","callerId":"u-cto"}`,
		"roles":         `{"sessionIds":["s1"],"reason":"incident 42","actorRoles":["platform-admin"]}`,
		"a filter":      `{"account":"acc_1","reason":"incident 42"}`,
		"no session":    batchOf(0),
		"51 sessions":   batchOf(51),
		"not JSON":      `sessionIds=s1`,
		"two documents": batchOf(1) + batchOf(1),
		"past 16 KiB":   `{"sessionIds":["s1"],"reason":"` + strings.Repeat("x", 17<<10) + `"}`,
	} {
		if rec := f.post(body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d", name, rec.Code)
		}
	}
	rec := httptest.NewRecorder()
	f.gw.handleTerminateBatch(rec, httptest.NewRequest(http.MethodGet, "/sessions/terminate", nil), identity{UserID: "u-alice"})
	if rec.Code != http.StatusMethodNotAllowed || len(f.asked) != 0 {
		t.Fatalf("GET: %d; the Broker was asked %d times", rec.Code, len(f.asked))
	}
}

// One token for each ten sessions begun: what is left of a bucket says what a batch took.
func TestTerminateBatch_CostsOneTokenForTenSessions(t *testing.T) {
	for n, cost := range map[int]int{1: 1, 10: 1, 11: 2, 20: 2, 50: 5} {
		f := newBatchFixture(t, 10)
		if rec := f.post(batchOf(n)); rec.Code != 200 {
			t.Fatalf("%d sessions: %d", n, rec.Code)
		}
		left := 0
		for f.gw.actionLimiter.Allow("u-alice") {
			left++
		}
		if left != 10-cost {
			t.Errorf("%d sessions cost %d tokens, want %d", n, 10-left, cost)
		}
	}
}

func TestTerminateBatch_WithoutEnoughBudgetNothingIsEnded_AndTheWaitIsTrue(t *testing.T) {
	f := newBatchFixture(t, 7)
	if rec := f.post(batchOf(50)); rec.Code != 200 {
		t.Fatal(rec.Code)
	}
	// Two tokens are left: one is taken before the body is read, four more are missing three.
	rec := f.post(batchOf(50))
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") != "40" || len(f.asked) != 1 {
		t.Fatalf("%d, Retry-After %q, the Broker was asked %d times", rec.Code, rec.Header().Get("Retry-After"), len(f.asked))
	}
	f.now = f.now.Add(39 * time.Second)
	if d := f.gw.actionLimiter.TakeN("u-alice", 5); d.Allowed {
		t.Fatal("the wait announced was too long")
	}
	f.now = f.now.Add(time.Second)
	if rec := f.post(batchOf(50)); rec.Code != 200 {
		t.Fatalf("after the wait announced: %d", rec.Code)
	}
}

// A setting of one action at once slows batches down; it does not forbid them.
func TestTerminateBatch_NeverCostsMoreThanTheBucketHolds(t *testing.T) {
	for _, burst := range []int{1, 3} {
		if rec := newBatchFixture(t, burst).post(batchOf(50)); rec.Code != 200 {
			t.Errorf("a burst of %d: %d", burst, rec.Code)
		}
	}
}

func TestTerminateBatch_TheBrokersAnswerIsNotBelievedOutOfShape(t *testing.T) {
	for name, tc := range map[string]struct {
		code   int
		answer string
		want   int
	}{
		"a refusal of the Broker":   {400, "invalid batch", 400},
		"a failure of the Broker":   {500, "dsn=secret", 503},
		"not JSON":                  {200, "ok", 502},
		"no batch":                  {200, `{"results":[{"sessionId":"s0","outcome":"terminated"},{"sessionId":"s1","outcome":"terminated"}]}`, 502},
		"one session is missing":    {200, batchAnswer([]string{"s0"}, "terminated"), 502},
		"another session":           {200, batchAnswer([]string{"s0", "s9"}, "terminated"), 502},
		"an outcome nobody defines": {200, batchAnswer([]string{"s0", "s1"}, "maybe"), 502},
	} {
		f := newBatchFixture(t, 10)
		f.answer = func([]string) (int, string) { return tc.code, tc.answer }
		if rec := f.post(batchOf(2)); rec.Code != tc.want || strings.Contains(rec.Body.String(), "secret") {
			t.Errorf("%s: %d %s, want %d", name, rec.Code, rec.Body, tc.want)
		}
	}
}

type oneFailingRevocation struct {
	gatewayinfra.SSHTerminalSessionStore
	fails string
	seen  chan string
}

func (s oneFailingRevocation) RevokeSession(ctx context.Context, id string) (uint64, error) {
	s.seen <- id
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if id == s.fails {
		return 0, errors.New("private Redis transport failure")
	}
	return s.SSHTerminalSessionStore.RevokeSession(ctx, id)
}

// Only the sessions ended lose their web terminals, and one that could not is not called terminated.
func TestTerminateBatch_TheWebTerminalsOfTheEndedSessionsAreRevoked(t *testing.T) {
	f := newBatchFixture(t, 10)
	store := oneFailingRevocation{gatewayinfra.NewSSHTerminalSessionRegistry(), "s1", make(chan string, 10)}
	f.gw.WithSSHTerminalSessionStore(store)
	closed := map[string]*bool{}
	for _, id := range []string{"s0", "s1", "s2"} {
		closed[id] = new(bool)
		f.gw.sshTerminalRelays.ObserveSession(id)
		if !f.gw.sshTerminalRelays.BindActive(id, "attach", 0, func() { *closed[id] = true }) {
			t.Fatal("could not register the relay")
		}
	}
	f.answer = func(ids []string) (int, string) {
		return 200, `{"batchId":"batch_1","results":[{"sessionId":"s0","outcome":"terminated"},{"sessionId":"s1","outcome":"terminated"},{"sessionId":"s2","outcome":"forbidden"}]}`
	}
	ctx, cancel := context.WithCancel(context.Background())
	answer := f.answer
	f.answer = func(ids []string) (int, string) { cancel(); return answer(ids) } // the client is gone
	rec := httptest.NewRecorder()
	f.gw.handleTerminateBatch(rec, httptest.NewRequest(http.MethodPost, "/sessions/terminate", strings.NewReader(batchOf(3))).WithContext(ctx), identity{UserID: "u-alice"})
	want := `{"batchId":"batch_1","results":[{"sessionId":"s0","outcome":"terminated"},{"sessionId":"s1","outcome":"revocation_pending"},{"sessionId":"s2","outcome":"forbidden"}]}`
	if rec.Code != 200 || strings.TrimSpace(rec.Body.String()) != want {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if len(store.seen) != 2 || !*closed["s0"] || !*closed["s1"] || *closed["s2"] {
		t.Fatalf("%d revocations; closed: s0 %t, s1 %t, s2 %t", len(store.seen), *closed["s0"], *closed["s1"], *closed["s2"])
	}
}
