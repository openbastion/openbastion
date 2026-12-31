package interfaces

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/pkg/targetdial"
	"github.com/openbastion/openbastion/pkg/workbench"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/application"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/domain"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/engine"
)

const canary = "s3cr3t-canary"

// platform is the Vault, the recorder, the audit and the target of one proxy.
type platform struct {
	mu       sync.Mutex
	events   []string
	recorded []string
	down     bool          // the recorder
	hold     chan struct{} // an entry waits until it is closed
	openErr  error
	vaultErr error
	auditErr error
	secrets  [][]byte
	closed   int
}

func (p *platform) FetchCredential(context.Context, string, string) (proxycore.Fetched, error) {
	if p.vaultErr != nil {
		return proxycore.Fetched{}, p.vaultErr
	}
	return proxycore.Fetched{Type: "password", Material: []byte(canary), TargetHost: "db.internal:5432", TargetUser: "app", TargetDatabase: "crm", DatabaseMode: "read_only"}, nil
}

func (p *platform) note(event string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.events = append(p.events, event)
	return nil
}
func (p *platform) EmitEvent(_ context.Context, action, _, _ string, _ bool) error {
	return p.note(action)
}
func (p *platform) AuditOpened(_ context.Context, _, protocol, mode, client string) error {
	if p.auditErr != nil {
		return p.auditErr
	}
	return p.note(strings.TrimSpace("opened " + protocol + " " + mode + " " + client))
}
func (p *platform) AuditIdentityRefused(context.Context, string) error { return p.note("identity") }
func (p *platform) AuditTargetRefused(context.Context, string, map[string]string) error {
	return p.note("refused")
}
func (p *platform) Ready(context.Context) error { return nil }
func (p *platform) RecordBatch(context.Context, []proxycore.CommandEntry) error {
	return errors.New("no")
}
func (p *platform) Record(_ context.Context, e application.Entry) error {
	p.mu.Lock()
	hold := p.hold
	p.mu.Unlock()
	if hold != nil {
		_ = p.note("waits")
		<-hold
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.down {
		return errors.New("recorder down")
	}
	if e.Outcome != nil {
		p.recorded = append(p.recorded, "outcome "+e.Outcome.State)
	} else {
		p.recorded = append(p.recorded, e.Statement)
	}
	return nil
}
func (p *platform) Open(_ context.Context, cred *proxycore.Credential) (engine.Connection, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.secrets = append(p.secrets, cred.Material())
	if p.openErr != nil {
		return nil, p.openErr
	}
	return &connection{p}, nil
}
func (p *platform) seen(what func() []string) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return strings.Join(what(), " | ")
}

type connection struct{ p *platform }

func (c *connection) Execute(ctx context.Context, statement string, _ engine.Limits) engine.Answer {
	if statement == "wait" {
		<-ctx.Done()
		return engine.Answer{State: engine.StateCancelled}
	}
	return engine.Answer{State: engine.StateOK}
}
func (c *connection) Transaction() string                { return engine.TransactionIdle }
func (c *connection) Undo() string                       { return "ROLLBACK" }
func (c *connection) Explore(r workbench.Request) string { return r.What }
func (c *connection) Version() string                    { return "16.4" }
func (c *connection) Lost() bool                         { return false }
func (c *connection) Close()                             { c.p.mu.Lock(); c.p.closed++; c.p.mu.Unlock() }

type rig struct {
	t      *testing.T
	p      *platform
	server *HTTPServer
	live   *proxycore.LiveSessions
	url    string
}

func newRig(t *testing.T) *rig {
	t.Helper()
	p := &platform{}
	listener := proxycore.NewListener(proxycore.NewCredentialFetcher(p, "database-proxy"), proxycore.NewTerminator(p))
	listener.Recording = proxycore.RecordingConfig{Policy: proxycore.RecordingRequired, Strict: p, Gate: p}
	limits, err := domain.NewConnectionLimiter(domain.DefaultConnectionLimits())
	if err != nil {
		t.Fatal(err)
	}
	pending, err := domain.NewTicketStore(16, nil)
	if err != nil {
		t.Fatal(err)
	}
	server := NewHTTPServer(pending, listener.Live, "db-proxy:8092", listener.Admit).WithDatabases(&Databases{Listener: listener,
		Engines: map[string]engine.Engine{"postgresql": p}, Limits: limits, Audit: p,
		Workbench: &application.Workbench{Settings: application.DefaultSettings(), Recorder: p, Memory: domain.NewMemory(512 << 20), Budgets: domain.NewBudgets(nil)}})
	srv := httptest.NewServer(server.Routes())
	t.Cleanup(srv.Close)
	return &rig{t: t, p: p, server: server, live: listener.Live, url: srv.URL}
}

func (r *rig) ticket(session string) string {
	r.t.Helper()
	rec := httptest.NewRecorder()
	r.server.Routes().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/internal/v1/establish-session",
		strings.NewReader(`{"session_id":"`+session+`","actor_id":"alice","protocol":"postgresql","vault_scope_token":"scope","ttl_seconds":300}`)))
	var out establishSessionResponse
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &out) != nil {
		r.t.Fatalf("establish: %d %s", rec.Code, rec.Body)
	}
	return out.ConnectionTicket
}

func (r *rig) dial(ticket string) (*websocket.Conn, int) {
	conn, resp, err := websocket.Dial(context.Background(), r.url+"/internal/v1/workbench", &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": {"Bearer " + ticket}}, Subprotocols: []string{workbench.ProxySubprotocol}})
	if err != nil {
		if resp == nil {
			r.t.Fatal(err)
		}
		return nil, resp.StatusCode
	}
	r.t.Cleanup(func() { _ = conn.CloseNow() })
	return conn, 0
}

func (r *rig) read(conn *websocket.Conn) string {
	r.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, data, err := conn.Read(ctx)
	if err != nil {
		return "closed: " + err.Error()
	}
	return string(data)
}

func (r *rig) query(conn *websocket.Conn, text string) {
	r.t.Helper()
	if err := conn.Write(context.Background(), websocket.MessageText, []byte(`{"type":"query","id":"q","text":"`+text+`"}`)); err != nil {
		r.t.Fatal(err)
	}
}

func (r *rig) waitRecorded(what string) {
	r.t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !strings.Contains(r.p.seen(func() []string { return r.p.recorded }), what); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			r.t.Fatalf("%q was not recorded", what)
		}
	}
}

func (r *rig) revoke(session string) int {
	rec := httptest.NewRecorder()
	r.server.Routes().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/internal/v1/revoke-session", strings.NewReader(`{"session_id":"`+session+`","ttl_seconds":300}`)))
	return rec.Code
}

func TestWorkbench_OpensOnceAndSaysNothingOfTheTarget(t *testing.T) {
	r := newRig(t)
	ticket := r.ticket("s1")
	conn, _ := r.dial(ticket)
	ready := r.read(conn)
	if ready != `{"type":"ready","protocol":"postgresql","mode":"read_only","version":"16.4"}` {
		t.Fatal(ready)
	}
	for _, b := range r.p.secrets[0] {
		if b != 0 {
			t.Fatal("the secret is still in memory once the target is open")
		}
	}
	r.query(conn, "SELECT 1")
	if got := r.read(conn); !strings.HasPrefix(got, `{"type":"result","id":"q","state":"ok"`) || strings.Contains(got, "db.internal") || strings.Contains(got, canary) {
		t.Fatal(got)
	}
	for _, bad := range []string{ticket, "", "another"} {
		if _, status := r.dial(bad); status != http.StatusUnauthorized {
			t.Errorf("ticket %q: %d", bad, status)
		}
	}
	if events := r.p.seen(func() []string { return r.p.events }); !strings.Contains(events, "opened postgresql read_only") {
		t.Fatal(events)
	}
}

// Revocation during a statement: it is stopped, its outcome recorded, the browser told, the target
// closed, and the Broker answered only after all of it.
func TestWorkbench_ARevocationStopsWhatRuns(t *testing.T) {
	r := newRig(t)
	conn, _ := r.dial(r.ticket("s1"))
	r.read(conn)
	r.query(conn, "wait")
	r.waitRecorded("wait")
	if code := r.revoke("s1"); code != http.StatusOK {
		t.Fatalf("revoke: %d", code)
	}
	r.waitRecorded("outcome cancelled")
	if r.p.closed != 1 {
		t.Fatal("the target is still open after the revocation was confirmed")
	}
	if got := r.read(conn); got != `{"type":"end","code":"revoked"}` {
		t.Fatal(got)
	}
}

// One connection that can no longer record ends every connection of its session, and of no other.
func TestWorkbench_ALostRecorderCutsTheWholeSession(t *testing.T) {
	r := newRig(t)
	first, _ := r.dial(r.ticket("s1"))
	second, _ := r.dial(r.ticket("s1"))
	other, _ := r.dial(r.ticket("s2"))
	for _, conn := range []*websocket.Conn{first, second, other} {
		r.read(conn)
	}
	r.p.mu.Lock()
	r.p.down = true
	r.p.mu.Unlock()
	r.query(first, "SELECT 1")
	for _, conn := range []*websocket.Conn{first, second} {
		if got := r.read(conn); got != `{"type":"end","code":"recording_lost"}` {
			t.Fatal(got)
		}
	}
	r.p.mu.Lock()
	r.p.down = false
	r.p.mu.Unlock()
	r.query(other, "SELECT 2")
	if got := r.read(other); !strings.Contains(got, `"state":"ok"`) {
		t.Fatalf("another session: %s", got)
	}
}

func TestWorkbench_AFifthConnectionIsRefusedWithoutOpeningTheTarget(t *testing.T) {
	r := newRig(t)
	var conns []*websocket.Conn
	for range workbench.MaxConnectionsPerSession {
		conn, _ := r.dial(r.ticket("s1"))
		r.read(conn)
		conns = append(conns, conn)
	}
	conn, _ := r.dial(r.ticket("s1"))
	if got := r.read(conn); got != `{"type":"end","code":"too_many_connections"}` || len(r.p.secrets) != 4 {
		t.Fatalf("%s; %d targets opened", got, len(r.p.secrets))
	}
	// The place of one that ended is given to the next.
	conns[0].CloseNow()
	deadline := time.Now().Add(5 * time.Second)
	for {
		conn, _ := r.dial(r.ticket("s1"))
		if strings.Contains(r.read(conn), "ready") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the place was not given back")
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestWorkbench_ATargetThatRefusesIsNamedByItsCode(t *testing.T) {
	r := newRig(t)
	r.p.openErr = &proxycore.ScreenFailure{Code: "pin_mismatch", Err: errors.New("db.internal:5432 " + canary)}
	conn, _ := r.dial(r.ticket("s1"))
	if got := r.read(conn); got != `{"type":"end","code":"pin_mismatch"}` {
		t.Fatal(got)
	}
}

// A session that never opened is not told as one that was closed.
func TestWorkbench_AVaultThatRefusesIsNotAPlainEnd(t *testing.T) {
	r := newRig(t)
	r.p.vaultErr = errors.New("fetch-credential: status 503")
	conn, _ := r.dial(r.ticket("s1"))
	if got := r.read(conn); got != `{"type":"end","code":"unavailable"}` || len(r.p.secrets) != 0 {
		t.Fatal(got)
	}
}

func TestWorkbench_AnOpeningThatIsNotAuditedIsUndone(t *testing.T) {
	r := newRig(t)
	r.p.auditErr = errors.New("down")
	conn, _ := r.dial(r.ticket("s1"))
	if got := r.read(conn); got != `{"type":"end","code":"audit_unavailable"}` {
		t.Fatal(got)
	}
	r.p.mu.Lock()
	defer r.p.mu.Unlock()
	if r.p.closed != 1 {
		t.Fatalf("%d connection(s) closed", r.p.closed)
	}
}

// ADR-0222: an address the installation refuses is audited, and its rule is not told to the browser.
func TestWorkbench_ARefusedAddressIsAudited(t *testing.T) {
	r := newRig(t)
	r.p.openErr = &proxycore.ScreenFailure{Code: "target_refused", Err: &targetdial.RefusedError{}}
	conn, _ := r.dial(r.ticket("s1"))
	if got := r.read(conn); got != `{"type":"end","code":"target_refused"}` {
		t.Fatal(got)
	}
	if got := r.p.seen(func() []string { return r.p.events }); !strings.Contains(got, "refused") {
		t.Fatalf("events: %s", got)
	}
}

func TestStop_RecordsWhatRanAndRefusesTheRest(t *testing.T) {
	r := newRig(t)
	conn, _ := r.dial(r.ticket("s1"))
	r.read(conn)
	r.query(conn, "wait")
	r.waitRecorded("wait")
	late := r.ticket("s1")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	r.server.databases.Stop(ctx)
	r.waitRecorded("outcome cancelled")
	if got := r.read(conn); got != `{"type":"end","code":"proxy_stopping"}` {
		t.Fatal(got)
	}
	conn, _ = r.dial(late)
	if got := r.read(conn); got != `{"type":"end","code":"proxy_stopping"}` {
		t.Fatal(got)
	}
}
