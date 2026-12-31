package proxycore

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestRecordRetry_WaitsOnlyForARecorderThatKnowsRequestIDs(t *testing.T) {
	down := RecordNotAccepted(http.StatusServiceUnavailable, nil)
	lost := RecordNotAnswered(errors.New("EOF after sending"))
	conflict := RecordNotAccepted(http.StatusConflict, nil)
	for name, tc := range map[string]struct {
		knows bool
		errs  []error
		calls int
		ok    bool
	}{
		"back after four failures":                {true, []error{down, down, down, down}, 5, true},
		"the answer was lost":                     {true, []error{lost, lost}, 3, true},
		"an earlier recorder, two attempts":       {false, []error{down, down}, 2, false},
		"an earlier recorder, the answer is lost": {false, []error{lost}, 1, false},
		"refused at once":                         {true, []error{conflict}, 1, false},
		"refused later":                           {true, []error{down, conflict}, 2, false},
		"an error that says nothing":              {true, []error{errors.New("?")}, 1, false},
	} {
		calls, asked := 0, 0
		_, err := RecordRetry{Backoff: time.Millisecond, Wait: time.Minute, KnowsIDs: func(context.Context) bool { asked++; return tc.knows }}.
			Do(context.Background(), func(context.Context) (map[string]int64, error) {
				if calls++; calls <= len(tc.errs) {
					return nil, tc.errs[calls-1]
				}
				return nil, nil
			})
		if (err == nil) != tc.ok || calls != tc.calls || asked > 1 {
			t.Errorf("%s: %v after %d call(s), asked %d time(s)", name, err, calls, asked)
		}
	}
}

func TestRecordRetry_StopsAtItsLimitAndWithTheCaller(t *testing.T) {
	refuse := func(context.Context) (map[string]int64, error) {
		return nil, RecordNotAccepted(http.StatusServiceUnavailable, []byte("away"))
	}
	r := RecordRetry{Backoff: 10 * time.Millisecond, Wait: 200 * time.Millisecond, KnowsIDs: func(context.Context) bool { return true }}
	begun := time.Now()
	_, err := r.Do(context.Background(), refuse)
	if took := time.Since(begun); err == nil || !strings.Contains(err.Error(), "away") || took < 150*time.Millisecond || took > 2*time.Second {
		t.Errorf("%v after %v", err, took)
	}
	r.Wait = time.Minute
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	begun = time.Now()
	if _, err := r.Do(ctx, refuse); err == nil || time.Since(begun) > 2*time.Second {
		t.Errorf("%v after %v", err, time.Since(begun))
	}
}

// patientRecorder holds each batch until it is told what to answer.
type patientRecorder struct {
	batches chan []string
	answer  chan error
	deaf    bool // answers although the wait is over: the acknowledgement was on its way
}

func newPatientRecorder() *patientRecorder {
	return &patientRecorder{batches: make(chan []string, 8), answer: make(chan error, 8)}
}

func (r *patientRecorder) RecordBatch(ctx context.Context, entries []CommandEntry) error {
	_, err := r.RecordPatiently(ctx, entries)
	return err
}

func (r *patientRecorder) RecordPatiently(ctx context.Context, entries []CommandEntry) (map[string]int64, error) {
	var lines []string
	for _, e := range entries {
		lines = append(lines, e.Command)
	}
	r.batches <- lines
	if r.deaf {
		<-ctx.Done()
		return nil, nil
	}
	select {
	case err := <-r.answer:
		return nil, err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func submit(tap *RecordingTap, keys string) <-chan error {
	done := make(chan error, 1)
	go func() { _, err := tap.Write([]byte(keys)); done <- err }()
	return done
}

func TestRequiredTap_ALineGivenUpNeverLeavesAndTheRecordingSaysSo(t *testing.T) {
	for _, deaf := range []bool{false, true} {
		r := newPatientRecorder()
		r.deaf = deaf
		tap := NewRequiredRecordingTap(r, "s")
		if tap.GiveUp(time.Time{}) {
			t.Error("nothing waits, and something was given up")
		}
		done := submit(tap, "rm -rf /srv\rls\rsec")
		<-r.batches
		since, waits := tap.WaitingSince()
		if !waits || tap.GiveUp(since.Add(-1)) || !tap.GiveUp(since) || tap.GiveUp(since) {
			t.Fatal("the line that waits, and it alone, is given up once")
		}
		if err := <-done; !errors.Is(err, ErrLineGivenUp) || errors.Is(err, ErrRecordingUnavailable) {
			t.Fatalf("deaf %v: %v", deaf, err)
		}
		if tap.Pending() != 0 {
			t.Error("what followed the line is still there")
		}
		// Whoever runs what the target kept, with Enter alone, leaves a trace.
		r.deaf = false
		r.answer <- errors.New("away again")
		if err := <-submit(tap, "\r"); !errors.Is(err, ErrRecordingUnavailable) {
			t.Fatal(err)
		}
		mark := "[given up before it was recorded, and not run: rm -rf /srv and the 1 line(s) sent with it]"
		if got := <-r.batches; !slices.Equal(got, []string{mark, UnfollowedInput}) {
			t.Errorf("recorded %q", got)
		}
		// The recorder did not take the mark: it is still owed.
		r.answer <- nil
		if err := tap.Settle(context.Background()); err != nil {
			t.Fatal(err)
		}
		if got := <-r.batches; !slices.Equal(got, []string{mark}) {
			t.Errorf("settled %q", got)
		}
	}
}

func TestRequiredTap_TheMarkIsRecordedOnceAndHidesSecrets(t *testing.T) {
	r := newPatientRecorder()
	tap := NewRequiredRecordingTap(r, "s")
	_, _ = tap.Output().Write([]byte("Password: "))
	done := submit(tap, "hunter2\r")
	<-r.batches
	since, _ := tap.WaitingSince()
	tap.GiveUp(since)
	<-done
	for _, want := range [][]string{{"[given up before it was recorded, and not run: " + RedactedSecretInput + "]", "id"}, {"pwd"}} {
		r.answer <- nil
		if err := <-submit(tap, want[len(want)-1]+"\r"); err != nil {
			t.Fatal(err)
		}
		if got := <-r.batches; !slices.Equal(got, want) {
			t.Errorf("recorded %q, not %q", got, want)
		}
	}
	if err := tap.Settle(context.Background()); err != nil || len(r.batches) != 0 {
		t.Errorf("nothing is owed: %v, %d", err, len(r.batches))
	}
	if long := givenUpMark([]string{strings.Repeat("é", MaxLineBytes)}); len(long) > 1200 || !strings.Contains(long, "é...") {
		t.Errorf("%d bytes", len(long))
	}
}

func TestRequiredTap_ALineThatWaitsEndsWithItsSession(t *testing.T) {
	for _, deaf := range []bool{false, true} {
		r := newPatientRecorder()
		r.deaf = deaf
		tap := NewRequiredRecordingTap(r, "s")
		ctx, cut := context.WithCancel(context.Background())
		tap.Follow(ctx)
		done := submit(tap, "reboot\r")
		<-r.batches
		cut()
		if err := <-done; !errors.Is(err, ErrRecordingUnavailable) {
			t.Errorf("deaf %v: a line left after the session was cut: %v", deaf, err)
		}
	}
}
