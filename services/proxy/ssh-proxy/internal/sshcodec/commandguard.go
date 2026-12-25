package sshcodec

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"strconv"
	"sync"
	"time"

	"github.com/openbastion/openbastion/pkg/commandjudge"
	"github.com/openbastion/openbastion/pkg/commandpolicy"
	"github.com/openbastion/openbastion/pkg/proxycore"
)

// CommandAuditor writes the events of a command policy, attributed to the operator. Its
// implementation is infrastructure.AuditHTTPClient.
type CommandAuditor interface {
	EmitEventWithDetails(ctx context.Context, actorID, action, resourceType, resourceID string, details map[string]string, success bool) error
}

// CommandTap follows the line the operator types and has it recorded: proxycore.RecordingTap. What
// is judged is what it recorded, so that the recording and the verdict never disagree.
type CommandTap interface {
	WriteKey(b byte) (*proxycore.SubmittedLine, error)
	PendingLine() string
	RecordEvent(ctx context.Context, event string) error
}

// ErrCommandAlertNotRecorded ends a session whose policy only alerts: Audit did not take an alert,
// and the line could not be taken back from the target for certain.
var ErrCommandAlertNotRecorded = errors.New("sshcodec: the alert of a command was not recorded")

const (
	auditCommandAlerted    = "session.command_alerted"
	auditCommandRefused    = "session.command_refused"
	auditCommandUnverified = "session.command_unverified"

	commandAuditTimeout = 5 * time.Second

	// refusedInputQuiet is how long the input must be silent after a refusal before it is taken
	// again: the lines of a paste that follow the refused one are not commands of their own.
	refusedInputQuiet = 200 * time.Millisecond

	// shellSettle is how long the shell is left to take a key before the next ones.
	//
	// The start of a line waits after the Enter before it: a shell that takes an Enter changes the
	// mode of its terminal, and what is queued at that moment can no longer be erased. Ctrl-U would
	// leave it for the next Enter.
	//
	// Everything waits after Ctrl-C: bash loses the first letter of the line that follows a Ctrl-C
	// and a Ctrl-U read together, and "xrm" runs rm.
	shellSettle = 100 * time.Millisecond

	keyBell       = 0x07
	keyCtrlC      = 0x03
	keyCtrlD      = 0x04
	keyBackspace  = 0x08
	keyCtrlU      = 0x15
	keyCtrlW      = 0x17
	keyEscape     = 0x1b
	keyDelete     = 0x7f
	maxSequence   = 8 // enough to tell a paste marker, as in proxycore
	policyMessage = "\r\nopenbastion: %s\r\n"
)

// commandGuard judges each line an operator submits before the key that submits it reaches the
// target (ADR-0228). It is a guardrail, not a security boundary.
//
// A policy that can refuse a line only lets through keys whose effect on the line is known: what the
// shell holds is then what was typed. The other keys are dropped, with a bell.
type commandGuard struct {
	ctx      context.Context
	judge    *commandjudge.Judge
	policy   commandpolicy.Policy
	blocking bool
	tap      CommandTap
	target   io.Writer
	operator io.Writer
	audit    CommandAuditor
	actorID  string
	session  string

	keys       keyReader
	dropping   bool      // the input that follows a refusal is not taken
	lastInput  time.Time // while dropping
	lastEnter  time.Time // when the target last got one
	lastCtrlC  time.Time
	sent       bool // the target has part of the line being typed
	unverified bool // session.command_unverified is written
}

func (c *Codec) newCommandGuard(ctx context.Context, target, operator io.Writer) (*commandGuard, error) {
	if c.CommandPolicy.Empty() {
		return nil, nil
	}
	if c.CommandTap == nil || c.CommandAudit == nil || c.ActorID == "" || c.SessionID == "" {
		return nil, fmt.Errorf("sshcodec: a command policy needs a recording tap, an auditor and the session's identity")
	}
	judge, err := commandjudge.New(c.CommandPolicy)
	if err != nil {
		return nil, fmt.Errorf("sshcodec: %w", err)
	}
	return &commandGuard{
		ctx: ctx, judge: judge, policy: c.CommandPolicy, blocking: c.CommandPolicy.Blocking(),
		tap: c.CommandTap, target: target, operator: operator,
		audit: c.CommandAudit, actorID: c.ActorID, session: c.SessionID,
	}, nil
}

// write takes what the operator typed. The caller serializes it with the injection of secrets.
func (g *commandGuard) write(p []byte) error {
	if g.dropping && !g.keys.pasting && time.Since(g.lastInput) >= refusedInputQuiet {
		g.dropping = false
	}
	var out []byte // what the target gets next: a line that is whole is judged before it gets any of it
	bell := false
	for _, b := range p {
		kind := g.keys.next(b)
		if g.dropping {
			if kind != keyPlain || b != keyCtrlC {
				continue
			}
			g.dropping = false
		}
		ctrlC := kind == keyPlain && b == keyCtrlC
		send := []byte{b}
		if g.blocking {
			if kind != keyPlain {
				bell = bell || kind == keyLost
				continue
			}
			if send = g.follow(b); send == nil {
				bell = true
				continue
			}
		} else if kind == keyPlain && b == keyCtrlD && g.judge.InConstruct() {
			g.reportUnverified("unfinished") // the end of the input runs a here-document as it stands
		}
		if ctrlC {
			g.judge.Reset()
		}
		var line *proxycore.SubmittedLine
		for _, k := range send {
			var err error
			if line, err = g.tap.WriteKey(k); err != nil {
				return err
			}
		}
		if ctrlC { // not part of a line that may be refused
			if err := g.interrupt(append(out, send[:len(send)-1]...)); err != nil {
				return err
			}
			out = out[:0]
			continue
		}
		if line == nil {
			out = append(out, send...)
			continue
		}
		run, err := g.submitted(*line)
		if err != nil {
			return err
		}
		if !run {
			out, g.dropping = out[:0], true
			continue
		}
		if err := g.send(append(out, b), g.lastCtrlC); err != nil {
			return err
		}
		out, g.sent, g.lastEnter = out[:0], false, time.Now()
	}
	if g.dropping {
		g.lastInput = time.Now()
	}
	if len(out) > 0 {
		after := g.lastEnter
		if g.lastCtrlC.After(after) {
			after = g.lastCtrlC
		}
		if err := g.send(out, after); err != nil {
			return err
		}
		g.sent = true
	}
	if bell {
		_, err := g.operator.Write([]byte{keyBell})
		return err
	}
	return nil
}

// send gives the target keys, once it has had the time to take the one it got at after.
func (g *commandGuard) send(keys []byte, after time.Time) error {
	if wait := shellSettle - time.Since(after); wait > 0 {
		select {
		case <-time.After(wait):
		case <-g.ctx.Done():
			return g.ctx.Err()
		}
	}
	_, err := g.target.Write(keys)
	return err
}

// interrupt sends Ctrl-C, after the keys that must have been taken before it: the terminal drops
// what is still queued.
func (g *commandGuard) interrupt(before []byte) error {
	var sent time.Time
	if len(before) > 0 {
		if err := g.send(before, g.lastCtrlC); err != nil {
			return err
		}
		sent = time.Now()
	}
	err := g.send([]byte{keyCtrlC}, sent)
	g.lastCtrlC = time.Now()
	return err
}

// follow returns the keys the target gets for b under a blocking policy: none for a key whose effect
// is not known.
//
// Letters outside ASCII are not known: in a locale of one byte, readline takes their bytes for Meta
// keys, and some of those recall the history.
func (g *commandGuard) follow(b byte) []byte {
	switch {
	case b == '\r', b == '\n', b >= 0x20 && b < keyDelete, b == keyCtrlU:
		return []byte{b}
	case b == keyDelete, b == keyBackspace:
		return []byte{keyDelete} // some shells take Ctrl-H for a letter
	case b == keyCtrlW:
		// A terminal and readline do not agree on what a word is: the line is typed again.
		return append([]byte{keyCtrlU}, proxycore.WithoutLastWord(g.tap.PendingLine())...)
	case b == keyCtrlC:
		if g.tap.PendingLine() != "" { // a shell that ignores the signal keeps it
			return []byte{keyCtrlU, keyCtrlC}
		}
		return []byte{keyCtrlC}
	case b == keyCtrlD && g.tap.PendingLine() == "" && !g.judge.InConstruct():
		return []byte{b} // otherwise it would run a line, or a here-document, that was not judged
	}
	return nil
}

// submitted judges a line that is recorded, and reports whether the target may run it. When it may
// not, the line is erased there and the operator has read why.
func (g *commandGuard) submitted(line proxycore.SubmittedLine) (bool, error) {
	open := g.judge.Open()
	verdict := g.judge.Line(commandjudge.Line{Text: line.Text, Secret: line.Secret, Unfollowed: line.Unfollowed, Truncated: line.Truncated})
	if !g.blocking {
		if line.Unfollowed {
			g.reportUnverified("unfollowed_key")
		} else if verdict.Unreadable != "" {
			g.reportUnverified(string(verdict.Unreadable))
		}
	}
	details := map[string]string{"rule": "default"}
	reason := "no rule of the account's command policy allows this command"
	switch {
	case verdict.Unreadable != "":
		details = map[string]string{"rule": "unreadable", "reason": string(verdict.Unreadable)}
		reason = "the proxy cannot tell which commands this line runs (" + string(verdict.Unreadable) + ")"
	case verdict.Rule > 0:
		details["rule"] = strconv.Itoa(verdict.Rule)
		reason = fmt.Sprintf("rule %d of the account's command policy refuses it", verdict.Rule)
		if !line.Secret { // the program would be the first word of what may be a password
			details["program"] = verdict.Program
			reason += " (" + g.policy.Rules[verdict.Rule-1].String() + ")"
		}
	}
	switch verdict.Outcome {
	case commandpolicy.Allow:
		return true, nil
	case commandpolicy.Alert:
		err := g.emit(auditCommandAlerted, details, true)
		if err == nil {
			return true, nil
		}
		log.Printf("ssh-proxy: session %s: the alert of a command was not recorded, the command is not run: %v", g.session, err)
		if line.Unfollowed && g.sent || g.keys.pasting && !g.blocking {
			return false, ErrCommandAlertNotRecorded // Ctrl-U might leave some of it
		}
		reason = "its alert could not be recorded"
		return false, g.refuse(open, reason)
	}
	if err := g.emit(auditCommandRefused, details, false); err != nil {
		log.Printf("ssh-proxy: session %s: a command was refused, and Audit did not record it: %v", g.session, err)
	}
	return false, g.refuse(open, reason)
}

// refuse takes the line back from the target, which never got the key that would run it, and says why.
func (g *commandGuard) refuse(open bool, reason string) error {
	g.judge.Reset()
	var erase []byte
	if g.sent {
		erase = []byte{keyCtrlU}
	}
	var err error
	if open { // the lines before it, that wait for their end
		err = g.interrupt(erase)
	} else if g.sent {
		err = g.send(erase, g.lastCtrlC)
	}
	if err != nil {
		return err
	}
	g.sent = false
	if err := g.tap.RecordEvent(g.ctx, "[the line above was refused and not run: "+reason+"]"); err != nil {
		return err
	}
	_, err = fmt.Fprintf(g.operator, policyMessage, "command not run: "+reason+".")
	return err
}

// reportUnverified says, once in the session, that its alerts may be incomplete.
func (g *commandGuard) reportUnverified(reason string) {
	if g.unverified {
		return
	}
	if err := g.emit(auditCommandUnverified, map[string]string{"reason": reason}, true); err != nil {
		log.Printf("ssh-proxy: session %s: Audit did not record that its commands are not all verified: %v", g.session, err)
		return // the next such line tries again
	}
	g.unverified = true
}

func (g *commandGuard) emit(action string, details map[string]string, success bool) error {
	// A session being cut still says what it refused.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(g.ctx), commandAuditTimeout)
	defer cancel()
	return g.audit.EmitEventWithDetails(ctx, g.actorID, action, "session", g.session, details, success)
}

// beforeSecret prepares the terminal for a secret typed by the proxy and its Enter, which nothing
// judges: they must run neither what the operator left on the line nor an open construct.
func (g *commandGuard) beforeSecret() error {
	if g.judge.InConstruct() {
		return proxycore.ErrSecretInjectionInvalid
	}
	if g.tap.PendingLine() == "" {
		return nil
	}
	if _, err := g.tap.WriteKey(keyCtrlU); err != nil {
		return err
	}
	_, err := g.target.Write([]byte{keyCtrlU})
	return err
}

// keyKind is what a byte of the operator's terminal is.
type keyKind int

const (
	keyPlain keyKind = iota // a character or a control key
	keyPart                 // inside a sequence, or the end of one the terminal sent by itself
	keyLost                 // the end of a sequence that is a key: an arrow, Alt and a letter
)

// keyReader tells keys from escape sequences the way proxycore.RecordingTap does.
type keyReader struct {
	state   byte // 0, or keyEscape, '[' or 'O' inside a sequence
	params  []byte
	pasting bool
}

func (k *keyReader) next(b byte) keyKind {
	if b == keyEscape {
		k.state = keyEscape
		return keyPart
	}
	if b < 0x20 { // a key of its own, even inside a sequence
		k.state = 0
	}
	switch k.state {
	case keyEscape:
		if b == '[' || b == 'O' {
			k.state, k.params = b, k.params[:0]
			return keyPart
		}
		k.state = 0
		return keyLost
	case 'O':
		k.state = 0
		return keyLost
	case '[':
		if b < 0x40 || b > 0x7e {
			if len(k.params) < maxSequence {
				k.params = append(k.params, b)
			}
			return keyPart
		}
		k.state = 0
		if !proxycore.TerminalReport(k.params, b) {
			return keyLost
		}
		if b == '~' {
			k.pasting = string(k.params) == "200"
		}
		return keyPart
	}
	return keyPlain
}

// serializedWriter lets the guard write to the operator between two pieces of the target's output.
type serializedWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (s *serializedWriter) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.w.Write(p)
}
