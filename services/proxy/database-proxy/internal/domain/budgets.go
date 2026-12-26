package domain

import (
	"context"
	"sync"
	"time"
)

// The recorder reads the whole chain of a session again at each entry (ADR-0218), so a session that
// grew for ever would slow every other one: what one may record is bounded.
const (
	MaxSessionStatements     = 10_000
	MaxSessionStatementBytes = 32 << 20
)

type budget struct {
	statements, bytes int
	until             time.Time
}

// Budgets counts what each session has recorded, over all of its connections.
type Budgets struct {
	mu       sync.Mutex
	sessions map[string]*budget
	now      func() time.Time
}

func NewBudgets(now func() time.Time) *Budgets {
	if now == nil {
		now = time.Now
	}
	return &Budgets{sessions: map[string]*budget{}, now: now}
}

// Open remembers the session until its end, which is when its count is forgotten.
func (b *Budgets) Open(sessionID string, until time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	for id, s := range b.sessions {
		if !s.until.After(b.now()) {
			delete(b.sessions, id)
		}
	}
	s := b.sessions[sessionID]
	if s == nil {
		s = &budget{}
		b.sessions[sessionID] = s
	}
	if until.After(s.until) {
		s.until = until
	}
}

// Spend takes one statement of size bytes, or says that the session has none left.
func (b *Budgets) Spend(sessionID string, size int) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := b.sessions[sessionID]
	if s == nil || s.statements >= MaxSessionStatements || s.bytes+size > MaxSessionStatementBytes {
		return false
	}
	s.statements++
	s.bytes += size
	return true
}

// Memory is what the results being read may take together.
type Memory struct {
	mu      sync.Mutex
	free    int64
	waiting []chan struct{}
}

func NewMemory(bytes int64) *Memory { return &Memory{free: bytes} }

// Acquire waits for n bytes until ctx ends.
func (m *Memory) Acquire(ctx context.Context, n int64) (release func(), err error) {
	m.mu.Lock()
	for {
		if m.free >= n {
			m.free -= n
			m.mu.Unlock()
			var once sync.Once
			return func() { once.Do(func() { m.give(n) }) }, nil
		}
		turn := make(chan struct{})
		m.waiting = append(m.waiting, turn)
		m.mu.Unlock()
		select {
		case <-turn:
		case <-ctx.Done():
			m.mu.Lock()
			for i, w := range m.waiting {
				if w == turn {
					m.waiting = append(m.waiting[:i], m.waiting[i+1:]...)
				}
			}
			m.wakeLocked() // the turn may have been given meanwhile
			m.mu.Unlock()
			return nil, ctx.Err()
		}
		m.mu.Lock()
	}
}

func (m *Memory) give(n int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.free += n
	m.wakeLocked()
}

// wakeLocked lets every waiter look again: each takes what it finds.
func (m *Memory) wakeLocked() {
	for _, w := range m.waiting {
		close(w)
	}
	m.waiting = nil
}
