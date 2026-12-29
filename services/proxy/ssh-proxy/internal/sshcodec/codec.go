// Package sshcodec implements proxycore.Codec for SSH — the first real
// protocol implementation in OpenBastion, using the actual
// golang.org/x/crypto/ssh package (see go.mod and /NOTES_SANDBOX.md for
// how it's fetched in this build sandbox).
//
// By the time Relay is called, the server-side SSH handshake with the
// client has ALREADY happened — see ../interfaces/server.go — because
// resolving which pending session an incoming TCP connection belongs to
// requires completing that handshake (the connection ticket is presented
// as the SSH password). client is therefore an already-open ssh.Channel
// (which satisfies io.ReadWriter), not a raw net.Conn. target, by
// contrast, is a freshly dialed net.Conn to the privileged account's
// host — Relay performs the SSH CLIENT handshake to it itself, using the
// credential that pkg/proxycore.Listener fetched immediately before
// calling Relay (ADR-0003: this is the only place in ssh-proxy that ever
// sees the credential's plaintext).
package sshcodec

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"time"
	"unicode/utf8"

	"golang.org/x/crypto/ssh"

	"github.com/openbastion/openbastion/pkg/hostkey"
	"github.com/openbastion/openbastion/pkg/hostkey/sshcert"
	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/pkg/terminalstream"
)

// TerminalResize is a size the operator's terminal asks for.
type TerminalResize = terminalstream.Resize

type terminalResizeSource interface{ TerminalResizes() <-chan TerminalResize }

// Codec relays one interactive SSH shell session. A new Codec is
// constructed per connection by the connection handler, once the
// connection ticket has resolved which target/account it belongs to.
type Codec struct {
	// OnReady is called only after the target SSH shell and PTY are established.
	// It lets the internal WebSocket peer acknowledge readiness without exposing
	// a partially initialized session to the Gateway.
	OnReady func()

	// TargetUser is the account username to authenticate as on the
	// target — privileged_accounts.username (docs/architecture/data-architecture.md
	// §3) and proto/proxy/v1/proxy_control.proto's
	// EstablishSessionRequest.target_user, both added after this codec
	// first needed the value and had nowhere formal to carry it; see
	// NOTES_SANDBOX.md. The connection handler threads it through from
	// EstablishSessionRequest in ../interfaces/http.go.
	TargetUser string

	// Recorder receives everything the client types, for command capture
	// (docs/architecture/system-overview.md's Command Recorder). May be nil, in which case nothing is
	// captured — the relay itself never depends on it.
	Recorder io.Writer

	// Commands is the command policy of the account (ADR-0228), applied to an interactive shell; the
	// zero value changes nothing. With a policy, Recorder must be the Recording Tap: a line is judged
	// once it is recorded.
	Commands CommandPolicy

	// OutputObserver receives everything the target sends back, so the
	// Recorder side can tell when the target is asking for a secret (sudo,
	// su, ssh prompts) and avoid storing what the operator types next —
	// proxycore.RecordingTap.Output is the implementation. May be nil. It
	// only ever observes: what is relayed to the client is unchanged, and
	// it must never fail or block.
	OutputObserver io.Writer

	// DialTimeout bounds the SSH handshake to the target. Zero means
	// ssh.ClientConfig's own default (no timeout), which is not what we
	// want in production — cmd/ssh-proxy sets this explicitly.
	DialTimeout time.Duration

	// TargetHost is the address the session names (from the Broker): it must be the one the
	// Vault gave the secret for (ADR-0039). Empty: not compared.
	TargetHost string

	// AccountID is the account of the session (from the Broker): a certificate must name it, and it
	// alone (ADR-0226).
	AccountID string

	// Mode is what the client asked for on its session channel (ADR-0038): an interactive
	// shell (the zero value), the SFTP subsystem, or a legacy scp sink or source (SCP).
	Mode Mode
	// BrowserSFTP enables the stricter allowlist, quotas and correlated audit
	// records used only by the browser SFTP transport (ADR-0202).
	BrowserSFTP                bool
	BrowserSFTPUploadEnabled   bool
	BrowserSFTPDownloadEnabled bool
	SCP                        SCPCommand
	Rsync                      RsyncCommand // ModeRsync: the accepted rsync server command (ADR-0082)

	// MaxBytesPerSecond bounds the session's bytes, each way, in every mode (ADR-0172); 0 is no
	// limit. When set, the limit is recorded once, before anything is relayed.
	MaxBytesPerSecond int64
	// SessionRateLimiter, when provided by SSHServer, shares the configured rate buckets with
	// direct-tcpip channels for the same session (ADR-0204).
	SessionRateLimiter *SessionRateLimiter
	// Events records the transfers of an SFTP or SCP session before they are relayed;
	// required for those modes.
	Events EventRecorder

	// SessionID and SecretTyperReady expose the active target input stream to the
	// proxy's authenticated session-control path (ADR-0097). The callback is
	// invoked only after the target shell is ready and must return a cleanup
	// function that removes the live session registration.
	SessionID           string
	SecretInputRecorder proxycore.SecretInputRecorder
	SecretTyperReady    func(ctx context.Context, sessionID, protocol, targetHost, targetUser string, typer proxycore.SecretTyper, recorder proxycore.SecretInputRecorder) func()
}

// Mode is the kind of session relayed.
type Mode int

const (
	ModeShell Mode = iota
	ModeSFTP
	ModeSCP
	ModeRsync // the server side of rsync's remote mode (ADR-0082)
)

// targetAuth is the one way credential opens the target: its password, or its certificate and the key
// made for this session (ADR-0226). Never both, never one for the other.
func (c *Codec) targetAuth(credential *proxycore.Credential) (ssh.AuthMethod, error) {
	material := credential.Material()
	switch credential.Type {
	case "password":
		// x/crypto/ssh accepts passwords as strings. Build that immutable copy only
		// when the authentication callback runs, then drop the callback and purge the
		// byte buffer immediately after the target handshake (ADR-0003).
		return ssh.PasswordCallback(func() (string, error) { return string(material), nil }), nil
	case sshcert.CredentialType:
		private := credential.PrivateKey()
		if len(private) != ed25519.PrivateKeySize {
			return nil, fmt.Errorf("sshcodec: a certificate without its key")
		}
		signer, err := ssh.NewSignerFromKey(ed25519.PrivateKey(private))
		if err != nil {
			return nil, fmt.Errorf("sshcodec: the key of the certificate: %w", err)
		}
		principal, err := sshcert.Principal(c.AccountID)
		if err != nil {
			return nil, fmt.Errorf("sshcodec: the account of the session: %w", err)
		}
		cert, err := sshcert.Parse(string(material), signer.PublicKey(), principal)
		if err != nil {
			return nil, fmt.Errorf("sshcodec: the certificate of the session: %w", err)
		}
		certified, err := ssh.NewCertSigner(cert, signer)
		if err != nil {
			return nil, fmt.Errorf("sshcodec: the certificate of the session: %w", err)
		}
		return ssh.PublicKeys(certified), nil
	default:
		return nil, fmt.Errorf("sshcodec: a credential of type %q does not open an SSH target", credential.Type)
	}
}

// Relay implements proxycore.Codec.
func (c *Codec) Relay(ctx context.Context, client, target io.ReadWriter, credential *proxycore.Credential) error {
	if credential == nil {
		return fmt.Errorf("sshcodec: missing credential")
	}
	defer credential.Purge()
	targetConn, ok := target.(net.Conn)
	if !ok {
		return fmt.Errorf("sshcodec: target must be a net.Conn, got %T", target)
	}

	// A session that is cut (revoked, ADR-0018) or that runs out of time closes its
	// connection to the target at once — in the middle of the handshake too, which
	// has no context of its own — instead of finishing a login nobody may use.
	stopCut := context.AfterFunc(ctx, func() { _ = targetConn.Close() })
	defer stopCut()

	// The target must present the host key the Vault pinned for this secret (ADR-0039), and
	// be the target the Vault gave it for: otherwise not one byte of the secret is sent.
	trust, err := pinnedTrust(credential)
	if err != nil {
		return err
	}
	if credential.TargetHost != "" && c.TargetHost != "" && credential.TargetHost != c.TargetHost {
		return fmt.Errorf("%w: the session names %s, the Vault gave the secret for %s", ErrHostKeyMismatch, c.TargetHost, credential.TargetHost)
	}
	auth, err := c.targetAuth(credential)
	if err != nil {
		return err
	}
	clientConfig := &ssh.ClientConfig{User: c.TargetUser, Auth: []ssh.AuthMethod{auth}, Timeout: c.DialTimeout}
	// The pinned key, or a certificate of the pinned authority for its name (ADR-0048); every
	// refusal is an ErrHostKeyMismatch, and nothing is sent.
	trust.Configure(clientConfig, nil)
	verify := clientConfig.HostKeyCallback
	clientConfig.HostKeyCallback = func(hostname string, remote net.Addr, key ssh.PublicKey) error {
		if err := verify(hostname, remote, key); err != nil {
			return fmt.Errorf("%w: %v", ErrHostKeyMismatch, err)
		}
		return nil
	}

	targetSSHConn, chans, reqs, err := ssh.NewClientConn(targetConn, targetConn.RemoteAddr().String(), clientConfig)
	credential.Purge()
	auth, clientConfig.Auth = nil, nil
	if err != nil {
		return fmt.Errorf("target ssh handshake as %q: %w", c.TargetUser, err)
	}
	targetClient := ssh.NewClient(targetSSHConn, chans, reqs)
	defer targetClient.Close()

	session, err := targetClient.NewSession()
	if err != nil {
		return fmt.Errorf("target session: %w", err)
	}
	defer session.Close()

	if c.MaxBytesPerSecond > 0 {
		// Said once, before a byte is relayed: an auditor reads why a transfer took the time it
		// did. Not recorded, the session does not start (ADR-0172 § 4, ADR-0008).
		if c.Events == nil {
			return fmt.Errorf("sshcodec: a rate-limited session needs an event recorder")
		}
		if err := c.Events.RecordEvent(ctx, rateLimitLine(c.MaxBytesPerSecond)); err != nil {
			return fmt.Errorf("sshcodec: the session's rate limit was not recorded: %w", err)
		}
		if c.SessionRateLimiter != nil {
			if channel, ok := client.(ssh.Channel); ok {
				client = c.SessionRateLimiter.LimitChannel(ctx, channel)
			} else {
				client = limitClient(ctx, client, c.MaxBytesPerSecond)
			}
		} else {
			client = limitClient(ctx, client, c.MaxBytesPerSecond)
		}
	}

	if c.Mode == ModeSFTP || c.Mode == ModeSCP || c.Mode == ModeRsync {
		return c.relayTransfer(ctx, client, session)
	}

	toOperator := &syncWriter{w: client}
	guardCtx, endGuard := context.WithCancel(ctx)
	defer endGuard()
	guard, err := c.newCommandGuard(guardCtx, toOperator)
	if err != nil {
		return err
	}
	if err := session.RequestPty("xterm", 80, 40, ssh.TerminalModes{}); err != nil {
		return fmt.Errorf("target pty request: %w", err)
	}
	stdin, err := session.StdinPipe()
	if err != nil {
		return fmt.Errorf("target stdin pipe: %w", err)
	}
	stdout, err := session.StdoutPipe()
	if err != nil {
		return fmt.Errorf("target stdout pipe: %w", err)
	}
	if err := session.Shell(); err != nil {
		return fmt.Errorf("target shell: %w", err)
	}
	if c.OnReady != nil {
		c.OnReady()
	}
	if source, ok := client.(terminalResizeSource); ok {
		go func() {
			for {
				select {
				case <-ctx.Done():
					return
				case size, open := <-source.TerminalResizes():
					if !open {
						return
					}
					if err := session.WindowChange(size.Rows, size.Cols); err != nil {
						return
					}
				}
			}
		}()
	}

	// Both ordinary operator input and privileged secret injection share one
	// serialized writer. The secret path writes directly to target stdin and
	// bypasses Recorder; it is never copied into the client-to-target tee.
	input := &serializedSSHInput{writer: stdin, guard: guard}
	if guard != nil {
		guard.lock = &input.mu
		// Not waited for: whoever has the lock may be writing to an operator who no longer reads.
		defer func() { go guard.stop() }()
	}
	if c.SecretTyperReady != nil {
		cleanup := c.SecretTyperReady(ctx, c.SessionID, "ssh", c.TargetHost, c.TargetUser, input, c.SecretInputRecorder)
		if cleanup != nil {
			defer cleanup()
		}
	}

	var targetReader io.Reader = stdout
	if c.OutputObserver != nil {
		targetReader = io.TeeReader(stdout, c.OutputObserver)
	}

	// The operator's input ending (`ssh … < /dev/null`, `echo cmd | ssh …`) is not a hang-up:
	// the target is told (its input closes) and what it still answers is relayed, until it
	// ends the shell — as sshd does. An error on that side — a command that could not be
	// recorded above all (ADR-0008) — still ends the session at once.
	fromClient := make(chan error, 1)
	toClient := make(chan error, 1)
	go func() {
		_, err := relayOperatorInput(input, client, c.Recorder)
		fromClient <- err
	}()
	go func() {
		if guard != nil && guard.blocking {
			_, _ = io.WriteString(toOperator, commandGuardNotice)
		}
		_, err := io.Copy(toOperator, targetReader)
		toClient <- err
	}()

	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-fromClient:
			if err != nil && err != io.EOF {
				return err
			}
			input.end()
			_ = stdin.Close()
			fromClient = nil // nothing more from the operator; wait for the target
		case err := <-toClient:
			if err != nil && err != io.EOF {
				return err
			}
			c.passShellExit(ctx, client, session)
			return nil
		}
	}
}

// shellExitWait bounds how long, once the target's output has ended, the relay waits for the
// target to say how its shell ended: sshd sends it with the end of the output, so a wait this long
// is a target that will not say.
const shellExitWait = 2 * time.Second

// passShellExit gives the operator's client the exit status the target's shell ended with, as
// sshd does: `ssh host 'exit 7'` through the bastion ends with 7, not 255. A target that ends its
// channel without a status gives none, and none is made up; a cut session gives none either.
func (c *Codec) passShellExit(ctx context.Context, client io.ReadWriter, session *ssh.Session) {
	ch, ok := client.(ssh.Channel)
	if !ok {
		return
	}
	// The target's output has ended. Finish the operator's SSH channel explicitly,
	// after the optional exit-status request, so the client sees a clean EOF/close
	// rather than the proxy connection disappearing underneath it.
	defer func() {
		_ = ch.CloseWrite()
		_ = ch.Close()
	}()
	waited := make(chan error, 1)
	go func() { waited <- session.Wait() }()
	var err error
	select {
	case err = <-waited:
	case <-ctx.Done():
		// A cut also closes the target's connection, which ends Wait without a status: this
		// branch is the second guard, not the first.
		return
	case <-time.After(shellExitWait):
		return
	}
	var missing *ssh.ExitMissingError
	if errors.As(err, &missing) {
		return
	}
	_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{uint32(exitStatusOf(err))}))
}

// relayTransfer relays an SFTP or SCP session (ADR-0038), each transfer recorded before it is
// relayed, or an rsync session (ADR-0082), recorded before the target starts it and when it ends. The target's exit status goes back to the client, as an SSH server would send it.
func (c *Codec) relayTransfer(ctx context.Context, client io.ReadWriter, session *ssh.Session) (retErr error) {
	if c.Events == nil {
		return fmt.Errorf("sshcodec: a transfer session needs an event recorder")
	}
	stdin, err := session.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := session.StdoutPipe()
	if err != nil {
		return err
	}
	var up, down func() error
	var rsyncUp, rsyncDown *countingWriter
	var rsyncStarted time.Time
	switch c.Mode {
	case ModeSFTP:
		if err := session.RequestSubsystem("sftp"); err != nil {
			return fmt.Errorf("target sftp subsystem: %w", err)
		}
		if c.OnReady != nil {
			c.OnReady()
		}
		w := newSFTPWatch(c.Events)
		if c.BrowserSFTP {
			w = newBrowserSFTPWatch(c.Events, c.BrowserSFTPUploadEnabled, c.BrowserSFTPDownloadEnabled)
			defer func() {
				if err := w.finishIncomplete(ctx); err != nil {
					retErr = errors.Join(retErr, err)
				}
			}()
		}
		up = func() error { return w.clientToTarget(ctx, client, stdin) }
		down = func() error { return w.targetToClient(ctx, stdout, client) }
	case ModeSCP:
		if err := c.Events.RecordEvent(ctx, fmt.Sprintf("scp %s %s", map[bool]string{true: "upload to", false: "download from"}[c.SCP.Upload], q(c.SCP.Path))); err != nil {
			return err
		}
		if err := session.Start(c.SCP.Line); err != nil {
			return fmt.Errorf("target scp: %w", err)
		}
		if c.SCP.Upload {
			up = func() error { return scpStream(ctx, c.Events, c.SCP, client, stdin) }
			down = func() error { _, err := io.Copy(client, stdout); return err }
		} else {
			up = func() error { _, err := io.Copy(stdin, client); return err }
			down = func() error { return scpStream(ctx, c.Events, c.SCP, stdout, client) }
		}
	case ModeRsync:
		// Recorded first: not acknowledged, the target does not start, and no byte is relayed.
		if err := recordRsyncStart(ctx, c.Events, c.Rsync); err != nil {
			return err
		}
		// What the target's rsync says on its standard error goes to the client's, as an sshd
		// would send it: that is where rsync writes why it failed.
		if ch, ok := client.(ssh.Channel); ok {
			session.Stderr = ch.Stderr()
		}
		rsyncStarted = time.Now()
		if err := session.Start(c.Rsync.Line); err != nil {
			return fmt.Errorf("target rsync: %w", err)
		}
		rsyncUp, rsyncDown = &countingWriter{w: stdin}, &countingWriter{w: client}
		up = func() error { _, err := io.Copy(rsyncUp, client); return err }
		down = func() error { _, err := io.Copy(rsyncDown, stdout); return err }
	default:
		return fmt.Errorf("sshcodec: no transfer in mode %d", c.Mode)
	}
	upDone := make(chan error, 1)
	go func() {
		err := up()
		_ = stdin.Close() // the client is done: the target sees the end of its input
		upDone <- err
	}()
	downErr := down()
	exit := 0
	if c.Mode == ModeSCP {
		if err := session.Wait(); err != nil {
			exit = 1
			var ee *ssh.ExitError
			if errors.As(err, &ee) {
				exit = ee.ExitStatus()
			}
		}
	}
	var endErr error
	if c.Mode == ModeRsync {
		exit = exitStatusOf(session.Wait())
		// The end is recorded before the client hears it: a transfer whose end cannot be
		// recorded is reported to the client as failed (ADR-0082 § 6).
		recordCtx, end := ctx, rsyncEnd(c.Rsync, exit, time.Since(rsyncStarted), rsyncUp.n.Load(), rsyncDown.n.Load())
		if ctx.Err() != nil {
			// Cut (revoked, expired, ADR-0018): the session's context is over, but what went
			// through before the cut is still said, on a short context of its own, so that the
			// auditor reads how much left before the cut and not only that it began.
			var cancel context.CancelFunc
			recordCtx, cancel = context.WithTimeout(context.WithoutCancel(ctx), rsyncCutRecordTimeout)
			defer cancel()
			end = rsyncCutEnd(c.Rsync, time.Since(rsyncStarted), rsyncUp.n.Load(), rsyncDown.n.Load())
		}
		if err := c.Events.RecordEvent(recordCtx, end); err != nil {
			endErr = fmt.Errorf("rsync: the end of the transfer was not recorded: %w", err)
			if exit == 0 {
				exit = 255
			}
		}
	}
	// As an sshd does: the exit status, then the channel closed — which also ends the copy
	// of whatever the client still sends.
	if ch, ok := client.(ssh.Channel); ok {
		_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{uint32(exit)}))
		_ = ch.CloseWrite()
		_ = ch.Close()
	}
	select {
	case err := <-upDone:
		if err != nil && err != io.EOF {
			return err
		}
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(5 * time.Second):
	}
	if downErr != nil && downErr != io.EOF {
		return downErr
	}
	return endErr
}

// ErrHostKeyMismatch is proxycore.ErrHostKeyMismatch (ADR-0039): nothing of the secret was sent.
var ErrHostKeyMismatch = proxycore.ErrHostKeyMismatch

func pinnedTrust(credential *proxycore.Credential) (hostkey.Trust, error) {
	if credential.HostKey == "" {
		return hostkey.Trust{}, fmt.Errorf("%w: the Vault gave no pinned host key", ErrHostKeyMismatch)
	}
	t, err := hostkey.Parse(credential.HostKey)
	if err != nil {
		return hostkey.Trust{}, fmt.Errorf("%w: the pinned host key does not read: %v", ErrHostKeyMismatch, err)
	}
	return t, nil
}

// serializedSSHInput ensures secret injection cannot interleave bytes with
// ordinary operator input. Ordinary input still arrives through the recorder
// tee; TypeSecret writes directly to the target and therefore bypasses capture.
type serializedSSHInput struct {
	mu     sync.Mutex
	writer io.Writer
	guard  *commandGuard // the account's command policy (ADR-0228); nil without one
}

// end is called when the operator's input ends, before the target's is closed.
func (w *serializedSSHInput) end() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.guard != nil {
		w.guard.end(w.writer)
	}
}

func (w *serializedSSHInput) writeOperatorInput(p []byte, recorder io.Writer) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.guard != nil {
		if err := w.guard.write(p, w.writer); err != nil {
			return 0, err
		}
		return len(p), nil
	}
	if recorder != nil {
		n, err := recorder.Write(p)
		if err != nil {
			return 0, err
		}
		if n != len(p) {
			return 0, io.ErrShortWrite
		}
	}
	return w.writer.Write(p)
}

func relayOperatorInput(input *serializedSSHInput, source io.Reader, recorder io.Writer) (int64, error) {
	buffer := make([]byte, 32*1024)
	var total int64
	for {
		n, readErr := source.Read(buffer)
		if n > 0 {
			written, writeErr := input.writeOperatorInput(buffer[:n], recorder)
			total += int64(written)
			if writeErr != nil {
				return total, writeErr
			}
		}
		if readErr != nil {
			return total, readErr
		}
	}
}

// TypeSecret types one line into the active SSH PTY. The caller owns and purges
// the supplied buffer; this method neither copies nor retains it.
func (w *serializedSSHInput) WithExclusiveInput(ctx context.Context, operation func() error) error {
	if w == nil || ctx == nil || operation == nil {
		return proxycore.ErrSecretInjectionInvalid
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	// Revocation can cancel the relay while this operation waits behind ordinary
	// operator input. Recheck after acquiring the mutex so a queued secret is
	// never written into a session that has already been cut.
	if err := ctx.Err(); err != nil {
		return err
	}
	return operation()
}

func (w *serializedSSHInput) TypeSecret(ctx context.Context, secret []byte) error {
	if w == nil || w.writer == nil || ctx == nil || ctx.Err() != nil || len(secret) == 0 || !utf8.Valid(secret) {
		return proxycore.ErrSecretInjectionInvalid
	}
	for remaining := secret; len(remaining) > 0; {
		r, size := utf8.DecodeRune(remaining)
		if size == 0 || (r == utf8.RuneError && size == 1) || r == '\r' || r == '\n' || r == '\t' || r < 0x20 || r == 0x7f {
			return proxycore.ErrSecretInjectionInvalid
		}
		remaining = remaining[size:]
	}
	if w.guard != nil {
		// The Enter that ends the secret would run what the operator typed before it, unjudged.
		if w.guard.pendingLine() || w.guard.openConstruct() {
			return proxycore.ErrSecretInjectionInvalid
		}
		if err := w.guard.beforeSecret(w.writer); err != nil {
			return err
		}
	}
	if _, err := w.writer.Write(secret); err != nil {
		return err
	}
	_, err := io.WriteString(w.writer, "\r")
	return err
}

var (
	_ proxycore.SecretTyper            = (*serializedSSHInput)(nil)
	_ proxycore.SecretInputTransaction = (*serializedSSHInput)(nil)
)
