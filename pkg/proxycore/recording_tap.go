package proxycore

import (
	"context"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

// CommandEntry mirrors recording/v1/recording.proto's CommandEntry message.
type CommandEntry struct {
	SessionID string
	Timestamp time.Time
	Command   string
}

// Recorder is the minimal interface the Recording Tap needs against the
// Session Recorder (proto/recording/v1/recording.proto, StreamCommandEntries).
type Recorder interface {
	Record(ctx context.Context, entry CommandEntry) error
}

// RedactedSecretInput is what the Recording Tap records in place of a line
// the operator typed at a secret prompt (sudo, su, ssh, mysql, ...). The
// entry is kept rather than dropped silently so a replay shows THAT input
// was suppressed, and where — see the evasion note on RecordingTap.
const RedactedSecretInput = "[redacted: input at a secret prompt]"

// UnfollowedInput marks a line the operator submitted after using keys the
// Recording Tap does not follow (history, completion, cursor movement, ...): it
// ends the entry holding what was typed, or is the whole entry when nothing was.
// Without it a command recalled with an arrow key would run with no entry at all,
// or under the text of another one (ADR-0008).
const UnfollowedInput = "[keys the proxy cannot follow were used: the command run may differ]"

const (
	// MaxLineBytes bounds the line being assembled, so binary data pasted
	// or piped without a terminator cannot grow the buffer without limit.
	MaxLineBytes = 8192
	// maxOutputTailBytes bounds how much of the target's current output
	// line is kept for secret-prompt detection.
	maxOutputTailBytes = 256
)

// secretPromptRE recognizes the usual "type a secret now" prompts at the
// end of the target's current output line. It is deliberately about the
// PROMPT, not the input: the proxy cannot see the target's terminal echo
// mode, so this heuristic is the only signal it has that what comes next
// is a secret.
var secretPromptRE = regexp.MustCompile(`(?i)(pass(word|phrase|code)|verification code|\bpin\b)[^\n]*:\s*$`)

type escState int

const (
	escNone escState = iota
	escGotESC
	escCSI
	escSS3
)

// RecordingTap captures what the operator types and hands it to a recorder.
// It comes in two modes, chosen by RecordingPolicy (recording_policy.go):
//
//   - best-effort (NewRecordingTap): duplicates the traffic to the recorder
//     without blocking the relay — a slow or unavailable recorder must never
//     stall the session, and entries it cannot take are dropped (counted and
//     logged by the Async recorder).
//   - required (NewRequiredRecordingTap): a completed command line is
//     recorded SYNCHRONOUSLY, and the keystrokes that completed it are only
//     passed on to the target once the recorder has acknowledged them. If it
//     does not, Write fails, nothing of that chunk is forwarded, and the
//     session ends. See the note on Write for why that is enough.
//
// It implements io.Writer so a Codec can wrap its client stream with
// io.TeeReader(client, tap) to capture what the operator types without a
// separate copy loop. Input is turned into command lines the way a
// terminal line editor would: Enter is '\r' on a real PTY (and '\n' for
// piped input), backspace/DEL, Ctrl-C, Ctrl-U and Ctrl-W edit or abort the
// line, and escape sequences (arrow keys, bracketed paste markers) are
// dropped, so a command is recorded as it was submitted rather than as raw
// keystrokes.
//
// What keystroke-level capture cannot do, stated plainly: it does not see
// the shell's own line editing. A command recalled from history (Up, Ctrl-R),
// completed with Tab, or edited after moving the cursor is recorded as the
// operator TYPED it, which can differ from what the shell ran. Closing that
// gap needs target-side or output-side reconstruction and is not attempted
// here. What the tap does guarantee is that such a line is never silent: its
// entry carries UnfollowedInput, and the keys that submit a line without Enter
// in the usual shells (Ctrl-O, Ctrl-X Ctrl-E, Alt-A) complete one too.
//
// Secret prompts: Observe feeds the tap the target's output; when the
// current output line looks like a password/passphrase prompt, the next
// input line is recorded as RedactedSecretInput instead of its content —
// otherwise sudo passwords would be stored in the clear in the recording.
// Because the prompt text comes from the target, which the operator
// controls, an insider could print a fake prompt to have ONE following
// command redacted; recording a marker instead of nothing means that
// attempt is visible in the replay, next to the command that printed the
// prompt.
type RecordingTap struct {
	recorder  Recorder      // best-effort mode; nil in required mode
	strict    BatchRecorder // required mode; nil in best-effort mode
	sessionID string

	mu         sync.Mutex
	line       []byte   // the line being assembled from the operator's keystrokes
	skipLF     bool     // the previous terminator was '\r': swallow one directly-following '\n'
	esc        escState // escape-sequence parser state, preserved across Write calls
	outTail    []byte   // the target's current (unterminated) output line, capped
	secretNext bool     // the target just showed a secret prompt
	unfollowed bool     // a key that may have changed the shell's line was not followed
	leftover   bool     // Ctrl-C dropped a line the shell keeps if it ignores the signal
	ctrlX      bool     // the previous byte was Ctrl-X, the first half of a two-key chord
	csi        []byte   // the parameters of the CSI sequence being read, capped
	truncated  bool     // the line is longer than what is kept of it

	capture *SubmittedLine // where Keystroke wants the line a byte submits; nil otherwise
	seen    bool           // a byte submitted a line since capture was set
	failed  error          // required mode: the recorder refused; the tap is finished

	session context.Context         // of the session; nil until Follow
	since   time.Time               // when the line being recorded was handed over; zero if none is
	giveUp  context.CancelCauseFunc // of that line
	owed    []CommandEntry          // what the recording must say before any other line: which ones were given up
}

// ErrLineGivenUp is what Write and Keystroke return for a line that was given up while it waited for its
// recording: it must not reach the target, and the session goes on.
var ErrLineGivenUp = errors.New("the line was given up before it was recorded")

// NewRecordingTap returns the best-effort tap: it never fails the relay.
func NewRecordingTap(recorder Recorder, sessionID string) *RecordingTap {
	return &RecordingTap{recorder: recorder, sessionID: sessionID}
}

// NewRequiredRecordingTap returns the tap for RecordingRequired: it fails the
// relay when the recorder does not acknowledge a command.
func NewRequiredRecordingTap(strict BatchRecorder, sessionID string) *RecordingTap {
	return &RecordingTap{strict: strict, sessionID: sessionID}
}

// SubmittedLine is a line as the tap read it, for whoever must judge it before the target runs it
// (ADR-0228). Text may be a secret: it is never logged, audited nor kept.
type SubmittedLine struct {
	Text       string // as typed, blanks included; empty when Enter was pressed alone
	Secret     bool   // the target's output looked like a prompt for a secret
	Unfollowed bool   // keys the tap does not follow may have changed the line
	Truncated  bool   // the line is longer than Text
	Recorded   string // what the recording has of it; empty when it has nothing
	Sequence   int64  // its rank in the recording; 0 when the recorder did not say
}

// Keystroke is Write for one byte, and says which line it submits, if it does. The line is recorded
// first, under the same terms: on an error, the byte must not reach the target.
func (t *RecordingTap) Keystroke(b byte) (line SubmittedLine, submitted bool, err error) {
	t.mu.Lock()
	t.capture, t.seen = &line, false
	t.mu.Unlock()
	_, err = t.Write([]byte{b})
	t.mu.Lock()
	submitted = t.seen
	t.capture = nil
	t.mu.Unlock()
	return line, submitted, err
}

// Pending is the number of bytes of the line being typed.
func (t *RecordingTap) Pending() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return len(t.line)
}

// AtSecretPrompt says whether the target's output looks like a prompt for a secret, so that what is
// typed now goes to a program and not to a shell.
func (t *RecordingTap) AtSecretPrompt() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.secretNext
}

// LastWord is the number of characters that Ctrl-W removes from the line being typed.
func (t *RecordingTap) LastWord() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return utf8.RuneCount(t.line[withoutLastWord(t.line):])
}

// withoutLastWord is the length of a line without its last word and the blanks after it.
func withoutLastWord(line []byte) int {
	s := strings.TrimRight(string(line), " \t")
	return strings.LastIndexAny(s, " \t") + 1
}

// Write consumes the operator's keystrokes.
//
// In best-effort mode it never fails: capture must not be able to break the
// relay it is tapping.
//
// In required mode it fails, deliberately, when the recorder does not
// acknowledge a completed command line — returning (0, error). That is the
// whole enforcement mechanism, and it works because of how the relay uses the
// tap: the SSH codec reads the client through io.TeeReader(client, tap), and
// a TeeReader returns the tap's own (n, err) from Read, so io.Copy forwards
// exactly n bytes to the target. n == 0 means NONE of the chunk — in
// particular not the Enter that would have run the command — reaches the
// target, and the error ends the copy and with it the session. A command the
// recorder never acknowledged is therefore never executed.
//
// A recorder that does not answer is waited for (ADR-0245), and the line may be given up meanwhile:
// Write then returns ErrLineGivenUp, and the tap goes on. See Follow and GiveUp.
//
// Only chunks that complete a line wait for the recorder; ordinary
// keystrokes cost nothing, so typing stays as responsive as before and only
// pressing Enter pays one round trip.
func (t *RecordingTap) Write(p []byte) (int, error) {
	now := time.Now().UTC()
	var completed []string

	t.mu.Lock()
	if t.failed != nil {
		err := t.failed
		t.mu.Unlock()
		return 0, err
	}
	for _, b := range p {
		if line, done := t.consume(b); done {
			completed = append(completed, line)
		}
	}
	t.mu.Unlock()

	if t.strict != nil {
		if len(completed) == 0 {
			return len(p), nil
		}
		// One batch for everything this chunk completed (a pasted script
		// arrives as one chunk): all recorded or none, so the recording
		// never shows commands that were then not run. Outside the lock for
		// the same reason as below — the output observer shares it.
		last, err := t.recordLines(now, completed)
		if errors.Is(err, ErrLineGivenUp) {
			return 0, err
		}
		if err != nil {
			err = fmt.Errorf("%w: %v", ErrRecordingUnavailable, err)
			t.mu.Lock()
			t.failed = err
			t.mu.Unlock()
			return 0, err
		}
		t.mu.Lock()
		if t.capture != nil && len(completed) == 1 {
			t.capture.Recorded, t.capture.Sequence = completed[0], last[t.sessionID]
		}
		t.mu.Unlock()
		return len(p), nil
	}

	// Recorded outside the lock: Record may be slow, and holding the lock
	// would stall the output observer (and so the other half of the relay).
	for _, command := range completed {
		_ = t.recorder.Record(context.Background(), CommandEntry{
			SessionID: t.sessionID,
			Timestamp: now,
			Command:   command,
		})
	}
	return len(p), nil
}

// recordLines waits for the recorder to acknowledge the lines of a chunk, until they are given up or the
// session is over (ADR-0245).
func (t *RecordingTap) recordLines(now time.Time, completed []string) (last map[string]int64, err error) {
	t.mu.Lock()
	session := t.session
	if session == nil {
		session = context.Background()
	}
	ctx, cancel := context.WithCancelCause(session)
	defer cancel(nil)
	t.since, t.giveUp = time.Now(), cancel
	owed := len(t.owed)
	entries := append(make([]CommandEntry, 0, owed+len(completed)), t.owed...)
	t.mu.Unlock()
	for _, command := range completed {
		entries = append(entries, CommandEntry{SessionID: t.sessionID, Timestamp: now, Command: command})
	}
	switch strict := t.strict.(type) {
	case PatientRecorder:
		last, err = strict.RecordPatiently(ctx, entries)
	case SequencedRecorder:
		last, err = strict.RecordSequencedBatch(ctx, entries)
	default:
		err = strict.RecordBatch(ctx, entries)
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.since, t.giveUp = time.Time{}, nil
	if err == nil {
		t.owed = t.owed[owed:]
	}
	cause := context.Cause(ctx)
	if errors.Is(cause, ErrLineGivenUp) { // even acknowledged meanwhile: who gave it up must not see it run
		t.owed = append(t.owed, CommandEntry{SessionID: t.sessionID, Timestamp: time.Now().UTC(), Command: givenUpMark(completed)})
		// What followed the line in its chunk does not leave either. Without a guard to erase it, the
		// beginning of the line is at the target, which may ignore the Ctrl-C that comes next.
		t.line, t.truncated, t.unfollowed = t.line[:0], false, false
		t.leftover = t.capture == nil
		return nil, ErrLineGivenUp
	}
	if err == nil {
		err = cause // the session was cut: acknowledged or not, nothing more leaves
	}
	return last, err
}

// maxMarkedLine bounds what the mark of a line given up repeats of it.
const maxMarkedLine = 1024

// givenUpMark is what the recording says of lines that were given up. It repeats the first one: nobody
// knows whether the recorder has the lines themselves.
func givenUpMark(lines []string) string {
	line, more := lines[0], ""
	if len(line) > maxMarkedLine {
		line = strings.ToValidUTF8(line[:maxMarkedLine], "") + "..."
	}
	if n := len(lines) - 1; n > 0 {
		more = fmt.Sprintf(" and the %d line(s) sent with it", n)
	}
	return "[given up before it was recorded, and not run: " + line + more + "]"
}

// Follow ends the wait of a line with the session: ctx is that of the session, and nothing is sent to the
// target once it is over.
func (t *RecordingTap) Follow(ctx context.Context) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.session = ctx
}

// WaitingSince says when the line that waits for its recording was submitted, if there is one.
func (t *RecordingTap) WaitingSince() (time.Time, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.since, !t.since.IsZero()
}

// GiveUp gives up the line submitted at since, unless it is no longer waiting. Write then returns
// ErrLineGivenUp.
func (t *RecordingTap) GiveUp(since time.Time) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.giveUp == nil || !t.since.Equal(since) {
		return false
	}
	t.giveUp(ErrLineGivenUp)
	t.since, t.giveUp = time.Time{}, nil
	return true
}

// Settle records which lines were given up since the last one that was recorded. It is called when the
// operator's input is over: until then, the next line does it.
func (t *RecordingTap) Settle(ctx context.Context) error {
	t.mu.Lock()
	owed := t.owed
	t.owed = nil
	t.mu.Unlock()
	if len(owed) == 0 {
		return nil
	}
	if patient, ok := t.strict.(PatientRecorder); ok {
		_, err := patient.RecordPatiently(ctx, owed)
		return err
	}
	return t.strict.RecordBatch(ctx, owed)
}

// consume handles one input byte. It reports a finished command line, if
// this byte finished one. Callers hold t.mu.
func (t *RecordingTap) consume(b byte) (line string, done bool) {
	// A control byte is a key of its own, even right after ESC or inside a sequence:
	// ESC then Enter submits the line in a shell's vi mode.
	if b < 0x20 && t.esc != escNone {
		t.esc = escNone
		t.unfollowed = true
	}
	switch t.esc {
	case escGotESC:
		switch b {
		case '[':
			t.esc = escCSI
			t.csi = t.csi[:0]
		case 'O':
			t.esc = escSS3
		default:
			t.esc = escNone // ESC + one byte: an Alt-key chord, dropped
			t.unfollowed = true
			if b == 'a' || b == 'A' { // zsh: accept-and-hold runs the line
				return t.submitWithoutEnter()
			}
		}
		return "", false
	case escCSI:
		if b >= 0x40 && b <= 0x7e { // final byte
			t.esc = escNone
			if !TerminalReport(t.csi, b) {
				t.unfollowed = true
			}
		} else if len(t.csi) < maxCSIBytes {
			t.csi = append(t.csi, b)
		}
		return "", false
	case escSS3:
		t.esc = escNone
		t.unfollowed = true
		return "", false
	}

	if b != '\n' {
		t.skipLF = false
	}
	afterCtrlX := t.ctrlX
	t.ctrlX = b == 0x18

	switch {
	case b == 0x1b:
		t.esc = escGotESC
	case b == '\r':
		t.skipLF = true
		return t.finishLine()
	case b == '\n':
		if t.skipLF {
			t.skipLF = false
			return "", false
		}
		return t.finishLine()
	case b == 0x0f: // Ctrl-O: bash and zsh run the line and bring up the next one of the history
		return t.submitWithoutEnter()
	case b == 0x05 && afterCtrlX: // Ctrl-X Ctrl-E: bash runs what the editor leaves
		return t.submitWithoutEnter()
	case b == 0x7f || b == 0x08: // DEL / backspace
		if len(t.line) > 0 {
			_, size := utf8.DecodeLastRune(t.line)
			t.line = t.line[:len(t.line)-size]
		}
	case b == 0x03: // Ctrl-C: abort the line and any pending secret prompt
		t.leftover = t.leftover || len(t.line) > 0 || t.unfollowed
		t.line, t.truncated = t.line[:0], false
		t.unfollowed = false
		t.secretNext = false
	case b == 0x15: // Ctrl-U: kill the whole line
		t.line, t.truncated = t.line[:0], false
	case b == 0x17: // Ctrl-W: kill the last word
		t.line = t.line[:withoutLastWord(t.line)]
	case b < 0x20:
		// Tab, Ctrl-A, Ctrl-R, Ctrl-Y and the rest: not part of the command text, but
		// they may change it, unless they are known to leave the line as it is.
		if !leavesTheLine(b) {
			t.unfollowed = true
		}
	default:
		if len(t.line) < MaxLineBytes {
			t.line = append(t.line, b)
		} else {
			t.truncated = true
		}
	}
	return "", false
}

// maxCSIBytes bounds what is kept of a CSI sequence: enough to tell a paste marker.
const maxCSIBytes = 8

// TerminalReport says whether a CSI sequence is something the operator's terminal sends by
// itself — a paste marker, a focus change, an answer to the target — and not a key.
func TerminalReport(params []byte, final byte) bool {
	switch final {
	case '~':
		return string(params) == "200" || string(params) == "201"
	case 'I', 'O', 'R', 'c', 'n', 'y':
		return true
	}
	return false
}

// leavesTheLine lists the control keys that do not change the line of a shell: Ctrl-@,
// Ctrl-D, Ctrl-E, Ctrl-G, Ctrl-L, Ctrl-Z and Ctrl-\.
func leavesTheLine(b byte) bool {
	switch b {
	case 0x00, 0x04, 0x05, 0x07, 0x0c, 0x1a, 0x1c:
		return true
	}
	return false
}

// submitWithoutEnter completes the line for a key that may have run it although it is not
// Enter. The shell may show another line at once, which the tap does not see. A pending
// secret prompt stays pending: at a real one these keys submit nothing, and the secret
// typed next must still be redacted.
func (t *RecordingTap) submitWithoutEnter() (string, bool) {
	secret := t.secretNext
	line, done := t.finishLine()
	t.secretNext = secret
	t.unfollowed = true
	return line, done
}

func (t *RecordingTap) finishLine() (string, bool) {
	command := strings.TrimSpace(string(t.line))
	unfollowed := t.unfollowed || (t.leftover && command == "")
	if t.capture != nil {
		*t.capture = SubmittedLine{Text: string(t.line), Secret: t.secretNext, Unfollowed: unfollowed, Truncated: t.truncated}
		t.seen = true
	}
	t.line, t.truncated = t.line[:0], false
	t.unfollowed, t.leftover = false, false
	if t.secretNext {
		t.secretNext = false
		// A blank line at a secret prompt (an empty password) is still
		// worth marking, so no empty-command shortcut before this point.
		return RedactedSecretInput, true
	}
	if unfollowed {
		// The recorder keeps MaxLineBytes of an entry: the mark must be within them.
		if room := MaxLineBytes - len(UnfollowedInput) - 1; len(command) > room {
			command = strings.ToValidUTF8(command[:room], "")
		}
		return strings.TrimSpace(command + " " + UnfollowedInput), true
	}
	if command == "" {
		return "", false
	}
	return command, true
}

// Output returns the writer the Codec tees the target's output into, so
// the tap can see secret prompts (see RecordingTap). It never fails.
func (t *RecordingTap) Output() io.Writer { return outputObserver{t} }

type outputObserver struct{ t *RecordingTap }

func (o outputObserver) Write(p []byte) (int, error) {
	o.t.observe(p)
	return len(p), nil
}

func (t *RecordingTap) observe(p []byte) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, b := range p {
		if b == '\n' {
			// New output line: a prompt the operator never answered is
			// stale. The legitimate order — the operator's Enter reaching
			// the tap BEFORE the target echoes the newline — is guaranteed
			// by the relay teeing input before it forwards it.
			t.outTail = t.outTail[:0]
			t.secretNext = false
			continue
		}
		t.outTail = append(t.outTail, b)
		if len(t.outTail) > maxOutputTailBytes {
			t.outTail = t.outTail[len(t.outTail)-maxOutputTailBytes:]
		}
	}
	if secretPromptRE.Match(t.outTail) {
		t.secretNext = true
	}
}

// RecordEvent records one event of the session that is not a typed line — a file transfer
// (ADR-0038) — before whatever caused it is relayed. In required mode it waits for the
// recorder's acknowledgement and returns an error wrapping ErrRecordingUnavailable when there
// is none: the caller must then not relay, and end the session. In best-effort mode it never
// fails. After a refusal the tap is finished, as with a command.
func (t *RecordingTap) RecordEvent(ctx context.Context, event string) error {
	t.mu.Lock()
	if t.failed != nil {
		err := t.failed
		t.mu.Unlock()
		return err
	}
	t.mu.Unlock()
	entry := CommandEntry{SessionID: t.sessionID, Timestamp: time.Now().UTC(), Command: event}
	if t.strict != nil {
		if err := t.strict.RecordBatch(ctx, []CommandEntry{entry}); err != nil {
			err = fmt.Errorf("%w: %v", ErrRecordingUnavailable, err)
			t.mu.Lock()
			t.failed = err
			t.mu.Unlock()
			return err
		}
		return nil
	}
	_ = t.recorder.Record(ctx, entry)
	return nil
}

// RecordSecretInput stores the safe evidence for ADR-0097 in the command
// recording. It never receives or serializes the secret bytes.
func (t *RecordingTap) RecordSecretInput(ctx context.Context, evidence SecretInputEvidence) error {
	if t == nil || ctx == nil || evidence.SessionID != t.sessionID ||
		!safeSecretIdentifier(evidence.InjectionID, 64) ||
		!safeSecretIdentifier(evidence.AccountID, 128) ||
		!safeSecretIdentifier(evidence.Protocol, 32) {
		return ErrSecretInjectionInvalid
	}
	// Secret injection is never allowed under break-glass: the reference must
	// be durably acknowledged, not merely sent to a best-effort sink.
	if t.strict == nil {
		return ErrSecretInjectionUnavailable
	}
	var marker string
	switch evidence.Source {
	case SecretInputVault:
		if evidence.Length != 0 || evidence.SHA256 != "" || evidence.Salt != "" {
			return ErrSecretInjectionInvalid
		}
		marker = "[vault secret " + evidence.AccountID + " injection requested via " + evidence.Protocol + " operation " + evidence.InjectionID + "]"
	case SecretInputOperator:
		if !validOperatorFingerprint(evidence) {
			return ErrSecretInjectionInvalid
		}
		marker = fmt.Sprintf("[operator password input requested: %d bytes, salted sha256 %s, salt %s, operation %s]", evidence.Length, evidence.SHA256, evidence.Salt, evidence.InjectionID)
	default:
		return ErrSecretInjectionInvalid
	}
	if err := t.RecordEvent(ctx, marker); err != nil {
		return err
	}
	// The injected bytes deliberately bypass Write, so consume the prompt state
	// here; otherwise the next ordinary command would be falsely redacted.
	t.mu.Lock()
	t.secretNext = false
	t.mu.Unlock()
	return nil
}

var _ SecretInputRecorder = (*RecordingTap)(nil)
