package interfaces

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/agentlink"
	"github.com/openbastion/openbastion/pkg/agentlink/hostevents"
	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/pkg/mtls/pki"
	"github.com/openbastion/openbastion/services/recording-audit/host-telemetry/internal/application"
	"github.com/openbastion/openbastion/services/recording-audit/host-telemetry/internal/domain"
	"github.com/openbastion/openbastion/services/recording-audit/host-telemetry/internal/infrastructure"
)

type silentAudit struct{}

func (silentAudit) Emit(context.Context, domain.Event) error { return nil }

// roles allows whoever has the role "hosts".
type roles struct{}

func (roles) CheckAccess(_ context.Context, actorRoles []string, _, _ string) (bool, string, error) {
	return len(actorRoles) == 1 && actorRoles[0] == "hosts", "no policy", nil
}

// nobody is a Broker that recognises no session.
type nobody struct{}

func (nobody) Recognise(context.Context, domain.Claim) (bool, string, error) {
	return false, "unknown_session", nil
}

type bench struct {
	agents   *AgentServer
	internal http.Handler
	address  string
	pool     *x509.CertPool
}

func newBench(t *testing.T) *bench {
	t.Helper()
	dir := t.TempDir()
	ca, err := pki.InitDir(dir, "openbastion.test", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := pki.IssueToDir(ca, dir, mtls.HostTelemetry, pki.IssueOptions{TTL: time.Hour}); err != nil {
		t.Fatal(err)
	}
	credentials, err := mtls.NewCredentials(mtls.Settings{CertFile: pki.CertFile(dir, mtls.HostTelemetry), KeyFile: pki.KeyFile(dir, mtls.HostTelemetry), CAFile: pki.CAFile(dir), TrustDomain: "openbastion.test"})
	if err != nil {
		t.Fatal(err)
	}
	service := application.NewService(infrastructure.NewMemoryStore(), roles{}, silentAudit{}, nobody{}, application.Bastion{}, 30)
	b := &bench{agents: &AgentServer{Credentials: credentials, Service: service}, pool: x509.NewCertPool(),
		internal: NewHTTPServer(service, Joining{Server: "hosts.example:8444", TrustDomain: "openbastion.test", Authority: func() (string, error) { return string(ca.CertPEM()), nil }}).Routes()}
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
	cert, _, err := agentlink.NewKey()
	if err != nil {
		t.Fatal(err)
	}
	return cert
}

func (b *bench) client(t *testing.T, protocol string, key tls.Certificate) *http.Client {
	transport := &http.Transport{DialTLSContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		return (&tls.Dialer{Config: agentlink.Telemetry.ClientTLS(protocol, key, b.pool, "openbastion.test")}).DialContext(ctx, "tcp", b.address)
	}}
	t.Cleanup(transport.CloseIdleConnections)
	return &http.Client{Transport: transport, Timeout: 10 * time.Second}
}

// post gives the status, 0 when there was no answer.
func post(t *testing.T, c *http.Client, path string, body []byte) (int, string) {
	t.Helper()
	resp, err := c.Post("https://host-telemetry"+path, "application/json", bytes.NewReader(body))
	if err != nil {
		return 0, err.Error()
	}
	defer resp.Body.Close()
	text, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(text)
}

func (b *bench) call(t *testing.T, method, path string, body any) *httptest.ResponseRecorder {
	t.Helper()
	raw, _ := json.Marshal(body)
	w := httptest.NewRecorder()
	b.internal.ServeHTTP(w, httptest.NewRequest(method, path, bytes.NewReader(raw)))
	return w
}

func by(role string, more map[string]any) map[string]any {
	in := map[string]any{"actorId": "u1", "actorRoles": []string{role}}
	for k, v := range more {
		in[k] = v
	}
	return in
}

// enrolled gives a host, and the key of its agent.
func (b *bench) enrolled(t *testing.T, name string) tls.Certificate {
	t.Helper()
	w := b.call(t, "POST", "/host-telemetry/v1/hosts", by("hosts", map[string]any{"name": name, "addresses": []string{name}}))
	e, err := agentlink.ReadEnrollment(w.Body.Bytes())
	if w.Code != 201 || err != nil || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("%d: %v", w.Code, err)
	}
	key := newKey(t)
	body, _ := json.Marshal(hostevents.EnrollRequest{Token: e.Token, Version: "v1\x1b[2J"})
	if status, text := post(t, b.client(t, agentlink.Telemetry.Enroll, key), hostevents.EnrollPath, body); status != 200 || !strings.Contains(text, name) {
		t.Fatalf("%d %s", status, text)
	}
	if status, _ := post(t, b.client(t, agentlink.Telemetry.Enroll, newKey(t)), hostevents.EnrollPath, body); status != 403 {
		t.Fatalf("the token again: %d", status)
	}
	return key
}

func TestAnAgentSpeaksOfItsHostAndIsRead(t *testing.T) {
	b := newBench(t)
	web, db := b.client(t, agentlink.Telemetry.Link, b.enrolled(t, "web")), b.client(t, agentlink.Telemetry.Link, b.enrolled(t, "db"))
	at := time.Now().Add(-time.Minute).UTC().Format(time.RFC3339)
	event := `{"kind":"ssh.login","at":"` + at + `","account":"alice","method":"publickey","address":"192.0.2.7","port":4022,"session":"session_0123456789abcdef"}`
	if status, text := post(t, web, hostevents.BatchPath, []byte(`{"first":0}`)); status != 409 || text != "{\"last\":0}\n" {
		t.Fatalf("%d %s", status, text)
	}
	if status, _ := post(t, web, hostevents.BatchPath, []byte(`{"first":1,"version":"\u001b[2J","events":[`+event+`]}`)); status != 200 {
		t.Fatal(status)
	}
	// S2: what it says of another host is refused whole, and the other holds nothing.
	for _, body := range []string{`{"first":2,"host":"db","events":[` + event + `]}`, `{"first":2,"events":[` + strings.Replace(event, `{`, `{"host":"db",`, 1) + `]}`} {
		if status, _ := post(t, web, hostevents.BatchPath, []byte(body)); status != 400 {
			t.Errorf("%s: %d", body, status)
		}
	}
	if status, _ := post(t, db, hostevents.BatchPath, []byte(`{"first":1}`)); status != 200 {
		t.Fatal(status)
	}
	w := b.call(t, "POST", "/host-telemetry/v1/events/search", by("hosts", nil))
	var page struct {
		Items []map[string]any `json:"items"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &page); err != nil || len(page.Items) != 1 || page.Items[0]["host"] != "web" || page.Items[0]["claimedSession"] != "session_0123456789abcdef" || page.Items[0]["origin"] != "pending" || page.Items[0]["at"] != at {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	w = b.call(t, "GET", "/host-telemetry/v1/hosts?actorRoles=hosts", nil)
	if w.Code != 200 || strings.Count(w.Body.String(), `"status":"reporting"`) != 2 || strings.ContainsRune(w.Body.String(), 0x1b) || strings.Contains(w.Body.String(), "u001b") || strings.Contains(w.Body.String(), "obh_") {
		t.Fatalf("%d %s", w.Code, w.Body)
	}

	// Revoked, its open connection is worth nothing, and neither is another.
	if status, _ := post(t, web, hostevents.BatchPath, []byte(`{"first":2}`)); status != 200 {
		t.Fatal(status)
	}
	if w := b.call(t, "POST", "/host-telemetry/v1/hosts/web/revocation", by("hosts", nil)); w.Code != 204 {
		t.Fatal(w.Code)
	}
	if status, _ := post(t, web, hostevents.BatchPath, []byte(`{"first":2}`)); status != 403 {
		t.Errorf("the open connection of a revoked agent: %d", status)
	}
	if status, text := post(t, web, hostevents.BatchPath, []byte(`{"first":2}`)); status != 0 {
		t.Errorf("a new connection of a revoked agent: %d %s", status, text)
	}
}

func TestTheAgentsPortAnswersNothingElse(t *testing.T) {
	b := newBench(t)
	key := b.enrolled(t, "web")
	link, enrol := b.client(t, agentlink.Telemetry.Link, key), b.client(t, agentlink.Telemetry.Enroll, newKey(t))
	if status, text := post(t, b.client(t, agentlink.Telemetry.Link, newKey(t)), hostevents.BatchPath, []byte(`{"first":1}`)); status != 0 {
		t.Errorf("an unknown key: %d %s", status, text)
	}
	for _, path := range []string{"/", "/healthz", "/metrics", "/host-telemetry/v1/hosts", "/host-telemetry/v1/events/search", hostevents.EnrollPath, hostevents.BatchPath + "/"} {
		if status, _ := post(t, link, path, []byte(`{}`)); status != 404 {
			t.Errorf("an agent, %s: %d", path, status)
		}
	}
	for _, path := range []string{"/", "/host-telemetry/v1/hosts", hostevents.BatchPath} {
		if status, _ := post(t, enrol, path, []byte(`{"first":1}`)); status != 404 {
			t.Errorf("whoever enrols, %s: %d", path, status)
		}
	}
	for name, body := range map[string][]byte{"too large": bytes.Repeat([]byte(" "), hostevents.MaxBatchBytes+1), "nothing": nil, "no batch": []byte("[]")} {
		if status, _ := post(t, link, hostevents.BatchPath, body); status != 400 {
			t.Errorf("%s: %d", name, status)
		}
	}
	// Without the protocol, or with that of the agents of remote sites, no handshake.
	for _, protocol := range []string{"", "http/1.1", agentlink.Control.Link, agentlink.Control.Enroll} {
		config := agentlink.Telemetry.ClientTLS(protocol, key, b.pool, "openbastion.test")
		if protocol == "" {
			config.NextProtos = nil
		}
		config.VerifyConnection = nil
		config.InsecureSkipVerify = true // it is the server that is tried
		conn, err := tls.Dial("tcp", b.address, config)
		if err == nil {
			_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
			_, _ = conn.Write([]byte("POST /v1/batches HTTP/1.1\r\nHost: x\r\nContent-Length: 11\r\n\r\n{\"first\":1}"))
			if n, _ := conn.Read(make([]byte, 1)); n > 0 {
				t.Errorf("%q is answered", protocol)
			}
			_ = conn.Close()
		}
	}
}

func refused(t *testing.T, conn net.Conn) bool {
	t.Helper()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	_, err := conn.Read(make([]byte, 1))
	return err != nil && !errors.Is(err, os.ErrDeadlineExceeded)
}

// Whoever knocks and says nothing holds a bounded number of places, and gives them back; so does one agent.
func TestThePublicPortIsBounded(t *testing.T) {
	b := newBench(t)
	key := b.enrolled(t, "web")
	until := func(what string, n func() int, want int) {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); n() != want; time.Sleep(5 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("%s: %d, want %d", what, n(), want)
			}
		}
	}
	arriving := func() int { n, _ := b.agents.arrivals.Held(); return n }
	until("arriving", arriving, 0)
	var silent []net.Conn
	for range maxArrivingPerAddress {
		c, err := net.Dial("tcp", b.address)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		silent = append(silent, c)
	}
	until("arriving", arriving, maxArrivingPerAddress)
	one, err := net.Dial("tcp", b.address)
	if err != nil {
		t.Fatal(err)
	}
	defer one.Close()
	if !refused(t, one) {
		t.Fatal("one connection more than the bound")
	}
	for _, c := range silent {
		_ = c.Close()
	}
	until("arriving", arriving, 0)

	own := func() int { b.agents.mu.Lock(); defer b.agents.mu.Unlock(); return len(b.agents.byKey) }
	var held []net.Conn
	for range maxPerKey + 1 {
		c, err := tls.Dial("tcp", b.address, agentlink.Telemetry.ClientTLS(agentlink.Telemetry.Link, key, b.pool, "openbastion.test"))
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		held = append(held, c)
		if len(held) == maxPerKey {
			until("of one agent", func() int {
				b.agents.mu.Lock()
				defer b.agents.mu.Unlock()
				return b.agents.byKey[agentlink.KeyOf(key.Leaf)]
			}, maxPerKey)
		}
	}
	until("arriving", arriving, 0) // they are known
	if !refused(t, held[maxPerKey]) {
		t.Fatal("one agent holds more than its bound")
	}
	for _, c := range held {
		_ = c.Close()
	}
	until("agents", own, 0)
}

func TestTheInternalPort_SaysWhatCanBeDoneAboutIt(t *testing.T) {
	b := newBench(t)
	b.enrolled(t, "web")
	declare := func(name, address string) map[string]any {
		return by("hosts", map[string]any{"name": name, "addresses": []string{address}})
	}
	for name, c := range map[string]struct {
		path string
		body any
		want int
	}{
		"without a name":           {"/hosts", declare("", "a"), 400},
		"without an address":       {"/hosts", by("hosts", map[string]any{"name": "x"}), 400},
		"twice":                    {"/hosts", declare("web", "x"), 409},
		"an address twice":         {"/hosts", declare("x", "web"), 409},
		"nobody":                   {"/hosts", map[string]any{"name": "x", "addresses": []string{"x"}}, 400},
		"without the right":        {"/hosts", by("other", map[string]any{"name": "x", "addresses": []string{"x"}}), 403},
		"a token for an agent":     {"/hosts/web/enrollment", by("hosts", nil), 409},
		"a token for nobody":       {"/hosts/none/enrollment", by("hosts", nil), 404},
		"revoke nobody":            {"/hosts/none/revocation", by("hosts", nil), 404},
		"read without the right":   {"/events/search", by("other", nil), 403},
		"read with a wrong filter": {"/events/search", by("hosts", map[string]any{"kind": "x"}), 400},
		"read with a wrong date":   {"/events/search", by("hosts", map[string]any{"from": "yesterday"}), 400},
	} {
		if w := b.call(t, "POST", "/host-telemetry/v1"+c.path, c.body); w.Code != c.want {
			t.Errorf("%s: %d %s", name, w.Code, w.Body)
		}
	}
}

func TestCallerRules_TheGatewayAlone(t *testing.T) {
	for _, r := range CallerRules() {
		if r.Path != "/healthz" && (len(r.Callers) != 1 || r.Callers[0] != mtls.APIGateway) {
			t.Errorf("%s %s is open to %v", r.Method, r.Path, r.Callers)
		}
	}
}
