package cmdguard

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"strconv"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/openbastion/openbastion/pkg/cmdpolicy"
	"github.com/openbastion/openbastion/pkg/cmdpolicy/judge"
	"github.com/openbastion/openbastion/pkg/proxycore"
)

// Auditor writes the events of a command policy (ADR-0228 § 9).
type Auditor interface {
	EmitEventWithDetails(ctx context.Context, actorID, action, resourceType, resourceID string, details map[string]string, success bool) error
}

// Lines is what the guard needs of the Recording Tap: each byte is recorded as before, and
// the line it submits comes back to be judged.
type Lines interface {
	Keystroke(b byte) (line proxycore.SubmittedLine, submitted bool, err error)
	Pending() int
	LastWord() int
	AtSecretPrompt() bool
	RecordEvent(ctx context.Context, event string) error
}

// Policy is the command policy of a session (ADR-0228), frozen when it was connected.
type Policy struct {
	Policy  cmdpolicy.Policy
	Audit   Auditor
	ActorID string   // whose session it is, from the Session Broker
	Reviews Reviewer // mandatory for a policy with "review"
}

const (
	// commandAuditTimeout bounds how long a line waits for the audit.
	commandAuditTimeout = 5 * time.Second
	// refusalQuiet is the silence that ends what follows a refusal: the rest of a paste comes
	// faster, a person who reads the refusal does not.
	refusalQuiet = 250 * time.Millisecond

	// enterSettle is how long a resize or a Ctrl-C waits for the line before it to be read, and resizeSettle
	// how long the target may take to learn of a resize: nothing says when it did.
	enterSettle  = 100 * time.Millisecond
	resizeSettle = time.Second

	// interruptSettle is how long a shell is left alone after Ctrl-C, to be done with it.
	interruptSettle = 100 * time.Millisecond

	ctrlC, ctrlD, ctrlU, ctrlW, ctrlZ, esc, del = 0x03, 0x04, 0x15, 0x17, 0x1a, 0x1b, 0x7f
)

// unfollowedKeys is why a line could not be read under a policy that only signals.
const unfollowedKeys = "keys the proxy cannot follow were used"

// resizedWithin is why else: a shell may have lost the beginning of the line (see write).
const resizedWithin = "the terminal changed size while the line was typed"

// eraseLine empties the line of a shell wherever its cursor is, without running it: Ctrl-U,
// Ctrl-E, Ctrl-U. The first Ctrl-U also ends a chord or a search the shell was in; under a
// blocking policy the cursor is at the end already.
var eraseLine = []byte{ctrlU, 0x05, ctrlU}

// Notice is what the operator reads when a session opens under a blocking policy.
const Notice = "\r\nopenbastion: a command policy applies to this account. " +
	"Completion, history, cursor keys, letters outside ASCII and full-screen programs are off; a line the proxy cannot read is refused.\r\n"

// Guard stands between the operator and the target of a session under a command policy. It
// is the only writer of the operator's keys, and is used under Input's lock.
type Guard struct {
	ctx       context.Context
	policy    Policy
	digest    string
	sessionID string
	accountID string
	blocking  bool
	judge     *judge.Judge
	lines     Lines
	operator  io.Writer
	now       func() time.Time

	keys       keyFilter
	tooLong    bool      // more was typed than the proxy keeps of a line: it is not sent, and not run
	unsent     bool      // a letter outside ASCII was typed: it is not sent, and the line not run
	dropping   bool      // a line was refused: what comes with it is not sent
	lastInput  time.Time // while dropping
	unverified bool      // session.command_unverified is written

	interrupted     bool // Ctrl-C is the last thing sent
	interruptedAt   time.Time
	pause           func(time.Duration)
	interruptedLine bool      // the line being typed is the first since Ctrl-C
	shield          bool      // the line at the target begins with a space the operator did not type
	everInterrupted bool      // a Ctrl-C was sent in this session
	begun           time.Time // when the first part of the line being typed was sent; zero if none was
	typed           []byte    // its keys, erasures included, under a blocking policy

	sizing    sync.Mutex // no resize between the decision on a line and its Enter; taken after lock
	resizedAt time.Time
	enteredAt time.Time

	lock  sync.Locker     // of the operator's input: write and the others run under it
	held  *heldLine       // the line another person is deciding of; nothing is sent meanwhile
	block recordedBlock   // the construct being typed, as the recording has it
	last  <-chan struct{} // closed when the previous review is over at the Session Broker

	reviewEvery, reviewFor time.Duration
}

// Session is a session under a command policy.
type Session struct {
	SessionID, AccountID string
	// Recorder is the Recording Tap of the session; one that is not Lines cannot serve a policy.
	Recorder io.Writer
	Commands Policy
}

// New returns nil when the policy changes nothing to a session, and an error when it cannot be
// applied: the session must then not start. The guard tells the operator what it refuses through
// operator, which must bear being written to by several goroutines (see SyncWriter).
func New(ctx context.Context, operator io.Writer, c Session) (*Guard, error) {
	policy, err := c.Commands.Policy.Normalized()
	if err != nil {
		return nil, fmt.Errorf("cmdguard: the command policy of the account: %w", err)
	}
	if policy.Inert() {
		return nil, nil
	}
	lines, ok := c.Recorder.(Lines)
	if !ok || c.Commands.Audit == nil || c.Commands.ActorID == "" || c.SessionID == "" || c.AccountID == "" {
		return nil, errors.New("cmdguard: a command policy needs the recording tap, the audit, and the actor, session and account it is for")
	}
	if policy.Reviews() && c.Commands.Reviews == nil {
		return nil, errors.New("cmdguard: a command policy with a review needs the Session Broker")
	}
	digest, err := policy.Digest()
	if err != nil {
		return nil, err
	}
	g := &Guard{ctx: ctx, policy: c.Commands, digest: digest, sessionID: c.SessionID, accountID: c.AccountID,
		blocking: policy.Blocking(), judge: judge.New(policy), lines: lines, operator: operator, now: time.Now, pause: time.Sleep, lock: new(sync.Mutex), reviewEvery: reviewPoll, reviewFor: reviewLimit}
	g.policy.Policy = policy
	return g, nil
}

// write passes the operator's keys on to the target. A byte that submits a line is held until the
// line is recorded, judged, and signalled if need be. An error ends the session: the recorder did
// not acknowledge a line (ADR-0008), or the target is gone.
func (g *Guard) write(p []byte, target io.Writer) error {
	if g.held != nil {
		return g.whileHeld(p, target)
	}
	if g.dropping {
		now := g.now()
		quiet := now.Sub(g.lastInput) >= refusalQuiet
		g.lastInput = now
		if !quiet {
			return nil
		}
		g.dropping = false
	}
	var out []byte // accepted, not sent yet: never more than the line being typed
	ring := g.blocking && g.keys.start()
	for i, b := range p {
		send := []byte{b}
		if g.blocking {
			pass, bell := g.keys.next(b)
			ring = ring || bell
			if !pass {
				continue
			}
			switch {
			case b == ctrlD && g.lines.Pending() > 0:
				// On a line, Ctrl-D is not an end of input: a shell lists what could complete it, a
				// program may take it as it is.
				ring = true
				continue
			case b == ctrlW:
				// What a word is differs from one shell to another: the proxy removes its own.
				send = bytes.Repeat([]byte{del}, g.lines.LastWord())
			case b == del || b == 0x08:
				if g.shielded() && g.lines.Pending() == 0 {
					continue // there is only the space of the proxy
				}
				send = []byte{del}
			case b == ctrlU && g.shielded():
				send = []byte{ctrlU, ' '}
			case b == ctrlD && g.shielded():
				send = []byte{ctrlU, ctrlD, ' '} // a line of one space is not an empty one
			case b == ctrlC:
				if g.interrupted {
					continue // nothing was sent since the last one
				}
				if err := g.interrupt(out, target); err != nil {
					return err
				}
				out, send = out[:0], nil
			case b >= 0x20 && g.lines.Pending() >= proxycore.MaxLineBytes:
				g.tooLong = true
				continue
			case b >= 0x80 && !g.lines.AtSecretPrompt(): // a secret is read by a program, not by readline
				g.unsent, ring = true, true
				continue
			}
		}
		line, submitted, err := g.lines.Keystroke(b)
		if errors.Is(err, proxycore.ErrLineGivenUp) {
			return g.givenUp(line, target)
		}
		if err != nil {
			return err
		}
		if b == ctrlC {
			g.judge.Reset()
			g.newLine()
			g.interruptedLine = true
		}
		if b == ctrlC || b == ctrlU {
			g.tooLong, g.unsent = false, false
		}
		if submitted {
			afterInterrupt := g.interruptedLine
			g.interruptedLine = false
			inConstruct := g.judge.Open() && !line.Secret
			begun := g.begun
			keepsMore := !begun.IsZero() && g.mayKeepMore(line)
			review, err := g.enter(line, append(out, send...), keepsMore, afterInterrupt, inConstruct, target)
			if err != nil || g.dropping {
				return err
			}
			if review != nil {
				g.hold(review, target)
				return g.whileHeld(p[i+1:], target)
			}
			out = out[:0]
			continue
		}
		out = append(out, send...)
		if g.blocking && b != ctrlC && len(g.typed) <= maxTypedKeys {
			g.typed = append(g.typed, send...)
		}
	}
	if ring {
		_, _ = g.operator.Write([]byte{0x07})
	}
	if g.begun.IsZero() && len(out) > 0 {
		g.begun = g.now()
	}
	return g.send(out, target)
}

// enter decides of a line that was submitted, whose keys that the target does not have yet end with Enter,
// and sends them, or refuses the line, or returns it to be held for its review.
func (g *Guard) enter(line proxycore.SubmittedLine, keys []byte, keepsMore, afterInterrupt, inConstruct bool, target io.Writer) (*heldLine, error) {
	g.sizing.Lock()
	defer g.sizing.Unlock()
	begun := g.begun
	losesSome := g.blocking && g.lost(begun) && (!line.Secret || g.losesRefused())
	refusal, review := g.submitted(line, afterInterrupt, inConstruct)
	g.newLine()
	if refusal != "" {
		return nil, g.refuse(refusal, inConstruct, !begun.IsZero(), target)
	}
	enter := keys[len(keys)-1]
	switch {
	case keepsMore:
		g.shield = g.shield || g.everInterrupted
		keys = append(append(g.discardKeys(), line.Text...), enter)
	case losesSome:
		keys = g.retyped(line.Text, enter)
	}
	if review != nil {
		return &heldLine{review: *review, text: line.Text, keys: keys, inConstruct: inConstruct, begun: begun}, nil
	}
	err := g.send(keys, target)
	g.shield, g.enteredAt = false, g.now()
	return nil, err
}

// retyped is a line that the target may have lost a part of, typed again whole.
func (g *Guard) retyped(text string, enter byte) []byte {
	g.shield = g.shield || g.everInterrupted
	return append(append(bytes.Clone(g.eraseKeys()), text...), enter)
}

// send gives accepted keys to the target.
func (g *Guard) send(keys []byte, target io.Writer) error {
	if len(keys) == 0 {
		return nil
	}
	if err := g.ready(target); err != nil {
		return err
	}
	_, err := target.Write(keys)
	return err
}

// ready makes the target fit to receive keys, if a Ctrl-C was the last one. A shell that ignores
// Ctrl-C kept what was typed: the line is erased. And bash 5.2, interrupted while it handles a key,
// runs the next line without its first character, however long one waits: "xreboot" would run
// "reboot". The line therefore begins with a space, whose loss changes nothing.
func (g *Guard) ready(target io.Writer) error {
	if !g.interrupted {
		return nil
	}
	if wait := interruptSettle - g.now().Sub(g.interruptedAt); wait > 0 {
		g.pause(wait)
	}
	g.interrupted, g.shield = false, true
	return g.erase(target)
}

// shielded says whether the line begins, or will, with the space that ready puts there.
func (g *Guard) shielded() bool { return g.shield || g.interrupted }

// erase empties the line at the target.
func (g *Guard) erase(target io.Writer) error {
	_, err := target.Write(g.eraseKeys())
	return err
}

func (g *Guard) eraseKeys() []byte {
	if g.shield {
		return append(bytes.Clone(eraseLine), ' ')
	}
	return eraseLine
}

// discard makes sure that a line never runs. Erasing it is enough at a prompt. But what is typed
// ahead, while a command runs, waits in the terminal of the target, which keeps it out of reach of
// Ctrl-U once a shell has started and ended its editor meanwhile. Only an interrupt character throws
// that away. Ctrl-Z rather than Ctrl-C: a shell ignores it, and a program that was running is
// suspended, not killed. The line is erased before it too: some command lines take Ctrl-Z as Enter.
func (g *Guard) discard(target io.Writer) error {
	_, err := target.Write(g.discardKeys())
	return err
}

func (g *Guard) discardKeys() []byte {
	return append(append(bytes.Clone(eraseLine), ctrlZ), g.eraseKeys()...)
}

const (
	// maxTypedKeys and maxKeptTexts bound what is looked at for one line; beyond, the target is
	// taken to keep something else.
	maxTypedKeys = 1024
	maxKeptTexts = 64
)

// mayKeepMore says whether the target may run something else than a line that the operator
// corrected, and that the policy would not let pass unnoticed. What is typed ahead of a shell may be
// out of reach of the corrections that follow (see discard): the text at the target is then what was
// typed at some moment, followed by the rest. The line is in that case thrown away and typed again.
func (g *Guard) mayKeepMore(line proxycore.SubmittedLine) bool {
	last := bytes.LastIndexAny(g.typed, string([]byte{del, ctrlU}))
	if last < 0 {
		return false
	}
	if len(g.typed) > maxTypedKeys {
		return true
	}
	seen := map[string]bool{line.Text: true}
	var kept []byte
	for i := 0; i < last; i++ {
		kept = edited(kept, g.typed[i])
		if g.typed[i+1]&0xc0 == 0x80 {
			continue // within a character
		}
		text := bytes.Clone(kept)
		var rest []byte
		for _, b := range g.typed[i+1:] {
			rest = edited(rest, b)
		}
		text = append(text, rest...)
		if seen[string(text)] {
			continue
		}
		if seen[string(text)] = true; len(seen) > maxKeptTexts {
			return true
		}
		j := judge.New(g.policy.Policy)
		if line.Secret {
			if j.Secret(string(text)).Outcome != cmdpolicy.Allow {
				return true
			}
		} else if v := j.Line(string(text)); v.Outcome != cmdpolicy.Allow || v.Unreadable != "" || j.Open() {
			return true
		}
	}
	return false
}

// resize runs send, which changes the size of the target's terminal. The shell of BusyBox, waiting for a key,
// then starts its line again from nothing: "x", a resize and "reboot" run "reboot". What a line of a resize
// lost is therefore typed again (see lost), and no resize goes with an Enter: it could overtake the line.
func (g *Guard) resize(send func() error) error {
	g.sizing.Lock()
	defer g.sizing.Unlock()
	g.letEnterSettle()
	g.resizedAt = g.now()
	return send()
}

// letEnterSettle leaves the target the time to read the last line that was submitted.
func (g *Guard) letEnterSettle() {
	if wait := enterSettle - g.now().Sub(g.enteredAt); wait > 0 {
		g.pause(wait)
	}
}

// lost says whether the target may have lost the beginning of a line of which a part was sent at begun: its
// terminal changed size since, or so shortly before that it may have learned of it later.
func (g *Guard) lost(begun time.Time) bool {
	return !begun.IsZero() && !g.resizedAt.IsZero() && !g.resizedAt.Before(begun.Add(-resizeSettle))
}

// losesRefused says whether what remains at the target of a secret that lost its beginning is refused. A
// secret is typed again only then: a program that reads one loses nothing.
func (g *Guard) losesRefused() bool {
	if len(g.typed) > maxTypedKeys {
		return true
	}
	for i := range g.typed {
		var rest []byte
		for _, b := range g.typed[i:] {
			rest = edited(rest, b)
		}
		if judge.New(g.policy.Policy).Secret(string(rest)).Outcome != cmdpolicy.Allow {
			return true
		}
	}
	return false
}

// newLine forgets how the line was typed.
func (g *Guard) newLine() {
	g.begun, g.typed = time.Time{}, g.typed[:0]
}

// edited is a line after a key that the guard sends.
func edited(line []byte, b byte) []byte {
	switch {
	case b == ctrlU:
		return line[:0]
	case b == del:
		_, size := utf8.DecodeLastRune(line)
		return line[:len(line)-size]
	case b < 0x20:
		return line
	}
	return append(line, b)
}

// beforeSecret leaves nothing before a secret that the proxy types.
func (g *Guard) beforeSecret(target io.Writer) error {
	if err := g.ready(target); err != nil || !g.shield {
		return err
	}
	g.shield = false
	return g.erase(target)
}

// interrupt sends Ctrl-C after the keys already accepted. bash, interrupted while it reads a line, can run it
// without its first character: "xreboot" and Enter, then Ctrl-C at once, would run "reboot".
func (g *Guard) interrupt(keys []byte, target io.Writer) error {
	g.letEnterSettle()
	if err := g.send(append(keys, ctrlC), target); err != nil {
		return err
	}
	g.interrupted, g.everInterrupted, g.interruptedAt = true, true, g.now()
	return nil
}

// submitted decides of a line that the recorder has acknowledged. It returns why the line is
// refused, for the operator, or the review it waits for, or nothing when it may run.
func (g *Guard) submitted(line proxycore.SubmittedLine, afterInterrupt, inConstruct bool) (refusal string, review *Review) {
	if !line.Secret {
		g.block.add(line, inConstruct)
	}
	var v judge.Verdict
	if line.Secret {
		v = g.judge.Secret(line.Text)
	} else {
		v = g.judge.Line(line.Text)
		if line.Unfollowed && !g.blocking {
			v.Unreadable = unfollowedKeys
		}
		if !g.blocking && !g.begun.IsZero() && !g.resizedAt.Before(g.begun) && v.Unreadable == "" {
			v.Unreadable = resizedWithin
		}
		if afterInterrupt && !g.blocking && v.Outcome != cmdpolicy.Alert && line.Text != "" {
			// No space was added under this policy (see ready): what a shell may run instead counts too.
			if w := judge.New(g.policy.Policy).Line(line.Text[1:]); w.Outcome == cmdpolicy.Alert {
				v.Outcome, v.Rule = w.Outcome, w.Rule
			}
		}
	}
	if g.unsent {
		v.Unreadable, g.unsent = judge.UnreadableLetter, false
	}
	if g.tooLong || line.Truncated && !line.Secret {
		v.Unreadable = judge.UnreadableLength
	}
	g.tooLong = false

	effect := v.Effect(g.blocking) // the decision a trial of the policy gives too
	if effect == judge.Refused && v.Outcome.Severity() > cmdpolicy.Review.Severity() {
		g.auditRefusal(g.ruleDetails(v))
		if v.Rule == judge.Otherwise {
			return "this command is not among those the account's command policy allows", nil
		}
		return fmt.Sprintf("rule %d of the account's command policy refuses %q", v.Rule, g.policy.Policy.Rules[v.Rule-1].Command), nil
	}
	if effect == judge.Refused {
		g.auditRefusal(map[string]string{"rule": "unreadable", "reason": v.Unreadable})
		return v.Unreadable + ", and the account's command policy refuses what the proxy cannot read", nil
	}
	if effect == judge.Reviewed {
		return g.reviewOf(v, line)
	}
	const notSignalled = "the command must be signalled, and the audit does not answer"
	if v.Unreadable != "" && !g.unverified {
		if g.emit("session.command_unverified", map[string]string{"reason": v.Unreadable}, true) != nil {
			return notSignalled, nil
		}
		g.unverified = true
	}
	if effect == judge.Alerted {
		if g.emit("session.command_alerted", g.ruleDetails(v), true) != nil {
			return notSignalled, nil
		}
	}
	return "", nil
}

// ruleDetails names the rule, by its rank and its program. Both come from the policy: nothing the
// operator typed is written, since a password typed at the wrong prompt is a line too.
func (g *Guard) ruleDetails(v judge.Verdict) map[string]string {
	if v.Rule == judge.Otherwise {
		return map[string]string{"rule": "otherwise"}
	}
	return map[string]string{"rule": strconv.Itoa(v.Rule), "program": g.policy.Policy.Rules[v.Rule-1].Program()}
}

// auditRefusal writes a refusal. The line does not run whether the audit answers or not.
func (g *Guard) auditRefusal(details map[string]string) {
	_ = g.emit("session.command_refused", details, false)
}

func (g *Guard) emit(action string, details map[string]string, success bool) error {
	// A session that is being cut still says what it did not run.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(g.ctx), commandAuditTimeout)
	defer cancel()
	details["account_id"], details["policy_sha256"] = g.accountID, g.digest
	err := g.policy.Audit.EmitEventWithDetails(ctx, g.policy.ActorID, action, "session", g.sessionID, details, success)
	if err != nil {
		log.Printf("command-guard: session %s: %s was not audited: %v", g.sessionID, action, err)
	}
	return err
}

// refuse erases the line at the target, whose Enter is not sent, and tells the operator why. What
// comes with the line, a paste most often, is dropped until the operator pauses.
func (g *Guard) refuse(why string, inConstruct, begun bool, target io.Writer) error {
	if err := g.drop(inConstruct, begun, target); err != nil {
		return err
	}
	// The line is recorded already, as if it had run: whoever reads the recording must know it did not.
	if err := g.lines.RecordEvent(context.WithoutCancel(g.ctx), notRunMark(why)); err != nil {
		return err
	}
	_, _ = io.WriteString(g.operator, "\r\nopenbastion: refused, nothing was run: "+why+". Press Enter for a prompt.\r\n")
	return nil
}

// givenUp erases a line that the operator gave up while it waited for its recording (ADR-0245). The tap
// says so in the recording, before anything else is recorded.
func (g *Guard) givenUp(line proxycore.SubmittedLine, target io.Writer) error {
	begun := !g.begun.IsZero()
	g.newLine()
	g.tooLong, g.unsent, g.interruptedLine = false, false, false
	// A program that asks for a secret has no line to erase: Ctrl-C ends the question, as they asked.
	return g.drop(g.judge.Open() || line.Secret, begun, target)
}

// drop erases, at the target, a line whose Enter is not sent.
func (g *Guard) drop(inConstruct, begun bool, target io.Writer) error {
	g.judge.Reset()
	g.dropping, g.lastInput = true, g.now()
	var err error
	switch {
	case inConstruct:
		g.interruptedLine = true
		err = g.interrupt(nil, target) // the next keys come after an empty line
	case g.interrupted:
		err = g.ready(target)
	case !begun:
	default:
		// Permitted lines that the target had not read are thrown away too: the next one may again be
		// the first that a shell reads since Ctrl-C.
		g.shield = g.shield || g.everInterrupted
		err = g.discard(target)
	}
	return err
}

// notRunMark is what the recording says after a line that did not run.
func notRunMark(why string) string { return "[the line above was refused and not run: " + why + "]" }

// Blocking says whether the policy can refuse a line: the operator then reads Notice. It is false
// without a guard.
func (g *Guard) Blocking() bool { return g != nil && g.blocking }

// pendingLine says whether a line is at the target, or on its way, that did not run: one the
// operator did not submit, or one that waits for its review. A secret typed after it would run it.
func (g *Guard) pendingLine() bool { return g.held != nil || g.lines.Pending() > 0 }

// openConstruct says whether the shell waits for the rest of a construct: a secret typed there would
// be a part of a command, or of a text that it writes. A program that asks for one is not that shell,
// whatever was typed to another program before.
func (g *Guard) openConstruct() bool { return g.judge.Open() && !g.lines.AtSecretPrompt() }

// end erases, when the operator's input ends, a line they did not submit: a shell may run what is
// left at the end of its input.
func (g *Guard) end(target io.Writer) {
	if g.held != nil {
		_ = g.giveUp(reviewAbandoned, target)
	}
	g.eraseUnsent(target)
}

func (g *Guard) eraseUnsent(target io.Writer) {
	if g.blocking && (g.pendingLine() || g.interrupted) {
		g.shield = false
		_ = g.discard(target)
	}
}

// keyFilter lets through, under a blocking policy, the only keys whose effect on the line of a shell
// the proxy knows: characters, Enter, backspace, Ctrl-C, Ctrl-D, Ctrl-U and Ctrl-W.
type keyFilter struct {
	state  int
	params []byte
}

const (
	keyPlain  = iota
	keyEscape // after ESC
	keyCSI    // after ESC [
	keySS3    // after ESC O
)

// start is called when input arrives. An ESC that ended the previous one was the key itself, not
// the start of a sequence.
func (k *keyFilter) start() bool {
	if k.state == keyEscape {
		k.state = keyPlain
		return true
	}
	return false
}

// next says whether a byte passes, and whether the operator hears that a key was withheld. What a
// terminal sends by itself, the marks of a paste above all, is withheld in silence: without them a
// shell reads a paste as if it were typed, one line at a time, as the proxy does.
func (k *keyFilter) next(b byte) (pass, bell bool) {
	if b < 0x20 && k.state != keyPlain {
		k.state, bell = keyPlain, true
	}
	switch k.state {
	case keyEscape:
		switch b {
		case '[':
			k.state, k.params = keyCSI, k.params[:0]
			return false, bell
		case 'O':
			k.state = keySS3
			return false, bell
		}
		k.state = keyPlain
		return false, true
	case keyCSI:
		if b < 0x40 || b > 0x7e {
			if len(k.params) < 8 {
				k.params = append(k.params, b)
			}
			return false, bell
		}
		k.state = keyPlain
		return false, bell || !proxycore.TerminalReport(k.params, b)
	case keySS3:
		k.state = keyPlain
		return false, true
	}
	switch b {
	case esc:
		k.state = keyEscape
		return false, bell
	case '\r', '\n', 0x08, ctrlC, ctrlD, ctrlU, ctrlW:
		return true, bell
	}
	if b < 0x20 {
		return false, true
	}
	return true, bell
}

// SyncWriter lets the target's output and the proxy's own messages share the operator's channel.
type SyncWriter struct {
	mu sync.Mutex
	w  io.Writer
}

// NewSyncWriter returns a SyncWriter over w.
func NewSyncWriter(w io.Writer) *SyncWriter { return &SyncWriter{w: w} }

func (s *SyncWriter) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.w.Write(p)
}
