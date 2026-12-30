// ADR-0071 on real processes: a VNC session from the public API to the target and back. Eight
// services under mutual TLS, the real Video Recorder on PostgreSQL, and a target — the fake RFB
// server below, which can say what reached it, and a real one when OPENBASTION_VNC_TARGET names it
// (test/integration/testdata/vnc/target.sh).
//
// The claims: the browser gets a path and an HttpOnly cookie, never a ticket; the cookie attaches
// once; the operator sees, byte for byte, what the recorder acknowledged and an auditor replays;
// the secret goes only to the target that presents the pinned certificate; the keyboard reaches
// the target; ending the session cuts the target and the screen; a recorder that is down refuses
// the session before the target is contacted.
//
// Skipped without TEST_DATABASE_URL: the Video Recorder refuses to run without durable metadata.
package integration_test

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"image/png"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/pkg/mtls/pki"
	"github.com/openbastion/openbastion/pkg/screenstream"
	recordingv1 "github.com/openbastion/openbastion/proto/recording/v1"
	"github.com/redis/go-redis/v9"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
)

// pauseBrokerProcesses simulates a complete Broker/renewal partition while leaving the
// Proxy, Gateway-to-Proxy WebSockets and target session alive. The returned function resumes
// every process and is safe to defer in failure paths.
func pauseBrokerProcesses(t *testing.T, brokers []*mtlsProc) func() {
	t.Helper()
	paused := make([]*mtlsProc, 0, len(brokers))
	for _, broker := range brokers {
		if broker == nil || broker.cmd == nil || broker.cmd.Process == nil {
			continue
		}
		if err := exec.Command("kill", "-STOP", strconv.Itoa(broker.cmd.Process.Pid)).Run(); err != nil {
			for _, previous := range paused {
				_ = exec.Command("kill", "-CONT", strconv.Itoa(previous.cmd.Process.Pid)).Run()
			}
			t.Fatalf("pause Session Broker process: %v", err)
		}
		paused = append(paused, broker)
	}
	if len(paused) == 0 {
		t.Fatal("no Session Broker process available to pause")
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			for _, broker := range paused {
				if err := exec.Command("kill", "-CONT", strconv.Itoa(broker.cmd.Process.Pid)).Run(); err != nil {
					t.Errorf("resume Session Broker process: %v", err)
				}
			}
		})
	}
}

// stopShadowRedisContainer injects a real Redis process loss into the PostgreSQL/TigerVNC
// Shadow journey. The returned function restarts the same container and waits for its TCP
// listener; the Gateway's next mTLS/ACL operation remains the authoritative recovery check.
func stopShadowRedisContainer(t *testing.T) func() {
	t.Helper()
	container := os.Getenv("OPENBASTION_SHADOW_REDIS_CONTAINER")
	if container == "" {
		t.Fatal("real TigerVNC Shadow HA journey requires OPENBASTION_SHADOW_REDIS_CONTAINER")
	}
	if output, err := exec.Command("docker", "kill", container).CombinedOutput(); err != nil {
		t.Fatalf("stop Shadow Redis process %s: %v: %s", container, err, output)
	}
	var once sync.Once
	resume := func() {
		once.Do(func() {
			output, err := exec.Command("docker", "start", container).CombinedOutput()
			if err != nil {
				t.Errorf("restart Shadow Redis process %s: %v: %s", container, err, output)
				return
			}
			address := os.Getenv("SHADOW_ATTACH_REDIS_ADDR")
			waitUntil(t, 10*time.Second, "Shadow Redis TCP listener to recover", func() bool {
				conn, dialErr := net.DialTimeout("tcp", address, 150*time.Millisecond)
				if dialErr != nil {
					return false
				}
				_ = conn.Close()
				return true
			})
		})
	}
	t.Cleanup(resume)
	return resume
}

// sensitiveTestEnv reads a test credential from its ordinary environment variable or
// from a private file named by the corresponding _PATH variable. CI uses the file form
// so secret values never appear in workflow-generated environment files.
func sensitiveTestEnv(t *testing.T, name, pathEnv string) string {
	t.Helper()
	value := os.Getenv(name)
	path := os.Getenv(pathEnv)
	if value != "" && path != "" {
		t.Fatalf("%s and %s_PATH must not both be set", name, pathEnv)
	}
	if path == "" {
		return value
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat %s: %v", pathEnv, err)
	}
	if !info.Mode().IsRegular() || (runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0) {
		t.Fatalf("%s must reference a regular file accessible only to its owner", pathEnv)
	}
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", pathEnv, err)
	}
	return strings.TrimSpace(string(contents))
}

func TestSensitiveTestEnvReadsPrivateFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "credential")
	if err := os.WriteFile(path, []byte("test-secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OPENBASTION_TEST_CREDENTIAL", "")
	t.Setenv("OPENBASTION_TEST_CREDENTIAL_PATH", path)
	if got := sensitiveTestEnv(t, "OPENBASTION_TEST_CREDENTIAL", "OPENBASTION_TEST_CREDENTIAL_PATH"); got != "test-secret" {
		t.Fatalf("sensitiveTestEnv() = %q, want private file contents", got)
	}
}

// waitForShadowRedisReady verifies the restarted production Redis endpoint with the
// same TLS 1.3 client identity and dedicated ACL used by both Gateway replicas.
func waitForShadowRedisReady(t *testing.T) {
	t.Helper()
	address := os.Getenv("SHADOW_ATTACH_REDIS_ADDR")
	caPEM, err := os.ReadFile(os.Getenv("SHADOW_ATTACH_REDIS_TLS_CA_FILE"))
	if err != nil {
		t.Fatalf("read Shadow Redis CA: %v", err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(caPEM) {
		t.Fatal("load Shadow Redis CA")
	}
	certificate, err := tls.LoadX509KeyPair(os.Getenv("SHADOW_ATTACH_REDIS_TLS_CERT_FILE"), os.Getenv("SHADOW_ATTACH_REDIS_TLS_KEY_FILE"))
	if err != nil {
		t.Fatalf("load Shadow Redis client identity: %v", err)
	}
	client := redis.NewClient(&redis.Options{
		Addr: address, Username: os.Getenv("SHADOW_ATTACH_REDIS_USERNAME"), Password: sensitiveTestEnv(t, "SHADOW_ATTACH_REDIS_PASSWORD", "SHADOW_ATTACH_REDIS_CLIENT_FILE"),
		TLSConfig: &tls.Config{MinVersion: tls.VersionTLS13, ServerName: os.Getenv("SHADOW_ATTACH_REDIS_TLS_SERVER_NAME"), RootCAs: roots, Certificates: []tls.Certificate{certificate}},
	})
	defer client.Close()
	waitUntil(t, 10*time.Second, "Shadow Redis TLS/mTLS and dedicated ACL to recover", func() bool {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		return client.Ping(ctx).Err() == nil
	})
}

// waitForProxyRecorderReady checks the long-lived Recorder connection held by a Proxy.
func waitForProxyRecorderReady(t *testing.T, p *testPKI, endpoint string) {
	t.Helper()
	client := p.clientAs(t, mtls.AdminCLI)
	waitUntil(t, 10*time.Second, "the proxy's own Video Recorder gRPC connection to recover at "+endpoint, func() bool {
		status, _, err := call(client, http.MethodGet, endpoint+"/readyz", nil)
		return err == nil && status == http.StatusOK
	})
}

func waitForVideoRecorderGRPCReady(t *testing.T, p *testPKI, endpoint string) {
	t.Helper()
	runtime, err := mtls.SetupWith(mtls.RDPVNCProxy, mtls.Settings{
		Mode: mtls.Required, CertFile: pki.CertFile(p.dir, mtls.RDPVNCProxy),
		KeyFile: pki.KeyFile(p.dir, mtls.RDPVNCProxy), CAFile: pki.CAFile(p.dir),
		TrustDomain: mtlsDomain, ReloadInterval: mtls.DefaultReloadInterval,
	})
	if err != nil {
		t.Fatalf("configure Video Recorder readiness probe identity: %v", err)
	}
	tlsConfig, err := runtime.GRPCClientTLS(mtls.Peer{URL: endpoint, Service: mtls.VideoRecorder})
	if err != nil {
		t.Fatalf("configure Video Recorder readiness probe TLS: %v", err)
	}
	conn, err := grpc.NewClient(strings.TrimPrefix(endpoint, "https://"), grpc.WithTransportCredentials(credentials.NewTLS(tlsConfig)))
	if err != nil {
		t.Fatalf("create Video Recorder readiness probe: %v", err)
	}
	defer conn.Close()
	client := recordingv1.NewVideoRecordingClient(conn)
	deadline := time.Now().Add(10 * time.Second)
	var lastErr error
	for time.Now().Before(deadline) {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		response, callErr := client.CheckReadiness(ctx, &recordingv1.CheckVideoRecorderReadinessRequest{})
		cancel()
		if callErr == nil && response != nil && response.GetReady() {
			return
		}
		lastErr = callErr
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("restarted Video Recorder gRPC readiness did not recover: %v", lastErr)
}

func TestScreenFlow_VNCFromThePublicAPIToTheTargetAndBack_AcrossRealProcesses(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set: the Video Recorder needs PostgreSQL")
	}
	root := repoRoot(t)
	p := newTestPKI(t)

	const (
		vaultURL       = "https://127.0.0.1:18841"
		auditURL       = "https://127.0.0.1:18842"
		authzURL       = "https://127.0.0.1:18843"
		brokerURL      = "https://127.0.0.1:18844"
		screenProxyURL = "https://127.0.0.1:18845"
		authnURL       = "https://127.0.0.1:18847"
		commandURL     = "https://127.0.0.1:18849"
		videoGRPCURL   = "https://127.0.0.1:18851"
		gatewayURL     = "http://127.0.0.1:18848"
	)

	const vaultSecret = "VNC-秘密-42"
	good := newFakeRFBTarget(t, "vnc-target.test", vaultSecret)
	imposter := newFakeRFBTarget(t, "vnc-target.test", vaultSecret)
	lasting := newFakeRFBTarget(t, "vnc-target.test", vaultSecret) // for the session that expires

	refusals := []struct {
		name, account, want string
		target              *fakeRFBTarget
		secret              string // what the account holds, vaultSecret if empty
		secretReachesTarget bool
	}{
		{
			name: "a target without VeNCrypt gets nothing", account: "refused_no_vencrypt", want: "tls_required",
			target: newFakeRFBTarget(t, "vnc-target.test", vaultSecret, fakeRFBBehavior{securityTypes: []byte{1, 2}}), // None, VNC Authentication
		},
		{
			name: "a target with VeNCrypt but without X.509 gets nothing", account: "refused_no_x509", want: "tls_required",
			target: newFakeRFBTarget(t, "vnc-target.test", vaultSecret, fakeRFBBehavior{subtype: 257}), // TLSNone
		},
		{
			name: "a target in RFB 3.3 gets nothing", account: "refused_rfb33", want: "protocol_version_unsupported",
			target: newFakeRFBTarget(t, "vnc-target.test", vaultSecret, fakeRFBBehavior{version: "RFB 003.003\n"}),
		},
		{
			name: "a secret of more than 8 bytes is not truncated for X509Vnc", account: "refused_truncation", want: "codec_unsupported",
			target: newFakeRFBTarget(t, "vnc-target.test", vaultSecret, fakeRFBBehavior{subtype: 261}),
		},
		{
			name: "a target refusing the password shows no frame", account: "refused_password", want: "target_auth_failed", // §12, since 13 November 2026
			target: newFakeRFBTarget(t, "vnc-target.test", vaultSecret), secret: "not-what-the-target-expects", secretReachesTarget: true,
		},
		{
			name: "a rectangle out of bounds ends the session", account: "refused_rectangle", want: "codec_unsupported", secretReachesTarget: true,
			target: newFakeRFBTarget(t, "vnc-target.test", vaultSecret, fakeRFBBehavior{firstUpdate: rfbUpdate(0, 0, 9, 1, 0)}), // the desktop is 8 wide
		},
		{
			name: "an encoding that was not asked for ends the session", account: "refused_encoding", want: "codec_unsupported", secretReachesTarget: true,
			target: newFakeRFBTarget(t, "vnc-target.test", vaultSecret, fakeRFBBehavior{firstUpdate: rfbUpdate(0, 0, 8, 6, 7)}), // Tight
		},
	}

	// The proxy trusts every certificate, as an installation trusts its whole authority: the pin
	// is what tells them apart, not the chain.
	rootsFile := filepath.Join(t.TempDir(), "roots.pem")
	roots := append(append(append([]byte{}, good.certPEM...), imposter.certPEM...), lasting.certPEM...)
	for _, tc := range refusals {
		roots = append(roots, tc.target.certPEM...)
	}
	real := realVNCTargetFromEnv(t)
	if real != nil {
		roots = append(roots, real.certPEM...)
	}
	if err := os.WriteFile(rootsFile, roots, 0o600); err != nil {
		t.Fatal(err)
	}

	store := newFakeObjectStore(t)
	audit := startScreenAuditSpy(t, p, auditURL)

	bin := func(path, name string) string { return buildBinary(t, root, path, name+"-screen") }
	outputs := map[string]*syncBuffer{}
	start := func(path, name, port, identity string, env ...string) *mtlsProc {
		t.Helper()
		proc := startMTLSService(t, root, bin(path, name), port, p, identity, env...)
		outputs[name] = proc.out
		return proc
	}
	start("./services/vault/password-vault/cmd/password-vault", "vault", "18841", mtls.PasswordVault, "SKIP_DEMO_SEED=1", "AUTHORIZATION_URL="+authzURL, "AUDIT_URL="+auditURL)
	start("./services/recording-audit/audit-service/cmd/audit-service", "audit", "18842", mtls.AuditService)
	brokerAuditURL := "https://127.0.0.1:18856"
	brokerAudit := start("./services/recording-audit/audit-service/cmd/audit-service", "broker-audit", "18856", mtls.AuditService)
	start("./services/access/authorization/cmd/authorization", "authz", "18843", mtls.Authorization, "AUDIT_URL="+auditURL, "AUTHENTICATION_URL="+startNoSecondFactor(t, p))
	mfaKey := testKMSKeyHex(t)
	start("./services/access/authentication/cmd/authentication", "authn", "18847", mtls.Authentication, "SKIP_DEMO_SEED=1", "AUDIT_URL="+auditURL, "MFA_REQUIRED_ROLES=screen-stepup", "MFA_SECRET_KEY_HEX="+mfaKey)
	start("./services/recording-audit/command-recorder/cmd/command-recorder", "command", "18849", mtls.CommandRecorder, "AUTHORIZATION_URL="+authzURL, "AUDIT_URL="+auditURL)
	videoEnv := []string{
		"GRPC_PORT=18851", "DATABASE_URL=" + dsn, "VIDEO_RECORDER_KMS_KEY_HEX=" + strings.Repeat("ab", 32),
		"S3_ENDPOINT=" + store.URL, "S3_BUCKET=screens", "S3_ACCESS_KEY=test", "S3_SECRET_KEY=test-secret", "S3_ALLOW_HTTP=true", "S3_CREATE_BUCKET=true",
		"AUTHORIZATION_URL=" + authzURL, "AUDIT_URL=" + auditURL,
	}
	video := start("./services/recording-audit/video-recorder/cmd/video-recorder", "video", "18850", mtls.VideoRecorder, videoEnv...)
	proxySettings := func(publicEndpoint, callbackBrokerURL string) []string {
		return []string{"VAULT_URL=" + vaultURL, "AUDIT_URL=" + audit.URL, "VIDEO_RECORDER_GRPC_URL=" + videoGRPCURL,
			"TARGET_TLS_ROOTS_FILE=" + rootsFile, "SESSION_BROKER_URL=" + callbackBrokerURL,
			"RDP_VNC_PROXY_PUBLIC_ENDPOINT=" + publicEndpoint, "PROXY_DRAIN_SECONDS=600"}
	}
	proxy := start("./services/proxy/rdp-vnc-proxy/cmd/rdp-vnc-proxy", "screen-proxy", "18845", mtls.RDPVNCProxy, proxySettings("127.0.0.1:18845", brokerURL)...)
	proxies := []*mtlsProc{proxy}
	screenProxyURLs := screenProxyURL
	haBrokerURL, haGatewayURL := "", ""
	if real != nil {
		// The real TigerVNC Shadow journey runs through a second independent Broker,
		// Gateway and Proxy. Both Brokers share PostgreSQL and the same deterministic
		// Proxy pool; the second Proxy reports lifecycle callbacks to Broker B.
		haBrokerURL = "https://127.0.0.1:18854"
		haGatewayURL = "http://127.0.0.1:18855"
		secondProxyURL := "https://127.0.0.1:18853"
		proxies = append(proxies, start("./services/proxy/rdp-vnc-proxy/cmd/rdp-vnc-proxy", "screen-proxy-ha", "18853", mtls.RDPVNCProxy, proxySettings("127.0.0.1:18853", haBrokerURL)...))
		screenProxyURLs += "," + secondProxyURL
	}
	start("./services/proxy/ssh-proxy/cmd/ssh-proxy", "ssh-proxy", "18846", mtls.SSHProxy, "SSH_PORT=18852", "VAULT_URL="+vaultURL, "AUDIT_URL="+auditURL, "RECORDER_URL="+commandURL, "RECORDING_POLICY=required")
	metadataKeyPath := testMetadataKeyFile()
	brokerSettings := []string{"DATABASE_URL=" + dsn, "SESSION_METADATA_HMAC_KEY_FILE=" + metadataKeyPath, "SESSION_METADATA_HMAC_KEY_ID=k1",
		"AUTHORIZATION_URL=" + authzURL, "VAULT_URL=" + vaultURL, "AUDIT_URL=" + brokerAuditURL, "AUTHENTICATION_URL=" + authnURL,
		"SSH_PROXY_URL=https://127.0.0.1:18846", "RDP_VNC_PROXY_URLS=" + screenProxyURLs}
	broker := start("./services/access/session-broker/cmd/session-broker", "broker", "18844", mtls.SessionBroker, brokerSettings...)
	brokerProcesses := []*mtlsProc{broker}
	if real != nil {
		haBroker := start("./services/access/session-broker/cmd/session-broker", "broker-ha", "18854", mtls.SessionBroker, brokerSettings...)
		brokerProcesses = append(brokerProcesses, haBroker)
	}
	shadowAttachStore := "memory"
	shadowRedisEnv := []string{}
	if real != nil {
		shadowAttachStore = "redis"
		for _, name := range []string{
			"SHADOW_ATTACH_REDIS_ADDR", "SHADOW_ATTACH_REDIS_USERNAME", "SHADOW_ATTACH_REDIS_PASSWORD",
			"SHADOW_ATTACH_REDIS_NAMESPACE", "SHADOW_ATTACH_REDIS_TLS_SERVER_NAME", "SHADOW_ATTACH_REDIS_TLS_CA_FILE",
			"SHADOW_ATTACH_REDIS_TLS_CERT_FILE", "SHADOW_ATTACH_REDIS_TLS_KEY_FILE", "SHADOW_ATTACH_REDIS_ENCRYPTION_KEY",
		} {
			value := os.Getenv(name)
			if name == "SHADOW_ATTACH_REDIS_PASSWORD" || name == "SHADOW_ATTACH_REDIS_ENCRYPTION_KEY" {
				value = sensitiveTestEnv(t, name, map[string]string{
					"SHADOW_ATTACH_REDIS_PASSWORD":       "SHADOW_ATTACH_REDIS_CLIENT_FILE",
					"SHADOW_ATTACH_REDIS_ENCRYPTION_KEY": "SHADOW_ATTACH_REDIS_DATA_FILE",
				}[name])
			}
			if value == "" {
				t.Fatalf("real TigerVNC Shadow HA journey requires %s", name)
			}
			shadowRedisEnv = append(shadowRedisEnv, name+"="+value)
		}
	}
	gatewaySettings := func(upstream string) []string {
		settings := p.env(mtls.APIGateway,
			"AUTHENTICATION_URL="+authnURL, "SESSION_BROKER_URL="+upstream, "VAULT_URL="+vaultURL,
			"AUTHORIZATION_URL="+authzURL, "COMMAND_RECORDER_URL="+commandURL, "VIDEO_RECORDER_GRPC_URL="+videoGRPCURL,
			"OPENBASTION_ENV=test", "WEB_SHADOW_ATTACH_STORE="+shadowAttachStore,
			"SESSION_REQUEST_BURST=100", "SESSION_ACTION_BURST=100", "VAULT_ACCOUNT_ACTION_BURST=100", "CLIENT_REQUEST_BURST=1000", "CLIENT_LOGIN_BURST=100")
		return append(settings, shadowRedisEnv...)
	}
	gateway := startService(t, root, bin("./services/access/api-gateway/cmd/api-gateway", "gateway"), "18848", gatewaySettings(brokerURL)...)
	outputs["gateway"] = gateway.out
	if real != nil {
		haGateway := startService(t, root, bin("./services/access/api-gateway/cmd/api-gateway", "gateway-ha"), "18855", gatewaySettings(haBrokerURL)...)
		outputs["gateway-ha"] = haGateway.out
	}
	t.Cleanup(func() {
		if !t.Failed() {
			return
		}
		if video != nil && video.out != nil {
			t.Logf("video-recorder (current process):\n%s", video.out.String())
		}
		// The recorder-loss journey replaces the process after the injected outage.
		// Preserve and emit the original process output as well: it is the only place
		// where a server-side stream rejection or panic before restart can be seen.
		if output := outputs["video-before-restart"]; output != nil {
			t.Logf("video-recorder (before intentional process loss):\n%s", output.String())
		}
		if proxy != nil && proxy.out != nil {
			t.Logf("rdp-vnc-proxy:\n%s", proxy.out.String())
		}
		for _, name := range []string{"broker", "broker-ha", "authn", "gateway", "gateway-ha", "screen-proxy-ha"} {
			if output := outputs[name]; output != nil {
				t.Logf("%s (credential values redacted):\n%s", name, strings.ReplaceAll(output.String(), vaultSecret, "[REDACTED]"))
			}
		}
	})

	admin := p.clientAs(t, mtls.AdminCLI)
	mtlsCreateUser(t, admin, authnURL, "screen-admin", "root-pw-123456", []string{"platform-admin", "vault-admin"})
	mtlsCreateUser(t, admin, authnURL, "screen-operator", "op-password-123", []string{"screen-ops"})
	mtlsCreateUser(t, admin, authnURL, "screen-refused", "ref-password-123", []string{"screen-ops"})
	mtlsCreateUser(t, admin, authnURL, "screen-auditor", "aud-password-123", []string{"session-auditor"})
	mtlsCreateUser(t, admin, authnURL, "screen-stepup", "stepup-password-123", []string{"screen-stepup"})
	adminToken, status := gatewayLogin(t, gatewayURL, "screen-admin", "root-pw-123456")
	if status != http.StatusOK {
		t.Fatalf("admin login: %d", status)
	}
	operatorToken, status := gatewayLogin(t, gatewayURL, "screen-operator", "op-password-123")
	if status != http.StatusOK {
		t.Fatalf("operator login: %d", status)
	}
	// A second operator: the upgrades are budgeted per user (ADR-0071 §10), and the refusals below
	// would spend the budget of the first one.
	refusedToken, status := gatewayLogin(t, gatewayURL, "screen-refused", "ref-password-123")
	if status != http.StatusOK {
		t.Fatalf("second operator login: %d", status)
	}
	auditorToken, status := gatewayLogin(t, gatewayURL, "screen-auditor", "aud-password-123")
	if status != http.StatusOK {
		t.Fatalf("auditor login: %d", status)
	}
	for _, pol := range []struct{ name, role, resource string }{
		{"screen-vault-admins", "vault-admin", "vault:account-admin:*"},
		{"screen-operators", "screen-ops", "vault:account:*"},
		{"screen-auditors", "session-auditor", "recording:session:*"},
		{"screen-stepup-account", "screen-stepup", "vault:account:screen_good"},
		{"screen-stepup-inject", "screen-stepup", "secret:inject:account:screen_good"},
		{"screen-stepup-real-account", "screen-stepup", "vault:account:screen_real"},
		{"screen-stepup-real-inject", "screen-stepup", "secret:inject:account:screen_real"},
		{"screen-stepup-paste", "screen-stepup", "secret:paste:account:screen_good"}, // ADR-0133
		{"screen-stepup-real-paste", "screen-stepup", "secret:paste:account:screen_real"},
	} {
		if status := gatewayCreatePolicy(t, gatewayURL, adminToken, pol.name, pol.role, pol.resource, "allow", "ignored"); status != http.StatusCreated {
			t.Fatalf("policy %s: %d", pol.name, status)
		}
	}

	api := screenAPI{t: t, url: gatewayURL}
	onboard := func(t *testing.T, id, address, user, secret string, pin *pinnedTarget) {
		t.Helper()
		api := api.in(t)
		status, raw := api.call(adminToken, http.MethodPost, "/vault/accounts", map[string]any{
			"id": id, "name": id, "username": user, "targetHost": address, "protocol": "vnc", "rotationPolicy": "manual", "initialSecret": []byte(secret),
		})
		if status != http.StatusCreated {
			t.Fatalf("onboarding %s: %d %s", id, status, raw)
		}
		if pin != nil {
			status, raw := api.call(adminToken, http.MethodPut, "/vault/accounts/"+id+"/tls-pin", map[string]any{"tlsCertificateSha256": pin.fingerprint, "targetDomain": pin.domain})
			if status != http.StatusOK {
				t.Fatalf("pinning %s: %d %s", id, status, raw)
			}
		}
	}
	sessionFor := func(t *testing.T, token, account string) string {
		t.Helper()
		api := api.in(t)
		status, raw := api.call(token, http.MethodPost, "/sessions", map[string]any{"targetAccountId": account, "protocol": "vnc", "justification": "ADR-0071", "durationMinutes": 10})
		if status != http.StatusCreated {
			t.Fatalf("session on %s: %d %s", account, status, raw)
		}
		return jsonField(t, raw, "id")
	}
	newSession := func(t *testing.T, account string) string {
		t.Helper()
		return sessionFor(t, operatorToken, account)
	}

	// refused opens the screen of a new session on the account and returns why it ended.
	refused := func(t *testing.T, account string) string {
		t.Helper()
		api := api.in(t)
		attach := api.connect(refusedToken, sessionFor(t, refusedToken, account))
		conn := dialScreen(t, gatewayURL, attach)
		defer conn.Close(websocket.StatusNormalClosure, "")
		for {
			msg := readScreen(t, conn)
			if msg.kind == 3 {
				return msg.endText
			}
			if msg.kind == 1 {
				t.Fatal("the operator received a frame of a target that had to be refused")
			}
		}
	}

	journey := func(t *testing.T, account string, target *fakeRFBTarget, openConnections func() int) {
		api := api.in(t)
		id := newSession(t, account)
		attach := api.connect(operatorToken, id)
		conn := dialScreen(t, gatewayURL, attach)
		defer conn.Close(websocket.StatusNormalClosure, "")

		hello := readScreen(t, conn)
		// The pointer is drawn by default (SCREEN_DRAW_POINTER, ADR-0091): the HELLO says so.
		// The pointer is drawn, and the session takes an operator's password encrypted for the
		// proxy (ADR-0133): the proxy's key, an uncompressed P-256 point, follows the session.
		if hello.kind != 2 || hello.helloProtocol != 2 || hello.helloSession != id || hello.helloFlags != 1|helloPaste ||
			len(hello.helloPasteKey) != 65 || hello.helloPasteKey[0] != 0x04 {
			t.Fatalf("first message: %+v", hello)
		}
		first := readFrame(t, conn)
		if _, err := png.Decode(bytes.NewReader(first.png)); err != nil {
			t.Fatalf("the frame is not a PNG: %v", err)
		}

		t.Run("the attach cookie does not work twice", func(t *testing.T) {
			second, err := tryDialScreen(gatewayURL, attach)
			if err != nil {
				return // refused at the upgrade: as good
			}
			defer second.Close(websocket.StatusNormalClosure, "")
			msg := readScreen(t, second)
			if msg.kind != 3 || msg.endText != "ticket_invalid" {
				t.Fatalf("a replayed cookie got %+v", msg)
			}
		})

		t.Run("the keyboard and the pointer reach the target", func(t *testing.T) {
			writeScreen(t, conn, inputKey(0x61, true))
			writeScreen(t, conn, inputKey(0x61, false))
			writeScreen(t, conn, inputPointer(1, 1, 1))
			writeScreen(t, conn, inputPointer(1, 1, 0))
			writeScreen(t, conn, inputReleaseAll())
			if target != nil {
				waitUntil(t, 5*time.Second, "the key to reach the target", func() bool { return target.sawKey(0x61) })
			}
		})

		t.Run("ending the session cuts the target and the screen", func(t *testing.T) {
			api := api.in(t)
			status, raw := api.call(operatorToken, http.MethodDelete, "/sessions/"+id, nil)
			if status/100 != 2 {
				t.Fatalf("terminate: %d %s", status, raw)
			}
			end := readUntilEnd(t, conn)
			if end.endText != "session_revoked" {
				t.Fatalf("END = %q, want session_revoked", end.endText)
			}
			waitUntil(t, 5*time.Second, "the target connection to be cut", func() bool { return openConnections() == 0 })
		})

		t.Run("what the operator saw is, to the byte, what an auditor replays", func(t *testing.T) {
			api := api.in(t)
			var segment struct {
				Complete bool `json:"complete"`
				Frames   []struct {
					FrameData string `json:"frameData"`
					Codec     string `json:"codec"`
				} `json:"frames"`
			}
			var last string
			defer func() {
				if t.Failed() {
					t.Logf("last answer of the replay: %s", last)
				}
			}()
			waitUntil(t, 10*time.Second, "the segment to be readable", func() bool {
				status, raw := api.call(auditorToken, http.MethodGet, "/sessions/"+id+"/recording/video/segments/1", nil)
				last = fmt.Sprintf("%d %s", status, raw)
				if status != http.StatusOK {
					return false
				}
				return json.Unmarshal([]byte(raw), &segment) == nil && len(segment.Frames) > 0
			})
			replayed, err := base64.StdEncoding.DecodeString(segment.Frames[0].FrameData)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(replayed, first.png) {
				t.Fatalf("replayed %d bytes differ from the %d shown", len(replayed), len(first.png))
			}
			if !segment.Complete {
				t.Fatal("the recording of an ended session is not sealed")
			}
			if store.holds(first.png) {
				t.Fatal("the object store holds the frame in clear")
			}
		})
	}

	onboard(t, "screen_good", good.address, "operator", vaultSecret, good.pin())
	var mfa *mfaStepUpCredentials
	t.Run("Vault secret injection across real VNC processes", func(t *testing.T) {
		mfa = testScreenVaultSecretInjection(t, gatewayURL, authnURL, admin, api, operatorToken, auditorToken, nil, good, "screen_good", "VNC-秘密-42", audit, store, outputs)
	})
	t.Run("an operator's password typed across real VNC processes", func(t *testing.T) {
		if mfa == nil {
			t.Skip("no second factor: the Vault secret's subtest failed")
		}
		testScreenOperatorPaste(t, gatewayURL, api, operatorToken, auditorToken, mfa, good, "screen_good", "Op-Paste-7é", audit, store, outputs)
	})

	// The expiry journey is created only after the other screen journeys. Its one-minute
	// deadline must not expire in the middle of an unrelated session's recording.
	onboard(t, "screen_lasting", lasting.address, "operator", vaultSecret, lasting.pin())

	t.Run("the journey, against the fake target", func(t *testing.T) {
		before := good.authenticated()
		journey(t, "screen_good", good, good.openConnections)
		if good.authenticated() != before+1 {
			t.Fatalf("the target authenticated %d times, want one", good.authenticated()-before)
		}
		if got := good.lastPassword(); got != vaultSecret {
			t.Fatalf("the target received %q", got)
		}
	})

	if real != nil {
		// TigerVNC's X server exposes the received keysyms through the target-side xev observer;
		// the relay separately proves that session revocation closes the real target connection.
		relay := newTCPRelay(t, real.address)
		onboard(t, "screen_real", relay.address, real.user, real.password, real.pin())
		t.Run("Vault secret injection reaches the real TigerVNC input surface", func(t *testing.T) {
			_ = testScreenVaultSecretInjection(t, gatewayURL, authnURL, admin, api, operatorToken, auditorToken, mfa, real, "screen_real", real.password, audit, store, outputs)
		})
		baseline := len(real.keySequence())
		si02Relay := newGatedTCPRelay(t, real.address, baseline, func() int { return len(real.keySequence()) })
		onboard(t, "screen_real_si02", si02Relay.address, real.user, real.password, real.pin())
		for _, pol := range []struct{ name, role, resource string }{
			{"screen-stepup-si02-account", "screen-stepup", "vault:account:screen_real_si02"},
			{"screen-stepup-si02-inject", "screen-stepup", "secret:inject:account:screen_real_si02"},
		} {
			if status := gatewayCreatePolicy(t, gatewayURL, adminToken, pol.name, pol.role, pol.resource, "allow", "ignored"); status != http.StatusCreated {
				t.Fatalf("policy %s: %d", pol.name, status)
			}
		}
		t.Run("SI-02 revocation cuts a real TigerVNC keystroke stream", func(t *testing.T) {
			mfa = testScreenVaultSecretInjectionRevokedDuringRealTyping(t, gatewayURL, api, mfa, real, "screen_real_si02", audit, si02Relay)
		})
		t.Run("an operator's password reaches the real TigerVNC input surface", func(t *testing.T) {
			testScreenOperatorPaste(t, gatewayURL, api, operatorToken, auditorToken, mfa, real, "screen_real", "Op-Paste-7e", audit, store, outputs)
		})
		t.Run("the journey, against a real target", func(t *testing.T) { journey(t, "screen_real", nil, relay.openConnections) })
		t.Run("ADR-0205 Shadow reuses the real TigerVNC connection and cannot send input", func(t *testing.T) {
			if status := gatewayCreatePolicy(t, gatewayURL, adminToken, "screen-shadow-observer", "screen-stepup", "session-observe:account:screen_real_shadow", "allow", "test"); status != http.StatusCreated {
				t.Fatalf("Shadow observe policy: %d", status)
			}
			onboard(t, "screen_real_shadow", relay.address, real.user, real.password, real.pin())
			status, raw := api.call(adminToken, http.MethodPut, "/vault/accounts/screen_real_shadow/shadow-policy", map[string]any{
				"enabled": true, "consentRequired": true, "defaultDurationMinutes": 30,
			})
			if status != http.StatusOK {
				t.Fatalf("enable real VNC Shadow policy: %d %s", status, raw)
			}
			// Use a dedicated, not-yet-enrolled observer identity. The earlier real-VNC
			// secret-injection journeys enroll screen-stepup; reusing it here would turn
			// the enrollment-only helper's expected 401 into mfa=required.
			if haGatewayURL == "" {
				t.Fatal("real TigerVNC Shadow HA Gateway was not started")
			}
			mtlsCreateUser(t, admin, authnURL, "screen-shadow-observer", "shadow-stepup-password-123", []string{"screen-stepup"})
			haAPI := screenAPI{t: t, url: haGatewayURL}
			observerToken, observerSecret, observerEnrollment := mfaStepUpToken(t, haGatewayURL, authnURL, admin, "screen-shadow-observer", "shadow-stepup-password-123")
			sessionID := newSession(t, "screen_real_shadow")
			ownerAttach := api.connect(operatorToken, sessionID)
			owner := dialScreen(t, gatewayURL, ownerAttach)
			defer owner.Close(websocket.StatusNormalClosure, "Shadow integration complete")
			if hello := readScreen(t, owner); hello.kind != 2 || hello.helloSession != sessionID {
				t.Fatalf("real VNC owner HELLO: %+v", hello)
			}
			if frame := readFrame(t, owner); len(frame.png) == 0 {
				t.Fatal("real VNC owner received no initial frame")
			}
			defer func() { _, _ = api.call(operatorToken, http.MethodDelete, "/sessions/"+sessionID, nil) }()

			resp, raw := haAPI.do(observerToken, http.MethodPost, "/sessions/"+sessionID+"/shadow-step-up", nil)
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("real VNC Shadow step-up: %d %s", resp.StatusCode, raw)
			}
			var stepUp struct {
				Challenge string `json:"challenge"`
			}
			if err := json.Unmarshal([]byte(raw), &stepUp); err != nil || stepUp.Challenge == "" {
				t.Fatalf("real VNC Shadow step-up response: %s (%v)", raw, err)
			}
			proof := map[string]any{
				"challenge": stepUp.Challenge, "factor": "totp",
				"totp_code": totpCode(t, observerSecret, time.Unix((observerEnrollment+1)*30+1, 0)),
			}
			// A real Audit Service outage on the Broker transition path must fail closed for
			// Shadow only: no observer attach is created and the requester's established
			// TigerVNC connection and input stream remain usable.
			if err := brokerAudit.cmd.Process.Kill(); err != nil {
				t.Fatalf("stop Broker Audit Service: %v", err)
			}
			// Kill is the fault being injected; Wait consequently returns an ExitError
			// for SIGKILL. Reap the child without treating that expected status as a test
			// failure, then restart the same service below.
			_ = brokerAudit.cmd.Wait()
			baselineDuringAuditOutage := len(real.keySequence())
			status, raw = haAPI.call(observerToken, http.MethodPost, "/sessions/"+sessionID+"/shadow-requests", map[string]any{
				"justification": "Audit outage fail-closed probe", "ticketReference": "INC-ADR-0205-AUDIT-OUTAGE",
				"durationMinutes": 5, "mfaProof": proof,
			})
			if status != http.StatusServiceUnavailable {
				t.Fatalf("Shadow request while Broker Audit Service is down: %d %s, want 503", status, raw)
			}
			if relay.openConnections() != 1 {
				t.Fatalf("Audit outage changed target connection count: got %d, want 1", relay.openConnections())
			}
			writeScreen(t, owner, inputKey(0x62, true))
			writeScreen(t, owner, inputKey(0x62, false))
			waitUntil(t, 5*time.Second, "requester input to remain active during Shadow audit outage", func() bool { return len(real.keySequence()) > baselineDuringAuditOutage })
			brokerAudit = start("./services/recording-audit/audit-service/cmd/audit-service", "broker-audit-restarted", "18856", mtls.AuditService)

			// The Broker validates the target session's signed Audit head before it
			// asks Authentication to consume the action challenge. The intentional
			// Audit outage therefore leaves this first challenge untouched. After Audit
			// recovers, obtain a fresh challenge and record the exact TOTP step used:
			// the later Redis attach failure happens after MFA succeeds and burns that step.
			initialProofTOTPStep := observerEnrollment + 1
			waitUntil(t, 65*time.Second, "a TOTP step newer than the initial proof after the Broker Audit outage", func() bool {
				return time.Now().Unix()/30 > initialProofTOTPStep
			})
			resp, raw = haAPI.do(observerToken, http.MethodPost, "/sessions/"+sessionID+"/shadow-step-up", nil)
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("Shadow step-up after Broker Audit recovery: %d %s", resp.StatusCode, raw)
			}
			if err := json.Unmarshal([]byte(raw), &stepUp); err != nil || stepUp.Challenge == "" {
				t.Fatalf("Shadow step-up after Broker Audit recovery response: %s (%v)", raw, err)
			}
			auditRecoveryTOTPStep := time.Now().Unix() / 30
			proof = map[string]any{
				"challenge": stepUp.Challenge, "factor": "totp",
				"totp_code": totpCode(t, observerSecret, time.Unix(auditRecoveryTOTPStep*30+1, 0)),
			}
			status, raw = haAPI.call(observerToken, http.MethodPost, "/sessions/"+sessionID+"/shadow-requests", map[string]any{
				"justification": "Observe real TigerVNC incident without taking control", "ticketReference": "INC-ADR-0205-VNC",
				"durationMinutes": 5, "mfaProof": proof,
			})
			if status != http.StatusCreated {
				t.Fatalf("create real VNC Shadow request: %d %s", status, raw)
			}
			shadowID := jsonField(t, raw, "id")
			status, raw = api.call(operatorToken, http.MethodPost, "/sessions/"+sessionID+"/shadow-requests/"+shadowID+"/decision", map[string]string{"decision": "approve"})
			if status != http.StatusOK {
				t.Fatalf("real VNC requester consent: %d %s", status, raw)
			}
			// Redis is the production one-shot attach registry, not an optional cache.
			// A real process loss must reject the ticket exchange without affecting the
			// requester's established TigerVNC session; after Redis restarts, the same
			// approved request can be attached through the shared store.
			resumeRedis := stopShadowRedisContainer(t)
			ownerKeysDuringRedisOutage := len(real.keySequence())
			status, raw = haAPI.call(observerToken, http.MethodPost, "/sessions/"+sessionID+"/shadow-attach-ticket", nil)
			if status != http.StatusServiceUnavailable {
				t.Fatalf("Shadow attach ticket while Redis process is down: %d %s, want 503", status, raw)
			}
			// The Gateway must compensate the Broker observation it already armed
			// before Redis rejected browser-capability registration. Assert the durable
			// terminal state directly; otherwise a second request could be blocked by
			// an orphaned pending/active request or budget reservation.
			status, raw = haAPI.call(observerToken, http.MethodGet, "/sessions/"+sessionID+"/shadow-requests", nil)
			if status != http.StatusOK {
				t.Fatalf("read Shadow state after failed Redis ticket exchange: %d %s", status, raw)
			}
			var compensated struct {
				Request *struct {
					Status string `json:"status"`
				} `json:"request"`
			}
			if err := json.Unmarshal([]byte(raw), &compensated); err != nil || compensated.Request == nil || compensated.Request.Status != "revoked" {
				t.Fatalf("failed Redis ticket exchange did not durably revoke Shadow: state=%s err=%v", raw, err)
			}
			if relay.openConnections() != 1 {
				t.Fatalf("Redis outage changed the target connection count: got %d, want 1", relay.openConnections())
			}
			writeScreen(t, owner, inputKey(0x65, true))
			writeScreen(t, owner, inputKey(0x65, false))
			waitUntil(t, 5*time.Second, "requester input to continue during Shadow Redis outage", func() bool { return len(real.keySequence()) > ownerKeysDuringRedisOutage })
			resumeRedis()
			waitForShadowRedisReady(t)

			// The failed Gateway exchange is compensated at the Broker: its Proxy lease
			// and budget reservation are closed rather than leaving an unreachable active
			// observer. Authentication has nevertheless consumed the successful post-Audit
			// MFA challenge and TOTP step before Gateway discovers the Redis outage. A
			// fresh step-up, request and requester consent are therefore required after
			// Redis recovers; wait beyond the exact step used by that successful request.
			lastConsumedTOTPStep := auditRecoveryTOTPStep
			waitUntil(t, 65*time.Second, "a TOTP step newer than the consumed post-Audit proof after Redis recovery", func() bool { return time.Now().Unix()/30 > lastConsumedTOTPStep })
			resp, raw = haAPI.do(observerToken, http.MethodPost, "/sessions/"+sessionID+"/shadow-step-up", nil)
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("Shadow step-up after Redis recovery: %d %s", resp.StatusCode, raw)
			}
			if err := json.Unmarshal([]byte(raw), &stepUp); err != nil || stepUp.Challenge == "" {
				t.Fatalf("Shadow step-up after Redis recovery response: %s (%v)", raw, err)
			}
			redisRecoveryTOTPStep := time.Now().Unix() / 30
			proof = map[string]any{"challenge": stepUp.Challenge, "factor": "totp", "totp_code": totpCode(t, observerSecret, time.Unix(redisRecoveryTOTPStep*30+1, 0))}
			status, raw = haAPI.call(observerToken, http.MethodPost, "/sessions/"+sessionID+"/shadow-requests", map[string]any{
				"justification": "Retry observation after Redis registry recovery", "ticketReference": "INC-ADR-0205-VNC-REDIS-RETRY",
				"durationMinutes": 5, "mfaProof": proof,
			})
			if status != http.StatusCreated {
				t.Fatalf("create Shadow request after Redis recovery: %d %s", status, raw)
			}
			shadowID = jsonField(t, raw, "id")
			status, raw = api.call(operatorToken, http.MethodPost, "/sessions/"+sessionID+"/shadow-requests/"+shadowID+"/decision", map[string]string{"decision": "approve"})
			if status != http.StatusOK {
				t.Fatalf("approve Shadow request after Redis recovery: %d %s", status, raw)
			}
			resp, raw = haAPI.do(observerToken, http.MethodPost, "/sessions/"+sessionID+"/shadow-attach-ticket", nil)
			if resp.StatusCode != http.StatusCreated {
				t.Fatalf("real VNC Shadow attach ticket after Redis recovery: %d %s", resp.StatusCode, raw)
			}
			var ticket struct {
				Ticket string `json:"ticket"`
			}
			if err := json.Unmarshal([]byte(raw), &ticket); err != nil || ticket.Ticket == "" {
				t.Fatalf("real VNC Shadow ticket response: %s (%v)", raw, err)
			}
			cookie := regexp.MustCompile(`ob_shadow_attach=([^;]+)`).FindStringSubmatch(resp.Header.Get("Set-Cookie"))
			if cookie == nil || !strings.Contains(resp.Header.Get("Set-Cookie"), "HttpOnly") || !strings.Contains(resp.Header.Get("Set-Cookie"), "SameSite=Strict") {
				t.Fatalf("unsafe real VNC Shadow cookie: %q", resp.Header.Get("Set-Cookie"))
			}
			wsURL := "ws" + strings.TrimPrefix(haGatewayURL, "http") + "/sessions/" + sessionID + "/shadow"
			headers := http.Header{"Cookie": []string{"ob_shadow_attach=" + cookie[1]}, "Origin": []string{haGatewayURL}}
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			observer, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPHeader: headers, Subprotocols: []string{"openbastion.shadow.v1"}})
			if err != nil {
				t.Fatalf("real VNC Shadow websocket: %v", err)
			}
			observer.SetReadLimit(8 << 20)
			first, _ := json.Marshal(map[string]string{"ticket": ticket.Ticket})
			if err := observer.Write(ctx, websocket.MessageText, first); err != nil {
				t.Fatal(err)
			}
			if hello := readScreenWithin(t, observer, 10*time.Second); hello.kind != 2 || hello.helloSession != sessionID || hello.helloPasteKey != nil || hello.helloFlags&helloPaste != 0 {
				t.Fatalf("real VNC Shadow HELLO contains an input capability: %+v", hello)
			}
			if relay.openConnections() != 1 {
				t.Fatalf("Shadow opened another TigerVNC connection: got %d, want 1", relay.openConnections())
			}

			// The owner sends input through the existing session; the independent X11 test driver
			// then changes visible pixels. The observer must receive that frame from the same RFB stream.
			baselineKeys := len(real.keySequence())
			writeScreen(t, owner, inputKey(0x61, true))
			writeScreen(t, owner, inputKey(0x61, false))
			waitUntil(t, 5*time.Second, "owner key to reach the real TigerVNC X11 input surface", func() bool { return len(real.keySequence()) > baselineKeys })
			// xev proves that the owner key reached X11, but key events need not repaint any
			// pixels. Change the root background so TigerVNC must publish a new framebuffer.
			real.changeDesktop(t)
			if frame := readFrame(t, observer); len(frame.png) == 0 {
				t.Fatal("real VNC Shadow observer received no refreshed frame")
			}
			if relay.openConnections() != 1 {
				t.Fatalf("Shadow changed the TigerVNC target connection count: got %d, want 1", relay.openConnections())
			}

			// A forged observer key is rejected at the Shadow WebSocket and never reaches X11.
			beforeForgedInput := len(real.keySequence())
			if err := observer.Write(ctx, websocket.MessageBinary, inputKey(0x64, true)); err != nil {
				t.Fatal(err)
			}
			_, _, readErr := observer.Read(ctx)
			if websocket.CloseStatus(readErr) != websocket.StatusPolicyViolation {
				t.Fatalf("real VNC Shadow accepted an input message: %v", readErr)
			}
			_ = observer.Close(websocket.StatusNormalClosure, "observer input rejected")
			time.Sleep(200 * time.Millisecond)
			if got := len(real.keySequence()); got != beforeForgedInput {
				t.Fatalf("forged observer key reached real TigerVNC: key count before=%d after=%d", beforeForgedInput, got)
			}

			// Re-open a fresh observation after the rejected-input case. The requester
			// revokes it through Gateway/Broker A while the observer is attached through
			// the independent Gateway/Broker B. This exercises the real TigerVNC stream,
			// not only the RDP cross-replica revocation harness.
			waitUntil(t, 10*time.Second, "first real VNC Shadow callback to persist its terminal state", func() bool {
				status, current := haAPI.call(observerToken, http.MethodGet, "/sessions/"+sessionID+"/shadow-requests", nil)
				if status != http.StatusOK {
					return false
				}
				var result struct {
					Request struct {
						Status string `json:"status"`
					} `json:"request"`
				}
				return json.Unmarshal([]byte(current), &result) == nil && result.Request.Status == "ended"
			})
			// The Redis-recovery request consumed redisRecoveryTOTPStep. Wait beyond
			// that exact step before creating another challenge: Authentication rejects
			// account-wide TOTP replays, and a challenge created before the wait could expire.
			waitUntil(t, 65*time.Second, "a fresh TOTP step after the Redis-recovery Shadow request", func() bool {
				return time.Now().Unix()/30 > redisRecoveryTOTPStep
			})
			resp, raw = haAPI.do(observerToken, http.MethodPost, "/sessions/"+sessionID+"/shadow-step-up", nil)
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("second real VNC Shadow step-up: %d %s", resp.StatusCode, raw)
			}
			if err := json.Unmarshal([]byte(raw), &stepUp); err != nil || stepUp.Challenge == "" {
				t.Fatalf("second real VNC step-up response: %s (%v)", raw, err)
			}
			proof = map[string]any{"challenge": stepUp.Challenge, "factor": "totp", "totp_code": totpCode(t, observerSecret, time.Unix((time.Now().Unix()/30)*30+1, 0))}
			status, raw = haAPI.call(observerToken, http.MethodPost, "/sessions/"+sessionID+"/shadow-requests", map[string]any{
				"justification": "Verify requester revocation across real TigerVNC HA replicas", "ticketReference": "INC-ADR-0205-VNC-REVOKE",
				"durationMinutes": 5, "mfaProof": proof,
			})
			if status != http.StatusCreated {
				t.Fatalf("create second real VNC Shadow request: %d %s", status, raw)
			}
			secondShadowID := jsonField(t, raw, "id")
			status, raw = api.call(operatorToken, http.MethodPost, "/sessions/"+sessionID+"/shadow-requests/"+secondShadowID+"/decision", map[string]string{"decision": "approve"})
			if status != http.StatusOK {
				t.Fatalf("second real VNC requester consent: %d %s", status, raw)
			}
			resp, raw = haAPI.do(observerToken, http.MethodPost, "/sessions/"+sessionID+"/shadow-attach-ticket", nil)
			if resp.StatusCode != http.StatusCreated {
				t.Fatalf("second real VNC Shadow attach ticket: %d %s", resp.StatusCode, raw)
			}
			var secondTicket struct {
				Ticket string `json:"ticket"`
			}
			if err := json.Unmarshal([]byte(raw), &secondTicket); err != nil || secondTicket.Ticket == "" {
				t.Fatalf("second real VNC ticket: %s (%v)", raw, err)
			}
			secondCookie := regexp.MustCompile(`ob_shadow_attach=([^;]+)`).FindStringSubmatch(resp.Header.Get("Set-Cookie"))
			if secondCookie == nil {
				t.Fatalf("second real VNC Shadow cookie missing: %q", resp.Header.Get("Set-Cookie"))
			}
			secondHeaders := http.Header{"Cookie": []string{"ob_shadow_attach=" + secondCookie[1]}, "Origin": []string{haGatewayURL}}
			// The first attachment context has a 20-second deadline and is intentionally
			// older than the fresh-TOTP wait above. Give the second attachment its own
			// bounded context instead of reusing an already-expired deadline.
			secondCtx, secondCancel := context.WithTimeout(context.Background(), 45*time.Second)
			defer secondCancel()
			secondObserver, _, err := websocket.Dial(secondCtx, wsURL, &websocket.DialOptions{HTTPHeader: secondHeaders, Subprotocols: []string{"openbastion.shadow.v1"}})
			if err != nil {
				t.Fatalf("second real VNC Shadow websocket: %v", err)
			}
			secondObserver.SetReadLimit(8 << 20)
			secondHello, _ := json.Marshal(map[string]string{"ticket": secondTicket.Ticket})
			if err := secondObserver.Write(secondCtx, websocket.MessageText, secondHello); err != nil {
				t.Fatal(err)
			}
			if hello := readScreenWithin(t, secondObserver, 10*time.Second); hello.kind != 2 || hello.helloSession != sessionID {
				t.Fatalf("second real VNC Shadow HELLO: %+v", hello)
			}
			// Shadow subscriptions receive subsequent recorder-acknowledged frames, not a
			// historical framebuffer replay. Force a fresh desktop update after the second
			// observer is attached so this assertion tests the live shared RFB stream.
			real.changeDesktop(t)
			if frame := readFrame(t, secondObserver); len(frame.png) == 0 {
				t.Fatal("second real VNC Shadow observer received no recorded frame")
			}
			if relay.openConnections() != 1 {
				t.Fatalf("second Shadow opened another TigerVNC connection: got %d, want 1", relay.openConnections())
			}
			// Hold the real observer beyond the 15-second Proxy lease. The two independent
			// Broker replicas must renew the same persisted lease; without a successful
			// heartbeat, the Proxy would close this WebSocket locally at the deadline.
			time.Sleep(17 * time.Second)
			status, raw = haAPI.call(observerToken, http.MethodGet, "/sessions/"+sessionID+"/shadow-requests", nil)
			if status != http.StatusOK || !strings.Contains(raw, `"status":"active"`) {
				t.Fatalf("Shadow request did not remain active after two Proxy lease periods: %d %s", status, raw)
			}
			real.changeDesktop(t)
			if frame := readFrame(t, secondObserver); len(frame.png) == 0 {
				t.Fatal("real TigerVNC observer WebSocket expired despite Broker lease renewal")
			}
			// Freeze both independent Brokers after the healthy-renewal proof above.
			// The Proxy must expire the observer locally within one lease, even though
			// no Broker can renew or receive the close callback during this partition.
			resumeBrokers := pauseBrokerProcesses(t, brokerProcesses)
			brokerResumed := false
			defer func() {
				if !brokerResumed {
					resumeBrokers()
				}
			}()
			endDeadline := time.Now().Add(20 * time.Second)
			var leaseEnd screenMessage
			for leaseEnd.kind != 3 {
				remaining := time.Until(endDeadline)
				if remaining <= 0 {
					t.Fatal("Shadow observer did not receive lease-expiry END during Broker partition")
				}
				message := readScreenWithin(t, secondObserver, remaining)
				if message.kind == 3 {
					leaseEnd = message
				}
			}
			if !strings.Contains(leaseEnd.endText, "shadow_lease_expired") {
				t.Fatalf("Broker partition did not produce the expected lease-expiry END: %+v", leaseEnd)
			}
			// The Proxy sends END before its bounded Broker callback attempt completes;
			// let that callback timeout while both Brokers are still stopped.
			time.Sleep(9 * time.Second)
			partitionReadCtx, partitionReadCancel := context.WithTimeout(context.Background(), 5*time.Second)
			_, _, partitionReadErr := secondObserver.Read(partitionReadCtx)
			if partitionReadErr == nil || partitionReadCtx.Err() != nil {
				partitionReadCancel()
				t.Fatalf("Proxy did not close the observer WebSocket after lease-expiry END: %v", partitionReadErr)
			}
			partitionReadCancel()
			_ = secondObserver.Close(websocket.StatusNormalClosure, "Proxy lease expired during Broker partition")
			// The owner WebSocket is independent of the Broker lease and must still reach X11.
			ownerKeysDuringPartition := len(real.keySequence())
			writeScreen(t, owner, inputKey(0x63, true))
			writeScreen(t, owner, inputKey(0x63, false))
			waitUntil(t, 5*time.Second, "owner input to continue while both Brokers are partitioned", func() bool { return len(real.keySequence()) > ownerKeysDuringPartition })
			if relay.openConnections() != 1 {
				t.Fatalf("Proxy lease expiry closed the primary TigerVNC connection: got %d, want 1", relay.openConnections())
			}
			// The bounded callback has now exhausted while the Brokers were stopped;
			// the subsequent actor-driven revoke is authoritative after recovery.
			resumeBrokers()
			brokerResumed = true
			waitUntil(t, 10*time.Second, "Session Broker replicas to resume after the partition", func() bool {
				status, _ := api.call(operatorToken, http.MethodGet, "/sessions/"+sessionID, nil)
				return status == http.StatusOK
			})
			// The original requester now reconciles/revokes the detached observation
			// through Gateway A. This must not close the primary session.
			status, raw = api.call(operatorToken, http.MethodPost, "/sessions/"+sessionID+"/shadow-requests/"+secondShadowID+"/end", nil)
			if status != http.StatusOK {
				t.Fatalf("real VNC requester revoke after Broker partition: %d %s", status, raw)
			}
			// Revoking Shadow never terminates the requester's original screen session.
			ownerKeys := len(real.keySequence())
			writeScreen(t, owner, inputKey(0x62, true))
			writeScreen(t, owner, inputKey(0x62, false))
			waitUntil(t, 5*time.Second, "owner input to continue after cross-replica Shadow revoke", func() bool { return len(real.keySequence()) > ownerKeys })
			if relay.openConnections() != 1 {
				t.Fatalf("Shadow revoke changed the owner target connection count: got %d, want 1", relay.openConnections())
			}
			// The requester-driven revoke is committed by the Broker as "revoked".
			// The Proxy close callback is deliberately idempotent and must not rewrite
			// that authoritative actor-driven terminal state to "ended".
			waitUntil(t, 10*time.Second, "real VNC requester revocation to reach the HA Broker", func() bool {
				status, current := haAPI.call(observerToken, http.MethodGet, "/sessions/"+sessionID+"/shadow-requests", nil)
				if status != http.StatusOK {
					return false
				}
				var result struct {
					Request struct {
						Status string `json:"status"`
					} `json:"request"`
				}
				if json.Unmarshal([]byte(current), &result) != nil {
					return false
				}
				return result.Request.Status == "revoked"
			})
			status, raw = api.call(operatorToken, http.MethodGet, "/sessions/"+sessionID, nil)
			if status != http.StatusOK || !strings.Contains(raw, "active") {
				t.Fatalf("real VNC owner session ended with its observer: %d %s", status, raw)
			}
			// Exercise the second fail-closed boundary on the same real Shadow journey:
			// if the durable Video Recorder process disappears while an observer is
			// attached, neither the owner nor the observer may receive unrecorded frames.
			// The primary graphical session is terminated by the existing record-or-refuse
			// contract; only the observer is independently isolated for Redis/Broker faults.
			status, raw = api.call(operatorToken, http.MethodDelete, "/sessions/"+sessionID, nil)
			if status/100 != 2 {
				t.Fatalf("end owner session before recorder-loss Shadow probe: %d %s", status, raw)
			}
			_ = owner.Close(websocket.StatusNormalClosure, "prepare recorder-loss Shadow probe")
			waitUntil(t, 5*time.Second, "previous TigerVNC owner connection to close", func() bool { return relay.openConnections() == 0 })
			lastTOTPStep := time.Now().Unix() / 30
			waitUntil(t, 65*time.Second, "a fresh TOTP step for the recorder-loss Shadow probe", func() bool { return time.Now().Unix()/30 > lastTOTPStep })
			recorderSessionID := newSession(t, "screen_real_shadow")
			recorderOwnerAttach := api.connect(operatorToken, recorderSessionID)
			recorderOwner := dialScreen(t, gatewayURL, recorderOwnerAttach)
			defer recorderOwner.Close(websocket.StatusNormalClosure, "recorder-loss Shadow probe complete")
			if hello := readScreen(t, recorderOwner); hello.kind != 2 || hello.helloSession != recorderSessionID {
				t.Fatalf("recorder-loss owner HELLO: %+v", hello)
			}
			if frame := readFrame(t, recorderOwner); len(frame.png) == 0 {
				t.Fatal("recorder-loss owner received no durable initial frame")
			}
			resp, raw = haAPI.do(observerToken, http.MethodPost, "/sessions/"+recorderSessionID+"/shadow-step-up", nil)
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("recorder-loss Shadow step-up: %d %s", resp.StatusCode, raw)
			}
			if err := json.Unmarshal([]byte(raw), &stepUp); err != nil || stepUp.Challenge == "" {
				t.Fatalf("recorder-loss Shadow step-up response: %s (%v)", raw, err)
			}
			recorderProof := map[string]any{"challenge": stepUp.Challenge, "factor": "totp", "totp_code": totpCode(t, observerSecret, time.Unix((time.Now().Unix()/30)*30+1, 0))}
			status, raw = haAPI.call(observerToken, http.MethodPost, "/sessions/"+recorderSessionID+"/shadow-requests", map[string]any{
				"justification": "Verify Shadow closes when durable recording is lost", "ticketReference": "INC-ADR-0205-RECORDER-LOSS",
				"durationMinutes": 5, "mfaProof": recorderProof,
			})
			if status != http.StatusCreated {
				t.Fatalf("create recorder-loss Shadow request: %d %s", status, raw)
			}
			recorderShadowID := jsonField(t, raw, "id")
			status, raw = api.call(operatorToken, http.MethodPost, "/sessions/"+recorderSessionID+"/shadow-requests/"+recorderShadowID+"/decision", map[string]string{"decision": "approve"})
			if status != http.StatusOK {
				t.Fatalf("approve recorder-loss Shadow request: %d %s", status, raw)
			}
			resp, raw = haAPI.do(observerToken, http.MethodPost, "/sessions/"+recorderSessionID+"/shadow-attach-ticket", nil)
			if resp.StatusCode != http.StatusCreated {
				t.Fatalf("recorder-loss Shadow attach ticket: %d %s", resp.StatusCode, raw)
			}
			var recorderTicket struct {
				Ticket string `json:"ticket"`
			}
			if err := json.Unmarshal([]byte(raw), &recorderTicket); err != nil || recorderTicket.Ticket == "" {
				t.Fatalf("recorder-loss Shadow ticket response: %s (%v)", raw, err)
			}
			recorderCookie := regexp.MustCompile(`ob_shadow_attach=([^;]+)`).FindStringSubmatch(resp.Header.Get("Set-Cookie"))
			if recorderCookie == nil {
				t.Fatalf("recorder-loss Shadow cookie missing: %q", resp.Header.Get("Set-Cookie"))
			}
			recorderCtx, recorderCancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer recorderCancel()
			recorderHeaders := http.Header{"Cookie": []string{"ob_shadow_attach=" + recorderCookie[1]}, "Origin": []string{haGatewayURL}}
			recorderObserver, _, err := websocket.Dial(recorderCtx, "ws"+strings.TrimPrefix(haGatewayURL, "http")+"/sessions/"+recorderSessionID+"/shadow", &websocket.DialOptions{HTTPHeader: recorderHeaders, Subprotocols: []string{"openbastion.shadow.v1"}})
			if err != nil {
				t.Fatalf("recorder-loss Shadow websocket: %v", err)
			}
			defer recorderObserver.Close(websocket.StatusNormalClosure, "recorder-loss probe complete")
			recorderObserver.SetReadLimit(8 << 20)
			recorderHello, _ := json.Marshal(map[string]string{"ticket": recorderTicket.Ticket})
			if err := recorderObserver.Write(recorderCtx, websocket.MessageText, recorderHello); err != nil {
				t.Fatal(err)
			}
			if hello := readScreenWithin(t, recorderObserver, 10*time.Second); hello.kind != 2 || hello.helloSession != recorderSessionID {
				t.Fatalf("recorder-loss observer HELLO: %+v", hello)
			}
			if frame := readFrame(t, recorderObserver); len(frame.png) == 0 {
				t.Fatal("recorder-loss observer received no acknowledged frame")
			}
			if relay.openConnections() != 1 {
				t.Fatalf("Shadow observation opened another TigerVNC connection before recorder loss: got %d, want 1", relay.openConnections())
			}
			stopService(t, video.runningService)
			recorderStopped := true
			t.Cleanup(func() {
				if !recorderStopped {
					return
				}
				video = start("./services/recording-audit/video-recorder/cmd/video-recorder", "video", "18850", mtls.VideoRecorder, videoEnv...)
				waitForVideoRecorderGRPCReady(t, p, videoGRPCURL)
				for _, endpoint := range strings.Split(screenProxyURLs, ",") {
					waitForProxyRecorderReady(t, p, endpoint)
				}
			})
			stopRecorderChanges := make(chan struct{})
			var stopRecorderChangesOnce sync.Once
			stopRecorderChangesFn := func() { stopRecorderChangesOnce.Do(func() { close(stopRecorderChanges) }) }
			defer stopRecorderChangesFn()
			go func() {
				ticker := time.NewTicker(250 * time.Millisecond)
				defer ticker.Stop()
				for {
					select {
					case <-stopRecorderChanges:
						return
					case <-ticker.C:
						real.changeDesktop(t)
					}
				}
			}()
			real.changeDesktop(t)
			shadowRecorderEnd := readUntilEndWithinDurableFrameBoundary(t, recorderObserver, 10*time.Second)
			ownerRecorderEnd := readUntilEndWithinDurableFrameBoundary(t, recorderOwner, 10*time.Second)
			stopRecorderChangesFn()
			if shadowRecorderEnd.endText != "recording_lost" || ownerRecorderEnd.endText != "recording_lost" {
				t.Fatalf("recorder process loss did not fail closed for both streams: shadow=%q owner=%q", shadowRecorderEnd.endText, ownerRecorderEnd.endText)
			}
			waitUntil(t, 5*time.Second, "Shadow recording loss to be durably audited", func() bool { return audit.saw("session.recording_lost", recorderSessionID) })
			waitUntil(t, 5*time.Second, "TigerVNC target connection to close after Shadow recording loss", func() bool { return relay.openConnections() == 0 })
			video = start("./services/recording-audit/video-recorder/cmd/video-recorder", "video", "18850", mtls.VideoRecorder, videoEnv...)
			recorderStopped = false
			waitForVideoRecorderGRPCReady(t, p, videoGRPCURL)
			for _, endpoint := range strings.Split(screenProxyURLs, ",") {
				waitForProxyRecorderReady(t, p, endpoint)
			}
			// Recovery is not complete until a fresh Shadow session can attach and receive
			// a new Recorder-acknowledged frame through the restarted Proxy clients.
			lastRecorderRecoveryTOTPStep := time.Now().Unix() / 30
			waitUntil(t, 65*time.Second, "a fresh TOTP step after Video Recorder recovery", func() bool { return time.Now().Unix()/30 > lastRecorderRecoveryTOTPStep })
			recoveredSessionID := newSession(t, "screen_real_shadow")
			recoveredOwnerAttach := api.connect(operatorToken, recoveredSessionID)
			recoveredOwner := dialScreen(t, gatewayURL, recoveredOwnerAttach)
			defer recoveredOwner.Close(websocket.StatusNormalClosure, "recovered Shadow owner complete")
			if hello := readScreen(t, recoveredOwner); hello.kind != 2 || hello.helloSession != recoveredSessionID {
				t.Fatalf("recovered Shadow owner HELLO: %+v", hello)
			}
			if frame := readFrame(t, recoveredOwner); len(frame.png) == 0 {
				t.Fatal("recovered Shadow owner received no durable initial frame")
			}
			resp, raw = haAPI.do(observerToken, http.MethodPost, "/sessions/"+recoveredSessionID+"/shadow-step-up", nil)
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("recovered Shadow step-up: %d %s", resp.StatusCode, raw)
			}
			if err := json.Unmarshal([]byte(raw), &stepUp); err != nil || stepUp.Challenge == "" {
				t.Fatalf("recovered Shadow step-up response: %s (%v)", raw, err)
			}
			recoveryProof := map[string]any{"challenge": stepUp.Challenge, "factor": "totp", "totp_code": totpCode(t, observerSecret, time.Unix((time.Now().Unix()/30)*30+1, 0))}
			status, raw = haAPI.call(observerToken, http.MethodPost, "/sessions/"+recoveredSessionID+"/shadow-requests", map[string]any{
				"justification": "Verify Shadow recovery after durable Recorder restart", "ticketReference": "INC-ADR-0205-RECORDER-RECOVERY",
				"durationMinutes": 5, "mfaProof": recoveryProof,
			})
			if status != http.StatusCreated {
				t.Fatalf("create recovered Shadow request: %d %s", status, raw)
			}
			recoveredShadowID := jsonField(t, raw, "id")
			status, raw = api.call(operatorToken, http.MethodPost, "/sessions/"+recoveredSessionID+"/shadow-requests/"+recoveredShadowID+"/decision", map[string]string{"decision": "approve"})
			if status != http.StatusOK {
				t.Fatalf("approve recovered Shadow request: %d %s", status, raw)
			}
			resp, raw = haAPI.do(observerToken, http.MethodPost, "/sessions/"+recoveredSessionID+"/shadow-attach-ticket", nil)
			if resp.StatusCode != http.StatusCreated {
				t.Fatalf("recovered Shadow attach ticket: %d %s", resp.StatusCode, raw)
			}
			var recoveredTicket struct {
				Ticket string `json:"ticket"`
			}
			if err := json.Unmarshal([]byte(raw), &recoveredTicket); err != nil || recoveredTicket.Ticket == "" {
				t.Fatalf("recovered Shadow ticket response: %s (%v)", raw, err)
			}
			recoveredCookie := regexp.MustCompile(`ob_shadow_attach=([^;]+)`).FindStringSubmatch(resp.Header.Get("Set-Cookie"))
			if recoveredCookie == nil {
				t.Fatalf("recovered Shadow cookie missing: %q", resp.Header.Get("Set-Cookie"))
			}
			recoveredCtx, recoveredCancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer recoveredCancel()
			recoveredHeaders := http.Header{"Cookie": []string{"ob_shadow_attach=" + recoveredCookie[1]}, "Origin": []string{haGatewayURL}}
			recoveredObserver, _, err := websocket.Dial(recoveredCtx, "ws"+strings.TrimPrefix(haGatewayURL, "http")+"/sessions/"+recoveredSessionID+"/shadow", &websocket.DialOptions{HTTPHeader: recoveredHeaders, Subprotocols: []string{"openbastion.shadow.v1"}})
			if err != nil {
				t.Fatalf("recovered Shadow websocket: %v", err)
			}
			defer recoveredObserver.Close(websocket.StatusNormalClosure, "recovered Shadow observer complete")
			recoveredObserver.SetReadLimit(8 << 20)
			recoveredHello, _ := json.Marshal(map[string]string{"ticket": recoveredTicket.Ticket})
			if err := recoveredObserver.Write(recoveredCtx, websocket.MessageText, recoveredHello); err != nil {
				t.Fatal(err)
			}
			if hello := readScreenWithin(t, recoveredObserver, 10*time.Second); hello.kind != 2 || hello.helloSession != recoveredSessionID {
				t.Fatalf("recovered Shadow observer HELLO: %+v", hello)
			}
			if frame := readFrame(t, recoveredObserver); len(frame.png) == 0 {
				t.Fatal("recovered Shadow observer received no acknowledged frame")
			}
			if relay.openConnections() != 1 {
				t.Fatalf("recovered Shadow opened %d target connections, want one", relay.openConnections())
			}
			real.changeDesktop(t)
			if frame := readFrame(t, recoveredOwner); len(frame.png) == 0 {
				t.Fatal("recovered owner received no updated durable frame")
			}
			if frame := readFrame(t, recoveredObserver); len(frame.png) == 0 {
				t.Fatal("recovered observer received no updated acknowledged frame")
			}
			status, raw = api.call(operatorToken, http.MethodDelete, "/sessions/"+recoveredSessionID, nil)
			if status/100 != 2 {
				t.Fatalf("end recovered Shadow owner session: %d %s", status, raw)
			}
			if end := readUntilEndWithin(t, recoveredOwner, 10*time.Second); end.endText != "session_revoked" {
				t.Fatalf("recovered owner END=%q, want session_revoked", end.endText)
			}
			if end := readUntilEndWithin(t, recoveredObserver, 10*time.Second); end.endText != "session_revoked" {
				t.Fatalf("recovered observer END=%q, want session_revoked", end.endText)
			}
			waitUntil(t, 5*time.Second, "recovered TigerVNC target connection to close", func() bool { return relay.openConnections() == 0 })
		})
		t.Run("a real target refuses a wrong password, and the operator is told so without detail", func(t *testing.T) {
			onboard(t, "screen_real_wrong", relay.address, real.user, wrongPasswordFor(real), real.pin())
			if end := refused(t, "screen_real_wrong"); end != "target_auth_failed" {
				t.Fatalf("END = %q, want target_auth_failed", end)
			}
			waitUntil(t, 5*time.Second, "the target connection to be cut", func() bool { return relay.openConnections() == 0 })
		})
	}

	t.Run("the browser never sees a ticket nor the proxy's address", func(t *testing.T) {
		api := api.in(t)
		id := newSession(t, "screen_good")
		attach := api.connect(operatorToken, id)
		if leak := screenAnswerLeak(attach.body); leak != "" {
			t.Fatalf("the answer carries %q: %s", leak, attach.body)
		}
		for _, want := range []string{"HttpOnly", "Secure", "SameSite=Strict", "Path=/sessions/" + id + ";"} {
			if !strings.Contains(attach.setCookie, want) {
				t.Fatalf("the cookie lacks %s: %s", want, attach.setCookie)
			}
		}
		_, _ = api.call(operatorToken, http.MethodDelete, "/sessions/"+id, nil)
	})

	t.Run("neither the cookie nor the ticket of one session opens another", func(t *testing.T) {
		api := api.in(t)
		a, b := newSession(t, "screen_good"), newSession(t, "screen_good")
		attachA, attachB := api.connect(operatorToken, a), api.connect(operatorToken, b)
		if conn, err := tryDialScreen(gatewayURL, screenAttachment{path: attachB.path, cookie: attachA.cookie, ticket: attachB.ticket}); err == nil {
			conn.CloseNow()
			t.Fatalf("session %s took the cookie of %s", b, a)
		}
		for name, ticket := range map[string]string{"the ticket of another session": attachA.ticket, "the cookie as a ticket": attachB.cookie} {
			conn := dialScreen(t, gatewayURL, screenAttachment{path: attachB.path, cookie: attachB.cookie, ticket: ticket})
			if msg := readScreen(t, conn); msg.kind != 3 || msg.endText != "ticket_invalid" {
				t.Fatalf("%s: session %s answered %+v", name, b, msg)
			}
			conn.CloseNow()
		}
		_, _ = api.call(operatorToken, http.MethodDelete, "/sessions/"+a, nil)
		_, _ = api.call(operatorToken, http.MethodDelete, "/sessions/"+b, nil)
	})

	t.Run("a target with another certificate gets nothing of the secret", func(t *testing.T) {
		api := api.in(t)
		// The imposter answers at the account's address; its certificate chains, its pin differs.
		onboard(t, "screen_imposter", imposter.address, "operator", vaultSecret, good.pin())
		id := newSession(t, "screen_imposter")
		attach := api.connect(operatorToken, id)
		conn := dialScreen(t, gatewayURL, attach)
		defer conn.Close(websocket.StatusNormalClosure, "")
		end := readUntilEnd(t, conn)
		if end.endText != "pin_mismatch" {
			t.Fatalf("END = %q, want pin_mismatch", end.endText)
		}
		if imposter.authenticated() != 0 || imposter.lastPassword() != "" {
			t.Fatalf("the imposter received a secret: %q", imposter.lastPassword())
		}
		waitUntil(t, 5*time.Second, "the mismatch on the record", func() bool { return audit.saw("session.tls_certificate_mismatch", id) })
	})

	// The exit criteria of increment 1, each one with the code ADR-0071 §12 gives the operator. What
	// the target received is asked of the target, not of the proxy.
	for _, tc := range refusals {
		t.Run(tc.name, func(t *testing.T) {
			target := tc.target
			secret := tc.secret
			if secret == "" {
				secret = vaultSecret
			}
			onboard(t, tc.account, target.address, "operator", secret, target.pin())
			if end := refused(t, tc.account); end != tc.want {
				t.Fatalf("END = %q, want %s", end, tc.want)
			}
			if !tc.secretReachesTarget && (target.authenticated() != 0 || target.tlsHandshakes() != 0) {
				t.Fatalf("the target went through %d TLS handshakes and received %q", target.tlsHandshakes(), target.lastPassword())
			}
			waitUntil(t, 5*time.Second, "the target connection to be cut", func() bool { return target.openConnections() == 0 })
		})
	}

	t.Run("an account without a pin opens no session", func(t *testing.T) {
		api := api.in(t)
		onboard(t, "screen_unpinned", good.address, "operator", vaultSecret, nil)
		before := good.connections()
		status, raw := api.call(operatorToken, http.MethodPost, "/sessions", map[string]any{"targetAccountId": "screen_unpinned", "protocol": "vnc", "justification": "ADR-0071", "durationMinutes": 10})
		if status != http.StatusConflict || !strings.Contains(raw, "no pinned TLS certificate") {
			t.Fatalf("session on an unpinned account: %d %s", status, raw)
		}
		if good.connections() != before {
			t.Fatal("the target was contacted")
		}
	})

	t.Run("the client does not choose the protocol", func(t *testing.T) {
		api := api.in(t)
		status, raw := api.call(operatorToken, http.MethodPost, "/sessions", map[string]any{"targetAccountId": "screen_good", "protocol": "ssh", "justification": "ADR-0071", "durationMinutes": 10})
		if status != http.StatusConflict {
			t.Fatalf("ssh asked on a VNC account: %d %s", status, raw)
		}
	})

	// Start the one-minute session immediately before its expiry assertion, after all
	// longer-running journeys (notably the operator secret-paste flow) have completed.
	status, raw := api.call(operatorToken, http.MethodPost, "/sessions", map[string]any{"targetAccountId": "screen_lasting", "protocol": "vnc", "justification": "ADR-0071", "durationMinutes": 1})
	if status != http.StatusCreated {
		t.Fatalf("short session: %d %s", status, raw)
	}
	shortSession := jsonField(t, raw, "id")
	shortAttach := api.connect(operatorToken, shortSession)
	shortScreen := dialScreen(t, gatewayURL, shortAttach)
	defer shortScreen.Close(websocket.StatusNormalClosure, "")
	readFrame(t, shortScreen)

	t.Run("the deadline of the session cuts the screen, says why, and is on the record", func(t *testing.T) {
		end := readUntilEndWithin(t, shortScreen, 90*time.Second)
		if end.endText != "session_expired" {
			t.Fatalf("END = %q, want session_expired", end.endText)
		}
		waitUntil(t, 5*time.Second, "the expiry on the record", func() bool {
			return audit.saw("session.expire", shortSession) && audit.saw("session.terminate", shortSession)
		})
		waitUntil(t, 5*time.Second, "the expired session's target to be cut", func() bool { return lasting.openConnections() == 0 })
	})

	t.Run("no secret of a target is in the output of any service", func(t *testing.T) {
		secrets := []string{vaultSecret, "not-what-the-target-expects"}
		if real != nil {
			secrets = append(secrets, real.password, wrongPasswordFor(real))
		}
		for name, output := range outputs {
			for _, secret := range secrets {
				if strings.Contains(output.String(), secret) {
					t.Errorf("%s logged the secret %q", name, secret)
				}
			}
		}
	})

	// Last: lose the real Video Recorder while a graphical session is live, then restart it.
	// The proxy must not forward a frame it cannot durably record; the target and session close,
	// and a fresh session can record again after the same durable service is restarted.
	t.Run("Video Recorder process loss is fail-closed and process restart restores recording", func(t *testing.T) {
		api := api.in(t)
		id := newSession(t, "screen_good")
		attach := api.connect(operatorToken, id)
		owner := dialScreen(t, gatewayURL, attach)
		defer owner.Close(websocket.StatusNormalClosure, "recorder outage test complete")
		if hello := readScreen(t, owner); hello.kind != 2 || hello.helloSession != id {
			t.Fatalf("owner HELLO before recorder outage: %+v", hello)
		}
		if frame := readFrame(t, owner); len(frame.png) == 0 {
			t.Fatal("owner received no initial durable frame")
		}
		before := good.openConnections()
		if before != 1 {
			t.Fatalf("target connections before recorder outage = %d, want exactly one", before)
		}
		stopService(t, video.runningService)
		// Keep producing framebuffer updates until the Proxy observes the broken gRPC
		// stream. A single update can be consumed before TCP reports the process loss.
		stopChanges := make(chan struct{})
		defer close(stopChanges)
		go func() {
			ticker := time.NewTicker(250 * time.Millisecond)
			defer ticker.Stop()
			for {
				select {
				case <-stopChanges:
					return
				case <-ticker.C:
					good.change()
				}
			}
		}()
		good.change()
		end := readUntilEndWithin(t, owner, 10*time.Second)
		if end.endText != "recording_lost" {
			t.Fatalf("screen after Video Recorder process loss: END=%q, want recording_lost", end.endText)
		}
		waitUntil(t, 5*time.Second, "the target connection to close after recorder loss", func() bool { return good.openConnections() == 0 })
		waitUntil(t, 5*time.Second, "the recording loss to be audited", func() bool { return audit.saw("session.recording_lost", id) })

		// A new session cannot obtain an attach ticket while the durable recorder is absent.
		refusedID := newSession(t, "screen_good")
		beforeRefusal := good.connections()
		status, raw := api.call(operatorToken, http.MethodPost, "/sessions/"+refusedID+"/connect", nil)
		if status != http.StatusServiceUnavailable {
			t.Fatalf("connect without a recorder: %d %s", status, raw)
		}
		if good.connections() != beforeRefusal {
			t.Fatal("the target was contacted without a recorder")
		}
		waitUntil(t, 5*time.Second, "the refused connection to be audited", func() bool { return audit.saw("session.recording_unavailable", refusedID) })

		// Preserve the stopped process output: it is the only evidence of a server-side
		// stream failure before the replacement process starts.
		outputs["video-before-restart"] = video.out
		// Restart the same binary against the same PostgreSQL, object store and KEK.
		video = start("./services/recording-audit/video-recorder/cmd/video-recorder", "video", "18850", mtls.VideoRecorder, videoEnv...)
		waitForVideoRecorderGRPCReady(t, p, videoGRPCURL)
		// The independent gRPC probe proves the restarted service is alive. Each
		// proxy must also prove that its existing, long-lived gRPC ClientConn has
		// recovered; a fresh probe alone cannot establish that after a process loss.
		for _, endpoint := range strings.Split(screenProxyURLs, ",") {
			waitForProxyRecorderReady(t, p, endpoint)
		}
		recoveredID := newSession(t, "screen_good")
		recoveredAttach := api.connect(operatorToken, recoveredID)
		recovered := dialScreen(t, gatewayURL, recoveredAttach)
		defer recovered.Close(websocket.StatusNormalClosure, "recorder recovery test complete")
		if hello := readScreen(t, recovered); hello.kind != 2 || hello.helloSession != recoveredID {
			t.Fatalf("owner HELLO after Video Recorder restart: %+v", hello)
		}
		first := readFrame(t, recovered)
		good.change()
		if frame := readFrame(t, recovered); len(frame.png) == 0 {
			t.Fatal("recovered Video Recorder did not acknowledge a subsequent frame")
		}
		status, raw = api.call(operatorToken, http.MethodDelete, "/sessions/"+recoveredID, nil)
		if status/100 != 2 {
			t.Fatalf("end recovered recording session: %d %s", status, raw)
		}
		if end := readUntilEnd(t, recovered); end.endText != "session_revoked" {
			t.Fatalf("recovered session END=%q, want session_revoked", end.endText)
		}
		var replay struct {
			Frames []struct {
				FrameData string `json:"frameData"`
			} `json:"frames"`
		}
		waitUntil(t, 10*time.Second, "the restarted recorder's durable segment to be readable", func() bool {
			status, raw = api.call(auditorToken, http.MethodGet, "/sessions/"+recoveredID+"/recording/video/segments/1", nil)
			return status == http.StatusOK && json.Unmarshal([]byte(raw), &replay) == nil && len(replay.Frames) > 0
		})
		replayed, err := base64.StdEncoding.DecodeString(replay.Frames[0].FrameData)
		if err != nil || !bytes.Equal(replayed, first.png) {
			t.Fatalf("restarted recorder replay differs from the acknowledged first frame: decode=%v replay=%d original=%d", err, len(replayed), len(first.png))
		}
	})

	// Last of all: the proxies are told to stop (ADR-0241 §17). With the real target there are two of
	// them, and the Broker chooses which one a session goes to.
	t.Run("a stopping proxy keeps the open screen, takes no new one, then says why it cuts", func(t *testing.T) {
		api := api.in(t)
		id, late := newSession(t, "screen_good"), newSession(t, "screen_good")
		owner := dialScreen(t, gatewayURL, api.connect(operatorToken, id))
		defer owner.Close(websocket.StatusNormalClosure, "drain test complete")
		readFrame(t, owner)
		tell := func() {
			for _, proxy := range proxies {
				_ = proxy.cmd.Process.Signal(syscall.SIGTERM)
			}
		}
		tell()
		if real == nil {
			waitUntil(t, 5*time.Second, "the proxy to say it stops", func() bool { return strings.Contains(proxy.out.String(), "stopping: no new session") })
		} else {
			time.Sleep(time.Second)
		}
		if status, raw := api.call(operatorToken, http.MethodPost, "/sessions/"+late+"/connect", nil); status != http.StatusServiceUnavailable {
			t.Fatalf("a new screen: %d %s", status, raw)
		}
		good.change()
		if frame := readFrame(t, owner); len(frame.png) == 0 {
			t.Fatal("the open screen stopped while the proxy waits for it")
		}
		tell() // again: it does not wait any more
		if end := readUntilEnd(t, owner); end.endText != "proxy_stopping" {
			t.Fatalf("END=%q, want proxy_stopping", end.endText)
		}
		waitUntil(t, 5*time.Second, "the end on the record", func() bool { return audit.saw("session.terminate", id) })
	})
}

// -- the public API, as the Admin UI uses it ------------------------------------------------------

type screenAPI struct {
	t   *testing.T
	url string
}

// in is the same API, failing the subtest that uses it.
func (a screenAPI) in(t *testing.T) screenAPI {
	a.t = t
	return a
}

func (a screenAPI) do(token, method, path string, body any) (*http.Response, string) {
	a.t.Helper()
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			a.t.Fatal(err)
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, a.url+path, reader)
	if err != nil {
		a.t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		a.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp, string(raw)
}

func (a screenAPI) call(token, method, path string, body any) (int, string) {
	a.t.Helper()
	resp, raw := a.do(token, method, path, body)
	return resp.StatusCode, raw
}

type screenAttachment struct{ path, cookie, ticket, setCookie, body string }

// connect takes both steps of an attachment (ADR-0201): the connection, with the session's cookie,
// then the one-use ticket of that connection.
func (a screenAPI) connect(token, sessionID string) screenAttachment {
	a.t.Helper()
	return a.connectWith(token, sessionID, nil)
}

// connectWith is connect for the browser channel that choice names.
func (a screenAPI) connectWith(token, sessionID string, choice any) screenAttachment {
	a.t.Helper()
	resp, raw := a.do(token, http.MethodPost, "/sessions/"+sessionID+"/connect", choice)
	if resp.StatusCode != http.StatusOK {
		a.t.Fatalf("connect: %d %s", resp.StatusCode, raw)
	}
	setCookie := resp.Header.Get("Set-Cookie")
	value := regexp.MustCompile(`ob_session_attach=([^;]+)`).FindStringSubmatch(setCookie)
	if value == nil {
		a.t.Fatalf("no attach cookie: %q", setCookie)
	}
	attach := screenAttachment{path: jsonField(a.t, raw, "attach"), cookie: value[1], setCookie: setCookie, body: raw}
	req, err := http.NewRequest(http.MethodPost, a.url+"/sessions/"+sessionID+"/attach-ticket", strings.NewReader(`{"attachId":"`+jsonField(a.t, raw, "attachId")+`"}`))
	if err != nil {
		a.t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Cookie", "ob_session_attach="+attach.cookie)
	issued, err := http.DefaultClient.Do(req)
	if err != nil {
		a.t.Fatal(err)
	}
	defer issued.Body.Close()
	answer, _ := io.ReadAll(issued.Body)
	if issued.StatusCode != http.StatusOK {
		a.t.Fatalf("attach-ticket: %d %s", issued.StatusCode, answer)
	}
	attach.ticket = jsonField(a.t, string(answer), "ticket")
	return attach
}

// -- the screen, as a browser opens it ------------------------------------------------------------

func tryDialScreen(gatewayURL string, attach screenAttachment) (*websocket.Conn, error) {
	return tryDialAttached(gatewayURL, attach, "openbastion.screen.v1")
}

func tryDialAttached(gatewayURL string, attach screenAttachment, subprotocol string) (*websocket.Conn, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	headers := http.Header{"Cookie": {"ob_session_attach=" + attach.cookie}, "Origin": {gatewayURL}}
	url := "ws" + strings.TrimPrefix(gatewayURL, "http") + attach.path
	conn, _, err := websocket.Dial(ctx, url, &websocket.DialOptions{HTTPHeader: headers, Subprotocols: []string{subprotocol}})
	if err != nil {
		return nil, err
	}
	conn.SetReadLimit(8 << 20)
	if err := sayAttachTicket(ctx, conn, attach); err != nil {
		conn.CloseNow()
		return nil, err
	}
	return conn, nil
}

func sayAttachTicket(ctx context.Context, conn *websocket.Conn, attach screenAttachment) error {
	return conn.Write(ctx, websocket.MessageText, []byte(`{"type":"attach","ticket":"`+attach.ticket+`"}`))
}

func dialScreen(t *testing.T, gatewayURL string, attach screenAttachment) *websocket.Conn {
	t.Helper()
	conn, err := tryDialScreen(gatewayURL, attach)
	if err != nil {
		t.Fatalf("opening the screen: %v", err)
	}
	return conn
}

type screenMessage struct {
	kind          byte
	sequence      uint64
	png           []byte
	helloProtocol byte
	helloFlags    byte // bit 0: the pointer is in the frames (ADR-0091); 0x10: the paste key (ADR-0133)
	helloSession  string
	helloPasteKey []byte // the proxy's P-256 key for an operator's password, after the session (ADR-0133)
	endText       string
	raw           []byte // the whole message, for a partial frame's rectangles (ADR-0092)
}

func readScreen(t *testing.T, conn *websocket.Conn) screenMessage {
	t.Helper()
	return readScreenWithin(t, conn, 20*time.Second)
}

func readScreenWithin(t *testing.T, conn *websocket.Conn, limit time.Duration) screenMessage {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), limit)
	defer cancel()
	typ, data, err := conn.Read(ctx)
	if err != nil {
		t.Fatalf("reading the screen: %v", err)
	}
	if typ != websocket.MessageBinary || len(data) < 32 || data[0] != 1 {
		t.Fatalf("not a screen message: type %v, %d bytes", typ, len(data))
	}
	m := screenMessage{kind: data[1], sequence: binary.BigEndian.Uint64(data[4:12]), raw: data}
	payload := data[32:]
	switch m.kind {
	case 1:
		m.png = payload
	case 2:
		m.helloProtocol, m.helloFlags = payload[0], payload[1]
		m.helloSession, m.helloPasteKey = splitHelloSession(payload)
	case 3:
		m.endText = string(payload[4:])
	}
	return m
}

// helloPaste is the HELLO flag of ADR-0133: the proxy's key (65 bytes) follows the session ID.
const helloPaste = 0x10

// splitHelloSession reads a HELLO's session ID and, with helloPaste, the proxy's paste key after it.
func splitHelloSession(payload []byte) (string, []byte) {
	if payload[1]&helloPaste != 0 && len(payload) >= 14+65 {
		return string(payload[14 : len(payload)-65]), payload[len(payload)-65:]
	}
	return string(payload[14:]), nil
}

func readFrame(t *testing.T, conn *websocket.Conn) screenMessage {
	t.Helper()
	for {
		m := readScreen(t, conn)
		if m.kind == 3 {
			t.Fatalf("the session ended before a frame: %q", m.endText)
		}
		if m.kind == 1 {
			return m
		}
	}
}

func readUntilEnd(t *testing.T, conn *websocket.Conn) screenMessage {
	t.Helper()
	for {
		if m := readScreen(t, conn); m.kind == 3 {
			return m
		}
	}
}

func readUntilEndWithin(t *testing.T, conn *websocket.Conn, limit time.Duration) screenMessage {
	t.Helper()
	deadline := time.Now().Add(limit)
	for {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			t.Fatalf("waiting for screen END exceeded %s", limit)
		}
		if m := readScreenWithin(t, conn, remaining); m.kind == 3 {
			return m
		}
	}
}

// readUntilEndWithinDurableFrameBoundary allows frames already acknowledged before a
// Recorder outage to drain from the bounded display queue. The END sequence is lastAck+1;
// therefore any frame at or beyond that boundary would be unrecorded and is rejected.
func readUntilEndWithinDurableFrameBoundary(t *testing.T, conn *websocket.Conn, limit time.Duration) screenMessage {
	t.Helper()
	deadline := time.Now().Add(limit)
	var lastFrameSequence uint64
	for {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			t.Fatalf("waiting for screen END at the durable frame boundary exceeded %s", limit)
		}
		m := readScreenWithin(t, conn, remaining)
		if m.kind == byte(screenstream.TypeFrame) || m.kind == byte(screenstream.TypeFrameDelta) {
			if m.sequence <= lastFrameSequence {
				t.Fatalf("screen frame sequence %d did not advance beyond %d", m.sequence, lastFrameSequence)
			}
			lastFrameSequence = m.sequence
		}
		if m.kind == 3 {
			if lastFrameSequence >= m.sequence {
				t.Fatalf("screen frame sequence %d reached or exceeded END sequence %d; the frame was not durably acknowledged", lastFrameSequence, m.sequence)
			}
			return m
		}
	}
}

func writeScreen(t *testing.T, conn *websocket.Conn, message []byte) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := conn.Write(ctx, websocket.MessageBinary, message); err != nil {
		t.Fatalf("writing input: %v", err)
	}
}

func inputKey(keysym uint32, pressed bool) []byte {
	m := make([]byte, 16)
	m[0], m[1] = 1, 1
	if pressed {
		m[2] = 1
	}
	binary.BigEndian.PutUint32(m[4:8], keysym)
	return m
}

func inputPointer(x, y uint16, buttons byte) []byte {
	m := make([]byte, 16)
	m[0], m[1] = 1, 2
	binary.BigEndian.PutUint16(m[10:12], x)
	binary.BigEndian.PutUint16(m[12:14], y)
	m[14] = buttons
	return m
}

func inputReleaseAll() []byte {
	m := make([]byte, 16)
	m[0], m[1] = 1, 3
	return m
}

// -- targets --------------------------------------------------------------------------------------

type pinnedTarget struct{ fingerprint, domain string }

type realVNCTarget struct {
	address, user, password string
	certPEM                 []byte
	fingerprint, domain     string
	display                 string
	inputLogPath            string
	desktopChanges          uint64
}

func (r *realVNCTarget) pin() *pinnedTarget {
	return &pinnedTarget{fingerprint: r.fingerprint, domain: r.domain}
}

// changeDesktop forces a real, visible X11 root-window update. Keyboard input alone does not
// guarantee a framebuffer change (xev observes keys without drawing anything).
func (r *realVNCTarget) changeDesktop(t *testing.T) {
	t.Helper()
	if r == nil || r.display == "" {
		t.Fatal("the real VNC target did not publish its X11 display")
	}
	// Alternate between visibly different final framebuffers. Reapplying the same
	// two colors on every call ended on the same color and could produce no new
	// recorder-acknowledged frame, making later Shadow liveness checks time out.
	colors := [...]string{"#17324d", "#d14e27"}
	color := colors[r.desktopChanges%uint64(len(colors))]
	r.desktopChanges++
	cmd := exec.Command("xsetroot", "-solid", color)
	cmd.Env = append(os.Environ(), "DISPLAY="+r.display)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("changing the real TigerVNC desktop to %s: %v: %s", color, err, output)
	}
}

// keySequence reads KeyPress keysyms observed by xev on the real TigerVNC server's X root window.
// It is deliberately an independent target-side oracle, not proxy or recorder telemetry.
func (r *realVNCTarget) keySequence() []uint32 {
	if r == nil || r.inputLogPath == "" {
		return nil
	}
	raw, err := os.ReadFile(r.inputLogPath)
	if err != nil {
		return nil
	}
	var keys []uint32
	for _, event := range strings.Split(string(raw), "KeyPress event,")[1:] {
		const marker = "keysym 0x"
		i := strings.Index(event, marker)
		if i < 0 {
			continue
		}
		value := event[i+len(marker):]
		if end := strings.IndexFunc(value, func(ch rune) bool { return !strings.ContainsRune("0123456789abcdefABCDEF", ch) }); end >= 0 {
			value = value[:end]
		}
		parsed, err := strconv.ParseUint(value, 16, 32)
		if err == nil {
			keys = append(keys, uint32(parsed))
		}
	}
	return keys
}

func realVNCTargetFromEnv(t *testing.T) *realVNCTarget {
	t.Helper()
	address := os.Getenv("OPENBASTION_VNC_TARGET")
	if address == "" {
		// Where a real target is provided (the PostgreSQL CI job), its absence is a failure: a
		// variable lost on the way once made every real-target test run against the fake alone.
		if os.Getenv("OPENBASTION_VNC_REQUIRED") != "" {
			t.Fatal("OPENBASTION_VNC_REQUIRED is set, but OPENBASTION_VNC_TARGET is not: the real VNC target is missing")
		}
		return nil
	}
	certPEM, err := os.ReadFile(os.Getenv("OPENBASTION_VNC_CA_FILE"))
	if err != nil {
		t.Fatalf("OPENBASTION_VNC_CA_FILE: %v", err)
	}
	inputLogPath := os.Getenv("OPENBASTION_VNC_INPUT_LOG")
	if inputLogPath == "" {
		t.Fatal("OPENBASTION_VNC_INPUT_LOG is required for the real-target input oracle")
	}
	return &realVNCTarget{
		address: address, user: os.Getenv("OPENBASTION_VNC_USER"), password: sensitiveTestEnv(t, "OPENBASTION_VNC_AUTH", "OPENBASTION_VNC_AUTH_FILE"),
		certPEM: certPEM, fingerprint: os.Getenv("OPENBASTION_VNC_PIN"), domain: os.Getenv("OPENBASTION_VNC_SERVER_NAME"),
		display: os.Getenv("OPENBASTION_VNC_DISPLAY"), inputLogPath: inputLogPath,
	}
}

// wrongPasswordFor is not the target's password, in a length its security type can carry.
func wrongPasswordFor(r *realVNCTarget) string {
	if len(r.password) <= 8 {
		return "wrongpw1"
	}
	if len(r.password) == 4096 {
		return strings.Repeat("B", len(r.password))
	}
	return r.password + "-wrong"
}

// fakeRFBBehavior is what a target does instead of what a conforming server does.
type fakeRFBBehavior struct {
	version       string // RFB 3.8 if empty
	securityTypes []byte // VeNCrypt alone if empty
	subtype       uint32 // X509Plain if zero
	firstUpdate   []byte // answered to the first request instead of a valid update
	listen        string // the loopback if empty; containers reach a target on the host elsewhere
}

// rfbUpdate is a FramebufferUpdate that announces one rectangle, and carries no pixel of it.
func rfbUpdate(x, y, width, height uint16, encoding int32) []byte {
	m := make([]byte, 16)
	m[3] = 1
	binary.BigEndian.PutUint16(m[4:6], x)
	binary.BigEndian.PutUint16(m[6:8], y)
	binary.BigEndian.PutUint16(m[8:10], width)
	binary.BigEndian.PutUint16(m[10:12], height)
	binary.BigEndian.PutUint32(m[12:16], uint32(encoding))
	return m
}

// tcpRelay stands in front of a target that cannot testify, and says when its connections end.
type tcpRelay struct {
	address string
	mu      sync.Mutex
	open    int
}

func (r *tcpRelay) openConnections() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.open
}

func newTCPRelay(t *testing.T, upstream string) *tcpRelay {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	relay := &tcpRelay{address: listener.Addr().String()}
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			relay.mu.Lock()
			relay.open++
			relay.mu.Unlock()
			go func() {
				defer func() {
					conn.Close()
					relay.mu.Lock()
					relay.open--
					relay.mu.Unlock()
				}()
				target, err := net.Dial("tcp", upstream)
				if err != nil {
					return
				}
				defer target.Close()
				// Either side ending ends the connection: that is the event being witnessed.
				done := make(chan struct{}, 2)
				go func() { _, _ = io.Copy(target, conn); done <- struct{}{} }()
				go func() { _, _ = io.Copy(conn, target); done <- struct{}{} }()
				<-done
			}()
		}
	}()
	return relay
}

// fakeRFBTarget speaks RFB 3.8 and VeNCrypt X509Plain as a real server does, and remembers what
// reached it: the point of a fake is what it can testify to.
type fakeRFBTarget struct {
	t        *testing.T
	address  string
	domain   string
	certPEM  []byte
	cert     tls.Certificate
	password string
	behavior fakeRFBBehavior

	mu        sync.Mutex
	conns     int
	open      int
	tlsDone   int
	auths     int
	lastPass  string
	keys      map[uint32]bool
	keyEvents []uint32
	updates   chan struct{}
}

func newFakeRFBTarget(t *testing.T, domain, password string, behavior ...fakeRFBBehavior) *fakeRFBTarget {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	template := &x509.Certificate{
		SerialNumber: big.NewInt(now.UnixNano()), Subject: pkix.Name{CommonName: domain}, DNSNames: []string{domain},
		NotBefore: now.Add(-time.Minute), NotAfter: now.Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, BasicConstraintsValid: true, IsCA: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	listen := "127.0.0.1:0"
	if len(behavior) > 0 && behavior[0].listen != "" {
		listen = behavior[0].listen
	}
	listener, err := net.Listen("tcp", listen)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })
	target := &fakeRFBTarget{
		t: t, address: listener.Addr().String(), domain: domain, password: password,
		certPEM: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}),
		cert:    tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key},
		keys:    map[uint32]bool{}, updates: make(chan struct{}, 16),
	}
	if len(behavior) > 0 {
		target.behavior = behavior[0]
	}
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			target.mu.Lock()
			target.conns++
			target.open++
			target.mu.Unlock()
			go func() {
				defer func() {
					conn.Close()
					target.mu.Lock()
					target.open--
					target.mu.Unlock()
				}()
				_ = target.serve(conn)
			}()
		}
	}()
	return target
}

func (f *fakeRFBTarget) pin() *pinnedTarget {
	sum := sha256.Sum256(f.cert.Certificate[0])
	return &pinnedTarget{fingerprint: hex.EncodeToString(sum[:]), domain: f.domain}
}

func (f *fakeRFBTarget) connections() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.conns
}

func (f *fakeRFBTarget) openConnections() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.open
}

func (f *fakeRFBTarget) authenticated() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.auths
}

func (f *fakeRFBTarget) tlsHandshakes() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.tlsDone
}

func (f *fakeRFBTarget) lastPassword() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.lastPass
}

func (f *fakeRFBTarget) sawKey(keysym uint32) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.keys[keysym]
}

func (f *fakeRFBTarget) keySequence() []uint32 {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]uint32(nil), f.keyEvents...)
}

// change makes the desktop change, as a real one does: the next incremental request is answered.
func (f *fakeRFBTarget) change() {
	select {
	case f.updates <- struct{}{}:
	default:
	}
}

func (f *fakeRFBTarget) serve(conn net.Conn) error {
	version := f.behavior.version
	if version == "" {
		version = "RFB 003.008\n"
	}
	if _, err := conn.Write([]byte(version)); err != nil {
		return err
	}
	var answered [12]byte
	if _, err := io.ReadFull(conn, answered[:]); err != nil {
		return err
	}
	securityTypes := f.behavior.securityTypes
	if len(securityTypes) == 0 {
		securityTypes = []byte{19} // VeNCrypt only
	}
	if _, err := conn.Write(append([]byte{byte(len(securityTypes))}, securityTypes...)); err != nil {
		return err
	}
	var choice [1]byte
	if _, err := io.ReadFull(conn, choice[:]); err != nil {
		return err
	}
	if _, err := conn.Write([]byte{0, 2}); err != nil {
		return err
	}
	var venVersion [2]byte
	if _, err := io.ReadFull(conn, venVersion[:]); err != nil {
		return err
	}
	offered := f.behavior.subtype
	if offered == 0 {
		offered = 262 // X509Plain
	}
	agreed := []byte{0, 1, 0, 0, 0, 0} // agreed; one subtype
	binary.BigEndian.PutUint32(agreed[2:], offered)
	if _, err := conn.Write(agreed); err != nil {
		return err
	}
	var subtype [4]byte
	if _, err := io.ReadFull(conn, subtype[:]); err != nil {
		return err
	}
	if _, err := conn.Write([]byte{1}); err != nil {
		return err
	}
	secured := tls.Server(conn, &tls.Config{Certificates: []tls.Certificate{f.cert}, MinVersion: tls.VersionTLS12})
	if err := secured.Handshake(); err != nil {
		return err // what an imposter gets: the client hung up on its certificate
	}
	f.mu.Lock()
	f.tlsDone++
	f.mu.Unlock()
	var lengths [8]byte
	if _, err := io.ReadFull(secured, lengths[:]); err != nil {
		return err
	}
	user := make([]byte, binary.BigEndian.Uint32(lengths[0:4]))
	pass := make([]byte, binary.BigEndian.Uint32(lengths[4:8]))
	if _, err := io.ReadFull(secured, user); err != nil {
		return err
	}
	if _, err := io.ReadFull(secured, pass); err != nil {
		return err
	}
	f.mu.Lock()
	f.auths++
	f.lastPass = string(pass)
	f.mu.Unlock()
	if string(pass) != f.password {
		reason := "bad password"
		var m bytes.Buffer
		_ = binary.Write(&m, binary.BigEndian, uint32(1))
		_ = binary.Write(&m, binary.BigEndian, uint32(len(reason)))
		m.WriteString(reason)
		_, _ = secured.Write(m.Bytes())
		return nil
	}
	if _, err := secured.Write([]byte{0, 0, 0, 0}); err != nil {
		return err
	}
	var shared [1]byte
	if _, err := io.ReadFull(secured, shared[:]); err != nil {
		return err
	}
	const width, height = 8, 6
	var init [24]byte
	binary.BigEndian.PutUint16(init[0:2], width)
	binary.BigEndian.PutUint16(init[2:4], height)
	init[4], init[5], init[7] = 32, 24, 1
	binary.BigEndian.PutUint16(init[8:10], 255)
	binary.BigEndian.PutUint16(init[10:12], 255)
	binary.BigEndian.PutUint16(init[12:14], 255)
	init[14], init[15] = 16, 8
	if _, err := secured.Write(init[:]); err != nil {
		return err
	}

	writes := make(chan struct{}, 16)
	shade := byte(0)
	sendRaw := func() error {
		if f.behavior.firstUpdate != nil {
			_, err := secured.Write(f.behavior.firstUpdate)
			return err
		}
		shade += 40
		var m bytes.Buffer
		m.Write([]byte{0, 0, 0, 1})
		var rect [12]byte
		binary.BigEndian.PutUint16(rect[4:6], width)
		binary.BigEndian.PutUint16(rect[6:8], height)
		m.Write(rect[:])
		m.Write(bytes.Repeat([]byte{shade, 20, 30, 0}, width*height))
		_, err := secured.Write(m.Bytes())
		return err
	}
	done := make(chan struct{})
	defer close(done)
	go func() {
		for {
			select {
			case <-f.updates:
				select {
				case writes <- struct{}{}:
				default:
				}
			case <-done:
				return
			}
		}
	}()
	// Client messages arrive on one goroutine; updates are answered on another, as a server may.
	requests := make(chan bool, 64)
	readErr := make(chan error, 1)
	go func() { readErr <- f.readClient(secured, requests) }()
	full := false
	pendingIncremental := false
	for {
		select {
		case err := <-readErr:
			return err
		case incremental := <-requests:
			if !incremental {
				full = true
			} else {
				pendingIncremental = true
			}
		case <-writes:
			if pendingIncremental {
				pendingIncremental = false
				if err := sendRaw(); err != nil {
					return err
				}
			}
		}
		if full {
			full = false
			if err := sendRaw(); err != nil {
				return err
			}
		}
	}
}

func (f *fakeRFBTarget) readClient(conn io.Reader, requests chan<- bool) error {
	for {
		var kind [1]byte
		if _, err := io.ReadFull(conn, kind[:]); err != nil {
			return err
		}
		switch kind[0] {
		case 0:
			var rest [19]byte
			if _, err := io.ReadFull(conn, rest[:]); err != nil {
				return err
			}
		case 2:
			var hdr [3]byte
			if _, err := io.ReadFull(conn, hdr[:]); err != nil {
				return err
			}
			encodings := make([]byte, int(binary.BigEndian.Uint16(hdr[1:]))*4)
			if _, err := io.ReadFull(conn, encodings); err != nil {
				return err
			}
		case 3:
			var rest [9]byte
			if _, err := io.ReadFull(conn, rest[:]); err != nil {
				return err
			}
			requests <- rest[0] == 1
		case 4:
			var rest [7]byte
			if _, err := io.ReadFull(conn, rest[:]); err != nil {
				return err
			}
			if rest[0] == 1 {
				f.mu.Lock()
				keysym := binary.BigEndian.Uint32(rest[3:])
				f.keys[keysym] = true
				f.keyEvents = append(f.keyEvents, keysym)
				f.mu.Unlock()
			}
		case 5:
			var rest [5]byte
			if _, err := io.ReadFull(conn, rest[:]); err != nil {
				return err
			}
		default:
			return fmt.Errorf("unexpected client message %d", kind[0])
		}
	}
}

// -- what the proxy tells the audit, on its way to the real Audit Service --------------------------

type screenAuditSpy struct {
	URL    string
	mu     sync.Mutex
	events []string
	down   bool
}

// setDown makes the audit refuse what the screen proxy writes, until it is set back.
func (s *screenAuditSpy) setDown(down bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.down = down
}

func (s *screenAuditSpy) saw(action, sessionID string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, event := range s.events {
		if strings.Contains(event, `"`+action+`"`) && strings.Contains(event, sessionID) {
			return true
		}
	}
	return false
}

// startScreenAuditSpy serves under the Audit Service's own certificate, since the proxy accepts no
// other, and forwards under the proxy's: the real audit chain stays complete.
// startNoSecondFactor is answersNoSecondFactor under the Authentication Service's identity, for a scenario
// whose users have a second factor and whose administrator sets the policies without one.
func startNoSecondFactor(t *testing.T, p *testPKI) string {
	t.Helper()
	cert, err := tls.LoadX509KeyPair(pki.CertFile(p.dir, mtls.Authentication), pki.KeyFile(p.dir, mtls.Authentication))
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(answersNoSecondFactor))
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{cert}, ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: p.roots(), MinVersion: tls.VersionTLS13}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	return srv.URL
}

func startScreenAuditSpy(t *testing.T, p *testPKI, upstream string) *screenAuditSpy {
	t.Helper()
	cert, err := tls.LoadX509KeyPair(pki.CertFile(p.dir, mtls.AuditService), pki.KeyFile(p.dir, mtls.AuditService))
	if err != nil {
		t.Fatal(err)
	}
	forward := p.clientAs(t, mtls.RDPVNCProxy)
	spy := &screenAuditSpy{}
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		spy.mu.Lock()
		down := spy.down
		if !down {
			spy.events = append(spy.events, string(body))
		}
		spy.mu.Unlock()
		if down {
			http.Error(w, "audit down", http.StatusServiceUnavailable)
			return
		}
		req, err := http.NewRequest(r.Method, upstream+r.URL.RequestURI(), bytes.NewReader(body))
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		req.Header = r.Header.Clone()
		resp, err := forward.Do(req)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, resp.Body)
	}))
	srv.TLS = &tls.Config{Certificates: []tls.Certificate{cert}, ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: p.roots(), MinVersion: tls.VersionTLS13}
	srv.StartTLS()
	t.Cleanup(srv.Close)
	spy.URL = srv.URL
	return spy
}

// -- an S3 endpoint of the size the Video Recorder needs -------------------------------------------

type fakeObjectStore struct {
	URL     string
	mu      sync.Mutex
	objects map[string][]byte
}

func (s *fakeObjectStore) holds(plaintext []byte) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, object := range s.objects {
		if bytes.Contains(object, plaintext) {
			return true
		}
	}
	return false
}

func newFakeObjectStore(t *testing.T) *fakeObjectStore {
	t.Helper()
	store := &fakeObjectStore{objects: map[string][]byte{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := strings.TrimPrefix(r.URL.Path, "/")
		isBucket := !strings.Contains(strings.TrimSuffix(key, "/"), "/")
		switch {
		case r.URL.Query().Has("versioning"):
			w.Header().Set("Content-Type", "application/xml")
			_, _ = io.WriteString(w, `<VersioningConfiguration xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><Status>Enabled</Status></VersioningConfiguration>`)
		case r.URL.Query().Has("object-lock"):
			w.Header().Set("Content-Type", "application/xml")
			_, _ = io.WriteString(w, `<ObjectLockConfiguration xmlns="http://s3.amazonaws.com/doc/2006-03-01/"><ObjectLockEnabled>Enabled</ObjectLockEnabled><Rule><DefaultRetention><Mode>COMPLIANCE</Mode><Days>365</Days></DefaultRetention></Rule></ObjectLockConfiguration>`)
		case r.URL.Query().Has("location"):
			w.Header().Set("Content-Type", "application/xml")
			_, _ = io.WriteString(w, `<LocationConstraint xmlns="http://s3.amazonaws.com/doc/2006-03-01/"></LocationConstraint>`)
		case isBucket:
			w.WriteHeader(http.StatusOK)
		case r.Method == http.MethodPut:
			body, _ := io.ReadAll(r.Body)
			if strings.HasPrefix(r.Header.Get("X-Amz-Content-Sha256"), "STREAMING-") {
				body = decodeAWSChunked(t, body)
			}
			store.mu.Lock()
			store.objects[key] = body
			store.mu.Unlock()
			w.Header().Set("x-amz-version-id", "fake-version-1")
			w.Header().Set("ETag", `"`+hex.EncodeToString(sha256.New().Sum(body)[:16])+`"`)
		case r.Method == http.MethodGet || r.Method == http.MethodHead:
			store.mu.Lock()
			body, ok := store.objects[key]
			store.mu.Unlock()
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Header().Set("ETag", `"fake"`)
			w.Header().Set("Last-Modified", time.Now().UTC().Format(http.TimeFormat))
			w.Header().Set("Accept-Ranges", "bytes")
			http.ServeContent(w, r, "", time.Now(), bytes.NewReader(body))
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	t.Cleanup(srv.Close)
	store.URL = srv.URL
	return store
}

// decodeAWSChunked undoes the framing a signed S3 client puts around a body sent over plain HTTP:
// "<hex size>;chunk-signature=…\r\n<bytes>\r\n", until a chunk of size 0.
func decodeAWSChunked(t *testing.T, framed []byte) []byte {
	t.Helper()
	var out []byte
	for {
		line, rest, ok := bytes.Cut(framed, []byte("\r\n"))
		if !ok {
			t.Fatalf("aws-chunked: no chunk header in %d bytes", len(framed))
		}
		sizeField, _, _ := bytes.Cut(line, []byte(";"))
		size, err := strconv.ParseUint(string(sizeField), 16, 32)
		if err != nil || uint64(len(rest)) < size {
			t.Fatalf("aws-chunked: chunk header %q over %d bytes", line, len(rest))
		}
		if size == 0 {
			return out
		}
		out = append(out, rest[:size]...)
		framed = bytes.TrimPrefix(rest[size:], []byte("\r\n"))
	}
}
