package interfaces

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"math"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/openbastion/openbastion/pkg/agentlink"
	"github.com/openbastion/openbastion/pkg/agentlink/hostevents"
	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/services/recording-audit/host-telemetry/internal/application"
	"github.com/openbastion/openbastion/services/recording-audit/host-telemetry/internal/domain"
)

const (
	// maxArriving bounds the connections that have not shown a registered key or a good token yet, and
	// maxArrivingPerAddress those of one address: many hosts may come through one load balancer.
	maxArriving           = 256
	maxArrivingPerAddress = 64
	// maxPerKey bounds those of one agent, which needs one; a second replaces one whose end nobody saw.
	maxPerKey = 4

	maxVersion = 64
	maxArch    = 16
)

// AgentServer is the public port. Anyone may knock; whoever does is given little, and little time. An
// agent posts batches and reads what became of them: nothing here tells it to do anything.
type AgentServer struct {
	Credentials *mtls.Credentials
	Service     *application.Service

	arrivals agentlink.Arrivals
	mu       sync.Mutex
	byKey    map[string]int
}

// arrived is a connection whose handshake is over. http.Server must not see TLS in it: it would look for a
// protocol of its own behind the name ours negotiates.
type arrived struct {
	net.Conn
	protocol, key string
	leave         func()
}

func (c *arrived) Close() error {
	defer c.leave()
	return c.Conn.Close()
}

type arrivedKey struct{}

// Serve takes the agents that come to ln, until ctx ends.
func (s *AgentServer) Serve(ctx context.Context, ln net.Listener) error {
	config := agentlink.Telemetry.ServerTLS(s.Credentials, func(key string) bool { return s.Service.Known(ctx, key) })
	s.arrivals.Max, s.arrivals.PerAddress, s.byKey = maxArriving, maxArrivingPerAddress, map[string]int{}
	conns := make(chan net.Conn)
	server := &http.Server{
		Handler: http.HandlerFunc(s.serve), ReadHeaderTimeout: agentlink.AnswerTimeout, ReadTimeout: 30 * time.Second, WriteTimeout: 30 * time.Second,
		IdleTimeout: 3 * time.Minute, MaxHeaderBytes: 4 << 10, ErrorLog: log.New(io.Discard, "", 0), // whoever knocks fills no log
		ConnContext: func(ctx context.Context, c net.Conn) context.Context { return context.WithValue(ctx, arrivedKey{}, c) },
	}
	stop := context.AfterFunc(ctx, func() {
		_ = ln.Close()
		_ = server.Close() // a batch that is not acknowledged comes again
	})
	defer stop()
	go func() { _ = server.Serve(&handedOver{conns: conns, done: ctx.Done(), address: ln.Addr()}) }()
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
		leave, ok := s.arrivals.Arrive(conn)
		if !ok {
			_ = conn.Close()
			continue
		}
		go func() {
			c := s.welcome(ctx, tls.Server(conn, config), leave)
			if c == nil {
				return
			}
			select {
			case conns <- c:
			case <-ctx.Done():
				_ = c.Close()
			}
		}()
	}
}

// welcome does the handshake. An agent whose key is known is then counted with its own.
func (s *AgentServer) welcome(ctx context.Context, conn *tls.Conn, leave func()) *arrived {
	_ = conn.SetDeadline(time.Now().Add(agentlink.AnswerTimeout))
	if err := conn.HandshakeContext(ctx); err != nil {
		_ = conn.Close()
		leave()
		return nil
	}
	_ = conn.SetDeadline(time.Time{})
	state := conn.ConnectionState()
	c := &arrived{Conn: conn, protocol: state.NegotiatedProtocol, key: agentlink.KeyOf(state.PeerCertificates[0]), leave: leave}
	if c.protocol != agentlink.Telemetry.Link {
		return c // it counts as arriving for as long as it is there
	}
	leave()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.byKey[c.key] >= maxPerKey {
		_ = conn.Close()
		return nil
	}
	s.byKey[c.key]++
	c.leave = sync.OnceFunc(func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.byKey[c.key]--; s.byKey[c.key] == 0 {
			delete(s.byKey, c.key)
		}
	})
	return c
}

// handedOver is the listener of connections already accepted.
type handedOver struct {
	conns   <-chan net.Conn
	done    <-chan struct{}
	address net.Addr
}

func (l *handedOver) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}
func (l *handedOver) Close() error   { return nil }
func (l *handedOver) Addr() net.Addr { return l.address }

func (s *AgentServer) serve(w http.ResponseWriter, r *http.Request) {
	c, _ := r.Context().Value(arrivedKey{}).(*arrived)
	if c == nil {
		http.Error(w, "", http.StatusInternalServerError)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	switch {
	case r.Method == http.MethodPost && c.protocol == agentlink.Telemetry.Link && r.URL.Path == hostevents.BatchPath:
		s.batch(ctx, w, r, c.key)
	case r.Method == http.MethodPost && c.protocol == agentlink.Telemetry.Enroll && r.URL.Path == hostevents.EnrollPath:
		w.Header().Set("Connection", "close")
		s.enrol(ctx, w, r, c.key)
	default:
		w.Header().Set("Connection", "close")
		w.WriteHeader(http.StatusNotFound)
	}
}

func (s *AgentServer) batch(ctx context.Context, w http.ResponseWriter, r *http.Request, key string) {
	refuse := func(status int) {
		w.Header().Set("Connection", "close")
		w.WriteHeader(status)
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, hostevents.MaxBatchBytes))
	if err != nil {
		refuse(http.StatusBadRequest)
		return
	}
	b, err := hostevents.Decode(body)
	if err != nil {
		refuse(http.StatusBadRequest)
		return
	}
	b.Version, b.Arch = agentlink.Printable(b.Version, maxVersion), agentlink.Printable(b.Arch, maxArch)
	sum := sha256.Sum256(body)
	taken, err := s.Service.Take(ctx, key, b, hex.EncodeToString(sum[:]))
	switch {
	case errors.Is(err, domain.ErrNotFound): // revoked since it connected
		refuse(http.StatusForbidden)
	case err != nil:
		log.Printf("host-telemetry: a batch could not be kept: %v", err)
		refuse(http.StatusServiceUnavailable)
	case taken.Wait > 0:
		w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(taken.Wait.Seconds()))))
		w.WriteHeader(http.StatusTooManyRequests)
	case !taken.Kept:
		writeJSON(w, http.StatusConflict, hostevents.Ack{Last: taken.Last, SHA256: taken.SHA256, LastAt: taken.LastAt})
	default:
		writeJSON(w, http.StatusOK, hostevents.Ack{Last: taken.Last})
	}
}

func (s *AgentServer) enrol(ctx context.Context, w http.ResponseWriter, r *http.Request, key string) {
	var in hostevents.EnrollRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, agentlink.MaxMessage)).Decode(&in); err != nil || in.Token == "" {
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	h, err := s.Service.Enrol(ctx, in.Token, key, agentlink.Printable(in.Version, maxVersion))
	switch {
	case err == nil:
		log.Printf("host-telemetry: the agent of %s enrolled, key %s", h.Name, key)
		writeJSON(w, http.StatusOK, hostevents.EnrollAnswer{Host: h.Name})
	case errors.Is(err, domain.ErrBadToken), errors.Is(err, domain.ErrKeyTaken):
		w.WriteHeader(http.StatusForbidden)
	default:
		log.Printf("host-telemetry: an enrolment could not be answered: %v", err)
		w.WriteHeader(http.StatusServiceUnavailable)
	}
}
