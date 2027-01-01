package interfaces

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/pkg/targetdial"
	"github.com/openbastion/openbastion/pkg/workbench"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/application"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/domain"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/engine"
)

// Auditor writes what the lifecycle of a session does not.
type Auditor interface {
	// client is "native" for a connection of a native client, and empty for one of the workbench.
	AuditOpened(ctx context.Context, sessionID, protocol, mode, client string) error
	// AuditIdentityRefused: a native client asked for another role or another database than the account's.
	AuditIdentityRefused(ctx context.Context, sessionID string) error
	AuditTargetRefused(ctx context.Context, sessionID string, details map[string]string) error
}

// Databases is what serves the connections once their ticket is spent.
type Databases struct {
	Listener  *proxycore.Listener
	Engines   map[string]engine.Engine // by protocol: those DATABASE_ENGINES names
	Limits    *domain.ConnectionLimiter
	Workbench *application.Workbench
	Audit     Auditor
	// Sites: the targets of remote sites are reached here (ADR-0250).
	Sites bool

	mu       sync.Mutex
	next     uint64
	sessions map[string]map[uint64]context.CancelCauseFunc
	closing  bool
	serving  sync.WaitGroup
}

const (
	codeTooManyConnections = "too_many_connections"
	codeAuditUnavailable   = "audit_unavailable"
	codeStopping           = application.EndStopping
	endWriteTimeout        = 2 * time.Second
)

var errStopping = &proxycore.ScreenFailure{Code: codeStopping, Err: errors.New("the proxy stops")}

// handleWorkbench takes the Gateway's private channel: a one-use ticket, and nothing about the target.
func (s *HTTPServer) handleWorkbench(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.pending == nil || s.databases == nil {
		http.Error(w, "database workbench unavailable", http.StatusServiceUnavailable)
		return
	}
	if r.URL.RawQuery != "" {
		http.Error(w, "query parameters are not accepted", http.StatusBadRequest)
		return
	}
	ticket, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || ticket == "" {
		http.Error(w, "invalid connection ticket", http.StatusUnauthorized)
		return
	}
	pending, err := s.pending.Consume(ticket)
	if err != nil {
		http.Error(w, "invalid connection ticket", http.StatusUnauthorized)
		return
	}
	// The caller is the Gateway, proven by its certificate: a browser's origin is the Gateway's to judge.
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{workbench.ProxySubprotocol}, InsecureSkipVerify: true})
	if err != nil {
		return
	}
	conn.SetReadLimit(workbench.MaxRequestBytes)
	defer s.live.Hold()() // until the browser is told why it ended
	err = s.databases.serve(r.Context(), socket{conn}, pending)
	if err != nil {
		log.Printf("database-proxy: connection of session %s ended: %v", pending.SessionID, err)
	}
	end, _ := json.Marshal(workbench.End{Type: workbench.TypeEnd, Code: application.EndCode(err)})
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), endWriteTimeout)
	defer cancel()
	_ = conn.Write(ctx, websocket.MessageText, end)
	_ = conn.Close(websocket.StatusNormalClosure, "database connection ended")
}

type socket struct{ conn *websocket.Conn }

// Read ends with the connection, not with its context: websocket closes a connection whose read is
// cancelled, and the browser would never be told why its session ended.
func (s socket) Read(ctx context.Context) ([]byte, error) {
	kind, data, err := s.conn.Read(context.WithoutCancel(ctx))
	if err == nil && kind != websocket.MessageText {
		return []byte("binary"), nil // read as what it is: not a message of the contract
	}
	return data, err
}

// Write, like Read, does not end with its context, for the same reason: a message being written when
// the session is cut has endWriteTimeout to leave, and a later one is not written.
func (s socket) Write(ctx context.Context, data []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	writeCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	defer cancel()
	stop := context.AfterFunc(ctx, func() { time.AfterFunc(endWriteTimeout, cancel) })
	defer stop()
	return s.conn.Write(writeCtx, websocket.MessageText, data)
}

// serve runs one connection, from the credential to the end of what it opened.
func (d *Databases) serve(ctx context.Context, stream application.Stream, pending domain.PendingSession) error {
	meta := proxycore.SessionMetadata{SessionID: pending.SessionID, ActorID: pending.ActorID, Site: pending.Site, ScopeToken: string(pending.ScopeToken), ExpiresAt: pending.ExpiresAt}
	return d.Listener.ServeRecorded(ctx, meta, func(ctx context.Context, cred *proxycore.Credential) error {
		ctx, leave, err := d.enter(ctx, pending, cred)
		if err != nil {
			return err
		}
		defer leave()
		target, ok := d.Engines[pending.Protocol]
		if !ok {
			return &proxycore.ScreenFailure{Code: engine.CodeConfiguration, Err: errors.New("no such engine")}
		}
		mode := cred.DatabaseMode
		conn, err := target.Open(ctx, cred)
		cred.Purge() // the target has taken it, or never will
		if err != nil {
			return d.notOpened(ctx, pending.SessionID, err)
		}
		defer conn.Close()
		if err := d.Audit.AuditOpened(ctx, pending.SessionID, pending.Protocol, mode, ""); err != nil {
			return &proxycore.ScreenFailure{Code: codeAuditUnavailable, Err: err}
		}
		d.Workbench.Budgets.Open(pending.SessionID, pending.ExpiresAt)
		ready, err := json.Marshal(workbench.Ready{Type: workbench.TypeReady, Protocol: pending.Protocol, Mode: mode, Version: conn.Version()})
		if err != nil {
			return err
		}
		if err := stream.Write(ctx, ready); err != nil {
			return context.Cause(ctx)
		}
		err = d.Workbench.Serve(ctx, stream, conn, pending.SessionID)
		if errors.Is(err, proxycore.ErrRecordingUnavailable) {
			// Its session is no longer recorded: none of its connections goes on (ADR-0237 §8).
			d.cut(pending.SessionID, proxycore.ErrRecordingUnavailable)
		}
		return err
	})
}

// enter counts a connection among those of its session, of its person and of its target.
func (d *Databases) enter(ctx context.Context, pending domain.PendingSession, cred *proxycore.Credential) (context.Context, func(), error) {
	ctx, leave, err := d.join(ctx, pending.SessionID)
	if err != nil {
		return nil, nil, err
	}
	release, err := d.Limits.Acquire(cred.Site+"/"+cred.TargetHost, pending.ActorID, pending.SessionID)
	if err != nil {
		leave()
		return nil, nil, &proxycore.ScreenFailure{Code: codeTooManyConnections, Err: err}
	}
	return ctx, func() { release(); leave() }, nil
}

// notOpened is why the target of a session was not opened.
func (d *Databases) notOpened(ctx context.Context, sessionID string, err error) error {
	var refused *targetdial.RefusedError
	if errors.As(err, &refused) {
		_ = d.Audit.AuditTargetRefused(context.WithoutCancel(ctx), sessionID, refused.RefusalDetails())
	}
	if cause := context.Cause(ctx); cause != nil {
		return cause
	}
	return err
}

// join puts a connection among those of its session, which end together when it can no longer be
// recorded, or when the proxy stops.
func (d *Databases) join(ctx context.Context, sessionID string) (context.Context, func(), error) {
	ctx, cancel := context.WithCancelCause(ctx)
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closing {
		cancel(nil)
		return nil, nil, errStopping
	}
	d.next++
	id := d.next
	if d.sessions == nil {
		d.sessions = map[string]map[uint64]context.CancelCauseFunc{}
	}
	if d.sessions[sessionID] == nil {
		d.sessions[sessionID] = map[uint64]context.CancelCauseFunc{}
	}
	d.sessions[sessionID][id] = cancel
	d.serving.Add(1)
	return ctx, func() {
		cancel(nil)
		d.mu.Lock()
		delete(d.sessions[sessionID], id)
		if len(d.sessions[sessionID]) == 0 {
			delete(d.sessions, sessionID)
		}
		d.mu.Unlock()
		d.serving.Done()
	}, nil
}

func (d *Databases) cut(sessionID string, cause error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, cancel := range d.sessions[sessionID] {
		cancel(cause)
	}
}

// Stop ends every connection, and waits until each has recorded how its statement did, or ctx ends.
func (d *Databases) Stop(ctx context.Context) {
	d.mu.Lock()
	d.closing = true
	for _, session := range d.sessions {
		for _, cancel := range session {
			cancel(errStopping)
		}
	}
	d.mu.Unlock()
	done := make(chan struct{})
	go func() { d.serving.Wait(); close(done) }()
	select {
	case <-done:
	case <-ctx.Done():
	}
}
