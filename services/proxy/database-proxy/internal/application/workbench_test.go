package application

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/pkg/workbench"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/domain"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/engine"
)

// journal is the order in which things happened, over the recorder, the target and the browser.
type journal struct {
	mu    sync.Mutex
	lines []string
}

func (j *journal) add(line string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.lines = append(j.lines, line)
}

func (j *journal) String() string {
	j.mu.Lock()
	defer j.mu.Unlock()
	return strings.Join(j.lines, " | ")
}

type recorder struct {
	*journal
	mu      sync.Mutex
	entries []Entry
	fail    func(Entry) error
	hold    chan struct{} // an entry waits until it is closed, or is given up
	ending  bool          // hold is for an outcome only
}

func (r *recorder) Record(ctx context.Context, e Entry) error {
	if ctx.Err() != nil { // as a request that never leaves
		return ctx.Err()
	}
	if r.hold != nil && (!r.ending || e.Outcome != nil) {
		r.add("waits")
		select {
		case <-r.hold:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if r.fail != nil {
		if err := r.fail(e); err != nil {
			return err
		}
	}
	r.mu.Lock()
	r.entries = append(r.entries, e)
	r.mu.Unlock()
	if e.Outcome != nil {
		r.add("outcome:" + e.Outcome.State)
	} else {
		r.add("statement:" + e.Statement)
	}
	return nil
}

// target runs "wait" until it is stopped, and knows BEGIN and ROLLBACK.
type target struct {
	*journal
	tx   string
	undo string
	lost bool
	left time.Duration // that the last statement was given
}

func (c *target) Execute(ctx context.Context, statement string, _ engine.Limits) engine.Answer {
	if until, ok := ctx.Deadline(); ok {
		c.left = time.Until(until)
	}
	if ctx.Err() != nil { // as every engine
		return engine.Answer{State: engine.StateRefused, Code: engine.CodeNotSent}
	}
	c.add("run:" + statement)
	switch statement {
	case "BEGIN":
		c.tx = engine.TransactionOpen
	case c.Undo():
		c.tx = engine.TransactionIdle
	case "wait":
		<-ctx.Done()
		return engine.Answer{State: engine.StateCancelled, Code: "57014"}
	case "die":
		c.lost = true
		return engine.Answer{State: engine.StateUnknown, Code: "connection_lost"}
	}
	return engine.Answer{State: engine.StateOK, Columns: []engine.Column{{Name: "c", Type: "text"}},
		Rows: [][]engine.Cell{{{Text: "canary-value"}, {Null: true}, {Text: "", Cut: true}, {Text: `"\x00"`, Quoted: true}}}, Next: "17", Affected: 1}
}
func (c *target) Transaction() string { return c.tx }
func (c *target) Undo() string {
	if c.undo != "" {
		return c.undo
	}
	return "ROLLBACK"
}
func (c *target) Explore(r workbench.Request) string {
	return "explore " + r.What + " " + r.Schema + " " + r.Relation
}
func (c *target) Version() string { return "1" }
func (c *target) Lost() bool      { return c.lost }
func (c *target) Close()          {}

type browser struct {
	*journal
	in  chan string
	out chan workbench.Result
}

func (b *browser) Read(ctx context.Context) ([]byte, error) {
	select {
	case m, ok := <-b.in:
		if !ok {
			return nil, io.EOF
		}
		return []byte(m), nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (b *browser) Write(_ context.Context, data []byte) error {
	var r workbench.Result
	if err := json.Unmarshal(data, &r); err != nil {
		return err
	}
	b.add("shown:" + r.State)
	b.out <- r
	return nil
}

type bench struct {
	*journal
	recorder *recorder
	target   *target
	browser  *browser
	work     *Workbench
	cancel   context.CancelCauseFunc
	ended    chan error
}

func open(t *testing.T, change func(*bench)) *bench {
	t.Helper()
	j := &journal{}
	b := &bench{journal: j, recorder: &recorder{journal: j}, target: &target{journal: j, tx: engine.TransactionIdle},
		browser: &browser{journal: j, in: make(chan string), out: make(chan workbench.Result, 16)}, ended: make(chan error, 1)}
	b.work = &Workbench{Settings: DefaultSettings(), Recorder: b.recorder, Memory: domain.NewMemory(resultMemory), Budgets: domain.NewBudgets(nil)}
	b.work.Budgets.Open("s1", time.Now().Add(time.Hour))
	if change != nil {
		change(b)
	}
	ctx, cancel := context.WithCancelCause(context.Background())
	b.cancel = cancel
	t.Cleanup(func() { cancel(nil) })
	go func() { b.ended <- b.work.Serve(ctx, b.browser, b.target, "s1") }()
	return b
}

func (b *bench) query(id, text string) {
	m, _ := json.Marshal(workbench.Request{Type: workbench.TypeQuery, ID: id, Text: text})
	b.browser.in <- string(m)
}

func (b *bench) result(t *testing.T) workbench.Result {
	t.Helper()
	select {
	case r := <-b.browser.out:
		return r
	case err := <-b.ended:
		b.ended <- err // still to be read
		select {
		case r := <-b.browser.out: // written before the end
			return r
		default:
			t.Fatalf("ended with %v; %s", err, b)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("no answer; %s", b)
	}
	return workbench.Result{}
}

func (b *bench) end(t *testing.T) error {
	t.Helper()
	select {
	case err := <-b.ended:
		return err
	case <-time.After(5 * time.Second):
		t.Fatalf("still serving; %s", b)
		return nil
	}
}

func (b *bench) waitFor(t *testing.T, line string) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !strings.Contains(b.String(), line); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("no %q in %s", line, b)
		}
	}
}

func TestServe_RecordsRunsRecordsThenShows(t *testing.T) {
	b := open(t, nil)
	b.query("q1", "SELECT 1")
	r := b.result(t)
	if got, want := b.String(), "statement:SELECT 1 | run:SELECT 1 | outcome:ok | shown:ok"; got != want {
		t.Fatalf("%s\nwant %s", got, want)
	}
	if r.ID != "q1" || r.RowCount != 1 || len(r.Rows) != 1 || *r.Rows[0][0] != "canary-value" || r.Rows[0][1] != nil || *r.Rows[0][2] != "" || len(r.Cut) != 1 || r.Cut[0] != [2]int{0, 2} || len(r.Quoted) != 1 || r.Quoted[0] != [2]int{0, 3} || r.Next != "17" {
		t.Fatalf("%+v", r)
	}
	e := b.recorder.entries
	if len(e) != 2 || e[0].Number < 1 || e[0].Number != e[1].Number || e[0].SessionID != "s1" || e[1].Statement != "" || e[1].Outcome.Rows != 1 {
		t.Fatalf("%+v", e)
	}
	b.query("q2", "SELECT 2")
	b.result(t)
	if b.recorder.entries[2].Number == e[0].Number {
		t.Fatal("two statements share a number")
	}
	close(b.browser.in)
	if err := b.end(t); err != nil {
		t.Fatal(err)
	}
}

// The attack ADR-0237 §8 is written against: the recorder is cut, and the operator goes on.
func TestServe_AStatementThatIsNotRecordedNeverReachesTheTarget(t *testing.T) {
	b := open(t, func(b *bench) { b.recorder.fail = func(Entry) error { return errors.New("down") } })
	b.query("q1", "SELECT 1")
	err := b.end(t)
	if !errors.Is(err, proxycore.ErrRecordingUnavailable) || EndCode(err) != EndRecordingLost || b.String() != "" {
		t.Fatalf("%v; %s", err, b)
	}
}

func TestServe_AResultWhoseOutcomeIsNotRecordedIsNotShown(t *testing.T) {
	b := open(t, func(b *bench) {
		b.recorder.fail = func(e Entry) error {
			if e.Outcome != nil {
				return errors.New("down")
			}
			return nil
		}
	})
	b.query("q1", "SELECT 1")
	if err := b.end(t); !errors.Is(err, proxycore.ErrRecordingUnavailable) || strings.Contains(b.String(), "shown") {
		t.Fatalf("%v; %s", err, b)
	}
}

func TestServe_CancelStopsTheStatementItNamesAndNoOther(t *testing.T) {
	b := open(t, nil)
	b.query("q1", "wait")
	b.waitFor(t, "run:wait")
	b.query("q2", "SELECT 2")
	if r := b.result(t); r.ID != "q2" || r.State != engine.StateRefused || r.Code != codeBusy {
		t.Fatalf("%+v", r)
	}
	b.browser.in <- `{"type":"cancel","id":"q2"}`
	select {
	case r := <-b.browser.out:
		t.Fatalf("the wrong name stopped it: %+v", r)
	case <-time.After(50 * time.Millisecond):
	}
	b.browser.in <- `{"type":"cancel","id":"q1"}`
	if r := b.result(t); r.ID != "q1" || r.State != engine.StateCancelled {
		t.Fatalf("%+v", r)
	}
	if strings.Contains(b.String(), "SELECT 2") {
		t.Fatalf("a refused statement was run or recorded: %s", b)
	}
}

// Whatever ends the session, what ran is stopped and its outcome is on the record before Serve returns.
func TestServe_TheEndOfTheSessionStopsAndRecords(t *testing.T) {
	for name, tt := range map[string]struct {
		end  func(*bench)
		code string
	}{
		"revoked":  {func(b *bench) { b.cancel(proxycore.ErrSessionRevoked) }, EndRevoked},
		"expired":  {func(b *bench) { b.cancel(proxycore.ErrSessionExpired) }, EndExpired},
		"stopping": {func(b *bench) { b.cancel(proxycore.ErrProxyStopping) }, EndStopping},
		"gone":     {func(b *bench) { close(b.browser.in) }, EndClosed},
		"forged":   {func(b *bench) { b.browser.in <- `{"type":"query","id":"q","text":"x","mode":"read_write"}` }, EndMalformed},
	} {
		t.Run(name, func(t *testing.T) {
			b := open(t, nil)
			b.query("q1", "wait")
			b.waitFor(t, "run:wait")
			tt.end(b)
			err := b.end(t)
			if EndCode(err) != tt.code || !strings.HasSuffix(b.String(), "outcome:cancelled") {
				t.Fatalf("%v (%s); %s", err, EndCode(err), b)
			}
		})
	}
}

func TestServe_AnIdleTransactionIsUndoneAndRecorded(t *testing.T) {
	b := open(t, func(b *bench) { b.work.Settings.IdleTransaction = 20 * time.Millisecond })
	b.query("q1", "BEGIN")
	if r := b.result(t); r.Transaction != engine.TransactionOpen {
		t.Fatalf("%+v", r)
	}
	if r := b.result(t); r.ID != "" || r.Transaction != engine.TransactionIdle {
		t.Fatalf("%+v", r)
	}
	if !strings.Contains(b.String(), "statement:ROLLBACK | run:ROLLBACK | outcome:ok") {
		t.Fatal(b)
	}
	time.Sleep(60 * time.Millisecond)
	if n := strings.Count(b.String(), "run:ROLLBACK"); n != 1 {
		t.Fatalf("%d rollbacks", n)
	}
}

// Each target has its own word for it.
func TestServe_AnIdleTransactionIsUndoneInTheWordsOfTheTarget(t *testing.T) {
	b := open(t, func(b *bench) { b.work.Settings.IdleTransaction, b.target.undo = 30*time.Millisecond, "DISCARD" })
	b.query("q1", "BEGIN")
	b.result(t)
	if r := b.result(t); r.ID != "" || !strings.Contains(b.String(), "statement:DISCARD | run:DISCARD | outcome:ok") {
		t.Fatal(b)
	}
}

func TestServe_ALostTargetIsShownThenEnds(t *testing.T) {
	b := open(t, nil)
	b.query("q1", "die")
	if r := b.result(t); r.State != engine.StateUnknown {
		t.Fatalf("%+v", r)
	}
	if err := b.end(t); EndCode(err) != EndTargetLost {
		t.Fatal(err)
	}
}

func TestServe_WhatIsRefusedIsNeitherRunNorRecorded(t *testing.T) {
	for name, tt := range map[string]struct {
		text, code string
		change     func(*bench)
	}{
		"too long": {strings.Repeat("x", workbench.MaxStatementBytes+1), codeTooLong, nil},
		"blank":    {" \n\t", codeNotText, nil},
		"nul":      {"SELECT '\x00'", codeNotText, nil},
		"budget":   {"SELECT 1", codeSessionBudget, func(b *bench) { b.work.Budgets = domain.NewBudgets(nil) }},
		"memory":   {"SELECT 1", codeNoMemory, func(b *bench) { b.work.Memory, b.work.Settings.MemoryWait = domain.NewMemory(1), time.Millisecond }},
	} {
		t.Run(name, func(t *testing.T) {
			b := open(t, tt.change)
			b.query("q1", tt.text)
			if r := b.result(t); r.State != engine.StateRefused || r.Code != tt.code || b.String() != "shown:refused" {
				t.Fatalf("%+v; %s", r, b)
			}
		})
	}
}

// The memory of a result is given back, whatever became of it.
func TestServe_TheMemoryOfAResultIsGivenBack(t *testing.T) {
	b := open(t, func(b *bench) { b.work.Settings.MemoryWait = 50 * time.Millisecond })
	for _, text := range []string{"SELECT 1", "SELECT 2", "SELECT 3"} {
		b.query("q", text)
		if r := b.result(t); r.State != engine.StateOK {
			t.Fatalf("%+v", r)
		}
	}
	b.query("q", "wait")
	b.waitFor(t, "run:wait")
	b.cancel(proxycore.ErrSessionRevoked)
	_ = b.end(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if _, err := b.work.Memory.Acquire(ctx, resultMemory); err != nil {
		t.Fatal(err)
	}
}

func TestServe_TheExplorerIsRecordedLikeAStatement(t *testing.T) {
	b := open(t, nil)
	b.browser.in <- `{"type":"explore","id":"e1","what":"columns","schema":"public","relation":"t"}`
	b.result(t)
	if !strings.HasPrefix(b.String(), "statement:explore columns public t | run:") {
		t.Fatal(b)
	}
}

func TestServe_ATimeoutStops(t *testing.T) {
	b := open(t, func(b *bench) { b.work.Settings.Timeout = 20 * time.Millisecond })
	b.query("q1", "wait")
	if r := b.result(t); r.State != engine.StateCancelled {
		t.Fatalf("%+v", r)
	}
}

func TestServe_TheTimeAskedIsWithinTheInstallations(t *testing.T) {
	b := open(t, func(b *bench) { b.work.Settings.MaxTimeout = 2 * time.Minute })
	b.browser.in <- `{"type":"query","id":"q1","text":"x","timeoutSeconds":900}`
	b.result(t)
	if b.target.left > 2*time.Minute || b.target.left < time.Minute {
		t.Fatalf("given %v", b.target.left)
	}
}

// A result is counted as it is sent: an escape would make six bytes of one.
func TestEncode_WritesOneByteForOne(t *testing.T) {
	if got, err := encode("<&>"); err != nil || string(got) != `"<&>"` {
		t.Fatalf("%s, %v", got, err)
	}
}

// ADR-0245: a statement waits for its recording. The wait takes nothing of the time it is given to run.
func TestServe_AStatementWaitsForItsRecording(t *testing.T) {
	b := open(t, func(b *bench) {
		b.recorder.hold = make(chan struct{})
		b.work.Settings.Timeout = 200 * time.Millisecond
	})
	b.query("q1", "SELECT 1")
	b.waitFor(t, "waits")
	time.Sleep(300 * time.Millisecond)
	if strings.Contains(b.String(), "run:") {
		t.Fatalf("it ran before it was recorded: %s", b)
	}
	close(b.recorder.hold)
	if r := b.result(t); r.State != engine.StateOK || b.target.left < 100*time.Millisecond {
		t.Errorf("%+v, with %v left; %s", r, b.target.left, b)
	}
}

// Stopped meanwhile, it never runs, the record says so, and the connection goes on.
func TestServe_AStatementStoppedWhileItWaitsNeverRuns(t *testing.T) {
	b := open(t, func(b *bench) { b.recorder.hold = make(chan struct{}) })
	b.query("q1", "DELETE FROM t")
	b.waitFor(t, "waits")
	b.browser.in <- `{"type":"cancel","id":"q1"}`
	b.query("q2", "SELECT 1") // read after the request to stop: that one has taken effect
	if r := b.result(t); r.ID != "q2" || r.Code != codeBusy {
		t.Fatalf("%+v", r)
	}
	close(b.recorder.hold)
	if r := b.result(t); r.ID != "q1" || r.State != engine.StateRefused || r.Code != engine.CodeNotSent {
		t.Fatalf("%+v", r)
	}
	b.query("q3", "SELECT 2")
	if r := b.result(t); r.State != engine.StateOK || strings.Contains(b.String(), "run:DELETE") || !strings.Contains(b.String(), "statement:DELETE FROM t | waits | outcome:refused") {
		t.Fatalf("%+v; %s", r, b)
	}
}

// The session ends meanwhile: it does not wait for the recorder, nothing runs, and the reason is its own.
func TestServe_ASessionThatEndsDoesNotWaitForTheRecorder(t *testing.T) {
	for name, end := range map[string]func(*bench) error{
		"revoked":          func(b *bench) error { b.cancel(proxycore.ErrSessionRevoked); return proxycore.ErrSessionRevoked },
		"the browser left": func(b *bench) error { close(b.browser.in); return nil },
	} {
		b := open(t, func(b *bench) { b.recorder.hold = make(chan struct{}) })
		b.query("q1", "DELETE FROM t")
		b.waitFor(t, "waits")
		started := time.Now()
		want := end(b)
		if err := b.end(t); !errors.Is(err, want) || time.Since(started) > 3*time.Second || strings.Contains(b.String(), "run:") {
			t.Errorf("%s: %v after %v; %s", name, err, time.Since(started), b)
		}
	}
}

// What ran is worth more than what waits: how it ended still has a few seconds, and that it could not be
// recorded is said, even of a session that ends for another reason.
func TestServe_ASessionThatEndsWaitsForTheOutcomeOfWhatRan(t *testing.T) {
	for name, recorded := range map[string]bool{"recorded late": true, "never recorded": false} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b := open(t, func(b *bench) {
				b.recorder.hold, b.recorder.ending = make(chan struct{}), true
				b.recorder.fail = func(e Entry) error {
					if e.Outcome != nil && !recorded {
						return errors.New("recorder down")
					}
					return nil
				}
			})
			b.query("q1", "wait")
			b.waitFor(t, "run:wait")
			b.cancel(proxycore.ErrSessionRevoked)
			b.waitFor(t, "waits")
			time.Sleep(statementGrace + 500*time.Millisecond)
			close(b.recorder.hold)
			want := proxycore.ErrSessionRevoked
			if !recorded {
				want = proxycore.ErrRecordingUnavailable
			}
			if err := b.end(t); !errors.Is(err, want) || strings.Contains(b.String(), "outcome:cancelled") != recorded {
				t.Errorf("%v; %s", err, b)
			}
		})
	}
}
