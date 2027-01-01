package domain

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"sync"
	"time"
)

var (
	ErrInvalidTicket         = errors.New("connection ticket unknown, expired, or already used")
	ErrTicketCapacity        = errors.New("database proxy ticket capacity reached")
	ErrInvalidTicketCapacity = errors.New("invalid database proxy ticket capacity")
	ErrTooManyTickets        = errors.New("the session has as many pending connection tickets as it may have connections")
)

const (
	TicketBytes      = 32
	MaxSessionLength = 7 * 24 * time.Hour
	// MaxTicketLifetime is short: the Gateway spends the ticket at once, or never.
	MaxTicketLifetime = time.Minute
	// NativeTicketLifetime is what a person has to paste a ticket into their own client.
	NativeTicketLifetime = 5 * time.Minute
)

// PendingSession contains only control metadata and a one-use Vault scope.
// It never contains target credential material, nor who or where the target is: the
// Vault says that (ADR-0237 §18). ExpiresAt is the end of the session.
type PendingSession struct {
	SessionID  string
	ActorID    string
	Protocol   string
	ScopeToken []byte
	ExpiresAt  time.Time
	// Site whose agents reach the target (ADR-0250): the secret of the target of another is not used.
	Site string
	// Native says that the ticket opens the listener of native clients, and nothing else: the Gateway's
	// ticket never opens it.
	Native     bool
	ticketEnds time.Time
}

type TicketStore struct {
	mu         sync.Mutex
	pending    map[[sha256.Size]byte]PendingSession
	bySession  map[string]map[[sha256.Size]byte]struct{}
	revoked    map[string]time.Time
	maxTickets int
	now        func() time.Time
}

func NewTicketStore(maxTickets int, now func() time.Time) (*TicketStore, error) {
	if maxTickets < 1 || maxTickets > 4096 {
		return nil, ErrInvalidTicketCapacity
	}
	if now == nil {
		now = time.Now
	}
	return &TicketStore{
		pending:    make(map[[sha256.Size]byte]PendingSession),
		bySession:  make(map[string]map[[sha256.Size]byte]struct{}),
		revoked:    make(map[string]time.Time),
		maxTickets: maxTickets,
		now:        now,
	}, nil
}

// Register issues a high-entropy opaque ticket and stores only its SHA-256 digest. A session has one
// native ticket at most: a new one replaces the one nobody used.
func (s *TicketStore) Register(session PendingSession) (string, error) {
	ticket, _, err := s.Issue(session)
	return ticket, err
}

// Issue is Register, and says when the ticket ends.
func (s *TicketStore) Issue(session PendingSession) (string, time.Time, error) {
	now := s.now().UTC()
	if session.SessionID == "" || len(session.ScopeToken) == 0 || !session.ExpiresAt.After(now) || session.ExpiresAt.Sub(now) > MaxSessionLength {
		return "", time.Time{}, ErrInvalidTicket
	}
	raw := make([]byte, TicketBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", time.Time{}, fmt.Errorf("generate connection ticket: %w", err)
	}
	ticket := base64.RawURLEncoding.EncodeToString(raw)
	digest := sha256.Sum256(raw)
	for i := range raw {
		raw[i] = 0
	}

	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked(now)
	if _, revoked := s.revoked[session.SessionID]; revoked {
		return "", time.Time{}, ErrInvalidTicket
	}
	lifetime := MaxTicketLifetime
	if session.Native {
		lifetime = NativeTicketLifetime
		for digest := range s.bySession[session.SessionID] {
			if s.pending[digest].Native {
				zero(s.pending[digest].ScopeToken)
				s.dropLocked(digest, session.SessionID)
			}
		}
	}
	if len(s.bySession[session.SessionID]) >= DefaultMaxConnectionsPerSession {
		return "", time.Time{}, ErrTooManyTickets
	}
	if len(s.pending) >= s.maxTickets {
		return "", time.Time{}, ErrTicketCapacity
	}
	session.ScopeToken = append([]byte(nil), session.ScopeToken...)
	session.ticketEnds = now.Add(lifetime)
	if session.ExpiresAt.Before(session.ticketEnds) {
		session.ticketEnds = session.ExpiresAt
	}
	s.pending[digest] = session
	if s.bySession[session.SessionID] == nil {
		s.bySession[session.SessionID] = make(map[[sha256.Size]byte]struct{})
	}
	s.bySession[session.SessionID][digest] = struct{}{}
	return ticket, session.ticketEnds, nil
}

// Consume atomically validates and removes the ticket of a workbench. Only the digest is used
// for lookup, so the bearer token is never retained after registration.
func (s *TicketStore) Consume(ticket string) (PendingSession, error) {
	return s.consume(ticket, func(session PendingSession) bool { return !session.Native })
}

// ConsumeNative is Consume, for the ticket of a native client that speaks protocol.
func (s *TicketStore) ConsumeNative(ticket, protocol string) (PendingSession, error) {
	return s.consume(ticket, func(session PendingSession) bool { return session.Native && session.Protocol == protocol })
}

// consume removes the ticket even when it is shown at the wrong door: it has left the hands it was for.
func (s *TicketStore) consume(ticket string, here func(PendingSession) bool) (PendingSession, error) {
	raw, err := base64.RawURLEncoding.DecodeString(ticket)
	if err != nil || len(raw) != TicketBytes {
		return PendingSession{}, ErrInvalidTicket
	}
	digest := sha256.Sum256(raw)
	for i := range raw {
		raw[i] = 0
	}

	now := s.now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked(now)
	session, ok := s.pending[digest]
	if !ok || !session.ticketEnds.After(now) {
		return PendingSession{}, ErrInvalidTicket
	}
	s.dropLocked(digest, session.SessionID)
	if _, revoked := s.revoked[session.SessionID]; revoked || !here(session) {
		zero(session.ScopeToken)
		return PendingSession{}, ErrInvalidTicket
	}
	return session, nil
}

// RevokeSession drops an unused ticket and remembers the revocation until expiresAt.
func (s *TicketStore) RevokeSession(sessionID string, expiresAt time.Time) int {
	now := s.now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked(now)
	if expiresAt.After(now) {
		if max := now.Add(MaxSessionLength); expiresAt.After(max) {
			expiresAt = max
		}
		s.revoked[sessionID] = expiresAt.UTC()
	}
	dropped := 0
	for digest := range s.bySession[sessionID] {
		zero(s.pending[digest].ScopeToken)
		s.dropLocked(digest, sessionID)
		dropped++
	}
	return dropped
}

func (s *TicketStore) dropLocked(digest [sha256.Size]byte, sessionID string) {
	delete(s.pending, digest)
	delete(s.bySession[sessionID], digest)
	if len(s.bySession[sessionID]) == 0 {
		delete(s.bySession, sessionID)
	}
}

func (s *TicketStore) IsRevoked(sessionID string) bool {
	now := s.now().UTC()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked(now)
	_, ok := s.revoked[sessionID]
	return ok
}

func (s *TicketStore) pruneLocked(now time.Time) {
	for sessionID, until := range s.revoked {
		if !until.After(now) {
			delete(s.revoked, sessionID)
		}
	}
	for digest, session := range s.pending {
		if !session.ticketEnds.After(now) {
			zero(session.ScopeToken)
			s.dropLocked(digest, session.SessionID)
		}
	}
}

func zero(p []byte) {
	for i := range p {
		p[i] = 0
	}
}

// PendingCount is a bounded operational count; it never exposes ticket digests or scope tokens.
func (s *TicketStore) PendingCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked(s.now().UTC())
	return len(s.pending)
}
