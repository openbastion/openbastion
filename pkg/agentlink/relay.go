package agentlink

import (
	"net"
	"sync"
	"sync/atomic"
	"time"
)

// HalfClosedTimeout is how long a tunnel lives in silence once one of its ends has finished sending.
const HalfClosedTimeout = 2 * time.Minute

// Relay copies between a and b until both have finished, or one fails, then closes them. An end that has
// finished sending may still receive. It returns the bytes that went each way.
func Relay(a, b net.Conn) (aToB, bToA int64) { return relay(a, b, HalfClosedTimeout) }

func relay(a, b net.Conn, halfClosed time.Duration) (aToB, bToA int64) {
	var done sync.WaitGroup
	var half atomic.Bool
	pipe := func(dst, src net.Conn, moved *int64) {
		defer done.Done()
		buf := make([]byte, 32<<10)
		for {
			n, readErr := src.Read(buf)
			if n > 0 {
				w, err := dst.Write(buf[:n])
				*moved += int64(w)
				if err != nil {
					_ = a.Close()
					_ = b.Close()
					return
				}
				if half.Load() {
					_ = src.SetReadDeadline(time.Now().Add(halfClosed))
				}
			}
			if readErr == nil {
				continue
			}
			// The other way goes on only if this end finished properly and the news can be passed on.
			closer, ok := dst.(interface{ CloseWrite() error })
			if !isEOF(readErr) || !ok || closer.CloseWrite() != nil {
				_ = a.Close()
				_ = b.Close()
				return
			}
			half.Store(true)
			_ = dst.SetReadDeadline(time.Now().Add(halfClosed))
			return
		}
	}
	done.Add(2)
	go pipe(b, a, &aToB)
	go pipe(a, b, &bToA)
	done.Wait()
	_ = a.Close()
	_ = b.Close()
	return aToB, bToA
}
