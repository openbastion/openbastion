package application

import (
	"context"
	"errors"
	"log"
	"math/rand/v2"
	"net"
	"strconv"
	"sync"
	"time"

	"github.com/openbastion/openbastion/pkg/agentlink"
	"github.com/openbastion/openbastion/services/proxy/agent-control/internal/domain"
)

const (
	// RegisterInterval is how often an instance reads the register again: a revoked agent is cut within it.
	RegisterInterval = 5 * time.Second
	// RegisterGrace is how long the tunnels outlive a register that cannot be read.
	RegisterGrace = 60 * time.Second

	auditTimeout = 5 * time.Second
	// maxWaiting is what one agent may leave waiting here: more than it needs, since its connections
	// arrive where the load balancer sends them.
	maxWaiting = 2 * agentlink.WaitingLinks
)

// Why a tunnel ended, or an agent was cut.
const (
	ReasonEnded      = "ended"
	ReasonRevoked    = "agent_revoked"
	ReasonReplaced   = "agent_replaced"
	ReasonUnreadable = "register_unreadable"
	ReasonStopping   = "agent_control_stopping"
)

var (
	ErrNotRegistered = errors.New("the agent is not on the register")
	ErrFull          = errors.New("the agent has enough waiting links here")
	errStopping      = errors.New("this instance is stopping")
	ErrTunnelLimit   = errors.New("the agent has as many tunnels as it may")
)

// Link is one waiting connection of an agent.
type Link interface {
	// Ping asks for a sign of life.
	Ping(ctx context.Context, instances int) error
	// Open turns the link into the tunnel to a target. A *agentlink.TunnelError is the agent's answer;
	// any other error means the link is lost, and that nothing was relayed.
	Open(ctx context.Context, tunnel, host string, port int) (net.Conn, error)
	// Refuse closes the link, and tells the agent why.
	Refuse(category string)
	// Lost is closed when the agent leaves a link that waits.
	Lost() <-chan struct{}
	Close()
}

type waitingLink struct {
	Link
	taken   chan struct{}
	pinging bool
}

type connectedAgent struct {
	domain.Agent
	run, version, arch string
	since              time.Time
	waiting            map[*waitingLink]struct{}
	opening            int // links taken, whose tunnel is not there yet
	tunnels            map[*Tunnel]struct{}
}

func (a *connectedAgent) empty() bool {
	return len(a.waiting) == 0 && len(a.tunnels) == 0 && a.opening == 0
}

// Hub holds the links and the tunnels of this instance.
type Hub struct {
	Instance string
	// Drain is what the open tunnels are left to finish once this instance is told to stop.
	Drain time.Duration
	store domain.Store
	audit Auditor
	now   func() time.Time

	mu        sync.Mutex
	register  map[string]domain.Agent // by key
	readAt    time.Time
	instances int
	stopping  bool                       // nothing new comes in
	agents    map[string]*connectedAgent // by ID
	changed   chan struct{}              // closed, then replaced, when a link comes free
	open      int                        // tunnels not Done, those of an agent already cut included
	events    sync.WaitGroup
}

func NewHub(instance string, store domain.Store, audit Auditor) *Hub {
	return &Hub{Instance: instance, store: store, audit: audit, now: time.Now, instances: 1,
		register: map[string]domain.Agent{}, agents: map[string]*connectedAgent{}, changed: make(chan struct{})}
}

// Known says whether a key may open a link, from the register as last read: whoever knocks does not make
// this service ask its database anything.
func (h *Hub) Known(key string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	_, ok := h.register[key]
	return ok
}

// Instances is how many instances of Agent Control run.
func (h *Hub) Instances() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.instances
}

// Refresh reads the register, and cuts the agents that are no longer on it. When it cannot be read for
// RegisterGrace, no tunnel is left: nobody could say that one of them is still allowed.
func (h *Hub) Refresh(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, RegisterInterval)
	defer cancel()
	agents, err := h.store.Enrolled(ctx)
	if err != nil {
		log.Printf("agent-control: the register cannot be read: no tunnel is opened: %v", err)
		h.mu.Lock()
		late := !h.readAt.IsZero() && h.now().Sub(h.readAt) >= RegisterGrace
		var cut []*Tunnel
		if late {
			for _, a := range h.agents {
				for t := range a.tunnels {
					cut = append(cut, t)
				}
			}
		}
		h.mu.Unlock()
		for _, t := range cut {
			t.cut(ReasonUnreadable)
		}
		return
	}
	register, may := make(map[string]domain.Agent, len(agents)), make(map[string]bool, len(agents))
	for _, a := range agents {
		register[a.KeySHA256], may[a.ID] = a, true
	}
	h.mu.Lock()
	h.register, h.readAt = register, h.now()
	var gone []string
	for id := range h.agents {
		if !may[id] {
			gone = append(gone, id)
		}
	}
	h.mu.Unlock()
	for _, id := range gone {
		h.Cut(id, ReasonRevoked)
	}
}

// Run keeps the register and the presence of this instance up to date until ctx ends. It then leaves the
// open tunnels the time of Drain, and cuts what is left.
func (h *Hub) Run(ctx context.Context) {
	// On its own: an audit that does not answer must not delay the register.
	watched := make(chan struct{})
	go func() { defer close(watched); h.watchSites(ctx) }()
	defer func() { <-watched }()
	tick := time.NewTicker(RegisterInterval)
	defer tick.Stop()
	for {
		h.Refresh(ctx)
		h.beat(ctx)
		select {
		case <-ctx.Done():
			h.drain(tick.C)
			h.stop()
			return
		case <-tick.C:
		}
	}
}

func (h *Hub) beat(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, RegisterInterval)
	defer cancel()
	n, err := h.store.Beat(ctx, h.Instance, h.presence())
	if err != nil {
		log.Printf("agent-control: this instance could not say that it runs: %v", err)
		return
	}
	h.mu.Lock()
	h.instances = max(n, 1)
	h.mu.Unlock()
}

func (h *Hub) presence() []domain.Presence {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]domain.Presence, 0, len(h.agents))
	for id, a := range h.agents {
		out = append(out, domain.Presence{AgentID: id, Instance: h.Instance, Waiting: len(a.waiting), Tunnels: len(a.tunnels),
			Version: a.version, Arch: a.arch, Since: a.since})
	}
	return out
}

// drain lets the open tunnels finish. The agents take their waiting links to the other instances, and a
// revocation still cuts within RegisterInterval.
func (h *Hub) drain(tick <-chan time.Time) {
	h.mu.Lock()
	h.stopping = true
	var links []*waitingLink
	for _, a := range h.agents {
		for w := range a.waiting {
			links = append(links, w)
		}
	}
	h.mu.Unlock()
	for _, w := range links {
		w.Close()
	}
	ctx := context.Background()
	h.leave(ctx) // the agents look for no link here any more
	if left := h.openTunnels(); left > 0 && h.Drain > 0 {
		log.Printf("agent-control: stopping: no new tunnel; %d open, given %s to finish", left, h.Drain)
	}
	end := time.NewTimer(h.Drain)
	defer end.Stop()
	look := time.NewTicker(100 * time.Millisecond)
	defer look.Stop()
	for h.openTunnels() > 0 {
		select {
		case <-end.C:
			log.Printf("agent-control: stopping: %d tunnel(s) still open are cut", h.openTunnels())
			return
		case <-tick:
			h.Refresh(ctx)
		case <-look.C:
		}
	}
}

func (h *Hub) leave(ctx context.Context) {
	ctx, cancel := context.WithTimeout(ctx, auditTimeout)
	defer cancel()
	if err := h.store.Leave(ctx, h.Instance); err != nil {
		log.Printf("agent-control: this instance could not say that it stops: %v", err)
	}
}

func (h *Hub) stop() {
	h.mu.Lock()
	ids := make([]string, 0, len(h.agents))
	for id := range h.agents {
		ids = append(ids, id)
	}
	h.mu.Unlock()
	for _, id := range ids {
		h.Cut(id, ReasonStopping)
	}
	// Each tunnel says what it carried once its connections are closed.
	for end := time.Now().Add(auditTimeout); h.openTunnels() > 0 && time.Now().Before(end); {
		time.Sleep(20 * time.Millisecond)
	}
	h.events.Wait() // each one is bounded
}

// Wait holds link until it is taken for a tunnel, lost, or refused: ErrNotRegistered or ErrFull. run,
// version and arch are what the agent says of itself.
func (h *Hub) Wait(ctx context.Context, key, run, version, arch string, link Link) error {
	h.mu.Lock()
	agent, ok := h.register[key]
	if !ok || h.stopping {
		h.mu.Unlock()
		return ErrNotRegistered
	}
	a := h.agents[agent.ID]
	var old *connectedAgent
	if a != nil && a.run != run {
		// Two processes with one key: the last to come is kept (ADR-0250), and the trail shows it.
		old, a = a, nil
	}
	appeared := a == nil
	if appeared {
		a = &connectedAgent{Agent: agent, run: run, version: version, arch: arch, since: h.now().UTC(),
			waiting: map[*waitingLink]struct{}{}, tunnels: map[*Tunnel]struct{}{}}
		h.agents[agent.ID] = a
	}
	if len(a.waiting) >= maxWaiting {
		h.mu.Unlock()
		return ErrFull
	}
	w := &waitingLink{Link: link, taken: make(chan struct{})}
	a.waiting[w] = struct{}{}
	h.freed()
	h.mu.Unlock()

	if old != nil {
		h.close(old, ReasonReplaced)
		h.later(agentEvent("", "agent.replaced", agent, map[string]string{"instance": h.Instance}))
	} else if appeared {
		h.later(agentEvent("", "agent.connected", agent, said(version, map[string]string{"instance": h.Instance})))
	}

	for {
		beat := time.NewTimer(agentlink.Heartbeat*3/4 + rand.N(agentlink.Heartbeat/4))
		select {
		case <-w.taken:
			beat.Stop()
			return nil
		case <-link.Lost():
			beat.Stop()
			h.lose(a, w)
			return nil
		case <-ctx.Done():
			beat.Stop()
			h.lose(a, w)
			return ctx.Err()
		case <-beat.C:
		}
		if !h.hold(a, w) {
			<-w.taken
			return nil
		}
		pingCtx, cancel := context.WithTimeout(ctx, agentlink.AnswerTimeout)
		err := link.Ping(pingCtx, h.Instances())
		cancel()
		if err != nil {
			h.lose(a, w)
			return nil
		}
		h.mu.Lock()
		w.pinging = false
		h.freed()
		h.mu.Unlock()
	}
}

// hold keeps w from being taken while it is asked for a sign of life; false: it was taken already.
func (h *Hub) hold(a *connectedAgent, w *waitingLink) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if _, waits := a.waiting[w]; !waits {
		return false
	}
	w.pinging = true
	return true
}

func (h *Hub) lose(a *connectedAgent, w *waitingLink) {
	w.Close()
	h.mu.Lock()
	delete(a.waiting, w)
	h.left(a)
	h.mu.Unlock()
}

// left forgets an agent that holds nothing here any more. h.mu is held.
func (h *Hub) left(a *connectedAgent) {
	if !a.empty() || h.agents[a.ID] != a {
		return
	}
	delete(h.agents, a.ID)
	h.later(agentEvent("", "agent.lost", a.Agent, map[string]string{"instance": h.Instance}))
}

// freed wakes those who wait for a link. h.mu is held.
func (h *Hub) freed() {
	close(h.changed)
	h.changed = make(chan struct{})
}

// Cut closes everything an agent holds here.
func (h *Hub) Cut(id, reason string) {
	h.mu.Lock()
	a := h.agents[id]
	delete(h.agents, id)
	for key, r := range h.register {
		if r.ID == id && reason == ReasonRevoked {
			delete(h.register, key)
		}
	}
	h.mu.Unlock()
	if a != nil {
		h.close(a, reason)
	}
}

// close cuts a, which h.agents no longer holds: a tunnel being opened finds that out.
func (h *Hub) close(a *connectedAgent, reason string) {
	h.mu.Lock()
	var links []*waitingLink
	for w := range a.waiting {
		links = append(links, w)
		delete(a.waiting, w)
		close(w.taken)
	}
	var tunnels []*Tunnel
	for t := range a.tunnels {
		tunnels = append(tunnels, t)
	}
	h.mu.Unlock()
	for _, w := range links {
		if reason == ReasonReplaced {
			go w.Refuse(agentlink.RefusedReplaced) // it does not come back at once
		} else {
			w.Close()
		}
	}
	for _, t := range tunnels {
		t.cut(reason)
	}
}

// take gives a link of the site, from the agent with the fewest tunnels, and what to wait on otherwise.
func (h *Hub) take(site string) (*connectedAgent, *waitingLink, <-chan struct{}, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.stopping {
		return nil, nil, nil, errStopping
	}
	var best *connectedAgent
	var link *waitingLink
	full := false
	for _, a := range h.agents {
		if a.Site != site {
			continue
		}
		if len(a.tunnels)+a.opening >= agentlink.MaxTunnels {
			full = true
			continue
		}
		if best != nil && len(best.tunnels)+best.opening <= len(a.tunnels)+a.opening {
			continue
		}
		for w := range a.waiting {
			if !w.pinging {
				best, link = a, w
				break
			}
		}
	}
	if best == nil {
		if full {
			return nil, nil, h.changed, ErrTunnelLimit
		}
		return nil, nil, h.changed, nil
	}
	delete(best.waiting, link)
	best.opening++
	close(link.taken)
	return best, link, nil, nil
}

// Tunnel is an open connection to a target, through an agent.
type Tunnel struct {
	ID    string
	Conn  net.Conn
	hub   *Hub
	agent *connectedAgent
	in    agentlink.TunnelRequest

	mu     sync.Mutex
	reason string
}

func (t *Tunnel) cut(reason string) {
	t.mu.Lock()
	if t.reason == "" {
		t.reason = reason
	}
	t.mu.Unlock()
	_ = t.Conn.Close()
}

// Done says what the tunnel carried, once it has ended. The bytes are counted here, not by the agent.
func (t *Tunnel) Done(toTarget, fromTarget int64) {
	h := t.hub
	h.mu.Lock()
	delete(t.agent.tunnels, t)
	h.left(t.agent)
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		h.open--
		h.mu.Unlock()
	}()
	t.mu.Lock()
	reason := t.reason
	t.mu.Unlock()
	if reason == "" {
		reason = ReasonEnded
	}
	h.later(tunnelEvent("agent.tunnel_closed", t.agent.Agent, t.in, map[string]string{"tunnel": t.ID, "reason": reason,
		"bytes_to_target": strconv.FormatInt(toTarget, 10), "bytes_from_target": strconv.FormatInt(fromTarget, 10)}, true))
}

// Open is a tunnel to a target of a site, or a *agentlink.TunnelError. The audit event is written before
// the agent is asked. A link that turns out to be lost is replaced by another: nothing had gone through it.
func (h *Hub) Open(ctx context.Context, in agentlink.TunnelRequest) (*Tunnel, error) {
	host, port, ok := address(in.Address)
	if !ok || !agentlink.ValidName(in.Site) || !in.ValidPurpose() || len(in.SessionID) > 128 || len(in.ActorID) > 256 || len(in.AccountID) > 256 {
		return nil, &agentlink.TunnelError{Code: agentlink.CodeInvalid}
	}
	ctx, cancel := context.WithTimeout(ctx, agentlink.OpenTimeout)
	defer cancel()
	if _, err := h.store.Site(ctx, in.Site); err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return nil, &agentlink.TunnelError{Code: agentlink.CodeUnknownSite}
		}
		log.Printf("agent-control: %s: the register cannot be read: %v", in.For(), err)
		return nil, &agentlink.TunnelError{Code: agentlink.CodeUnavailable}
	}
	for {
		a, link, changed, err := h.take(in.Site)
		if errors.Is(err, errStopping) {
			return nil, &agentlink.TunnelError{Code: agentlink.CodeUnavailable}
		}
		if link == nil {
			select {
			case <-changed:
				continue
			case <-ctx.Done():
			}
			if err != nil {
				log.Printf("agent-control: %s: site %s: %v", in.For(), in.Site, err)
			}
			details := map[string]string{"site": in.Site}
			h.later(askedEvent("agent.site_unreachable", in, details, false))
			return nil, &agentlink.TunnelError{Code: agentlink.CodeSiteUnreachable}
		}
		t, err := h.openOn(ctx, a, link, in, host, port)
		if err != nil {
			link.Close()
			h.mu.Lock()
			a.opening--
			h.left(a)
			h.mu.Unlock()
			var said *agentlink.TunnelError
			if !errors.As(err, &said) && ctx.Err() == nil {
				log.Printf("agent-control: a waiting link of agent %s was lost: %v", a.ID, err)
				continue
			}
			if said == nil {
				said = &agentlink.TunnelError{Code: agentlink.CodeSiteUnreachable}
			}
			return nil, said
		}
		return t, nil
	}
}

func (h *Hub) openOn(ctx context.Context, a *connectedAgent, link *waitingLink, in agentlink.TunnelRequest, host string, port int) (*Tunnel, error) {
	// Asked now, and not of the register last read: a revoked agent gets nothing more.
	may, err := h.store.MayConnect(ctx, a.ID)
	if err != nil {
		log.Printf("agent-control: %s: the register cannot be read: %v", in.For(), err)
		return nil, &agentlink.TunnelError{Code: agentlink.CodeUnavailable}
	}
	if !may {
		h.Cut(a.ID, ReasonRevoked)
		return nil, errors.New("the agent was revoked")
	}
	id := randomHex(16)
	// Before the agent is asked anything: without the audit there is no tunnel (ADR-0008).
	if err := h.audit.Emit(ctx, tunnelEvent("agent.tunnel_requested", a.Agent, in, map[string]string{"tunnel": id, "instance": h.Instance}, true)); err != nil {
		log.Printf("agent-control: %s: a tunnel cannot be written to the audit trail, it is not opened: %v", in.For(), err)
		return nil, &agentlink.TunnelError{Code: agentlink.CodeUnavailable}
	}
	failed := func(outcome string, more map[string]string) {
		details := map[string]string{"tunnel": id, "outcome": outcome}
		for k, v := range more {
			details[k] = v
		}
		h.later(tunnelEvent("agent.tunnel_failed", a.Agent, in, details, false))
	}
	conn, err := link.Open(ctx, id, host, port)
	if err != nil {
		var said *agentlink.TunnelError
		if !errors.As(err, &said) {
			failed("agent_lost", nil)
			return nil, err
		}
		more := map[string]string{"said_by": "agent"} // its word, and marked as such (ADR-0250 § 21)
		if said.Category != "" {
			more["category"] = said.Category
		}
		failed(said.Code, more)
		return nil, err
	}
	t := &Tunnel{ID: id, Conn: conn, hub: h, agent: a, in: in}
	h.mu.Lock()
	if h.agents[a.ID] != a { // cut in the meantime
		h.mu.Unlock()
		failed("agent_lost", nil)
		return nil, errors.New("the agent was cut")
	}
	a.opening--
	a.tunnels[t] = struct{}{}
	h.open++
	h.mu.Unlock()
	return t, nil
}

func (h *Hub) openTunnels() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.open
}

func tunnelEvent(action string, a domain.Agent, in agentlink.TunnelRequest, more map[string]string, success bool) domain.Event {
	details := map[string]string{"site": in.Site, "agent": a.Name, "agent_id": a.ID, "address": in.Address}
	for k, v := range more {
		details[k] = v
	}
	return askedEvent(action, in, details, success)
}

// askedEvent is about the session a tunnel was asked for, or about the account outside of any session.
func askedEvent(action string, in agentlink.TunnelRequest, details map[string]string, success bool) domain.Event {
	if in.AccountID != "" {
		details["account_id"] = in.AccountID
	}
	if in.Purpose != "" {
		details["purpose"] = in.Purpose
	}
	e := domain.Event{ActorID: in.ActorID, Action: action, ResourceType: "session", ResourceID: in.SessionID, Details: details, Success: success}
	if in.SessionID == "" {
		e.ResourceType, e.ResourceID = "account", in.AccountID
	}
	return e
}

func said(version string, details map[string]string) map[string]string {
	if version != "" {
		details["agent_said_version"] = version
	}
	return details
}

// later writes an event that changes nothing whether it is written or not: what it says has happened.
func (h *Hub) later(e domain.Event) {
	h.events.Add(1)
	go func() {
		defer h.events.Done()
		ctx, cancel := context.WithTimeout(context.Background(), auditTimeout)
		defer cancel()
		if err := h.audit.Emit(ctx, e); err != nil {
			log.Printf("agent-control: %s of %s %s is not on the audit trail: %v", e.Action, e.ResourceType, e.ResourceID, err)
		}
	}()
}

func address(s string) (host string, port int, ok bool) {
	host, p, err := net.SplitHostPort(s)
	n, perr := strconv.Atoi(p)
	return host, n, err == nil && perr == nil && host != "" && len(host) <= 253 && n > 0 && n <= 65535
}
