package infrastructure

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"sync"
	"time"

	"github.com/openbastion/openbastion/pkg/terminalstream"
)

var ErrSSHTerminalSessionInvalid = errors.New("SSH terminal session or attach ticket is invalid")

const (
	SSHTerminalAttachChannel = "terminal"
	SSHSFTPAttachChannel     = "sftp"
	// KubernetesAttachChannel is the terminal of a shell in a pod: the same browser stream, another
	// proxy (ADR-0238). The connection keeps it from its registration to its dial.
	KubernetesAttachChannel = "kubernetes"
)

func validSSHAttachChannel(channel string) bool {
	return channel == SSHTerminalAttachChannel || channel == SSHSFTPAttachChannel || channel == KubernetesAttachChannel
}

// SSHTerminalAttach holds private proxy connection data; neither endpoint nor
// broker ticket may be serialized into a browser response.
type SSHTerminalAttach struct {
	SessionID  string
	UserID     string
	Channel    string
	AttachID   string
	Endpoint   string
	Ticket     string
	ExpiresAt  time.Time
	Generation uint64
}

// SSHTerminalSessionStore is the persistence boundary for browser SSH attach state.
// Implementations must make each state transition atomic across Gateway replicas.
// The in-memory implementation below is intended for tests and single-process use.
type SSHTerminalSessionStore interface {
	EnsureSessionCookie(ctx context.Context, sessionID, userID string, expires time.Time) (string, time.Time, error)
	RegisterConnection(ctx context.Context, attach SSHTerminalAttach) (string, error)
	IssueAttachTicket(ctx context.Context, cookie, sessionID, userID, attachID string, now time.Time) (string, time.Time, error)
	IssueAttachTicketForChannel(ctx context.Context, cookie, sessionID, userID, attachID, channel string, now time.Time) (string, time.Time, error)
	Consume(ctx context.Context, cookie, ticket, sessionID string, now time.Time) (SSHTerminalAttach, error)
	ConfirmActive(ctx context.Context, sessionID, attachID string, generation uint64, owner string, lease time.Duration) error
	// RevokeSession atomically advances the generation and returns its new value.
	RevokeSession(ctx context.Context, sessionID string) (uint64, error)
	Release(ctx context.Context, sessionID, attachID string) error
}

type sshTerminalSession struct {
	SessionID, UserID string
	ExpiresAt         time.Time
}
type sshTerminalPending struct {
	Attach    SSHTerminalAttach
	ExpiresAt time.Time
}

type sshTerminalActive struct {
	Generation uint64
	Owner      string
	LeaseUntil time.Time
}

// SSHTerminalSessionRegistry keeps one stable browser cookie per user/session,
// while connection tickets remain independent and single-use per terminal pane.
var _ SSHTerminalSessionStore = (*SSHTerminalSessionRegistry)(nil)

type SSHTerminalSessionRegistry struct {
	mu          sync.Mutex
	sessions    map[string]sshTerminalSession // opaque cookie -> session identity
	byIdentity  map[string]string             // session + user -> cookie
	pending     map[string]sshTerminalPending // attach ticket -> proxy connection
	active      map[string]map[string]sshTerminalActive
	generations map[string]uint64
	revoked     map[string]bool
}

func NewSSHTerminalSessionRegistry() *SSHTerminalSessionRegistry {
	return &SSHTerminalSessionRegistry{sessions: map[string]sshTerminalSession{}, byIdentity: map[string]string{}, pending: map[string]sshTerminalPending{}, active: map[string]map[string]sshTerminalActive{}, generations: make(map[string]uint64), revoked: make(map[string]bool)}
}

func opaqueSSHToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
func sshSessionKey(sessionID, userID string) string { return sessionID + "\x00" + userID }

// EnsureSessionCookie returns a stable opaque cookie for all panes of one session.
func (r *SSHTerminalSessionRegistry) EnsureSessionCookie(ctx context.Context, sessionID, userID string, expires time.Time) (string, time.Time, error) {
	if err := ctx.Err(); err != nil {
		return "", time.Time{}, ctx.Err()
	}
	if r == nil || sessionID == "" || userID == "" || !expires.After(time.Now()) {
		return "", time.Time{}, ErrSSHTerminalSessionInvalid
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return "", time.Time{}, ctx.Err()
	}
	now := time.Now()
	r.pruneLocked(now)
	if r.revoked[sessionID] {
		return "", time.Time{}, ErrSSHTerminalSessionInvalid
	}
	key := sshSessionKey(sessionID, userID)
	if token := r.byIdentity[key]; token != "" {
		s, ok := r.sessions[token]
		if ok && s.ExpiresAt.After(now) {
			if expires.After(s.ExpiresAt) {
				s.ExpiresAt = expires
				r.sessions[token] = s
			}
			return token, s.ExpiresAt, nil
		}
	}
	token, err := opaqueSSHToken()
	if err != nil {
		return "", time.Time{}, err
	}
	if old := r.byIdentity[key]; old != "" {
		delete(r.sessions, old)
	}
	r.sessions[token] = sshTerminalSession{SessionID: sessionID, UserID: userID, ExpiresAt: expires}
	r.byIdentity[key] = token
	return token, expires, nil
}

// RegisterConnection stores the broker ticket and returns a fresh per-pane attach ID.
func (r *SSHTerminalSessionRegistry) RegisterConnection(ctx context.Context, a SSHTerminalAttach) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", ctx.Err()
	}
	if a.Channel == "" {
		a.Channel = SSHTerminalAttachChannel
	}
	if r == nil || a.SessionID == "" || a.UserID == "" || !validSSHAttachChannel(a.Channel) || a.Endpoint == "" || a.Ticket == "" || !a.ExpiresAt.After(time.Now()) {
		return "", ErrSSHTerminalSessionInvalid
	}
	id, err := opaqueSSHToken()
	if err != nil {
		return "", err
	}
	a.AttachID = id
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return "", ctx.Err()
	}
	r.pruneLocked(time.Now())
	if r.revoked[a.SessionID] {
		return "", ErrSSHTerminalSessionInvalid
	}
	if len(r.active[a.SessionID])+r.pendingCountLocked(a.SessionID) >= terminalstream.MaxConcurrentAttachesPerSession {
		return "", ErrSSHTerminalSessionInvalid
	}
	pendingExpires := time.Now().Add(30 * time.Second)
	if a.ExpiresAt.Before(pendingExpires) {
		pendingExpires = a.ExpiresAt
	}
	r.pending["connection:"+id] = sshTerminalPending{Attach: a, ExpiresAt: pendingExpires}
	return id, nil
}

// IssueAttachTicket binds the authenticated cookie owner to one pending connection.
func (r *SSHTerminalSessionRegistry) IssueAttachTicket(ctx context.Context, cookie, sessionID, userID, attachID string, now time.Time) (string, time.Time, error) {
	return r.IssueAttachTicketForChannel(ctx, cookie, sessionID, userID, attachID, SSHTerminalAttachChannel, now)
}

// IssueAttachTicketForChannel binds a one-shot browser ticket to its registered
// channel; a terminal ticket cannot be replayed as an SFTP attachment.
func (r *SSHTerminalSessionRegistry) IssueAttachTicketForChannel(ctx context.Context, cookie, sessionID, userID, attachID, channel string, now time.Time) (string, time.Time, error) {
	if err := ctx.Err(); err != nil {
		return "", time.Time{}, ctx.Err()
	}
	if r == nil || cookie == "" || sessionID == "" || userID == "" || attachID == "" || !validSSHAttachChannel(channel) {
		return "", time.Time{}, ErrSSHTerminalSessionInvalid
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return "", time.Time{}, ctx.Err()
	}
	r.pruneLocked(now)
	s, ok := r.sessions[cookie]
	if !ok || s.SessionID != sessionID || s.UserID != userID || !now.Before(s.ExpiresAt) {
		return "", time.Time{}, ErrSSHTerminalSessionInvalid
	}
	key := "connection:" + attachID
	p, ok := r.pending[key]
	if !ok || p.Attach.SessionID != sessionID || p.Attach.UserID != userID || p.Attach.Channel != channel || !now.Before(p.ExpiresAt) {
		return "", time.Time{}, ErrSSHTerminalSessionInvalid
	}
	if active := r.active[sessionID]; len(active) >= terminalstream.MaxConcurrentAttachesPerSession {
		return "", time.Time{}, ErrSSHTerminalSessionInvalid
	}
	ticket, err := opaqueSSHToken()
	if err != nil {
		return "", time.Time{}, err
	}
	expires := now.Add(30 * time.Second)
	if p.ExpiresAt.Before(expires) {
		expires = p.ExpiresAt
	}
	if s.ExpiresAt.Before(expires) {
		expires = s.ExpiresAt
	}
	p.ExpiresAt = expires
	r.pending[ticket] = p
	delete(r.pending, key)
	return ticket, expires, nil
}

// Consume validates the shared session cookie and atomically consumes a pane ticket.
func (r *SSHTerminalSessionRegistry) Consume(ctx context.Context, cookie, ticket, sessionID string, now time.Time) (SSHTerminalAttach, error) {
	if err := ctx.Err(); err != nil {
		return SSHTerminalAttach{}, ctx.Err()
	}
	if r == nil || cookie == "" || ticket == "" || sessionID == "" {
		return SSHTerminalAttach{}, ErrSSHTerminalSessionInvalid
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return SSHTerminalAttach{}, ctx.Err()
	}
	r.pruneLocked(now)
	s, ok := r.sessions[cookie]
	if !ok || s.SessionID != sessionID || !now.Before(s.ExpiresAt) {
		return SSHTerminalAttach{}, ErrSSHTerminalSessionInvalid
	}
	p, ok := r.pending[ticket]
	if !ok || p.Attach.SessionID != sessionID || p.Attach.UserID != s.UserID || !now.Before(p.ExpiresAt) {
		return SSHTerminalAttach{}, ErrSSHTerminalSessionInvalid
	}
	if r.active[sessionID] == nil {
		r.active[sessionID] = map[string]sshTerminalActive{}
	}
	if len(r.active[sessionID]) >= terminalstream.MaxConcurrentAttachesPerSession {
		delete(r.pending, ticket)
		return SSHTerminalAttach{}, ErrSSHTerminalSessionInvalid
	}
	if _, exists := r.active[sessionID][p.Attach.AttachID]; exists {
		delete(r.pending, ticket)
		return SSHTerminalAttach{}, ErrSSHTerminalSessionInvalid
	}
	delete(r.pending, ticket)
	p.Attach.Generation = r.generations[sessionID]
	r.active[sessionID][p.Attach.AttachID] = sshTerminalActive{Generation: p.Attach.Generation}
	return p.Attach, nil
}

// ConfirmActive binds a consumed reservation to the Gateway owner before any proxy dial.
// Redis implementations use server time for the lease; the in-memory implementation
// mirrors the state transition for deterministic tests.
func (r *SSHTerminalSessionRegistry) ConfirmActive(ctx context.Context, sessionID, attachID string, generation uint64, owner string, lease time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if r == nil || sessionID == "" || attachID == "" || owner == "" || lease < 5*time.Second || lease > 2*time.Minute {
		return ErrSSHTerminalSessionInvalid
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if generation != r.generations[sessionID] {
		return ErrSSHTerminalSessionInvalid
	}
	active, ok := r.active[sessionID][attachID]
	if !ok {
		return ErrSSHTerminalSessionInvalid
	}
	if active.Owner != "" && active.Owner != owner {
		return ErrSSHTerminalSessionInvalid
	}
	active.Generation, active.Owner, active.LeaseUntil = generation, owner, time.Now().Add(lease)
	r.active[sessionID][attachID] = active
	return nil
}

// RevokeSession atomically invalidates the browser cookie, pending tickets and
// active reservations, then advances the session generation.
func (r *SSHTerminalSessionRegistry) RevokeSession(ctx context.Context, sessionID string) (uint64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if r == nil || sessionID == "" {
		return 0, ErrSSHTerminalSessionInvalid
	}
	r.mu.Lock()
	if err := ctx.Err(); err != nil {
		r.mu.Unlock()
		return 0, err
	}
	for token, session := range r.sessions {
		if session.SessionID == sessionID {
			delete(r.sessions, token)
			delete(r.byIdentity, sshSessionKey(session.SessionID, session.UserID))
		}
	}
	for token, pending := range r.pending {
		if pending.Attach.SessionID == sessionID {
			delete(r.pending, token)
		}
	}
	delete(r.active, sessionID)
	r.revoked[sessionID] = true
	r.generations[sessionID]++
	generation := r.generations[sessionID]
	r.mu.Unlock()
	return generation, nil
}

func (r *SSHTerminalSessionRegistry) Release(ctx context.Context, sessionID, attachID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if r == nil {
		return ErrSSHTerminalSessionInvalid
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	delete(r.active[sessionID], attachID)
	if len(r.active[sessionID]) == 0 {
		delete(r.active, sessionID)
	}
	return nil
}
func (r *SSHTerminalSessionRegistry) pendingCountLocked(sessionID string) int {
	count := 0
	for _, pending := range r.pending {
		if pending.Attach.SessionID == sessionID {
			count++
		}
	}
	return count
}

func (r *SSHTerminalSessionRegistry) pruneLocked(now time.Time) {
	expiredSessions := make(map[string]struct{})
	for token, s := range r.sessions {
		if !now.Before(s.ExpiresAt) {
			delete(r.sessions, token)
			delete(r.byIdentity, sshSessionKey(s.SessionID, s.UserID))
			expiredSessions[s.SessionID] = struct{}{}
		}
	}
	for sessionID := range expiredSessions {
		delete(r.active, sessionID)
		for token, pending := range r.pending {
			if pending.Attach.SessionID == sessionID {
				delete(r.pending, token)
			}
		}
	}
	for token, p := range r.pending {
		if !now.Before(p.ExpiresAt) {
			delete(r.pending, token)
		}
	}
}

// SSHTerminalRelayRegistry tracks only relay cancellation functions owned by
// this Gateway process. It must never be persisted or shared between replicas.
type sshTerminalLocalRelay struct {
	generation uint64
	cancel     context.CancelFunc
}

type SSHTerminalRelayRegistry struct {
	mu                sync.Mutex
	active            map[string]map[string]sshTerminalLocalRelay
	minimumGeneration map[string]uint64
	sessionByHash     map[string]string
}

func NewSSHTerminalRelayRegistry() *SSHTerminalRelayRegistry {
	return &SSHTerminalRelayRegistry{active: make(map[string]map[string]sshTerminalLocalRelay), minimumGeneration: make(map[string]uint64), sessionByHash: make(map[string]string)}
}

// BindActive associates a locally-owned relay with a previously reserved store slot.
func (r *SSHTerminalRelayRegistry) BindActive(sessionID, attachID string, generation uint64, cancel context.CancelFunc) bool {
	if r == nil || sessionID == "" || attachID == "" || cancel == nil {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sessionByHash[redisDigest(sessionID)] = sessionID
	if generation < r.minimumGeneration[sessionID] {
		return false
	}
	if r.active[sessionID] == nil {
		r.active[sessionID] = make(map[string]sshTerminalLocalRelay)
	}
	if _, exists := r.active[sessionID][attachID]; exists {
		return false
	}
	r.active[sessionID][attachID] = sshTerminalLocalRelay{generation: generation, cancel: cancel}
	return true
}

func (r *SSHTerminalRelayRegistry) Release(sessionID, attachID string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	delete(r.active[sessionID], attachID)
	if len(r.active[sessionID]) == 0 {
		delete(r.active, sessionID)
		delete(r.sessionByHash, redisDigest(sessionID))
	}
	r.mu.Unlock()
}

// ObserveSession records the local identity before the distributed active
// reservation is confirmed, closing the Pub/Sub race with concurrent revocation.
func (r *SSHTerminalRelayRegistry) ObserveSession(sessionID string) {
	if r == nil || sessionID == "" {
		return
	}
	r.mu.Lock()
	r.sessionByHash[redisDigest(sessionID)] = sessionID
	r.mu.Unlock()
}

// ActiveSessionGenerations returns a snapshot for periodic Redis reconciliation.
func (r *SSHTerminalRelayRegistry) ActiveSessionGenerations() map[string]uint64 {
	result := make(map[string]uint64)
	if r == nil {
		return result
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for sessionID, relays := range r.active {
		for _, relay := range relays {
			result[sessionID] = relay.generation
			break
		}
	}
	return result
}

type SSHTerminalLocalRelay struct {
	SessionID, AttachID string
	Generation          uint64
}

func (r *SSHTerminalRelayRegistry) ActiveRelays() []SSHTerminalLocalRelay {
	if r == nil {
		return nil
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	result := make([]SSHTerminalLocalRelay, 0)
	for sessionID, relays := range r.active {
		for attachID, relay := range relays {
			result = append(result, SSHTerminalLocalRelay{SessionID: sessionID, AttachID: attachID, Generation: relay.generation})
		}
	}
	return result
}

func (r *SSHTerminalRelayRegistry) CancelAttach(sessionID, attachID string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	relay, ok := r.active[sessionID][attachID]
	if ok {
		delete(r.active[sessionID], attachID)
	}
	if len(r.active[sessionID]) == 0 {
		delete(r.active, sessionID)
		delete(r.sessionByHash, redisDigest(sessionID))
	}
	r.mu.Unlock()
	if ok {
		relay.cancel()
	}
}

// RevokeSessionHash resolves a non-reversible Redis session identifier to a
// locally observed session and cancels relays below the announced generation.
func (r *SSHTerminalRelayRegistry) RevokeSessionHash(sessionHash string, generation uint64) {
	if r == nil {
		return
	}
	r.mu.Lock()
	sessionID := r.sessionByHash[sessionHash]
	r.mu.Unlock()
	if sessionID != "" {
		r.RevokeSession(sessionID, generation)
	}
}

// RevokeAll cancels every relay owned by this process. It is the fail-safe
// local action when shared revocation cannot be confirmed after Broker success.
func (r *SSHTerminalRelayRegistry) RevokeAll(sessionID string) {
	if r == nil || sessionID == "" {
		return
	}
	r.mu.Lock()
	cancels := make([]context.CancelFunc, 0, len(r.active[sessionID]))
	for _, relay := range r.active[sessionID] {
		cancels = append(cancels, relay.cancel)
	}
	delete(r.active, sessionID)
	delete(r.sessionByHash, redisDigest(sessionID))
	r.mu.Unlock()
	for _, cancel := range cancels {
		cancel()
	}
}

// RevokeSession cancels only relays owned by this process. Shared attach state
// is revoked separately through SSHTerminalSessionStore.
func (r *SSHTerminalRelayRegistry) RevokeSession(sessionID string, generation uint64) {
	if r == nil || sessionID == "" {
		return
	}
	r.mu.Lock()
	if generation > r.minimumGeneration[sessionID] {
		r.minimumGeneration[sessionID] = generation
	}
	cancels := make([]context.CancelFunc, 0, len(r.active[sessionID]))
	for attachID, relay := range r.active[sessionID] {
		if relay.generation < generation {
			cancels = append(cancels, relay.cancel)
			delete(r.active[sessionID], attachID)
		}
	}
	if len(r.active[sessionID]) == 0 {
		delete(r.active, sessionID)
		delete(r.sessionByHash, redisDigest(sessionID))
	}
	r.mu.Unlock()
	for _, cancel := range cancels {
		cancel()
	}
}
