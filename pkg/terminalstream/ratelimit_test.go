package terminalstream

import (
	"context"
	"testing"
	"time"
)

// fakeClock: time moves only when the bucket sleeps.
type fakeClock struct {
	t     time.Time
	slept []time.Duration
}

func (f *fakeClock) now() time.Time { return f.t }
func (f *fakeClock) sleep(_ context.Context, d time.Duration) error {
	f.slept = append(f.slept, d)
	f.t = f.t.Add(d)
	return nil
}

func fakeBucket(rate int64) (*Bucket, *fakeClock) {
	c := &fakeClock{t: time.Unix(0, 0)}
	b := NewBucket(rate)
	b.now, b.sleep, b.last = c.now, c.sleep, c.t
	return b, c
}

func TestBucket_OneSecondAtOnce_ThenTheRate(t *testing.T) {
	b, c := fakeBucket(1000)
	if err := b.Take(context.Background(), 1000); err != nil || len(c.slept) != 0 {
		t.Fatalf("the first second's worth waited: %v %v", c.slept, err)
	}
	if err := b.Take(context.Background(), 500); err != nil {
		t.Fatal(err)
	}
	if len(c.slept) != 1 || c.slept[0] != 500*time.Millisecond {
		t.Fatalf("500 bytes at 1000/s waited %v, want 500ms", c.slept)
	}
	// Idle for ten seconds: the bucket holds one second, not ten.
	c.t = c.t.Add(10 * time.Second)
	c.slept = nil
	if err := b.Take(context.Background(), 1000); err != nil || len(c.slept) != 0 {
		t.Fatalf("a full bucket waited: %v", c.slept)
	}
	if err := b.Take(context.Background(), 1); err != nil || len(c.slept) == 0 {
		t.Fatalf("the bucket held more than one second: %v", c.slept)
	}
}

func TestBucket_ACutEndsTheWaitAtOnce(t *testing.T) {
	b := NewBucket(MinMaxBytesPerSecond)
	ctx, cut := context.WithCancel(context.Background())
	if err := b.Take(ctx, b.Chunk()); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- b.Take(ctx, b.Chunk()) }() // a second's wait
	time.Sleep(50 * time.Millisecond)
	cutAt := time.Now()
	cut()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("the wait ended without an error after the cut")
		}
		if took := time.Since(cutAt); took > 100*time.Millisecond {
			t.Fatalf("the wait ended %s after the cut", took)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the wait outlived the cut")
	}
}
