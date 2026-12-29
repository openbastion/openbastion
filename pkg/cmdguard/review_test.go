package cmdguard

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/cmdpolicy"
	"github.com/openbastion/openbastion/pkg/cmdpolicy/judge"
	"github.com/openbastion/openbastion/pkg/proxycore"
)

// reviewDesk is the Session Broker: status is what a claim answers, and "granted" is answered once.
type reviewDesk struct {
	mu        sync.Mutex
	status    string
	askErr    error
	claimErr  error
	cancelErr error
	asked     []Review
	claims    int
	cancelled []string
	unbounded bool
	claiming  func() // called while a claim is on its way, out of the lock
}

func (d *reviewDesk) called(ctx context.Context) {
	if _, ok := ctx.Deadline(); !ok || ctx.Err() != nil {
		d.unbounded = true
	}
}

func (d *reviewDesk) RequestCommandReview(ctx context.Context, r Review) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.called(ctx)
	d.asked = append(d.asked, r)
	return d.askErr
}

func (d *reviewDesk) ClaimCommandReview(ctx context.Context, id, session string) (string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.called(ctx)
	d.claims++
	if d.claiming != nil {
		d.mu.Unlock()
		d.claiming()
		d.mu.Lock()
	}
	if last := d.asked[len(d.asked)-1]; last.ID != id || last.SessionID != session {
		return "", errors.New("another review")
	}
	if d.claimErr != nil {
		return "", d.claimErr
	}
	return d.status, nil
}

func (d *reviewDesk) CancelCommandReview(ctx context.Context, id, session, reason string) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.called(ctx)
	d.cancelled = append(d.cancelled, reason)
	return d.cancelErr
}

func (d *reviewDesk) set(change func(*reviewDesk)) {
	d.mu.Lock()
	defer d.mu.Unlock()
	change(d)
}

// rankedBench also gives each line a rank, from rank+1.
type rankedBench struct {
	*guardBench
	rank int64
	skip int64
}

func (b *rankedBench) RecordSequencedBatch(ctx context.Context, entries []proxycore.CommandEntry) (map[string]int64, error) {
	if err := b.RecordBatch(ctx, entries); err != nil {
		return nil, err
	}
	b.rank += int64(len(entries)) + b.skip
	return map[string]int64{"s1": b.rank}, nil
}

func newReviewBench(t *testing.T, p cmdpolicy.Policy) (*rankedBench, *reviewDesk, context.CancelFunc) {
	t.Helper()
	desk := &reviewDesk{status: ReviewPending}
	b := &rankedBench{guardBench: &guardBench{clock: time.Unix(1000, 0)}, rank: 10}
	b.tap = proxycore.NewRequiredRecordingTap(b, "s1")
	c := Session{SessionID: "s1", AccountID: "acc", Recorder: b.tap, Commands: Policy{Policy: p, Audit: b.guardBench, ActorID: "alice", Reviews: desk}}
	ctx, cut := context.WithCancel(context.Background())
	t.Cleanup(cut)
	var err error
	if b.guard, err = New(ctx, &b.operator, c); err != nil {
		t.Fatal(err)
	}
	b.guard.now = func() time.Time { return b.clock }
	b.guard.pause = func(d time.Duration) { b.clock = b.clock.Add(d) }
	b.guard.reviewEvery = time.Millisecond
	return b, desk, cut
}

// settled waits until the review is over, for the proxy and for the Session Broker.
func (b *rankedBench) settled(t *testing.T) {
	t.Helper()
	b.guard.lock.Lock()
	last := b.guard.last
	b.guard.lock.Unlock()
	select {
	case <-last:
	case <-time.After(10 * time.Second):
		t.Fatal("the review does not end")
	}
}

func (b *rankedBench) read(f func()) {
	b.guard.lock.Lock()
	defer b.guard.lock.Unlock()
	f()
}

func waitClaims(t *testing.T, d *reviewDesk, n int) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(time.Millisecond) {
		d.mu.Lock()
		reached := d.claims >= n
		d.mu.Unlock()
		if reached {
			return
		}
		if time.Now().After(end) {
			t.Fatal("nobody asks where the review stands")
		}
	}
}

var held = rules("allow", "review reboot", "deny halt", "alert passwd")

func TestReview_AnApprovedLineRunsOnceAndNothingTypedMeanwhile(t *testing.T) {
	b, desk, _ := newReviewBench(t, held)
	b.press(t, "id\r", "sudo rebo", "ot now", "\r")
	waitClaims(t, desk, 3)
	b.press(t, "halt\r", "x", "\x04", "\r")
	b.read(func() {
		if got := b.sent(); got != "id\rsudo reboot now" {
			t.Fatalf("before the decision, sent %q", got)
		}
		if said := b.operator.String(); !strings.Contains(said, "wants another person to approve") || strings.Contains(said, "now") {
			t.Errorf("the operator reads %q", said)
		}
	})
	desk.set(func(d *reviewDesk) { d.status = ReviewGranted })
	b.settled(t)
	if err := b.enter("ls\r", refusalQuiet/2); err != nil { // the end of what was typed while waiting
		t.Fatal(err)
	}
	b.press(t, "id\r")
	if got := b.sent(); got != "id\rsudo reboot now\rid\r" {
		t.Errorf("sent %q", got)
	}
	r := desk.asked[0]
	digest, _ := held.Digest()
	if len(desk.asked) != 1 || len(r.ID) != 32 || r != (Review{ID: r.ID, SessionID: "s1", Rule: 1, Program: "reboot", PolicySHA256: digest, FirstSequence: 12, LastSequence: 12}) {
		t.Errorf("asked %+v", desk.asked)
	}
	if len(b.events()) != 0 || len(desk.cancelled) != 0 || desk.unbounded {
		t.Errorf("events %q, cancelled %q, a call without a bound: %v", b.events(), desk.cancelled, desk.unbounded)
	}
}

func TestReview_ALineThatIsNotApprovedIsErased(t *testing.T) {
	for name, tc := range map[string]struct {
		prepare   func(*reviewDesk)
		limit     time.Duration
		reason    string
		cancelled []string
	}{
		"rejected":       {func(d *reviewDesk) { d.status = ReviewRejected }, 0, "review_rejected", nil},
		"expired":        {func(d *reviewDesk) { d.status = ReviewExpired }, 0, "review_expired", nil},
		"cancelled":      {func(d *reviewDesk) { d.status = ReviewCancelled }, 0, "review_cancelled", nil},
		"a word unknown": {func(d *reviewDesk) { d.status = "approved" }, 0, "review_cancelled", nil},
		"not opened":     {func(d *reviewDesk) { d.askErr = fmt.Errorf("%w: 409", ErrReviewRefused) }, 0, "review_unavailable", nil},
		"answer lost":    {func(d *reviewDesk) { d.askErr = errors.New("timeout") }, 0, "review_unavailable", []string{"answer_lost"}},
		"not found once lost": {func(d *reviewDesk) { d.askErr, d.cancelErr = errors.New("timeout"), ErrReviewRefused }, 0, "review_unavailable",
			[]string{"answer_lost", "answer_lost", "answer_lost"}},
		"not ours":        {func(d *reviewDesk) { d.claimErr = ErrReviewRefused }, 0, "review_unavailable", nil},
		"never an answer": {func(d *reviewDesk) { d.claimErr = errors.New("down") }, 50 * time.Millisecond, "review_expired", nil},
	} {
		t.Run(name, func(t *testing.T) {
			b, desk, _ := newReviewBench(t, held)
			desk.set(tc.prepare)
			if tc.limit > 0 {
				b.guard.reviewFor = tc.limit
			}
			b.press(t, "reboot", "\r")
			b.settled(t)
			if got := b.sent(); got != "reboot"+discarded {
				t.Errorf("sent %q", got)
			}
			if got := b.events(); len(got) != 1 || got[0] != "session.command_refused false 1 reboot"+tc.reason {
				t.Errorf("events %q", got)
			}
			if !slices.Equal(desk.cancelled, tc.cancelled) {
				t.Errorf("cancelled %q", desk.cancelled)
			}
			if !strings.Contains(b.operator.String(), "refused, nothing was run") {
				t.Errorf("the operator reads %q", b.operator.String())
			}
			b.press(t, "id\r")
			if !strings.HasSuffix(b.sent(), "id\r") {
				t.Errorf("the session does not go on: %q", b.sent())
			}
		})
	}
}

func TestReview_AClaimThatFailsIsTriedAgain(t *testing.T) {
	b, desk, _ := newReviewBench(t, held)
	desk.set(func(d *reviewDesk) { d.claimErr = errors.New("down") })
	b.press(t, "reboot\r")
	waitClaims(t, desk, 3)
	desk.set(func(d *reviewDesk) { d.claimErr, d.status = nil, ReviewGranted })
	b.settled(t)
	if got := b.sent(); got != "reboot\r" {
		t.Errorf("sent %q", got)
	}
}

// TestReview_CtrlCWhileTheDecisionIsOnItsWay has the approval that comes too late.
func TestReview_WhatGivesTheLineUp(t *testing.T) {
	for name, tc := range map[string]struct {
		act            func(*rankedBench, context.CancelFunc) error
		reason, audits string
		erased         bool
	}{
		"Ctrl-C":             {func(b *rankedBench, _ context.CancelFunc) error { return b.enter("abc\x03", time.Second) }, "operator_abandoned", "review_abandoned", true},
		"the input ends":     {func(b *rankedBench, _ context.CancelFunc) error { b.read(func() { b.guard.end(b) }); return nil }, "operator_abandoned", "review_abandoned", true},
		"the session ends":   {func(b *rankedBench, _ context.CancelFunc) error { b.guard.stop(); return nil }, "session_ended", "review_session_ended", false},
		"the session is cut": {func(b *rankedBench, cut context.CancelFunc) error { cut(); b.guard.stop(); return nil }, "session_ended", "review_session_ended", false},
	} {
		t.Run(name, func(t *testing.T) {
			b, desk, cut := newReviewBench(t, held)
			b.press(t, "reboot", "\r")
			waitClaims(t, desk, 1)
			if err := tc.act(b, cut); err != nil {
				t.Fatal(err)
			}
			b.settled(t)
			want := "reboot"
			if tc.erased {
				want += discarded
			}
			if got := b.sent(); got != want {
				t.Errorf("sent %q", got)
			}
			if !slices.Equal(desk.cancelled, []string{tc.reason}) || desk.unbounded {
				t.Errorf("cancelled %q, without a bound: %v", desk.cancelled, desk.unbounded)
			}
			// The recording holds the line as if it had run: it must say that it did not.
			var marks int
			b.read(func() {
				marks = strings.Count(strings.Join(b.journal, "\n"), "recorded [the line above was refused and not run: ")
			})
			if marks != 1 {
				t.Errorf("the recording says %d times that the line was not run", marks)
			}
			if got := b.events(); len(got) != 1 || got[0] != "session.command_refused false 1 reboot"+tc.audits {
				t.Errorf("events %q", got)
			}
		})
	}
}

// Cut while the approval is on its way: revoked means that nothing more runs (ADR-0018).
func TestReview_ACutSessionDoesNotSendAnApprovedLine(t *testing.T) {
	b, desk, cut := newReviewBench(t, held)
	b.press(t, "reboot\r")
	cut()
	desk.set(func(d *reviewDesk) { d.status = ReviewGranted })
	b.settled(t)
	if got := b.sent(); got != "" {
		t.Errorf("sent %q", got)
	}
}

// The decision and Ctrl-C cross each other: whoever gave the line up does not see it run.
func TestReview_CtrlCWhileTheDecisionIsOnItsWay(t *testing.T) {
	for _, status := range []string{ReviewGranted, ReviewRejected} {
		b, desk, _ := newReviewBench(t, held)
		desk.status = status
		desk.claiming = func() { b.press(t, "\x03") }
		b.press(t, "reboot\r")
		b.settled(t)
		if got := b.sent(); got != "" {
			t.Errorf("%s: sent %q", status, got)
		}
		if got := b.events(); len(got) != 1 || !strings.HasSuffix(got[0], "review_abandoned") {
			t.Errorf("%s: events %q", status, got)
		}
	}
}

// Given up while the proxy waits for its next question: the approval is not used.
func TestReview_ALineGivenUpIsNotClaimed(t *testing.T) {
	for range 50 {
		b, desk, _ := newReviewBench(t, held)
		b.guard.lock.Lock()
		h := &heldLine{review: Review{ID: "r", SessionID: "s1"}, over: make(chan struct{}), ended: reviewAbandoned}
		close(h.over)
		b.guard.lock.Unlock()
		b.guard.reviewEvery = time.Nanosecond
		b.guard.await(h, b)
		if desk.claims != 0 || !slices.Equal(desk.cancelled, []string{reviewAbandoned}) {
			t.Fatalf("%d claims, cancelled %q", desk.claims, desk.cancelled)
		}
	}
}

func TestRecordedBlock(t *testing.T) {
	line := func(change func(*proxycore.SubmittedLine)) proxycore.SubmittedLine {
		l := proxycore.SubmittedLine{Text: "reboot", Recorded: "reboot", Sequence: 3}
		change(&l)
		return l
	}
	for name, tc := range map[string]struct {
		line  proxycore.SubmittedLine
		exact bool
	}{
		"as it is":              {line(func(*proxycore.SubmittedLine) {}), true},
		"unfollowed":            {line(func(l *proxycore.SubmittedLine) { l.Unfollowed = true }), false},
		"truncated":             {line(func(l *proxycore.SubmittedLine) { l.Truncated = true }), false},
		"replacement character": {line(func(l *proxycore.SubmittedLine) { l.Text, l.Recorded = "a\ufffd", "a\ufffd" }), false},
		"another text":          {line(func(l *proxycore.SubmittedLine) { l.Recorded = "ls" }), false},
	} {
		var b recordedBlock
		if b.add(tc.line, false); b.exact != tc.exact {
			t.Errorf("%s: exact %v", name, b.exact)
		}
	}
}

func TestReview_CtrlCWithTheLineItself(t *testing.T) {
	b, desk, _ := newReviewBench(t, held)
	desk.status = ReviewGranted
	b.press(t, "reboot\rls\r\x03")
	b.settled(t)
	if got := b.sent(); got != "" || !slices.Equal(desk.cancelled, []string{"operator_abandoned"}) {
		t.Errorf("sent %q, cancelled %q", got, desk.cancelled)
	}
}

// The next review waits until the Session Broker knows that the previous one is over.
func TestReview_OneAtATime(t *testing.T) {
	b, desk, _ := newReviewBench(t, held)
	desk.cancelErr = errors.New("slow")
	b.press(t, "reboot\r", "\x03", "reboot\r")
	desk.set(func(d *reviewDesk) { d.status = ReviewGranted })
	b.settled(t)
	if len(desk.asked) != 2 || desk.asked[0].ID == desk.asked[1].ID || len(desk.cancelled) != 3 {
		t.Errorf("asked %d, cancelled %q", len(desk.asked), desk.cancelled)
	}
	if got := b.sent(); strings.Count(got, "reboot\r") != 1 {
		t.Errorf("sent %q", got)
	}
}

func TestReview_ASecretIsNotTypedWhileALineWaits(t *testing.T) {
	b, _, _ := newReviewBench(t, held)
	in := NewInput(b, b.guard, nil)
	b.press(t, "reboot\r")
	if err := in.TypeSecret(context.Background(), []byte("hunter2")); !errors.Is(err, proxycore.ErrSecretInjectionInvalid) {
		t.Errorf("the secret was typed: %v", err)
	}
	b.read(func() {
		if got := b.sent(); got != "" {
			t.Errorf("sent %q", got)
		}
	})
	b.guard.stop()
	b.settled(t)
}

// What somebody reads must be what runs, or nobody is asked.
func TestReview_WhatCannotBeShownIsRefusedAtOnce(t *testing.T) {
	long := strings.Repeat("ls\r", maxReviewedLines-1)
	for name, tc := range map[string]struct {
		prompt     string
		keys       []string
		skip       int64
		reason     string
		unreadable string
	}{
		"at a prompt for a secret": {prompt: "Password: ", keys: []string{"reboot\r"}, reason: "review_at_secret_prompt"},
		"hidden characters":        {keys: []string{"reboot \u202e#\r"}, unreadable: judge.UnreadableLetter},
		"a no-break space":         {keys: []string{"reboot; echo \u00a0\r"}, unreadable: judge.UnreadableLetter},
		"a computed name":          {keys: []string{"reboot; $X\r"}, unreadable: judge.UnreadableName},
		"an escaped blank":         {keys: []string{"reboot \\ \r"}, reason: "review_not_shown"},
		"a blank line":             {keys: []string{"if true; then\r", "\r", "reboot; fi\r"}, reason: "review_not_shown"},
		"an indentation":           {keys: []string{"if true; then\r", "  reboot; fi\r"}, reason: "review_not_shown"},
		"ranks that do not follow": {keys: []string{"if true; then\r", "reboot; fi\r"}, skip: 1, reason: "review_not_shown"},
		"too long":                 {keys: append(append([]string{"if true; then\r"}, strings.SplitAfter(long, "\r")...), "reboot; fi\r"), reason: "review_not_shown"},
	} {
		b, desk, _ := newReviewBench(t, held)
		b.skip = tc.skip
		_, _ = io.WriteString(b.tap.Output(), tc.prompt)
		b.press(t, tc.keys...)
		if len(desk.asked) != 0 || b.guard.held != nil {
			t.Errorf("%s: a review was asked for", name)
			continue
		}
		want := "session.command_refused false 1 reboot" + tc.reason
		if tc.unreadable != "" { // refused before anybody could be asked
			want = "session.command_refused false unreadable " + tc.unreadable
		}
		if got := b.events(); len(got) != 1 || got[0] != want {
			t.Errorf("%s: events %q", name, got)
		}
		if strings.Contains(b.sent(), "reboot") {
			t.Errorf("%s: sent %q", name, b.sent())
		}
	}
}

func TestReview_WithoutARankNobodyIsAsked(t *testing.T) {
	b, desk, _ := newReviewBench(t, held)
	b.rank = -1 // the recorder says 0, as if it said nothing
	b.press(t, "reboot\r")
	if b.guard.held != nil || len(desk.asked) != 0 || b.sent() != "" {
		t.Errorf("asked %+v, sent %q", desk.asked, b.sent())
	}
}

func TestReview_AConstructIsShownWhole(t *testing.T) {
	b, desk, _ := newReviewBench(t, held)
	desk.status = ReviewGranted
	b.press(t, "id\r", "if true; then\r", "ls\r", " reboot now; fi \x7f\r") // the leading blank makes it refused
	if len(desk.asked) != 0 {
		t.Fatalf("asked %+v", desk.asked)
	}
	b.press(t, "\r", "if true; then\r", "ls\r", "reboot; fi\r")
	b.settled(t)
	if len(desk.asked) != 1 || desk.asked[0].FirstSequence != 15 || desk.asked[0].LastSequence != 17 {
		t.Errorf("asked %+v", desk.asked)
	}
	if !strings.HasSuffix(b.sent(), "if true; then\rls\rreboot; fi\r") {
		t.Errorf("sent %q", b.sent())
	}
}

func TestReview_AMoreSevereRuleWins(t *testing.T) {
	b, desk, _ := newReviewBench(t, held)
	b.press(t, "reboot; halt\r")
	if len(desk.asked) != 0 || len(b.events()) != 1 || !strings.Contains(b.events()[0], "2 halt") {
		t.Errorf("asked %+v, events %q", desk.asked, b.events())
	}
}

// A corrected line is thrown away at the target and typed again (mayKeepMore), once approved.
func TestReview_ACorrectedLineIsTypedAgain(t *testing.T) {
	b, desk, _ := newReviewBench(t, held)
	desk.status = ReviewGranted
	b.press(t, "halt ", "\x15", "reboot", "\r")
	b.settled(t)
	if got := b.sent(); got != "halt \x15reboot"+discarded+"reboot\r" {
		t.Errorf("sent %q", got)
	}
}

// The line that is approved is the one that runs, whatever the target lost of it meanwhile.
func TestReview_AResizeWhileTheLineWaits(t *testing.T) {
	for _, resize := range []bool{false, true} {
		b, desk, _ := newReviewBench(t, held)
		in := NewInput(b, b.guard, nil)
		b.press(t, "reb", "oot now", "\r")
		waitClaims(t, desk, 1)
		want := "reboot now\r"
		if resize {
			_ = in.Resize(func() error { return nil })
			want = "reboot now" + erased + "reboot now\r"
		}
		desk.set(func(d *reviewDesk) { d.status = ReviewGranted })
		b.settled(t)
		b.read(func() {
			if got := b.sent(); got != want {
				t.Errorf("resized %t: sent %q, want %q", resize, got, want)
			}
		})
	}
}

// An approved line is sent whole before the terminal changes size.
func TestReview_AResizeWaitsForAnApprovedLine(t *testing.T) {
	b, desk, _ := newReviewBench(t, held)
	in := NewInput(b, b.guard, nil)
	resized := make(chan struct{})
	b.guard.lock.Lock()
	err := b.guard.write([]byte("reboot\r"), writerFunc(func(p []byte) (int, error) {
		go func() { _ = in.Resize(func() error { close(resized); return nil }) }()
		select {
		case <-resized:
			t.Error("the size changed while the line was being sent")
		case <-time.After(100 * time.Millisecond):
		}
		return b.Write(p)
	}))
	b.guard.lock.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	waitClaims(t, desk, 1)
	desk.set(func(d *reviewDesk) { d.status = ReviewGranted })
	select {
	case <-resized:
	case <-time.After(10 * time.Second):
		t.Fatal("the size never changed")
	}
	b.read(func() {
		if got := b.sent(); got != "reboot\r" {
			t.Errorf("sent %q", got)
		}
	})
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

func TestReview_ALineThatWaitsIsErasedWhenTheProxyLeaves(t *testing.T) {
	b, desk, _ := newReviewBench(t, held)
	in := NewInput(b, b.guard, nil)
	b.press(t, "reboot", "\r")
	waitClaims(t, desk, 1)
	first, last := in.Leave(b)
	<-first
	<-last
	b.settled(t)
	if got := b.sent(); got != "reboot"+discarded {
		t.Errorf("sent %q", got)
	}
	if got := b.events(); len(got) != 1 || !strings.Contains(got[0], "review_session_ended") {
		t.Errorf("audited %q", got)
	}
}

func TestReview_ASessionWithoutTheBrokerDoesNotStart(t *testing.T) {
	b := &guardBench{}
	c := Session{SessionID: "s1", AccountID: "acc", Recorder: proxycore.NewRequiredRecordingTap(b, "s1"), Commands: Policy{Policy: held, Audit: b, ActorID: "alice"}}
	if g, err := New(context.Background(), io.Discard, c); err == nil || g != nil {
		t.Errorf("%v %v", g, err)
	}
}
