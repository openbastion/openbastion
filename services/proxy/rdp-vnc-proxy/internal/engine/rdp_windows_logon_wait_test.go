package engine

import (
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/screenstream"
)

// A reader like the adapter's: frames on an unbuffered channel, and the logon notification read
// only after the frames before it were taken. Without Windows, what waitForWindowsLogon must do
// before TestRDPWindows_ExtendedMouseButtons closes a fresh logon.
func logonAfterFrames(before int, thenClose bool) (<-chan screenstream.Message, func() bool) {
	frames := make(chan screenstream.Message)
	var notified atomic.Bool
	go func() {
		for i := 1; i <= before; i++ {
			frames <- screenstream.Message{Width: uint32(100 * i), Height: 50}
		}
		if thenClose {
			close(frames)
			return
		}
		notified.Store(true)
	}()
	return frames, notified.Load
}

func TestWaitForWindowsLogon(t *testing.T) {
	t.Run("returns once the logon is notified, after reading the frames before it", func(t *testing.T) {
		frames, notified := logonAfterFrames(3, false)
		last, err := waitForWindowsLogon(frames, notified, 5*time.Second)
		if err != nil {
			t.Fatal(err)
		}
		if !notified() || last.Width != 300 {
			t.Fatalf("returned before the logon: notified %v, last frame %dx%d", notified(), last.Width, last.Height)
		}
	})
	t.Run("a logon already notified does not wait", func(t *testing.T) {
		start := time.Now()
		if _, err := waitForWindowsLogon(make(chan screenstream.Message), func() bool { return true }, 5*time.Second); err != nil {
			t.Fatal(err)
		}
		if waited := time.Since(start); waited > time.Second {
			t.Fatalf("waited %v", waited)
		}
	})
	t.Run("a logon never notified is an error at the limit", func(t *testing.T) {
		frames, _ := logonAfterFrames(2, false)
		start := time.Now()
		_, err := waitForWindowsLogon(frames, func() bool { return false }, 300*time.Millisecond)
		if err == nil || !strings.Contains(err.Error(), "did not say the session opened") {
			t.Fatalf("err = %v", err)
		}
		if waited := time.Since(start); waited < 300*time.Millisecond {
			t.Fatalf("gave up after %v, before the limit", waited)
		}
	})
	t.Run("a stream that ends before the logon is an error", func(t *testing.T) {
		frames, notified := logonAfterFrames(1, true)
		_, err := waitForWindowsLogon(frames, notified, 5*time.Second)
		if err == nil || !strings.Contains(err.Error(), "the stream ended") {
			t.Fatalf("err = %v", err)
		}
	})
}
