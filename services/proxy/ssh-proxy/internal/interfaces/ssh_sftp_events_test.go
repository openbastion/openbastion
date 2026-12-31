package interfaces

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/services/proxy/ssh-proxy/internal/sshcodec"
)

var errSilent = &proxycore.RecordFailure{Err: errors.New("no answer")}

// auditStub is an Audit Service that writes an event once per request id.
type auditStub struct {
	mu      sync.Mutex
	knows   bool
	answers func(sent int, event sshcodec.BrowserSFTPTransferEvent) (written bool, err error)
	sent    int
	ids     map[string]bool
	written []string // phase or status, and reason
}

func (a *auditStub) KnowsRequestIDs(context.Context) bool { return a.knows }

func (a *auditStub) RecordBrowserSFTPTransfer(ctx context.Context, e sshcodec.BrowserSFTPTransferEvent) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.sent++
	written, err := true, error(nil)
	if a.answers != nil {
		written, err = a.answers(a.sent, e)
	}
	if ctx.Err() != nil {
		written, err = false, ctx.Err()
	}
	if e.SessionID != "s_1" || e.RequestID == "" {
		return errors.New("an event without its session or its id")
	}
	if written && !(a.knows && a.ids[e.RequestID]) {
		a.written = append(a.written, strings.TrimSuffix(strings.TrimPrefix(e.Phase, "result")+e.Status+":"+e.Reason, ":"))
	}
	if a.ids == nil {
		a.ids = map[string]bool{}
	}
	a.ids[e.RequestID] = a.ids[e.RequestID] || written
	return err
}

// batchStub is a Command Recorder.
type batchStub struct {
	lines []string
	err   func() error
}

func (b *batchStub) RecordBatch(ctx context.Context, entries []proxycore.CommandEntry) error {
	if b.err != nil {
		if err := b.err(); err != nil {
			return err
		}
	}
	for _, e := range entries {
		b.lines = append(b.lines, e.Command)
	}
	return nil
}

func start(id string) sshcodec.BrowserSFTPTransferEvent {
	return sshcodec.BrowserSFTPTransferEvent{OperationID: strings.Repeat(id, 32), Phase: "intent", Direction: "upload", Path: "report.txt"}
}

func end(id string) sshcodec.BrowserSFTPTransferEvent {
	e := start(id)
	e.Phase, e.Status, e.SHA256 = "result", "complete", strings.Repeat("0", 64)
	return e
}

type sftpBench struct {
	*browserSFTPEventRecorder
	audit *auditStub
	batch *batchStub
	left  chan struct{}
}

func newSFTPBench(answers func(int, sshcodec.BrowserSFTPTransferEvent) (bool, error)) *sftpBench {
	b := &sftpBench{audit: &auditStub{knows: true, answers: answers}, batch: &batchStub{}, left: make(chan struct{})}
	b.browserSFTPEventRecorder = &browserSFTPEventRecorder{sessionID: "s_1", recording: b.tap(), auditor: b.audit, left: b.left}
	return b
}

func (b *sftpBench) tap() *proxycore.RecordingTap {
	return proxycore.NewRequiredRecordingTap(b.batch, "s_1")
}

func (b *sftpBench) wrote(t *testing.T, audit ...string) {
	t.Helper()
	if !slices.Equal(b.audit.written, audit) {
		t.Errorf("the audit has %q, want %q", b.audit.written, audit)
	}
}

func silentUntil(at time.Duration) func(int, sshcodec.BrowserSFTPTransferEvent) (bool, error) {
	begun := time.Now()
	return func(int, sshcodec.BrowserSFTPTransferEvent) (bool, error) {
		if time.Since(begun) < at {
			return false, errSilent
		}
		return true, nil
	}
}

const never = "incomplete:" + notTransmitted

func TestSFTPEvents_AStartAndAnEndWaitForTheAudit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := newSFTPBench(silentUntil(20 * time.Second))
		if err := errors.Join(b.RecordBrowserSFTPTransfer(t.Context(), start("a")), b.RecordBrowserSFTPTransfer(t.Context(), end("a")), b.settle(t.Context(), b.tap())); err != nil {
			t.Fatal(err)
		}
		b.wrote(t, "intent", "complete")
		if len(b.batch.lines) != 2 || !strings.Contains(b.batch.lines[0], "intent id=") || !strings.Contains(b.batch.lines[1], "status=complete") {
			t.Errorf("recorded %q", b.batch.lines)
		}
		if len(b.order) != 0 || len(b.transfers) != 0 {
			t.Error("a transfer that is over is kept")
		}
	})
}

func TestSFTPEvents_ALostAnswerIsAskedAgainUnderTheSameID(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		lost := func(sent int, _ sshcodec.BrowserSFTPTransferEvent) (bool, error) {
			if sent == 1 {
				return true, errSilent
			}
			return true, nil
		}
		b := newSFTPBench(lost)
		if err := b.RecordBrowserSFTPTransfer(t.Context(), start("a")); err != nil || b.audit.sent != 2 {
			t.Errorf("%v after %d attempts", err, b.audit.sent)
		}
		b.wrote(t, "intent")

		// An earlier Audit Service would write it twice: it is asked once, and never again.
		b = newSFTPBench(lost)
		b.audit.knows = false
		if err := b.RecordBrowserSFTPTransfer(t.Context(), start("a")); err == nil {
			t.Error("the start was not acknowledged, and goes on")
		}
		if err := b.settle(t.Context(), b.tap()); err == nil || b.audit.sent != 1 {
			t.Errorf("settle: %v, %d attempts", err, b.audit.sent)
		}
		b.wrote(t, "intent")
	})
}

func TestSFTPEvents_AStartIsGivenUpAndTheAuditSaysSo(t *testing.T) {
	refused := &proxycore.RecordFailure{Err: errors.New("refused"), Refused: true}
	for what, tc := range map[string]struct {
		answers  func() func(int, sshcodec.BrowserSFTPTransferEvent) (bool, error)
		recorder error
		leaves   bool
		revoked  bool
		want     error
		took     time.Duration
		audit    []string
	}{
		"the explorer is closed": {answers: func() func(int, sshcodec.BrowserSFTPTransferEvent) (bool, error) {
			return silentUntil(12 * time.Second)
		}, leaves: true, want: proxycore.ErrTransferGivenUp, took: 5 * time.Second, audit: []string{"intent", never}},
		"the session is revoked": {answers: func() func(int, sshcodec.BrowserSFTPTransferEvent) (bool, error) {
			return silentUntil(12 * time.Second)
		}, revoked: true, took: 5 * time.Second, audit: []string{"intent", never}},
		"30 seconds": {answers: func() func(int, sshcodec.BrowserSFTPTransferEvent) (bool, error) {
			return silentUntil(31 * time.Second)
		}, took: 30 * time.Second, audit: []string{"intent", never}},
		"far more than 30 seconds": {answers: func() func(int, sshcodec.BrowserSFTPTransferEvent) (bool, error) { return silentUntil(time.Hour) }, took: 30 * time.Second},
		"the recorder refuses":     {recorder: refused, want: proxycore.ErrRecordingUnavailable, audit: []string{"intent", never}},
		"the Audit Service refuses": {answers: func() func(int, sshcodec.BrowserSFTPTransferEvent) (bool, error) {
			return func(int, sshcodec.BrowserSFTPTransferEvent) (bool, error) { return false, refused }
		}, want: refused},
	} {
		t.Run(what, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				var answers func(int, sshcodec.BrowserSFTPTransferEvent) (bool, error)
				if tc.answers != nil {
					answers = tc.answers()
				}
				b := newSFTPBench(answers)
				b.batch.err = func() error { return tc.recorder }
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				if tc.leaves {
					time.AfterFunc(5*time.Second, func() { close(b.left) })
				}
				if tc.revoked {
					time.AfterFunc(5*time.Second, cancel)
				}
				begun := time.Now()
				err := b.RecordBrowserSFTPTransfer(ctx, start("a"))
				if err == nil || tc.want != nil && !errors.Is(err, tc.want) || time.Since(begun) != tc.took {
					t.Errorf("%v after %v, want %v after %v", err, time.Since(begun), tc.want, tc.took)
				}
				b.batch.err = nil
				sent := b.audit.sent
				// Whatever the codec says of a file that never opened, it did not leave.
				b.OweBrowserSFTPTransfer(end("a"))
				begun = time.Now()
				err = b.settle(ctx, b.tap())
				b.wrote(t, tc.audit...)
				if took := time.Since(begun); took > 31*time.Second || tc.took == 30*time.Second && took > 4*time.Second {
					t.Errorf("settled in %v", took)
				}
				switch {
				case len(tc.audit) > 0:
					if err != nil || len(b.batch.lines) == 0 || !strings.Contains(strings.Join(b.batch.lines, "\n"), notTransmitted) {
						t.Errorf("settle: %v, recorded %q", err, b.batch.lines)
					}
				case what == "the Audit Service refuses":
					if b.audit.sent != sent {
						t.Error("a refused event was sent again")
					}
					if err != nil {
						t.Errorf("nothing was left to write: %v", err)
					}
				default:
					if err == nil {
						t.Error("settle says that it wrote")
					}
				}
				if err := b.RecordBrowserSFTPTransfer(t.Context(), start("b")); !errors.Is(err, errSFTPEventsClosed) {
					t.Errorf("a transfer after the session: %v", err)
				}
			})
		})
	}
}

// Its bytes went through already: leaving changes nothing to an end, and a cut session still says it.
func TestSFTPEvents_AnEndIsNotGivenUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		away := false
		var back time.Time
		answers := func(int, sshcodec.BrowserSFTPTransferEvent) (bool, error) {
			if away && time.Now().Before(back) {
				return false, errSilent
			}
			return true, nil
		}
		b := newSFTPBench(answers)
		for _, id := range []string{"a", "b", "c"} {
			if err := b.RecordBrowserSFTPTransfer(t.Context(), start(id)); err != nil {
				t.Fatal(err)
			}
		}
		away, back = true, time.Now().Add(10*time.Second)
		close(b.left)
		if err := b.RecordBrowserSFTPTransfer(t.Context(), end("a")); err != nil {
			t.Errorf("the explorer left: %v", err)
		}
		back = time.Now().Add(10 * time.Second)
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		defer cancel()
		if err := b.RecordBrowserSFTPTransfer(ctx, end("b")); err == nil {
			t.Error("the session was cut")
		}
		interrupted := end("c")
		interrupted.Status, interrupted.SHA256 = "incomplete", ""
		b.OweBrowserSFTPTransfer(interrupted)
		if err := b.settle(ctx, b.tap()); err != nil {
			t.Error(err)
		}
		b.wrote(t, "intent", "intent", "intent", "complete", "complete", "incomplete")
		if last := b.batch.lines[len(b.batch.lines)-1]; len(b.batch.lines) != 6 || !strings.Contains(last, "status=incomplete") {
			t.Errorf("recorded %q", b.batch.lines)
		}
	})
}

func TestSFTPEvents_ARefusedEndIsNotSentAgain(t *testing.T) {
	b := newSFTPBench(func(_ int, e sshcodec.BrowserSFTPTransferEvent) (bool, error) {
		if e.Phase == "result" {
			return false, &proxycore.RecordFailure{Err: errors.New("409"), Refused: true}
		}
		return true, nil
	})
	if err := b.RecordBrowserSFTPTransfer(t.Context(), start("a")); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(b.RecordBrowserSFTPTransfer(t.Context(), end("a")), b.settle(t.Context(), b.tap())); err == nil || b.audit.sent != 2 {
		t.Errorf("%v, sent %d times", err, b.audit.sent)
	}
}

// The session ends while an event is being written: settle waits for its last word. (In real time: a
// bubble's clock does not go on while a mutex is waited for.)
func TestSFTPEvents_SettleComesAfterTheEventBeingWritten(t *testing.T) {
	b := newSFTPBench(nil)
	if err := b.RecordBrowserSFTPTransfer(t.Context(), start("a")); err != nil {
		t.Fatal(err)
	}
	writing := make(chan struct{})
	b.batch.err = func() error { close(writing); time.Sleep(50 * time.Millisecond); return nil }
	written := make(chan error, 1)
	go func() { written <- b.RecordBrowserSFTPTransfer(t.Context(), end("a")) }()
	<-writing
	if err := b.settle(t.Context(), b.tap()); err != nil {
		t.Error(err)
	}
	if len(b.batch.lines) != 2 {
		t.Errorf("settle is over, and the recording has %q", b.batch.lines)
	}
	if err := <-written; err != nil {
		t.Error(err)
	}
	b.wrote(t, "intent", "complete")
}
