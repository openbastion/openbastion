package interfaces

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"io"
	"net"
	"strconv"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/pkg/sshtunnel"
	"github.com/openbastion/openbastion/pkg/targetdial"
	"github.com/openbastion/openbastion/services/proxy/ssh-proxy/internal/infrastructure"
	"github.com/openbastion/openbastion/services/proxy/ssh-proxy/internal/sshcodec"
)

type tunnelAuditEvent struct {
	actorID, action, resourceID string
	details                     map[string]string
	success                     bool
}

type tunnelTestAudit struct {
	mu          sync.Mutex
	events      []tunnelAuditEvent
	failAction  string
	blockAction string
}

func (a *tunnelTestAudit) EmitEventWithDetails(ctx context.Context, actorID, action, _ string, resourceID string, details map[string]string, success bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if action == a.blockAction {
		<-ctx.Done()
		return ctx.Err()
	}
	if action == a.failAction {
		return errors.New("audit unavailable")
	}
	copyDetails := make(map[string]string, len(details))
	for key, value := range details {
		copyDetails[key] = value
	}
	a.events = append(a.events, tunnelAuditEvent{actorID: actorID, action: action, resourceID: resourceID, details: copyDetails, success: success})
	return nil
}

func (a *tunnelTestAudit) snapshot() []tunnelAuditEvent {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]tunnelAuditEvent(nil), a.events...)
}

type tunnelTestResolver struct{ answers []net.IPAddr }

func (r tunnelTestResolver) LookupIPAddr(context.Context, string) ([]net.IPAddr, error) {
	return append([]net.IPAddr(nil), r.answers...), nil
}

type tunnelTestDialer struct {
	mu         sync.Mutex
	targetAddr string
	addresses  []string
}

func (d *tunnelTestDialer) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	d.mu.Lock()
	d.addresses = append(d.addresses, address)
	d.mu.Unlock()
	return (&net.Dialer{}).DialContext(ctx, network, d.targetAddr)
}

func (d *tunnelTestDialer) snapshot() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string(nil), d.addresses...)
}

func startSSHTunnelTest(t *testing.T, allowed bool, policy sshtunnel.Policy, answers []net.IPAddr, failAudit string) (*ssh.Client, *proxycore.Listener, *tunnelTestAudit, *tunnelTestDialer, string) {
	t.Helper()
	return startSSHTunnelTestOfSite(t, "", allowed, policy, answers, failAudit)
}

func startSSHTunnelTestOfSite(t *testing.T, site string, allowed bool, policy sshtunnel.Policy, answers []net.IPAddr, failAudit string) (*ssh.Client, *proxycore.Listener, *tunnelTestAudit, *tunnelTestDialer, string) {
	t.Helper()
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(privateKey)
	if err != nil {
		t.Fatal(err)
	}
	target, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = target.Close() })
	go func() {
		for {
			conn, err := target.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				_, _ = io.Copy(conn, conn)
			}()
		}
	}()

	const sessionID = "session-ssh-tunnel"
	pending := infrastructure.NewPendingSessions()
	ticket := pending.Register(&infrastructure.PendingSession{
		SessionID: sessionID, ExpiresAt: time.Now().Add(time.Minute),
		ActorID: "operator-17", AccountID: "prod-ssh-01", TunnelAllowed: allowed,
		TunnelPolicy: policy, Site: site,
	})
	listener := proxycore.NewListener(nil, nil)
	audit := &tunnelTestAudit{failAction: failAudit}
	dialer := &tunnelTestDialer{targetAddr: target.Addr().String()}
	server := &SSHServer{
		HostSigner: signer, Pending: pending, Listener: listener, TunnelAudit: audit,
		TunnelResolver: tunnelTestResolver{answers: answers}, TunnelDialer: dialer,
		DialTimeout: time.Second,
	}
	ctx, cancel := context.WithCancel(context.Background())
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	go func() { _ = server.Serve(ctx, ln) }()
	t.Cleanup(func() { cancel(); _ = ln.Close() })

	clientConfig := &ssh.ClientConfig{
		User:            "operator",
		Auth:            []ssh.AuthMethod{ssh.Password(ticket)},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         2 * time.Second,
	}
	client, err := ssh.Dial("tcp", ln.Addr().String(), clientConfig)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client, listener, audit, dialer, sessionID
}

func TestSSHLocalTunnel_AllowedDirectTCPIPIsAuditedAndRelayedWithoutSessionChannel(t *testing.T) {
	policy := sshtunnel.Policy{Destinations: []sshtunnel.Destination{{Host: "db.internal", Port: 5432}}}
	client, _, audit, dialer, sessionID := startSSHTunnelTest(t, true, policy, []net.IPAddr{{IP: net.ParseIP("10.20.30.40")}}, "")
	channel, err := client.Dial("tcp", "DB.INTERNAL.:5432")
	if err != nil {
		t.Fatalf("open direct-tcpip channel: %v", err)
	}
	if _, err := channel.Write([]byte("hello tunnel")); err != nil {
		t.Fatal(err)
	}
	got := make([]byte, len("hello tunnel"))
	if _, err := io.ReadFull(channel, got); err != nil {
		t.Fatal(err)
	}
	if string(got) != "hello tunnel" {
		t.Fatalf("echo = %q", got)
	}
	if err := channel.Close(); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		events := audit.snapshot()
		if len(events) >= 2 && events[len(events)-1].action == "session.tunnel_closed" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	events := audit.snapshot()
	if len(events) != 2 || events[0].action != "session.tunnel_opened" || events[1].action != "session.tunnel_closed" {
		t.Fatalf("tunnel audit events = %+v", events)
	}
	policyDigest, _ := policy.Digest()
	if events[0].actorID != "operator-17" || events[0].resourceID != sessionID || events[0].details["account_id"] != "prod-ssh-01" || events[0].details["destination_host"] != "db.internal" || events[0].details["policy_sha256"] != policyDigest {
		t.Fatalf("open event provenance/details = %+v", events[0])
	}
	if events[1].details["account_id"] != "prod-ssh-01" || events[1].details["policy_sha256"] != policyDigest || events[1].details["bytes_to_target"] != "12" || events[1].details["bytes_from_target"] != "12" || events[1].details["status"] != "complete" {
		t.Fatalf("close event counters = %+v", events[1].details)
	}
	addresses := dialer.snapshot()
	if len(addresses) != 1 || addresses[0] != "10.20.30.40:5432" {
		t.Fatalf("dialer received %v; it must receive the validated IP, not the DNS name", addresses)
	}
}

func TestSSHLocalTunnel_DeniedCapabilityDoesNotDialTarget(t *testing.T) {
	policy := sshtunnel.Policy{Destinations: []sshtunnel.Destination{{Host: "db.internal", Port: 5432}}}
	client, _, audit, dialer, _ := startSSHTunnelTest(t, false, policy, []net.IPAddr{{IP: net.ParseIP("10.20.30.40")}}, "")
	if _, err := client.Dial("tcp", "db.internal:5432"); err == nil {
		t.Fatal("direct-tcpip succeeded without the session-scoped capability")
	}
	if len(dialer.snapshot()) != 0 {
		t.Fatalf("unauthorized tunnel dialed a target: %v", dialer.snapshot())
	}
	events := audit.snapshot()
	if len(events) != 1 || events[0].action != "session.tunnel_refused" || events[0].success || events[0].details["reason"] != "tunnel_capability_denied" {
		t.Fatalf("refusal was not audited: %+v", events)
	}
}

func TestSSHLocalTunnel_RejectsMixedSafeAndForbiddenDNSAnswersBeforeDial(t *testing.T) {
	policy := sshtunnel.Policy{Destinations: []sshtunnel.Destination{{Host: "db.internal", Port: 5432}}}
	answers := []net.IPAddr{{IP: net.ParseIP("10.20.30.40")}, {IP: net.ParseIP("127.0.0.1")}}
	client, _, audit, dialer, _ := startSSHTunnelTest(t, true, policy, answers, "")
	if _, err := client.Dial("tcp", "db.internal:5432"); err == nil {
		t.Fatal("mixed DNS answer containing loopback was accepted")
	}
	if len(dialer.snapshot()) != 0 {
		t.Fatalf("proxy dialed before validating all DNS answers: %v", dialer.snapshot())
	}
	events := audit.snapshot()
	if len(events) != 1 || events[0].action != "session.tunnel_refused" || events[0].details["reason"] != "destination_resolution_failed" {
		t.Fatalf("DNS refusal was not audited: %+v", events)
	}
}

func TestSSHLocalTunnel_AuditUnavailableFailsClosedBeforeChannelAccept(t *testing.T) {
	policy := sshtunnel.Policy{Destinations: []sshtunnel.Destination{{Host: "db.internal", Port: 5432}}}
	client, _, audit, dialer, _ := startSSHTunnelTest(t, true, policy, []net.IPAddr{{IP: net.ParseIP("10.20.30.40")}}, "session.tunnel_opened")
	if _, err := client.Dial("tcp", "db.internal:5432"); err == nil {
		t.Fatal("channel accepted without durable open audit")
	}
	if len(dialer.snapshot()) != 1 {
		t.Fatalf("expected target connect before audit, got %v", dialer.snapshot())
	}
	if len(audit.snapshot()) != 0 {
		t.Fatalf("failed audit was recorded as durable: %+v", audit.snapshot())
	}
}

func TestSSHLocalTunnel_OpenAuditHasABoundedDeadlineAndFailsClosed(t *testing.T) {
	policy := sshtunnel.Policy{Destinations: []sshtunnel.Destination{{Host: "db.internal", Port: 5432}}}
	client, _, audit, dialer, _ := startSSHTunnelTest(t, true, policy, []net.IPAddr{{IP: net.ParseIP("10.20.30.40")}}, "")
	audit.blockAction = "session.tunnel_opened"
	started := time.Now()
	if _, err := client.Dial("tcp", "db.internal:5432"); err == nil {
		t.Fatal("channel accepted while the open audit was unresponsive")
	}
	if elapsed := time.Since(started); elapsed > sshTunnelAuditTimeout+time.Second {
		t.Fatalf("open audit was not bounded: %s", elapsed)
	}
	if len(dialer.snapshot()) != 1 {
		t.Fatalf("expected one pre-audit target connection, got %v", dialer.snapshot())
	}
	if len(audit.snapshot()) != 0 {
		t.Fatalf("unacknowledged audit was recorded as durable: %+v", audit.snapshot())
	}
}

func TestSSHLocalTunnel_RevocationClosesDirectTCPIPChannel(t *testing.T) {
	policy := sshtunnel.Policy{Destinations: []sshtunnel.Destination{{Host: "db.internal", Port: 5432}}}
	client, listener, _, _, sessionID := startSSHTunnelTest(t, true, policy, []net.IPAddr{{IP: net.ParseIP("10.20.30.40")}}, "")
	channel, err := client.Dial("tcp", "db.internal:5432")
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(time.Second)
	for listener.Live.OpenConnections(sessionID) != 1 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got := listener.Live.OpenConnections(sessionID); got != 1 {
		t.Fatalf("live tunnel connections=%d, want 1", got)
	}
	revocation := listener.Live.Revoke(sessionID, time.Now().Add(time.Minute))
	if revocation.Cut() != 1 || revocation.Wait(time.Second) != 0 {
		t.Fatalf("revocation did not close the tunnel: cut=%d stillOpen=%d", revocation.Cut(), revocation.Wait(time.Second))
	}
	_ = channel.SetReadDeadline(time.Now().Add(time.Second))
	if _, err := channel.Read(make([]byte, 1)); err == nil {
		t.Fatal("tunnel channel remained readable after session revocation")
	}
}

func TestSSHTunnelIPSafetyRejectsSpecialAddressesButAllowsExplicitPrivateDestinations(t *testing.T) {
	// An exception declared for the targets opens nothing to a tunnel.
	policy, err := targetdial.ParsePolicy("127.0.0.0/8,::1/128,100.64.0.0/10", "")
	if err != nil {
		t.Fatal(err)
	}
	server := &SSHServer{Targets: &targetdial.Dialer{Policy: policy}}
	for _, raw := range []string{"0.0.0.0", "127.0.0.1", "169.254.169.254", "224.0.0.1", "255.255.255.255", "100.100.100.200", "::", "::1", "ff02::1", "fd00:ec2::254",
		"100.64.0.1", "64:ff9b::a9fe:a9fe", "64:ff9b:1::a9fe:a9fe", "2002:a9fe:a9fe::", "::127.0.0.1"} {
		if server.allowsTunnelIP(net.ParseIP(raw)) {
			t.Errorf("special address %s was allowed", raw)
		}
	}
	for _, raw := range []string{"10.0.0.5", "172.16.0.2", "192.168.1.4", "fd12:3456::1"} {
		if !server.allowsTunnelIP(net.ParseIP(raw)) {
			t.Errorf("explicit private destination %s was rejected", raw)
		}
	}
	if _, err := strconv.Atoi("5432"); err != nil {
		t.Fatal(err)
	}
}

func TestSSHTunnelLimitIsSharedAcrossConnectionsForOneSession(t *testing.T) {
	server := &SSHServer{MaxBytesPerSecond: 1024}
	shellLimiter := server.acquireSessionRateLimiter("session-1", time.Now().Add(time.Minute))
	if shellLimiter == nil || shellLimiter.Rate() != 1024 {
		t.Fatalf("shell session rate limiter = %+v", shellLimiter)
	}
	var firstLimiter *sshcodec.SessionRateLimiter
	for i := 0; i < maxSSHTunnelChannels; i++ {
		limiter, ok := server.acquireTunnelSlot("session-1", time.Now().Add(time.Minute))
		if !ok {
			t.Fatalf("session tunnel slot %d was refused", i+1)
		}
		if i == 0 {
			firstLimiter = limiter
			if limiter == nil || limiter.Rate() != 1024 || limiter != shellLimiter {
				t.Fatalf("session rate limiter is not shared with the shell: %+v", limiter)
			}
		} else if limiter != firstLimiter {
			t.Fatal("tunnel channels do not share the session rate limiter")
		}
	}
	if _, ok := server.acquireTunnelSlot("session-1", time.Now().Add(time.Minute)); ok {
		t.Fatal("ninth tunnel was accepted for one session")
	}
	if _, ok := server.acquireTunnelSlot("session-2", time.Now().Add(time.Minute)); !ok {
		t.Fatal("one session exhausted another session's tunnel budget")
	}
	server.releaseTunnelSlot("session-1")
	if _, ok := server.acquireTunnelSlot("session-1", time.Now().Add(time.Minute)); !ok {
		t.Fatal("released tunnel slot was not reusable")
	}
	server.releaseTunnelSlot("session-1")
	server.releaseTunnelSlot("session-2")
	server.releaseSessionRateLimiter("session-1")
	reconnectedLimiter := server.acquireSessionRateLimiter("session-1", time.Now().Add(time.Minute))
	if reconnectedLimiter != shellLimiter {
		t.Fatal("reconnecting with a new ticket reset the session rate limiter")
	}
	server.releaseSessionRateLimiter("session-1")
	for i := 0; i < maxSSHTunnelChannels-1; i++ {
		server.releaseTunnelSlot("session-1")
	}
	if len(server.tunnelStates) != 2 {
		t.Fatalf("session rate-limit state was not retained until expiry: %v", server.tunnelStates)
	}
	server.tunnelMu.Lock()
	expired := make(map[string]*sessionTunnelState, len(server.tunnelStates))
	for id, state := range server.tunnelStates {
		state.expiresAt = time.Now().Add(-time.Second)
		expired[id] = state
	}
	server.tunnelMu.Unlock()
	for id, state := range expired {
		server.cleanupTunnelState(id, state)
	}
	if len(server.tunnelStates) != 0 {
		t.Fatalf("expired session state leaked: %v", server.tunnelStates)
	}
}

func TestSSHLocalTunnel_RevokedSessionCannotOpenANewChannelOnAnAuthenticatedConnection(t *testing.T) {
	policy := sshtunnel.Policy{Destinations: []sshtunnel.Destination{{Host: "db.internal", Port: 5432}}}
	client, listener, audit, dialer, sessionID := startSSHTunnelTest(t, true, policy, []net.IPAddr{{IP: net.ParseIP("10.20.30.40")}}, "")
	listener.Live.Revoke(sessionID, time.Now().Add(time.Minute))
	if _, err := client.Dial("tcp", "db.internal:5432"); err == nil {
		t.Fatal("an authenticated SSH transport opened a tunnel after its session was revoked")
	}
	if len(dialer.snapshot()) != 0 {
		t.Fatalf("revoked session dialed the target: %v", dialer.snapshot())
	}
	events := audit.snapshot()
	if len(events) != 1 || events[0].action != "session.tunnel_refused" || events[0].details["account_id"] != "prod-ssh-01" || events[0].details["reason"] != "session_revoked" {
		t.Fatalf("revoked-channel refusal was not audited: %+v", events)
	}
}

func TestAcceptSessionChannelAllowsTunnelOnlyConnectionToCloseQuietly(t *testing.T) {
	channels := make(chan ssh.NewChannel)
	close(channels)
	_, _, _, _, _, err := acceptSessionChannel(channels)
	if !errors.Is(err, errClientClosedBeforeSession) {
		t.Fatalf("closed tunnel-only connection error = %v", err)
	}
}

func TestSSHLocalTunnelRejectsPortOverflowBeforeUint16Conversion(t *testing.T) {
	policy := sshtunnel.Policy{Destinations: []sshtunnel.Destination{{Host: "db.internal", Port: 1}}}
	client, _, audit, dialer, _ := startSSHTunnelTest(t, true, policy, []net.IPAddr{{IP: net.ParseIP("10.20.30.40")}}, "")
	payload := ssh.Marshal(struct {
		DestinationAddress string
		DestinationPort    uint32
		OriginatorAddress  string
		OriginatorPort     uint32
	}{"db.internal", 65537, "127.0.0.1", 12345})
	_, _, err := client.OpenChannel("direct-tcpip", payload)
	if err == nil {
		t.Fatal("port 65537 was truncated to an allowlisted port 1")
	}
	if len(dialer.snapshot()) != 0 {
		t.Fatalf("overflow port reached the target: %v", dialer.snapshot())
	}
	events := audit.snapshot()
	if len(events) != 1 || events[0].details["reason"] != "invalid_destination_port" {
		t.Fatalf("invalid port refusal was not audited: %+v", events)
	}
}

// An SSH connection with nothing open on it does not hold a stopping proxy: it opens no tunnel either.
func TestSSHLocalTunnel_AStoppingProxyOpensNone_AndTheAuditSaysWhy(t *testing.T) {
	policy := sshtunnel.Policy{Destinations: []sshtunnel.Destination{{Host: "db.internal", Port: 5432}}}
	client, listener, audit, dialer, _ := startSSHTunnelTest(t, true, policy, []net.IPAddr{{IP: net.ParseIP("10.20.30.40")}}, "")
	listener.Live.Drain(context.Background(), 0)
	if _, err := client.Dial("tcp", "db.internal:5432"); err == nil || len(dialer.snapshot()) != 0 {
		t.Fatalf("a tunnel was opened: %v %v", err, dialer.snapshot())
	}
	if events := audit.snapshot(); len(events) != 1 || events[0].details["reason"] != "proxy_stopping" {
		t.Fatalf("audit %+v", events)
	}
}
