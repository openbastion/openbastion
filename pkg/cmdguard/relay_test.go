package cmdguard

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/cmdpolicy"
	"github.com/openbastion/openbastion/pkg/proxycore"
)

// waitBench is a relay from an operator to a target, over a real Recording Tap whose recorder is away.
type waitBench struct {
	mu       sync.Mutex
	recorded []string
	target   bytes.Buffer
	screen   bytes.Buffer

	back   chan struct{} // closed when the recorder is back
	keys   *io.PipeWriter
	left   chan struct{}
	cut    context.CancelFunc
	result chan error
}

func (b *waitBench) RecordBatch(ctx context.Context, entries []proxycore.CommandEntry) error {
	_, err := b.RecordPatiently(ctx, entries)
	return err
}

func (b *waitBench) RecordPatiently(ctx context.Context, entries []proxycore.CommandEntry) (map[string]int64, error) {
	b.mu.Lock()
	back := b.back
	b.mu.Unlock()
	select {
	case <-back:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, e := range entries {
		b.recorded = append(b.recorded, e.Command)
	}
	return nil, nil
}

func (b *waitBench) EmitEventWithDetails(context.Context, string, string, string, string, map[string]string, bool) error {
	return nil
}

type locked struct {
	mu *sync.Mutex
	w  *bytes.Buffer
}

func (l locked) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}

func newWaitBench(t *testing.T, policy *cmdpolicy.Policy) *waitBench {
	t.Helper()
	b := &waitBench{back: make(chan struct{}), left: make(chan struct{}), result: make(chan error, 1)}
	tap := proxycore.NewRequiredRecordingTap(b, "s1")
	ctx, cut := context.WithCancel(context.Background())
	b.cut = cut
	t.Cleanup(cut)
	screen := locked{&b.mu, &b.screen}
	var guard *Guard
	if policy != nil {
		var err error
		if guard, err = New(ctx, screen, Session{SessionID: "s1", AccountID: "acc", Recorder: tap, Commands: Policy{Policy: *policy, Audit: b, ActorID: "alice"}}); err != nil {
			t.Fatal(err)
		}
	}
	source, keys := io.Pipe()
	b.keys = keys
	t.Cleanup(func() { _ = keys.Close() })
	input := NewInput(locked{&b.mu, &b.target}, guard, tap)
	go func() { b.result <- input.Relay(ctx, source, screen, b.left) }()
	return b
}

func (b *waitBench) press(t *testing.T, keys string) {
	t.Helper()
	if _, err := io.WriteString(b.keys, keys); err != nil {
		t.Fatal(err)
	}
}

func (b *waitBench) recorderBack() { close(b.back) }

func (b *waitBench) see(what *bytes.Buffer) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return what.String()
}

func (b *waitBench) lines() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.recorded)
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(6 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("not seen in 6 s: %s", what)
		}
	}
}

func blocking() *cmdpolicy.Policy { p := rules(cmdpolicy.Allow, "deny reboot"); return &p }

func alerting() *cmdpolicy.Policy { p := rules(cmdpolicy.Allow, "alert reboot"); return &p }

func TestRelay_ALineWaitsForTheRecorderThenRunsOnce(t *testing.T) {
	for name, policy := range map[string]*cmdpolicy.Policy{"no policy": nil, "a policy": blocking()} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b := newWaitBench(t, policy)
			b.press(t, "id")
			b.press(t, "\r")
			eventually(t, "the notice", func() bool { return strings.Contains(b.see(&b.screen), "Ctrl-C gives it up") })
			if got := b.see(&b.target); strings.Contains(got, "\r") {
				t.Fatalf("sent before it was recorded: %q", got)
			}
			b.press(t, "rm -rf /srv\r") // ignored: it must not leave later
			time.Sleep(2 * waitPoll)
			b.recorderBack()
			eventually(t, "the line at the target", func() bool { return strings.HasSuffix(b.see(&b.target), "\r") })
			b.press(t, "ls\r")
			eventually(t, "the next line", func() bool { return b.see(&b.target) == "id\rls\r" })
			if got := b.lines(); !slices.Equal(got, []string{"id", "ls"}) {
				t.Errorf("recorded %q", got)
			}
			if n := strings.Count(b.see(&b.screen), "Ctrl-C gives it up"); n != 1 {
				t.Errorf("told %d times", n)
			}
		})
	}
}

// Typed ahead of an ordinary recording, or of a pause too short to be told of: kept, in order.
func TestRelay_KeepsWhatIsTypedBeforeTheNotice(t *testing.T) {
	b := newWaitBench(t, nil)
	b.press(t, "sleep 9\r")
	b.press(t, "\x03")
	b.press(t, "ls\r")
	time.Sleep(waitOrdinary / 5)
	b.recorderBack()
	eventually(t, "everything, in order", func() bool { return b.see(&b.target) == "sleep 9\r\x03ls\r" })
}

func TestRelay_CtrlCGivesTheLineUpAndKeepsTheSession(t *testing.T) {
	for name, tc := range map[string]struct {
		policy *cmdpolicy.Policy
		after  time.Duration
		erased string // how the target loses the beginning of the line
	}{
		"no policy, after the notice":  {nil, waitNotice + 3*waitPoll, "\x03"},
		"no policy, before the notice": {nil, 0, "\x03"},
		"a policy that refuses":        {blocking(), waitNotice + 3*waitPoll, "\x15\x05\x15\x1a\x15\x05\x15"},
		"a policy that signals":        {alerting(), waitNotice + 3*waitPoll, "\x15\x05\x15\x1a\x15\x05\x15"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b := newWaitBench(t, tc.policy)
			b.press(t, "rm -rf /srv")
			b.press(t, "\r")
			time.Sleep(tc.after)
			b.press(t, "\x03")
			eventually(t, "the answer to Ctrl-C", func() bool { return strings.Contains(b.see(&b.screen), "given up, nothing was run") })
			if got := b.see(&b.target); got != "rm -rf /srv"+tc.erased {
				t.Fatalf("the target has %q", got)
			}
			b.recorderBack()
			time.Sleep(2 * refusalQuiet)
			b.press(t, "id\r")
			eventually(t, "the next line", func() bool { return strings.HasSuffix(b.see(&b.target), "id\r") })
			if got := b.lines(); !slices.Equal(got, []string{"[given up before it was recorded, and not run: rm -rf /srv]", "id"}) {
				t.Errorf("recorded %q", got)
			}
			if strings.Count(b.see(&b.target), "\r") != 1 {
				t.Errorf("the target has %q", b.see(&b.target))
			}
		})
	}
}

// In a construct, or at a prompt for a secret, there is a program to interrupt and no line to erase.
func TestRelay_CtrlCInAConstructOrAtAPromptInterrupts(t *testing.T) {
	for typed, line := range map[string]proxycore.SubmittedLine{"if true\r": {Text: "then"}, "sudo id\r": {Text: "hunter2", Secret: true}} {
		b := newGuardBench(t, *blocking())
		b.press(t, typed)
		b.journal = nil
		if err := b.guard.givenUp(line, b); err != nil || b.sent() != "\x03" {
			t.Errorf("%+v: %v, sent %q", line, err, b.sent())
		}
	}
}

func TestRelay_ALineThatWaitsNeverRunsOnceItsSessionIsOver(t *testing.T) {
	for name, end := range map[string]func(*testing.T, *waitBench){
		"the session is cut":        func(_ *testing.T, b *waitBench) { b.cut() },
		"the operator left":         func(_ *testing.T, b *waitBench) { close(b.left) },
		"the terminal is closed":    func(_ *testing.T, b *waitBench) { _ = b.keys.CloseWithError(errors.New("closed")) },
		"the input ends, then left": func(_ *testing.T, b *waitBench) { _ = b.keys.Close(); close(b.left) },
	} {
		for policyName, policy := range map[string]*cmdpolicy.Policy{"no policy": nil, "a policy": blocking()} {
			t.Run(name+", "+policyName, func(t *testing.T) {
				t.Parallel()
				b := newWaitBench(t, policy)
				b.press(t, "reboot now\r")
				time.Sleep(waitPoll)
				end(t, b)
				if name == "the operator left" {
					eventually(t, "the line given up", func() bool { return strings.Contains(b.see(&b.screen), "given up") })
					_ = b.keys.Close()
				}
				select {
				case <-b.result:
				case <-time.After(3 * time.Second):
					t.Fatal("the relay goes on")
				}
				b.recorderBack()
				time.Sleep(3 * waitPoll)
				if got := b.see(&b.target); strings.Contains(got, "\r") {
					t.Errorf("the target has %q", got)
				}
				if got := b.lines(); name != "the session is cut" && !slices.Equal(got, []string{"[given up before it was recorded, and not run: reboot now]"}) {
					t.Errorf("recorded %q", got)
				}
			})
		}
	}
}

// `echo id | ssh …`: the input is over, somebody still waits for the output.
func TestRelay_TheEndOfTheInputDoesNotGiveTheLineUp(t *testing.T) {
	b := newWaitBench(t, nil)
	b.press(t, "id\r")
	_ = b.keys.Close()
	time.Sleep(waitOrdinary + 3*waitPoll)
	b.recorderBack()
	if err := <-b.result; err != io.EOF || b.see(&b.target) != "id\r" {
		t.Errorf("%v, the target has %q", err, b.see(&b.target))
	}
}

func TestRelay_ReadsNoMoreThanItsLimitAhead(t *testing.T) {
	b := newWaitBench(t, nil)
	b.press(t, "id\r")
	begun, sent := time.Now(), 0
	chunk := strings.Repeat("a", 32<<10)
	for time.Since(begun) < waitOrdinary {
		done := make(chan struct{})
		go func() { _, _ = io.WriteString(b.keys, chunk); close(done) }()
		select {
		case <-done:
			sent += len(chunk)
			continue
		case <-time.After(waitOrdinary):
		}
		break
	}
	if sent < maxTypedAhead || sent > maxTypedAhead+2*len(chunk) {
		t.Errorf("%d bytes were read ahead", sent)
	}
}
