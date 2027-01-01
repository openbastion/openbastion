package application

import (
	"context"
	"errors"
	"net"
	"slices"
	"strconv"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/openbastion/openbastion/pkg/agentlink"
	"github.com/openbastion/openbastion/services/proxy/agent-control/internal/domain"
	"github.com/openbastion/openbastion/services/proxy/agent-control/internal/infrastructure"
)

type trail struct {
	mu     sync.Mutex
	events []domain.Event
	down   bool
}

func (a *trail) Emit(_ context.Context, e domain.Event) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.down {
		return errors.New("no audit")
	}
	a.events = append(a.events, e)
	return nil
}

func (a *trail) set(down bool) { a.mu.Lock(); a.down = down; a.mu.Unlock() }

func (a *trail) actions() (out []string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, e := range a.events {
		out = append(out, e.Action+":"+strconv.FormatBool(e.Success))
	}
	return out
}

func (a *trail) last(action string) (e domain.Event) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, x := range a.events {
		if x.Action == action {
			e = x
		}
	}
	return e
}

func (a *trail) await(t *testing.T, action string) domain.Event {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if e := a.last(action); e.Action != "" {
			return e
		}
	}
	t.Fatalf("%s was never written: %v", action, a.actions())
	return domain.Event{}
}

// store fails when it is told to.
type store struct {
	domain.Store
	mu   sync.Mutex
	down bool
}

func (s *store) fails() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.down {
		return errors.New("no database")
	}
	return nil
}
func (s *store) set(down bool) { s.mu.Lock(); s.down = down; s.mu.Unlock() }
func (s *store) Enrolled(ctx context.Context) ([]domain.Agent, error) {
	if err := s.fails(); err != nil {
		return nil, err
	}
	return s.Store.Enrolled(ctx)
}
func (s *store) MayConnect(ctx context.Context, id string) (bool, error) {
	if err := s.fails(); err != nil {
		return false, err
	}
	return s.Store.MayConnect(ctx, id)
}

type fakeLink struct {
	mu      sync.Mutex
	open    func() (net.Conn, error)
	opened  int
	refused string
	closed  chan struct{}
	once    sync.Once
}

func newFakeLink(open func() (net.Conn, error)) *fakeLink {
	return &fakeLink{open: open, closed: make(chan struct{})}
}
func (l *fakeLink) Ping(context.Context, int) error { return nil }
func (l *fakeLink) Open(context.Context, string, string, int) (net.Conn, error) {
	l.mu.Lock()
	l.opened++
	l.mu.Unlock()
	return l.open()
}
func (l *fakeLink) Lost() <-chan struct{} { return l.closed }
func (l *fakeLink) Close()                { l.once.Do(func() { close(l.closed) }) }
func (l *fakeLink) Refuse(category string) {
	l.mu.Lock()
	l.refused = category
	l.mu.Unlock()
	l.Close()
}

type allowAll struct{}

func (allowAll) CheckAccess(context.Context, []string, string, string) (bool, string, error) {
	return true, "", nil
}

type bench struct {
	*Service
	store *store
	trail *trail
	hub   *Hub
	clock time.Time
}

func newBench(t *testing.T) *bench {
	t.Helper()
	b := &bench{store: &store{Store: infrastructure.NewMemoryStore()}, trail: &trail{}}
	b.hub = NewHub("one", b.store, b.trail)
	b.Service = NewService(b.store, allowAll{}, b.trail, b.hub)
	if _, err := b.CreateSite(context.Background(), Actor{ID: "alice"}, "paris", ""); err != nil {
		t.Fatal(err)
	}
	return b
}

func (b *bench) enrolled(t *testing.T, name, key string) domain.Agent {
	t.Helper()
	e, err := b.DeclareAgent(context.Background(), Actor{ID: "alice"}, "paris", name)
	if err != nil {
		t.Fatal(err)
	}
	a, err := b.Enrol(context.Background(), e.Token, key, "1.0")
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func (b *bench) wait(key, run string, l Link) <-chan error {
	done := make(chan error, 1)
	go func() { done <- b.hub.Wait(context.Background(), key, run, "1.0", "amd64", l) }()
	return done
}

func (b *bench) waiting(t *testing.T, n int) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		got := 0
		for _, p := range b.hub.presence() {
			got += p.Waiting
		}
		if got == n {
			return
		}
	}
	t.Fatalf("not %d waiting links: %+v", n, b.hub.presence())
}

func opens(t *testing.T) func() (net.Conn, error) {
	return func() (net.Conn, error) {
		a, b := net.Pipe()
		t.Cleanup(func() { a.Close(); b.Close() })
		return a, nil
	}
}

var asked = agentlink.TunnelRequest{Site: "paris", Address: "10.0.0.1:22", SessionID: "sess", ActorID: "bob", AccountID: "acc"}

func code(err error) string {
	var e *agentlink.TunnelError
	if errors.As(err, &e) {
		return e.Code
	}
	return ""
}

func closedSoon(c net.Conn) bool {
	_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
	_, err := c.Read(make([]byte, 1))
	return err != nil && !errors.Is(err, context.DeadlineExceeded) && !isTimeout(err)
}

func isTimeout(err error) bool {
	var ne net.Error
	return errors.As(err, &ne) && ne.Timeout()
}

func TestOpen_IsAuditedBeforeTheAgentIsAsked(t *testing.T) {
	b := newBench(t)
	b.enrolled(t, "a1", "k1")
	var before []string
	l := newFakeLink(func() (net.Conn, error) { before = b.trail.actions(); return opens(t)() })
	b.wait("k1", "r1", l)
	tunnel, err := b.hub.Open(context.Background(), asked)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(before, "agent.tunnel_requested:true") {
		t.Fatalf("the agent was asked with only %v written", before)
	}
	e := b.trail.last("agent.tunnel_requested")
	if e.ActorID != "bob" || e.ResourceType != "session" || e.ResourceID != "sess" || e.Details["site"] != "paris" || e.Details["address"] != "10.0.0.1:22" || e.Details["agent"] != "a1" || e.Details["account_id"] != "acc" {
		t.Errorf("written: %+v", e)
	}
	tunnel.Done(3, 5)
	if e := b.trail.await(t, "agent.tunnel_closed"); e.Details["bytes_to_target"] != "3" || e.Details["bytes_from_target"] != "5" || e.Details["reason"] != ReasonEnded || e.Details["tunnel"] != tunnel.ID {
		t.Errorf("closed: %+v", e)
	}

	b.trail.mu.Lock()
	b.trail.down = true
	b.trail.mu.Unlock()
	l = newFakeLink(opens(t))
	b.wait("k1", "r1", l)
	if _, err := b.hub.Open(context.Background(), asked); code(err) != agentlink.CodeUnavailable || l.opened != 0 {
		t.Errorf("without the audit: %v, the agent was asked %d times", err, l.opened)
	}
}

// A rotation is of no session: the trail names the account, and why.
func TestOpen_ForAnAccount(t *testing.T) {
	b := newBench(t)
	b.enrolled(t, "a1", "k1")
	b.wait("k1", "r1", newFakeLink(opens(t)))
	tunnel, err := b.hub.Open(context.Background(), agentlink.TunnelRequest{Site: "paris", Address: "10.0.0.1:22", AccountID: "acc", Purpose: agentlink.PurposeRotation})
	if err != nil {
		t.Fatal(err)
	}
	tunnel.Done(0, 0)
	b.trail.await(t, "agent.tunnel_closed")
	for _, action := range []string{"agent.tunnel_requested", "agent.tunnel_closed"} {
		if e := b.trail.last(action); e.ResourceType != "account" || e.ResourceID != "acc" || e.Details["purpose"] != "rotation" || e.Details["account_id"] != "acc" || e.Details["site"] != "paris" {
			t.Errorf("%+v", e)
		}
	}
}

func TestOpen_WhatTheAgentSaysIsMarkedAsItsWord(t *testing.T) {
	b := newBench(t)
	b.enrolled(t, "a1", "k1")
	b.wait("k1", "r1", newFakeLink(func() (net.Conn, error) {
		return nil, &agentlink.TunnelError{Code: agentlink.CodeTargetRefused, Category: "loopback"}
	}))
	if _, err := b.hub.Open(context.Background(), asked); code(err) != agentlink.CodeTargetRefused {
		t.Fatal(err)
	}
	if e := b.trail.await(t, "agent.tunnel_failed"); e.Success || e.Details["said_by"] != "agent" || e.Details["category"] != "loopback" {
		t.Errorf("%+v", e)
	}
}

// A link the agent left without a word is not the end of the session: another is tried.
func TestOpen_TriesAnotherLinkWhenOneIsLost(t *testing.T) {
	b := newBench(t)
	b.enrolled(t, "a1", "k1")
	lost := newFakeLink(func() (net.Conn, error) { return nil, errors.New("reset") })
	b.wait("k1", "r1", lost)
	b.waiting(t, 1)
	go func() {
		<-lost.closed
		b.wait("k1", "r1", newFakeLink(opens(t)))
	}()
	if _, err := b.hub.Open(context.Background(), asked); err != nil {
		t.Fatal(err)
	}
	if e := b.trail.await(t, "agent.tunnel_failed"); e.Details["outcome"] != "agent_lost" {
		t.Errorf("%+v", e)
	}
}

func TestOpen_Refusals(t *testing.T) {
	b := newBench(t)
	for name, change := range map[string]func(*agentlink.TunnelRequest){
		"no session": func(r *agentlink.TunnelRequest) { r.SessionID = "" }, "no port": func(r *agentlink.TunnelRequest) { r.Address = "10.0.0.1" },
		"port 0": func(r *agentlink.TunnelRequest) { r.Address = "10.0.0.1:0" }, "no host": func(r *agentlink.TunnelRequest) { r.Address = ":22" },
		"no site": func(r *agentlink.TunnelRequest) { r.Site = "" },
	} {
		in := asked
		change(&in)
		if _, err := b.hub.Open(context.Background(), in); code(err) != agentlink.CodeInvalid {
			t.Errorf("%s: %v", name, err)
		}
	}
	in := asked
	in.Site = "rome"
	if _, err := b.hub.Open(context.Background(), in); code(err) != agentlink.CodeUnknownSite {
		t.Errorf("an unknown site: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := b.hub.Open(ctx, asked); code(err) != agentlink.CodeSiteUnreachable {
		t.Errorf("a site without an agent: %v", err)
	}
	b.trail.await(t, "agent.site_unreachable")
}

// An agent of one site is never asked for another's.
func TestOpen_StaysInItsSite(t *testing.T) {
	b := newBench(t)
	b.enrolled(t, "a1", "k1")
	if _, err := b.CreateSite(context.Background(), Actor{ID: "alice"}, "rome", ""); err != nil {
		t.Fatal(err)
	}
	l := newFakeLink(opens(t))
	b.wait("k1", "r1", l)
	b.waiting(t, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	in := asked
	in.Site = "rome"
	if _, err := b.hub.Open(ctx, in); code(err) != agentlink.CodeSiteUnreachable || l.opened != 0 {
		t.Errorf("%v, and paris was asked %d times", err, l.opened)
	}
}

func TestRevocation_CutsLinksAndTunnels(t *testing.T) {
	for _, where := range []string{"here", "elsewhere, seen at the next tunnel", "elsewhere, seen at the next reading"} {
		here := where == "here"
		b := newBench(t)
		a := b.enrolled(t, "a1", "k1")
		b.wait("k1", "r1", newFakeLink(opens(t)))
		tunnel, err := b.hub.Open(context.Background(), asked)
		if err != nil {
			t.Fatal(err)
		}
		idle := newFakeLink(opens(t))
		b.wait("k1", "r1", idle)
		b.waiting(t, 1)
		if here {
			err = b.Revoke(context.Background(), Actor{ID: "alice"}, "paris", "a1")
		} else {
			err = b.store.Revoke(context.Background(), a.ID, "alice")
			if where == "elsewhere, seen at the next tunnel" {
				ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
				if _, openErr := b.hub.Open(ctx, asked); openErr == nil || idle.opened != 0 {
					t.Errorf("a revoked agent was asked for a tunnel: %v", openErr)
				}
				cancel()
			} else {
				b.hub.Refresh(context.Background())
			}
		}
		if err != nil {
			t.Fatal(err)
		}
		if !closedSoon(tunnel.Conn) {
			t.Errorf("%s: the tunnel of a revoked agent is open", where)
		}
		tunnel.Done(0, 0)
		if e := b.trail.await(t, "agent.tunnel_closed"); e.Details["reason"] != ReasonRevoked {
			t.Errorf("%s: %+v", where, e)
		}
		select {
		case <-idle.closed:
		case <-time.After(2 * time.Second):
			t.Errorf("%s: a waiting link of a revoked agent is open", where)
		}
		if b.hub.Known("k1") {
			t.Errorf("%s: the key of a revoked agent is known", where)
		}
		if err := <-b.wait("k1", "r1", newFakeLink(opens(t))); !errors.Is(err, ErrNotRegistered) {
			t.Errorf("%s: a revoked agent waits: %v", where, err)
		}
	}
}

func TestRegisterThatCannotBeRead(t *testing.T) {
	b := newBench(t)
	b.enrolled(t, "a1", "k1")
	b.wait("k1", "r1", newFakeLink(opens(t)))
	tunnel, err := b.hub.Open(context.Background(), asked)
	if err != nil {
		t.Fatal(err)
	}
	l := newFakeLink(opens(t))
	b.wait("k1", "r1", l)
	b.waiting(t, 1)
	b.store.set(true)
	if _, err := b.hub.Open(context.Background(), asked); code(err) != agentlink.CodeUnavailable || l.opened != 0 {
		t.Errorf("a tunnel opened without the register: %v", err)
	}
	now := time.Now()
	b.hub.now = func() time.Time { return now.Add(RegisterGrace - time.Second) }
	b.hub.Refresh(context.Background())
	_ = tunnel.Conn.SetReadDeadline(time.Now().Add(50 * time.Millisecond))
	if _, err := tunnel.Conn.Read(make([]byte, 1)); !isTimeout(err) {
		t.Fatalf("the tunnel was cut before the grace ended: %v", err)
	}
	b.hub.now = func() time.Time { return now.Add(RegisterGrace + time.Second) }
	b.hub.Refresh(context.Background())
	if !closedSoon(tunnel.Conn) {
		t.Error("the tunnel outlives a register nobody can read")
	}
}

func TestTwoProcessesWithOneKey(t *testing.T) {
	b := newBench(t)
	b.enrolled(t, "a1", "k1")
	b.wait("k1", "first", newFakeLink(opens(t)))
	tunnel, err := b.hub.Open(context.Background(), asked)
	if err != nil {
		t.Fatal(err)
	}
	first := newFakeLink(opens(t))
	b.wait("k1", "first", first)
	b.waiting(t, 1)
	b.wait("k1", "second", newFakeLink(opens(t)))
	b.trail.await(t, "agent.replaced")
	<-first.closed
	first.mu.Lock()
	refused := first.refused
	first.mu.Unlock()
	if refused != agentlink.RefusedReplaced || !closedSoon(tunnel.Conn) {
		t.Errorf("the first was told %q", refused)
	}
	b.waiting(t, 1)
}

func TestWaitingLinksAreBounded(t *testing.T) {
	b := newBench(t)
	b.enrolled(t, "a1", "k1")
	for range maxWaiting {
		b.wait("k1", "r", newFakeLink(opens(t)))
	}
	b.waiting(t, maxWaiting)
	if err := <-b.wait("k1", "r", newFakeLink(opens(t))); !errors.Is(err, ErrFull) {
		t.Errorf("one more: %v", err)
	}
}

func TestTunnelsAreSharedBetweenAgentsAndBounded(t *testing.T) {
	b := newBench(t)
	b.enrolled(t, "a1", "k1")
	b.enrolled(t, "a2", "k2")
	counts := map[string]int{}
	for range 6 {
		b.wait("k1", "r", newFakeLink(opens(t)))
		b.wait("k2", "r", newFakeLink(opens(t)))
		b.waiting(t, 2)
		tunnel, err := b.hub.Open(context.Background(), asked)
		if err != nil {
			t.Fatal(err)
		}
		counts[tunnel.agent.Name]++
		b.hub.mu.Lock()
		for _, a := range b.hub.agents {
			for w := range a.waiting {
				w.Close()
			}
		}
		b.hub.mu.Unlock()
		b.waiting(t, 0)
	}
	if counts["a1"] != 3 || counts["a2"] != 3 {
		t.Errorf("shared as %v", counts)
	}
	b.hub.mu.Lock()
	for _, a := range b.hub.agents {
		a.opening = agentlink.MaxTunnels
	}
	b.hub.mu.Unlock()
	l := newFakeLink(opens(t))
	b.wait("k1", "r", l)
	b.waiting(t, 1)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if _, err := b.hub.Open(ctx, asked); code(err) != agentlink.CodeSiteUnreachable || l.opened != 0 {
		t.Errorf("past the bound: %v", err)
	}
}

func TestStopping_AccountsForEveryTunnel(t *testing.T) {
	b := newBench(t)
	b.enrolled(t, "a1", "k1")
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() { b.hub.Run(ctx); close(stopped) }()
	b.wait("k1", "r", newFakeLink(opens(t)))
	tunnel, err := b.hub.Open(context.Background(), asked)
	if err != nil {
		t.Fatal(err)
	}
	go func() { closedSoon(tunnel.Conn); time.Sleep(50 * time.Millisecond); tunnel.Done(1, 2) }()
	cancel()
	<-stopped
	if e := b.trail.last("agent.tunnel_closed"); e.Details["reason"] != ReasonStopping {
		t.Errorf("Run ended before the tunnel was accounted for: %+v", e)
	}
	if p, _ := b.store.Connected(context.Background()); len(p) != 0 {
		t.Errorf("an instance that stopped is still said to hold %v", p)
	}
}

// An update of this service must not cut whoever works in a remote site.
func TestStopping_LeavesTheOpenTunnelsTheirTime(t *testing.T) {
	for _, c := range []struct {
		what   string
		after  func(*testing.T, *bench, *Tunnel)
		reason string
		took   time.Duration
	}{
		{"it finishes", func(_ *testing.T, _ *bench, tunnel *Tunnel) {
			time.Sleep(time.Minute)
			_ = tunnel.Conn.Close()
		}, ReasonEnded, time.Minute},
		{"its time is over", func(*testing.T, *bench, *Tunnel) {}, ReasonStopping, 5 * time.Minute},
		{"its agent is revoked", func(t *testing.T, b *bench, tunnel *Tunnel) {
			time.Sleep(30 * time.Second)
			if err := b.store.Revoke(t.Context(), tunnel.agent.ID, "alice"); err != nil { // by another instance
				t.Error(err)
			}
		}, ReasonRevoked, 30 * time.Second},
	} {
		t.Run(c.what, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				b := newBench(t)
				b.enrolled(t, "a1", "k1")
				b.hub.Drain = 5 * time.Minute
				ctx, cancel := context.WithCancel(t.Context())
				stopped := make(chan struct{})
				go func() { b.hub.Run(ctx); close(stopped) }()
				used, idle := newFakeLink(opens(t)), newFakeLink(opens(t))
				b.wait("k1", "r", used)
				b.waiting(t, 1)
				tunnel, err := b.hub.Open(t.Context(), asked)
				if err != nil {
					t.Fatal(err)
				}
				b.wait("k1", "r", idle)
				b.waiting(t, 1)
				go func() { // as the relay does
					for buf := make([]byte, 1); ; {
						if _, err := tunnel.Conn.Read(buf); err != nil {
							tunnel.Done(1, 2)
							return
						}
					}
				}()
				began := time.Now()
				cancel()
				synctest.Wait()
				select {
				case <-idle.Lost():
				default:
					t.Error("the agent is left waiting on an instance that stops")
				}
				if _, err := b.hub.Open(t.Context(), asked); code(err) != agentlink.CodeUnavailable {
					t.Errorf("a new tunnel: %v", err)
				}
				if err := b.hub.Wait(t.Context(), "k1", "r", "v", "a", newFakeLink(opens(t))); !errors.Is(err, ErrNotRegistered) {
					t.Errorf("a new link: %v", err)
				}
				c.after(t, b, tunnel)
				<-stopped
				if took := time.Since(began); took < c.took || took > c.took+RegisterInterval+2*time.Second {
					t.Errorf("stopped after %s, want %s", took, c.took)
				}
				if e := b.trail.last("agent.tunnel_closed"); e.Details["reason"] != c.reason {
					t.Errorf("%+v, want %s", e, c.reason)
				}
			})
		})
	}
}

func TestEnrolment(t *testing.T) {
	b := newBench(t)
	ctx, alice := context.Background(), Actor{ID: "alice"}
	e, err := b.DeclareAgent(ctx, alice, "paris", "a1")
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range b.trail.events {
		for _, v := range x.Details {
			if v == e.Token || v == hashToken(e.Token) {
				t.Errorf("the token is on the audit trail: %+v", x)
			}
		}
	}
	if _, err := b.DeclareAgent(ctx, alice, "paris", "a1"); !errors.Is(err, domain.ErrAlreadyExists) {
		t.Errorf("twice the same name: %v", err)
	}
	if _, err := b.Enrol(ctx, "oba_nothing", "k", ""); !errors.Is(err, domain.ErrBadToken) {
		t.Errorf("an unknown token: %v", err)
	}
	if _, err := b.Enrol(ctx, "", "k", ""); !errors.Is(err, domain.ErrBadToken) {
		t.Errorf("no token: %v", err)
	}
	second, err := b.NewToken(ctx, alice, "paris", "a1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.Enrol(ctx, e.Token, "k", ""); !errors.Is(err, domain.ErrBadToken) {
		t.Errorf("a token that was replaced: %v", err)
	}
	b.now = func() time.Time { return time.Now().Add(TokenLifetime + time.Second) }
	if _, err := b.Enrol(ctx, second.Token, "k", ""); !errors.Is(err, domain.ErrBadToken) {
		t.Errorf("an expired token: %v", err)
	}
	b.now = time.Now
	if _, err := b.Enrol(ctx, second.Token, "k", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Enrol(ctx, second.Token, "k2", ""); !errors.Is(err, domain.ErrBadToken) {
		t.Errorf("a token used twice: %v", err)
	}
	if _, err := b.NewToken(ctx, alice, "paris", "a1"); !errors.Is(err, domain.ErrAlreadyIn) {
		t.Errorf("a token for an enrolled agent: %v", err)
	}
	// A key that was revoked does not come back under another agent.
	if err := b.Revoke(ctx, alice, "paris", "a1"); err != nil {
		t.Fatal(err)
	}
	again, err := b.DeclareAgent(ctx, alice, "paris", "a1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.Enrol(ctx, again.Token, "k", ""); !errors.Is(err, domain.ErrKeyTaken) {
		t.Errorf("a revoked key enrolled again: %v", err)
	}
	// The token of an agent revoked before it enrolled is worth nothing.
	if err := b.Revoke(ctx, alice, "paris", "a1"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Enrol(ctx, again.Token, "k3", ""); !errors.Is(err, domain.ErrBadToken) {
		t.Errorf("the token of a revoked agent: %v", err)
	}
	for i := range agentlink.MaxAgents {
		if _, err := b.DeclareAgent(ctx, alice, "paris", "b"+strconv.Itoa(i)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := b.DeclareAgent(ctx, alice, "paris", "b9"); !errors.Is(err, domain.ErrTooManyAgents) {
		t.Errorf("one agent too many: %v", err)
	}
	// Without the audit nothing is declared, enrolled or revoked.
	b.trail.down = true
	_, siteErr := b.CreateSite(ctx, alice, "rome", "")
	if err := b.Revoke(ctx, alice, "paris", "b0"); !errors.Is(err, ErrAuditUnavailable) || !errors.Is(siteErr, ErrAuditUnavailable) {
		t.Errorf("without the audit: %v, %v", err, siteErr)
	}
	if ok, _ := b.SiteExists(ctx, "rome"); ok {
		t.Error("a site was created without the audit")
	}
	if _, err := b.store.Agent(ctx, "paris", "b0"); err != nil {
		t.Error("an agent was revoked without the audit")
	}
}

// The agent is revoked while the target answers: the tunnel that comes back is not given.
func TestRevocation_DuringTheOpening(t *testing.T) {
	b := newBench(t)
	b.enrolled(t, "a1", "k1")
	asking, answer := make(chan struct{}), make(chan struct{})
	conn := opens(t)
	b.wait("k1", "r1", newFakeLink(func() (net.Conn, error) { close(asking); <-answer; return conn() }))
	b.waiting(t, 1)
	go func() {
		<-asking
		if err := b.Revoke(context.Background(), Actor{ID: "alice"}, "paris", "a1"); err != nil {
			t.Error(err)
		}
		close(answer)
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if tunnel, err := b.hub.Open(ctx, asked); err == nil {
		t.Fatalf("a tunnel of a revoked agent: %+v", tunnel)
	}
	if e := b.trail.await(t, "agent.tunnel_failed"); e.Details["outcome"] != "agent_lost" {
		t.Errorf("%+v", e)
	}
}
