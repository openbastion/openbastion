package interfaces

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/openbastion/openbastion/pkg/cmdguard"
	"github.com/openbastion/openbastion/pkg/cmdpolicy"
	"github.com/openbastion/openbastion/pkg/proxycore"
)

func (a *auditor) EmitEventWithDetails(_ context.Context, actor, action, resourceType, id string, d map[string]string, success bool) error {
	time.Sleep(a.slow)
	return a.add(fmt.Sprintf("%s: %s of %s %s %t", actor, action, resourceType, id, success), map[string]string{"account": d["account_id"], "program": d["program"], "rule": d["rule"]})
}

// RecordSequencedBatch gives each line its rank.
func (r *recorder) RecordSequencedBatch(ctx context.Context, entries []proxycore.CommandEntry) (map[string]int64, error) {
	if err := r.RecordBatch(ctx, entries); err != nil {
		return nil, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	return map[string]int64{entries[0].SessionID: int64(len(r.lines))}, nil
}

// desk is the Session Broker's side of a review.
type desk struct {
	mu     sync.Mutex
	asked  []cmdguard.Review
	status string
}

func (d *desk) set(status string) { d.mu.Lock(); defer d.mu.Unlock(); d.status = status }
func (d *desk) requested() int    { d.mu.Lock(); defer d.mu.Unlock(); return len(d.asked) }
func (d *desk) RequestCommandReview(_ context.Context, r cmdguard.Review) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.asked = append(d.asked, r)
	return nil
}
func (d *desk) ClaimCommandReview(context.Context, string, string) (string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.status, nil
}
func (d *desk) CancelCommandReview(context.Context, string, string, string) error { return nil }

func policyOf(outcome cmdpolicy.Outcome) cmdpolicy.Policy {
	return cmdpolicy.Policy{Rules: []cmdpolicy.Rule{{Command: "reboot", Outcome: outcome}}, Otherwise: cmdpolicy.Allow}
}

func underPolicy(session string, p cmdpolicy.Policy) string {
	data, _ := json.Marshal(p)
	return fmt.Sprintf(`{"session_id":%q,"actor_id":"ann","protocol":"kubernetes","vault_scope_token":"scope","ttl_seconds":600,"account_id":"acc","command_policy":%s}`, session, data)
}

// openUnder is open, for a session under a command policy.
func (b *bench) openUnder(p cmdpolicy.Policy) *terminal {
	b.t.Helper()
	b.shells.Commands = b.audit
	status, body := b.post("/internal/v1/establish-session", underPolicy("s1", p))
	var out establishSessionResponse
	digest, _ := p.Digest()
	if status != 200 || json.Unmarshal([]byte(body), &out) != nil || out.CommandPolicySHA256 != digest {
		b.t.Fatalf("establish: %d %s", status, body)
	}
	term, err := b.attach(out.ConnectionTicket)
	if err != nil {
		b.t.Fatal(err)
	}
	term.see("/ # ")
	return term
}

// ADR-0238 §15 (c): the rules of ADR-0228, in a pod.
func TestCommands_ARefusedLineNeverLeaves(t *testing.T) {
	b := newBench(t)
	term := b.openUnder(policyOf(cmdpolicy.Deny))
	if !strings.Contains(term.got, "a command policy applies to this account") {
		t.Errorf("the operator is not told: %q", term.got)
	}
	term.typeIn("ls\r")
	term.see("ls\r")
	term.typeIn("reb")
	term.typeIn("oot now\r")
	term.see("refused, nothing was run")
	if got := b.cluster.Typed(); strings.Contains(strings.TrimPrefix(got, "ls\r"), "\r") {
		t.Errorf("typed %q", got)
	}
	if got := b.audit.all(); !strings.HasSuffix(got, "ann: session.command_refused of session s1 false account=acc program=reboot rule=1") {
		t.Errorf("audit %q", got)
	}
	if got := b.recorder.all(); !strings.Contains(got, "reboot now; [the line above was refused and not run") {
		t.Errorf("recorded %q", got)
	}
}

func TestCommands_AnAlertIsAuditedBeforeTheLineLeaves(t *testing.T) {
	b := newBench(t)
	term := b.openUnder(policyOf(cmdpolicy.Alert))
	if strings.Contains(term.got, "openbastion") {
		t.Errorf("the operator is told of a policy that refuses nothing: %q", term.got)
	}
	term.typeIn("reboot\r")
	term.see("reboot\r")
	if got := b.audit.all(); !strings.Contains(got, "ann: session.command_alerted of session s1 true account=acc program=reboot rule=1") {
		t.Errorf("audit %q", got)
	}
	b.audit.mu.Lock()
	b.audit.deaf = "ann: session.command_alerted of session s1 true"
	b.audit.mu.Unlock()
	term.typeIn("reboot\r")
	term.see("the audit does not answer")
	if got := b.cluster.Typed(); strings.Count(got, "\r") != 1 {
		t.Errorf("typed %q", got)
	}
}

func TestCommands_AReviewIsAskedAndWaitedFor(t *testing.T) {
	b, reviews := newBench(t), &desk{status: cmdguard.ReviewPending}
	b.shells.Reviews = reviews
	term := b.openUnder(policyOf(cmdpolicy.Review))
	term.typeIn("reboot\r")
	b.eventually("the review", func() bool { return reviews.requested() == 1 })
	if asked := reviews.asked[0]; asked.SessionID != "s1" || asked.Program != "reboot" || asked.LastSequence != 2 {
		t.Errorf("asked %+v", asked)
	}
	if got := b.cluster.Typed(); strings.Contains(got, "\r") {
		t.Fatalf("typed %q before the decision", got)
	}
	reviews.set(cmdguard.ReviewGranted)
	term.see("approved")
	b.eventually("the line", func() bool { return strings.HasSuffix(b.cluster.Typed(), "reboot\r") })
}

// What the operator left on the line is erased before the proxy types Ctrl-C and Ctrl-D: a shell that
// ignores the first could take the second for an Enter.
func TestCommands_TheLineLeftAtTheCutIsErased(t *testing.T) {
	b := newBench(t)
	b.cluster.Exec = func(ctx context.Context, conn *websocket.Conn) { b.cluster.Echo(ctx, conn, false) }
	term := b.openUnder(policyOf(cmdpolicy.Deny))
	term.typeIn("reboot")
	term.see("reboot")
	b.post("/internal/v1/revoke-session", `{"session_id":"s1","ttl_seconds":60}`)
	if got := term.end(); got != codeRevoked {
		t.Errorf("ended %q", got)
	}
	const erased = "\x15\x05\x15"
	if got := b.cluster.Typed(); !strings.HasPrefix(got, "reboot"+erased+"\x1a"+erased+"\x03\x04") {
		t.Errorf("typed %q", got)
	}
}

// The operator is told of the end once the audit has what did not run, and not much later if it does not answer.
func TestCommands_ALineHeldAtTheCutIsAudited(t *testing.T) {
	b, reviews := newBench(t), &desk{status: cmdguard.ReviewPending}
	b.audit.slow, b.shells.Reviews = 200*time.Millisecond, reviews
	term := b.openUnder(policyOf(cmdpolicy.Review))
	term.typeIn("reboot\r")
	b.eventually("the review", func() bool { return reviews.requested() == 1 })
	b.post("/internal/v1/revoke-session", `{"session_id":"s1","ttl_seconds":60}`)
	if got := term.end(); got != codeRevoked {
		t.Errorf("ended %q", got)
	}
	if got := b.audit.all(); !strings.Contains(got, "ann: session.command_refused of session s1 false") {
		t.Errorf("audit %q", got)
	}
	if got := b.cluster.Typed(); strings.Contains(got, "\r") {
		t.Errorf("typed %q", got)
	}
}

func TestWithin(t *testing.T) {
	started := time.Now()
	within(20*time.Millisecond, make(chan struct{}))
	if took := time.Since(started); took < 20*time.Millisecond || took > 5*time.Second {
		t.Errorf("waited %s", took)
	}
}

// Whatever was already on its way, nothing the operator typed leaves after the cut.
func TestTarget_TakesNothingAfterTheCut(t *testing.T) {
	ctx, cut := context.WithCancelCause(context.Background())
	var shell bytes.Buffer
	to := &target{ctx, &shell}
	if _, err := to.Write([]byte("ls\r")); err != nil {
		t.Fatal(err)
	}
	cut(proxycore.ErrSessionRevoked)
	if _, err := to.Write([]byte("reboot\r")); !errors.Is(err, proxycore.ErrSessionRevoked) || shell.String() != "ls\r" {
		t.Errorf("%v, typed %q", err, shell.String())
	}
	// What the cluster no longer takes is not the operator closing the tab.
	gone, lost := io.Pipe()
	_ = gone.Close()
	if _, err := (&target{context.Background(), lost}).Write([]byte("ls\r")); !errors.Is(err, errShell) {
		t.Errorf("a lost cluster: %v", err)
	}
}

// The shell of BusyBox loses what is typed when its terminal changes size.
func TestCommands_TheLineOfAResizeIsTypedAgain(t *testing.T) {
	b := newBench(t)
	term := b.openUnder(policyOf(cmdpolicy.Deny))
	term.typeIn("x")
	term.see("# x")
	if err := term.conn.Write(context.Background(), websocket.MessageText, []byte(`{"type":"resize","cols":133,"rows":44}`)); err != nil {
		t.Fatal(err)
	}
	term.see(`<{"Width":133,"Height":44}>`)
	term.typeIn("reboot\r")
	b.eventually("the line", func() bool { return b.cluster.Typed() == "x\x15\x05\x15xreboot\r" })
}

func TestCommands_APolicyThatCannotBeAppliedOpensNothing(t *testing.T) {
	b := newBench(t)
	deny, review := underPolicy("s1", policyOf(cmdpolicy.Deny)), underPolicy("s1", policyOf(cmdpolicy.Review))
	expect := func(name, body string, want int) {
		t.Helper()
		if status, got := b.post("/internal/v1/establish-session", body); status != want {
			t.Errorf("%s: %d %s, want %d", name, status, got, want)
		}
	}
	expect("no audit", deny, 503)
	b.shells.Commands = b.audit
	expect("a policy", deny, 200)
	expect("nobody to review", review, 503)
	b.shells.Reviews = &desk{}
	expect("a review", review, 200)
	expect("no account", strings.Replace(deny, `"acc"`, `""`, 1), 400)
	expect("an outcome nothing applies", strings.Replace(deny, "deny", "later", 1), 400)
	expect("a field nothing reads", strings.Replace(deny, `"rules"`, `"more":1,"rules"`, 1), 400)
	large := cmdpolicy.Policy{Otherwise: cmdpolicy.Allow}
	for i := range cmdpolicy.MaxRules {
		large.Rules = append(large.Rules, cmdpolicy.Rule{Command: fmt.Sprintf("c%02d ", i) + strings.Repeat("a", 190), Outcome: cmdpolicy.Deny})
	}
	expect("the largest policy", underPolicy("s1", large), 200)
}
