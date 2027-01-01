// Package interfaces holds the SSH Proxy's two inbound surfaces: the real
// SSH listener (this file) that terminates client connections, and the
// HTTP implementation of ProxyControl (http.go) that the Session Broker
// calls to authorize a pending session.
package interfaces

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/openbastion/openbastion/pkg/agentlink"
	"github.com/openbastion/openbastion/pkg/cmdguard"
	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/pkg/targetdial"
	"github.com/openbastion/openbastion/services/proxy/ssh-proxy/internal/infrastructure"
	"github.com/openbastion/openbastion/services/proxy/ssh-proxy/internal/sshcodec"
)

// SSHServer accepts client connections and drives each one through
// pkg/proxycore.Listener. Only the connection ticket — presented as the
// SSH password — determines which pending session an incoming connection
// belongs to (ADR-0003: nothing here is a secret; the actual credential
// is fetched later, inside sshcodec.Codec.Relay, by pkg/proxycore).
var errClientClosedBeforeSession = errors.New("client closed connection before opening a session channel")

type SSHServer struct {
	HostSigner  ssh.Signer
	Pending     *infrastructure.PendingSessions
	Listener    *proxycore.Listener // owns credential fetch + purge + audit (docs/architecture/components.md)
	DialTimeout time.Duration
	// MaxBytesPerSecond bounds each session's bytes, each way (ADR-0172); 0 is no limit.
	MaxBytesPerSecond            int64
	WebTerminalMaxBytesPerSecond int64
	WebSFTPMaxBytesPerSecond     int64
	WebSFTPEnabled               bool
	// SFTPTransferAudit is mandatory for browser SFTP; missing audit means no file channel.
	SFTPTransferAudit sshcodec.BrowserSFTPTransferAuditor
	// TunnelAudit is mandatory for local forwarding: open audit is acknowledged before Accept.
	TunnelAudit    SSHTunnelAuditor
	TunnelResolver SSHTunnelResolver
	TunnelDialer   SSHTunnelDialer
	// CommandAudit is mandatory for a session under a command policy (ADR-0228).
	CommandAudit cmdguard.Auditor
	// CommandReviews is the Session Broker, for a policy that holds a line for another person.
	CommandReviews cmdguard.Reviewer
	// Targets opens every connection to a target, and holds the policy the tunnels follow without
	// its exceptions (ADR-0222). Nil is the strict default.
	Targets *targetdial.Dialer
	// Sites opens the connections to the targets of remote sites, through their agents (ADR-0250). Nil: no
	// session on such a target is accepted.
	Sites agentlink.SiteDialer
	// TargetAudit writes session.target_refused.
	TargetAudit  TargetRefusalAuditor
	tunnelMu     sync.Mutex
	tunnelStates map[string]*sessionTunnelState

	// SecretTyperReady registers the active SSH target input stream for the
	// authenticated session-control path (ADR-0097). It is deliberately a
	// callback: this listener does not expose an unauthenticated injection API.
	SecretTyperReady func(ctx context.Context, sessionID, protocol, targetHost, targetUser, site string, typer proxycore.SecretTyper, recorder proxycore.SecretInputRecorder) func()
}

// recordingRefusedMessage is what the operator reads when the recording policy
// ends or refuses their session. It is deliberately generic — no recorder
// address, no error text — and it says the one thing that matters: nothing
// unrecorded was sent to the target.
const recordingRefusedMessage = "\r\nopenbastion: session ended because recording is unavailable. " +
	"No command that could not be recorded was sent to the target.\r\n"

// sessionExpiredMessage is what the operator reads when the proxy cuts the
// session at the end of its allotted time.
const sessionExpiredMessage = "\r\nopenbastion: session ended because its time limit was reached.\r\n"

// sessionRevokedMessage is what the operator reads when the session is ended while
// they are connected (ADR-0018). It does not say who ended it.
const sessionRevokedMessage = "\r\nopenbastion: session ended because it was terminated.\r\n"

// proxyStoppingMessage is what the operator reads when this proxy is being stopped (ADR-0241 §17).
const proxyStoppingMessage = "\r\nopenbastion: the proxy is restarting; open the session again in a moment.\r\n"

// targetUnreachableMessage is all the operator reads when the target could not be connected to,
// refused address included (ADR-0222): the network's own words would tell a closed port from a
// filtered one. The cause is in the proxy's log, a refusal in the audit.
const targetUnreachableMessage = "\r\nopenbastion: target_unreachable: the target could not be reached. Report this to an administrator.\r\n"

// siteUnreachableMessage: the target was not even tried (ADR-0250), and the site's administrators can say why.
const siteUnreachableMessage = "\r\nopenbastion: site_unreachable: the site of this target cannot be reached for now: none of its agents answers. Report this to an administrator.\r\n"

// hostKeyMismatchMessage is what the operator reads when the target is not the one pinned
// (ADR-0039): the secret was not sent. The fingerprints are in the proxy's log and the audit.
const hostKeyMismatchMessage = "\r\nopenbastion: refused: the target did not present its pinned host key; nothing was sent to it. Report this to an administrator.\r\n"

// Serve accepts connections on ln until it errors or ctx is done.
func (s *SSHServer) Serve(ctx context.Context, ln net.Listener) error {
	go func() {
		<-ctx.Done()
		_ = ln.Close()
	}()
	for {
		conn, err := ln.Accept()
		if err != nil {
			select {
			case <-ctx.Done():
				return nil
			default:
				return err
			}
		}
		go s.handleConnection(ctx, conn)
	}
}

func (s *SSHServer) handleConnection(ctx context.Context, conn net.Conn) {
	defer conn.Close()

	var resolved *infrastructure.PendingSession
	config := &ssh.ServerConfig{
		PasswordCallback: func(meta ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
			ps, err := s.Pending.Consume(string(password))
			if err != nil {
				return nil, err
			}
			resolved = ps
			return &ssh.Permissions{}, nil
		},
	}
	config.AddHostKey(s.HostSigner)

	sshConn, chans, reqs, err := ssh.NewServerConn(conn, config)
	if err != nil {
		log.Printf("ssh-proxy: client handshake failed: %v", err)
		return
	}
	defer sshConn.Close()
	connCtx, cancelConn := context.WithCancel(ctx)
	defer cancelConn()
	// Shutdown and handler completion close the SSH transport, which in turn closes both
	// the optional session channel and every direct-tcpip channel on this connection.
	go func() {
		<-connCtx.Done()
		_ = sshConn.Close()
	}()
	go ssh.DiscardRequests(reqs)

	sessionChannels, tunnelChannels := dispatchClientChannels(chans)
	go s.serveTunnelChannels(connCtx, resolved, tunnelChannels)
	clientChannel, cleanup, shellRequested, starts, left, err := acceptSessionChannel(sessionChannels)
	if err != nil {
		if !errors.Is(err, errClientClosedBeforeSession) {
			log.Printf("ssh-proxy: %v", err)
		}
		return
	}
	defer cleanup()
	// Nothing is dialed, admitted or fetched before the client says what it runs.
	var started sessionStart
	select {
	case started = <-starts:
	case <-time.After(30 * time.Second):
		log.Printf("ssh-proxy: session %s: the client asked for no shell, sftp or scp in 30 s", resolved.SessionID)
		return
	case <-ctx.Done():
		return
	}

	var toClient io.Writer = clientChannel
	if started.mode != sshcodec.ModeShell {
		toClient = clientChannel.Stderr() // the standard output of a transfer carries its protocol (ADR-0246)
	}

	// A client that leaves does not leave a connection being opened behind it.
	go func() {
		_ = sshConn.Wait()
		cancelConn()
	}()
	targetConn, err := s.dialTarget(connCtx, resolved)
	if err != nil {
		tell(toClient, shellRequested, unreachableMessage(err))
		return
	}
	defer targetConn.Close()

	// The recording policy (ADR-0008) lives on the Listener, which owns the
	// session pipeline. Admission comes before the tap is built, because which
	// tap records this session depends on how it was admitted: an acknowledging
	// tap when the recorder is ready, a non-blocking one when a break-glass waiver
	// (ADR-0009) stands in for it. The decision is handed on to Serve, which would
	// otherwise ask again — and, for a waiver, audit it twice.
	admission, err := s.Listener.AdmitSession(ctx, resolved.SessionID, resolved.BreakGlass)
	if err != nil {
		log.Printf("ssh-proxy: session %s refused: %v", resolved.SessionID, err)
		tell(toClient, shellRequested, recordingRefusedMessage)
		return
	}
	if admission.Waived() {
		log.Printf("ssh-proxy: session %s runs under a BREAK-GLASS waiver: the Command Recorder is not ready, commands are recorded best-effort", resolved.SessionID)
	}
	recordingTap, err := s.Listener.Recording.NewTapFor(admission)
	if err != nil {
		log.Printf("ssh-proxy: session %s refused: %v", resolved.SessionID, err)
		tell(toClient, shellRequested, recordingRefusedMessage)
		return
	}

	meta := proxycore.SessionMetadata{
		SessionID:  resolved.SessionID,
		TargetHost: resolved.TargetHost,
		Site:       resolved.Site,
		ScopeToken: resolved.ScopeToken,
		ExpiresAt:  resolved.ExpiresAt,
		BreakGlass: resolved.BreakGlass,
		Admission:  admission,
	}
	var sessionRateLimiter *sshcodec.SessionRateLimiter
	if resolved.TunnelAllowed {
		sessionRateLimiter = s.acquireSessionRateLimiter(resolved.SessionID, resolved.ExpiresAt)
		if sessionRateLimiter != nil {
			defer s.releaseSessionRateLimiter(resolved.SessionID)
		}
	}
	codec := &sshcodec.Codec{
		TargetUser:          resolved.TargetUser,
		AccountID:           resolved.AccountID,
		SessionID:           resolved.SessionID,
		SecretInputRecorder: recordingTap,
		SecretTyperReady:    s.SecretTyperReady,
		Recorder:            recordingTap,
		// The target's output feeds the tap's secret-prompt detection, so a
		// sudo password typed next is recorded as redacted, not in the clear.
		OutputObserver: recordingTap.Output(),
		DialTimeout:    s.DialTimeout,
		// The session's throughput, each way (ADR-0172).
		MaxBytesPerSecond:  s.MaxBytesPerSecond,
		SessionRateLimiter: sessionRateLimiter,
		// The address the session names: it must be the Vault's for this secret (ADR-0039).
		TargetHost: resolved.TargetHost,
		Site:       resolved.Site,
		// SFTP and SCP: each transfer recorded before it is relayed (ADR-0038).
		Mode: started.mode,
		SCP:  started.scp,
		// rsync: recorded before the target starts it, and when it ends (ADR-0082).
		Rsync:  started.rsync,
		Events: recordingTap,
		// What the operator types, judged before it runs (ADR-0228).
		Commands:     s.commandPolicy(resolved),
		OperatorLeft: left,
		Explain:      explain,
	}

	defer s.Listener.Live.Hold()() // until the operator is told why it ended
	if err := s.Listener.Serve(ctx, meta, codec, clientChannel, targetConn); err != nil {
		log.Printf("ssh-proxy: session %s: %v", meta.SessionID, err)
		if message := explain(err); message != "" {
			tell(toClient, shellRequested, message)
		}
	}
}

// explain is what the person at the client reads of what ended the session; "" when there is nothing to say.
func explain(err error) string {
	for _, known := range []struct {
		err     error
		message string
	}{
		{proxycore.ErrRecordingUnavailable, recordingRefusedMessage},
		{proxycore.ErrSessionExpired, sessionExpiredMessage},
		{proxycore.ErrSessionRevoked, sessionRevokedMessage},
		{proxycore.ErrProxyStopping, proxyStoppingMessage},
		{proxycore.ErrHostKeyMismatch, hostKeyMismatchMessage},
	} {
		if errors.Is(err, known.err) {
			return known.message
		}
	}
	return ""
}

// commandPolicy is the command policy of a session, as its ticket froze it (ADR-0228).
func (s *SSHServer) commandPolicy(pending *infrastructure.PendingSession) cmdguard.Policy {
	return cmdguard.Policy{Policy: pending.CommandPolicy, Audit: s.CommandAudit, ActorID: pending.ActorID, Reviews: s.CommandReviews}
}

// tell writes a message to the operator, once they have asked for a shell.
// A refusal comes fast — the recorder is checked before anything else — and
// an SSH client that is still negotiating its pty and shell when the channel
// is closed sees "connection closed" and never the reason. So wait (briefly:
// a client that never asks for a shell is not owed the wait) for the shell
// request, then write.
func tell(ch io.Writer, shellRequested <-chan struct{}, msg string) {
	select {
	case <-shellRequested:
	case <-time.After(2 * time.Second):
	}
	fmt.Fprint(ch, msg)
}

// sessionStart is what the client asked its session channel to run (ADR-0038).
type sessionStart struct {
	mode  sshcodec.Mode
	scp   sshcodec.SCPCommand
	rsync sshcodec.RsyncCommand
}

// dispatchClientChannels separates interactive session channels from explicitly supported
// direct-tcpip channels. Unknown channel types and a second session channel are refused.
func dispatchClientChannels(channels <-chan ssh.NewChannel) (<-chan ssh.NewChannel, <-chan ssh.NewChannel) {
	sessions := make(chan ssh.NewChannel, 1)
	tunnels := make(chan ssh.NewChannel, maxSSHTunnelChannels)
	go func() {
		defer close(sessions)
		defer close(tunnels)
		sessionSeen := false
		for ch := range channels {
			switch ch.ChannelType() {
			case "session":
				if sessionSeen {
					_ = ch.Reject(ssh.Prohibited, "only one session channel is supported")
					continue
				}
				sessionSeen = true
				sessions <- ch
			case "direct-tcpip":
				select {
				case tunnels <- ch:
				default:
					_ = ch.Reject(ssh.ResourceShortage, "too many pending forwarded channels")
				}
			default:
				_ = ch.Reject(ssh.UnknownChannelType, "channel type is not supported")
			}
		}
	}()
	return sessions, tunnels
}

// acceptSessionChannel accepts the first "session"-type channel the client opens and answers
// its requests: pty-req, env and window-change are taken; the first of shell, the "sftp"
// subsystem, an exec of exactly a legacy scp sink or source (sshcodec.ParseSCPCommand), or an
// exec of the server side of rsync in the grammar of ADR-0082 (sshcodec.ParseRsyncCommand)
// starts the session — anything else (another command, another subsystem) is refused, as
// before ADR-0038.
//
// The returned start channel delivers what was asked, once; shellRequested is closed then too
// (tell waits on it). The last channel is closed once the client's channel is.
func acceptSessionChannel(chans <-chan ssh.NewChannel) (ssh.Channel, func(), <-chan struct{}, <-chan sessionStart, <-chan struct{}, error) {
	for newCh := range chans {
		ch, requests, err := newCh.Accept()
		if err != nil {
			return nil, nil, nil, nil, nil, fmt.Errorf("accepting session channel: %w", err)
		}
		shellRequested := make(chan struct{})
		start := make(chan sessionStart, 1)
		var once sync.Once
		begin := func(s sessionStart) bool {
			started := false
			once.Do(func() {
				start <- s
				started = true
			})
			return started
		}
		closed := make(chan struct{})
		go func() {
			defer close(closed) // the requests of a channel end with it
			for req := range requests {
				ok := false
				started := false
				switch req.Type {
				case "pty-req", "env", "window-change":
					ok = true
				case "shell":
					started = begin(sessionStart{mode: sshcodec.ModeShell})
					ok = started
				case "subsystem":
					var p struct{ Name string }
					if ssh.Unmarshal(req.Payload, &p) == nil && p.Name == "sftp" {
						started = begin(sessionStart{mode: sshcodec.ModeSFTP})
						ok = started
					}
				case "exec":
					var p struct{ Command string }
					if ssh.Unmarshal(req.Payload, &p) == nil {
						if c, accepted := sshcodec.ParseSCPCommand(p.Command); accepted {
							started = begin(sessionStart{mode: sshcodec.ModeSCP, scp: c})
							ok = started
						} else if r, accepted := sshcodec.ParseRsyncCommand(p.Command); accepted {
							started = begin(sessionStart{mode: sshcodec.ModeRsync, rsync: r})
							ok = started
						}
					}
				}
				if req.WantReply {
					_ = req.Reply(ok, nil)
				}
				// Do not let session handling close the channel or write a refusal
				// before the client has received the reply to its start request.
				if started {
					close(shellRequested)
				}
			}
		}()
		return ch, func() { _ = ch.Close() }, shellRequested, start, closed, nil
	}
	return nil, nil, nil, nil, nil, errClientClosedBeforeSession
}
