package interfaces

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/openbastion/openbastion/pkg/agentlink"
	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/pkg/targetdial"
	"github.com/openbastion/openbastion/pkg/terminalstream"
	"github.com/openbastion/openbastion/services/proxy/kubernetes-proxy/internal/cluster/clustertest"
	"github.com/openbastion/openbastion/services/proxy/kubernetes-proxy/internal/domain"
)

type vault struct {
	fetched proxycore.Fetched
	mu      sync.Mutex
	given   []byte // the token as the proxy holds it
}

func (v *vault) FetchCredential(_ context.Context, scope, proxy string) (proxycore.Fetched, error) {
	if scope != "scope" || proxy != "kubernetes-proxy" {
		return proxycore.Fetched{}, errors.New("not that scope")
	}
	out := v.fetched
	out.Material = slices.Clone(out.Material)
	v.mu.Lock()
	v.given = out.Material
	v.mu.Unlock()
	return out, nil
}

type event struct {
	action  string
	details map[string]string
}

type auditor struct {
	mu     sync.Mutex
	events []event
	deaf   string        // the action it does not take
	slow   time.Duration // before it takes the event of a command
}

func (a *auditor) add(action string, details map[string]string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if action == a.deaf {
		return errors.New("audit unreachable")
	}
	a.events = append(a.events, event{action, maps.Clone(details)})
	return nil
}
func (a *auditor) EmitEvent(_ context.Context, action, _, _ string, success bool) error {
	return a.add(fmt.Sprintf("%s %t", action, success), nil)
}
func (a *auditor) AuditOpened(_ context.Context, _ string, d map[string]string) error {
	return a.add("opened", d)
}
func (a *auditor) AuditRefused(_ context.Context, _ string, d map[string]string) error {
	return a.add("refused", d)
}
func (a *auditor) AuditProcessMayRemain(_ context.Context, _ string, d map[string]string) error {
	return a.add("may remain", d)
}
func (a *auditor) AuditTargetRefused(_ context.Context, _ string, d map[string]string) error {
	return a.add("address refused", d)
}
func (a *auditor) all() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []string
	for _, e := range a.events {
		text := e.action
		for _, k := range slices.Sorted(maps.Keys(e.details)) {
			text += " " + k + "=" + e.details[k]
		}
		out = append(out, text)
	}
	return strings.Join(out, "; ")
}

type recorder struct {
	mu    sync.Mutex
	lines []string
	down  bool
	hold  chan struct{}
}

func (r *recorder) Ready(context.Context) error { return nil }
func (r *recorder) RecordBatch(_ context.Context, entries []proxycore.CommandEntry) error {
	r.mu.Lock()
	hold := r.hold
	r.mu.Unlock()
	if hold != nil {
		<-hold
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.down {
		return errors.New("recorder down")
	}
	for _, e := range entries {
		r.lines = append(r.lines, e.Command)
	}
	return nil
}
func (r *recorder) set(change func()) { r.mu.Lock(); defer r.mu.Unlock(); change() }
func (r *recorder) all() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return strings.Join(r.lines, "; ")
}

// bench is a proxy in front of a cluster, and what a Gateway does with it.
type bench struct {
	t        *testing.T
	cluster  *clustertest.Server
	vault    *vault
	audit    *auditor
	recorder *recorder
	shells   *Shells
	listener *proxycore.Listener
	proxy    *httptest.Server
}

func newBench(t *testing.T) *bench {
	t.Helper()
	b := &bench{t: t, cluster: clustertest.New(t), audit: &auditor{}, recorder: &recorder{}}
	spec, err := json.Marshal(b.cluster.Target)
	if err != nil {
		t.Fatal(err)
	}
	b.vault = &vault{fetched: proxycore.Fetched{Type: CredentialType, Material: []byte(clustertest.Token), TargetHost: b.cluster.Address(), TargetSpec: spec}}
	b.listener = proxycore.NewListener(proxycore.NewCredentialFetcher(b.vault, "kubernetes-proxy"), proxycore.NewTerminator(b.audit))
	b.listener.Recording = proxycore.RecordingConfig{Policy: proxycore.RecordingRequired, Strict: b.recorder, Gate: b.recorder}
	b.shells = &Shells{Listener: b.listener, Audit: b.audit, Dial: (&net.Dialer{}).DialContext, Max: 2, BytesPerSecond: 1 << 20}
	pending, err := domain.NewTicketStore(16, nil)
	if err != nil {
		t.Fatal(err)
	}
	b.proxy = httptest.NewServer(NewHTTPServer(pending, b.listener.Live, "proxy:8093", b.listener.Admit).WithShells(b.shells).Routes())
	t.Cleanup(b.proxy.Close)
	return b
}

func (b *bench) post(path, body string) (int, string) {
	b.t.Helper()
	resp, err := http.Post(b.proxy.URL+path, "application/json", strings.NewReader(body))
	if err != nil {
		b.t.Fatal(err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(data)
}

func (b *bench) ticket(session string, ttl int) string {
	b.t.Helper()
	status, body := b.post("/internal/v1/establish-session", fmt.Sprintf(`{"session_id":%q,"actor_id":"ann","protocol":"kubernetes","vault_scope_token":"scope","ttl_seconds":%d}`, session, ttl))
	var out establishSessionResponse
	if status != 200 || json.Unmarshal([]byte(body), &out) != nil || out.ProxyEndpoint != "proxy:8093" {
		b.t.Fatalf("establish: %d %s", status, body)
	}
	return out.ConnectionTicket
}

// terminal is the Gateway's end.
type terminal struct {
	t    *testing.T
	conn *websocket.Conn
	got  string
}

func (b *bench) attach(ticket string) (*terminal, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, b.proxy.URL+"/internal/v1/terminal", &websocket.DialOptions{
		HTTPHeader: http.Header{"Authorization": {"Bearer " + ticket}}, Subprotocols: []string{terminalstream.KubernetesProxySubprotocol}})
	if err != nil {
		return nil, err
	}
	b.t.Cleanup(func() { _ = conn.CloseNow() })
	return &terminal{t: b.t, conn: conn}, nil
}

func (b *bench) open(session string) *terminal {
	b.t.Helper()
	term, err := b.attach(b.ticket(session, 600))
	if err != nil {
		b.t.Fatal(err)
	}
	if kind, data, err := term.read(); err != nil || kind != websocket.MessageText || data != `{"channel":"terminal","protocol":"kubernetes","type":"ready"}` {
		b.t.Fatalf("ready: %q %v; %s", data, err, b.audit.all())
	}
	return term
}

func (t *terminal) read() (websocket.MessageType, string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	kind, data, err := t.conn.Read(ctx)
	return kind, string(data), err
}

func (t *terminal) typeIn(s string) {
	t.t.Helper()
	if err := t.conn.Write(context.Background(), websocket.MessageBinary, []byte(s)); err != nil {
		t.t.Fatal(err)
	}
}

func (t *terminal) see(want string) {
	t.t.Helper()
	for !strings.Contains(t.got, want) {
		_, data, err := t.read()
		if err != nil {
			t.t.Fatalf("waiting for %q after %q: %v", want, t.got, err)
		}
		t.got += data
	}
}

// end is why the terminal closed.
func (t *terminal) end() string {
	for {
		_, data, err := t.read()
		var closed websocket.CloseError
		if errors.As(err, &closed) {
			if closed.Code != websocket.StatusNormalClosure && !terminalstream.KnownKubernetesEnd(closed.Reason) {
				t.t.Errorf("the Gateway does not know %q", closed.Reason)
			}
			return closed.Reason
		}
		if err != nil {
			t.t.Fatalf("closed without a reason: %v", err)
		}
		t.got += data
	}
}

func (b *bench) eventually(what string, ok func() bool) {
	b.t.Helper()
	for deadline := time.Now().Add(8 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			b.t.Fatalf("%s: audit %q, recording %q, typed %q", what, b.audit.all(), b.recorder.all(), b.cluster.Typed())
		}
	}
}

const pod = " container=app namespace=shop pod=web-0 pod_uid=uid-1"

func TestTerminal_ARecordedShell(t *testing.T) {
	b := newBench(t)
	term := b.open("s1")
	// The opening is audited after the token is wiped: having read it orders this read after the wipe.
	if opened := b.audit.all(); opened == "" || len(b.vault.given) == 0 || strings.Trim(string(b.vault.given), "\x00") != "" {
		t.Error("the token is still held once the shell is open")
	}
	term.see("/ # ")
	term.typeIn("id\r")
	term.see("id\r")
	if err := term.conn.Write(context.Background(), websocket.MessageText, []byte(`{"type":"resize","cols":133,"rows":44}`)); err != nil {
		t.Fatal(err)
	}
	term.see(`<{"Width":133,"Height":44}>`)
	term.typeIn("exit\r")
	if got := term.end(); got != "session ended" {
		t.Errorf("ended: %q", got)
	}
	if got := b.recorder.all(); got != "kubernetes shell in shop/web-0 container app; session rate limit: 1048576 bytes/s each way; id; exit" {
		t.Errorf("recorded %q", got)
	}
	b.eventually("the end", func() bool { return strings.Contains(b.audit.all(), "terminate") })
	if got := b.audit.all(); got != "opened"+pod+" service_account=web; session.terminate true" {
		t.Errorf("audit %q", got)
	}
	if everything := term.got + b.audit.all() + b.recorder.all(); strings.Contains(everything, clustertest.Token) {
		t.Error("the token came out")
	}
}

// ADR-0238 §12: a line the recorder does not take never leaves, and its session ends.
func TestTerminal_ALineIsRecordedBeforeItsEnter(t *testing.T) {
	b := newBench(t)
	term := b.open("s1")
	term.see("/ # ")
	hold := make(chan struct{})
	b.recorder.set(func() { b.recorder.hold = hold })
	term.typeIn("w")
	term.see("# w")
	term.typeIn("ho\r")
	time.Sleep(100 * time.Millisecond)
	if got := b.cluster.Typed(); got != "w" {
		t.Fatalf("typed %q before the line was recorded", got)
	}
	b.recorder.set(func() { b.recorder.hold = nil })
	close(hold)
	term.see("who\r")

	b.recorder.set(func() { b.recorder.down = true })
	term.typeIn("rm -rf /\r")
	if got := term.end(); got != codeRecording {
		t.Errorf("ended: %q", got)
	}
	if got := b.cluster.Typed(); strings.Contains(got, "rm") {
		t.Errorf("typed %q", got)
	}
	b.eventually("the loss", func() bool {
		return strings.HasSuffix(b.audit.all(), "session.recording_lost false; session.terminate false")
	})
}

// ADR-0238 §5–§10: what does not open, says why, and types nothing.
func TestTerminal_WhatDoesNotOpen(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(*bench)
		code   string
		audit  string
		typed  string
	}{
		"another credential": {func(b *bench) { b.vault.fetched.Type = "password" }, "configuration", "refused detail=the Vault gave no Kubernetes target reason=configuration", ""},
		"no target":          {func(b *bench) { b.vault.fetched.TargetSpec = nil }, "configuration", "refused detail=the Vault gave no Kubernetes target reason=configuration", ""},
		"another cluster": {func(b *bench) {
			target := b.cluster.Target
			target.ServerName = "other.internal"
			b.vault.fetched.TargetSpec, _ = json.Marshal(target)
		}, "pin_mismatch", "refused reason=pin_mismatch; session.tls_certificate_mismatch false", ""},
		"another token": {func(b *bench) { b.vault.fetched.Material = []byte("another.token.of.the.cluster") }, "target_auth_failed", "refused detail=HTTP 401 reason=target_auth_failed; session.target_auth_failed false", ""},
		"a token too broad": {func(b *bench) {
			b.cluster.Rights = `{"status":{"resourceRules":[{"verbs":["get"],"apiGroups":[""],"resources":["secrets"]}]}}`
		}, "token_too_broad", "refused detail=get secrets reason=token_too_broad", ""},
		"a privileged container": {func(b *bench) {
			b.cluster.Pods = []string{clustertest.Pod("uid-1", "", `,"securityContext":{"privileged":true}`)}
		}, "node_access", "refused detail=privileged reason=node_access", ""},
		"an address refused": {func(b *bench) {
			b.shells.Dial = (&targetdial.Dialer{Policy: targetdial.Policy{}}).DialContext
		}, "target_refused", "address refused address=127.0.0.1 category=loopback", ""},
		"a pod replaced": {func(b *bench) {
			b.cluster.Pods = []string{clustertest.Pod("uid-1", "", ""), clustertest.Pod("uid-2", "", "")}
		}, "pod_replaced", "refused reason=pod_replaced", "\x03\x04"},
		"a pod replaced by one of the node": {func(b *bench) {
			b.cluster.Pods = []string{clustertest.Pod("uid-1", "", ""), clustertest.Pod("uid-1", `,"hostPID":true`, "")}
		}, "node_access", "refused detail=hostPID reason=node_access", "\x03\x04"},
		"an audit that does not take it": {func(b *bench) { b.audit.deaf = "opened" }, "audit_unavailable", "", "\x03\x04"},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBench(t)
			tc.change(b)
			term, err := b.attach(b.ticket("s1", 600))
			if err != nil {
				t.Fatal(err)
			}
			_ = term.conn.Write(context.Background(), websocket.MessageBinary, []byte("typed too early"))
			if got := term.end(); got != tc.code || term.got != "" {
				t.Errorf("ended %q after %q", got, term.got)
			}
			want := strings.TrimPrefix(tc.audit+"; session.terminate false", "; ")
			b.eventually("audit", func() bool { return b.audit.all() == want })
			if got := b.cluster.Typed(); got != tc.typed {
				t.Errorf("typed %q", got)
			}
		})
	}
}

// ADR-0238 §14: a cut session forwards nothing more, ends its shell, and says when it may not have.
func TestTerminal_ACutEndsTheShell_AndSaysWhatMayRemain(t *testing.T) {
	for name, tc := range map[string]struct {
		obeys bool
		cut   func(*bench, *terminal)
		code  string
		last  string
	}{
		"revoked": {true, func(b *bench, _ *terminal) {
			if status, body := b.post("/internal/v1/revoke-session", `{"session_id":"s1","ttl_seconds":60}`); status != 200 || !strings.Contains(body, `"connections_cut":1`) {
				b.t.Fatal(status, body)
			}
		}, codeRevoked, "session.revoked true; session.terminate true"},
		"revoked, the program stays": {false, func(b *bench, _ *terminal) {
			if status, body := b.post("/internal/v1/revoke-session", `{"session_id":"s1","ttl_seconds":60}`); status != 200 {
				b.t.Fatal(status, body)
			}
		}, codeRevoked, "may remain" + pod + "; session.revoked true; session.terminate true"},
		"the tab closed":                    {true, func(_ *bench, term *terminal) { _ = term.conn.CloseNow() }, "", "session.terminate true"},
		"the tab closed, the program stays": {false, func(_ *bench, term *terminal) { _ = term.conn.CloseNow() }, "", "may remain" + pod + "; session.terminate true"},
		"the proxy stops":                   {true, func(b *bench, _ *terminal) { b.shells.Stop(context.Background()) }, codeStopping, "session.terminate false"},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBench(t)
			b.cluster.Exec = func(ctx context.Context, conn *websocket.Conn) { b.cluster.Echo(ctx, conn, tc.obeys) }
			term := b.open("s1")
			term.see("/ # ")
			tc.cut(b, term)
			if tc.code != "" {
				if got := term.end(); got != tc.code {
					t.Errorf("ended %q", got)
				}
				if strings.ContainsAny(term.got, "\x03\x04") {
					t.Errorf("the output after the cut was shown: %q", term.got)
				}
			}
			b.eventually("the end", func() bool { return strings.HasSuffix(b.audit.all(), "service_account=web; "+tc.last) })
			if !strings.HasPrefix(b.cluster.Typed(), "\x03\x04") {
				t.Errorf("typed %q", b.cluster.Typed())
			}
		})
	}
}

func TestTerminal_AShellThatDidNotStart_OrThatTheClusterLost(t *testing.T) {
	for name, tc := range map[string]struct{ message, audit string }{
		"not started": {"exec failed: unable to start container process: exec: no such file", "refused reason=shell_unavailable; session.terminate false"},
		"lost":        {"error dialing backend: EOF", "refused detail=the cluster lost the shell reason=shell_unavailable; may remain" + pod + "; session.terminate false"},
	} {
		t.Run(name, func(t *testing.T) {
			b := newBench(t)
			b.cluster.Exec = func(ctx context.Context, conn *websocket.Conn) {
				_ = conn.Write(ctx, websocket.MessageBinary, []byte("\x03"+`{"status":"Failure","reason":"InternalError","message":"`+tc.message+`"}`))
				_ = conn.Close(websocket.StatusNormalClosure, "")
			}
			if got := b.open("s1").end(); got != "shell_unavailable" {
				t.Errorf("ended %q", got)
			}
			b.eventually("the end", func() bool { return strings.HasSuffix(b.audit.all(), "service_account=web; "+tc.audit) })
		})
	}
}

func TestTerminal_EndsWithItsSession(t *testing.T) {
	b := newBench(t)
	term, err := b.attach(b.ticket("s1", 1))
	if err != nil {
		t.Fatal(err)
	}
	if got := term.end(); got != codeExpired {
		t.Errorf("ended %q", got)
	}
	b.eventually("the end", func() bool { return strings.HasSuffix(b.audit.all(), "session.expire true; session.terminate true") })
}

func TestTerminal_ALineBeingRecordedAtTheCutDoesNotLeave(t *testing.T) {
	b := newBench(t)
	// A shell that stays, so that what leaves after the cut is still received.
	b.cluster.Exec = func(ctx context.Context, conn *websocket.Conn) { b.cluster.Echo(ctx, conn, false) }
	term := b.open("s1")
	term.see("/ # ")
	hold := make(chan struct{})
	b.recorder.set(func() { b.recorder.hold = hold })
	term.typeIn("reboot\r")
	time.Sleep(50 * time.Millisecond)
	revoked := make(chan struct{})
	go func() {
		defer close(revoked)
		b.post("/internal/v1/revoke-session", `{"session_id":"s1","ttl_seconds":60}`)
	}()
	b.eventually("the cut", func() bool { return strings.Contains(b.cluster.Typed(), "\x03\x04") })
	close(hold)
	<-revoked
	if got := term.end(); got != codeRevoked {
		t.Errorf("ended %q", got)
	}
	if got := b.cluster.Typed(); strings.Contains(got, "reboot") {
		t.Errorf("typed %q after the cut", got)
	}
}

// ADR-0238 §11: the audit says what the cluster leaves unsaid, and what the account permits.
func TestTerminal_TheAuditSaysWhatWasPermitted(t *testing.T) {
	b := newBench(t)
	target := b.cluster.Target
	target.NodeAccess = true
	b.vault.fetched.TargetSpec, _ = json.Marshal(target)
	b.cluster.Pods = []string{clustertest.Pod("uid-1", `,"hostPID":true`, "")}
	b.cluster.Rights = `{"status":{"incomplete":true}}`
	b.open("s1")
	if got := b.audit.all(); got != "opened container=app namespace=shop node_access=hostPID pod=web-0 pod_uid=uid-1 rights_incomplete=true service_account=web" {
		t.Errorf("audit %q", got)
	}
}

func TestTerminal_APodReplaced_WhoseProgramStays_IsSaid(t *testing.T) {
	b := newBench(t)
	b.cluster.Pods = []string{clustertest.Pod("uid-1", "", ""), clustertest.Pod("uid-2", "", "")}
	b.cluster.Exec = func(ctx context.Context, conn *websocket.Conn) { b.cluster.Echo(ctx, conn, false) }
	term, err := b.attach(b.ticket("s1", 600))
	if err != nil {
		t.Fatal(err)
	}
	if got := term.end(); got != "pod_replaced" {
		t.Errorf("ended %q", got)
	}
	b.eventually("the program", func() bool { return strings.HasPrefix(b.audit.all(), "may remain"+pod+"; refused reason=pod_replaced") })
}

func TestTerminal_ASecretTypedAtAPromptIsNotRecorded(t *testing.T) {
	b := newBench(t)
	b.cluster.Exec = func(ctx context.Context, conn *websocket.Conn) {
		_ = conn.Write(ctx, websocket.MessageBinary, []byte("\x01Password: "))
		for {
			if _, data, err := b.cluster.Input(ctx, conn); err != nil || strings.Contains(data, "\r") {
				clustertest.End(ctx, conn)
				return
			}
		}
	}
	term := b.open("s1")
	term.see("Password: ")
	term.typeIn("hunter2\r")
	term.end()
	if got := b.recorder.all(); strings.Contains(got, "hunter2") || strings.Count(got, ";") != 2 {
		t.Errorf("recorded %q", got)
	}
}

// ADR-0238 §13: the output is held to the rate of the session.
func TestTerminal_IsHeldToItsRate(t *testing.T) {
	b := newBench(t)
	b.shells.BytesPerSecond = 32 << 10
	b.cluster.Exec = func(ctx context.Context, conn *websocket.Conn) {
		for range 6 {
			_ = conn.Write(ctx, websocket.MessageBinary, append([]byte{1}, strings.Repeat("a", 16<<10)...))
		}
		clustertest.End(ctx, conn)
	}
	start := time.Now()
	term := b.open("s1")
	term.end()
	if took := time.Since(start); len(term.got) != 96<<10 || took < time.Second {
		t.Errorf("%d bytes in %s", len(term.got), took)
	}
}

func TestTerminal_AStoppingProxyOpensNothing(t *testing.T) {
	b := newBench(t)
	ticket := b.ticket("s1", 600)
	b.shells.Stop(context.Background())
	term, err := b.attach(ticket)
	if err != nil {
		t.Fatal(err)
	}
	if got := term.end(); got != codeStopping || len(b.cluster.Requests()) != 0 {
		t.Errorf("ended %q, asked %v", got, b.cluster.Requests())
	}
}

func TestRevoke_ATicketNobodyUsed(t *testing.T) {
	b := newBench(t)
	ticket := b.ticket("s1", 600)
	if status, body := b.post("/internal/v1/revoke-session", `{"session_id":"s1","ttl_seconds":60}`); status != 200 || !strings.Contains(body, `"tickets_revoked":1`) {
		t.Fatal(status, body)
	}
	if _, err := b.attach(ticket); err == nil || !strings.Contains(err.Error(), "401") {
		t.Errorf("a revoked ticket: %v", err)
	}
}

func TestTerminal_ATicketOpensOnce_AndSoManyShells(t *testing.T) {
	b := newBench(t)
	ticket := b.ticket("s1", 600)
	if _, err := b.attach(ticket); err != nil {
		t.Fatal(err)
	}
	if _, err := b.attach(ticket); err == nil || !strings.Contains(err.Error(), "401") {
		t.Errorf("a ticket opened twice: %v", err)
	}
	b.open("s2")
	term, err := b.attach(b.ticket("s3", 600))
	if err != nil {
		t.Fatal(err)
	}
	if got := term.end(); got != codeTooMany {
		t.Errorf("a third shell of two: %q", got)
	}
	for want, change := range map[int]func(*http.Request){
		http.StatusBadRequest:       func(r *http.Request) { r.URL.RawQuery = "pod=other" },
		http.StatusUnauthorized:     func(r *http.Request) { r.Header.Del("Authorization") },
		http.StatusMethodNotAllowed: func(r *http.Request) { r.Method = "POST" },
	} {
		r, _ := http.NewRequest("GET", b.proxy.URL+"/internal/v1/terminal", nil)
		r.Header.Set("Authorization", "Bearer "+ticket)
		change(r)
		resp, err := http.DefaultClient.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if resp.StatusCode != want {
			t.Errorf("%d, want %d", resp.StatusCode, want)
		}
	}
}

func TestEstablish_SaysNothingOfTheTarget_AndNeedsTheProxyOn(t *testing.T) {
	b := newBench(t)
	good := `{"session_id":"s1","actor_id":"ann","protocol":"kubernetes","vault_scope_token":"scope","ttl_seconds":60}`
	for name, body := range map[string]string{
		"a pod":            strings.Replace(good, "{", `{"pod":"other",`, 1),
		"another protocol": strings.Replace(good, "kubernetes", "ssh", 1),
		"no actor":         strings.Replace(good, "ann", "", 1),
		"no scope":         strings.Replace(good, `"scope"`, `""`, 1),
		"no end":           strings.Replace(good, "60", "0", 1),
		"too long":         strings.Replace(good, "60", "50000", 1),
		"two bodies":       good + good,
	} {
		if status, _ := b.post("/internal/v1/establish-session", body); status != 400 {
			t.Errorf("%s: %d", name, status)
		}
	}
	b.listener.Recording.Gate = downGate{}
	if status, _ := b.post("/internal/v1/establish-session", good); status != 503 {
		t.Errorf("without a recorder: %d", status)
	}
	pending, _ := domain.NewTicketStore(4, nil)
	off := httptest.NewServer(NewHTTPServer(pending, b.listener.Live, "p:1", b.listener.Admit).Routes())
	defer off.Close()
	b.proxy = off
	if status, body := b.post("/internal/v1/establish-session", good); status != 409 || !strings.Contains(body, Disabled) {
		t.Errorf("turned off: %d %s", status, body)
	}
}

type downGate struct{}

func (downGate) Ready(context.Context) error { return errors.New("down") }

// choosing is a bench whose account selects its pods, web-0 and web-1, by their label.
func choosing(t *testing.T) *bench {
	b := newBench(t)
	const labels = `{"app":"web"}`
	target := b.cluster.Target
	target.Pod, target.PodSelector = "", "app=web"
	b.vault.fetched.TargetSpec, _ = json.Marshal(target)
	b.cluster.List = []string{clustertest.Labelled("web-1", "uid-1", labels, ""), clustertest.Labelled("web-0", "uid-0", labels, ""), clustertest.Labelled("db-0", "uid-2", `{"app":"db"}`, "")}
	b.cluster.Others = []string{"web-1", "db-0"}
	b.cluster.Pods = []string{clustertest.Single("web-1", "uid-1", labels)}
	return b
}

const offer = `{"type":"choose-pod","protocol":"kubernetes","channel":"terminal","pods":["web-0","web-1"],"cut":false}`

// offered opens a terminal up to the choice.
func (b *bench) offered(session string, ttl int) *terminal {
	b.t.Helper()
	term, err := b.attach(b.ticket(session, ttl))
	if err != nil {
		b.t.Fatal(err)
	}
	if kind, data, err := term.read(); err != nil || kind != websocket.MessageText || data != offer {
		b.t.Fatalf("offered %q %v; %s", data, err, b.audit.all())
	}
	return term
}

func (t *terminal) say(text string) {
	t.t.Helper()
	if err := t.conn.Write(context.Background(), websocket.MessageText, []byte(text)); err != nil {
		t.t.Fatal(err)
	}
}

// asked says whether anything but the rights and the list was asked of the cluster.
func (b *bench) askedMore() bool { return len(b.cluster.Requests()) > 2 }

// ADR-0238 §8: the operator chooses in the list, and the shell opens there.
func TestTerminal_ThePodIsChosenInTheList(t *testing.T) {
	b := choosing(t)
	term := b.offered("s1", 600)
	time.Sleep(50 * time.Millisecond)
	if b.askedMore() || b.audit.all() != "" {
		t.Fatalf("before the choice: %v, %s", b.cluster.Requests(), b.audit.all())
	}
	term.say(`{"type":"choose-pod","pod":"web-1"}`)
	if _, data, err := term.read(); err != nil || !strings.Contains(data, `"ready"`) {
		t.Fatalf("%q %v; %s", data, err, b.audit.all())
	}
	term.see("/ # ")
	term.typeIn("id\r")
	term.see("id\r")
	if got := b.audit.all(); got != "opened container=app namespace=shop pod=web-1 pod_selector=app=web pod_uid=uid-1 service_account=web" {
		t.Errorf("audit %q", got)
	}
	if got := b.recorder.all(); !strings.HasPrefix(got, "kubernetes shell in shop/web-1 container app;") || !strings.HasSuffix(got, "; id") {
		t.Errorf("recorded %q", got)
	}
	if got := strings.Join(b.cluster.Requests()[2:], ","); got != "GET /api/v1/namespaces/shop/pods/web-1,GET /api/v1/namespaces/shop/pods/web-1/exec,GET /api/v1/namespaces/shop/pods/web-1" {
		t.Errorf("asked %s", got)
	}
}

// A pod that was not offered does not open, even named by hand; nor does anything that is no choice.
func TestTerminal_WhatIsNotInTheListDoesNotOpen(t *testing.T) {
	for name, tc := range map[string]struct {
		kind   websocket.MessageType
		text   string
		detail string
	}{
		"another pod of the namespace": {websocket.MessageText, `{"type":"choose-pod","pod":"db-0"}`, "not one of the pods offered"},
		"a pod that does not exist":    {websocket.MessageText, `{"type":"choose-pod","pod":"web-9"}`, "not one of the pods offered"},
		"another namespace":            {websocket.MessageText, `{"type":"choose-pod","pod":"web-1","namespace":"bank"}`, "not a choice"},
		"a path":                       {websocket.MessageText, `{"type":"choose-pod","pod":"web-1/exec"}`, "not a choice"},
		"a resize":                     {websocket.MessageText, `{"type":"resize","cols":80,"rows":24}`, "not a choice"},
		"a key typed":                  {websocket.MessageBinary, `{"type":"choose-pod","pod":"web-1"}`, "not a choice"},
	} {
		b := choosing(t)
		term := b.offered("s1", 600)
		if err := term.conn.Write(context.Background(), tc.kind, []byte(tc.text)); err != nil {
			t.Fatal(err)
		}
		if got := term.end(); got != "pod_not_chosen" {
			t.Errorf("%s: ended %q", name, got)
		}
		b.eventually(name, func() bool {
			return b.audit.all() == "refused detail="+tc.detail+" reason=pod_not_chosen; session.terminate false"
		})
		if b.askedMore() {
			t.Errorf("%s: asked %v", name, b.cluster.Requests())
		}
	}
}

func TestTerminal_ThePodChosenMustStillBeTheOneOffered(t *testing.T) {
	for name, tc := range map[string]struct {
		pods  []string
		code  string
		typed string
	}{
		"replaced since the list":           {[]string{clustertest.Single("web-1", "uid-9", `{"app":"web"}`)}, "pod_replaced", ""},
		"its label gone since the list":     {[]string{clustertest.Single("web-1", "uid-1", `{"app":"db"}`)}, "pod_unavailable", ""},
		"its label gone during the opening": {[]string{clustertest.Single("web-1", "uid-1", `{"app":"web"}`), clustertest.Single("web-1", "uid-1", `{}`)}, "pod_unavailable", "\x03\x04"},
	} {
		b := choosing(t)
		b.cluster.Pods = tc.pods
		term := b.offered("s1", 600)
		term.say(`{"type":"choose-pod","pod":"web-1"}`)
		if got := term.end(); got != tc.code || b.cluster.Typed() != tc.typed {
			t.Errorf("%s: ended %q, typed %q", name, got, b.cluster.Typed())
		}
		if got := b.audit.all(); strings.Contains(got, "opened") {
			t.Errorf("%s: %s", name, got)
		}
	}
}

// Whatever ends the session while the operator chooses is said, and nothing opens afterwards.
func TestTerminal_AChoiceThatDoesNotCome(t *testing.T) {
	for name, tc := range map[string]struct {
		ttl   int
		do    func(*bench, *terminal)
		code  string
		audit string
	}{
		"too late": {600, func(*bench, *terminal) {}, "pod_not_chosen", "refused detail=no answer in time reason=pod_not_chosen; session.terminate false"},
		"revoked": {600, func(b *bench, _ *terminal) {
			b.post("/internal/v1/revoke-session", `{"session_id":"s1","ttl_seconds":60}`)
		}, codeRevoked,
			"session.revoked true; session.terminate true"},
		"expired":        {1, func(*bench, *terminal) {}, codeExpired, "session.expire true; session.terminate true"},
		"stopped":        {600, func(b *bench, _ *terminal) { b.shells.Stop(context.Background()) }, codeStopping, "session.terminate false"},
		"the tab closed": {600, func(_ *bench, term *terminal) { _ = term.conn.CloseNow() }, "", "session.terminate true"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b := choosing(t)
			if name == "too late" {
				b.shells.ChoiceTimeout = 300 * time.Millisecond
			}
			term := b.offered("s1", tc.ttl)
			tc.do(b, term)
			if tc.code != "" {
				if got := term.end(); got != tc.code {
					t.Errorf("ended %q", got)
				}
			}
			b.eventually("the end", func() bool { return b.audit.all() == tc.audit })
			if b.askedMore() {
				t.Errorf("asked %v", b.cluster.Requests())
			}
		})
	}
}

// slowWrites calls after with each frame that was sent, before the write that sent it returns.
type slowWrites struct {
	net.Listener
	after func(sent string)
}

func (l slowWrites) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return &slowConn{conn, l.after}, nil
}

type slowConn struct {
	net.Conn
	after func(string)
}

func (c *slowConn) Write(p []byte) (int, error) {
	n, err := c.Conn.Write(p)
	c.after(string(p))
	return n, err
}

// A session that is cut while the proxy still writes to its operator is told why all the same: the
// connection is closed at once when the context of a write ends.
func TestTerminal_ACutDuringAWriteIsStillExplained(t *testing.T) {
	for name, tc := range map[string]struct {
		bench  func(*testing.T) *bench
		during string
	}{
		"the offer of pods": {choosing, `"pods"`},
		"the ready message": {newBench, `"ready"`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			b := tc.bench(t)
			server := httptest.NewUnstartedServer(b.proxy.Config.Handler)
			server.Listener = slowWrites{server.Listener, func(sent string) {
				if strings.Contains(sent, tc.during) {
					go b.shells.Stop(context.Background())
					time.Sleep(100 * time.Millisecond)
				}
			}}
			server.Start()
			defer server.Close()
			b.proxy = server
			term, err := b.attach(b.ticket("s1", 600))
			if err != nil {
				t.Fatal(err)
			}
			if got := term.end(); got != codeStopping {
				t.Errorf("ended %q", got)
			}
		})
	}
}

// The time the operator takes is not taken from the cluster's.
func TestTerminal_ASlowChoiceStillOpens(t *testing.T) {
	b := choosing(t)
	b.shells.OpenTimeout = 700 * time.Millisecond
	term := b.offered("s1", 600)
	time.Sleep(900 * time.Millisecond)
	term.say(`{"type":"choose-pod","pod":"web-1"}`)
	if _, data, err := term.read(); err != nil || !strings.Contains(data, `"ready"`) {
		t.Fatalf("%q %v; %s", data, err, b.audit.all())
	}
}

// A stopping proxy opens no new shell, whether its ticket is asked for or already given; the open one
// goes on, and can open another tab (ADR-0241 §17).
func TestDrain_NewShellsAreRefused_TheOpenOneGoesOn(t *testing.T) {
	b := newBench(t)
	term := b.open("open")
	waiting := b.ticket("waiting", 600)
	b.listener.Live.Drain(context.Background(), 0)
	if status, body := b.post("/internal/v1/establish-session", `{"session_id":"new","actor_id":"ann","protocol":"kubernetes","vault_scope_token":"scope","ttl_seconds":600}`); status != http.StatusServiceUnavailable || !strings.HasPrefix(body, proxycore.ProxyStoppingBody) {
		t.Fatalf("%d %s", status, body)
	}
	late, err := b.attach(waiting)
	if err != nil {
		t.Fatal(err)
	}
	if got := late.end(); got != codeStopping {
		t.Fatalf("the browser is told %q", got)
	}
	// It is told before its place is given back, and there are two.
	b.eventually("the refused shell to leave its place", func() bool {
		b.shells.mu.Lock()
		defer b.shells.mu.Unlock()
		return len(b.shells.open) == 1
	})
	b.open("open")
	term.typeIn("echo still-here\r")
	term.see("still-here")
}

// siteDialer is Agent Control, whose agent reaches the cluster of the bench.
type siteDialer struct {
	mu    sync.Mutex
	asked []agentlink.TunnelRequest
	err   error
}

func (d *siteDialer) Dial(ctx context.Context, in agentlink.TunnelRequest) (net.Conn, error) {
	d.mu.Lock()
	d.asked = append(d.asked, in)
	d.mu.Unlock()
	if d.err != nil {
		return nil, d.err
	}
	return (&net.Dialer{}).DialContext(ctx, "tcp", in.Address)
}

// ADR-0250: every connection to the cluster of a site goes through its agents, and none is looked for
// directly; this proxy's policy would refuse the address, which is the site's to judge.
func TestTerminal_AClusterOfASite(t *testing.T) {
	establish := `{"session_id":"s1","actor_id":"ann","protocol":"kubernetes","vault_scope_token":"scope","ttl_seconds":600,"site":"paris"}`
	setup := func(t *testing.T, sites *siteDialer) (*bench, *terminal) {
		b := newBench(t)
		b.shells.Dial = func(context.Context, string, string) (net.Conn, error) {
			t.Error("connected directly")
			return nil, errors.New("no")
		}
		if status, body := b.post("/internal/v1/establish-session", establish); status != 503 || !strings.Contains(body, NoSite) {
			t.Fatalf("without Agent Control: %d %s", status, body)
		}
		b.shells.Sites = sites
		status, body := b.post("/internal/v1/establish-session", establish)
		var out establishSessionResponse
		if status != 200 || json.Unmarshal([]byte(body), &out) != nil || out.Site != "paris" {
			t.Fatalf("%d %s", status, body)
		}
		b.vault.fetched.Site = "paris"
		term, err := b.attach(out.ConnectionTicket)
		if err != nil {
			t.Fatal(err)
		}
		return b, term
	}
	t.Run("reached", func(t *testing.T) {
		sites := &siteDialer{}
		b, term := setup(t, sites)
		if kind, text, err := term.read(); err != nil || !strings.Contains(text, "ready") {
			t.Fatalf("%v %q %v", kind, text, err)
		}
		term.see("/ # ")
		sites.mu.Lock()
		defer sites.mu.Unlock()
		for _, in := range sites.asked {
			if in != (agentlink.TunnelRequest{Site: "paris", Address: b.cluster.Address(), SessionID: "s1", ActorID: "ann"}) {
				t.Errorf("asked %+v", in)
			}
		}
		if len(sites.asked) == 0 {
			t.Error("nothing went through the site")
		}
	})
	for name, tc := range map[string]struct {
		err  error
		code string
	}{
		"no agent": {&agentlink.TunnelError{Code: agentlink.CodeSiteUnreachable}, "site_unreachable"}, "Agent Control down": {errors.New("reset"), "site_unreachable"},
		"refused there": {&agentlink.TunnelError{Code: agentlink.CodeTargetRefused, Category: "loopback"}, "target_refused"}, "a closed port": {&agentlink.TunnelError{Code: agentlink.CodeTargetUnreachable}, "cluster_unreachable"},
	} {
		t.Run(name, func(t *testing.T) {
			b, term := setup(t, &siteDialer{err: tc.err})
			if got := term.end(); got != tc.code {
				t.Errorf("ended %q", got)
			}
			if got := b.audit.all(); strings.Contains(got, "address refused") {
				t.Errorf("a refusal that Agent Control has written is written again: %s", got)
			}
		})
	}
	// The secret of the cluster of another site goes nowhere.
	b := newBench(t)
	b.vault.fetched.Site = "rome"
	term, err := b.attach(b.ticket("s2", 600))
	if err != nil {
		t.Fatal(err)
	}
	if got := term.end(); b.cluster.Requests() != nil || got == "" {
		t.Errorf("ended %q after %v", got, b.cluster.Requests())
	}
}
