package proxycore

import (
	"context"
	"errors"
	"fmt"
	"os/signal"
	"strconv"
	"sync"
	"syscall"
	"time"
)

// ErrProxyStopping ends or refuses a session because this proxy is being stopped (ADR-0241 §17).
var ErrProxyStopping = errors.New("the proxy is stopping")

// ProxyStoppingBody starts the 503 of establish-session once the proxy no longer accepts.
const ProxyStoppingBody = "proxy stopping: the session was not started"

// DrainVariable names how long a proxy that is told to stop lets the open sessions finish.
const DrainVariable = "PROXY_DRAIN_SECONDS"

const (
	maxDrainSeconds = 3600
	// cutWait is how long the sessions cut at the end have to purge and to write their audit.
	cutWait = 5 * time.Second
)

// ParseDrain reads DrainVariable: 0 to 3600 seconds, 0 when it is not set.
func ParseDrain(value string) (time.Duration, error) {
	if value == "" {
		return 0, nil
	}
	n, err := strconv.Atoi(value)
	if err != nil || n < 0 || n > maxDrainSeconds {
		return 0, fmt.Errorf("%s must be between 0 and %d, got %q", DrainVariable, maxDrainSeconds, value)
	}
	return time.Duration(n) * time.Second, nil
}

// Accepts says whether a connection of sessionID may begin. Once the proxy drains, only a session
// already open may: its other tabs and tunnels are part of what is left to finish.
func (l *LiveSessions) Accepts(sessionID string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.acceptsLocked(sessionID)
}

func (l *LiveSessions) acceptsLocked(sessionID string) bool {
	return l.idle == nil || len(l.live[sessionID]) > 0
}

// stopAccepting closes the door and returns what is closed once nothing is open any more.
func (l *LiveSessions) stopAccepting() <-chan struct{} {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.idle == nil {
		l.idle = make(chan struct{})
		l.settleLocked()
	}
	return l.idle
}

func (l *LiveSessions) settleLocked() {
	if l.idle != nil && !l.settled && len(l.live) == 0 && l.holds == 0 {
		l.settled = true
		close(l.idle)
	}
}

// Hold keeps a stopping proxy until the returned function is called. A connection holds it from before
// it is served until its operator has been told why it ended: End comes before that.
func (l *LiveSessions) Hold() (release func()) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.holds++
	return sync.OnceFunc(func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		l.holds--
		l.settleLocked()
	})
}

// OpenSessions is how many sessions have a connection.
func (l *LiveSessions) OpenSessions() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.live)
}

// Drain refuses new sessions from now on, and waits for the open ones to finish: d at most, or until
// ctx ends. It returns how many are left. Revoke keeps working meanwhile: the caller must keep
// answering the Broker, whose terminations do not wait for the drain.
func (l *LiveSessions) Drain(ctx context.Context, d time.Duration) int {
	idle := l.stopAccepting()
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-idle:
	case <-timer.C:
	case <-ctx.Done():
	}
	return l.OpenSessions()
}

// CutRemaining ends every connection with ErrProxyStopping, and waits until each has purged its
// credential, written its audit and told its operator, or the time for it is over. It returns how many
// sessions had not ended.
func (l *LiveSessions) CutRemaining() int {
	idle := l.stopAccepting()
	l.mu.Lock()
	var conns []*LiveConn
	for _, session := range l.live {
		for _, c := range session {
			conns = append(conns, c)
		}
	}
	l.mu.Unlock()
	for _, c := range conns {
		c.cancel(ErrProxyStopping)
	}
	select {
	case <-idle:
	case <-time.After(cutWait):
	}
	return l.OpenSessions()
}

// DrainUntilSignalled is what a proxy does when it is told to stop: it drains for d, or until it is
// told a second time. The caller then ends what is left.
func (l *LiveSessions) DrainUntilSignalled(d time.Duration, logf func(string, ...any)) {
	again, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	logf("stopping: no new session; %d open, given %s to finish (%s)", l.OpenSessions(), d, DrainVariable)
	if left := l.Drain(again, d); left > 0 {
		logf("stopping: %d session(s) still open are cut", left)
	}
}
