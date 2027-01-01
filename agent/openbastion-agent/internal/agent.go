package internal

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	mathrand "math/rand/v2"
	"net"
	"path/filepath"
	"runtime"
	"strconv"
	"sync"
	"time"

	"github.com/openbastion/openbastion/pkg/agentlink"
	"github.com/openbastion/openbastion/pkg/buildinfo"
	"github.com/openbastion/openbastion/pkg/targetdial"
)

const (
	minBackoff = time.Second
	maxBackoff = 30 * time.Second
	// replacedBackoff is how long an agent leaves its place to another process with the same key.
	replacedBackoff = 5 * time.Minute
)

// Agent keeps links waiting on every instance of Agent Control, and turns each into the tunnel it is
// asked for.
type Agent struct {
	Config   Config
	Identity tls.Certificate
	Dir      string
	Policy   targetdial.Policy

	run string

	mu        sync.Mutex
	waiting   map[string]int // by instance
	instances int            // as Agent Control says
	tunnels   int
	resume    time.Time     // when set, another process has the place until then
	changed   chan struct{} // of capacity 1
}

// Run works until ctx ends.
func (a *Agent) Run(ctx context.Context) {
	raw := make([]byte, 16)
	_, _ = rand.Read(raw)
	a.run, a.waiting, a.instances, a.changed = hex.EncodeToString(raw), map[string]int{}, 1, make(chan struct{}, 1)
	var links sync.WaitGroup
	defer links.Wait()
	backoff := minBackoff
	for ctx.Err() == nil {
		if !a.wants() {
			select {
			case <-a.changed:
			case <-ctx.Done():
			}
			continue
		}
		a.mu.Lock()
		pause := time.Until(a.resume)
		a.mu.Unlock()
		if pause > 0 {
			select {
			case <-time.After(pause):
			case <-ctx.Done():
				return
			}
		}
		conn, instance, err := a.link(ctx)
		if err == nil {
			backoff = minBackoff
			links.Add(1)
			go func() {
				defer links.Done()
				a.serve(ctx, conn, instance)
			}()
			continue
		}
		if ctx.Err() != nil {
			return
		}
		wait := backoff/2 + mathrand.N(backoff/2)
		var again chan struct{}
		if errors.Is(err, errEnough) {
			again = a.changed // a link just taken here is replaced at once
		} else {
			log.Printf("openbastion-agent: %s: %v; again in %s", a.Config.Server, err, wait.Round(time.Millisecond))
		}
		backoff = min(2*backoff, maxBackoff)
		select {
		case <-time.After(wait):
		case <-again:
		case <-ctx.Done():
		}
	}
}

// wants says whether some instance has fewer links than it should. Which one the next connection
// reaches is the load balancer's choice.
func (a *Agent) wants() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	missing, known := 0, 0
	for _, n := range a.waiting {
		known++
		missing += max(agentlink.WaitingLinks-n, 0)
	}
	return missing > 0 || a.instances > known
}

func (a *Agent) wake() {
	select {
	case a.changed <- struct{}{}:
	default:
	}
}

// errEnough is an instance that has its links already, while another lacks some.
var errEnough = errors.New("this instance has enough links")

// link opens one, and learns whose it is.
func (a *Agent) link(ctx context.Context) (net.Conn, string, error) {
	conn, err := connect(ctx, a.Config, a.Identity, agentlink.LinkProtocol)
	if err != nil {
		return nil, "", err
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	_ = conn.SetDeadline(time.Now().Add(agentlink.AnswerTimeout))
	err = agentlink.Write(conn, agentlink.Message{Type: agentlink.TypeHello, Run: a.run, Version: buildinfo.Version, Arch: runtime.GOARCH})
	var m agentlink.Message
	if err == nil {
		m, err = agentlink.Read(conn)
	}
	if err != nil {
		_ = conn.Close()
		return nil, "", fmt.Errorf("the link is refused: this agent is revoked, or was enrolled a few seconds ago: %w", err)
	}
	if m.Type != agentlink.TypeWelcome || m.Instance == "" || len(m.Instance) > 128 {
		_ = conn.Close()
		return nil, "", refusal(m)
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.instances = min(max(m.Instances, 1), 64)
	if a.waiting[m.Instance] >= agentlink.WaitingLinks {
		_ = conn.Close()
		return nil, "", errEnough
	}
	a.waiting[m.Instance]++
	return conn, m.Instance, nil
}

func refusal(m agentlink.Message) error {
	switch m.Category {
	case agentlink.RefusedReplaced:
		return errors.New("another process has the key of this agent: is its directory copied somewhere?")
	case agentlink.RefusedFull:
		return errEnough
	}
	return fmt.Errorf("unexpected answer %q %q", agentlink.Printable(m.Type, 16), agentlink.Printable(m.Category, 32))
}

// left counts a link that no longer waits. An instance without links is forgotten: it may have stopped.
func (a *Agent) left(instance string) {
	a.mu.Lock()
	if a.waiting[instance]--; a.waiting[instance] <= 0 {
		delete(a.waiting, instance)
	}
	a.mu.Unlock()
	a.wake()
}

// serve waits on a link until it becomes a tunnel, or is lost.
func (a *Agent) serve(ctx context.Context, conn net.Conn, instance string) {
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	left := sync.OnceFunc(func() { a.left(instance) })
	defer left()
	for {
		_ = conn.SetDeadline(time.Now().Add(agentlink.SilenceTimeout))
		m, err := agentlink.Read(conn)
		if err != nil {
			return
		}
		switch m.Type {
		case agentlink.TypePing:
			a.mu.Lock()
			before := a.instances
			if m.Instances > 0 {
				a.instances = min(m.Instances, 64)
			}
			more := a.instances > before
			a.mu.Unlock()
			if more {
				a.wake()
			}
			if err := agentlink.Write(conn, agentlink.Message{Type: agentlink.TypePong}); err != nil {
				return
			}
		case agentlink.TypeOpen:
			left() // another link takes its place while this one is a tunnel
			a.tunnel(ctx, conn, m)
			return
		default:
			log.Printf("openbastion-agent: %v", refusal(m))
			if m.Category == agentlink.RefusedReplaced {
				a.mu.Lock()
				a.resume = time.Now().Add(replacedBackoff)
				a.mu.Unlock()
			}
			return
		}
	}
}

func (a *Agent) tunnel(ctx context.Context, conn net.Conn, m agentlink.Message) {
	id := agentlink.Printable(m.Tunnel, 64)
	address := net.JoinHostPort(m.Host, strconv.Itoa(m.Port))
	answer := func(m agentlink.Message) error {
		_ = conn.SetDeadline(time.Now().Add(agentlink.AnswerTimeout))
		return agentlink.Write(conn, m)
	}
	a.mu.Lock()
	if a.tunnels >= agentlink.MaxTunnels {
		a.mu.Unlock()
		log.Printf("openbastion-agent: tunnel %s refused: %d are open", id, agentlink.MaxTunnels)
		_ = answer(agentlink.Message{Type: agentlink.TypeRefused, Category: agentlink.RefusedTooMany})
		return
	}
	a.tunnels++
	a.mu.Unlock()
	defer func() {
		a.mu.Lock()
		a.tunnels--
		a.mu.Unlock()
	}()

	// Read again each time: a list changed or withdrawn counts at the next connection. One that cannot be
	// read permits nothing.
	list, err := ReadAllowList(filepath.Join(a.Dir, AllowedFile))
	if err != nil {
		log.Printf("openbastion-agent: %s: %v: nothing is permitted", AllowedFile, err)
		list = AllowList{}
	}
	// It answers before Agent Control gives up.
	dialer := &targetdial.Dialer{Policy: a.Policy, Permits: list.Permits, Timeout: agentlink.OpenTimeout - 2*time.Second}
	target, err := dialer.DialContext(ctx, "tcp", address)
	if err != nil {
		var refused *targetdial.RefusedError
		if errors.As(err, &refused) {
			log.Printf("openbastion-agent: tunnel %s to %q refused: %s (%s)", id, address, refused.Category, refused.Address)
			_ = answer(agentlink.Message{Type: agentlink.TypeRefused, Category: refused.Category})
			return
		}
		log.Printf("openbastion-agent: tunnel %s to %q: %v", id, address, err)
		_ = answer(agentlink.Message{Type: agentlink.TypeFailed})
		return
	}
	defer target.Close()
	stop := context.AfterFunc(ctx, func() { _ = target.Close() })
	defer stop()
	if err := answer(agentlink.Message{Type: agentlink.TypeOpened}); err != nil {
		return
	}
	_ = conn.SetDeadline(time.Time{})
	log.Printf("openbastion-agent: tunnel %s to %q open", id, address)
	sent, received := agentlink.Relay(conn, target)
	log.Printf("openbastion-agent: tunnel %s closed: %d bytes to the target, %d from it", id, sent, received)
}
