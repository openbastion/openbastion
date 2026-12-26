package infrastructure

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/pkg/screenstream"
)

var (
	ErrTakeoverUnavailable = errors.New("rdp-vnc-proxy: takeover screen is unavailable")
	ErrTakeoverTicket      = errors.New("rdp-vnc-proxy: takeover ticket is unknown, expired, or already used")
	ErrTakeoverInput       = errors.New("rdp-vnc-proxy: takeover input is invalid or forbidden")
)

const takeoverInputQueueSize = 64

type TakeoverAttachment struct {
	SessionID, RequestID, AdminUserID, RequesterUserID, Mode, LeaseID string
	Protocol                                                          screenstream.Protocol
	Deadline                                                          time.Time
}

type takeoverScreenState struct {
	requesterID                          string
	protocol                             screenstream.Protocol
	sessionExpiresAt                     time.Time
	requestID, adminID, mode, leaseID    string
	deadline, ticketExpiry               time.Time
	ticket                               string
	prepared, active, attached, revoking bool
	revokeDone                           chan struct{}
	revokeErr                            error
	revokeConfirmed                      bool
	terminalReason                       string
	adminInputs                          chan proxycore.ScreenInput
	closeAdmin                           func()
	sendAdmin                            func(context.Context, screenstream.Message) error
	hello                                *screenstream.Message
	requestKeyFrame                      func()
	timer                                *time.Timer
}

type TakeoverInputHub struct {
	mu              sync.Mutex
	sessions        map[string]*takeoverScreenState
	tickets         map[string]string
	onEnded         func(context.Context, string, string, string, string) error
	onUnrecoverable func(string)
}

func NewTakeoverInputHub() *TakeoverInputHub {
	return &TakeoverInputHub{sessions: make(map[string]*takeoverScreenState), tickets: make(map[string]string)}
}

func (h *TakeoverInputHub) SetEndReporter(reporter func(context.Context, string, string, string, string) error) {
	h.mu.Lock()
	h.onEnded = reporter
	h.mu.Unlock()
}

func (h *TakeoverInputHub) SetUnrecoverableHandler(handler func(string)) {
	h.mu.Lock()
	h.onUnrecoverable = handler
	h.mu.Unlock()
}

// RegisterScreen binds takeover state to the already-running graphical session. It cannot create
// a target connection and is removed when that exact screen relay ends.
func (h *TakeoverInputHub) RegisterScreen(sessionID, requesterID string, protocol screenstream.Protocol, expiresAt time.Time) (func(), error) {
	if h == nil || sessionID == "" || requesterID == "" || (protocol != screenstream.ProtocolRDP && protocol != screenstream.ProtocolVNC) || !expiresAt.After(time.Now()) {
		return nil, ErrTakeoverUnavailable
	}
	h.mu.Lock()
	if _, exists := h.sessions[sessionID]; exists {
		h.mu.Unlock()
		return nil, ErrTakeoverUnavailable
	}
	h.sessions[sessionID] = &takeoverScreenState{requesterID: requesterID, protocol: protocol, sessionExpiresAt: expiresAt.UTC(), adminInputs: make(chan proxycore.ScreenInput, takeoverInputQueueSize)}
	h.mu.Unlock()
	return func() { h.unregisterScreen(sessionID) }, nil
}

func (h *TakeoverInputHub) unregisterScreen(sessionID string) {
	h.mu.Lock()
	state := h.sessions[sessionID]
	if state == nil {
		h.mu.Unlock()
		return
	}
	if state.timer != nil {
		state.timer.Stop()
	}
	if state.ticket != "" {
		delete(h.tickets, state.ticket)
	}
	closeAdmin := state.closeAdmin
	wasActive := state.active
	requestID, leaseID := state.requestID, state.leaseID
	delete(h.sessions, sessionID)
	reporter := h.onEnded
	h.mu.Unlock()
	if closeAdmin != nil {
		closeAdmin()
	}
	if wasActive && reporter != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = reporter(ctx, sessionID, requestID, leaseID, "session_ended")
		cancel()
	}
}

func validTakeoverLeaseID(value string) bool {
	if len(value) != len("lease_")+64 || value[:len("lease_")] != "lease_" {
		return false
	}
	for _, c := range value[len("lease_"):] {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

// Prepare creates an opaque one-shot admin ticket for an existing screen session. It does not
// admit input until Activate is called after the Broker has acknowledged the start audit.
func (h *TakeoverInputHub) Prepare(sessionID, requestID, adminID, requesterID, protocol, mode, leaseID string, ticketTTL time.Duration, deadline time.Time, now time.Time) (string, time.Time, error) {
	if h == nil || sessionID == "" || requestID == "" || adminID == "" || requesterID == "" || leaseID == "" ||
		(protocol != "rdp" && protocol != "vnc") || (mode != "shared" && mode != "exclusive") || adminID == requesterID || !validTakeoverLeaseID(leaseID) || ticketTTL <= 0 || ticketTTL > 30*time.Second || !deadline.After(now) || deadline.Sub(now) > 15*time.Minute {
		return "", time.Time{}, ErrTakeoverUnavailable
	}
	var random [32]byte
	if _, err := rand.Read(random[:]); err != nil {
		return "", time.Time{}, err
	}
	ticket := "takeover_" + hex.EncodeToString(random[:])
	expires := now.Add(ticketTTL)
	if expires.After(deadline) {
		expires = deadline
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	state := h.sessions[sessionID]
	if state != nil && state.prepared && !state.active && !now.Before(state.ticketExpiry) {
		if state.ticket != "" {
			delete(h.tickets, state.ticket)
		}
		state.prepared, state.ticket = false, ""
	}
	protocolMatches := (protocol == "rdp" && state != nil && state.protocol == screenstream.ProtocolRDP) || (protocol == "vnc" && state != nil && state.protocol == screenstream.ProtocolVNC)
	if state == nil || state.requesterID != requesterID || !protocolMatches || deadline.After(state.sessionExpiresAt) || state.prepared || state.active {
		return "", time.Time{}, ErrTakeoverUnavailable
	}
	state.requestID, state.adminID, state.mode, state.leaseID = requestID, adminID, mode, leaseID
	state.deadline, state.ticketExpiry, state.ticket = deadline.UTC(), expires.UTC(), ticket
	state.prepared, state.active, state.attached, state.revoking = true, false, false, false
	h.tickets[ticket] = sessionID
	return ticket, expires.UTC(), nil
}

func (h *TakeoverInputHub) Activate(sessionID, requestID, leaseID string, now time.Time) error {
	h.mu.Lock()
	state := h.sessions[sessionID]
	if state == nil || !state.prepared || state.active || state.requestID != requestID || state.leaseID != leaseID || !now.Before(state.deadline) || !now.Before(state.ticketExpiry) {
		h.mu.Unlock()
		return ErrTakeoverUnavailable
	}
	state.active = true
	delay := state.ticketExpiry.Sub(now)
	if delay < 0 {
		delay = 0
	}
	state.timer = time.AfterFunc(delay, func() { h.expireTakeover(sessionID, requestID, leaseID) })
	h.mu.Unlock()
	return nil
}

func (h *TakeoverInputHub) expireTakeover(sessionID, requestID, leaseID string) {
	h.mu.Lock()
	state := h.sessions[sessionID]
	if state == nil || !state.active || state.requestID != requestID || state.leaseID != leaseID {
		h.mu.Unlock()
		return
	}
	reason := "lease_expired"
	if !state.attached {
		reason = "admin_attach_timeout"
	}
	h.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	confirmed, err := h.revokeWithReason(ctx, sessionID, requestID, leaseID, reason)
	h.mu.Lock()
	reporter, unrecoverable := h.onEnded, h.onUnrecoverable
	state = h.sessions[sessionID]
	winningReason := ""
	if state != nil {
		winningReason = state.terminalReason
	}
	h.mu.Unlock()
	if !confirmed || err != nil {
		if unrecoverable != nil {
			unrecoverable(sessionID)
		}
		return
	}
	if reporter != nil && winningReason == reason {
		_ = reporter(ctx, sessionID, requestID, leaseID, reason)
	}
}

func (h *TakeoverInputHub) ConsumeTicket(ticket string, now time.Time) (TakeoverAttachment, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	sessionID, ok := h.tickets[ticket]
	if !ok {
		return TakeoverAttachment{}, ErrTakeoverTicket
	}
	delete(h.tickets, ticket)
	state := h.sessions[sessionID]
	if state == nil || !state.active || state.attached || state.revoking || !now.Before(state.ticketExpiry) || !now.Before(state.deadline) || state.ticket != ticket {
		return TakeoverAttachment{}, ErrTakeoverTicket
	}
	state.attached = true
	if state.timer != nil {
		state.timer.Stop()
	}
	delay := state.deadline.Sub(now)
	if delay < 0 {
		delay = 0
	}
	state.timer = time.AfterFunc(delay, func() { h.expireTakeover(sessionID, state.requestID, state.leaseID) })
	return TakeoverAttachment{SessionID: sessionID, RequestID: state.requestID, AdminUserID: state.adminID, RequesterUserID: state.requesterID, Mode: state.mode, LeaseID: state.leaseID, Protocol: state.protocol, Deadline: state.deadline}, nil
}

func (h *TakeoverInputHub) SetAdminTransport(sessionID, requestID string, closeFn func(), sendFn func(context.Context, screenstream.Message) error) error {
	h.mu.Lock()
	state := h.sessions[sessionID]
	if state == nil || !state.active || !state.attached || state.requestID != requestID || state.revoking || !time.Now().Before(state.deadline) {
		h.mu.Unlock()
		return ErrTakeoverTicket
	}
	state.closeAdmin, state.sendAdmin = closeFn, sendFn
	hello := state.hello
	keyFrame := state.requestKeyFrame
	h.mu.Unlock()
	if hello != nil && sendFn != nil {
		if err := sendFn(context.Background(), *hello); err != nil {
			return err
		}
	}
	if keyFrame != nil {
		keyFrame()
	}
	return nil
}

func (h *TakeoverInputHub) SetKeyFrameRequester(sessionID string, requester func()) {
	h.mu.Lock()
	state := h.sessions[sessionID]
	attached := state != nil && state.active && state.attached
	if state != nil {
		state.requestKeyFrame = requester
	}
	h.mu.Unlock()
	if attached && requester != nil {
		requester()
	}
}

func (h *TakeoverInputHub) PublishFrame(ctx context.Context, sessionID string, message screenstream.Message) error {
	h.mu.Lock()
	state := h.sessions[sessionID]
	if state == nil {
		h.mu.Unlock()
		return nil
	}
	if message.Type == screenstream.TypeHello {
		copy := message
		state.hello = &copy
	}
	send := state.sendAdmin
	active := state.active && state.attached && !state.revoking
	h.mu.Unlock()
	if active && send != nil {
		if err := send(ctx, message); err != nil {
			attachment := TakeoverAttachment{SessionID: sessionID, RequestID: state.requestID, AdminUserID: state.adminID, RequesterUserID: state.requesterID, Mode: state.mode, LeaseID: state.leaseID, Protocol: state.protocol, Deadline: state.deadline}
			go func() {
				cleanupCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				h.AdminDisconnected(cleanupCtx, attachment)
			}()
		}
	}
	return nil
}

func (h *TakeoverInputHub) AdminInputs(sessionID string) <-chan proxycore.ScreenInput {
	h.mu.Lock()
	defer h.mu.Unlock()
	if state := h.sessions[sessionID]; state != nil {
		return state.adminInputs
	}
	return nil
}

func (h *TakeoverInputHub) State(sessionID string) (bool, string, string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if state := h.sessions[sessionID]; state != nil && state.active {
		return true, state.mode, state.requestID
	}
	return false, "", ""
}

func (h *TakeoverInputHub) Revoking(sessionID string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	state := h.sessions[sessionID]
	return state != nil && state.revoking
}

func (h *TakeoverInputHub) LeaseDeadline(sessionID string) (time.Time, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	state := h.sessions[sessionID]
	if state == nil || !state.active {
		return time.Time{}, false
	}
	return state.deadline, true
}

func (h *TakeoverInputHub) SessionExpiry(sessionID string) (time.Time, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	state := h.sessions[sessionID]
	if state == nil {
		return time.Time{}, false
	}
	return state.sessionExpiresAt, true
}

func (h *TakeoverInputHub) PublishAdminInput(ctx context.Context, sessionID, requestID string, data []byte) error {
	if len(data) != screenstream.InputMessageSize {
		return &takeoverInputError{TakeoverRefusedMalformed}
	}
	event, err := screenstream.DecodeInput(data, 65535, 65535)
	if errors.Is(err, screenstream.ErrUnsupported) {
		return &takeoverInputError{TakeoverRefusedForbiddenType}
	}
	if err != nil {
		return &takeoverInputError{TakeoverRefusedMalformed}
	}
	if event.Type != screenstream.InputKey && event.Type != screenstream.InputPointer && event.Type != screenstream.InputPointerRelative && event.Type != screenstream.InputReleaseAll {
		return &takeoverInputError{TakeoverRefusedForbiddenType}
	}
	h.mu.Lock()
	state := h.sessions[sessionID]
	if state == nil || !state.active || !state.attached || state.revoking || state.requestID != requestID || !time.Now().Before(state.deadline) {
		h.mu.Unlock()
		return &takeoverInputError{TakeoverRefusedInactive}
	}
	input := proxycore.ScreenInput{Data: append([]byte(nil), data...), ActorKind: "administrator", ActorUserID: state.adminID, TakeoverRequestID: state.requestID, TakeoverMode: state.mode}
	ch := state.adminInputs
	h.mu.Unlock()
	select {
	case ch <- input:
		return nil
	case <-ctx.Done():
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return &takeoverInputError{TakeoverRefusedQueueFull}
		}
		return ctx.Err()
	}
}

// Revoke cuts the admin channel, injects a recorded release-all barrier, and only then restores
// requester input. If the relay/Recorder cannot acknowledge the barrier, the caller must terminate
// the entire graphical session instead of claiming restoration.
func (h *TakeoverInputHub) Revoke(ctx context.Context, sessionID, requestID, leaseID string) (bool, error) {
	return h.revokeWithReason(ctx, sessionID, requestID, leaseID, "broker_revoke")
}

func (h *TakeoverInputHub) revokeWithReason(ctx context.Context, sessionID, requestID, leaseID, reason string) (bool, error) {
	h.mu.Lock()
	state := h.sessions[sessionID]
	if state == nil {
		h.mu.Unlock()
		return false, ErrTakeoverUnavailable
	}
	if state.requestID != requestID || state.leaseID != leaseID {
		h.mu.Unlock()
		return false, ErrTakeoverUnavailable
	}
	if !state.active {
		if state.ticket != "" {
			delete(h.tickets, state.ticket)
		}
		state.prepared, state.ticket = false, ""
		h.mu.Unlock()
		return true, nil
	}
	if state.revoking {
		done := state.revokeDone
		h.mu.Unlock()
		select {
		case <-done:
			h.mu.Lock()
			state = h.sessions[sessionID]
			if state == nil {
				h.mu.Unlock()
				return false, ErrTakeoverUnavailable
			}
			confirmed, err := state.revokeConfirmed, state.revokeErr
			h.mu.Unlock()
			return confirmed, err
		case <-ctx.Done():
			return false, ctx.Err()
		}
	}
	state.revoking = true
	state.revokeDone = make(chan struct{})
	state.revokeErr, state.revokeConfirmed, state.terminalReason = nil, false, reason
	done := state.revokeDone
	closeAdmin := state.closeAdmin
	ch := state.adminInputs
	input, err := screenstream.EncodeInput(screenstream.InputEvent{Type: screenstream.InputReleaseAll})
	if err != nil {
		state.revokeErr = err
		close(done)
		h.mu.Unlock()
		return false, err
	}
	ack := make(chan error, 1)
	release := proxycore.ScreenInput{Data: input, ActorKind: "system", ActorUserID: "system:rdp-vnc-proxy", TakeoverRequestID: state.requestID, TakeoverMode: state.mode, Ack: ack}
	h.mu.Unlock()
	if closeAdmin != nil {
		closeAdmin()
	}
	select {
	case ch <- release:
	case <-ctx.Done():
		h.mu.Lock()
		if state = h.sessions[sessionID]; state != nil {
			state.revokeErr = ctx.Err()
			close(done)
		}
		h.mu.Unlock()
		return false, ctx.Err()
	}
	select {
	case ackErr := <-ack:
		if ackErr != nil {
			h.mu.Lock()
			if state = h.sessions[sessionID]; state != nil {
				state.revokeErr = ackErr
				close(done)
			}
			h.mu.Unlock()
			return false, ackErr
		}
	case <-ctx.Done():
		h.mu.Lock()
		if state = h.sessions[sessionID]; state != nil {
			state.revokeErr = ctx.Err()
			close(done)
		}
		h.mu.Unlock()
		return false, ctx.Err()
	}
	h.mu.Lock()
	state = h.sessions[sessionID]
	if state == nil || state.requestID != requestID || state.leaseID != leaseID {
		h.mu.Unlock()
		return false, ErrTakeoverUnavailable
	}
	if state.timer != nil {
		state.timer.Stop()
	}
	if state.ticket != "" {
		delete(h.tickets, state.ticket)
	}
	state.prepared, state.active, state.attached, state.revoking = false, false, false, false
	state.ticket, state.closeAdmin, state.sendAdmin = "", nil, nil
	state.revokeConfirmed, state.revokeErr = true, nil
	close(done)
	h.mu.Unlock()
	return true, nil
}

func (h *TakeoverInputHub) AdminDisconnected(ctx context.Context, attachment TakeoverAttachment) {
	h.endActive(ctx, attachment.SessionID, attachment.RequestID, attachment.LeaseID, "admin_disconnected")
}

// AuditLost ends the takeover whose refused input could not be audited: ADR-0206 has no takeover
// without its audit.
func (h *TakeoverInputHub) AuditLost(ctx context.Context, sessionID, requestID string) {
	h.mu.Lock()
	leaseID := ""
	if state := h.sessions[sessionID]; state != nil {
		leaseID = state.leaseID
	}
	h.mu.Unlock()
	h.endActive(ctx, sessionID, requestID, leaseID, "audit_unavailable")
}

func (h *TakeoverInputHub) endActive(ctx context.Context, sessionID, requestID, leaseID, reason string) {
	active, _, activeRequestID := h.State(sessionID)
	if !active || activeRequestID != requestID || h.Revoking(sessionID) {
		return
	}
	confirmed, err := h.revokeWithReason(ctx, sessionID, requestID, leaseID, reason)
	h.mu.Lock()
	reporter, unrecoverable := h.onEnded, h.onUnrecoverable
	state := h.sessions[sessionID]
	winningReason := ""
	if state != nil {
		winningReason = state.terminalReason
	}
	h.mu.Unlock()
	if !confirmed || err != nil {
		if unrecoverable != nil {
			unrecoverable(sessionID)
		}
		return
	}
	if reporter != nil && winningReason == reason {
		_ = reporter(ctx, sessionID, requestID, leaseID, reason)
	}
}

func (a TakeoverAttachment) Validate() error {
	if a.SessionID == "" || a.RequestID == "" || a.AdminUserID == "" || a.RequesterUserID == "" || a.LeaseID == "" ||
		(a.Mode != "shared" && a.Mode != "exclusive") || (a.Protocol != screenstream.ProtocolRDP && a.Protocol != screenstream.ProtocolVNC) || !validTakeoverLeaseID(a.LeaseID) || !a.Deadline.After(time.Now()) {
		return fmt.Errorf("%w: malformed attachment", ErrTakeoverTicket)
	}
	return nil
}
