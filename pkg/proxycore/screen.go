package proxycore

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/openbastion/openbastion/pkg/screenstream"
)

var (
	ErrScreenInputInvalid     = errors.New("proxycore: invalid screen input")
	ErrScreenSequence         = errors.New("proxycore: invalid screen frame sequence")
	ErrScreenCodecUnavailable = errors.New("proxycore: screen codec unavailable")
	ErrRecordingLost          = errors.New("proxycore: screen recording lost")
)

// ScreenFailure carries a stable public END code without exposing the internal cause.
type ScreenFailure struct {
	Code string
	Err  error
}

func (e *ScreenFailure) Error() string         { return "proxycore: screen failure (" + e.Code + ")" }
func (e *ScreenFailure) Unwrap() error         { return e.Err }
func (e *ScreenFailure) ScreenEndCode() string { return e.Code }

// isTargetAuthFailed says the target refused the account's credentials: the Vault's secret for it is
// wrong, expired or locked, which an administrator must know (ADR-0071 §12).
func isTargetAuthFailed(err error) bool {
	var coded interface{ ScreenEndCode() string }
	return errors.As(err, &coded) && coded.ScreenEndCode() == "target_auth_failed"
}

// isTLSPinMismatch says the target did not present the certificate the Vault pinned for it: what
// someone taking the target's place looks like. Nothing of the secret was sent (ADR-0071 §3).
func isTLSPinMismatch(err error) bool {
	var coded interface{ ScreenEndCode() string }
	return errors.As(err, &coded) && coded.ScreenEndCode() == "pin_mismatch"
}

// ScreenInputLimits bounds what one session may send to its target (ADR-0071 §6): moves beyond
// the budget are coalesced, anything else beyond it closes the session. Zero means the defaults.
type ScreenInputLimits struct {
	RatePerSecond int
	Burst         int
}

const (
	DefaultScreenInputRate  = 200
	DefaultScreenInputBurst = 400
	// DefaultScreenAckTimeout leaves room to persist a whole 4 MiB frame: past it, a recorder that
	// says nothing is a recording that is lost, not a session that waits for its deadline.
	DefaultScreenAckTimeout = 10 * time.Second
	// screenAckGrace is what a frame already sent to the recorder gets after the session ended:
	// its acknowledgement is what lets the terminal marker say the recording is complete.
	screenAckGrace = 2 * time.Second
)

// screenInputBudget is a token bucket that belongs to one relay, so it takes no lock.
type screenInputBudget struct {
	rate, burst, tokens float64
	last                time.Time
	buttons             byte
}

func newScreenInputBudget(limits ScreenInputLimits, now time.Time) *screenInputBudget {
	rate, burst := limits.RatePerSecond, limits.Burst
	if rate <= 0 {
		rate = DefaultScreenInputRate
	}
	if burst <= 0 {
		burst = DefaultScreenInputBurst
	}
	return &screenInputBudget{rate: float64(rate), burst: float64(burst), tokens: float64(burst), last: now}
}

type screenInputVerdict int

const (
	screenInputForward screenInputVerdict = iota
	screenInputCoalesce
	screenInputRefuse
)

// admit spends one token. Out of tokens, a mere move is dropped, since the next one carries a later
// position; a key or a button change is not a thing to lose or to guess, so it ends the session.
func (b *screenInputBudget) admit(e screenstream.InputEvent, now time.Time) screenInputVerdict {
	if elapsed := now.Sub(b.last).Seconds(); elapsed > 0 {
		b.tokens = min(b.burst, b.tokens+elapsed*b.rate)
		b.last = now
	}
	isMove := e.Type == screenstream.InputPointer && e.Buttons == b.buttons && e.Wheel == 0
	if e.Type == screenstream.InputPointer {
		b.buttons = e.Buttons
	}
	if b.tokens >= 1 {
		b.tokens--
		return screenInputForward
	}
	if isMove {
		return screenInputCoalesce
	}
	return screenInputRefuse
}

// KeyFrameRequester is a ScreenSession that can make its next frame a key frame (ADR-0092): the
// display asks for one when the operator has fallen too far behind to receive every partial frame.
type KeyFrameRequester interface {
	RequestKeyFrame()
}

// The partial frames the display holds for a slow browser, at most (ADR-0092): past them, it drops
// them and waits for a key frame.
const (
	maxPendingDeltas     = 32
	maxPendingDeltaBytes = screenstream.MaxPNGBytes
)

// screenDisplay sends acknowledged frames to the operator without ever holding up the relay: a
// stalled browser must not stop the recording nor the input (ADR-0071 §11). One frame is in
// flight and the others wait. A key frame replaces whatever waits: it is the whole screen, so
// nothing is lost but intermediate pictures, which the recorder has anyway. A partial frame cannot
// be skipped (ADR-0092 §1): it waits behind the others, and past a bound the display drops the
// waiting partial frames, asks the codec for a key frame, and sends nothing more until it comes.
type screenDisplay struct {
	sink         ScreenSink
	ctx          context.Context
	cancel       context.CancelFunc
	mu           sync.Mutex
	pending      []screenstream.Message
	pendingBytes int
	needKey      bool
	requestKey   func()
	sending      bool
	failed       chan error
	idle         chan struct{}
}

// frameSize is what a partial frame weighs while it waits: its rectangles.
func frameSize(frame screenstream.Message) int {
	n := len(frame.PNG)
	for _, r := range frame.Rects {
		n += len(r.PNG)
	}
	return n
}

// clipboardOnly keeps, of what waits, the clipboard texts, in their order: what a key frame or a
// slow browser makes the display drop is pictures, never a text.
func clipboardOnly(pending []screenstream.Message) []screenstream.Message {
	var kept []screenstream.Message
	for _, m := range pending {
		if m.Type == screenstream.TypeClipboard {
			kept = append(kept, m)
		}
	}
	return kept
}

// screenHelloTimeout bounds the write of the HELLO, a few hundred bytes.
const screenHelloTimeout = 2 * time.Second

// The display does not end with the relay's context: an interrupted write closes a WebSocket, and
// the END that says why the session ended must still get through. close is what bounds it.
func newScreenDisplay(ctx context.Context, sink ScreenSink) *screenDisplay {
	ctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	return &screenDisplay{sink: sink, ctx: ctx, cancel: cancel, failed: make(chan error, 1)}
}

func (d *screenDisplay) offer(frame screenstream.Message) {
	d.mu.Lock()
	defer d.mu.Unlock()
	clip := frame.Type == screenstream.TypeClipboard
	if frame.Type == screenstream.TypeFrame {
		d.needKey = false
	} else if d.needKey && !clip {
		return // until the key frame asked for: what came between is in the recording
	}
	if d.sending {
		switch {
		case clip:
			// A clipboard text is never dropped (ADR-0096): it is not a picture a later frame redraws.
			d.pending = append(d.pending, frame)
		case frame.Type == screenstream.TypeFrame:
			d.pending, d.pendingBytes = append(clipboardOnly(d.pending), frame), 0
		case len(d.pending)-len(clipboardOnly(d.pending)) >= maxPendingDeltas ||
			d.pendingBytes+frameSize(frame) > maxPendingDeltaBytes:
			d.pending, d.pendingBytes, d.needKey = clipboardOnly(d.pending), 0, true
			if d.requestKey != nil {
				d.requestKey()
			}
		default:
			d.pending = append(d.pending, frame)
			d.pendingBytes += frameSize(frame)
		}
		return
	}
	d.sending = true
	d.idle = make(chan struct{})
	go d.run(frame, d.idle)
}

func (d *screenDisplay) run(frame screenstream.Message, idle chan struct{}) {
	defer close(idle)
	for {
		if err := d.sink.Send(d.ctx, frame); err != nil {
			d.mu.Lock()
			d.sending, d.pending, d.pendingBytes = false, nil, 0
			d.mu.Unlock()
			select {
			case d.failed <- err:
			default:
			}
			return
		}
		d.mu.Lock()
		if len(d.pending) == 0 {
			d.sending = false
			d.mu.Unlock()
			return
		}
		frame = d.pending[0]
		d.pending = d.pending[1:]
		if frame.Type == screenstream.TypeFrameDelta {
			d.pendingBytes -= frameSize(frame)
		}
		d.mu.Unlock()
	}
}

// close gives what is under way the time to reach the operator, then cuts it: END must follow the
// last frame on the wire, and a stalled browser must not hold up the end of a session.
func (d *screenDisplay) close(grace time.Duration) {
	d.mu.Lock()
	idle := d.idle
	d.mu.Unlock()
	if idle != nil {
		timer := time.NewTimer(grace)
		defer timer.Stop()
		select {
		case <-idle:
		case <-timer.C:
		}
	}
	d.cancel()
	if idle != nil {
		<-idle
	}
}

// ScreenCodec opens the protocol engine using a one-use Vault credential. Open must not retain
// its material after target authentication; relayScreen purges it as soon as Open returns.
type ScreenCodec interface {
	Open(context.Context, *Credential) (ScreenSession, error)
}

type ScreenSession interface {
	Frames() <-chan screenstream.Message
	Input(screenstream.InputEvent) error
	Err() error
	Close() error
}

// PointerDrawer is a ScreenSession that may draw the target's pointer into its frames (ADR-0091);
// the HELLO then tells the client, which hides its own pointer. A session that is not one draws none.
type PointerDrawer interface {
	PointerDrawn() bool
}

// Resizer is a ScreenSession that may follow InputResize (ADR-0095): the HELLO then tells the
// client, which may send the size of its window. A session that is not one receives none.
type Resizer interface {
	Resizable() bool
}

// ScreenLeaver is a ScreenSession that must not leave its target at any moment (ADR-0233): Leave is
// called when the operator is gone and the session is still allowed, before Close. It takes no
// further input, shows nothing, and returns once the target can be left, within a bound of its own,
// or as soon as ctx ends. An end the operator did not choose (revocation, expiry, lost recording,
// invalid input) never calls it: the target is cut at once (ADR-0018).
type ScreenLeaver interface {
	Leave(ctx context.Context)
}

// MinResizeInterval paces the resizes (ADR-0095 §4): each costs the target a reactivation and the
// recording a key frame. One asked sooner waits, and only the latest asked is kept.
const MinResizeInterval = time.Second

type FrameRecorder interface {
	Record(context.Context, string, screenstream.Message) (uint64, error)
	Seal(context.Context, string, uint64) error
}

type ScreenRecorderGate interface{ Ready(context.Context) error }

// ScreenSink sends the exact frame bytes after durable recorder acknowledgement.
type ScreenSink interface {
	Send(ctx context.Context, message screenstream.Message) error
}

// ScreenKeyFrameRequesterSink lets a screen sink expose the active codec's key-frame
// request without owning the codec or creating another target connection.
type ScreenKeyFrameRequesterSink interface {
	SetKeyFrameRequester(func())
}

// ScreenInputSource is implemented by interactive transports. Input bytes are
// decoded and bounded by proxycore against the current framebuffer before they
// reach the protocol engine.
type ScreenInputSource interface {
	ReceiveInput(ctx context.Context) ([]byte, error)
}

// ScreenInput carries server-derived provenance alongside normalized input bytes. Actor identity
// is never accepted from the input payload; the source obtains it from the consumed proxy ticket.
type ScreenInput struct {
	Data              []byte
	ActorKind         string
	ActorUserID       string
	TakeoverRequestID string
	TakeoverMode      string
	Ack               chan error // optional acknowledgement used by proxy-side revocation barriers
}

type AttributedScreenInputSource interface {
	ReceiveAttributedInput(ctx context.Context) (ScreenInput, error)
}

// ScreenInputRefusalObserver is implemented by a source that audits the inputs the relay refuses as
// invalid. The input is dropped and the session ends whatever the observer does; it must not block.
type ScreenInputRefusalObserver interface {
	ScreenInputRefused(ctx context.Context, input ScreenInput, overBudget bool)
}

type ScreenInputEvidence struct {
	SessionID         string
	Protocol          string
	AccountID         string
	ActorKind         string
	ActorUserID       string
	TakeoverRequestID string
	TakeoverMode      string
	Sequence          uint64
	Kind              string
	SHA256            string
}

type ScreenInputRecorder interface {
	RecordScreenInput(ctx context.Context, evidence ScreenInputEvidence) error
}

// inputFingerprint marks each input of one session without saying what it was. A key event has a few
// thousand possible values: a bare SHA-256 of it is read back by hashing them all, and the audit would
// hold what the operator typed, passwords included. The key is drawn for the session, stays in memory
// and dies with it; the sequence number keeps two presses of the same key from looking alike.
type inputFingerprint [32]byte

func newInputFingerprint() (*inputFingerprint, error) {
	var key inputFingerprint
	if _, err := rand.Read(key[:]); err != nil {
		return nil, fmt.Errorf("proxycore: drawing the input fingerprint key: %w", err)
	}
	return &key, nil
}

func (k *inputFingerprint) of(sequence uint64, data []byte) string {
	mac := hmac.New(sha256.New, k[:])
	mac.Write(binary.BigEndian.AppendUint64(nil, sequence))
	mac.Write(data)
	return hex.EncodeToString(mac.Sum(nil))
}

func acknowledgeScreenInput(input ScreenInput, err error) {
	if input.Ack == nil {
		return
	}
	select {
	case input.Ack <- err:
	default:
	}
	close(input.Ack)
}

// ServeScreen runs a graphical session through the same revocable lifecycle as
// SSH. The Video Recorder is mandatory; break-glass and best-effort recording are
// intentionally unavailable for screens (ADR-0069/0070/0071).
func (l *Listener) ServeScreen(ctx context.Context, meta SessionMetadata, codec ScreenCodec, recorder FrameRecorder, gate ScreenRecorderGate, sink ScreenSink) (relayErr error) {
	var tracked *trackingScreenSink
	if sink != nil {
		tracked = &trackingScreenSink{ScreenSink: sink}
		if input, ok := sink.(ScreenInputSource); ok {
			sink = &trackingInputScreenSink{trackingScreenSink: tracked, input: input}
		} else {
			sink = tracked
		}
	}
	defer func() {
		if tracked == nil || tracked.ended() {
			return
		}
		code, text := screenEndStatus(relayErr)
		endCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 500*time.Millisecond)
		endErr := tracked.Send(endCtx, screenstream.Message{Type: screenstream.TypeEnd, Sequence: 1, Timestamp: time.Now().UTC(), EndCode: code, Text: text})
		cancel()
		if relayErr == nil && endErr != nil {
			relayErr = endErr
		}
	}()
	if codec == nil || recorder == nil || gate == nil || sink == nil || meta.SessionID == "" || meta.ExpiresAt.IsZero() ||
		(meta.ScreenProtocol != screenstream.ProtocolRDP && meta.ScreenProtocol != screenstream.ProtocolVNC) {
		return fmt.Errorf("proxycore: graphical session configuration is incomplete")
	}
	if meta.BreakGlass {
		return fmt.Errorf("proxycore: break-glass is forbidden for graphical sessions")
	}
	admit := func(ctx context.Context, meta SessionMetadata) (Admission, error) {
		probeCtx, cancel := context.WithTimeout(ctx, defaultGateTimeout)
		defer cancel()
		if err := gate.Ready(probeCtx); err != nil {
			_ = l.Terminator.EmitRecordingUnavailable(ctx, meta.SessionID)
			return Admission{}, fmt.Errorf("%w: video recorder is not ready", ErrRecordingUnavailable)
		}
		return Admission{sessionID: meta.SessionID, granted: true}, nil
	}
	// A command-session admission cannot stand in for the Video Recorder's
	// readiness proof, even if the caller reused metadata from another path.
	meta.Admission = Admission{}
	return l.serveWithRelay(ctx, meta, admit, func(relayCtx, cleanupCtx context.Context, cred *Credential) error {
		return relayScreen(relayCtx, cleanupCtx, meta, cred, codec, recorder, sink, l.ScreenInput, l.ScreenAckTimeout, l.Clipboard, l.ScreenSecretInputs)
	})
}

func screenEndStatus(err error) (uint16, string) {
	switch {
	case errors.Is(err, ErrSessionRevoked):
		return screenstream.EndCodeSessionRevoked, "session_revoked"
	case errors.Is(err, ErrSessionExpired):
		return screenstream.EndCodeSessionExpired, "session_expired"
	case errors.Is(err, ErrProxyStopping):
		return screenstream.EndCodeProxyStopping, "proxy_stopping"
	case errors.Is(err, ErrRecordingUnavailable):
		return screenstream.EndCodeRecordingUnavailable, "recording_unavailable"
	case errors.Is(err, ErrRecordingLost):
		return screenstream.EndCodeRecordingLost, "recording_lost"
	case errors.Is(err, ErrScreenInputInvalid):
		return screenstream.EndCodeInputInvalid, "input_invalid"
	case errors.Is(err, ErrScreenSequence):
		return screenstream.EndCodeProtocolVersionUnsupported, "protocol_version_unsupported"
	case errors.Is(err, ErrScreenCodecUnavailable):
		return screenstream.EndCodeCodecUnsupported, "codec_unsupported"
	case err == nil:
		return screenstream.EndCodeSessionEnded, "session_ended"
	}
	var coded interface{ ScreenEndCode() string }
	if errors.As(err, &coded) {
		switch coded.ScreenEndCode() {
		case "pin_missing":
			return screenstream.EndCodePinMissing, "pin_missing"
		case "pin_mismatch":
			return screenstream.EndCodePinMismatch, "pin_mismatch"
		case "tls_required":
			return screenstream.EndCodeTLSRequired, "tls_required"
		case "nla_required":
			return screenstream.EndCodeNLARequired, "nla_required"
		case "protocol_version_unsupported":
			return screenstream.EndCodeProtocolVersionUnsupported, "protocol_version_unsupported"
		case "codec_unsupported":
			return screenstream.EndCodeCodecUnsupported, "codec_unsupported"
		case "recording_unavailable":
			return screenstream.EndCodeRecordingUnavailable, "recording_unavailable"
		case "recording_lost":
			return screenstream.EndCodeRecordingLost, "recording_lost"
		case "ticket_invalid":
			return screenstream.EndCodeTicketInvalid, "ticket_invalid"
		case "input_invalid":
			return screenstream.EndCodeInputInvalid, "input_invalid"
		case "session_expired":
			return screenstream.EndCodeSessionExpired, "session_expired"
		case "session_revoked":
			return screenstream.EndCodeSessionRevoked, "session_revoked"
		case "target_unreachable":
			return screenstream.EndCodeTargetUnreachable, "target_unreachable"
		case "site_unreachable":
			return screenstream.EndCodeSiteUnreachable, "site_unreachable"
		case "target_auth_failed":
			return screenstream.EndCodeTargetAuthFailed, "target_auth_failed"
		case "kerberos_failed":
			return screenstream.EndCodeKerberosFailed, "kerberos_failed"
		}
	}
	return screenstream.EndCodeTargetUnreachable, "target_unreachable"
}

type trackingScreenSink struct {
	ScreenSink
	mu      sync.Mutex
	endSent bool
}
type trackingInputScreenSink struct {
	*trackingScreenSink
	input ScreenInputSource
}

func (s *trackingInputScreenSink) ReceiveInput(ctx context.Context) ([]byte, error) {
	return s.input.ReceiveInput(ctx)
}

func (s *trackingInputScreenSink) ReceiveAttributedInput(ctx context.Context) (ScreenInput, error) {
	if source, ok := s.input.(AttributedScreenInputSource); ok {
		return source.ReceiveAttributedInput(ctx)
	}
	data, err := s.input.ReceiveInput(ctx)
	return ScreenInput{Data: data}, err
}

func (s *trackingInputScreenSink) ScreenInputRefused(ctx context.Context, input ScreenInput, overBudget bool) {
	if observer, ok := s.input.(ScreenInputRefusalObserver); ok {
		observer.ScreenInputRefused(ctx, input, overBudget)
	}
}

func (s *trackingScreenSink) SetKeyFrameRequester(request func()) {
	if sink, ok := s.ScreenSink.(ScreenKeyFrameRequesterSink); ok {
		sink.SetKeyFrameRequester(request)
	}
}

func (s *trackingScreenSink) Send(ctx context.Context, message screenstream.Message) error {
	if err := s.ScreenSink.Send(ctx, message); err != nil {
		return err
	}
	if message.Type == screenstream.TypeEnd {
		s.mu.Lock()
		s.endSent = true
		s.mu.Unlock()
	}
	return nil
}
func (s *trackingScreenSink) ended() bool { s.mu.Lock(); defer s.mu.Unlock(); return s.endSent }

type screenInputResult struct {
	input ScreenInput
	err   error
}

// recordScreenFrame waits for the acknowledgement of one frame, for ackTimeout at most. The end of
// the session does not abandon it at once: the frame is on its way, and giving up now would leave a
// recording the terminal marker cannot call complete. It gets screenAckGrace more, no longer.
func recordScreenFrame(ctx context.Context, recorder FrameRecorder, sessionID string, frame screenstream.Message, ackTimeout time.Duration) (uint64, error) {
	recordCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), ackTimeout)
	defer cancel()
	go func() {
		select {
		case <-ctx.Done():
		case <-recordCtx.Done():
			return
		}
		timer := time.NewTimer(screenAckGrace)
		defer timer.Stop()
		select {
		case <-timer.C:
			cancel()
		case <-recordCtx.Done():
		}
	}()
	return recorder.Record(recordCtx, sessionID, frame)
}

func screenProtocolName(protocol screenstream.Protocol) string {
	switch protocol {
	case screenstream.ProtocolVNC:
		return "vnc"
	case screenstream.ProtocolRDP:
		return "rdp"
	default:
		return ""
	}
}

// screenContextEnd says why the session's context ended, in the terms END and the audit use.
func screenContextEnd(ctx context.Context) error {
	if cause := cutCause(ctx); cause != nil {
		return cause
	}
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return ErrSessionExpired
	}
	return ctx.Err()
}

// screenInputFailure gives revocation/expiry precedence over an input error returned while the
// target is being cut. A protocol engine may reject an in-flight write because its connection was
// closed by the same revocation; that is not malformed operator input.
func screenInputFailure(ctx context.Context, reason string) error {
	if ctx.Err() != nil {
		return screenContextEnd(ctx)
	}
	return fmt.Errorf("%w: %s", ErrScreenInputInvalid, reason)
}

func relayScreen(ctx, cleanupCtx context.Context, meta SessionMetadata, cred *Credential, codec ScreenCodec, recorder FrameRecorder, sink ScreenSink, limits ScreenInputLimits, ackTimeout time.Duration, clipboardAudit ClipboardAuditor, secretInputs SecretInputRegistrar) (relayErr error) {
	if cred == nil {
		return errors.New("proxycore: missing screen credential")
	}
	defer cred.Purge()
	if ackTimeout <= 0 {
		ackTimeout = DefaultScreenAckTimeout
	}
	// Capture target identity before Open/Purge: registration binds a later one-use Vault scope
	// to the exact target authenticated by this screen session.
	targetHost, targetUser, site := cred.TargetHost, cred.TargetUser, cred.Site
	// The clipboard opens only with a right for it, a codec that can, and an audit to write its
	// transfers to (ADR-0096): otherwise the session is the one it always was.
	var session ScreenSession
	var err error
	clipboardCodec, canClip := codec.(ClipboardCodec)
	if (meta.ClipboardToTarget || meta.ClipboardFromTarget) && canClip && clipboardAudit != nil {
		session, err = clipboardCodec.OpenWithClipboard(ctx, cred, meta.ClipboardToTarget, meta.ClipboardFromTarget)
	} else {
		session, err = codec.Open(ctx, cred)
	}
	if err != nil {
		return err
	}
	// The target has authenticated; the screen session must not retain its Vault credential.
	cred.Purge()
	// A graphical protocol opts in only by implementing both halves of the shared secret-input
	// contract. A missing typer/recorder never falls back to the clipboard.
	// An operator's password, encrypted for this session (ADR-0133): offered only where a Vault
	// secret could be typed, and only by a registry that holds paste tokens and an auditor.
	var paste *screenPaste
	if secretInputs != nil {
		if typer, ok := session.(SecretTyper); ok {
			if secretRecorder, ok := recorder.(SecretInputRecorder); ok {
				unregister := secretInputs.Register(ctx, meta.SessionID, screenProtocolName(meta.ScreenProtocol), targetHost, targetUser, site, typer, secretRecorder)
				defer unregister()
				paste = newScreenPaste(secretInputs, meta, typer, secretRecorder)
			}
		}
	}
	lastAck := uint64(0)
	display := newScreenDisplay(ctx, sink)
	if requester, ok := session.(KeyFrameRequester); ok {
		display.requestKey = requester.RequestKeyFrame
		if target, ok := sink.(ScreenKeyFrameRequesterSink); ok {
			target.SetKeyFrameRequester(requester.RequestKeyFrame)
		}
	}
	// Ending a session cuts the target at once (ADR-0018), even with an acknowledgement under way.
	// Once, and over before the relay returns: whoever comes second waits for the first.
	closeTarget := sync.OnceValue(session.Close)
	stopCut := context.AfterFunc(ctx, func() { _ = closeTarget() })
	defer stopCut()
	operatorLeft := false
	defer func() {
		if leaver, ok := session.(ScreenLeaver); ok && operatorLeft {
			leaver.Leave(ctx) // stopCut still stands: a revocation meanwhile closes the target itself
		}
		if closeErr := closeTarget(); relayErr == nil && closeErr != nil {
			relayErr = closeErr
		}
		display.close(500 * time.Millisecond)
		// A terminal marker is attempted even after revocation, expiry or an
		// ambiguous frame acknowledgement. It is bounded and independent of the
		// relay context so cancellation cannot silently skip finalization.
		sealCtx, cancel := context.WithTimeout(context.WithoutCancel(cleanupCtx), 2*time.Second)
		sealErr := recorder.Seal(sealCtx, meta.SessionID, lastAck)
		cancel()
		if sealErr != nil {
			relayErr = errors.Join(relayErr, fmt.Errorf("%w: sealing screen recording: %w", ErrRecordingLost, sealErr))
		}
		endCode, endText := screenEndStatus(relayErr)
		endCtx, endCancel := context.WithTimeout(context.WithoutCancel(cleanupCtx), 500*time.Millisecond)
		endErr := sink.Send(endCtx, screenstream.Message{Type: screenstream.TypeEnd, Sequence: lastAck + 1, Timestamp: time.Now().UTC(), EndCode: endCode, Text: endText})
		endCancel()
		if relayErr == nil && endErr != nil {
			relayErr = endErr
		}
	}()

	frames := session.Frames()
	// The texts copied on the target, when copying is allowed and the session's clipboard is open.
	var clipboard *clipboardRelay
	var clipboardTexts <-chan string
	if clipSession, ok := session.(ClipboardSession); ok && clipboardAudit != nil && (meta.ClipboardToTarget || meta.ClipboardFromTarget) {
		clipboard = &clipboardRelay{sessionID: meta.SessionID, audit: clipboardAudit, recorder: recorder, session: clipSession,
			ackTimeout: ackTimeout, now: time.Now}
		if meta.ClipboardFromTarget {
			clipboardTexts = clipSession.ClipboardTexts()
		}
	}
	// The recording numbers frames and clipboard texts in one sequence; the codec numbers its frames
	// alone. offset is how many texts came before: a frame is recorded and shown at its codec's
	// sequence plus offset. sawKey says a key frame came, which a partial frame needs.
	var offset uint64
	sawKey := false
	var inputResults <-chan screenInputResult
	if source, ok := sink.(AttributedScreenInputSource); ok {
		ch := make(chan screenInputResult, 1)
		inputResults = ch
		go func() {
			for {
				input, err := source.ReceiveAttributedInput(ctx)
				select {
				case ch <- screenInputResult{input: input, err: err}:
				case <-ctx.Done():
					return
				}
				if err != nil {
					return
				}
			}
		}()
	} else if source, ok := sink.(ScreenInputSource); ok {
		ch := make(chan screenInputResult, 1)
		inputResults = ch
		go func() {
			for {
				data, err := source.ReceiveInput(ctx)
				select {
				case ch <- screenInputResult{input: ScreenInput{Data: data}, err: err}:
				case <-ctx.Done():
					return
				}
				if err != nil {
					return
				}
			}
		}()
	}
	var frameWidth, frameHeight uint32
	budget := newScreenInputBudget(limits, time.Now())
	if frames == nil {
		return errors.New("proxycore: screen engine returned no frame stream")
	}
	sequence := uint64(1)
	inputOrdinal := uint64(0)
	fingerprint, err := newInputFingerprint()
	if err != nil {
		return err
	}
	refuseInput := func(input ScreenInput, overBudget bool) {
		if observer, ok := sink.(ScreenInputRefusalObserver); ok {
			observer.ScreenInputRefused(ctx, input, overBudget)
		}
	}
	recordInput := func(input ScreenInput, event screenstream.InputEvent) error {
		actorKind, actorID := input.ActorKind, input.ActorUserID
		if actorKind == "" {
			actorKind = "requester"
		}
		if actorID == "" {
			actorID = meta.ActorID
		}
		if actorID == "" || (actorKind != "requester" && actorKind != "administrator" && actorKind != "system") {
			return fmt.Errorf("%w: screen input has no trusted actor", ErrScreenInputInvalid)
		}
		if event.Type != screenstream.InputResize && event.Type != screenstream.InputKey && event.Type != screenstream.InputPointer && event.Type != screenstream.InputPointerRelative && event.Type != screenstream.InputReleaseAll {
			return fmt.Errorf("%w: unsupported attributed screen input", ErrScreenInputInvalid)
		}
		if actorKind == "administrator" && event.Type != screenstream.InputKey && event.Type != screenstream.InputPointer && event.Type != screenstream.InputPointerRelative && event.Type != screenstream.InputReleaseAll {
			return fmt.Errorf("%w: takeover input channel accepts only keyboard and pointer events", ErrScreenInputInvalid)
		}
		inputRecorder, ok := recorder.(ScreenInputRecorder)
		if !ok || meta.AccountID == "" {
			return fmt.Errorf("%w: attributed input recorder unavailable", ErrRecordingLost)
		}
		if inputOrdinal >= uint64(^uint64(0)>>1) {
			return fmt.Errorf("%w: input sequence exhausted", ErrScreenSequence)
		}
		inputOrdinal++
		kind := "pointer"
		switch event.Type {
		case screenstream.InputKey:
			kind = "key"
		case screenstream.InputReleaseAll:
			kind = "release_all"
		case screenstream.InputResize:
			kind = "resize"
		}
		evidence := ScreenInputEvidence{SessionID: meta.SessionID, Protocol: screenProtocolName(meta.ScreenProtocol), AccountID: meta.AccountID, ActorKind: actorKind, ActorUserID: actorID, TakeoverRequestID: input.TakeoverRequestID, TakeoverMode: input.TakeoverMode, Sequence: inputOrdinal, Kind: kind, SHA256: fingerprint.of(inputOrdinal, input.Data)}
		inputCtx, inputCancel := context.WithTimeout(ctx, ackTimeout)
		recordErr := inputRecorder.RecordScreenInput(inputCtx, evidence)
		inputCancel()
		if recordErr != nil {
			// Revocation/expiry cancels an in-flight metadata acknowledgement. The input
			// has not reached the target (RecordScreenInput is before session.Input), so
			// preserve the authoritative session end reason instead of reporting a lost
			// recording. A timeout while the session is still live remains fail-closed.
			if ctx.Err() != nil {
				return screenContextEnd(ctx)
			}
			return fmt.Errorf("%w: input attribution acknowledgement missing", ErrRecordingLost)
		}
		return nil
	}
	hello := screenstream.Message{
		Type: screenstream.TypeHello, Sequence: 0, Timestamp: time.Now().UTC(),
		Protocol: meta.ScreenProtocol, ExpiresAt: meta.ExpiresAt, SessionID: meta.SessionID,
	}
	if drawer, ok := session.(PointerDrawer); ok {
		hello.PointerDrawn = drawer.PointerDrawn()
	}
	if resizer, ok := session.(Resizer); ok {
		hello.Resizable = resizer.Resizable()
	}
	if paste != nil {
		hello.PasteKey = paste.key.Public()
	}
	// The clipboard's directions this session allows (ADR-0096 §6): a client offers only these.
	if clipboard != nil {
		hello.ClipboardToTarget, hello.ClipboardFromTarget = meta.ClipboardToTarget, meta.ClipboardFromTarget
	}
	// The resizes: the last one forwarded, and the latest one waiting for its turn.
	var lastResize time.Time
	var pendingResize *screenstream.InputEvent
	var resizeDue <-chan time.Time
	if _, err := screenstream.Encode(hello); err != nil {
		return fmt.Errorf("proxycore: invalid screen HELLO: %w", err)
	}
	// As for the display, the END must still get through when the session ends during this write.
	helloCtx, helloCancel := context.WithTimeout(context.WithoutCancel(ctx), screenHelloTimeout)
	err = sink.Send(helloCtx, hello)
	helloCancel()
	if err != nil {
		operatorLeft = true
		return err
	}
	for {
		select {
		case <-ctx.Done():
			return screenContextEnd(ctx)
		case incoming, ok := <-inputResults:
			if ctx.Err() != nil {
				return screenContextEnd(ctx)
			}
			if !ok || incoming.err != nil {
				operatorLeft = true
				return fmt.Errorf("proxycore: screen input transport closed")
			}
			if screenstream.IsPasteInput(incoming.input.Data) {
				if incoming.input.ActorKind == "administrator" {
					refuseInput(incoming.input, false)
					return fmt.Errorf("%w: takeover input channel cannot paste secrets", ErrScreenInputInvalid)
				}
				// An operator's password (ADR-0133): out of the input budget. One the HELLO did not
				// offer, or malformed, breaks the contract; one refused (no token, a ciphertext that
				// does not open) is audited, and the session goes on.
				in, err := screenstream.DecodePasteInput(incoming.input.Data)
				if err != nil || paste == nil {
					refuseInput(incoming.input, false)
					return fmt.Errorf("%w: a paste the session does not take", ErrScreenInputInvalid)
				}
				paste.handle(ctx, in)
				continue
			}
			if screenstream.IsClipboardInput(incoming.input.Data) {
				if incoming.input.ActorKind == "administrator" {
					refuseInput(incoming.input, false)
					return fmt.Errorf("%w: takeover input channel cannot use clipboard", ErrScreenInputInvalid)
				}
				// A text pasted by the operator (ADR-0096): out of the input budget, bounded on its own.
				// One the HELLO did not offer breaks the contract, as any invalid input does.
				text, err := screenstream.DecodeClipboardInput(incoming.input.Data)
				if err != nil || !hello.ClipboardToTarget {
					refuseInput(incoming.input, false)
					return fmt.Errorf("%w: a clipboard text the session does not take", ErrScreenInputInvalid)
				}
				message, moved, err := clipboard.transfer(ctx, screenstream.ClipboardToTarget, text, sequence+offset)
				if err != nil {
					return err
				}
				if moved {
					lastAck = message.Sequence
					offset++
					display.offer(message)
				}
				continue
			}
			event, err := screenstream.DecodeInput(incoming.input.Data, frameWidth, frameHeight)
			if err != nil {
				refuseInput(incoming.input, false)
				return fmt.Errorf("%w: invalid operator input", ErrScreenInputInvalid)
			}
			if event.Type == screenstream.InputResize {
				// Resize is recorded as a requester action; the takeover channel deliberately rejects it.
				if err := recordInput(incoming.input, event); err != nil {
					acknowledgeScreenInput(incoming.input, err)
					return err
				}
				if !hello.Resizable {
					continue // a session that cannot resize receives none
				}
				event.X, event.Y = screenstream.ClampResize(event.X, event.Y)
				if wait := MinResizeInterval - time.Since(lastResize); wait > 0 {
					pendingResize = &event
					if resizeDue == nil {
						resizeDue = time.After(wait)
					}
					continue
				}
				lastResize = time.Now()
				if err := session.Input(event); err != nil {
					inputErr := screenInputFailure(ctx, "protocol engine rejected a resize")
					acknowledgeScreenInput(incoming.input, inputErr)
					return inputErr
				}
				acknowledgeScreenInput(incoming.input, nil)
				continue
			}
			switch budget.admit(event, time.Now()) {
			case screenInputCoalesce:
				continue
			case screenInputRefuse:
				refuseInput(incoming.input, true)
				return fmt.Errorf("%w: input beyond the session's budget", ErrScreenInputInvalid)
			}
			if err := recordInput(incoming.input, event); err != nil {
				acknowledgeScreenInput(incoming.input, err)
				return err
			}
			if err := session.Input(event); err != nil {
				inputErr := screenInputFailure(ctx, "protocol engine rejected input")
				acknowledgeScreenInput(incoming.input, inputErr)
				return inputErr
			}
			acknowledgeScreenInput(incoming.input, nil)
		case <-resizeDue:
			resizeDue = nil
			if pendingResize != nil {
				event := *pendingResize
				pendingResize, lastResize = nil, time.Now()
				if err := session.Input(event); err != nil {
					return screenInputFailure(ctx, "protocol engine rejected a resize")
				}
			}
		case err := <-display.failed:
			operatorLeft = true
			return err
		case text, ok := <-clipboardTexts:
			if !ok {
				clipboardTexts = nil // the target's side of the clipboard is gone; the screen goes on
				continue
			}
			message, moved, err := clipboard.transfer(ctx, screenstream.ClipboardFromTarget, text, sequence+offset)
			if err != nil {
				return err
			}
			if moved {
				lastAck = message.Sequence
				offset++
				display.offer(message)
			}
		case frame, ok := <-frames:
			if !ok {
				// Ending the session closes the target, which closes this stream: that is the
				// session's end, whatever the target's side of it looks like.
				if ctx.Err() != nil {
					return screenContextEnd(ctx)
				}
				// A screen too large to record ends the session as a recording loss (ADR-0070):
				// said so to the operator, and audited as one.
				if err := session.Err(); errors.Is(err, screenstream.ErrFrameTooLarge) {
					return fmt.Errorf("%w: %w", ErrRecordingLost, err)
				}
				return session.Err()
			}
			// A key frame, or a partial frame on the screen of the frame before it (ADR-0092): never a
			// partial frame first, nor one of another size than the screen it changes.
			partial := frame.Type == screenstream.TypeFrameDelta
			if (frame.Type != screenstream.TypeFrame && !partial) || frame.Sequence != sequence || frame.Timestamp.IsZero() ||
				partial && (!sawKey || frame.Width != frameWidth || frame.Height != frameHeight) {
				return ErrScreenSequence
			}
			frame.Sequence += offset
			if _, err := screenstream.Encode(frame); err != nil {
				return fmt.Errorf("%w: invalid frame", ErrScreenCodecUnavailable)
			}
			// The recorder is a trust boundary: pass it its own byte slice so a
			// buggy adapter cannot mutate the exact frame we later display.
			recordFrame := frame
			recordFrame.PNG = append([]byte(nil), frame.PNG...)
			if partial {
				recordFrame.Rects = make([]screenstream.Rect, len(frame.Rects))
				for i, r := range frame.Rects {
					r.PNG = append([]byte(nil), r.PNG...)
					recordFrame.Rects[i] = r
				}
			}
			ack, err := recordScreenFrame(ctx, recorder, meta.SessionID, recordFrame, ackTimeout)
			if err != nil {
				return fmt.Errorf("%w: frame acknowledgement failed: %w", ErrRecordingLost, err)
			}
			if ack != frame.Sequence {
				return fmt.Errorf("%w: frame acknowledgement sequence mismatch: got %d, want %d", ErrRecordingLost, ack, frame.Sequence)
			}
			lastAck = ack
			sawKey = true
			frameWidth, frameHeight = frame.Width, frame.Height
			// The frame is durable from here on, whatever becomes of the operator.
			display.offer(frame)
			sequence++
		}
	}
}
