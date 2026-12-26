package sshcodec

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/cmdpolicy"
	"github.com/openbastion/openbastion/pkg/cmdpolicy/judge"
	"github.com/openbastion/openbastion/pkg/proxycore"
)

// guardBench is a guard over a real Recording Tap. journal is what happened, in order: what was
// recorded, audited, and sent to the target.
type guardBench struct {
	guard    *commandGuard
	tap      *proxycore.RecordingTap
	journal  []string
	operator bytes.Buffer
	clock    time.Time
	noAudit  bool
	noRecord bool
	noMark   bool // the recorder refuses what the guard says of a line, and nothing else
}

func (b *guardBench) RecordBatch(ctx context.Context, entries []proxycore.CommandEntry) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if b.noRecord || b.noMark && strings.HasPrefix(entries[0].Command, "[") {
		return errors.New("recorder down")
	}
	for _, e := range entries {
		b.journal = append(b.journal, "recorded "+e.Command)
	}
	return nil
}

func (b *guardBench) EmitEventWithDetails(ctx context.Context, actorID, action, resourceType, resourceID string, details map[string]string, success bool) error {
	if _, bounded := ctx.Deadline(); !bounded {
		return errors.New("an audit without a deadline")
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if b.noAudit {
		return errors.New("audit down")
	}
	if actorID != "alice" || resourceType != "session" || resourceID != "s1" || details["account_id"] != "acc" || len(details["policy_sha256"]) != 64 {
		return fmt.Errorf("event about someone else: %s %s %s %v", actorID, resourceType, resourceID, details)
	}
	b.journal = append(b.journal, strings.TrimSpace(fmt.Sprintf("%s %v %s %s%s", action, success, details["rule"], details["program"], details["reason"])))
	return nil
}

func (b *guardBench) Write(p []byte) (int, error) {
	b.journal = append(b.journal, fmt.Sprintf("sent %q", p))
	return len(p), nil
}

// sent is all that reached the target.
func (b *guardBench) sent() string {
	var out string
	for _, l := range b.journal {
		if quoted, ok := strings.CutPrefix(l, "sent "); ok {
			var s string
			_, _ = fmt.Sscanf(quoted, "%q", &s)
			out += s
		}
	}
	return out
}

func (b *guardBench) events() (out []string) {
	for _, l := range b.journal {
		if strings.HasPrefix(l, "session.") {
			out = append(out, l)
		}
	}
	return out
}

// press sends each chunk, a second apart: a person, not a paste.
func (b *guardBench) press(t testing.TB, chunks ...string) {
	t.Helper()
	for _, c := range chunks {
		if err := b.enter(c, time.Second); err != nil {
			t.Fatal(err)
		}
	}
}

// enter sends one chunk, after a pause.
func (b *guardBench) enter(chunk string, after time.Duration) error {
	b.guard.lock.Lock()
	defer b.guard.lock.Unlock()
	b.clock = b.clock.Add(after)
	return b.guard.write([]byte(chunk), b)
}

func rules(otherwise cmdpolicy.Outcome, r ...string) cmdpolicy.Policy {
	p := cmdpolicy.Policy{Otherwise: otherwise}
	for _, text := range r {
		outcome, command, _ := strings.Cut(text, " ")
		p.Rules = append(p.Rules, cmdpolicy.Rule{Command: command, Outcome: cmdpolicy.Outcome(outcome)})
	}
	return p
}

func newGuardBench(t testing.TB, p cmdpolicy.Policy) *guardBench {
	t.Helper()
	b := &guardBench{clock: time.Unix(1000, 0)}
	b.tap = proxycore.NewRequiredRecordingTap(b, "s1")
	c := &Codec{SessionID: "s1", AccountID: "acc", Recorder: b.tap, Commands: CommandPolicy{Policy: p, Audit: b, ActorID: "alice"}}
	var err error
	if b.guard, err = c.newCommandGuard(context.Background(), &b.operator); err != nil || b.guard == nil {
		t.Fatalf("guard: %v %v", b.guard, err)
	}
	b.guard.now = func() time.Time { return b.clock }
	b.guard.pause = func(d time.Duration) { b.journal, b.clock = append(b.journal, "waited "+d.String()), b.clock.Add(d) }
	return b
}

const (
	erased    = "\x15\x05\x15"
	discarded = erased + "\x1a" + erased
)

func TestGuard_ARefusedLineIsRecordedThenAuditedAndNeverSubmitted(t *testing.T) {
	b := newGuardBench(t, rules("allow", "deny systemctl stop"))
	b.press(t, "sudo systemctl", " stop nginx", "\r")
	want := []string{`sent "sudo systemctl"`, `sent " stop nginx"`, "recorded sudo systemctl stop nginx", "session.command_refused false 1 systemctl", fmt.Sprintf("sent %q", discarded),
		`recorded [the line above was refused and not run: rule 1 of the account's command policy refuses "systemctl stop"]`}
	if !slices.Equal(b.journal, want) {
		t.Fatalf("got  %q\nwant %q", b.journal, want)
	}
	if said := b.operator.String(); !strings.Contains(said, `rule 1 of the account's command policy refuses "systemctl stop"`) || strings.Contains(said, "nginx") {
		t.Fatalf("the operator reads %q", said)
	}
	b.press(t, "ls\r")
	if !strings.HasSuffix(b.sent(), discarded+"ls\r") {
		t.Fatalf("the session does not go on: %q", b.sent())
	}
}

func TestGuard_WhatFollowsARefusalInAPasteIsDropped(t *testing.T) {
	b := newGuardBench(t, rules("allow", "deny reboot"))
	b.press(t, "ls\rreboot\rcat f\r")
	b.clock = b.clock.Add(refusalQuiet / 2)
	if err := b.guard.write([]byte("cat g\r"), b); err != nil {
		t.Fatal(err)
	}
	b.clock = b.clock.Add(refusalQuiet * 3 / 4) // more than the pause since the refusal, less since the last input
	if err := b.guard.write([]byte("cat h\r"), b); err != nil {
		t.Fatal(err)
	}
	if got := b.sent(); got != "ls\r" {
		t.Fatalf("sent %q", got)
	}
	b.press(t, "ls\r")
	if got := b.sent(); got != "ls\rls\r" {
		t.Fatalf("after a pause, sent %q", got)
	}
}

func TestGuard_InAConstructTheRefusalInterrupts(t *testing.T) {
	b := newGuardBench(t, rules("allow", "deny systemctl stop"))
	b.press(t, "systemctl \\\r", "stop nginx\r")
	if got := b.sent(); got != "systemctl \\\r\x03" {
		t.Fatalf("sent %q", got)
	}
	b.press(t, "stop\r")
	if got := b.sent(); !strings.HasSuffix(got, erased+" stop\r") {
		t.Fatalf("the construct outlives its refusal: %q", got)
	}
}

func TestGuard_OnlyTheKeysTheProxyFollowsPassUnderABlockingPolicy(t *testing.T) {
	for name, tc := range map[string]struct {
		in, sent string
		bell     bool
	}{
		"typing":              {"ls e\r", "ls e\r", false},
		"tab":                 {"l\ts\r", "ls\r", true},
		"arrow":               {"l\x1b[As\r", "ls\r", true},
		"arrow, keypad":       {"l\x1bOAs\r", "ls\r", true},
		"modified arrow":      {"l\x1b[1;5Ds\r", "ls\r", true},
		"long sequence":       {"l\x1b[1;2;3;4;5;6;7;8;9Ds\r", "ls\r", true},
		"alt key":             {"l\x1bas\r", "ls\r", true},
		"escape, Enter":       {"ls\x1b\r", "ls\r", true},
		"control in sequence": {"l\x1b[1\x08s\r", "l\x7fs\r", true},
		"history, yank, run":  {"\x12\x10\x19\x0f\x18\x05\x16\x01ls\r", "ls\r", true},
		"NUL":                 {"l\x00s\r", "ls\r", true},
		"paste marks":         {"\x1b[200~ls\x1b[201~\r", "ls\r", false},
		"terminal reports":    {"\x1b[I\x1b[12;3Rls\r", "ls\r", false},
		"backspace":           {"lx\x7fy\x08s\r", "lx\x7fy\x7fs\r", false},
		"Ctrl-W":              {"ls e b  \x17\x17-l\r", "ls e b  " + strings.Repeat("\x7f", 5) + "-l\r", false},
		"Ctrl-U":              {"rm\x15ls\r", "rm\x15ls\r", false},
		"Ctrl-C":              {"rm\x03ls\r", "rm\x03" + erased + " ls\r", false},
		"Ctrl-D alone":        {"\x04", "\x04", false},
		"Ctrl-D on a line":    {"l\x04s\r", "ls\r", true},
		"CRLF":                {"ls\r\n", "ls\r\n", false},
	} {
		t.Run(name, func(t *testing.T) {
			whole := newGuardBench(t, rules("allow", "deny reboot"))
			whole.press(t, tc.in)
			bytewise := newGuardBench(t, rules("allow", "deny reboot"))
			if !strings.Contains(tc.in, "\x1b") { // a lone ESC is the key; one with a sequence comes with it
				for i := range len(tc.in) {
					bytewise.press(t, tc.in[i:i+1])
				}
				if bytewise.sent() != tc.sent {
					t.Errorf("byte by byte, sent %q, want %q", bytewise.sent(), tc.sent)
				}
			}
			if whole.sent() != tc.sent || strings.Contains(whole.operator.String(), "\x07") != tc.bell {
				t.Errorf("sent %q bell=%v, want %q bell=%v", whole.sent(), strings.Contains(whole.operator.String(), "\x07"), tc.sent, tc.bell)
			}
		})
	}
	b := newGuardBench(t, rules("allow", "deny reboot"))
	b.press(t, "\x1b", "ls\r")
	if b.sent() != "ls\r" || b.operator.String() != "\x07" {
		t.Errorf("ESC alone: sent %q, said %q", b.sent(), b.operator.String())
	}
	b = newGuardBench(t, rules("allow", "deny reboot"))
	b.press(t, "\x1b[", "Als\r")
	if b.sent() != "ls\r" {
		t.Errorf("a sequence cut in two: sent %q", b.sent())
	}
}

func TestGuard_WhatCannotBeReadIsRefusedUnderABlockingPolicy(t *testing.T) {
	for line, reason := range map[string]string{
		"$X": "the name of a command is computed", "ls )": "the shell syntax is not understood", "!!": "the line recalls the history of the shell",
		"echo " + strings.Repeat("a", proxycore.MaxLineBytes): "the line is too long",
	} {
		b := newGuardBench(t, rules("allow", "deny reboot"))
		b.press(t, line, "\r")
		if got := b.events(); !slices.Equal(got, []string{"session.command_refused false unreadable " + reason}) || strings.Contains(b.sent(), "\r") {
			t.Errorf("%.20q: %q, sent %.40q", line, got, b.sent())
		}
		if !strings.Contains(b.operator.String(), reason) {
			t.Errorf("%.20q: said %q", line, b.operator.String())
		}
	}
	b := newGuardBench(t, rules("allow", "deny reboot"))
	b.press(t, strings.Repeat("a", 3*proxycore.MaxLineBytes))
	if n := len(b.sent()); n != proxycore.MaxLineBytes {
		t.Errorf("%d bytes of one line were sent", n)
	}
	b.press(t, "\x15", "ls\r")
	if !strings.HasSuffix(b.sent(), "\x15ls\r") {
		t.Errorf("Ctrl-U does not end a line that is too long")
	}
	b.press(t, strings.Repeat("a", 3*proxycore.MaxLineBytes), "\x03", "ls\r")
	if !strings.HasSuffix(b.sent(), "\x03"+erased+" ls\r") {
		t.Errorf("Ctrl-C does not end a line that is too long")
	}
}

func TestGuard_AnAlertIsAuditedBeforeTheLineIsSent(t *testing.T) {
	for _, extra := range []string{"", "deny reboot"} {
		p := rules("allow", "alert passwd")
		if extra != "" {
			p = rules("allow", "alert passwd", extra)
		}
		b := newGuardBench(t, p)
		b.press(t, "passwd bob\r")
		want := []string{"recorded passwd bob", "session.command_alerted true 1 passwd", `sent "passwd bob\r"`}
		if !slices.Equal(b.journal, want) || b.operator.Len() != 0 {
			t.Fatalf("got %q, said %q", b.journal, b.operator.String())
		}
		b.noAudit = true
		b.press(t, "passwd bob", "\r")
		if got := b.sent(); got != "passwd bob\rpasswd bob"+discarded {
			t.Fatalf("an alert that is not audited: sent %q", got)
		}
		b.press(t, "ls\r")
		if got := b.sent(); !strings.HasSuffix(got, "ls\r") {
			t.Fatalf("an audit that is down stops the other commands: sent %q", got)
		}
	}
}

func TestGuard_APolicyThatOnlySignalsWithholdsNoKey(t *testing.T) {
	const keys = "ls\t\x1b[A\x12\x17\x08\x1b\x01\r"
	b := newGuardBench(t, rules("allow", "alert passwd"))
	b.press(t, keys, "!!\r", "a(\r", "passwd\r")
	if got := b.sent(); got != keys+"!!\ra(\rpasswd\r" {
		t.Fatalf("sent %q", got)
	}
	want := []string{"session.command_unverified true " + " keys the proxy cannot follow were used", "session.command_alerted true 1 passwd"}
	if got := b.events(); len(got) != 2 || strings.Join(strings.Fields(got[0]), " ") != strings.Join(strings.Fields(want[0]), " ") || got[1] != want[1] {
		t.Fatalf("events %q", got)
	}
	if b.operator.Len() != 0 {
		t.Fatalf("said %q", b.operator.String())
	}
	// Said once, and said before the line runs.
	b = newGuardBench(t, rules("allow", "alert passwd"))
	b.noAudit = true
	b.press(t, "\x1b[A", "\r")
	if strings.Contains(b.sent(), "\r") {
		t.Fatalf("sent %q although nobody will know", b.sent())
	}
	b.noAudit = false
	b.press(t, "\x1b[A", "\r", "ls\r")
	if len(b.events()) != 1 || !strings.HasSuffix(b.sent(), "\x1b[A\rls\r") {
		t.Fatalf("events %q, sent %q", b.events(), b.sent())
	}
}

func TestGuard_ARefusalStandsWithoutTheAudit(t *testing.T) {
	b := newGuardBench(t, rules("deny", "allow ls"))
	b.noAudit = true
	b.press(t, "cat f\r")
	if got := b.sent(); got != "" {
		t.Fatalf("sent %q", got)
	}
}

func TestGuard_ALineTheRecorderDoesNotAcknowledgeEndsTheSession(t *testing.T) {
	b := newGuardBench(t, rules("allow", "deny reboot"))
	b.press(t, "ls")
	b.noRecord = true
	if err := b.guard.write([]byte("\r"), b); !errors.Is(err, proxycore.ErrRecordingUnavailable) || b.sent() != "ls" {
		t.Fatalf("%v, sent %q", err, b.sent())
	}
}

func TestGuard_ASecretIsNotCalledUnreadableNorWritten(t *testing.T) {
	b := newGuardBench(t, rules("deny", "allow sudo", "deny reboot"))
	prompt := func() { _, _ = b.tap.Output().Write([]byte("\n[sudo] password for bob: ")) }
	prompt()
	b.press(t, "hunt(er2\r")
	if got := b.sent(); got != "hunt(er2\r" {
		t.Fatalf("a password is refused: sent %q", got)
	}
	prompt()
	b.press(t, "reboot\r")
	if got := b.sent(); got != "hunt(er2\r" {
		t.Fatalf("a command at a false prompt: sent %q", got)
	}
	if got := strings.Join(b.journal, "\n") + b.operator.String(); strings.Contains(strings.ReplaceAll(got, `sent "hunt(er2\r"`, ""), "hunt") {
		t.Fatalf("the secret is written: %s", got)
	}
	// Typed at the wrong prompt, a secret is refused, recorded as before, and never audited.
	b.press(t, "hunter2\r")
	for _, e := range append(b.events(), b.operator.String()) {
		if strings.Contains(e, "hunter2") {
			t.Fatalf("the secret is written: %s", e)
		}
	}
}

func TestGuard_ALineLeftAtTheEndOfTheInputIsErased(t *testing.T) {
	b := newGuardBench(t, rules("allow", "deny reboot"))
	b.press(t, "reboot")
	b.guard.end(b)
	if got := b.sent(); got != "reboot"+discarded {
		t.Fatalf("sent %q", got)
	}
	b = newGuardBench(t, rules("allow", "deny reboot"))
	b.press(t, "ls\r")
	b.guard.end(b)
	if got := b.sent(); got != "ls\r" {
		t.Fatalf("sent %q", got)
	}
}

func TestGuard_ASecretIsNotTypedAfterAnUnjudgedLine(t *testing.T) {
	b := newGuardBench(t, rules("allow", "deny reboot"))
	in := &serializedSSHInput{writer: b, guard: b.guard}
	b.press(t, "reboot ")
	if err := in.TypeSecret(context.Background(), []byte("now")); !errors.Is(err, proxycore.ErrSecretInjectionInvalid) || b.sent() != "reboot " {
		t.Fatalf("%v, sent %q", err, b.sent())
	}
	b.press(t, "\x15")
	if err := in.TypeSecret(context.Background(), []byte("pw")); err != nil || !strings.HasSuffix(b.sent(), "pw\r") {
		t.Fatalf("%v, sent %q", err, b.sent())
	}
	for _, opening := range []string{"echo '", "cat <<E", "if true; then", `ls \`} {
		b := newGuardBench(t, rules("allow", "deny reboot"))
		in := &serializedSSHInput{writer: b, guard: b.guard}
		b.press(t, opening+"\r")
		if err := in.TypeSecret(context.Background(), []byte("pw")); !errors.Is(err, proxycore.ErrSecretInjectionInvalid) || b.sent() != opening+"\r" {
			t.Errorf("after %q: %v, sent %q", opening, err, b.sent())
		}
		// A program that asks for it is not the shell that waits.
		_, _ = b.tap.Output().Write([]byte("[sudo] password for bob: "))
		if err := in.TypeSecret(context.Background(), []byte("pw")); err != nil || !strings.HasSuffix(b.sent(), "pw\r") {
			t.Errorf("after %q, at a prompt: %v, sent %q", opening, err, b.sent())
		}
	}
}

// Sent without its letter, the line would be another one: "rm -rf /data/é" would lose all of /data.
func TestGuard_ALetterTheTargetMayTakeForAKeyIsNeitherSentNorLeftOut(t *testing.T) {
	const letters = "it holds a letter outside ASCII"
	for _, line := range []string{"rm -rf /data/é", "ü", "\xc6\xbc", "ls \xff -l", "echo “a”", "é\x7f"} {
		for _, keys := range [][]string{{line, "\r"}, {line + "\r"}, append(strings.Split(line, ""), "\r")} {
			b := newGuardBench(t, rules("allow", "deny reboot"))
			b.press(t, keys...)
			if got := b.sent(); strings.Contains(got, "\r") || strings.ContainsFunc(got, func(r rune) bool { return r >= 0x80 }) {
				t.Errorf("%q: sent %q", keys, got)
			}
			if said := b.operator.String(); !strings.Contains(said, letters) || !strings.HasPrefix(said, "\x07") && len(keys) > 1 {
				t.Errorf("%q: the operator reads %q", keys, said)
			}
			if got := b.events(); len(got) != 1 || !strings.HasPrefix(got[0], "session.command_refused") {
				t.Errorf("%q: audited %q", keys, got)
			}
			b.press(t, "ls\r")
			if !strings.HasSuffix(b.sent(), "ls\r") {
				t.Errorf("%q: the next line is refused too: %q", keys, b.sent())
			}
		}
	}
	for _, key := range []string{"\x15", "\x03"} {
		b := newGuardBench(t, rules("allow", "deny reboot"))
		b.press(t, "é", key, "ls\r")
		if got := b.sent(); !strings.HasSuffix(got, "ls\r") || len(b.events()) != 0 {
			t.Errorf("after %q: sent %q, audited %q", key, got, b.events())
		}
	}
	// A program reads a password, not the shell; a policy that only signals changes nothing of what is typed.
	b := newGuardBench(t, rules("allow", "deny reboot"))
	_, _ = b.tap.Output().Write([]byte("Password: "))
	b.press(t, "x étéx", "\x17", "é\r")
	if got := b.sent(); got != "x étéx\x7f\x7f\x7f\x7fé\r" || b.operator.String() != "" {
		t.Errorf("a password: sent %q, said %q", got, b.operator.String())
	}
	b = newGuardBench(t, rules("allow", "alert reboot"))
	b.press(t, "echo é\r")
	if got := b.sent(); got != "echo é\r" {
		t.Errorf("under a policy that signals: sent %q", got)
	}
}

// The line is recorded before it is judged: without the mark, the recording says that it ran.
func TestGuard_ARefusalThatCannotBeRecordedEndsTheSession(t *testing.T) {
	b := newGuardBench(t, rules("allow", "deny reboot"))
	b.noMark = true
	err := b.guard.write([]byte("reboot\r"), b)
	if !errors.Is(err, proxycore.ErrRecordingUnavailable) || strings.Contains(b.sent(), "\r") || len(b.events()) != 1 {
		t.Fatalf("%v, journal %q", err, b.journal)
	}
}

func TestGuard_ASessionThatIsCutStillSaysWhatItRefused(t *testing.T) {
	b := newGuardBench(t, rules("allow", "deny reboot"))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	b.guard.ctx = ctx
	b.press(t, "reboot\r")
	if got := b.journal; len(b.events()) != 1 || !strings.HasPrefix(got[len(got)-1], "recorded [the line above was refused") {
		t.Fatalf("journal %q", got)
	}
}

func TestGuard_APolicyThatCannotBeAppliedStopsTheSession(t *testing.T) {
	b := newGuardBench(t, rules("deny"))
	full := Codec{SessionID: "s1", AccountID: "acc", Recorder: b.tap, Commands: CommandPolicy{Policy: rules("deny"), Audit: b, ActorID: "alice"}}
	for name, spoil := range map[string]func(*Codec){
		"no tap":     func(c *Codec) { c.Recorder = io.Discard },
		"no audit":   func(c *Codec) { c.Commands.Audit = nil },
		"no actor":   func(c *Codec) { c.Commands.ActorID = "" },
		"no session": func(c *Codec) { c.SessionID = "" },
		"no account": func(c *Codec) { c.AccountID = "" },
		"review":     func(c *Codec) { c.Commands.Policy = rules("allow", "review reboot") },
	} {
		c := full
		spoil(&c)
		if g, err := c.newCommandGuard(context.Background(), io.Discard); err == nil || g != nil {
			t.Errorf("%s: %v %v", name, g, err)
		}
	}
	for _, p := range []cmdpolicy.Policy{{}, rules("allow", "allow ls")} {
		c := Codec{Commands: CommandPolicy{Policy: p}}
		if g, err := c.newCommandGuard(context.Background(), io.Discard); err != nil || g != nil {
			t.Errorf("a policy that changes nothing: %v %v", g, err)
		}
	}
}

// bash 5.2 can lose the first character of the line that follows a Ctrl-C: "xreboot" would run
// "reboot". TestGuard_RealShells… shows it with a real one.
func TestGuard_TheLineAfterCtrlCBeginsWithASpaceThatStays(t *testing.T) {
	for name, tc := range map[string]struct{ in, sent string }{
		"twice":            {"l\x03\x03s\r", "l\x03" + erased + " s\r"},
		"one line only":    {"\x03ls\rls\r", "\x03" + erased + " ls\rls\r"},
		"backspace first":  {"\x03\x7f\x08ls\r", "\x03" + erased + " ls\r"},
		"backspace":        {"\x03a\x7f\x7f\x08ls\r", "\x03" + erased + " a\x7fls\r"},
		"Ctrl-U":           {"\x03a\x15ls\r", "\x03" + erased + " a\x15 ls\r"},
		"Ctrl-W":           {"\x03a\x17\x17ls\r", "\x03" + erased + " a\x7fls\r"},
		"Ctrl-D":           {"\x03\x04ls\r", "\x03" + erased + " \x15\x04 ls\r"},
		"a refusal":        {"\x03reboot\r", "\x03" + erased + " reboot" + discarded + " "},
		"a later refusal":  {"\x03ls\rreboot\r", "\x03" + erased + " ls\rreboot" + discarded + " "},
		"Enter, backspace": {"\x03\r\x7f", "\x03" + erased + " \r\x7f"},
	} {
		b := newGuardBench(t, rules("allow", "deny reboot"))
		for i := range len(tc.in) {
			b.press(t, tc.in[i:i+1])
		}
		if got := b.sent(); got != tc.sent {
			t.Errorf("%s: sent %q, want %q", name, got, tc.sent)
		}
		b = newGuardBench(t, rules("allow", "deny reboot"))
		b.press(t, tc.in)
		if got := b.sent(); got != strings.NewReplacer(" reboot"+discarded+" ", " ", "reboot"+discarded+" ", "").Replace(tc.sent) { // a refused line that came at once is not sent
			t.Errorf("%s, at once: sent %q, want %q", name, got, tc.sent)
		}
	}
	b := newGuardBench(t, rules("allow", "deny reboot"))
	b.press(t, "\x03s\r")
	if !slices.Contains(b.journal, "waited 100ms") {
		t.Errorf("no pause after Ctrl-C: %q", b.journal)
	}
	for _, first := range []string{"\x03", "\x03a\x7f"} {
		b := newGuardBench(t, rules("allow", "deny reboot"))
		b.press(t, first)
		in := &serializedSSHInput{writer: b, guard: b.guard}
		if err := in.TypeSecret(context.Background(), []byte("pw")); err != nil || !strings.HasSuffix(b.sent(), erased+"pw\r") {
			t.Errorf("a secret after %q: %v, sent %q", first, err, b.sent())
		}
	}
	b = newGuardBench(t, rules("allow", "deny reboot"))
	b.press(t, "\x03")
	b.guard.end(b)
	if b.sent() != "\x03"+discarded {
		t.Errorf("an end after Ctrl-C: sent %q", b.sent())
	}
	// Under a policy that only signals, nothing is added; what the shell may run is signalled.
	b = newGuardBench(t, rules("allow", "alert passwd"))
	b.press(t, "\x03", "xpasswd\r", "xpasswd\r")
	if b.sent() != "\x03xpasswd\rxpasswd\r" || !slices.Equal(b.events(), []string{"session.command_alerted true 1 passwd"}) {
		t.Errorf("sent %q, events %q", b.sent(), b.events())
	}
}

// What a construct was is forgotten when it is interrupted: a Ctrl-C more would end what the
// operator is doing, a prompt for a secret above all.
func TestGuard_ARefusalInterruptsNothingButAnOpenConstruct(t *testing.T) {
	refused := func(b *guardBench) {
		t.Helper()
		before := len(b.sent())
		b.press(t, "reboot", "\r")
		if got := b.sent()[before:]; strings.Contains(got, "\x03") || !strings.HasSuffix(got, "\x15") && !strings.HasSuffix(got, "\x15 ") {
			t.Errorf("a refusal sent %q", got)
		}
	}
	after := newGuardBench(t, rules("allow", "deny reboot"))
	after.press(t, "if true\r", "\x03")
	refused(after)
	twice := newGuardBench(t, rules("allow", "deny reboot"))
	twice.press(t, "if true\r", "reboot\r")
	refused(twice)
	atPrompt := newGuardBench(t, rules("allow", "deny reboot"))
	atPrompt.press(t, "if true\r")
	_, _ = atPrompt.tap.Output().Write([]byte("Password: "))
	refused(atPrompt)
}

func TestGuard_ALineTooLongIsUnverifiedUnderAPolicyThatOnlySignals(t *testing.T) {
	b := newGuardBench(t, rules("allow", "alert reboot"))
	b.press(t, "echo "+strings.Repeat("a", proxycore.MaxLineBytes)+"\r")
	if got := b.events(); len(got) != 1 || got[0] != "session.command_unverified true  the line is too long" {
		t.Fatalf("audited %q", got)
	}
}

// What is typed ahead of a shell may be out of reach of the corrections that follow: when it could
// make another line than the one judged, and one the policy does not simply allow, the line is thrown
// away at the target and typed again.
func TestGuard_ACorrectedLineIsTypedAgainWhenTheTargetMayKeepMore(t *testing.T) {
	again := func(text string) string { return discarded + text + "\r" }
	for _, tc := range []struct {
		name string
		keys []string
		end  string
	}{
		{"erased whole", []string{"reboot", "\x15", "\r"}, "\x15" + again("")},
		{"erased, then another", []string{"reboot ", "\x15", "ls", "\r"}, "ls" + again("ls")},
		{"erased one by one", []string{"true; reboot", strings.Repeat("\x7f", 8), " a", "\r"}, " a" + again("true a")},
		{"a word", []string{"reboot; ls", "\x15", "ls e", "\r"}, "ls e" + again("ls e")},
		{"what is signalled", []string{"passwd ", "\x17", "id", "\r"}, "id" + again("id")},
		{"what cannot be read", []string{"echo )", "\x7f", "a", "\r"}, "a" + again("echo a")},
		{"what stays open", []string{"echo '", "\x7f", "a", "\r"}, "a" + again("echo a")},
		{"nothing of it", []string{"lss", "\x7f", " e", "\x7f", "\r"}, "\x7f\r"},
		{"within one chunk", []string{"reboot \x15ls\r"}, "reboot \x15ls\r"},
		{"within one chunk, after a line", []string{"ls", "\r", "reboot \x15ls\r"}, "reboot \x15ls\r"},
		{"within one chunk, after a Ctrl-C", []string{"ab", "\x03", "reboot \x15ls\r"}, "reboot \x15 ls\r"},
		{"before a Ctrl-C", []string{"reboot ", "\x03", "ls ", "\x7f", "\r"}, "ls \x7f\r"},
		{"another line", []string{"reboot", "\x15", "\r", "ls", "\r"}, "\x15" + again("") + "ls\r"},
		{"more than is looked at", []string{strings.Repeat("a", maxTypedKeys), "\x7f", "\r"}, "a\x7f" + again(strings.Repeat("a", maxTypedKeys-1))},
		{"more texts than are read", []string{strings.Repeat("a", maxKeptTexts+1), "\x15", "\r"}, "\x15" + again("")},
	} {
		b := newGuardBench(t, rules("allow", "deny reboot", "alert passwd"))
		b.press(t, tc.keys...)
		if got := b.sent(); !strings.HasSuffix(got, tc.end) || strings.Count(got, "\x1a") != strings.Count(tc.end, "\x1a") {
			t.Errorf("%s: sent %q, want it to end with %q", tc.name, got, tc.end)
		}
	}
	b := newGuardBench(t, rules("allow", "deny reboot"))
	_, _ = b.tap.Output().Write([]byte("Password: "))
	b.press(t, "a)b", "\x7f", "c", "\r")
	if got := b.sent(); got != "a)b\x7fc\r" {
		t.Errorf("a secret that is only not readable: sent %q", got)
	}
	_, _ = b.tap.Output().Write([]byte("Password: "))
	b.press(t, "reboot ", "\x15", "c", "\r")
	if got := b.sent(); !strings.HasSuffix(got, again("c")) {
		t.Errorf("a secret typed over a command: sent %q", got)
	}
	b = newGuardBench(t, rules("allow", "deny reboot"))
	b.press(t, "\x03", "ls\r", "reboot ", "\x15", "ls", "\r")
	if got := b.sent(); !strings.HasSuffix(got, discarded+" ls\r") {
		t.Errorf("after a Ctrl-C: sent %q", got)
	}
}

// The trial of a policy (ADR-0228, increment (b)) says what the guard does, line after line.
func TestGuard_DoesWhatATrialSays(t *testing.T) {
	trials := [][]string{{
		"ls", "reboot", "sudo passwd bob", "ls | xargs reboot", "bash -c 'reboot'", "$X", "echo )", "", "id",
		"if true; then", "passwd bob", "fi", "for i in 1 2; do", "reboot", "ls", "cat <<E", "reboot", "E", "true && \\", "ls",
	}, {"ls é", "reboot ü", "if true; then", "ls é", "fi", "eval -- reboot", "if true; then reboot", "ls"}}
	for _, p := range []cmdpolicy.Policy{
		rules("allow", "deny reboot", "alert passwd"), rules("allow", "alert reboot", "alert passwd"), rules("deny", "allow ls", "alert id", "allow true"),
	} {
		for _, lines := range trials {
			tried, err := judge.Try(p, lines)
			if err != nil {
				t.Fatal(err)
			}
			b := newGuardBench(t, p)
			for i, line := range lines {
				before, events := len(b.sent()), len(b.events())
				b.press(t, line, "\r")
				got, last := judge.Refused, ""
				if strings.HasSuffix(b.sent()[before:], "\r") {
					got = judge.Sent
				}
				for _, e := range b.events()[events:] {
					if strings.HasPrefix(e, "session.command_alerted") {
						got = judge.Alerted
					}
					if !strings.HasPrefix(e, "session.command_unverified") {
						last = e
					}
				}
				want := tried[i]
				if got != want.Effect || want.Rule > 0 && last != "" && !strings.Contains(last, fmt.Sprintf(" %d ", want.Rule)) {
					t.Errorf("under %v, line %d %q: the guard %s (%s), the trial says %+v", p, i+1, line, got, last, want)
				}
			}
		}
	}
}
