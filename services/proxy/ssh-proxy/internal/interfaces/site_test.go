package interfaces

import (
	"context"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/agentlink"
	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/pkg/sshtunnel"
	"github.com/openbastion/openbastion/pkg/targetdial"
	"github.com/openbastion/openbastion/services/proxy/ssh-proxy/internal/infrastructure"
	"github.com/openbastion/openbastion/services/proxy/ssh-proxy/internal/sshcodec"
	"golang.org/x/crypto/ssh"
)

type fakeSites struct {
	mu    sync.Mutex
	asked []agentlink.TunnelRequest
	err   error
}

func (f *fakeSites) Dial(_ context.Context, in agentlink.TunnelRequest) (net.Conn, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, in)
	return nil, f.err
}

// Whatever happens in the site, its target is never looked for in this proxy's own network (ADR-0250):
// the witness would answer, and this proxy is allowed to reach it.
func TestATargetOfASiteIsNeverReachedDirectly(t *testing.T) {
	policy, err := targetdial.ParsePolicy("127.0.0.0/8", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, way := range []string{"shell", "terminal", "sftp"} {
		for name, tc := range map[string]struct {
			sites agentlink.SiteDialer
			site  bool // the operator is told that the site, and not the target, is the matter
		}{
			"no agent":           {&fakeSites{err: &agentlink.TunnelError{Code: agentlink.CodeSiteUnreachable}}, true},
			"Agent Control down": {&fakeSites{err: errors.New("connection refused")}, true},
			"no Agent Control":   {nil, true},
			"refused":            {&fakeSites{err: &agentlink.TunnelError{Code: agentlink.CodeTargetRefused, Category: "loopback"}}, false},
			"a closed port":      {&fakeSites{err: &agentlink.TunnelError{Code: agentlink.CodeTargetUnreachable}}, false},
		} {
			t.Run(way+" "+name, func(t *testing.T) {
				port, reached := witnessTarget(t)
				server, open := targetTestServer(t, &refusalAudit{})
				server.Targets, server.Sites = &targetdial.Dialer{Policy: policy}, tc.sites
				address := net.JoinHostPort("127.0.0.1", port)
				told := open(t, way, &infrastructure.PendingSession{SessionID: "s-1", ActorID: "alice", AccountID: "acc-1", Site: "paris", TargetHost: address,
					TargetUser: "root", ExpiresAt: time.Now().Add(time.Minute), BrowserSFTPDownloadEnabled: true})
				want := map[bool]string{true: "site unavailable", false: "target unavailable"}[tc.site]
				if way == "shell" {
					want = map[bool]string{true: "site_unreachable", false: "target_unreachable"}[tc.site]
				}
				if !strings.Contains(told, want) || strings.Contains(told, port) || strings.Contains(told, "loopback") {
					t.Errorf("the operator is told %q, want %q", told, want)
				}
				if n := reached.Load(); n != 0 {
					t.Errorf("the address was reached %d time(s) in this network", n)
				}
				if f, ok := tc.sites.(*fakeSites); ok && (len(f.asked) != 1 || f.asked[0] != agentlink.TunnelRequest{Site: "paris", Address: address, SessionID: "s-1", ActorID: "alice", AccountID: "acc-1"}) {
					t.Errorf("asked %+v", f.asked)
				}
			})
		}
	}
}

// The address the Vault gives a secret for is a machine of a site: the same address of another is another.
func TestTheSecretOfAnotherSiteIsNotSent(t *testing.T) {
	for _, sites := range [][2]string{{"paris", ""}, {"", "paris"}, {"paris", "rome"}} {
		a, b := net.Pipe()
		go func() { buf := make([]byte, 1); _, _ = b.Read(buf); _ = b.Close() }()
		codec := &sshcodec.Codec{TargetHost: "10.0.0.1:22", Site: sites[0], DialTimeout: time.Second}
		err := codec.Relay(context.Background(), a, a, &proxycore.Credential{TargetHost: "10.0.0.1:22", Site: sites[1], HostKey: "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIC4DoGHWLAW6lDc2nUPEk0OinOIhont/UMnJzJUQCiKK"})
		if !errors.Is(err, sshcodec.ErrHostKeyMismatch) || !strings.Contains(err.Error(), "site") {
			t.Errorf("a session through %q with a secret of %q: %v", sites[0], sites[1], err)
		}
		_ = a.Close()
	}
}

func TestEstablish_TheSiteIsSaidOrRefused(t *testing.T) {
	establish := func(sites agentlink.SiteDialer, protocol, site, more string) (*httptest.ResponseRecorder, *infrastructure.PendingSessions) {
		pending := infrastructure.NewPendingSessions()
		srv := NewHTTPServer(pending, "127.0.0.1:2222")
		srv.Live = proxycore.NewLiveSessions()
		srv.SSH = &SSHServer{Sites: sites}
		rec := httptest.NewRecorder()
		srv.Routes().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/internal/v1/establish-session", strings.NewReader(
			`{"session_id":"s1","target_host":"10.0.0.5:22","target_user":"root","protocol":"`+protocol+`","vault_scope_token":"scope","ttl_seconds":60,"site":"`+site+`"`+more+`}`)))
		return rec, pending
	}
	const who = `,"actor_id":"operator","account_id":"acc"`
	if rec, _ := establish(&fakeSites{}, "ssh", "paris", who); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"site":"paris"`) {
		t.Errorf("%d %s", rec.Code, rec.Body)
	}
	if rec, _ := establish(nil, "ssh", "", who); rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "site") {
		t.Errorf("no site: %d %s", rec.Code, rec.Body)
	}
	for name, tc := range map[string]struct {
		sites                agentlink.SiteDialer
		protocol, site, more string
	}{"no Agent Control": {nil, "ssh", "paris", who}, "another protocol": {&fakeSites{}, "vnc", "paris", ""}} {
		if rec, _ := establish(tc.sites, tc.protocol, tc.site, tc.more); rec.Code < 400 || strings.Contains(rec.Body.String(), "ticket") {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
}

// A destination of a port forwarding would be an address of the site: it is refused, not opened here.
func TestSSHLocalTunnel_OfASiteIsRefused(t *testing.T) {
	policy := sshtunnel.Policy{Destinations: []sshtunnel.Destination{{Host: "db.internal", Port: 5432}}}
	client, _, audit, dialer, _ := startSSHTunnelTestOfSite(t, "paris", true, policy, []net.IPAddr{{IP: net.ParseIP("10.20.30.40")}}, "")
	_, err := client.Dial("tcp", "db.internal:5432")
	var refused *ssh.OpenChannelError
	if !errors.As(err, &refused) || refused.Reason != ssh.Prohibited || len(dialer.snapshot()) != 0 {
		t.Fatalf("%v, dialed %v", err, dialer.snapshot())
	}
	if e := audit.snapshot(); len(e) != 1 || e[0].action != "session.tunnel_refused" || e[0].details["reason"] != "site_not_supported" {
		t.Errorf("%+v", e)
	}
}
