package interfaces

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/openbastion/openbastion/pkg/cmdpolicy"
	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/pkg/mtls/pki"
	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/pkg/targetdial"
	"github.com/openbastion/openbastion/services/proxy/ssh-proxy/internal/infrastructure"
	"golang.org/x/crypto/ssh"
)

func TestSSHTerminalEndpointRejectsQueryAndMissingTicket(t *testing.T) {
	pending := infrastructure.NewPendingSessions()
	listener := proxycore.NewListener(nil, nil)
	server := NewHTTPServer(pending, "")
	server.SSH = &SSHServer{Listener: listener, Pending: pending}
	server.Live = listener.Live
	for _, tc := range []struct {
		name, path, authorization string
		want                      int
	}{{"query", "/internal/v1/terminal?ticket=secret", "Bearer ticket", http.StatusBadRequest}, {"missing bearer", "/internal/v1/terminal", "", http.StatusUnauthorized}, {"invalid bearer", "/internal/v1/terminal", "Bearer invalid", http.StatusUnauthorized}} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tc.path, nil)
			if tc.authorization != "" {
				req.Header.Set("Authorization", tc.authorization)
			}
			rec := httptest.NewRecorder()
			server.handleSSHTerminal(rec, req)
			if rec.Code != tc.want {
				t.Fatalf("status=%d body=%s", rec.Code, rec.Body.String())
			}
		})
	}
}

func TestSSHTerminalStreamSeparatesBinaryInputAndResize(t *testing.T) {
	got := make(chan *sshTerminalStream, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{sshTerminalSubprotocol}, InsecureSkipVerify: true})
		if err != nil {
			return
		}
		defer c.Close(websocket.StatusNormalClosure, "")
		got <- newSSHTerminalStream(r.Context(), c)
		<-r.Context().Done()
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http"), &websocket.DialOptions{Subprotocols: []string{sshTerminalSubprotocol}})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(websocket.StatusNormalClosure, "")
	stream := <-got
	if err := c.Write(ctx, websocket.MessageText, []byte(`{"type":"resize","cols":120,"rows":40}`)); err != nil {
		t.Fatal(err)
	}
	if err := c.Write(ctx, websocket.MessageBinary, []byte("ls\n")); err != nil {
		t.Fatal(err)
	}
	type readResult struct {
		data string
		err  error
	}
	read := make(chan readResult, 1)
	go func() {
		buf := make([]byte, 16)
		n, err := stream.Read(buf)
		read <- readResult{data: string(buf[:n]), err: err}
	}()
	resize := <-stream.TerminalResizes()
	if resize.Columns != 120 || resize.Rows != 40 {
		t.Fatalf("resize=%+v", resize)
	}
	result := <-read
	if result.err != nil {
		t.Fatal(result.err)
	}
	if result.data != "ls\n" {
		t.Fatalf("input=%q", result.data)
	}
	if err := c.Write(ctx, websocket.MessageText, []byte(`{"type":"resize","cols":121,"rows":40}`)); err != nil {
		t.Fatal(err)
	}
	_, err = stream.Read(make([]byte, 1))
	if err == nil || !strings.Contains(err.Error(), "resize rate") {
		t.Fatalf("expected resize rate rejection, got %v", err)
	}
	// This unit test exercises the post-handshake stream contract; the
	// proxy's handler opens this gate only after writing the ready frame.
	stream.MarkReady()
	if n, err := stream.Write([]byte("output")); err != nil || n != 6 {
		t.Fatalf("write n=%d err=%v", n, err)
	}
	typ, payload, err := c.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if typ != websocket.MessageBinary || string(payload) != "output" {
		t.Fatalf("frame type=%v payload=%q", typ, payload)
	}
}

type terminalTestVault struct{ scope, password, target, hostKey string }

func (v terminalTestVault) FetchCredential(_ context.Context, scope, caller string) (proxycore.Fetched, error) {
	if scope != v.scope || caller != mtls.SSHProxy {
		return proxycore.Fetched{}, fmt.Errorf("unexpected Vault request")
	}
	return proxycore.Fetched{Type: "password", Material: []byte(v.password), TargetHost: v.target, TargetUser: "operator", HostKey: v.hostKey}, nil
}

type terminalTestAudit struct{}

func (terminalTestAudit) EmitEvent(context.Context, string, string, string, bool) error { return nil }

func startTerminalTestTarget(t *testing.T, password string) (string, string) {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	config := &ssh.ServerConfig{PasswordCallback: func(_ ssh.ConnMetadata, got []byte) (*ssh.Permissions, error) {
		if string(got) != password {
			return nil, fmt.Errorf("bad target password")
		}
		return nil, nil
	}}
	config.AddHostKey(signer)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				sshConn, chans, reqs, err := ssh.NewServerConn(conn, config)
				if err != nil {
					return
				}
				defer sshConn.Close()
				go ssh.DiscardRequests(reqs)
				for incoming := range chans {
					if incoming.ChannelType() != "session" {
						_ = incoming.Reject(ssh.UnknownChannelType, "unsupported")
						continue
					}
					ch, requests, err := incoming.Accept()
					if err != nil {
						return
					}
					go func() {
						for req := range requests {
							accepted := req.Type == "pty-req" || req.Type == "shell" || req.Type == "window-change"
							if req.WantReply {
								_ = req.Reply(accepted, nil)
							}
						}
					}()
					go func() {
						defer ch.Close()
						scanner := bufio.NewScanner(ch)
						for scanner.Scan() {
							_, _ = fmt.Fprintf(ch, "echo:%s\\r\\n", scanner.Text())
						}
					}()
				}
			}()
		}
	}()
	return ln.Addr().String(), strings.TrimSpace(string(ssh.MarshalAuthorizedKey(signer.PublicKey())))
}

func TestSSHTerminalEndpointUsesRealMTLSIdentityAndConsumesTicketOnce(t *testing.T) {
	const trustDomain = "ssh-terminal.integration"
	pkiDir := t.TempDir()
	ca, err := pki.InitDir(pkiDir, trustDomain, 24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	for _, service := range []string{mtls.SSHProxy, mtls.APIGateway, mtls.SessionBroker} {
		if _, err := pki.IssueToDir(ca, pkiDir, service, pki.IssueOptions{TTL: time.Hour}); err != nil {
			t.Fatal(err)
		}
	}
	identity := func(service string) *mtls.Runtime {
		t.Helper()
		rt, err := mtls.SetupWith(service, mtls.Settings{Mode: mtls.Required, TrustDomain: trustDomain,
			CertFile: pki.CertFile(pkiDir, service), KeyFile: pki.KeyFile(pkiDir, service), CAFile: pki.CAFile(pkiDir)})
		if err != nil {
			t.Fatal(err)
		}
		return rt
	}

	const targetPassword, scopeToken = "test-target-password", "terminal-test-scope"
	targetAddr, targetHostKey := startTerminalTestTarget(t, targetPassword)
	pending := infrastructure.NewPendingSessions()
	fetcher := proxycore.NewCredentialFetcher(terminalTestVault{scope: scopeToken, password: targetPassword, target: targetAddr, hostKey: targetHostKey}, mtls.SSHProxy)
	listener := proxycore.NewListener(fetcher, proxycore.NewTerminator(terminalTestAudit{}))
	listener.Recording = proxycore.RecordingConfig{Policy: proxycore.RecordingBestEffort}
	loopback, err := targetdial.ParsePolicy("127.0.0.0/8", "")
	if err != nil {
		t.Fatal(err)
	}
	ssh := &SSHServer{Pending: pending, Listener: listener, WebTerminalMaxBytesPerSecond: 1 << 20, Targets: &targetdial.Dialer{Policy: loopback}}
	proxyHTTP := NewHTTPServer(pending, "")
	proxyHTTP.SSH, proxyHTTP.Live = ssh, listener.Live

	proxyIdentity := identity(mtls.SSHProxy)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	proxyServer := proxyIdentity.Server(ln.Addr().String(), proxyHTTP.Routes(), CallerRules())
	go func() { _ = proxyServer.ServeTLS(ln, "", "") }()
	t.Cleanup(func() { _ = proxyServer.Close() })
	endpoint := "https://" + ln.Addr().String()
	wsURL := "wss://" + ln.Addr().String() + "/internal/v1/terminal"

	newClient := func(service string) *http.Client {
		t.Helper()
		rt := identity(service)
		client, err := rt.Client(mtls.Peer{URL: endpoint, Service: mtls.SSHProxy})
		if err != nil {
			t.Fatal(err)
		}
		return client
	}

	// A valid Gateway identity can redeem the ticket over the actual TLS listener.
	ticket := pending.Register(&infrastructure.PendingSession{SessionID: "session-mtls", TargetHost: targetAddr, TargetUser: "operator", ScopeToken: scopeToken, ExpiresAt: time.Now().Add(time.Minute)})
	gatewayClient := newClient(mtls.APIGateway)
	headers := make(http.Header)
	headers.Set("Authorization", "Bearer "+ticket)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	conn, response, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPClient: gatewayClient, Subprotocols: []string{sshTerminalSubprotocol}, HTTPHeader: headers})
	cancel()
	if err != nil {
		t.Fatalf("Gateway mTLS attach failed (response=%v): %v", response, err)
	}
	readyCtx, readyCancel := context.WithTimeout(context.Background(), 3*time.Second)
	typ, readyData, readErr := conn.Read(readyCtx)
	readyCancel()
	if readErr != nil || typ != websocket.MessageText || !strings.Contains(string(readyData), `"type":"ready"`) {
		t.Fatalf("proxy did not become ready after target SSH shell: type=%v data=%q err=%v", typ, readyData, readErr)
	}
	if err := conn.Write(context.Background(), websocket.MessageBinary, []byte("whoami\n")); err != nil {
		t.Fatal(err)
	}
	outputCtx, outputCancel := context.WithTimeout(context.Background(), 3*time.Second)
	foundOutput := false
	for !foundOutput {
		typ, data, err := conn.Read(outputCtx)
		if err != nil {
			break
		}
		if typ == websocket.MessageBinary && strings.Contains(string(data), "echo:whoami") {
			foundOutput = true
		}
	}
	outputCancel()
	if !foundOutput {
		t.Fatal("terminal input did not reach the SSH target and return its output")
	}
	_ = conn.Close(websocket.StatusNormalClosure, "test complete")
	if _, err := pending.Consume(ticket); !errors.Is(err, infrastructure.ErrInvalidTicket) {
		t.Fatalf("ticket was not consumed exactly once: %v", err)
	}

	// ADR-0228: the browser's terminal is under the command policy of the account too.
	audit := &tunnelTestAudit{}
	ssh.CommandAudit = audit
	policyTicket := pending.Register(&infrastructure.PendingSession{SessionID: "session-policy", TargetHost: targetAddr, TargetUser: "operator", ScopeToken: scopeToken, ExpiresAt: time.Now().Add(time.Minute),
		ActorID: "operator-17", AccountID: "acc", CommandPolicy: cmdpolicy.Policy{Rules: []cmdpolicy.Rule{{Command: "reboot", Outcome: cmdpolicy.Deny}}, Otherwise: cmdpolicy.Allow}})
	policyHeaders := make(http.Header)
	policyHeaders.Set("Authorization", "Bearer "+policyTicket)
	ctx, cancel = context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, _, err = websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPClient: gatewayClient, Subprotocols: []string{sshTerminalSubprotocol}, HTTPHeader: policyHeaders})
	if err != nil {
		t.Fatal(err)
	}
	var said strings.Builder
	readUntil := func(text string) {
		t.Helper()
		for !strings.Contains(said.String(), text) {
			_, data, err := conn.Read(ctx)
			if err != nil {
				t.Fatalf("waiting for %q: %v, read %q", text, err, said.String())
			}
			said.Write(data)
		}
	}
	readUntil(`"type":"ready"`)
	if err := conn.Write(ctx, websocket.MessageBinary, []byte("reboot\n")); err != nil {
		t.Fatal(err)
	}
	readUntil("refused, nothing was run")
	time.Sleep(300 * time.Millisecond) // the pause that ends what follows a refusal
	if err := conn.Write(ctx, websocket.MessageBinary, []byte("whoami\n")); err != nil {
		t.Fatal(err)
	}
	readUntil("whoami")
	_ = conn.CloseNow()
	if got := audit.snapshot(); strings.Contains(said.String(), "echo:reboot") || len(got) != 1 || got[0].action != "session.command_refused" || got[0].actorID != "operator-17" || got[0].resourceID != "session-policy" {
		t.Fatalf("said %q, audited %+v", said.String(), got)
	}

	// A different, valid service identity is authenticated but not authorized by CallerRules.
	deniedTicket := pending.Register(&infrastructure.PendingSession{SessionID: "session-denied", TargetHost: "127.0.0.1:1", TargetUser: "operator", ScopeToken: "scope", ExpiresAt: time.Now().Add(time.Minute)})
	deniedHeaders := make(http.Header)
	deniedHeaders.Set("Authorization", "Bearer "+deniedTicket)
	ctx, cancel = context.WithTimeout(context.Background(), 3*time.Second)
	_, deniedResponse, deniedErr := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPClient: newClient(mtls.SessionBroker), Subprotocols: []string{sshTerminalSubprotocol}, HTTPHeader: deniedHeaders})
	cancel()
	if deniedErr == nil {
		t.Fatal("Session Broker unexpectedly opened the Gateway-only terminal endpoint")
	}
	if deniedResponse == nil || deniedResponse.StatusCode != http.StatusForbidden {
		t.Fatalf("unauthorized mTLS caller response=%v err=%v", deniedResponse, deniedErr)
	}
	if _, err := pending.Consume(deniedTicket); err != nil {
		t.Fatalf("unauthorized caller consumed the pending ticket: %v", err)
	}

	// A replay from the authorized Gateway is rejected by the same live endpoint.
	ctx, cancel = context.WithTimeout(context.Background(), 3*time.Second)
	_, replayResponse, replayErr := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPClient: gatewayClient, Subprotocols: []string{sshTerminalSubprotocol}, HTTPHeader: headers})
	cancel()
	if replayErr == nil {
		t.Fatal("a consumed proxy ticket was accepted a second time")
	}
	if replayResponse == nil || replayResponse.StatusCode != http.StatusUnauthorized {
		t.Fatalf("replay response=%v err=%v", replayResponse, replayErr)
	}
}

func TestSSHTerminalStreamDoesNotSendPTYOutputBeforeReadyControlFrame(t *testing.T) {
	streamCh := make(chan *sshTerminalStream, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
		if err != nil {
			return
		}
		streamCh <- newSSHTerminalStream(r.Context(), conn)
		<-r.Context().Done()
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	client, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close(websocket.StatusNormalClosure, "test complete")
	stream := <-streamCh
	written := make(chan error, 1)
	go func() { _, err := stream.Write([]byte("initial prompt")); written <- err }()
	select {
	case err := <-written:
		t.Fatalf("PTY output escaped before ready acknowledgement: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	stream.MarkReady()
	select {
	case err := <-written:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("PTY output remained blocked after ready acknowledgement")
	}
	typ, data, err := client.Read(ctx)
	if err != nil || typ != websocket.MessageBinary || string(data) != "initial prompt" {
		t.Fatalf("type=%v data=%q err=%v", typ, data, err)
	}
}
