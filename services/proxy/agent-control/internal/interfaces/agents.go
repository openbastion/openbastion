package interfaces

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"log"
	"net"
	"sync"
	"time"

	"github.com/openbastion/openbastion/pkg/agentlink"
	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/services/proxy/agent-control/internal/application"
	"github.com/openbastion/openbastion/services/proxy/agent-control/internal/domain"
)

const (
	// maxArriving bounds the connections that have not shown a registered key or a good token yet, and
	// maxArrivingPerAddress those of one address: many sites may come through one load balancer.
	maxArriving           = 256
	maxArrivingPerAddress = 64

	maxVersion = 64
	maxArch    = 16
)

// AgentServer is the public port. Anyone may knock; whoever does is given little, and little time.
type AgentServer struct {
	Credentials *mtls.Credentials
	Service     *application.Service
	Hub         *application.Hub

	mu       sync.Mutex
	arriving map[string]int // by address
	total    int
}

// Serve takes the agents that come to ln, until ctx ends.
func (s *AgentServer) Serve(ctx context.Context, ln net.Listener) error {
	config := agentlink.ServerTLS(s.Credentials, s.Hub.Known)
	stop := context.AfterFunc(ctx, func() { _ = ln.Close() })
	defer stop()
	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			var temporary interface{ Temporary() bool }
			if errors.As(err, &temporary) && temporary.Temporary() { // no descriptor left, say
				time.Sleep(100 * time.Millisecond)
				continue
			}
			return err
		}
		leave, ok := s.arrive(conn)
		if !ok {
			_ = conn.Close()
			continue
		}
		go s.serve(ctx, tls.Server(conn, config), leave)
	}
}

// arrive counts a connection until the function it returns is called, or refuses it.
func (s *AgentServer) arrive(conn net.Conn) (leave func(), ok bool) {
	host, _, err := net.SplitHostPort(conn.RemoteAddr().String())
	if err != nil {
		return nil, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.arriving == nil {
		s.arriving = map[string]int{}
	}
	if s.total >= maxArriving || s.arriving[host] >= maxArrivingPerAddress {
		return nil, false
	}
	s.total++
	s.arriving[host]++
	return sync.OnceFunc(func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.total--
		if s.arriving[host]--; s.arriving[host] == 0 {
			delete(s.arriving, host)
		}
	}), true
}

func (s *AgentServer) serve(ctx context.Context, conn *tls.Conn, leave func()) {
	defer leave()
	_ = conn.SetDeadline(time.Now().Add(agentlink.AnswerTimeout))
	if err := conn.HandshakeContext(ctx); err != nil {
		_ = conn.Close()
		return // whoever knocks fills no log
	}
	state := conn.ConnectionState()
	key := agentlink.KeyOf(state.PeerCertificates[0])
	first, err := agentlink.Read(conn)
	if err != nil {
		_ = conn.Close()
		return
	}
	version, arch := agentlink.Printable(first.Version, maxVersion), agentlink.Printable(first.Arch, maxArch)
	if state.NegotiatedProtocol == agentlink.EnrollProtocol {
		defer conn.Close()
		s.enrol(ctx, conn, first, key, version)
		return
	}
	if first.Type != agentlink.TypeHello || first.Run == "" || len(first.Run) > 64 {
		refuse(conn, agentlink.RefusedInvalid)
		return
	}
	if err := agentlink.Write(conn, agentlink.Message{Type: agentlink.TypeWelcome, Instance: s.Hub.Instance, Instances: s.Hub.Instances()}); err != nil {
		_ = conn.Close()
		return
	}
	_ = conn.SetDeadline(time.Time{})
	leave() // it is known now, and counted by the hub
	link := newLink(conn)
	switch err := s.Hub.Wait(ctx, key, first.Run, version, arch, link); {
	case errors.Is(err, application.ErrFull):
		refuse(conn, agentlink.RefusedFull)
	case errors.Is(err, application.ErrNotRegistered):
		refuse(conn, agentlink.RefusedKey)
	}
}

func (s *AgentServer) enrol(ctx context.Context, conn net.Conn, m agentlink.Message, key, version string) {
	if m.Type != agentlink.TypeEnroll || m.Token == "" {
		refuse(conn, agentlink.RefusedInvalid)
		return
	}
	agent, err := s.Service.Enrol(ctx, m.Token, key, version)
	switch {
	case err == nil:
		log.Printf("agent-control: agent %s of site %s enrolled, key %s", agent.Name, agent.Site, key)
		_ = agentlink.Write(conn, agentlink.Message{Type: agentlink.TypeEnrolled, Site: agent.Site, Agent: agent.Name})
	case errors.Is(err, domain.ErrBadToken):
		refuse(conn, agentlink.RefusedToken)
	case errors.Is(err, domain.ErrKeyTaken):
		refuse(conn, agentlink.RefusedKey)
	default:
		log.Printf("agent-control: an enrolment could not be answered: %v", err)
		refuse(conn, agentlink.RefusedBusy)
	}
}

func refuse(conn net.Conn, category string) {
	_ = conn.SetWriteDeadline(time.Now().Add(agentlink.AnswerTimeout))
	_ = agentlink.Write(conn, agentlink.Message{Type: agentlink.TypeRefused, Category: category})
	_ = conn.Close()
}

// link is one waiting connection. One goroutine reads it: that is how an agent that leaves is noticed
// at once. It stops at the message that opens the tunnel, whose bytes follow.
type link struct {
	conn    net.Conn
	answers chan agentlink.Message
	lost    chan struct{}
}

func newLink(conn net.Conn) *link {
	l := &link{conn: conn, answers: make(chan agentlink.Message, 1), lost: make(chan struct{})}
	go func() {
		for {
			m, err := agentlink.Read(conn)
			if err != nil {
				close(l.lost)
				return
			}
			select {
			case l.answers <- m:
			default: // it answers what nobody asked
				_ = conn.Close()
				close(l.lost)
				return
			}
			if m.Type != agentlink.TypePong {
				return
			}
		}
	}()
	return l
}

var errLost = errors.New("the agent left")

func (l *link) ask(ctx context.Context, m agentlink.Message) (agentlink.Message, error) {
	deadline, _ := ctx.Deadline()
	_ = l.conn.SetWriteDeadline(deadline)
	if err := agentlink.Write(l.conn, m); err != nil {
		return agentlink.Message{}, err
	}
	_ = l.conn.SetWriteDeadline(time.Time{})
	select {
	case answer := <-l.answers:
		return answer, nil
	case <-l.lost:
		return agentlink.Message{}, errLost
	case <-ctx.Done():
		return agentlink.Message{}, ctx.Err()
	}
}

func (l *link) Ping(ctx context.Context, instances int) error {
	answer, err := l.ask(ctx, agentlink.Message{Type: agentlink.TypePing, Instances: instances})
	if err == nil && answer.Type != agentlink.TypePong {
		err = fmt.Errorf("a sign of life was answered by %q", agentlink.Printable(answer.Type, 16))
	}
	return err
}

func (l *link) Open(ctx context.Context, tunnel, host string, port int) (net.Conn, error) {
	answer, err := l.ask(ctx, agentlink.Message{Type: agentlink.TypeOpen, Tunnel: tunnel, Host: host, Port: port})
	if err != nil {
		return nil, err
	}
	switch answer.Type {
	case agentlink.TypeOpened:
		return l.conn, nil
	case agentlink.TypeRefused:
		return nil, &agentlink.TunnelError{Code: agentlink.CodeTargetRefused, Category: agentlink.Printable(answer.Category, 64)}
	case agentlink.TypeFailed:
		return nil, &agentlink.TunnelError{Code: agentlink.CodeTargetUnreachable}
	}
	return nil, fmt.Errorf("an opening was answered by %q", agentlink.Printable(answer.Type, 16))
}

func (l *link) Refuse(category string) { refuse(l.conn, category) }
func (l *link) Lost() <-chan struct{}  { return l.lost }
func (l *link) Close()                 { _ = l.conn.Close() }
