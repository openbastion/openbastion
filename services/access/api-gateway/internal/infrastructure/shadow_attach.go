package infrastructure

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
	"time"
)

var ErrShadowAttachInvalid = errors.New("Shadow attach is unknown, expired, or already used")

type ShadowAttach struct {
	SessionID   string
	UserID      string
	RequestID   string
	Endpoint    string
	ProxyTicket string
	ExpiresAt   time.Time
}
type shadowAttachEntry struct {
	attach     ShadowAttach
	ticketHash [32]byte
}
type ShadowAttachRegistry struct {
	mu       sync.Mutex
	entries  map[string]shadowAttachEntry
	active   map[string]string
	upgrades map[string]upgradeWindow
}

func NewShadowAttachRegistry() *ShadowAttachRegistry {
	return &ShadowAttachRegistry{entries: map[string]shadowAttachEntry{}, active: map[string]string{}, upgrades: map[string]upgradeWindow{}}
}
func (r *ShadowAttachRegistry) Register(a ShadowAttach) (cookieToken, appTicket string, err error) {
	if a.SessionID == "" || a.UserID == "" || a.RequestID == "" || a.Endpoint == "" || a.ProxyTicket == "" || a.ExpiresAt.IsZero() {
		return "", "", ErrShadowAttachInvalid
	}
	var cookieRaw, ticketRaw [32]byte
	if _, err = rand.Read(cookieRaw[:]); err != nil {
		return "", "", fmt.Errorf("Shadow cookie generation failed")
	}
	if _, err = rand.Read(ticketRaw[:]); err != nil {
		return "", "", fmt.Errorf("Shadow ticket generation failed")
	}
	cookieToken = hex.EncodeToString(cookieRaw[:])
	appTicket = hex.EncodeToString(ticketRaw[:])
	ticketHash := sha256.Sum256([]byte(appTicket))
	r.mu.Lock()
	defer r.mu.Unlock()
	r.pruneLocked(time.Now())
	if _, ok := r.active[a.SessionID]; ok {
		return "", "", ErrShadowAttachInvalid
	}
	for token, entry := range r.entries {
		if entry.attach.SessionID == a.SessionID {
			delete(r.entries, token)
		}
	}
	r.entries[cookieToken] = shadowAttachEntry{attach: a, ticketHash: ticketHash}
	return cookieToken, appTicket, nil
}
func (r *ShadowAttachRegistry) Consume(cookieToken, appTicket, sessionID string, now time.Time) (ShadowAttach, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	entry, ok := r.entries[cookieToken]
	if !ok || cookieToken == "" || appTicket == "" {
		return ShadowAttach{}, ErrShadowAttachInvalid
	}
	if entry.attach.SessionID != sessionID {
		return ShadowAttach{}, ErrShadowAttachInvalid
	}
	if !now.Before(entry.attach.ExpiresAt) {
		delete(r.entries, cookieToken)
		return ShadowAttach{}, ErrShadowAttachInvalid
	}
	hash := sha256.Sum256([]byte(appTicket))
	if subtle.ConstantTimeCompare(hash[:], entry.ticketHash[:]) != 1 {
		return ShadowAttach{}, ErrShadowAttachInvalid
	}
	if _, active := r.active[sessionID]; active {
		delete(r.entries, cookieToken)
		return ShadowAttach{}, ErrShadowAttachInvalid
	}
	delete(r.entries, cookieToken)
	r.active[sessionID] = entry.attach.RequestID
	return entry.attach, nil
}
func (r *ShadowAttachRegistry) ReleaseSession(sessionID, requestID string) {
	r.mu.Lock()
	if r.active[sessionID] == requestID {
		delete(r.active, sessionID)
	}
	r.mu.Unlock()
}
func (r *ShadowAttachRegistry) AllowUpgrade(userID string, now time.Time) bool {
	if userID == "" {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.pruneLocked(now)
	w := r.upgrades[userID]
	if w.startedAt.IsZero() || now.Before(w.startedAt) || now.Sub(w.startedAt) >= time.Minute {
		w = upgradeWindow{startedAt: now}
	}
	if w.count >= 10 {
		r.upgrades[userID] = w
		return false
	}
	w.count++
	r.upgrades[userID] = w
	return true
}
func (r *ShadowAttachRegistry) pruneLocked(now time.Time) {
	for token, entry := range r.entries {
		if !now.Before(entry.attach.ExpiresAt) {
			delete(r.entries, token)
		}
	}
	for user, w := range r.upgrades {
		if now.Before(w.startedAt) || now.Sub(w.startedAt) >= time.Minute {
			delete(r.upgrades, user)
		}
	}
}

// ShadowAttachStore is the shared persistence boundary for one-shot browser
// tickets. Implementations must make registration and consumption atomic across
// Gateway replicas and must never persist raw browser or Proxy capabilities.
type ShadowAttachStore interface {
	RegisterContext(context.Context, ShadowAttach) (string, string, error)
	ConsumeContext(context.Context, string, string, string, time.Time) (ShadowAttach, error)
	ReleaseSessionContext(context.Context, string, string) error
	AllowUpgradeContext(context.Context, string, time.Time) (bool, error)
}

func (r *ShadowAttachRegistry) RegisterContext(ctx context.Context, a ShadowAttach) (string, string, error) {
	if ctx == nil {
		return "", "", ErrShadowAttachInvalid
	}
	if err := ctx.Err(); err != nil {
		return "", "", err
	}
	cookie, ticket, err := r.Register(a)
	if err != nil {
		return "", "", err
	}
	if err := ctx.Err(); err != nil {
		r.mu.Lock()
		for token, entry := range r.entries {
			if entry.attach.SessionID == a.SessionID && entry.attach.RequestID == a.RequestID {
				delete(r.entries, token)
			}
		}
		r.mu.Unlock()
		return "", "", err
	}
	return cookie, ticket, nil
}
func (r *ShadowAttachRegistry) ConsumeContext(ctx context.Context, cookie, ticket, session string, now time.Time) (ShadowAttach, error) {
	if ctx == nil {
		return ShadowAttach{}, ErrShadowAttachInvalid
	}
	if err := ctx.Err(); err != nil {
		return ShadowAttach{}, err
	}
	return r.Consume(cookie, ticket, session, now)
}
func (r *ShadowAttachRegistry) ReleaseSessionContext(ctx context.Context, session, request string) error {
	if ctx == nil {
		return ErrShadowAttachInvalid
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	r.ReleaseSession(session, request)
	return nil
}
func (r *ShadowAttachRegistry) AllowUpgradeContext(ctx context.Context, user string, now time.Time) (bool, error) {
	if ctx == nil {
		return false, ErrShadowAttachInvalid
	}
	if err := ctx.Err(); err != nil {
		return false, err
	}
	return r.AllowUpgrade(user, now), nil
}
