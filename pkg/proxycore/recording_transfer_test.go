package proxycore

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
)

func recordTransfer(ctx context.Context, tap *RecordingTap, event TransferEvent, left <-chan struct{}) <-chan error {
	done := make(chan error, 1)
	go func() { done <- tap.RecordTransfer(ctx, event, left) }()
	return done
}

func TestRequiredTap_ATransferWhoseClientLeftIsGivenUpAndTheRecordingSaysSo(t *testing.T) {
	for _, tc := range []struct {
		event TransferEvent
		deaf  bool
		mark  string
	}{
		{TransferEvent{Line: `sftp remove "/a"`}, false, `[the client left before this was recorded, and it did not reach the target: sftp remove "/a"]`},
		{TransferEvent{Line: `sftp remove "/a"`}, true, `[the client left before this was recorded, and it did not reach the target: sftp remove "/a"]`},
		{TransferEvent{Line: `sftp upload "/a" (1 bytes)`, End: true}, false, `[the client left before this was recorded, and its content went through, its end did not: sftp upload "/a" (1 bytes)]`},
	} {
		r := newPatientRecorder()
		r.deaf = tc.deaf
		tap, left, begun := NewRequiredRecordingTap(r, "s"), make(chan struct{}), time.Now()
		done := recordTransfer(context.Background(), tap, tc.event, left)
		<-r.batches
		close(left)
		if err := <-done; !errors.Is(err, ErrTransferGivenUp) || errors.Is(err, ErrRecordingUnavailable) {
			t.Fatalf("%+v: %v", tc, err)
		}
		if took := time.Since(begun); took < transferGiveUpAfter || took > 5*time.Second {
			t.Errorf("given up after %v", took)
		}
		if err := tap.RecordTransfer(context.Background(), TransferEvent{Line: "next"}, nil); !errors.Is(err, ErrTransferGivenUp) || len(r.batches) != 0 {
			t.Errorf("what followed: %v, %d batch(es)", err, len(r.batches))
		}
		r.deaf = false
		r.answer <- nil
		if err := tap.Settle(context.Background()); err != nil {
			t.Fatal(err)
		}
		if got := <-r.batches; !slices.Equal(got, []string{tc.mark}) {
			t.Errorf("the recording says %q", got)
		}
	}
}

func TestRequiredTap_ATransferIsNotGivenUpByAClientThatClosesRightAfterItsRequest(t *testing.T) {
	r, left := newPatientRecorder(), make(chan struct{})
	close(left)
	tap := NewRequiredRecordingTap(r, "s")
	done := recordTransfer(context.Background(), tap, TransferEvent{Line: "sftp mkdir"}, left)
	<-r.batches
	time.Sleep(transferGiveUpAfter / 5)
	r.answer <- nil
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := tap.Settle(context.Background()); err != nil || len(r.batches) != 0 {
		t.Errorf("a mark was recorded: %v", err)
	}
}

func TestRequiredTap_ATransferDoesNotGoOnAfterItsSession(t *testing.T) {
	for _, deaf := range []bool{false, true} { // deaf: acknowledged all the same
		r := newPatientRecorder()
		r.deaf = deaf
		ctx, cut := context.WithCancel(context.Background())
		done := recordTransfer(ctx, NewRequiredRecordingTap(r, "s"), TransferEvent{Line: "sftp remove"}, nil)
		<-r.batches
		cut()
		if err := <-done; !errors.Is(err, ErrRecordingUnavailable) {
			t.Errorf("deaf %v: %v", deaf, err)
		}
	}
}

func TestRequiredTap_ARefusedTransferEndsWhatFollows(t *testing.T) {
	r := newPatientRecorder()
	tap := NewRequiredRecordingTap(r, "s")
	r.answer <- errors.New("away")
	for range 2 {
		if err := tap.RecordTransfer(context.Background(), TransferEvent{Line: "sftp remove"}, nil); !errors.Is(err, ErrRecordingUnavailable) {
			t.Fatal(err)
		}
	}
	if len(r.batches) != 1 {
		t.Errorf("%d batches", len(r.batches))
	}
}
