package interfaces

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/openbastion/openbastion/pkg/agentlink"
	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/pkg/screenstream"
	"github.com/openbastion/openbastion/pkg/targetdial"
	"github.com/openbastion/openbastion/services/proxy/rdp-vnc-proxy/internal/engine"
	"github.com/openbastion/openbastion/services/proxy/rdp-vnc-proxy/internal/infrastructure"
)

type targetVault struct{ fetched proxycore.Fetched }

func (v targetVault) FetchCredential(context.Context, string, string) (proxycore.Fetched, error) {
	return v.fetched, nil
}

type screenRefusalAudit struct {
	mu   sync.Mutex
	got  []map[string]string
	down bool
}

func (a *screenRefusalAudit) AuditTargetRefused(_ context.Context, sessionID string, details map[string]string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	details["session"] = sessionID
	a.got = append(a.got, details)
	if a.down {
		return errors.New("audit unreachable")
	}
	return nil
}

// A refused address ends a graphical session as an unreachable target does, before anything
// reaches it, and is audited — the target's as well as a KDC's (ADR-0222).
func TestScreenRefusesARefusedAddressAndAuditsIt(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	var reached atomic.Int32
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			reached.Add(1)
			_ = c.Close()
		}
	}()
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	targets := &targetdial.Dialer{}
	for name, protocol := range map[string]screenstream.Protocol{"vnc": screenstream.ProtocolVNC, "rdp": screenstream.ProtocolRDP} {
		for _, host := range []string{"127.0.0.1", "localhost"} {
			for _, down := range []bool{false, true} {
				audit := &screenRefusalAudit{down: down}
				vault := targetVault{proxycore.Fetched{Type: "password", Material: []byte("password"), TargetHost: net.JoinHostPort(host, port),
					TargetUser: "operator", TLSCertificateSHA256: strings.Repeat("ab", 32), TargetDomain: "target.example"}}
				s := testHTTPServer(readyGate{})
				s.listener = proxycore.NewListener(proxycore.NewCredentialFetcher(vault, "rdp-vnc-proxy"), proxycore.NewTerminator(noopAudit{}))
				s.recorder = &infrastructure.VideoRecorderClient{}
				s.codec = &engine.VNCCodec{Dial: targets.DialContext, TLSRoots: x509.NewCertPool()}
				s.WithRDP(&engine.RDPCodec{Dial: targets.DialContext, TLSRoots: x509.NewCertPool()}).WithTargetAudit(audit)
				ticket, err := s.pending.Register(infrastructure.PendingScreenSession{SessionID: "s-1", ScopeToken: "scope", Protocol: protocol, ExpiresAt: time.Now().Add(time.Minute)})
				if err != nil {
					t.Fatal(err)
				}
				done := make(chan struct{})
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { defer close(done); s.screen(w, r) }))
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http"), &websocket.DialOptions{
					Subprotocols: []string{screenSubprotocol}, HTTPHeader: http.Header{"Authorization": {"Bearer " + ticket}}})
				if err != nil {
					t.Fatal(err)
				}
				for {
					_, data, err := conn.Read(ctx)
					if err != nil {
						t.Fatalf("%s %s: no END: %v", name, host, err)
					}
					if m, err := screenstream.Decode(data); err == nil && m.Type == screenstream.TypeEnd {
						if m.EndCode != screenstream.EndCodeTargetUnreachable || m.Text != "target_unreachable" {
							t.Errorf("%s %s: END %d %q", name, host, m.EndCode, m.Text)
						}
						break
					}
				}
				_ = conn.CloseNow()
				<-done
				cancel()
				server.Close()
				if len(audit.got) != 1 || audit.got[0]["session"] != "s-1" || audit.got[0]["category"] != "loopback" || audit.got[0]["protocol"] != name || audit.got[0]["address"] == "" {
					t.Errorf("%s %s: audited %v", name, host, audit.got)
				}
			}
		}
	}
	time.Sleep(20 * time.Millisecond)
	if n := reached.Load(); n != 0 {
		t.Fatalf("the refused target received %d connection(s)", n)
	}
}

type screenSites struct {
	mu    sync.Mutex
	asked []agentlink.TunnelRequest
	err   error
}

func (f *screenSites) Dial(_ context.Context, in agentlink.TunnelRequest) (net.Conn, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, in)
	return nil, f.err
}

// ADR-0250: a screen of a site is never looked for directly, its KDCs neither, and a refusal of the agent is
// Agent Control's to write.
func TestAScreenOfASiteIsNeverReachedDirectly(t *testing.T) {
	said := func(code string) error { return &agentlink.TunnelError{Code: code} }
	for _, name := range []string{"vnc", "rdp"} {
		for what, tc := range map[string]struct {
			sites agentlink.SiteDialer
			given string // the site of the secret
			code  uint16
		}{
			"no agent":         {&screenSites{err: said(agentlink.CodeSiteUnreachable)}, "paris", screenstream.EndCodeSiteUnreachable},
			"no Agent Control": {nil, "paris", screenstream.EndCodeSiteUnreachable},
			"refused there":    {&screenSites{err: said(agentlink.CodeTargetRefused)}, "paris", screenstream.EndCodeTargetUnreachable},
			"a closed port":    {&screenSites{err: said(agentlink.CodeTargetUnreachable)}, "paris", screenstream.EndCodeTargetUnreachable},
			"another site":     {&screenSites{}, "rome", screenstream.EndCodeTargetUnreachable},
		} {
			audit := &screenRefusalAudit{}
			direct := func(context.Context, string, string) (net.Conn, error) {
				t.Errorf("%s, %s: connected directly", name, what)
				return nil, errors.New("no")
			}
			s := testHTTPServer(readyGate{})
			s.listener = proxycore.NewListener(proxycore.NewCredentialFetcher(targetVault{proxycore.Fetched{Type: "password", Material: []byte("password"), TargetHost: "10.0.0.9:5900", Site: tc.given,
				TargetUser: "operator", TLSCertificateSHA256: strings.Repeat("ab", 32), TargetDomain: "target.example"}}, "rdp-vnc-proxy"), proxycore.NewTerminator(noopAudit{}))
			s.recorder = &infrastructure.VideoRecorderClient{}
			s.codec = &engine.VNCCodec{Dial: direct, Sites: tc.sites, TLSRoots: x509.NewCertPool()}
			s.WithRDP(&engine.RDPCodec{Dial: direct, Sites: tc.sites, TLSRoots: x509.NewCertPool()}).WithTargetAudit(audit)
			ask := func() *httptest.ResponseRecorder {
				w := httptest.NewRecorder()
				s.establish(w, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"session_id":"s-1","actor_id":"ann","account_id":"acc","protocol":"`+name+`","target_host":"10.0.0.9:5900","vault_scope_token":"scope","ttl_seconds":60,"site":"paris"}`)))
				return w
			}
			if w := ask(); w.Code != http.StatusServiceUnavailable {
				t.Fatalf("a proxy without Agent Control: %d %s", w.Code, w.Body)
			}
			s.WithSites(true)
			w := ask()
			var out establishResponse
			if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || out.Site != "paris" {
				t.Fatalf("%d %s", w.Code, w.Body)
			}
			server := httptest.NewServer(http.HandlerFunc(s.screen))
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http"), &websocket.DialOptions{
				Subprotocols: []string{screenSubprotocol}, HTTPHeader: http.Header{"Authorization": {"Bearer " + out.ConnectionTicket}}})
			if err != nil {
				t.Fatal(err)
			}
			for {
				_, data, err := conn.Read(ctx)
				if err != nil {
					t.Fatalf("%s, %s: no END: %v", name, what, err)
				}
				if m, err := screenstream.Decode(data); err == nil && m.Type == screenstream.TypeEnd {
					if m.EndCode != tc.code {
						t.Errorf("%s, %s: END %d %q", name, what, m.EndCode, m.Text)
					}
					break
				}
			}
			_ = conn.CloseNow()
			server.Close()
			cancel()
			if sites, _ := tc.sites.(*screenSites); sites != nil {
				sites.mu.Lock()
				for _, in := range sites.asked {
					if in != (agentlink.TunnelRequest{Site: "paris", Address: "10.0.0.9:5900", SessionID: "s-1", ActorID: "ann", AccountID: "acc"}) {
						t.Errorf("%s, %s: asked %+v", name, what, in)
					}
				}
				if (len(sites.asked) == 0) != (what == "another site") {
					t.Errorf("%s, %s: asked %d times", name, what, len(sites.asked))
				}
				sites.mu.Unlock()
			}
			if len(audit.got) != 0 {
				t.Errorf("%s, %s: this proxy wrote %v", name, what, audit.got)
			}
		}
	}
}
