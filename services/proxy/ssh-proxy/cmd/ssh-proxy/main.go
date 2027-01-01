// Command ssh-proxy runs the SSH Proxy (docs/architecture/system-overview.md) — the first proxy
// with a real protocol implementation, using golang.org/x/crypto/ssh (see
// /NOTES_SANDBOX.md for how it's fetched in this build sandbox).
package main

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"log"
	"net"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/openbastion/openbastion/pkg/agentlink"
	"github.com/openbastion/openbastion/pkg/buildinfo"
	"github.com/openbastion/openbastion/pkg/cmdguard"
	"github.com/openbastion/openbastion/pkg/command"
	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/pkg/processsecurity"
	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/pkg/sftpstream"
	"github.com/openbastion/openbastion/pkg/targetdial"
	"github.com/openbastion/openbastion/pkg/terminalstream"
	"github.com/openbastion/openbastion/services/proxy/ssh-proxy/internal/infrastructure"
	"github.com/openbastion/openbastion/services/proxy/ssh-proxy/internal/interfaces"
	"github.com/openbastion/openbastion/services/proxy/ssh-proxy/internal/sshcodec"
)

func mustEnv(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func runService() {
	if err := processsecurity.HardenSecretProcess(); err != nil {
		log.Fatalf("ssh-proxy: secret-process hardening: %v", err)
	}
	// The version it was built as (ADR-0063): the first line of its log.
	log.Printf("ssh-proxy %s", buildinfo.String())
	// Mutual TLS is required unless INTERNAL_TLS=disabled (ADR-0010).
	rt, err := mtls.Setup(mtls.SSHProxy)
	if err != nil {
		log.Fatalf("%v", err)
	}

	sshPort := mustEnv("SSH_PORT", "2222")
	// The address operators reach THIS instance at (ADR-0046): a ticket is good here and nowhere
	// else, so with several instances each says its own. Read first: a wrong one stops the proxy
	// before anything else is done.
	endpoint := publicEndpoint(sshPort)
	listen, err := rt.ListenFromEnv("8085")
	if err != nil {
		log.Fatalf("%v", err)
	}
	vaultURL := mustEnv("VAULT_URL", rt.DefaultAddress(mtls.PasswordVault, "127.0.0.1:8081"))
	auditURL := mustEnv("AUDIT_URL", rt.DefaultAddress(mtls.AuditService, "127.0.0.1:8082"))
	// Asked for the review of a command line, and for nothing else (ADR-0228 (c)).
	brokerURL := mustEnv("SESSION_BROKER_URL", rt.DefaultAddress(mtls.SessionBroker, "127.0.0.1:8084"))
	proxyID := mustEnv("PROXY_SERVICE_ID", mtls.SSHProxy)
	if rt.Enabled() && proxyID != mtls.SSHProxy {
		// Under mutual TLS the Vault takes this proxy's identity from its
		// certificate; a different name here could only ever be refused.
		log.Fatalf("ssh-proxy: PROXY_SERVICE_ID=%q, but the identity of this proxy is its certificate's, %q — remove PROXY_SERVICE_ID", proxyID, mtls.SSHProxy)
	}
	// Where captured commands go.
	recorderURL := os.Getenv("RECORDER_URL")

	// What happens to a session that cannot be recorded (ADR-0008). Required
	// is the default and refuses such sessions; it needs RECORDER_URL, and the
	// proxy will not start without it — a proxy that cannot record must not be
	// one that quietly accepts sessions. best-effort must be asked for by name.
	policy, err := proxycore.ParseRecordingPolicy(os.Getenv("RECORDING_POLICY"))
	if err != nil {
		log.Fatalf("ssh-proxy: RECORDING_POLICY: %v", err)
	}
	if policy == proxycore.RecordingRequired && recorderURL == "" {
		log.Fatalf("ssh-proxy: RECORDING_POLICY is %q (the default), which refuses sessions it cannot record, but RECORDER_URL is not set — "+
			"refusing to start. Set RECORDER_URL, or set RECORDING_POLICY=best-effort to run without recording (development only)", policy)
	}

	// Break-glass (ADR-0009): a recording waiver for a session the Session Broker
	// authorised, usable only while the recorder is not ready. Off unless asked
	// for by name, and meaningless without the required policy — best-effort
	// already runs unrecorded sessions, for everyone.
	breakGlass := os.Getenv("BREAKGLASS_ENABLED") == "true"
	if breakGlass && policy != proxycore.RecordingRequired {
		log.Printf("ssh-proxy: BREAKGLASS_ENABLED is ignored under RECORDING_POLICY=%s", policy)
		breakGlass = false
	}

	// MVP: an ephemeral host key generated at process start. Production
	// needs a persisted, rotated identity (docs/security/network-security.md) — this is a
	// deliberate simplification, not an oversight.
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		log.Fatalf("generating host key: %v", err)
	}
	hostSigner, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		log.Fatalf("host signer: %v", err)
	}

	// Each client is pinned to the identity of the one service it calls: the
	// proxy only ever sends a scope token to the Vault, and commands to the recorder.
	upstream := func(address, service string) mtls.Upstream {
		u, err := rt.Upstream(service, address)
		if err != nil {
			log.Fatalf("ssh-proxy: %v", err)
		}
		return u
	}
	vault, audit := upstream(vaultURL, mtls.PasswordVault), upstream(auditURL, mtls.AuditService)
	broker := upstream(brokerURL, mtls.SessionBroker)
	vaultClient := &infrastructure.VaultCredentialHTTPClient{BaseURL: vault.BaseURL, Client: vault.Client, SSHCertificates: true}
	auditClient := &infrastructure.AuditHTTPClient{BaseURL: audit.BaseURL, Client: audit.Client}
	var commandRecorder mtls.Upstream
	if recorderURL != "" {
		commandRecorder = upstream(recorderURL, mtls.CommandRecorder)
	}
	fetcher := proxycore.NewCredentialFetcher(vaultClient, proxyID)
	terminator := proxycore.NewTerminator(auditClient)
	listener := proxycore.NewListener(fetcher, terminator)

	pending := infrastructure.NewPendingSessions()

	// The throughput of each session, each way (ADR-0172): absent or 0, no limit; a value written
	// wrong stops the proxy rather than becoming no limit.
	maxBytesPerSecond, err := sshcodec.ParseSessionRate(os.Getenv("SSH_SESSION_MAX_BYTES_PER_SECOND"))
	if err != nil {
		log.Fatalf("ssh-proxy: %v — refusing to start", err)
	}
	if maxBytesPerSecond > 0 {
		log.Printf("ssh-proxy: each session is bounded to %d bytes/s each way (SSH_SESSION_MAX_BYTES_PER_SECOND)", maxBytesPerSecond)
	} else {
		log.Printf("ssh-proxy: no limit on a session's throughput (SSH_SESSION_MAX_BYTES_PER_SECOND unset)")
	}

	secretInputs := infrastructure.NewSecretInputRegistry()
	webTerminalRate, err := terminalstream.ParseWebTerminalRate(os.Getenv("SSH_WEB_TERMINAL_MAX_BYTES_PER_SECOND"))
	if err != nil {
		log.Fatalf("ssh-proxy: %v — refusing to start", err)
	}
	webSFTPRate, err := sftpstream.ParseMaxBytesPerSecond(os.Getenv("SSH_WEB_SFTP_MAX_BYTES_PER_SECOND"))
	if err != nil {
		log.Fatalf("ssh-proxy: %v — refusing to start", err)
	}
	webSFTPEnabled, err := browserSSHSFTPEnabled(os.Getenv("SSH_WEB_SFTP_ENABLED"))
	if err != nil {
		log.Fatalf("ssh-proxy: %v — refusing to start", err)
	}
	log.Printf("ssh-proxy: web terminal is bounded to %d bytes/s each way per attach", webTerminalRate)
	if webSFTPEnabled {
		log.Printf("ssh-proxy: browser SFTP is enabled; per-account direction grants and %d bytes/s per attach are enforced", webSFTPRate)
	} else {
		log.Printf("ssh-proxy: browser SFTP is disabled (SSH_WEB_SFTP_ENABLED=false)")
	}
	// The addresses a target may have (ADR-0222): a value it cannot read stops the proxy.
	targetPolicy, err := targetdial.PolicyFromEnv(os.Getenv)
	if err != nil {
		log.Fatalf("ssh-proxy: %v — refusing to start", err)
	}
	log.Printf("ssh-proxy: target addresses: exceptions %s (TARGET_ALLOWED_CIDRS), also refused %s (TARGET_DENIED_CIDRS), services of the cluster %s (TARGET_CLUSTER_SERVICES)", targetPolicy.Allowed(), targetPolicy.Denied(), targetPolicy.Services())
	drain, err := proxycore.ParseDrain(os.Getenv(proxycore.DrainVariable))
	if err != nil {
		log.Fatalf("ssh-proxy: %v", err)
	}
	ln, err := net.Listen("tcp", ":"+sshPort)
	if err != nil {
		log.Fatalf("ssh listen: %v", err)
	}

	server := &interfaces.SSHServer{
		WebTerminalMaxBytesPerSecond: webTerminalRate,
		WebSFTPMaxBytesPerSecond:     webSFTPRate,
		WebSFTPEnabled:               webSFTPEnabled,
		SFTPTransferAudit:            auditClient,
		TunnelAudit:                  auditClient,
		CommandAudit:                 auditClient,
		CommandReviews:               &cmdguard.ReviewClient{BaseURL: broker.BaseURL, Client: broker.Client},
		Targets:                      &targetdial.Dialer{Policy: targetPolicy, Timeout: 10 * time.Second},
		TargetAudit:                  auditClient,
		HostSigner:                   hostSigner,
		Pending:                      pending,
		Listener:                     listener,
		DialTimeout:                  10 * time.Second,
		MaxBytesPerSecond:            maxBytesPerSecond,
		SecretTyperReady:             secretInputs.Register,
	}

	// The agents of remote sites (ADR-0250): unset, no session on such a target is accepted here.
	if address := os.Getenv("AGENT_CONTROL_URL"); address != "" {
		if _, err := rt.Origin(mtls.Peer{URL: address, Service: mtls.AgentControl}); err != nil {
			log.Fatalf("ssh-proxy: AGENT_CONTROL_URL: %v — refusing to start", err)
		}
		server.Sites = &agentlink.Dialer{Runtime: rt, Address: address}
		log.Printf("ssh-proxy: the targets of remote sites are reached through agent-control at %s", address)
	}

	var asyncRecorder *infrastructure.AsyncRecorder
	switch policy {
	case proxycore.RecordingRequired:
		// Each command line is acknowledged by the Command Recorder BEFORE it
		// is passed on to the target; a session is refused when the recorder
		// is not ready. See proxycore.RecordingConfig and ADR-0008.
		recorder := &infrastructure.CommandRecorderHTTPClient{BaseURL: commandRecorder.BaseURL, Client: commandRecorder.Client}
		listener.Recording = proxycore.RecordingConfig{
			Policy: proxycore.RecordingRequired,
			Strict: &infrastructure.SyncRecorder{Sender: recorder},
			Gate:   recorder,
		}
		log.Printf("ssh-proxy: recording policy REQUIRED — sessions are refused when the Command Recorder cannot take them, " +
			"and a command is sent to the target only after it has been recorded")
		if breakGlass {
			// What a waived session's commands go to: sent without being waited
			// for, so an emergency session is never stalled by the recorder
			// that is, by definition, in trouble.
			asyncRecorder = infrastructure.NewAsyncRecorder(&infrastructure.CommandRecorderHTTPClient{BaseURL: commandRecorder.BaseURL, Client: commandRecorder.Client}, 1024, 100)
			listener.Recording.Sink = asyncRecorder
			listener.Recording.BreakGlass = true
			log.Printf("ssh-proxy: BREAK-GLASS ENABLED — a session the Session Broker authorised for break-glass runs even when the " +
				"Command Recorder is NOT ready, with commands recorded best-effort. Every such session is audited (session.breakglass)")
		}
	default:
		// Commands are sent to the Command Recorder asynchronously, in
		// batches, so a slow or unreachable recorder can never stall a live
		// session — see infrastructure.AsyncRecorder, including what that costs.
		log.Printf("ssh-proxy: recording policy BEST-EFFORT — a session whose commands cannot be recorded CONTINUES, and those commands are lost. Not for production")
		listener.Recording = proxycore.RecordingConfig{Policy: proxycore.RecordingBestEffort, Sink: infrastructure.StdoutRecorder{}}
		if recorderURL != "" {
			asyncRecorder = infrastructure.NewAsyncRecorder(&infrastructure.CommandRecorderHTTPClient{BaseURL: commandRecorder.BaseURL, Client: commandRecorder.Client}, 1024, 100)
			listener.Recording.Sink = asyncRecorder
		} else {
			log.Printf("ssh-proxy: RECORDER_URL not set — captured commands are only logged, NOT recorded for replay")
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go targetPolicy.Announce(ctx, auditClient.AuditTargetPolicy, func(format string, args ...any) { log.Printf("ssh-proxy: "+format, args...) })

	go func() {
		log.Printf("ssh-proxy: SSH listener on :%s", sshPort)
		if err := server.Serve(ctx, ln); err != nil {
			log.Printf("ssh-proxy: SSH server stopped: %v", err)
		}
	}()

	log.Printf("ssh-proxy: tickets issued here send the operator to %s (SSH_PUBLIC_ENDPOINT)", endpoint)
	httpServer := interfaces.NewHTTPServer(pending, endpoint)
	httpServer.SSH = server
	httpServer.SecretInputs = secretInputs
	// A secret typed into a session is a stored one: this client asks for no certificate (ADR-0226).
	httpServer.Fetcher = proxycore.NewCredentialFetcher(&infrastructure.VaultCredentialHTTPClient{BaseURL: vault.BaseURL, Client: vault.Client}, proxyID)
	httpServer.SecretAuditor = auditClient
	httpServer.Admit = listener.Probe // refuse before issuing a ticket, not after
	// The same registry as the listener's: the route that revokes a session and the
	// pipeline that serves it must talk about the same connections (ADR-0018).
	httpServer.Live = listener.Live
	log.Printf("ssh-proxy: internal API on %s (HTTP/JSON — see /NOTES_SANDBOX.md)", listen)
	log.Printf("  -> vault: %s", vaultURL)
	log.Printf("  -> audit: %s", auditURL)
	log.Printf("  -> session-broker: %s", brokerURL)
	if recorderURL != "" {
		log.Printf("  -> command-recorder: %s", recorderURL)
	}

	go func() {
		log.Fatal(rt.ListenAndServe(listen, httpServer.Routes(), interfaces.CallerRules()))
	}()

	// On SIGTERM/SIGINT (a rolling update, say) flush what is still queued,
	// so the last commands of live sessions are not lost with the process.
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop
	// The internal API goes on: the Broker's terminations do not wait for the drain (ADR-0241 §17).
	listener.Live.DrainUntilSignalled(drain, func(format string, args ...any) { log.Printf("ssh-proxy: "+format, args...) })
	if left := listener.Live.CutRemaining(); left > 0 {
		log.Printf("ssh-proxy: %d session(s) had not ended when the proxy left", left)
	}
	cancel()
	if asyncRecorder != nil {
		flushCtx, flushCancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer flushCancel()
		if err := asyncRecorder.Close(flushCtx); err != nil {
			log.Printf("ssh-proxy: could not flush recorded commands before exit: %v (%d lost in total)", err, asyncRecorder.Dropped())
		}
	}
}

// publicEndpoint reads SSH_PUBLIC_ENDPOINT, host:port with a port from 1 to 65535; absent, the
// loopback address of the SSH listener, as before ADR-0046. Anything else stops the proxy: an
// operator sent to an address that is not this instance holds a ticket that opens nothing.
func publicEndpoint(sshPort string) string {
	v := os.Getenv("SSH_PUBLIC_ENDPOINT")
	if v == "" {
		return "127.0.0.1:" + sshPort
	}
	host, port, err := net.SplitHostPort(v)
	n, perr := strconv.Atoi(port)
	if err != nil || host == "" || perr != nil || n < 1 || n > 65535 {
		log.Fatalf("ssh-proxy: SSH_PUBLIC_ENDPOINT must be host:port (the address operators reach this instance at), got %q — refusing to start", v)
	}
	return v
}

// main dispatches version before entering the proxy lifecycle.
func main() {
	root := command.NewServiceCommand("ssh-proxy", runService)
	// The healthcheck of the distroless image (deploy/docker-compose): probe the running service
	// under its own identity, so dependent services can wait for readiness.
	root.AddCommand(command.NewProbeCommand(func(ctx context.Context, port int, path string) error {
		return mtls.ProbeSelf(ctx, mtls.SSHProxy, port, path)
	}))
	if err := root.Execute(); err != nil {
		log.Fatalf("ssh-proxy: %v", err)
	}
}

func browserSSHSFTPEnabled(value string) (bool, error) {
	switch value {
	case "", "false":
		return false, nil
	case "true":
		return true, nil
	default:
		return false, fmt.Errorf("SSH_WEB_SFTP_ENABLED must be true or false")
	}
}
