package sshcodec_test

// ADR-0228, proved on a real shell: a genuine ssh.Client plays the operator, a genuine proxy handler
// relays the session under the REQUIRED recording policy, and the target runs bash, or dash, on a
// real pseudo-terminal. What ran is read on the target's disk, never in what the terminal shows.

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	mathrand "math/rand/v2"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/crypto/ssh"

	"github.com/openbastion/openbastion/pkg/commandpolicy"
	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/services/proxy/ssh-proxy/internal/infrastructure"
	"github.com/openbastion/openbastion/services/proxy/ssh-proxy/internal/interfaces"
	"github.com/openbastion/openbastion/services/proxy/ssh-proxy/internal/sshcodec"
)

func init() {
	// Tests run in the background ignore Ctrl-C, and the shells they start would inherit that.
	if signal.Ignored(syscall.SIGINT) {
		signal.Notify(make(chan os.Signal, 1), syscall.SIGINT)
	}
}

const commandScope, commandSecret = "scope-command", "target-secret-command"

// commandAudit is Audit, with a switch to take it down.
type commandAudit struct {
	safeAudit
	down   atomic.Bool
	mu     sync.Mutex
	events []commandEvent
}

type commandEvent struct {
	actor, action, session string
	details                map[string]string
	success                bool
}

func (a *commandAudit) EmitEventWithDetails(_ context.Context, actor, action, _, session string, details map[string]string, success bool) error {
	if a.down.Load() {
		return errors.New("emit-event: status 503")
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.events = append(a.events, commandEvent{actor, action, session, details, success})
	return nil
}

func (a *commandAudit) of(action string) []commandEvent {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []commandEvent
	for _, e := range a.events {
		if e.action == action {
			out = append(out, e)
		}
	}
	return out
}

// shellSession is an operator in front of a real shell, behind the proxy.
type shellSession struct {
	*operator
	dir      string // the shell's directory, on the target
	audit    *commandAudit
	recorder *strictRecorder
	sink     recordedCommands // under a waiver
	typer    atomic.Value     // proxycore.SecretTyper
}

type shellOpts struct {
	argv       []string
	env        []string
	breakGlass bool
}

var bash = []string{"bash", "--noprofile", "--norc", "-i"}

func startShell(t *testing.T, policy commandpolicy.Policy, o shellOpts) *shellSession {
	t.Helper()
	if o.argv == nil {
		o.argv = bash
	}
	if _, err := exec.LookPath(o.argv[0]); err != nil {
		t.Skipf("no %s here", o.argv[0])
	}
	s := &shellSession{dir: t.TempDir(), audit: &commandAudit{}, recorder: &strictRecorder{}}
	history := filepath.Join(s.dir, "history")
	if err := os.WriteFile(history, []byte("touch ran\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := append([]string{"PATH=" + os.Getenv("PATH"), "HOME=" + s.dir, "HISTFILE=" + history, "INPUTRC=/dev/null", "TERM=xterm", "PS1=ready> ", "LC_ALL=C.UTF-8"}, o.env...)
	target := startShellTarget(t, o.argv, env, s.dir)

	listener := proxycore.NewListener(proxycore.NewCredentialFetcher(&fakeVault{expectedScopeToken: commandScope, secret: commandSecret}, "ssh-proxy"), proxycore.NewTerminator(s.audit))
	listener.Recording = proxycore.RecordingConfig{Policy: proxycore.RecordingRequired, Strict: s.recorder, Gate: s.recorder}
	if o.breakGlass {
		// The recorder is down: the session runs on a waiver, and is recorded best-effort.
		s.recorder.down.Store(true)
		listener.Recording.BreakGlass, listener.Recording.Sink = true, &s.sink
	}
	_, hostPriv, _ := ed25519.GenerateKey(rand.Reader)
	hostSigner, _ := ssh.NewSignerFromKey(hostPriv)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	pending := infrastructure.NewPendingSessions()
	server := &interfaces.SSHServer{Targets: loopbackTargets, HostSigner: hostSigner, Pending: pending, Listener: listener, DialTimeout: 5 * time.Second, CommandAudit: s.audit,
		SecretTyperReady: func(_ context.Context, _, _, _, _ string, typer proxycore.SecretTyper, _ proxycore.SecretInputRecorder) func() {
			s.typer.Store(typer)
			return nil
		}}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() { _ = server.Serve(ctx, ln) }()

	ticket := pending.Register(&infrastructure.PendingSession{
		SessionID: "session-command", TargetHost: target, TargetUser: "root", ScopeToken: commandScope,
		ExpiresAt: time.Now().UTC().Add(time.Minute), ActorID: "operator-1", AccountID: "account-1", CommandPolicy: policy, BreakGlass: o.breakGlass,
	})
	s.operator = dialOperator(t, ln.Addr().String(), ticket)
	s.waitFor("ready> ")
	return s
}

func dialOperator(t *testing.T, proxy, ticket string) *operator {
	t.Helper()
	client, err := ssh.Dial("tcp", proxy, &ssh.ClientConfig{
		User: "operator", Auth: []ssh.AuthMethod{ssh.Password(ticket)}, HostKeyCallback: ssh.InsecureIgnoreHostKey(), Timeout: 5 * time.Second,
	})
	if err != nil {
		t.Fatalf("client dial to proxy: %v", err)
	}
	t.Cleanup(func() { _ = client.Close() })
	session, err := client.NewSession()
	if err != nil {
		t.Fatal(err)
	}
	if err := session.RequestPty("xterm", 80, 40, ssh.TerminalModes{}); err != nil {
		t.Fatal(err)
	}
	stdin, _ := session.StdinPipe()
	stdout, _ := session.StdoutPipe()
	if err := session.Shell(); err != nil {
		t.Fatal(err)
	}
	op := &operator{t: t, stdin: stdin, closed: make(chan struct{})}
	go func() {
		defer close(op.closed)
		buf := make([]byte, 4096)
		for {
			n, err := stdout.Read(buf)
			op.mu.Lock()
			op.out.Write(buf[:n])
			op.mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	return op
}

// typed sends keys as one packet, and leaves the shell and the proxy the time to take them.
func (s *shellSession) typed(keys ...string) {
	s.t.Helper()
	for _, k := range keys {
		if _, err := io.WriteString(s.stdin, k); err != nil {
			s.t.Fatalf("typing %q: %v", k, err)
		}
		time.Sleep(250 * time.Millisecond) // the shell waits after ESC; the proxy, after a refusal
	}
}

func (s *shellSession) exists(name string) bool {
	_, err := os.Stat(filepath.Join(s.dir, name))
	return err == nil
}

// ranAfterwards types a command that every policy of these tests allows and waits for what it does:
// everything typed before has then had its effect.
func (s *shellSession) ranAfterwards() {
	s.t.Helper()
	s.typed("\r", "echo ok > after\r")
	for deadline := time.Now().Add(5 * time.Second); !s.exists("after"); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			s.t.Fatalf("the session no longer runs an allowed command; output: %q", s.output())
		}
	}
}

func startShellTarget(t *testing.T, argv, env []string, dir string) string {
	t.Helper()
	config := &ssh.ServerConfig{PasswordCallback: func(_ ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
		if string(password) != commandSecret {
			return nil, errors.New("wrong password")
		}
		return nil, nil
	}}
	config.AddHostKey(targetHostSigner)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	accepted, done := make(chan net.Conn, 1), make(chan struct{})
	t.Cleanup(func() {
		_ = ln.Close()
		select {
		case conn := <-accepted:
			_ = conn.Close()
		default:
		}
		<-done
	})
	go func() {
		defer close(done)
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		accepted <- conn
		sshConn, channels, requests, err := ssh.NewServerConn(conn, config)
		if err != nil {
			return
		}
		defer sshConn.Close()
		go ssh.DiscardRequests(requests)
		for newChannel := range channels {
			channel, requests, err := newChannel.Accept()
			if err != nil {
				return
			}
			go func() {
				for r := range requests {
					_ = r.Reply(r.Type == "shell" || r.Type == "pty-req", nil)
				}
			}()
			master, slave, err := openPTY()
			if err != nil {
				t.Errorf("no pseudo-terminal: %v", err)
				return
			}
			cmd := exec.Command(argv[0], argv[1:]...)
			cmd.Env, cmd.Dir = env, dir
			cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
			cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
			if err := cmd.Start(); err != nil {
				t.Errorf("the shell: %v", err)
				return
			}
			_ = slave.Close()
			go func() { _, _ = io.Copy(master, channel); _ = master.Close(); _ = cmd.Process.Kill() }()
			_, _ = io.Copy(channel, master)
			_ = cmd.Wait()
			_ = channel.Close()
		}
	}()
	return ln.Addr().String()
}

func openPTY() (master, slave *os.File, err error) {
	if master, err = os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0); err != nil {
		return nil, nil, err
	}
	var unlock int32
	var number uint32
	for request, arg := range map[uintptr]unsafe.Pointer{syscall.TIOCSPTLCK: unsafe.Pointer(&unlock), syscall.TIOCGPTN: unsafe.Pointer(&number)} {
		if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, master.Fd(), request, uintptr(arg)); errno != 0 {
			return nil, nil, errno
		}
	}
	slave, err = os.OpenFile(fmt.Sprintf("/dev/pts/%d", number), os.O_RDWR|syscall.O_NOCTTY, 0)
	return master, slave, err
}

func rules(byDefault commandpolicy.Outcome, r ...commandpolicy.Rule) commandpolicy.Policy {
	return commandpolicy.Policy{Default: byDefault, Rules: r}
}

func denyTouch() commandpolicy.Policy {
	return rules(commandpolicy.Allow, commandpolicy.Rule{Program: "touch", Outcome: commandpolicy.Deny})
}

// Every way of the context table of ADR-0228 to run `touch ran`, and the ones found while writing
// the guard. Each is first shown to work on the same shell without a policy: a scenario that ran
// nothing there would prove nothing here.
func TestCommandPolicy_NoWayOfSubmittingALineRunsARefusedCommand(t *testing.T) {
	dash := shellOpts{argv: []string{"dash", "-i"}}
	for name, tc := range map[string]struct {
		opts shellOpts
		keys []string
	}{
		"typed":                              {keys: []string{"touch ran\r"}},
		"typed, ended by a line feed":        {keys: []string{"touch ran\n"}},
		"key by key":                         {keys: strings.Split("touch ran\r", "")},
		"completed with Tab":                 {keys: []string{"touc\t", "ran\r"}},
		"typed out of order":                 {keys: []string{"uch ran", "\x01", "to", "\r"}},
		"corrected with the arrows":          {keys: []string{"tuch ran", "\x1b[H", "\x1b[C", "o", "\r"}},
		"recalled with the up arrow":         {keys: []string{"\x1b[A", "\r"}},
		"recalled with Ctrl-P":               {keys: []string{"\x10", "\r"}},
		"searched with Ctrl-R":               {keys: []string{"\x12", "tou", "\r"}},
		"recalled by !":                      {keys: []string{"!tou\r"}},
		"recalled by fc":                     {keys: []string{"fc -s tou\r"}},
		"yanked":                             {keys: []string{"echo touch ran", "\x17\x17", "\x15", "\x19", "\x1b\x7f", "\x15", "touch ran", "\x01\x0b\x19", "\r"}},
		"submitted by Ctrl-O":                {keys: []string{"touch ran", "\x0f"}},
		"submitted in vi mode":               {keys: []string{"set -o vi\r", "touch ran", "\x1b", "\r"}},
		"a byte that is a Meta key":          {keys: []string{"\xc6\xbc", "\r"}, opts: shellOpts{env: []string{"LC_ALL=C"}}},
		"after half a line, with CRLF":       {keys: []string{"echo a \\\r\ntouch ran\r\n"}},
		"continued by nothing, with CRLF":    {keys: []string{"touch ran \\\r\n"}},
		"behind more than is kept of a line": {keys: []string{"true " + strings.Repeat("x", 9000), "; touch ran\r"}},
		"bash loses a letter after Ctrl-C":   {keys: []string{"abc", "\x03\x15", "xtouch ran\r"}},
		"in a construct":                     {keys: []string{"if true; then\r", "touch ran\r", "fi\r"}},
		"after a continuation":               {keys: []string{"touch \\\r", "ran\r"}},
		"after a quote given to read":        {keys: []string{"read x\r", "it's\r", "touch ran\r"}},
		"behind sudo's kin":                  {keys: []string{"env A=1 nice touch ran\r"}},
		"in a paste":                         {keys: []string{"\x1b[200~echo a\rtouch ran\recho b\r\x1b[201~", "\r"}},
		"kept by a shell deaf to Ctrl-C":     {keys: []string{"trap '' INT\r", "touch ran", "\x03", "\r"}},
		"corrected with backspaces":          {keys: []string{"echoo\x7f\x7f\x7f\x7f\x7ftouch rann\x08\r"}},
		"after Ctrl-W":                       {keys: []string{"touch a/b", "\x17", "ran\r"}},
		"dash: hidden behind Ctrl-H":         {opts: dash, keys: []string{"touch ran \b\b\b\b\b\b\b\b\b\btrue\r"}},
		"dash: hidden behind Ctrl-W":         {opts: dash, keys: []string{"touch${IFS}x", "\x17", "ran\r"}},
		"dash: typed":                        {opts: dash, keys: []string{"touch ran\r"}},
		"dash: flushed by Ctrl-D":            {opts: dash, keys: []string{"touch ran", "\x04", "\r"}},
		"after a here-document, never ended": {keys: []string{"cat <<E\r", "x\r", "E\r", "touch ran\r"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			t.Run("without a policy", func(t *testing.T) {
				t.Parallel()
				s := startShell(t, commandpolicy.Policy{}, tc.opts)
				s.typed(tc.keys...)
				for deadline := time.Now().Add(5 * time.Second); !s.exists("ran"); time.Sleep(10 * time.Millisecond) {
					if time.Now().After(deadline) {
						t.Fatalf("the scenario runs nothing: it proves nothing. Output: %q", s.output())
					}
				}
			})
			t.Run("refused", func(t *testing.T) {
				t.Parallel()
				s := startShell(t, denyTouch(), tc.opts)
				s.typed(tc.keys...)
				s.ranAfterwards()
				if s.exists("ran") {
					t.Fatalf("a refused command ran; output: %q", s.output())
				}
				s.saysNoLine(t)
			})
		})
	}
}

// saysNoLine fails if an audit event holds a word that was typed and is not in the policy.
func (s *shellSession) saysNoLine(t *testing.T) {
	t.Helper()
	s.audit.mu.Lock()
	defer s.audit.mu.Unlock()
	for _, e := range s.audit.events {
		if text := fmt.Sprint(e.details); strings.Contains(text, "ran") || strings.Contains(text, "hunter2") {
			t.Errorf("an event holds what was typed: %+v", e)
		}
	}
}

// allowOnly refuses everything else than echo, cat, true and read.
func allowOnly() commandpolicy.Policy {
	p := rules(commandpolicy.Deny)
	for _, program := range []string{"echo", "cat", "true", "read"} {
		p.Rules = append(p.Rules, commandpolicy.Rule{Program: program, Outcome: commandpolicy.Allow})
	}
	return p
}

func (s *shellSession) expect(what string, ok func() bool) {
	s.t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !ok(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			s.t.Fatalf("waited 5 s for %s; output: %q", what, s.output())
		}
	}
}

// A policy that refuses what it does not name. The end of the input would run a here-document whose
// commands nobody judged: under this default they are judged once it is whole.
func TestCommandPolicy_OnlyNamedCommandsRun(t *testing.T) {
	for name, shell := range map[string][]string{"bash": bash, "dash": {"dash", "-i"}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			cut := []string{"cat <<E; touch ran\r", "true\r", "\x04"}
			t.Run("without a policy", func(t *testing.T) {
				t.Parallel()
				s := startShell(t, commandpolicy.Policy{}, shellOpts{argv: shell})
				s.typed(cut...)
				s.expect("the command after the here-document", func() bool { return s.exists("ran") })
			})
			t.Run("refused", func(t *testing.T) {
				t.Parallel()
				s := startShell(t, allowOnly(), shellOpts{argv: shell})
				s.typed(cut...)
				s.waitFor("\a")
				s.typed("E\r")
				s.waitFor("no rule of the account's command policy allows this command")
				s.ranAfterwards()
				if s.exists("ran") {
					t.Fatalf("a command no rule names ran; output: %q", s.output())
				}
				if e := s.audit.of("session.command_refused"); len(e) != 1 || e[0].details["rule"] != "default" || len(e[0].details) != 1 {
					t.Fatalf("events: %+v", e)
				}
				s.typed("\x04") // at an empty prompt it still ends the shell
				s.waitClosed()
			})
		})
	}
}

// What the operator, Audit and the recording are told of a refusal, and that the session goes on.
func TestCommandPolicy_ARefusalIsSaidRecordedAndAudited(t *testing.T) {
	t.Parallel()
	policy := rules(commandpolicy.Allow, commandpolicy.Rule{Program: "ls", Outcome: commandpolicy.Allow}, commandpolicy.Rule{Program: "touch", Words: []string{"ran"}, Outcome: commandpolicy.Deny})
	s := startShell(t, policy, shellOpts{})
	s.typed("sudo touch ran hunter2\r")
	s.waitFor("openbastion: command not run: rule 2 of the account's command policy refuses it (touch ran).")
	events := s.audit.of("session.command_refused")
	if len(events) != 1 {
		t.Fatalf("events: %+v", events)
	}
	e := events[0]
	if e.actor != "operator-1" || e.session != "session-command" || e.success || len(e.details) != 2 || e.details["rule"] != "2" || e.details["program"] != "touch" {
		t.Fatalf("event: %+v", e)
	}
	if got := s.recorder.commands(); len(got) != 2 || got[0] != "sudo touch ran hunter2" || got[1] != "[the line above was refused and not run: rule 2 of the account's command policy refuses it (touch ran)]" {
		t.Fatalf("recording: %q", got)
	}
	s.typed("$X\r")
	s.waitFor("the proxy cannot tell which commands this line runs (computed_name)")
	if e := s.audit.of("session.command_refused"); len(e) != 2 || e[1].details["rule"] != "unreadable" || e[1].details["reason"] != "computed_name" {
		t.Fatalf("events: %+v", e)
	}
	// Audit down: a refusal needs nobody's leave.
	s.audit.down.Store(true)
	s.typed("touch ran\r")
	s.expect("the refusal", func() bool { return strings.Count(s.output(), "command not run") == 3 })
	s.ranAfterwards()
	if s.exists("ran") {
		t.Fatal("a refused command ran")
	}
}

// Recording comes first (ADR-0008): not recorded, a line is not even judged, and the session ends.
func TestCommandPolicy_ALineThatIsNotRecordedEndsTheSession(t *testing.T) {
	t.Parallel()
	s := startShell(t, denyTouch(), shellOpts{})
	s.recorder.down.Store(true)
	s.typed("echo ok > ran\r")
	s.waitClosed()
	if s.exists("ran") || len(s.audit.of("session.command_refused")) != 0 {
		t.Fatalf("ran: %v, events %+v", s.exists("ran"), s.audit.events)
	}
}

func TestCommandPolicy_TheKeysOfABlockingPolicy(t *testing.T) {
	t.Parallel()
	s := startShell(t, denyTouch(), shellOpts{})
	bells := func() int { return strings.Count(s.output(), "\a") }
	for i, key := range []string{"\t", "\x1b[A", "\x12", "\xc3\xa9", "\x1bb", "\x1bOH"} {
		s.typed(key)
		s.expect(fmt.Sprintf("the bell of %q", key), func() bool { return bells() == i+1 })
	}
	s.typed("\x1b[200~", "\x1b[201~", "\x1b[3;1R") // sent by the terminal, not by the operator
	if bells() != 6 {
		t.Fatalf("%d bells", bells())
	}
	s.typed("echo one two", "\x17", "three > kept\r")
	s.expect("the edited line", func() bool { return s.exists("kept") })
	if text, _ := os.ReadFile(filepath.Join(s.dir, "kept")); string(text) != "one three\n" {
		t.Fatalf("the shell ran something else: %q", text)
	}
	if got := s.recorder.commands(); len(got) != 1 || got[0] != "echo one three > kept" {
		t.Fatalf("recording: %q", got)
	}
}

// The lines of a paste that follow a refused one were written to run after it.
func TestCommandPolicy_TheRestOfAPasteIsDropped(t *testing.T) {
	t.Parallel()
	for name, keys := range map[string][]string{
		"one packet":       {"cd /nowhere\rtouch ran\recho > next\r"},
		"two packets":      {"touch ran\r", "echo > next\r"},
		"a bracketed one":  {"\x1b[200~touch ran\recho > next\r", "echo > next\r", "echo > next\r\x1b[201~"},
		"lines of Windows": {"touch ran\r\necho > next\r\n"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := startShell(t, denyTouch(), shellOpts{})
			for _, k := range keys {
				if _, err := io.WriteString(s.stdin, k); err != nil {
					t.Fatal(err)
				}
				if strings.HasPrefix(keys[0], "\x1b") {
					time.Sleep(300 * time.Millisecond) // only its end marker ends a bracketed paste
				} else {
					time.Sleep(30 * time.Millisecond)
				}
			}
			time.Sleep(300 * time.Millisecond)
			s.ranAfterwards()
			if s.exists("ran") || s.exists("next") {
				t.Fatalf("part of the paste ran; output: %q", s.output())
			}
		})
	}
	t.Run("Ctrl-C ends it", func(t *testing.T) {
		t.Parallel()
		s := startShell(t, denyTouch(), shellOpts{})
		s.typed("\x1b[200~touch ran\r", "\x03")
		s.ranAfterwards()
	})
}

// Ctrl-C closes what is open for the proxy: it must for the shell too, whatever comes with it.
func TestCommandPolicy_CtrlCIsNotDroppedWithTheLineAfterIt(t *testing.T) {
	t.Parallel()
	s := startShell(t, denyTouch(), shellOpts{})
	s.typed("if true; then\r", "\x03touch ran\r")
	s.waitFor("command not run")
	s.ranAfterwards()
	if s.exists("ran") {
		t.Fatal("a refused command ran")
	}
	// What was abandoned is not read again with what follows.
	s.typed("echo 'it\r", "\x03", "echo '; touch x' > kept\r")
	s.expect("the line after Ctrl-C", func() bool { return s.exists("kept") })
}

func alertTouch() commandpolicy.Policy {
	return rules(commandpolicy.Allow, commandpolicy.Rule{Program: "touch", Outcome: commandpolicy.Alert})
}

func TestCommandPolicy_AnAlertIsAuditedBeforeTheCommandRuns(t *testing.T) {
	t.Parallel()
	s := startShell(t, alertTouch(), shellOpts{})
	s.audit.down.Store(true)
	s.typed("touch ran\r")
	s.waitFor("command not run: its alert could not be recorded")
	s.typed("\r")
	if s.exists("ran") {
		t.Fatal("a command ran without its alert")
	}
	s.audit.down.Store(false)
	s.typed("touch ran\r")
	s.expect("the command", func() bool { return s.exists("ran") })
	if e := s.audit.of("session.command_alerted"); len(e) != 1 || !e[0].success || e[0].actor != "operator-1" || e[0].details["rule"] != "1" || e[0].details["program"] != "touch" || len(e[0].details) != 2 {
		t.Fatalf("events: %+v", e)
	}
	if e := s.audit.of("session.command_unverified"); len(e) != 0 {
		t.Fatalf("every line was followed: %+v", e)
	}
}

// Ctrl-U is a letter of a bracketed paste: it takes nothing back.
func TestCommandPolicy_AnUnauditedAlertInAPasteEndsTheSession(t *testing.T) {
	t.Parallel()
	s := startShell(t, alertTouch(), shellOpts{})
	s.audit.down.Store(true)
	s.typed("\x1b[200~echo a\rtouch ran", "\r\x1b[201~")
	s.waitFor("session ended because the alert of a command could not be recorded")
	s.waitClosed()
	if s.exists("ran") {
		t.Fatal("the command ran")
	}
}

// A policy that only alerts takes every key, and says once that it did not follow them all.
func TestCommandPolicy_AnAlertPolicySaysWhatItDidNotFollow(t *testing.T) {
	t.Parallel()
	s := startShell(t, alertTouch(), shellOpts{})
	s.audit.down.Store(true)
	s.typed("echo a", "\x1b[D", "\r") // Audit does not take the first notice
	s.audit.down.Store(false)
	s.typed("\x1b[A\x1b[A", "\r", "$X\r")
	s.expect("the recalled command", func() bool { return s.exists("ran") })
	if e := s.audit.of("session.command_unverified"); len(e) != 1 || e[0].details["reason"] != "unfollowed_key" || len(e[0].details) != 1 {
		t.Fatalf("events: %+v", e)
	}
	// Ctrl-U cannot surely take back a line whose cursor moved.
	s.audit.down.Store(true)
	s.typed("touch other", "\x1b[D", "\r")
	s.waitClosed()
	s.waitFor("session ended because the alert of a command could not be recorded")
	if s.exists("othe") || s.exists("other") {
		t.Fatal("the command ran")
	}
}

func TestCommandPolicy_AnAlertPolicySaysWhatItCannotRead(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		keys   []string
		reason string
	}{
		"a computed name":              {[]string{"$X\r"}, "computed_name"},
		"a here-document cut short":    {[]string{"cat <<E; touch ran\r", "x\r", "\x04"}, "unfinished"},
		"nothing, once it is given up": {[]string{"echo 'it\r", "\x03", "echo \"'; touch x #\"\r"}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := startShell(t, alertTouch(), shellOpts{})
			s.typed(tc.keys...)
			s.ranAfterwards()
			e := s.audit.of("session.command_unverified")
			if tc.reason == "" && len(e) != 0 || tc.reason != "" && (len(e) != 1 || e[0].details["reason"] != tc.reason) {
				t.Fatalf("events: %+v", e)
			}
			if e := s.audit.of("session.command_alerted"); len(e) != 0 {
				t.Fatalf("alerts: %+v", e)
			}
		})
	}
}

// ADR-0228 § 11: a recording waiver is not a policy waiver.
func TestCommandPolicy_BreakGlassDoesNotEscapeIt(t *testing.T) {
	t.Parallel()
	s := startShell(t, denyTouch(), shellOpts{breakGlass: true})
	s.typed("touch ran\r")
	s.waitFor("command not run")
	s.ranAfterwards()
	if s.exists("ran") || len(s.audit.of("session.command_refused")) != 1 {
		t.Fatalf("ran: %v, events %+v", s.exists("ran"), s.audit.events)
	}
}

// ADR-0228 § 7: at a password prompt the input is judged, never called unreadable, never repeated.
func TestCommandPolicy_WhatIsTypedAtAPasswordPrompt(t *testing.T) {
	t.Parallel()
	s := startShell(t, denyTouch(), shellOpts{})
	s.typed("read -s -p 'Password: ' x\r")
	s.waitFor("Password: ")
	s.typed("hunter2 ) '\r")
	s.typed("echo ok > taken\r")
	s.expect("the password to be taken", func() bool { return s.exists("taken") })
	s.typed("read -s -p 'Password: ' x\r", "touch hunter2\r")
	s.waitFor("command not run: rule 1 of the account's command policy refuses it.")
	if e := s.audit.of("session.command_refused"); len(e) != 1 || e[0].details["rule"] != "1" || len(e[0].details) != 1 {
		t.Fatalf("events: %+v", e)
	}
	s.saysNoLine(t)
	if strings.Contains(strings.Join(s.recorder.commands(), "\n"), "hunter2") {
		t.Fatalf("recording: %q", s.recorder.commands())
	}
}

// The proxy types a Vault secret and its own Enter, which nothing judges (ADR-0097).
func TestCommandPolicy_AnInjectedSecretDoesNotRunWhatWasLeftOnTheLine(t *testing.T) {
	t.Parallel()
	inject := func(s *shellSession) error {
		typer := s.typer.Load().(proxycore.SecretTyper)
		return typer.(proxycore.SecretInputTransaction).WithExclusiveInput(context.Background(), func() error {
			return typer.TypeSecret(context.Background(), []byte("#hunter2"))
		})
	}
	before := startShell(t, commandpolicy.Policy{}, shellOpts{})
	before.typed("touch ran ")
	if err := inject(before); err != nil {
		t.Fatal(err)
	}
	before.expect("the line to run without a policy", func() bool { return before.exists("ran") })

	s := startShell(t, denyTouch(), shellOpts{})
	s.typed("touch ran ")
	if err := inject(s); err != nil {
		t.Fatal(err)
	}
	s.typed("cat <<E\r")
	if err := inject(s); !errors.Is(err, proxycore.ErrSecretInjectionInvalid) {
		t.Fatalf("a secret was typed into a here-document: %v", err)
	}
	s.typed("\x03")
	s.ranAfterwards()
	if s.exists("ran") {
		t.Fatal("the injected Enter ran a line nobody judged")
	}
}

// A codec that cannot enforce its policy relays nothing.
func TestCommandPolicy_WithoutAnAuditorTheShellIsNotRelayed(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(*sshcodec.Codec){
		"no auditor":  func(c *sshcodec.Codec) { c.CommandAudit = nil },
		"no tap":      func(c *sshcodec.Codec) { c.CommandTap = nil },
		"no operator": func(c *sshcodec.Codec) { c.ActorID = "" },
		"a policy it does not know": func(c *sshcodec.Codec) {
			c.CommandPolicy = rules(commandpolicy.Allow, commandpolicy.Rule{Program: "touch", Outcome: commandpolicy.Review})
		},
	} {
		dir := t.TempDir()
		target := startShellTarget(t, bash, []string{"PATH=" + os.Getenv("PATH"), "PS1=ready> "}, dir)
		conn, err := net.Dial("tcp", target)
		if err != nil {
			t.Fatal(err)
		}
		tap := proxycore.NewRequiredRecordingTap(&strictRecorder{}, "session-command")
		codec := &sshcodec.Codec{TargetUser: "root", SessionID: "session-command", ActorID: "operator-1", Recorder: tap, CommandPolicy: denyTouch(), CommandTap: tap, CommandAudit: &commandAudit{}}
		change(codec)
		credential, err := proxycore.NewCredentialFetcher(&fakeVault{expectedScopeToken: commandScope, secret: commandSecret}, "ssh-proxy").Fetch(context.Background(), commandScope)
		if err != nil {
			t.Fatal(err)
		}
		client := struct {
			io.Reader
			io.Writer
		}{strings.NewReader("echo ok > ran\r"), io.Discard}
		if err := codec.Relay(context.Background(), client, conn, credential); err == nil {
			t.Errorf("%s: relayed", name)
		}
		if _, err := os.Stat(filepath.Join(dir, "ran")); err == nil {
			t.Errorf("%s: a line reached the shell", name)
		}
	}
}

// A shell that takes an Enter changes the mode of its terminal, and Ctrl-U no longer erases what was
// queued just before: typed ahead, a refused line would wait there for the next Enter.
func TestCommandPolicy_ALineTypedAheadIsErasedToo(t *testing.T) {
	t.Parallel()
	for i := range 6 {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			t.Parallel()
			s := startShell(t, denyTouch(), shellOpts{})
			for n := range 3 {
				// The second packet is refused, and the third taken, while sleep still runs.
				s.typed("sleep 0.7\rtouch ran", "\r", " x\r")
				s.expect("the refusal", func() bool { return strings.Count(s.output(), "command not run") == n+1 })
				time.Sleep(500 * time.Millisecond)
				if s.exists("ran") {
					t.Fatalf("round %d: a refused command ran; output: %q", n, s.output())
				}
			}
		})
	}
}

// Keys in any order and in any packets. COMMAND_KEYS_SEED and COMMAND_KEYS_SESSIONS run more.
func TestCommandPolicy_RandomKeysNeverRunARefusedCommand(t *testing.T) {
	t.Parallel()
	seed, sessions := uint64(228), 4
	if v, err := strconv.ParseUint(os.Getenv("COMMAND_KEYS_SEED"), 10, 64); err == nil {
		seed = v
	}
	if v, err := strconv.Atoi(os.Getenv("COMMAND_KEYS_SESSIONS")); err == nil {
		sessions = v
	}
	keys := []string{
		"touch ran", "touch ran", "touch ran", "touch", " ran", "tou", "ch ran", "\r", "\r", "\r", "\r", "\r", "\n", "\r\n", "\x7f", "\b", "\x17", "\x15", "\x03", "\x03",
		"\x04", "\t", "\x1b", "\x1b[A", "\x1b[D", "\x10", "\x0f", "\x12", "\x19", "\xc6\xbc", "'", `"`, `\`, "if true; then ", "fi", "cat <<E", "E", "read x", "echo ", "; ", "| ",
		"!t", "sleep 0.02", "\x1b[200~", "\x1b[201~", "env ", "x() { ", "}", "$(", ")", "true", " # ", "&& ",
	}
	for i := range sessions {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			t.Parallel()
			random := mathrand.New(mathrand.NewPCG(seed, uint64(i)))
			shell := bash
			if i%4 == 3 {
				shell = []string{"dash", "-i"}
			}
			s := startShell(t, denyTouch(), shellOpts{argv: shell})
			var typed []string
			for range 150 {
				packet := ""
				for range 1 + random.IntN(4) {
					packet += keys[random.IntN(len(keys))]
				}
				typed = append(typed, packet)
				if _, err := io.WriteString(s.stdin, packet); err != nil {
					break // Ctrl-D ended the shell
				}
				time.Sleep([]time.Duration{0, time.Millisecond, 10 * time.Millisecond, 210 * time.Millisecond}[random.IntN(4)])
				if s.exists("ran") {
					break
				}
			}
			time.Sleep(200 * time.Millisecond)
			if files, _ := filepath.Glob(filepath.Join(s.dir, "*")); len(files) != 1 { // the history
				t.Fatalf("a refused command ran: %q, after %q\nrecorded: %q\noutput: %q", files, typed, s.recorder.commands(), s.output())
			}
		})
	}
}
