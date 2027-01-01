package interfaces

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/agentlink"
	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/pkg/mtls/pki"
	"github.com/openbastion/openbastion/services/proxy/agent-control/internal/application"
	"github.com/openbastion/openbastion/services/proxy/agent-control/internal/domain"
	"github.com/openbastion/openbastion/services/proxy/agent-control/internal/infrastructure"
)

// trail gives the events to whoever reads it.
type trail chan domain.Event

func (a trail) Emit(_ context.Context, e domain.Event) error { a <- e; return nil }

// roles allows whoever has the role "sites".
type roles struct{}

func (roles) CheckAccess(_ context.Context, actorRoles []string, _, _ string) (bool, string, error) {
	return len(actorRoles) == 1 && actorRoles[0] == "sites", "no policy", nil
}

type bench struct {
	agents   *AgentServer
	internal http.Handler
	address  string
	trail    trail
	pool     *x509.CertPool
}

func newBench(t *testing.T) *bench {
	t.Helper()
	dir := t.TempDir()
	ca, err := pki.InitDir(dir, "openbastion.test", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pki.IssueToDir(ca, dir, mtls.AgentControl, pki.IssueOptions{TTL: time.Hour}); err != nil {
		t.Fatal(err)
	}
	credentials, err := mtls.NewCredentials(mtls.Settings{CertFile: pki.CertFile(dir, mtls.AgentControl), KeyFile: pki.KeyFile(dir, mtls.AgentControl), CAFile: pki.CAFile(dir), TrustDomain: "openbastion.test"})
	if err != nil {
		t.Fatal(err)
	}
	store := infrastructure.NewMemoryStore()
	events := make(trail, 64)
	hub := application.NewHub("one", store, events)
	service := application.NewService(store, roles{}, events, hub)
	b := &bench{agents: &AgentServer{Credentials: credentials, Service: service, Hub: hub}, pool: x509.NewCertPool(), trail: events,
		internal: NewHTTPServer(service, hub, Joining{Server: "agents.example:8443", TrustDomain: "openbastion.test", Authority: func() (string, error) { return string(ca.CertPEM()), nil }}).Routes()}
	b.pool.AppendCertsFromPEM(ca.CertPEM())
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	b.address = ln.Addr().String()
	done := make(chan error, 1)
	go func() { done <- b.agents.Serve(t.Context(), ln) }()
	t.Cleanup(func() {
		if err := <-done; err != nil {
			t.Errorf("the port of the agents: %v", err)
		}
	})
	return b
}

func newKey(t *testing.T) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := agentlink.SelfSigned(key)
	if err != nil {
		t.Fatal(err)
	}
	return cert
}

// say sends m on a new connection, and gives the answer: a zero message when there is none.
func (b *bench) say(t *testing.T, protocol string, key tls.Certificate, m agentlink.Message) (agentlink.Message, net.Conn) {
	t.Helper()
	conn, err := tls.Dial("tcp", b.address, agentlink.ClientTLS(protocol, key, b.pool, "openbastion.test"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	_ = agentlink.Write(conn, m)
	answer, _ := agentlink.Read(conn)
	return answer, conn
}

func (b *bench) call(t *testing.T, method, path string, body any, header ...string) *httptest.ResponseRecorder {
	t.Helper()
	raw, _ := json.Marshal(body)
	req := httptest.NewRequest(method, path, strings.NewReader(string(raw)))
	if len(header) == 2 {
		req.Header.Set(header[0], header[1])
	}
	w := httptest.NewRecorder()
	b.internal.ServeHTTP(w, req)
	return w
}

func by(role string, more ...string) map[string]any {
	in := map[string]any{"actorId": "u1", "actorRoles": []string{role}}
	if len(more) > 0 {
		in["name"] = more[0]
	}
	return in
}

func TestAnAgentComesIn(t *testing.T) {
	b := newBench(t)
	for _, c := range []struct {
		what, path string
		body       any
		want       int
	}{
		{"nobody asks", "/agents/v1/sites", map[string]any{"name": "paris"}, 400},
		{"somebody without the right", "/agents/v1/sites", by("dba", "paris"), 403},
		{"a name that is none", "/agents/v1/sites", by("sites", "../paris"), 400},
		{"a site", "/agents/v1/sites", by("sites", "paris"), 201},
		{"the same", "/agents/v1/sites", by("sites", "paris"), 409},
		{"an agent of an unknown site", "/agents/v1/sites/rome/agents", by("sites", "a1"), 404},
		{"revoking an unknown agent", "/agents/v1/sites/paris/agents/a9/revocation", by("sites"), 404},
	} {
		if w := b.call(t, http.MethodPost, c.path, c.body); w.Code != c.want {
			t.Fatalf("%s: %d %s, want %d", c.what, w.Code, w.Body, c.want)
		}
	}
	w := b.call(t, http.MethodPost, "/agents/v1/sites/paris/agents", by("sites", "a1"))
	var given enrollmentResponse
	if err := json.Unmarshal(w.Body.Bytes(), &given); err != nil || w.Code != 201 || w.Header().Get("Cache-Control") != "no-store" ||
		given.Agent.Status != "pending" || given.Enrollment.Server != "agents.example:8443" || !strings.Contains(given.Enrollment.Authority, "CERTIFICATE") {
		t.Fatalf("an agent: %d %s", w.Code, w.Body)
	}

	key := newKey(t)
	enrol := func(key tls.Certificate, token string) agentlink.Message {
		m, _ := b.say(t, agentlink.EnrollProtocol, key, agentlink.Message{Type: agentlink.TypeEnroll, Token: token, Version: "1.0"})
		return m
	}
	if m := enrol(key, "guessed"); m.Type != agentlink.TypeRefused || m.Category != agentlink.RefusedToken {
		t.Fatalf("a guessed token: %+v", m)
	}
	if m := enrol(key, ""); m.Category != agentlink.RefusedInvalid {
		t.Fatalf("no token: %+v", m)
	}
	if m := enrol(key, given.Enrollment.Token); m.Type != agentlink.TypeEnrolled || m.Site != "paris" || m.Agent != "a1" {
		t.Fatalf("the enrolment: %+v", m)
	}
	if m := enrol(newKey(t), given.Enrollment.Token); m.Category != agentlink.RefusedToken {
		t.Fatalf("the same token again: %+v", m)
	}

	b.agents.Hub.Refresh(t.Context())
	hello := agentlink.Message{Type: agentlink.TypeHello, Run: "r", Version: "1.0\n2026 forged line", Arch: "amd64"}
	if m, _ := b.say(t, agentlink.LinkProtocol, newKey(t), hello); m.Type != "" {
		t.Fatalf("a key nobody registered: %+v", m)
	}
	if m, _ := b.say(t, agentlink.LinkProtocol, key, agentlink.Message{Type: agentlink.TypeHello}); m.Category != agentlink.RefusedInvalid {
		t.Fatalf("an agent that does not say which process it is: %+v", m)
	}
	m, link := b.say(t, agentlink.LinkProtocol, key, hello)
	if m.Type != agentlink.TypeWelcome || m.Instance != "one" {
		t.Fatalf("a link: %+v", m)
	}

	for {
		select {
		case e := <-b.trail:
			if e.Action != "agent.connected" {
				continue
			}
			if v := e.Details["agent_said_version"]; v == "" || strings.Contains(v, "\n") {
				t.Fatalf("what the agent says of itself, on the trail: %q", v)
			}
		case <-time.After(5 * time.Second):
			t.Fatal("the agent is not on the trail")
		}
		break
	}

	// One target reached through that link, over the internal port, as a proxy does it.
	server := httptest.NewServer(b.internal)
	defer server.Close()
	go func() {
		_ = link.SetDeadline(time.Now().Add(5 * time.Second))
		if open, err := agentlink.Read(link); err == nil && open.Type == agentlink.TypeOpen && open.Host == "db.site" && open.Port == 22 {
			_ = agentlink.Write(link, agentlink.Message{Type: agentlink.TypeOpened})
			_, _ = link.Write([]byte("SSH-2.0-target"))
		}
	}()
	conn, err := net.Dial("tcp", strings.TrimPrefix(server.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	body := `{"site":"paris","address":"db.site:22","session_id":"s1"}`
	if _, err := conn.Write([]byte("POST " + agentlink.TunnelPath + " HTTP/1.1\r\nHost: x\r\nConnection: Upgrade\r\nUpgrade: " + agentlink.UpgradeProtocol + "\r\nContent-Length: " + itoa(len(body)) + "\r\n\r\n" + body)); err != nil {
		t.Fatal(err)
	}
	var got strings.Builder
	buf := make([]byte, 512)
	for !strings.HasSuffix(got.String(), "SSH-2.0-target") {
		n, err := conn.Read(buf)
		if err != nil {
			t.Fatalf("%q: %v", got.String(), err)
		}
		got.Write(buf[:n])
	}
	if !strings.HasPrefix(got.String(), "HTTP/1.1 101 ") {
		t.Fatalf("the tunnel: %q", got.String())
	}
	if w := b.call(t, http.MethodGet, "/agents/v1/sites?actorId=u1&actorRoles=sites", nil); w.Code != 200 || strings.Contains(w.Body.String(), given.Enrollment.Token) {
		t.Fatalf("the sites: %d %s", w.Code, w.Body)
	}
	if w := b.call(t, http.MethodPost, "/agents/v1/sites/paris/agents/a1/revocation", by("sites")); w.Code != 204 {
		t.Fatalf("the revocation: %d %s", w.Code, w.Body)
	}
	if _, err := conn.Read(buf); err == nil {
		t.Fatal("the tunnel of a revoked agent goes on")
	}
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

func TestATunnelThatIsNotOpened(t *testing.T) {
	b := newBench(t)
	if w := b.call(t, http.MethodPost, agentlink.TunnelPath, map[string]any{}); w.Code != http.StatusUpgradeRequired {
		t.Fatalf("no upgrade: %d", w.Code)
	}
	for body, want := range map[string]int{`{`: 400, `{"site":"paris","address":"no-port","session_id":"s"}`: 400, `{"site":"paris","address":"a:22"}`: 400,
		`{"site":"paris","address":"a:22","account_id":"acc"}`: 400, `{"site":"paris","address":"a:22","purpose":"rotation"}`: 400, `{"site":"paris","address":"a:22","account_id":"acc","purpose":"other"}`: 400,
		`{"site":"paris","address":"a:22","account_id":"acc","purpose":"rotation"}`: 404,
		`{"site":"paris","address":"a:22","session_id":"s"}`:                        404} {
		req := httptest.NewRequest(http.MethodPost, agentlink.TunnelPath, strings.NewReader(body))
		req.Header.Set("Upgrade", agentlink.UpgradeProtocol)
		w := httptest.NewRecorder()
		b.internal.ServeHTTP(w, req)
		var refused agentlink.TunnelError
		if err := json.Unmarshal(w.Body.Bytes(), &refused); err != nil || w.Code != want || refused.Code == "" {
			t.Errorf("%s: %d %s", body, w.Code, w.Body)
		}
	}
}

// Whoever knocks and says nothing holds a bounded number of places, and gives them back.
func TestThePublicPortIsBounded(t *testing.T) {
	b := newBench(t)
	var silent []net.Conn
	for range maxArrivingPerAddress {
		c, err := net.Dial("tcp", b.address)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		silent = append(silent, c)
	}
	places := func() int { b.agents.mu.Lock(); defer b.agents.mu.Unlock(); return b.agents.total }
	until := func(n int) {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); places() != n; time.Sleep(5 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("%d places held, want %d", places(), n)
			}
		}
	}
	until(maxArrivingPerAddress)
	one, err := net.Dial("tcp", b.address)
	if err != nil {
		t.Fatal(err)
	}
	defer one.Close()
	_ = one.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := one.Read(make([]byte, 1)); err == nil || errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatalf("one connection more than the bound: %v", err)
	}
	for _, c := range silent {
		_ = c.Close()
	}
	until(0)
	if len(b.agents.arriving) != 0 {
		t.Fatalf("addresses are kept: %v", b.agents.arriving)
	}
}

func TestCallerRules_AgentsAndProxiesAdministerNothing(t *testing.T) {
	for _, r := range CallerRules() {
		for _, caller := range r.Callers {
			switch {
			case r.Path == "/healthz":
			case r.Path == agentlink.TunnelPath && slices.Contains([]string{mtls.SSHProxy, mtls.RDPVNCProxy, mtls.DatabaseProxy, mtls.KubernetesProxy, mtls.PasswordVault}, caller):
			case r.Path != agentlink.TunnelPath && caller == mtls.APIGateway:
			default:
				t.Errorf("%s %s is open to %s", r.Method, r.Path, caller)
			}
		}
	}
}

// The Vault says what it connects for, and a proxy that would pass for it is refused: what it does is
// always for a session.
func TestATunnelOutsideOfASession_IsTheVaultsAlone(t *testing.T) {
	b := newBench(t)
	rotation, session := `{"site":"paris","address":"a:22","account_id":"acc","purpose":"rotation"}`, `{"site":"paris","address":"a:22","session_id":"s"}`
	both := `{"site":"paris","address":"a:22","session_id":"s","account_id":"acc","purpose":"database_account"}`
	for _, tc := range []struct {
		caller, body string
		want         int // 404: it was asked of the site, which nobody declared
	}{
		{mtls.PasswordVault, rotation, 404}, {mtls.PasswordVault, both, 404}, {mtls.PasswordVault, session, 400},
		{mtls.SSHProxy, session, 404}, {mtls.SSHProxy, rotation, 400}, {mtls.DatabaseProxy, both, 400},
	} {
		req := httptest.NewRequest(http.MethodPost, agentlink.TunnelPath, strings.NewReader(tc.body))
		req.Header.Set("Upgrade", agentlink.UpgradeProtocol)
		w := httptest.NewRecorder()
		b.internal.ServeHTTP(w, req.WithContext(mtls.WithCaller(req.Context(), tc.caller)))
		if w.Code != tc.want {
			t.Errorf("%s, %s: %d %s", tc.caller, tc.body, w.Code, w.Body)
		}
	}
}
