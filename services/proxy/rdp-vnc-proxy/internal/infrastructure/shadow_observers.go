package infrastructure

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"sync"
	"time"

	"github.com/openbastion/openbastion/pkg/screenstream"
)

var (
	ErrShadowSessionInactive   = errors.New("rdp-vnc-proxy: target screen session is not active")
	ErrShadowSessionArmed      = errors.New("rdp-vnc-proxy: another Shadow request is already armed")
	ErrShadowObserverLimit     = errors.New("rdp-vnc-proxy: Shadow observer limit reached")
	ErrShadowObserverDuplicate = errors.New("rdp-vnc-proxy: Shadow request already has an observer")
	ErrInvalidShadowTicket     = errors.New("rdp-vnc-proxy: Shadow ticket is unknown, expired, or already used")
	ErrInvalidShadowLease      = errors.New("rdp-vnc-proxy: Shadow lease is unknown, expired, or revoked")
)

const (
	maxShadowObserversPerSession = 1
	maxShadowObserverDeltas      = 32
	shadowObserverQueue          = maxShadowObserverDeltas + 2 // a repeated HELLO + key frame + bounded deltas
	maxShadowObserverDeltaBytes  = screenstream.MaxPNGBytes
)

type PendingShadowSession struct {
	SessionID string
	RequestID string
	ExpiresAt time.Time
}

// PendingShadowSessions holds one-use proxy capabilities only. It never contains target
// credentials or a browser-facing ticket.
type PendingShadowSessions struct {
	mu       sync.Mutex
	byTicket map[string]PendingShadowSession
}

func NewPendingShadowSessions() *PendingShadowSessions {
	return &PendingShadowSessions{byTicket: make(map[string]PendingShadowSession)}
}

func (p *PendingShadowSessions) Register(sessionID, requestID string, ttl time.Duration, now time.Time) (string, error) {
	if sessionID == "" || requestID == "" || ttl < time.Second || ttl > time.Hour {
		return "", ErrInvalidShadowTicket
	}
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	ticket := "shadow_" + hex.EncodeToString(raw[:])
	p.mu.Lock()
	defer p.mu.Unlock()
	for oldTicket, pending := range p.byTicket {
		if !now.Before(pending.ExpiresAt) {
			delete(p.byTicket, oldTicket)
		}
	}
	for _, pending := range p.byTicket {
		if pending.SessionID == sessionID && pending.RequestID == requestID {
			return "", ErrShadowObserverDuplicate
		}
	}
	p.byTicket[ticket] = PendingShadowSession{SessionID: sessionID, RequestID: requestID, ExpiresAt: now.Add(ttl).UTC()}
	return ticket, nil
}

func (p *PendingShadowSessions) Consume(ticket string, now time.Time) (PendingShadowSession, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	session, ok := p.byTicket[ticket]
	if !ok {
		return PendingShadowSession{}, ErrInvalidShadowTicket
	}
	delete(p.byTicket, ticket)
	if ticket == "" || !now.Before(session.ExpiresAt) {
		return PendingShadowSession{}, ErrInvalidShadowTicket
	}
	return session, nil
}

func (p *PendingShadowSessions) Revoke(sessionID, requestID string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	removed := 0
	for ticket, session := range p.byTicket {
		if session.SessionID == sessionID && (requestID == "" || session.RequestID == requestID) {
			delete(p.byTicket, ticket)
			removed++
		}
	}
	return removed
}

type shadowObserver struct {
	id        string
	requestID string
	// hello opens the observer's stream. It stays out of frames, which every key frame, revocation
	// and END empties: a stream without its HELLO is refused by the Gateway.
	hello        screenstream.Message
	helloTaken   bool
	frames       chan screenstream.Message
	needKeyframe bool
}

type shadowSessionFrames struct {
	active                bool
	interested            bool
	requestID             string
	requestKeyFrame       func()
	leaseID               string
	leaseExpiresAt        time.Time
	leaseAbsoluteDeadline time.Time
	leaseTimer            *time.Timer
	onLeaseExpired        func(string, string)
	hello                 *screenstream.Message
	keyframe              *screenstream.Message
	deltas                []screenstream.Message
	deltaBytes            int
	lastSequence          uint64
	observers             map[string]*shadowObserver
}

// ShadowObserverHub fans out only frames that reached the existing primary screen sink. That sink
// is called by proxycore only after Video Recorder's durable acknowledgement. There is no codec,
// credential fetch, target connection, or input path here.
type ShadowObserverHub struct {
	mu       sync.Mutex
	sessions map[string]*shadowSessionFrames
	next     uint64
}

func NewShadowObserverHub() *ShadowObserverHub {
	return &ShadowObserverHub{sessions: make(map[string]*shadowSessionFrames)}
}

func (h *ShadowObserverHub) state(sessionID string) *shadowSessionFrames {
	state := h.sessions[sessionID]
	if state == nil {
		state = &shadowSessionFrames{observers: make(map[string]*shadowObserver)}
		h.sessions[sessionID] = state
	}
	return state
}

func (h *ShadowObserverHub) Arm(sessionID, requestID string) error {
	if sessionID == "" || requestID == "" {
		return ErrInvalidShadowTicket
	}
	h.mu.Lock()
	state := h.sessions[sessionID]
	if state == nil || !state.active {
		h.mu.Unlock()
		return ErrShadowSessionInactive
	}
	if state.interested && (state.requestID != requestID || state.leaseID != "") {
		h.mu.Unlock()
		return ErrShadowSessionArmed
	}
	state.interested = true
	state.requestID = requestID
	state.keyframe = nil
	state.deltas = nil
	state.deltaBytes = 0
	for _, observer := range state.observers {
		observer.needKeyframe = true
		drainShadowObserver(observer.frames)
	}
	requestKeyFrame := state.requestKeyFrame
	h.mu.Unlock()

	// A new observer cannot consume deltas against an old framebuffer. Ask the existing
	// protocol session for a fresh, recorder-acknowledged key frame after arming.
	if requestKeyFrame != nil {
		requestKeyFrame()
	}
	return nil
}

// ArmLease arms the existing screen stream and installs the Proxy-local lifetime lease.
// time.AfterFunc uses the process monotonic clock for the relative TTL; the absolute
// Broker deadline remains an independent wall-clock upper bound.
func (h *ShadowObserverHub) ArmLease(sessionID, requestID, leaseID string, ttl time.Duration, absoluteDeadline time.Time, onExpired func(string, string)) error {
	if leaseID == "" || ttl < time.Second || ttl > time.Minute || absoluteDeadline.IsZero() {
		return ErrInvalidShadowLease
	}
	now := time.Now()
	if !absoluteDeadline.After(now) {
		return ErrInvalidShadowLease
	}
	leaseDuration := ttl
	if remaining := absoluteDeadline.Sub(now); remaining < leaseDuration {
		leaseDuration = remaining
	}
	if leaseDuration <= 0 {
		return ErrInvalidShadowLease
	}
	// Add to the local monotonic clock value; do not retain the wall-clock-only
	// Broker timestamp as the timer's deadline.
	deadline := now.Add(leaseDuration)
	if err := h.Arm(sessionID, requestID); err != nil {
		return err
	}
	h.mu.Lock()
	state := h.sessions[sessionID]
	if state == nil || !state.active || !state.interested || state.requestID != requestID || state.leaseID != "" {
		h.mu.Unlock()
		return ErrInvalidShadowLease
	}
	state.leaseID = leaseID
	state.leaseExpiresAt = deadline
	state.leaseAbsoluteDeadline = absoluteDeadline
	state.onLeaseExpired = onExpired
	state.leaseTimer = time.AfterFunc(time.Until(deadline), func() { h.expireLease(sessionID, requestID, leaseID) })
	h.mu.Unlock()
	return nil
}

// RenewLease extends only the matching live lease. A revoked, expired, or replaced lease
// cannot be recreated by a delayed Broker heartbeat.
func (h *ShadowObserverHub) RenewLease(sessionID, requestID, leaseID string, ttl time.Duration, absoluteDeadline time.Time) (time.Time, error) {
	if leaseID == "" || ttl < time.Second || ttl > time.Minute || absoluteDeadline.IsZero() {
		return time.Time{}, ErrInvalidShadowLease
	}
	now := time.Now()
	h.mu.Lock()
	defer h.mu.Unlock()
	state := h.sessions[sessionID]
	if state == nil || !state.active || !state.interested || state.requestID != requestID ||
		state.leaseID != leaseID || state.leaseTimer == nil || len(state.observers) == 0 || !now.Before(state.leaseExpiresAt) || !now.Before(absoluteDeadline) {
		return time.Time{}, ErrInvalidShadowLease
	}
	// The first establish call fixes the absolute business deadline. Later Broker
	// heartbeats may tighten it, but can never move it forward.
	effectiveDeadline := state.leaseAbsoluteDeadline
	if absoluteDeadline.Before(effectiveDeadline) {
		effectiveDeadline = absoluteDeadline
	}
	leaseDuration := ttl
	if remaining := effectiveDeadline.Sub(now); remaining < leaseDuration {
		leaseDuration = remaining
	}
	if leaseDuration <= 0 {
		return time.Time{}, ErrInvalidShadowLease
	}
	deadline := now.Add(leaseDuration)
	if !state.leaseTimer.Stop() {
		return time.Time{}, ErrInvalidShadowLease
	}
	state.leaseExpiresAt = deadline
	state.leaseTimer.Reset(time.Until(deadline))
	return deadline.UTC(), nil
}

func (h *ShadowObserverHub) expireLease(sessionID, requestID, leaseID string) {
	h.mu.Lock()
	state := h.sessions[sessionID]
	if state == nil || !state.active || !state.interested || state.requestID != requestID || state.leaseID != leaseID {
		h.mu.Unlock()
		return
	}
	if remaining := time.Until(state.leaseExpiresAt); remaining > 0 {
		state.leaseTimer.Reset(remaining)
		h.mu.Unlock()
		return
	}
	callback := state.onLeaseExpired
	if state.leaseTimer != nil {
		state.leaseTimer.Stop()
	}
	for id, observer := range state.observers {
		drainShadowObserver(observer.frames)
		sendShadowEndMessage(observer.frames, screenstream.Message{Type: screenstream.TypeEnd, Sequence: state.lastSequence + 1, Timestamp: time.Now().UTC(), EndCode: screenstream.EndCodeSessionRevoked, Text: "shadow_lease_expired"})
		delete(state.observers, id)
	}
	state.interested = false
	state.requestID = ""
	state.leaseID = ""
	state.leaseExpiresAt = time.Time{}
	state.leaseAbsoluteDeadline = time.Time{}
	state.leaseTimer = nil
	state.onLeaseExpired = nil
	state.keyframe = nil
	state.deltas = nil
	state.deltaBytes = 0
	if !state.active {
		delete(h.sessions, sessionID)
	}
	h.mu.Unlock()
	if callback != nil {
		callback(sessionID, requestID)
	}
}

// SetKeyFrameRequester binds the active protocol session's key-frame operation to its
// existing Shadow fan-out state. It never opens a target connection or bypasses recording.
func (h *ShadowObserverHub) SetKeyFrameRequester(sessionID string, request func()) {
	if sessionID == "" {
		return
	}
	h.mu.Lock()
	state := h.state(sessionID)
	state.requestKeyFrame = request
	armed := state.active && state.interested
	h.mu.Unlock()
	// The screen relay may finish opening its codec just after an observer arms.
	// In that ordering, the late-bound requester must still produce the required key frame.
	if armed && request != nil {
		request()
	}
}

func (h *ShadowObserverHub) Disarm(sessionID, requestID string) int {
	h.mu.Lock()
	defer h.mu.Unlock()
	state := h.sessions[sessionID]
	if state == nil || !state.interested || (requestID != "" && state.requestID != requestID) {
		return 0
	}
	removed := 0
	for id, observer := range state.observers {
		// Revocation is an immediate confidentiality boundary: discard queued frames
		// before publishing the terminal marker, rather than draining stale content
		// to a client whose observation has already been revoked.
		drainShadowObserver(observer.frames)
		sendShadowEndMessage(observer.frames, screenstream.Message{Type: screenstream.TypeEnd, Sequence: state.lastSequence + 1, Timestamp: time.Now().UTC(), EndCode: screenstream.EndCodeSessionRevoked, Text: "shadow_revoked"})
		delete(state.observers, id)
		removed++
	}
	state.interested = false
	state.requestID = ""
	if state.leaseTimer != nil {
		state.leaseTimer.Stop()
	}
	state.leaseTimer = nil
	state.leaseID = ""
	state.leaseExpiresAt = time.Time{}
	state.leaseAbsoluteDeadline = time.Time{}
	state.onLeaseExpired = nil
	state.keyframe = nil
	state.deltas = nil
	state.deltaBytes = 0
	if !state.active {
		delete(h.sessions, sessionID)
	}
	return removed
}

func (h *ShadowObserverHub) Publish(sessionID string, message screenstream.Message) {
	if sessionID == "" {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	state := h.state(sessionID)
	switch message.Type {
	case screenstream.TypeHello:
		hello := cloneShadowMessage(message)
		// Shadow is strictly display-only: do not disclose clipboard grants, resize capability,
		// or the public key used to encrypt operator paste input.
		hello.ClipboardToTarget = false
		hello.ClipboardFromTarget = false
		hello.Resizable = false
		hello.PasteKey = nil
		state.active = true
		state.hello = &hello
		for _, observer := range state.observers {
			drainShadowObserver(observer.frames)
			if observer.helloTaken {
				sendShadowObserver(observer, hello)
			} else {
				observer.hello = hello
			}
			observer.needKeyframe = true
		}
	case screenstream.TypeFrame:
		if !state.active || !state.interested || shadowFrameBytes(message) > screenstream.MaxPNGBytes {
			return
		}
		frame := cloneShadowMessage(message)
		state.lastSequence = message.Sequence
		state.keyframe = &frame
		state.deltas = nil
		state.deltaBytes = 0
		for _, observer := range state.observers {
			drainShadowObserver(observer.frames)
			observer.needKeyframe = false
			sendShadowObserver(observer, frame)
		}
	case screenstream.TypeFrameDelta:
		if !state.active || !state.interested || state.keyframe == nil {
			return
		}
		size := shadowFrameBytes(message)
		if size <= 0 || len(state.deltas) >= maxShadowObserverDeltas || state.deltaBytes+size > maxShadowObserverDeltaBytes {
			state.keyframe = nil
			state.deltas = nil
			state.deltaBytes = 0
			for _, observer := range state.observers {
				drainShadowObserver(observer.frames)
				observer.needKeyframe = true
			}
			return
		}
		delta := cloneShadowMessage(message)
		state.lastSequence = message.Sequence
		state.deltas = append(state.deltas, delta)
		state.deltaBytes += size
		for _, observer := range state.observers {
			if observer.needKeyframe {
				continue
			}
			if !sendShadowObserver(observer, delta) {
				drainShadowObserver(observer.frames)
				observer.needKeyframe = true
			}
		}
	case screenstream.TypeEnd:
		for id, observer := range state.observers {
			drainShadowObserver(observer.frames)
			sendShadowEndMessage(observer.frames, message)
			delete(state.observers, id)
		}
		state.lastSequence = message.Sequence
		state.active = false
		state.interested = false
		state.requestID = ""
		if state.leaseTimer != nil {
			state.leaseTimer.Stop()
		}
		state.leaseTimer = nil
		state.leaseID = ""
		state.leaseExpiresAt = time.Time{}
		state.onLeaseExpired = nil
		state.hello = nil
		state.requestKeyFrame = nil
		state.keyframe = nil
		state.deltas = nil
		state.deltaBytes = 0
		delete(h.sessions, sessionID)
	// Clipboard, paste, and all input-related message types are intentionally never fanned out.
	default:
		return
	}
}

func (h *ShadowObserverHub) Subscribe(sessionID, requestID string) (*ShadowSubscription, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	state := h.sessions[sessionID]
	if state == nil || !state.active || state.hello == nil || !state.interested || state.requestID != requestID {
		return nil, ErrShadowSessionInactive
	}
	for _, observer := range state.observers {
		if observer.requestID == requestID {
			return nil, ErrShadowObserverDuplicate
		}
	}
	if len(state.observers) >= maxShadowObserversPerSession {
		return nil, ErrShadowObserverLimit
	}
	h.next++
	id := hex.EncodeToString([]byte{byte(h.next >> 56), byte(h.next >> 48), byte(h.next >> 40), byte(h.next >> 32), byte(h.next >> 24), byte(h.next >> 16), byte(h.next >> 8), byte(h.next)})
	observer := &shadowObserver{id: id, requestID: requestID, hello: cloneShadowMessage(*state.hello), frames: make(chan screenstream.Message, shadowObserverQueue), needKeyframe: state.keyframe == nil}
	if state.keyframe != nil {
		observer.frames <- cloneShadowMessage(*state.keyframe)
		for _, delta := range state.deltas {
			observer.frames <- cloneShadowMessage(delta)
		}
	}
	state.observers[id] = observer
	return &ShadowSubscription{hub: h, sessionID: sessionID, observer: observer}, nil
}

func (h *ShadowObserverHub) unsubscribe(sessionID, id string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if state := h.sessions[sessionID]; state != nil {
		if observer := state.observers[id]; observer != nil {
			delete(state.observers, id)
			close(observer.frames)
		}
	}
}

func (h *ShadowObserverHub) Revoke(sessionID, requestID string) int {
	return h.Disarm(sessionID, requestID)
}

type ShadowSubscription struct {
	hub       *ShadowObserverHub
	sessionID string
	observer  *shadowObserver
	once      sync.Once
}

// Hello returns the message the observer must receive before anything from Frames, whatever was
// published, revoked or ended since Subscribe. It carries no pixels.
func (s *ShadowSubscription) Hello() screenstream.Message {
	s.hub.mu.Lock()
	defer s.hub.mu.Unlock()
	s.observer.helloTaken = true
	return s.observer.hello
}

func (s *ShadowSubscription) Frames() <-chan screenstream.Message { return s.observer.frames }
func (s *ShadowSubscription) Close() {
	if s != nil {
		s.once.Do(func() { s.hub.unsubscribe(s.sessionID, s.observer.id) })
	}
}

func cloneShadowMessage(message screenstream.Message) screenstream.Message {
	// Screen messages are immutable after the recorder acknowledgement. Share their bounded pixel
	// slices between the primary display, replay cache and observer queue rather than copying up to
	// 4 MiB on the relay goroutine. The paste key is always stripped, including from HELLO.
	message.PasteKey = nil
	return message
}
func shadowFrameBytes(message screenstream.Message) int {
	n := len(message.PNG)
	for _, rect := range message.Rects {
		n += len(rect.PNG)
	}
	return n
}
func drainShadowObserver(ch chan screenstream.Message) {
	for {
		select {
		case <-ch:
		default:
			return
		}
	}
}
func sendShadowObserver(observer *shadowObserver, message screenstream.Message) bool {
	select {
	case observer.frames <- cloneShadowMessage(message):
		return true
	default:
		return false
	}
}
func sendShadowEndMessage(ch chan screenstream.Message, message screenstream.Message) {
	select {
	case ch <- cloneShadowMessage(message):
	default:
	}
	close(ch)
}
