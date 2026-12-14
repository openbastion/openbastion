package integration_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/openbastion/openbastion/pkg/sftpstream"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// A real SSH target with a real SFTP v3 subsystem rooted in a private temp directory.
func startBrowserSFTPTransferTarget(t *testing.T, user, password, root string) string {
	t.Helper()
	cfg := &ssh.ServerConfig{PasswordCallback: func(m ssh.ConnMetadata, p []byte) (*ssh.Permissions, error) {
		if m.User() == user && string(p) == password {
			return nil, nil
		}
		return nil, fmt.Errorf("denied")
	}}
	cfg.AddHostKey(targetHostSigner)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				conn, chans, reqs, err := ssh.NewServerConn(c, cfg)
				if err != nil {
					return
				}
				defer conn.Close()
				go ssh.DiscardRequests(reqs)
				for nc := range chans {
					ch, requests, err := nc.Accept()
					if err != nil {
						return
					}
					go func() {
						defer ch.Close()
						for req := range requests {
							if req.Type != "subsystem" {
								_ = req.Reply(false, nil)
								continue
							}
							_ = req.Reply(true, nil)
							srv, err := sftp.NewServer(ch, sftp.WithServerWorkingDirectory(root))
							if err == nil {
								_ = srv.Serve()
								_ = srv.Close()
							}
							return
						}
					}()
				}
			}()
		}
	}()
	return ln.Addr().String()
}

type browserSFTPWebSocketPipe struct {
	ctx     context.Context
	ws      *websocket.Conn
	pending []byte
}

func (p *browserSFTPWebSocketPipe) Read(dst []byte) (int, error) {
	for len(p.pending) == 0 {
		typ, data, err := p.ws.Read(p.ctx)
		if err != nil {
			return 0, err
		}
		if typ != websocket.MessageBinary || sftpstream.ValidateBinaryFrame(data) != nil {
			return 0, sftpstream.ErrUnsupportedFrame
		}
		p.pending = data
	}
	n := copy(dst, p.pending)
	p.pending = p.pending[n:]
	return n, nil
}

func (p *browserSFTPWebSocketPipe) Write(src []byte) (int, error) {
	written := 0
	for len(src) > 0 {
		n := len(src)
		if n > sftpstream.MaxFrameBytes {
			n = sftpstream.MaxFrameBytes
		}
		if err := p.ws.Write(p.ctx, websocket.MessageBinary, src[:n]); err != nil {
			return written, err
		}
		written += n
		src = src[n:]
	}
	return written, nil
}

func (p *browserSFTPWebSocketPipe) Close() error {
	return p.ws.Close(websocket.StatusNormalClosure, "integration client closed")
}

func TestSSHWebSFTP_RealProxyProcessToRealTarget_EnforcesAccountDirectionAndAuditsHash(t *testing.T) {
	root := repoRoot(t)
	proxyBin := buildBinary(t, root, "./services/proxy/ssh-proxy/cmd/ssh-proxy", "ssh-proxy-web-sftp")
	authzBin := buildBinary(t, root, "./services/access/authorization/cmd/authorization", "authorization-web-sftp")
	auditBin := buildBinary(t, root, "./services/recording-audit/audit-service/cmd/audit-service", "audit-service-web-sftp")
	recorderBin := buildBinary(t, root, "./services/recording-audit/command-recorder/cmd/command-recorder", "command-recorder-web-sftp")
	const password, scope = "web-sftp-target-secret", "web-sftp-scope"
	remote := t.TempDir()
	if err := os.WriteFile(filepath.Join(remote, "download.txt"), []byte("must not be downloadable"), 0o600); err != nil {
		t.Fatal(err)
	}
	targetAddr := startBrowserSFTPTransferTarget(t, "root", password, remote)

	vault := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/vault/v1/fetch-credential" {
			http.NotFound(w, r)
			return
		}
		var request struct {
			ScopeToken     string `json:"scope_token"`
			CallingProxyID string `json:"calling_proxy_id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil || request.ScopeToken != scope || request.CallingProxyID != "ssh-proxy" {
			http.Error(w, "invalid test Vault request", http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"credential_type": "password", "credential_material": []byte(password), "target_host": targetAddr, "host_key": targetHostKey, "target_user": "root"})
	}))
	defer vault.Close()

	auditService := startService(t, root, auditBin, "19899")
	var auditMu sync.Mutex
	var auditBodies []string
	audit := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/audit/v1/emit-event" {
			http.NotFound(w, r)
			return
		}
		body, _ := io.ReadAll(io.LimitReader(r.Body, 64<<10))
		auditMu.Lock()
		auditBodies = append(auditBodies, string(body))
		auditMu.Unlock()
		forward, err := http.NewRequestWithContext(r.Context(), http.MethodPost, auditService.baseURL+r.URL.RequestURI(), bytes.NewReader(body))
		if err != nil {
			http.Error(w, "cannot forward audit event", http.StatusBadGateway)
			return
		}
		forward.Header.Set("Content-Type", "application/json")
		response, err := http.DefaultClient.Do(forward)
		if err != nil {
			http.Error(w, "Audit Service unavailable", http.StatusBadGateway)
			return
		}
		defer response.Body.Close()
		for key, values := range response.Header {
			for _, value := range values {
				w.Header().Add(key, value)
			}
		}
		w.WriteHeader(response.StatusCode)
		_, _ = io.Copy(w, response.Body)
	}))
	defer audit.Close()
	authz := startService(t, root, authzBin, "19897")
	authzCreatePolicy(t, authz.baseURL, []string{"platform-admin"}, "sftp-auditor", "recording:session:*", "allow")
	recorder := startService(t, root, recorderBin, "19898", "AUTHORIZATION_URL="+authz.baseURL, "AUDIT_URL="+audit.URL)

	proxy := startServiceWithExtraPort(t, root, proxyBin, "19895", "19896",
		"VAULT_URL="+vault.URL,
		"AUDIT_URL="+audit.URL,
		"PROXY_SERVICE_ID=ssh-proxy",
		"RECORDER_URL="+recorder.baseURL,
		"RECORDING_POLICY=required",
		"SSH_WEB_SFTP_ENABLED=true",
	)
	establish := postJSONBody(t, proxy.baseURL+"/internal/v1/establish-session", map[string]any{
		"session_id": "ssh-web-sftp-it", "target_host": targetAddr, "protocol": "ssh", "target_user": "root",
		"vault_scope_token": scope, "ttl_seconds": 60,
		"browser_sftp_upload_enabled": true, "browser_sftp_download_enabled": false,
	})
	if establish.StatusCode != http.StatusOK {
		t.Fatalf("establish-session status=%d body=%s", establish.StatusCode, establish.Body)
	}
	var ticketResponse struct {
		ProxyEndpoint string `json:"proxy_endpoint"`
		Ticket        string `json:"connection_ticket"`
	}
	if err := json.Unmarshal([]byte(establish.Body), &ticketResponse); err != nil || ticketResponse.Ticket == "" {
		t.Fatalf("invalid establish response: %s (%v)", establish.Body, err)
	}
	if ticketResponse.ProxyEndpoint != "127.0.0.1:19896" {
		t.Fatalf("native SSH endpoint=%q", ticketResponse.ProxyEndpoint)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	headers := make(http.Header)
	headers.Set("Authorization", "Bearer "+ticketResponse.Ticket)
	wsURL := "ws://127.0.0.1:19895/internal/v1/sftp"
	ws, response, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: headers, Subprotocols: []string{sftpstream.ProxySubprotocol}})
	if err != nil {
		t.Fatalf("private SFTP attach failed (response=%v): %v", response, err)
	}
	defer ws.Close(websocket.StatusNormalClosure, "integration complete")
	typ, ready, err := ws.Read(ctx)
	if err != nil || typ != websocket.MessageText || !strings.Contains(string(ready), `"channel":"sftp"`) {
		t.Fatalf("SFTP not ready: type=%v frame=%q err=%v", typ, ready, err)
	}

	pipe := &browserSFTPWebSocketPipe{ctx: ctx, ws: ws}
	client, err := sftp.NewClientPipe(pipe, pipe)
	if err != nil {
		t.Fatalf("SFTP v3 negotiation: %v", err)
	}
	defer client.Close()
	content := []byte("browser upload is audited\n" + strings.Repeat("payload-", 2048))
	file, err := client.OpenFile("upload.txt", os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	if err != nil {
		t.Fatalf("upload open: %v\nSSH Proxy logs:\n%s", err, proxy.out.String())
	}
	if _, err := io.Copy(file, bytes.NewReader(content)); err != nil {
		t.Fatalf("upload write: %v", err)
	}
	if err := file.Close(); err != nil {
		t.Fatalf("upload close: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(remote, "upload.txt"))
	if err != nil || !bytes.Equal(got, content) {
		t.Fatalf("target file mismatch: size=%d err=%v", len(got), err)
	}

	// The same account grant denies downloads at the SSH Proxy, not merely in the UI.
	if _, err := client.Open("download.txt"); err == nil {
		t.Fatal("SSH Proxy allowed a download when the account policy denies it")
	}

	deadline := time.Now().Add(5 * time.Second)
	var commands []string
	for time.Now().Before(deadline) {
		req, _ := http.NewRequest(http.MethodGet, recorder.baseURL+"/recorder/v1/sessions/ssh-web-sftp-it/commands?callerId=auditor&actorRoles=sftp-auditor&pageSize=100", nil)
		resp, requestErr := http.DefaultClient.Do(req)
		if requestErr == nil {
			var page recordingPage
			decodeErr := json.NewDecoder(resp.Body).Decode(&page)
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK && decodeErr == nil {
				commands = page.commands()
			}
		}
		if strings.Contains(strings.Join(commands, "\n"), "sftp browser transfer result") {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	events := strings.Join(commands, "\n")
	sum := sha256.Sum256(content)
	wantHash := hex.EncodeToString(sum[:])
	if !strings.Contains(events, "sftp browser transfer intent") || !strings.Contains(events, "direction=upload") || !strings.Contains(events, "sftp browser transfer result") || !strings.Contains(events, "status=complete") || !strings.Contains(events, "sha256 "+wantHash) {
		t.Fatalf("transfer recording missing intent/result/sha256=%s: %s", wantHash, events)
	}
	if strings.Contains(events, string(content)) {
		t.Fatal("command recording contains file contents")
	}
	auditMu.Lock()
	auditEvents := strings.Join(auditBodies, "\n")
	auditMu.Unlock()
	if !strings.Contains(auditEvents, `"action":"session.sftp_transfer_started"`) ||
		!strings.Contains(auditEvents, `"action":"session.sftp_transfer_completed"`) ||
		!strings.Contains(auditEvents, `"action":"session.sftp_transfer_failed"`) ||
		!strings.Contains(auditEvents, `"sha256":"`+wantHash+`"`) ||
		!strings.Contains(auditEvents, `"path":"upload.txt"`) ||
		!strings.Contains(auditEvents, `"direction":"download"`) ||
		!strings.Contains(auditEvents, `"reason":"account_policy_denied"`) {
		t.Fatalf("Audit Service is missing the transfer intent/result, direction or SHA-256: %s", auditEvents)
	}
	startedAt := strings.Index(auditEvents, `"action":"session.sftp_transfer_started"`)
	completedAt := strings.Index(auditEvents, `"action":"session.sftp_transfer_completed"`)
	failedAt := strings.Index(auditEvents, `"action":"session.sftp_transfer_failed"`)
	if startedAt < 0 || completedAt <= startedAt || failedAt <= completedAt {
		t.Fatalf("transfer audit lifecycle is out of order: %s", auditEvents)
	}
	if strings.Contains(auditEvents, string(content)) {
		t.Fatal("Audit Service event contains file contents")
	}
}
