package infrastructure

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/openbastion/openbastion/pkg/terminalstream"
)

var ErrSSHTerminalAttachInvalid = errors.New("SSH terminal attach is unknown, expired, already used, or at capacity")

// SSHTerminalAttach is private Gateway state. Ticket is the Session Broker's
// proxy ticket and must only be handed to the internal SSH Proxy dialer.
type SSHTerminalAttach struct {
	SessionID string
	UserID    string
	AttachID  string
	Endpoint  string
	Ticket    string
	ExpiresAt time.Time
}

type SSHTerminalAttachRegistry struct {
	mu      sync.Mutex
	pending map[string]SSHTerminalAttach
	active  map[string]map[string]struct{} // session -> attach IDs
}

func NewSSHTerminalAttachRegistry() *SSHTerminalAttachRegistry {
	return &SSHTerminalAttachRegistry{pending: make(map[string]SSHTerminalAttach), active: make(map[string]map[string]struct{})}
}

// Register creates an opaque HttpOnly-cookie token. A pending token for the
// same session/attach pair is replaced, but active panes are never displaced.
func (r *SSHTerminalAttachRegistry) Register(a SSHTerminalAttach) (string, error) {
	if r == nil || a.SessionID == "" || a.UserID == "" || a.AttachID == "" || a.Endpoint == "" || a.Ticket == "" || a.ExpiresAt.IsZero() || !a.ExpiresAt.After(time.Now()) {
		return "", ErrSSHTerminalAttachInvalid
	}
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("SSH terminal attach token generation failed")
	}
	token := hex.EncodeToString(b)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.pruneLocked(time.Now())
	if active := r.active[a.SessionID]; len(active) >= terminalstream.MaxConcurrentAttachesPerSession {
		return "", ErrSSHTerminalAttachInvalid
	} else if _, exists := active[a.AttachID]; exists {
		return "", ErrSSHTerminalAttachInvalid
	}
	for key, existing := range r.pending {
		if existing.SessionID == a.SessionID && existing.AttachID == a.AttachID {
			delete(r.pending, key)
		}
	}
	r.pending[token] = a
	return token, nil
}

// Consume atomically binds the cookie to the expected user/session/attach ID
// and reserves one of the four session slots before any upstream dial.
func (r *SSHTerminalAttachRegistry) Consume(token, sessionID, userID, attachID string, now time.Time) (SSHTerminalAttach, error) {
	if r == nil || token == "" || sessionID == "" || userID == "" || attachID == "" {
		return SSHTerminalAttach{}, ErrSSHTerminalAttachInvalid
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.pruneLocked(now)
	a, ok := r.pending[token]
	if !ok || a.SessionID != sessionID || a.UserID != userID || a.AttachID != attachID || !now.Before(a.ExpiresAt) {
		return SSHTerminalAttach{}, ErrSSHTerminalAttachInvalid
	}
	if active := r.active[sessionID]; len(active) >= terminalstream.MaxConcurrentAttachesPerSession {
		delete(r.pending, token)
		return SSHTerminalAttach{}, ErrSSHTerminalAttachInvalid
	} else if _, exists := active[attachID]; exists {
		delete(r.pending, token)
		return SSHTerminalAttach{}, ErrSSHTerminalAttachInvalid
	}
	delete(r.pending, token)
	if r.active[sessionID] == nil {
		r.active[sessionID] = make(map[string]struct{})
	}
	r.active[sessionID][attachID] = struct{}{}
	return a, nil
}

func (r *SSHTerminalAttachRegistry) Release(sessionID, attachID string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.active[sessionID], attachID)
	if len(r.active[sessionID]) == 0 {
		delete(r.active, sessionID)
	}
}

func (r *SSHTerminalAttachRegistry) ReleaseSession(sessionID string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.active, sessionID)
	for token, a := range r.pending {
		if a.SessionID == sessionID {
			delete(r.pending, token)
		}
	}
}

func (r *SSHTerminalAttachRegistry) pruneLocked(now time.Time) {
	for token, a := range r.pending {
		if !now.Before(a.ExpiresAt) {
			delete(r.pending, token)
		}
	}
}
