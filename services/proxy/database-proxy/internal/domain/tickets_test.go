package domain

import (
	"errors"
	"sync"
	"testing"
	"time"
)

func TestTicketStoreConsumesOnceAndStoresOnlyDigest(t *testing.T) {
	now := time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)
	store, err := NewTicketStore(8, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	ticket, err := store.Register(PendingSession{SessionID: "s1", ActorID: "u1", ScopeToken: []byte("vault-scope"), ExpiresAt: now.Add(time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	if len(store.pending) != 1 {
		t.Fatalf("pending count = %d", len(store.pending))
	}
	for digest := range store.pending {
		if string(digest[:]) == ticket {
			t.Fatal("plaintext ticket was stored as the map key")
		}
	}
	got, err := store.Consume(ticket)
	if err != nil || got.SessionID != "s1" || string(got.ScopeToken) != "vault-scope" {
		t.Fatalf("Consume = %#v, %v", got, err)
	}
	if _, err := store.Consume(ticket); !errors.Is(err, ErrInvalidTicket) {
		t.Fatalf("replay error = %v", err)
	}
}

func TestTicketStoreExpiresAndRevokesTickets(t *testing.T) {
	now := time.Date(2026, 11, 25, 12, 0, 0, 0, time.UTC)
	store, err := NewTicketStore(8, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	expired, err := store.Register(PendingSession{SessionID: "expired", ScopeToken: []byte("scope"), ExpiresAt: now.Add(-time.Second)})
	if err == nil || expired != "" {
		t.Fatalf("expired ticket registration = %q, %v", expired, err)
	}
	ticket, err := store.Register(PendingSession{SessionID: "s1", ScopeToken: []byte("scope"), ExpiresAt: now.Add(time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	if n := store.RevokeSession("s1", now.Add(time.Hour)); n != 1 {
		t.Fatalf("revoked tickets = %d", n)
	}
	if !store.IsRevoked("s1") {
		t.Fatal("session revocation was not retained")
	}
	if _, err := store.Consume(ticket); !errors.Is(err, ErrInvalidTicket) {
		t.Fatalf("revoked ticket error = %v", err)
	}
}

func TestTicketStoreBoundsPendingTickets(t *testing.T) {
	now := time.Now().UTC()
	store, err := NewTicketStore(1, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Register(PendingSession{SessionID: "s1", ScopeToken: []byte("one"), ExpiresAt: now.Add(time.Minute)}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Register(PendingSession{SessionID: "s2", ScopeToken: []byte("two"), ExpiresAt: now.Add(time.Minute)}); !errors.Is(err, ErrTicketCapacity) {
		t.Fatalf("capacity error = %v", err)
	}
}

// A session opens four tabs, not five; a ticket nobody spent frees its place after a minute, long
// before the session ends.
func TestTicketStoreHoldsATicketPerConnectionAndForAMinute(t *testing.T) {
	now := time.Now().UTC()
	store, err := NewTicketStore(16, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	session := PendingSession{SessionID: "s1", ScopeToken: []byte("scope"), ExpiresAt: now.Add(time.Hour)}
	var tickets []string
	for range 4 {
		ticket, err := store.Register(session)
		if err != nil {
			t.Fatal(err)
		}
		tickets = append(tickets, ticket)
	}
	if _, err := store.Register(session); !errors.Is(err, ErrTooManyTickets) {
		t.Fatalf("a fifth ticket: %v", err)
	}
	if _, err := store.Consume(tickets[0]); err != nil {
		t.Fatal(err)
	}
	now = now.Add(MaxTicketLifetime)
	if _, err := store.Consume(tickets[1]); !errors.Is(err, ErrInvalidTicket) {
		t.Fatalf("an old ticket: %v", err)
	}
	if store.PendingCount() != 0 {
		t.Fatalf("%d tickets are kept", store.PendingCount())
	}
	for range 4 {
		if _, err := store.Register(session); err != nil {
			t.Fatal(err)
		}
	}
	if n := store.RevokeSession("s1", now.Add(time.Hour)); n != 4 || store.PendingCount() != 0 {
		t.Fatalf("%d revoked, %d left", n, store.PendingCount())
	}
}

func TestTicketStoreConcurrentConsumeHasOneWinner(t *testing.T) {
	now := time.Now().UTC()
	store, err := NewTicketStore(8, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	ticket, err := store.Register(PendingSession{SessionID: "s1", ScopeToken: []byte("scope"), ExpiresAt: now.Add(time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	winners := 0
	for range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := store.Consume(ticket); err == nil {
				mu.Lock()
				winners++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if winners != 1 {
		t.Fatalf("successful consumes = %d, want 1", winners)
	}
}

func TestTicketStore_ANativeTicketOpensOneDoorAndReplacesTheLast(t *testing.T) {
	now := time.Date(2026, 12, 27, 12, 0, 0, 0, time.UTC)
	store, err := NewTicketStore(16, func() time.Time { return now })
	if err != nil {
		t.Fatal(err)
	}
	session := PendingSession{SessionID: "s1", ActorID: "alice", Protocol: "postgresql", ScopeToken: []byte("scope"), ExpiresAt: now.Add(time.Hour)}
	native := session
	native.Native = true

	for range DefaultMaxConnectionsPerSession + 2 { // tickets nobody used do not close the workbench
		if _, err := store.Register(native); err != nil {
			t.Fatal(err)
		}
	}
	old, ends, err := store.Issue(native)
	if err != nil || !ends.Equal(now.Add(NativeTicketLifetime)) {
		t.Fatal(ends, err)
	}
	fresh, err := store.Register(native)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.ConsumeNative(old, "postgresql"); !errors.Is(err, ErrInvalidTicket) {
		t.Fatalf("the replaced ticket: %v", err)
	}
	if got, err := store.ConsumeNative(fresh, "postgresql"); err != nil || !got.Native || string(got.ScopeToken) != "scope" {
		t.Fatal(got, err)
	}
	if _, err := store.ConsumeNative(fresh, "postgresql"); !errors.Is(err, ErrInvalidTicket) {
		t.Fatalf("a replay: %v", err)
	}

	workbench, _ := store.Register(session)
	fresh, _ = store.Register(native)
	if _, err := store.ConsumeNative(workbench, "postgresql"); !errors.Is(err, ErrInvalidTicket) {
		t.Fatalf("the Gateway's ticket opened the native listener: %v", err)
	}
	if _, err := store.Consume(fresh); !errors.Is(err, ErrInvalidTicket) {
		t.Fatalf("a native ticket opened the workbench: %v", err)
	}
	if store.PendingCount() != 0 {
		t.Fatal("a ticket shown at the wrong door still lives")
	}

	fresh, _ = store.Register(native)
	now = now.Add(NativeTicketLifetime)
	if _, err := store.ConsumeNative(fresh, "postgresql"); !errors.Is(err, ErrInvalidTicket) {
		t.Fatalf("an expired ticket: %v", err)
	}
	native.ExpiresAt = now.Add(time.Minute)
	if _, ends, err := store.Issue(native); err != nil || !ends.Equal(native.ExpiresAt) {
		t.Fatalf("a ticket outlives its session: %v %v", ends, err)
	}
}
