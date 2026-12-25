package integration_test

// ADR-0206, increment (e): a takeover on real processes over mutual TLS and PostgreSQL, through the
// public API: two Gateways, two Session Brokers, two screen proxies, the real Audit Service and
// Video Recorder. The target is the real TigerVNC of the PostgreSQL CI job, whose X server says which
// keys it received (OPENBASTION_VNC_TARGET), or the fake RFB target of screen_flow_test.go.

import (
	"context"
	"database/sql"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
)

const takeoverAccount = "acc_vnc_takeover"

// takeoverBench is the stack a takeover needs, and what a scenario does with it.
type takeoverBench struct {
	*rdpScreenStack
	db                *sql.DB
	target            takeoverTarget
	account, protocol string
	users             int
}

// takeoverTarget is a VNC server, real or not, and the keys it received since the bench started, or
// an RDP server (protocol "rdp"), whose keys only its screen shows.
type takeoverTarget struct {
	protocol                string
	address, user, password string
	certPEM                 []byte
	pin                     *pinnedTarget
	keys                    func() []uint32
	proxyEnv                []string // added to the proxies' settings
}

func (v takeoverTarget) sawKey(keysym uint32) bool { return slices.Contains(v.keys(), keysym) }

func newTakeoverTarget(t *testing.T) takeoverTarget {
	t.Helper()
	real := realVNCTargetFromEnv(t)
	if real == nil {
		const password = "VNC-Takeover-Target-42"
		fake := newFakeRFBTarget(t, "vnc-takeover-target.test", password)
		return takeoverTarget{protocol: "vnc", address: fake.address, user: "operator", password: password, certPEM: fake.certPEM, pin: fake.pin(), keys: fake.keySequence}
	}
	t.Logf("the real VNC target at %s", real.address)
	before := len(real.keySequence())
	return takeoverTarget{protocol: "vnc", address: real.address, user: real.user, password: real.password, certPEM: real.certPEM, pin: real.pin(),
		keys: func() []uint32 { return real.keySequence()[before:] }}
}

func startTakeoverBench(t *testing.T, gatewayEnv ...string) *takeoverBench {
	t.Helper()
	return startTakeoverBenchFor(t, newTakeoverTarget, gatewayEnv...)
}

func startTakeoverBenchFor(t *testing.T, newTarget func(*testing.T) takeoverTarget, gatewayEnv ...string) *takeoverBench {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set: the Session Broker and the Video Recorder need PostgreSQL")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	target := newTarget(t)
	key := t.TempDir() + "/session-metadata.key"
	if err := os.WriteFile(key, []byte(strings.Repeat("6b", 32)), 0o600); err != nil {
		t.Fatal(err)
	}
	stack := startRDPScreenStack(t, repoRoot(t), dsn, rdpStackTarget{address: target.address, pin: target.pin.fingerprint, certPEM: target.certPEM,
		user: target.user, password: target.password, serverName: target.pin.domain},
		append([]string{"SESSION_BROKER_URL=https://127.0.0.1:18884", "RDPVNC_TAKEOVER_ENABLED=true"}, target.proxyEnv...),
		append([]string{"OPENBASTION_ENV=test", "WEB_SHADOW_ATTACH_STORE=memory", "WEB_TAKEOVER_ATTACH_STORE=memory", "AUDIT_URL=https://127.0.0.1:18882"}, gatewayEnv...),
		"DATABASE_URL="+dsn, "SESSION_METADATA_HMAC_KEY_FILE="+key, "SESSION_METADATA_HMAC_KEY_ID=k1", "OPENBASTION_ENV=test",
		"SESSION_TAKEOVER_ENABLED=true", "OPENBASTION_TEST_HA_REPLICAS=1", "OPENBASTION_TEST_MULTI_PROXY=1")
	b := &takeoverBench{rdpScreenStack: stack, db: db, target: target, account: takeoverAccount, protocol: target.protocol}
	type onboarding struct {
		method, path string
		body         map[string]any
		want         int
	}
	steps := []onboarding{
		{http.MethodPost, "/vault/accounts", map[string]any{"id": takeoverAccount, "name": takeoverAccount, "username": target.user, "targetHost": target.address,
			"protocol": "vnc", "rotationPolicy": "manual", "initialSecret": []byte(target.password)}, http.StatusCreated},
		{http.MethodPut, "/vault/accounts/" + takeoverAccount + "/tls-pin", map[string]any{"tlsCertificateSha256": target.pin.fingerprint, "targetDomain": target.pin.domain}, http.StatusOK},
	}
	if target.protocol == "rdp" {
		b.account, steps = "acc_rdp", nil // the stack onboards it
	}
	steps = append(steps, onboarding{http.MethodPut, "/vault/accounts/" + b.account + "/shadow-policy", map[string]any{"enabled": true, "consentRequired": true, "defaultDurationMinutes": 5}, http.StatusOK})
	for _, step := range steps {
		if status, raw := stack.api.call(stack.adminToken, step.method, step.path, step.body); status != step.want {
			t.Fatalf("%s: %d %s", step.path, status, raw)
		}
	}
	for _, policy := range [][3]string{
		{"takeover", "takeover-admin", "session-takeover:account:" + b.account},
		{"takeover-journal", "session-auditor", "audit:journal:all"},
	} {
		if status := gatewayCreatePolicy(t, stack.gatewayURL, stack.adminToken, policy[0], policy[1], policy[2], "allow", "test"); status != http.StatusCreated {
			t.Fatalf("policy %s: %d", policy[0], status)
		}
	}
	return b
}

// takeoverAdmin is an administrator with a code left to spend: each takeover has its own, so that no
// scenario waits for the next code.
type takeoverAdmin struct {
	token, secret string
	step          int64
}

func (b *takeoverBench) admin(t *testing.T) *takeoverAdmin {
	t.Helper()
	b.users++
	name := fmt.Sprintf("takeover-admin-%d", b.users)
	mtlsCreateUser(t, b.rdpScreenStack.admin, b.authnURL, name, "takeover-password-123", []string{"takeover-admin", "rdp-stepup"})
	token, secret, step := mfaStepUpToken(t, b.haGatewayURL, b.authnURL, b.rdpScreenStack.admin, name, "takeover-password-123")
	return &takeoverAdmin{token: token, secret: secret, step: step}
}

// takeoverScreen is one side of a session: its messages are read without a break, as a browser
// does, so that the proxy never waits for this side.
type takeoverScreen struct {
	conn  *websocket.Conn
	mu    sync.Mutex
	seen  []screenMessage
	ended error
	done  chan struct{}
}

func followScreen(conn *websocket.Conn) *takeoverScreen {
	conn.SetReadLimit(8 << 20)
	s := &takeoverScreen{conn: conn, done: make(chan struct{})}
	go func() {
		defer close(s.done)
		for {
			_, data, err := conn.Read(context.Background())
			s.mu.Lock()
			if err != nil {
				s.ended = err
				s.mu.Unlock()
				return
			}
			if len(data) >= 32 {
				m := screenMessage{kind: data[1], raw: data, sequence: binary.BigEndian.Uint64(data[4:12])}
				if m.kind == 2 {
					m.helloProtocol, m.helloFlags = data[32], data[33]
					m.helloSession, m.helloPasteKey = splitHelloSession(data[32:])
				}
				if m.kind == 3 {
					m.endText = string(data[36:])
				}
				s.seen = append(s.seen, m)
			}
			s.mu.Unlock()
		}
	}()
	return s
}

func (s *takeoverScreen) count(kinds ...byte) (n int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, m := range s.seen {
		for _, kind := range kinds {
			if m.kind == kind {
				n++
			}
		}
	}
	return n
}

func (s *takeoverScreen) closed() bool {
	select {
	case <-s.done:
		return true
	default:
		return false
	}
}

func (s *takeoverScreen) waitClosed(t *testing.T, limit time.Duration, what string) {
	t.Helper()
	select {
	case <-s.done:
	case <-time.After(limit):
		t.Fatalf("%s: the channel is still open after %s", what, limit)
	}
}

// opened waits for the administrator's HELLO and first picture.
func (s *takeoverScreen) opened(t *testing.T) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for s.count(2) != 1 || s.count(1, 4) == 0 {
		if s.closed() || time.Now().After(deadline) {
			s.mu.Lock()
			defer s.mu.Unlock()
			t.Fatalf("no administrator's screen: %d message(s) %v, closed: %v", len(s.seen), s.seen, s.ended)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// key presses and releases a key.
func (s *takeoverScreen) key(t *testing.T, keysym uint32) {
	t.Helper()
	writeScreen(t, s.conn, inputKey(keysym, true))
	writeScreen(t, s.conn, inputKey(keysym, false))
}

// session opens a session of the requester through the first Gateway.
func (b *takeoverBench) session(t *testing.T) (string, *takeoverScreen) {
	t.Helper()
	status, raw := b.api.in(t).call(b.stepUpToken, http.MethodPost, "/sessions", map[string]any{"targetAccountId": b.account, "protocol": b.protocol, "justification": "ADR-0206", "durationMinutes": 10})
	if status != http.StatusCreated {
		t.Fatalf("session: %d %s", status, raw)
	}
	id := jsonField(t, raw, "id")
	return id, b.attach(t, id)
}

// attach connects the holder of a session through the first Gateway, up to their screen.
func (b *takeoverBench) attach(t *testing.T, session string) *takeoverScreen {
	t.Helper()
	attach := b.api.in(t).connect(b.stepUpToken, session)
	conn, err := tryDialScreen(b.gatewayURL, attach.path, attach.cookie)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.CloseNow() })
	owner := followScreen(conn)
	waitUntil(t, 20*time.Second, "the requester's screen", func() bool { return owner.count(1, 4) > 0 })
	return owner
}

// request asks for a takeover through the second Gateway, without a decision.
func (b *takeoverBench) request(t *testing.T, admin *takeoverAdmin, session, mode string, minutes int) string {
	t.Helper()
	api := b.haAPI.in(t)
	status, raw := api.call(admin.token, http.MethodPost, "/sessions/"+session+"/takeover-step-up", nil)
	if status != http.StatusOK {
		t.Fatalf("step-up: %d %s", status, raw)
	}
	admin.step++
	status, raw = api.call(admin.token, http.MethodPost, "/sessions/"+session+"/takeover-requests", map[string]any{"mode": mode, "justification": "helping the holder", "ticketReference": "INC-206",
		"durationMinutes": minutes, "mfaProof": map[string]any{"challenge": jsonField(t, raw, "challenge"), "factor": "totp", "totp_code": totpCode(t, admin.secret, time.Unix(admin.step*30+1, 0))}})
	if status != http.StatusCreated {
		t.Fatalf("takeover request: %d %s", status, raw)
	}
	return jsonField(t, raw, "id")
}

// approved asks, and the requester consents through the first Gateway: the other Broker decides.
func (b *takeoverBench) approved(t *testing.T, admin *takeoverAdmin, session, mode string, minutes int) string {
	t.Helper()
	request := b.request(t, admin, session, mode, minutes)
	if status, raw := b.api.in(t).call(b.stepUpToken, http.MethodPost, "/sessions/"+session+"/takeover-requests/"+request+"/decision", map[string]string{"decision": "approve"}); status != http.StatusOK {
		t.Fatalf("consent: %d %s", status, raw)
	}
	return request
}

type takeoverTicket struct{ path, ticket, cookie string }

func (b *takeoverBench) ticket(t *testing.T, admin *takeoverAdmin, session, request string) (takeoverTicket, int, string) {
	t.Helper()
	resp, raw := b.haAPI.in(t).do(admin.token, http.MethodPost, "/sessions/"+session+"/takeover-requests/"+request+"/attach", nil)
	if resp.StatusCode != http.StatusCreated {
		return takeoverTicket{}, resp.StatusCode, raw
	}
	set := resp.Header.Get("Set-Cookie")
	cookie := regexp.MustCompile(`ob_takeover_attach=([^;]+)`).FindStringSubmatch(set)
	if cookie == nil || !strings.Contains(set, "HttpOnly") || !strings.Contains(set, "SameSite=Strict") {
		t.Fatalf("unsafe takeover cookie: %q", set)
	}
	for _, secret := range []string{"roxyTicket", "proxy_ticket", "roxyEndpoint", "127.0.0.1:"} {
		if strings.Contains(raw, secret) {
			t.Fatalf("the proxy's capability reached the browser: %s", raw)
		}
	}
	return takeoverTicket{path: jsonField(t, raw, "attach"), ticket: jsonField(t, raw, "ticket"), cookie: cookie[1]}, resp.StatusCode, raw
}

func (b *takeoverBench) dial(t *testing.T, ticket takeoverTicket) *takeoverScreen {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(b.haGatewayURL, "http")+ticket.path, &websocket.DialOptions{
		HTTPHeader: http.Header{"Cookie": {"ob_takeover_attach=" + ticket.cookie}, "Origin": {b.haGatewayURL}}, Subprotocols: []string{"openbastion.screen.v1"}})
	if err != nil {
		t.Fatalf("takeover WebSocket: %v", err)
	}
	t.Cleanup(func() { _ = conn.CloseNow() })
	first, _ := json.Marshal(map[string]string{"ticket": ticket.ticket})
	if err := conn.Write(ctx, websocket.MessageText, first); err != nil {
		t.Fatal(err)
	}
	return followScreen(conn)
}

// take takes the control of a session, up to the administrator's screen.
func (b *takeoverBench) take(t *testing.T, session, mode string, minutes int) (*takeoverAdmin, string, *takeoverScreen) {
	t.Helper()
	admin := b.admin(t)
	request := b.approved(t, admin, session, mode, minutes)
	ticket, status, raw := b.ticket(t, admin, session, request)
	if status != http.StatusCreated {
		t.Fatalf("attach: %d %s", status, raw)
	}
	screen := b.dial(t, ticket)
	screen.opened(t)
	return admin, request, screen
}

// status is what a Gateway says of the current takeover of a session.
func (b *takeoverBench) status(t *testing.T, api screenAPI, token, session string) string {
	t.Helper()
	status, raw := api.in(t).call(token, http.MethodGet, "/sessions/"+session+"/takeover-requests", nil)
	var body struct {
		Request struct {
			Status string `json:"status"`
		} `json:"request"`
	}
	if status != http.StatusOK || json.Unmarshal([]byte(raw), &body) != nil {
		return fmt.Sprintf("%d %s", status, raw)
	}
	return body.Request.Status
}

func (b *takeoverBench) reason(t *testing.T, request string) (reason string) {
	t.Helper()
	if err := b.db.QueryRow(`SELECT COALESCE(end_reason_code, '') FROM session_takeover_requests WHERE id=$1`, request).Scan(&reason); err != nil {
		t.Fatal(err)
	}
	return reason
}

// audited counts the events of a session in the real audit, read through the public API.
func (b *takeoverBench) audited(t *testing.T, action, session string) (n int) {
	t.Helper()
	status, raw := b.api.in(t).call(b.auditorToken, http.MethodGet, "/audit/events?pageSize=100&action="+url.QueryEscape(action), nil)
	var page struct {
		Items []struct{ Action, ResourceID string }
	}
	if status != http.StatusOK || json.Unmarshal([]byte(raw), &page) != nil {
		t.Fatalf("journal: %d %s", status, raw)
	}
	for _, event := range page.Items {
		if event.Action == action && event.ResourceID == session {
			n++
		}
	}
	return n
}

// endedOnce waits for the end of a session's takeover in the journal, and refuses a second one. The
// end is owed by the transaction that made it and written by the Brokers' next pass (2 s); one that
// was frozen with it holds it 30 s more.
func (b *takeoverBench) endedOnce(t *testing.T, session string) {
	t.Helper()
	const ended = "session.takeover_ended"
	waitUntil(t, 45*time.Second, "the takeover's end in the journal", func() bool { return b.audited(t, ended, session) > 0 })
	if b.db != nil { // the Compose stack's database is not reachable from here
		waitUntil(t, 5*time.Second, "nothing left owed to the journal", func() (none bool) {
			if err := b.db.QueryRow(`SELECT NOT EXISTS (SELECT 1 FROM session_shadow_audit_outbox WHERE resource_id=$1)`, session).Scan(&none); err != nil {
				t.Fatal(err)
			}
			return none
		})
	}
	if n := b.audited(t, ended, session); n != 1 {
		t.Errorf("%d end(s) audited, want 1", n)
	}
}

// authors is who the recording says typed, in order: kind, number of key events, during the takeover.
func (b *takeoverBench) authors(t *testing.T, session, request string) (said []string) {
	t.Helper()
	status, raw := b.api.in(t).call(b.auditorToken, http.MethodGet, "/sessions/"+session+"/recording/video/authors", nil)
	var authors struct {
		Runs []struct {
			ActorUserID, ActorKind, TakeoverRequestID string
			KeyCount                                  int
		}
	}
	if status != http.StatusOK || json.Unmarshal([]byte(raw), &authors) != nil {
		t.Fatalf("authors: %d %s", status, raw)
	}
	for _, run := range authors.Runs {
		said = append(said, fmt.Sprintf("%s:%d:%v", run.ActorKind, run.KeyCount, run.TakeoverRequestID == request))
	}
	return said
}

func (b *takeoverBench) reached(t *testing.T, who string, keysym uint32) {
	t.Helper()
	waitUntil(t, 5*time.Second, who+"'s key to reach the target", func() bool { return b.target.sawKey(keysym) })
}

func signal(t *testing.T, name string, p *mtlsProc) {
	t.Helper()
	if err := exec.Command("kill", "-"+name, strconv.Itoa(p.cmd.Process.Pid)).Run(); err != nil {
		t.Fatalf("kill -%s: %v", name, err)
	}
}

func TestTakeoverFlow_VNC_AcrossTwoReplicas(t *testing.T) {
	b := startTakeoverBench(t)

	t.Run("shared: both type, each under their own name, and the requester takes the control back", func(t *testing.T) {
		session, owner := b.session(t)
		admin := b.admin(t)
		request := b.approved(t, admin, session, "shared", 5)
		ticket, status, raw := b.ticket(t, admin, session, request)
		if status != http.StatusCreated {
			t.Fatalf("attach: %d %s", status, raw)
		}
		screen := b.dial(t, ticket)
		screen.opened(t)
		screen.mu.Lock()
		hello := screen.seen[0]
		screen.mu.Unlock()
		if hello.kind != 2 || hello.helloSession != session || hello.helloPasteKey != nil || hello.helloFlags&helloPaste != 0 {
			t.Fatalf("HELLO of the administrator: %+v", hello)
		}
		if b.audited(t, "session.takeover_started", session) != 1 || b.audited(t, "session.takeover_decided", session) != 1 {
			t.Fatal("the takeover is open without its event, or without the consent it rests on")
		}
		if replica := b.status(t, b.api, b.stepUpToken, session); replica != "active" {
			t.Fatalf("the other replica says %q", replica)
		}
		owner.key(t, 0x61)
		b.reached(t, "the requester", 0x61)
		screen.key(t, 0x62)
		b.reached(t, "the administrator", 0x62)

		if status, raw := b.api.in(t).call(b.stepUpToken, http.MethodPost, "/sessions/"+session+"/takeover-requests/"+request+"/restore", nil); status != http.StatusOK {
			t.Fatalf("restore: %d %s", status, raw)
		}
		screen.waitClosed(t, 3*time.Second, "after the restitution")
		for name, api := range map[string]screenAPI{"first": b.api, "second": b.haAPI} {
			if got := b.status(t, api, b.stepUpToken, session); got != "ended" {
				t.Errorf("%s replica after the restitution: %q", name, got)
			}
		}
		if got := b.reason(t, request); got != "requester_restore" {
			t.Errorf("reason %q", got)
		}
		owner.key(t, 0x63)
		b.reached(t, "the requester, alone again,", 0x63)
		// The ticket served once.
		again := b.dial(t, ticket)
		again.waitClosed(t, 5*time.Second, "a ticket used twice")
		if again.count(2) != 0 {
			t.Fatal("a ticket used twice opened the screen")
		}
		b.endedOnce(t, session)

		// The recording says who typed.
		said := b.authors(t, session, request)
		if got := strings.Join(said, " "); got != "requester:2:true administrator:2:true system:0:true requester:2:false" {
			t.Errorf("the recording says %q", got)
		}
	})

	// ADR-0207: the administrator who opened a session for somebody else then takes its control, which
	// is where one of them could be recorded under the name of the other.
	t.Run("opened for somebody else: the recording names the beneficiary, and whoever opened it for their own keys alone", func(t *testing.T) {
		if status := gatewayCreatePolicy(t, b.gatewayURL, b.adminToken, "takeover-on-behalf", "takeover-admin", "session-on-behalf:account:"+b.account, "allow", "test"); status != http.StatusCreated {
			t.Fatalf("policy: %d", status)
		}
		admin := b.admin(t)
		opener, beneficiary := userIDOf(t, admin.token), userIDOf(t, b.stepUpToken)
		status, raw := b.api.in(t).call(admin.token, http.MethodPost, "/sessions/on-behalf", map[string]any{"targetAccountId": b.account, "protocol": b.protocol,
			"onBehalfOf": beneficiary, "justification": "ADR-0207 on a screen", "ticket": "CHG0000207", "durationMinutes": 10})
		if status != http.StatusCreated {
			t.Fatalf("open for somebody else: %d %s", status, raw)
		}
		session := jsonField(t, raw, "id")
		if resp, raw := b.api.in(t).do(admin.token, http.MethodPost, "/sessions/"+session+"/connect", nil); resp.StatusCode != http.StatusForbidden || resp.Header.Get("Set-Cookie") != "" {
			t.Fatalf("whoever opened it connects: %d %s", resp.StatusCode, raw)
		}
		holder := b.attach(t, session)
		holder.key(t, 0x6a)
		b.reached(t, "the beneficiary", 0x6a)
		request := b.approved(t, admin, session, "shared", 5)
		ticket, status, raw := b.ticket(t, admin, session, request)
		if status != http.StatusCreated {
			t.Fatalf("attach: %d %s", status, raw)
		}
		screen := b.dial(t, ticket)
		screen.opened(t)
		screen.key(t, 0x6b)
		b.reached(t, "whoever opened it", 0x6b)
		holder.key(t, 0x6c)
		b.reached(t, "the beneficiary, during the takeover,", 0x6c)
		if status, raw := b.api.in(t).call(b.stepUpToken, http.MethodPost, "/sessions/"+session+"/takeover-requests/"+request+"/restore", nil); status != http.StatusOK {
			t.Fatalf("restore: %d %s", status, raw)
		}
		screen.waitClosed(t, 3*time.Second, "after the restitution")

		status, raw = b.api.in(t).call(b.auditorToken, http.MethodGet, "/sessions/"+session+"/recording/video/authors", nil)
		var authors struct {
			Runs []struct {
				ActorUserID, ActorKind string
				KeyCount               int
			}
		}
		if status != http.StatusOK || json.Unmarshal([]byte(raw), &authors) != nil {
			t.Fatalf("authors: %d %s", status, raw)
		}
		names := map[string]string{opener: "opener", beneficiary: "beneficiary"}
		var said []string
		for _, run := range authors.Runs {
			if run.ActorKind != "system" { // the keys released at the end of the takeover
				said = append(said, fmt.Sprintf("%s=%s:%d", run.ActorKind, names[run.ActorUserID], run.KeyCount))
			}
		}
		if got := strings.Join(said, " "); got != "requester=beneficiary:2 administrator=opener:2 requester=beneficiary:2" {
			t.Errorf("the recording says %q\n%s", got, raw)
		}
	})

	t.Run("exclusive: the requester's keys are held back until the administrator leaves", func(t *testing.T) {
		session, owner := b.session(t)
		_, request, screen := b.take(t, session, "exclusive", 5)
		owner.key(t, 0x64)
		screen.key(t, 0x65)
		b.reached(t, "the administrator", 0x65)
		if b.target.sawKey(0x64) {
			t.Fatal("a suspended requester typed")
		}
		waitUntil(t, 5*time.Second, "the refusal in the audit", func() bool { return b.audited(t, "session.takeover_input_refused", session) == 1 })
		_ = screen.conn.CloseNow() // the administrator's network goes, without a word
		waitUntil(t, 5*time.Second, "the control to come back", func() bool { return b.status(t, b.api, b.stepUpToken, session) == "revoked" })
		if got := b.reason(t, request); got != "admin_disconnected" {
			t.Errorf("reason %q", got)
		}
		owner.key(t, 0x66)
		b.reached(t, "the requester, alone again,", 0x66)
		if b.target.sawKey(0x64) {
			t.Fatal("a refused key reached the target after the takeover")
		}
	})

	t.Run("a forbidden channel ends the takeover and nothing else", func(t *testing.T) {
		session, owner := b.session(t)
		_, _, screen := b.take(t, session, "shared", 5)
		resize := make([]byte, 16)
		resize[0], resize[1], resize[4], resize[6] = 1, 4, 4, 3
		if err := screen.conn.Write(context.Background(), websocket.MessageBinary, resize); err != nil {
			t.Fatal(err)
		}
		screen.waitClosed(t, 5*time.Second, "after a resize")
		waitUntil(t, 5*time.Second, "the takeover to end", func() bool { return b.status(t, b.api, b.stepUpToken, session) == "revoked" })
		waitUntil(t, 5*time.Second, "the refusal in the audit", func() bool { return b.audited(t, "session.takeover_input_refused", session) == 1 })
		owner.key(t, 0x67)
		b.reached(t, "the requester", 0x67)
	})

	t.Run("a burst: what reached the target is on the record, and the requester keeps the session", func(t *testing.T) {
		session, owner := b.session(t)
		_, request, screen := b.take(t, session, "shared", 5)
		const burst, key = 3000, 0x68
		for i := 0; i < burst; i++ {
			if screen.conn.Write(context.Background(), websocket.MessageBinary, inputKey(key, i%2 == 0)) != nil {
				break
			}
		}
		count := func() (n int) {
			for _, k := range b.target.keys() {
				if k == key {
					n++
				}
			}
			return n
		}
		// The burst is over when nothing more arrives.
		for before := -1; before != count(); time.Sleep(3 * time.Second) {
			before = count()
		}
		recorded := 0
		for _, run := range b.authors(t, session, request) {
			var n int
			if _, err := fmt.Sscanf(run, "administrator:%d:true", &n); err == nil {
				recorded += n
			}
		}
		t.Logf("%d of %d presses reached the target, %d events recorded, takeover %s (%s), owner closed: %v", count(), burst/2, recorded, b.status(t, b.api, b.stepUpToken, session), b.reason(t, request), owner.closed())
		if count() == 0 || recorded < 2*count()-1 {
			t.Errorf("%d presses at the target, %d events on the record", count(), recorded)
		}
	})

	t.Run("nobody else decides, opens or ends it, and one administrator at most holds it", func(t *testing.T) {
		session, _ := b.session(t)
		admin, other := b.admin(t), b.admin(t)
		request := b.request(t, admin, session, "shared", 5)
		path := "/sessions/" + session + "/takeover-requests/" + request
		for what, c := range map[string]struct {
			token, action string
			body          any
		}{
			"the administrator consents for the requester": {admin.token, "decision", map[string]string{"decision": "approve"}},
			"a third party consents":                       {other.token, "decision", map[string]string{"decision": "approve"}},
			"an opening without consent":                   {admin.token, "attach", nil},
		} {
			if status, raw := b.haAPI.in(t).call(c.token, http.MethodPost, path+"/"+c.action, c.body); status/100 == 2 {
				t.Errorf("%s: %d %s", what, status, raw)
			}
		}
		if status, raw := b.api.in(t).call(b.stepUpToken, http.MethodPost, path+"/decision", map[string]string{"decision": "approve"}); status != http.StatusOK {
			t.Fatalf("consent: %d %s", status, raw)
		}
		if status, raw := b.haAPI.in(t).call(other.token, http.MethodPost, path+"/attach", nil); status != http.StatusForbidden {
			t.Errorf("another administrator opens it: %d %s", status, raw)
		}
		// Both replicas are asked at once, several times: one opening.
		var wg sync.WaitGroup
		opened := make(chan string, 6)
		for i := 0; i < 6; i++ {
			gateway := []string{b.gatewayURL, b.haGatewayURL}[i%2]
			wg.Add(1)
			go func() {
				defer wg.Done()
				req, _ := http.NewRequest(http.MethodPost, gateway+path+"/attach", nil)
				req.Header.Set("Authorization", "Bearer "+admin.token)
				if resp, err := http.DefaultClient.Do(req); err == nil {
					_ = resp.Body.Close()
					if resp.StatusCode == http.StatusCreated {
						opened <- gateway
					}
				}
			}()
		}
		wg.Wait()
		if len(opened) != 1 {
			t.Errorf("%d openings of one takeover, want 1", len(opened))
		}
		if status, raw := b.haAPI.in(t).call(other.token, http.MethodPost, path+"/restore", nil); status != http.StatusForbidden {
			t.Errorf("another administrator ends it: %d %s", status, raw)
		}
	})
}

func TestTakeoverFlow_VNC_OutagesEndIt(t *testing.T) {
	b := startTakeoverBench(t)

	t.Run("no audit, no opening", func(t *testing.T) {
		session, owner := b.session(t)
		admin := b.admin(t)
		request := b.approved(t, admin, session, "exclusive", 5)
		signal(t, "STOP", b.auditService)
		resumed := false
		resume := func() {
			if !resumed {
				resumed = true
				signal(t, "CONT", b.auditService)
			}
		}
		defer resume()
		if _, status, raw := b.ticket(t, admin, session, request); status/100 == 2 {
			t.Fatalf("opened without an audit: %d %s", status, raw)
		}
		resume()
		if got := b.status(t, b.api, b.stepUpToken, session); got == "active" {
			t.Fatal("a takeover that was refused is active")
		}
		owner.key(t, 0x71)
		b.reached(t, "the requester", 0x71)
	})

	for i, outage := range []struct {
		name string
		stop func(t *testing.T) (resume func())
	}{
		{"the audit goes", func(t *testing.T) func() { b.audit.setDown(true); return func() { b.audit.setDown(false) } }},
		{"the recorder goes", func(t *testing.T) func() {
			signal(t, "STOP", b.recorder)
			return func() { signal(t, "CONT", b.recorder) }
		}},
	} {
		t.Run(outage.name+" during it: what was typed stays outside", func(t *testing.T) {
			key := uint32(0x72 + i)
			session, owner := b.session(t)
			_, request, screen := b.take(t, session, "shared", 5)
			resume := outage.stop(t)
			defer func() { resume() }()
			_ = screen.conn.Write(context.Background(), websocket.MessageBinary, inputKey(key, true))
			screen.waitClosed(t, 30*time.Second, "after the outage")
			if b.target.sawKey(key) {
				t.Fatal("a key that is not on the record reached the target")
			}
			resume()
			resume = func() {}
			waitUntil(t, 30*time.Second, "the takeover to end", func() bool { return b.status(t, b.api, b.stepUpToken, session) == "revoked" })
			// Without its record the whole session ends, not the takeover alone: the requester could not
			// type either.
			owner.waitClosed(t, 10*time.Second, "without the record")
			if got := b.reason(t, request); got != "session_ended" {
				t.Errorf("reason %q", got)
			}
		})
	}

	t.Run("the Broker the proxy reports to goes: the other one ends it", func(t *testing.T) {
		session, owner := b.session(t)
		_, request, screen := b.take(t, session, "exclusive", 1)
		signal(t, "STOP", b.brokers[0])
		defer signal(t, "CONT", b.brokers[0])
		_ = screen.conn.CloseNow()
		waitUntil(t, 10*time.Second, "the requester's keys", func() bool {
			owner.key(t, 0x75)
			return b.target.sawKey(0x75)
		})
		waitUntil(t, 90*time.Second, "the surviving Broker to end it", func() bool { return b.reason(t, request) != "" })
	})

	t.Run("the proxy dies: the takeover does not stay active", func(t *testing.T) {
		session, owner := b.session(t)
		_, request, screen := b.take(t, session, "exclusive", 1)
		for _, proxy := range b.proxies {
			signal(t, "KILL", proxy)
		}
		screen.waitClosed(t, 10*time.Second, "after the proxy's death")
		owner.waitClosed(t, 10*time.Second, "after the proxy's death")
		// Its end (a minute at least), then what the Broker leaves the proxy to answer.
		waitUntil(t, 2*time.Minute, "the takeover to end", func() bool { return b.reason(t, request) != "" })
		if got := b.reason(t, request); got != "proxy_lost" {
			t.Errorf("reason %q", got)
		}
		b.endedOnce(t, session)
	})
}
