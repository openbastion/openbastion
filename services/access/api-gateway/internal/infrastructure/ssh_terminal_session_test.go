package infrastructure

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestSSHTerminalSessionCookieSharedAndAttachTicketsSingleUse(t *testing.T) {
	r := NewSSHTerminalSessionRegistry()
	now := time.Now()
	expires := now.Add(5 * time.Minute)
	cookie, _, err := r.EnsureSessionCookie(context.Background(), "s1", "u1", expires)
	if err != nil {
		t.Fatal(err)
	}
	cookie2, _, err := r.EnsureSessionCookie(context.Background(), "s1", "u1", expires.Add(-time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if cookie != cookie2 {
		t.Fatal("session cookie changed between panes")
	}
	id, err := r.RegisterConnection(context.Background(), SSHTerminalAttach{SessionID: "s1", UserID: "u1", Endpoint: "ssh-proxy:8085", Ticket: "broker-secret", ExpiresAt: expires})
	if err != nil {
		t.Fatal(err)
	}
	ticket, expiry, err := r.IssueAttachTicket(context.Background(), cookie, "s1", "u1", id, now)
	if err != nil {
		t.Fatal(err)
	}
	if !expiry.After(now) || expiry.After(now.Add(30*time.Second)) {
		t.Fatalf("expiry=%v", expiry)
	}
	attach, err := r.Consume(context.Background(), cookie, ticket, "s1", now)
	if err != nil {
		t.Fatal(err)
	}
	if attach.Ticket != "broker-secret" || attach.AttachID != id {
		t.Fatalf("attach=%#v", attach)
	}
	if _, err := r.Consume(context.Background(), cookie, ticket, "s1", now); err == nil {
		t.Fatal("ticket reused")
	}
	if _, err := r.Consume(context.Background(), cookie, ticket, "s2", now); err == nil {
		t.Fatal("cross-session cookie accepted")
	}
	if err := r.Release(context.Background(), "s1", id); err != nil {
		t.Fatal(err)
	}
}

func TestSSHTerminalSessionRegistryRejectsCrossUserAndLimitsFourPanes(t *testing.T) {
	r := NewSSHTerminalSessionRegistry()
	now := time.Now()
	expires := now.Add(time.Minute)
	cookie, _, err := r.EnsureSessionCookie(context.Background(), "s", "u", expires)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 4; i++ {
		id, e := r.RegisterConnection(context.Background(), SSHTerminalAttach{SessionID: "s", UserID: "u", Endpoint: "proxy:1", Ticket: "t", ExpiresAt: expires})
		if e != nil {
			t.Fatal(e)
		}
		ticket, _, e := r.IssueAttachTicket(context.Background(), cookie, "s", "u", id, now)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = r.Consume(context.Background(), cookie, ticket, "s", now); e != nil {
			t.Fatal(e)
		}
	}
	if _, err := r.RegisterConnection(context.Background(), SSHTerminalAttach{SessionID: "s", UserID: "u", Endpoint: "proxy:1", Ticket: "fifth", ExpiresAt: expires}); err == nil {
		t.Fatal("fifth pane connection registered")
	}
	other := NewSSHTerminalSessionRegistry()
	otherCookie, _, err := other.EnsureSessionCookie(context.Background(), "s", "u", expires)
	if err != nil {
		t.Fatal(err)
	}
	id, err := other.RegisterConnection(context.Background(), SSHTerminalAttach{SessionID: "s", UserID: "u", Endpoint: "proxy:1", Ticket: "ticket", ExpiresAt: expires})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = other.IssueAttachTicket(context.Background(), otherCookie, "s", "other", id, now); err == nil {
		t.Fatal("cross-user attach ticket issued")
	}
}

func TestSSHTerminalAttachTicketConsumptionIsAtomic(t *testing.T) {
	r := NewSSHTerminalSessionRegistry()
	now := time.Now()
	expires := now.Add(time.Minute)
	cookie, _, err := r.EnsureSessionCookie(context.Background(), "session", "user", expires)
	if err != nil {
		t.Fatal(err)
	}
	id, err := r.RegisterConnection(context.Background(), SSHTerminalAttach{SessionID: "session", UserID: "user", Endpoint: "proxy:1", Ticket: "broker-ticket", ExpiresAt: expires})
	if err != nil {
		t.Fatal(err)
	}
	ticket, _, err := r.IssueAttachTicket(context.Background(), cookie, "session", "user", id, now)
	if err != nil {
		t.Fatal(err)
	}
	const workers = 32
	results := make(chan error, workers)
	for i := 0; i < workers; i++ {
		go func() { _, e := r.Consume(context.Background(), cookie, ticket, "session", now); results <- e }()
	}
	successes := 0
	for i := 0; i < workers; i++ {
		if <-results == nil {
			successes++
		}
	}
	if successes != 1 {
		t.Fatalf("successful consumes=%d, want exactly one", successes)
	}
}

func TestSSHTerminalSessionRevocationCancelsRelaysAndInvalidatesPendingTickets(t *testing.T) {
	r := NewSSHTerminalSessionRegistry()
	now := time.Now()
	expires := now.Add(time.Minute)
	cookie, _, err := r.EnsureSessionCookie(context.Background(), "session", "user", expires)
	if err != nil {
		t.Fatal(err)
	}
	pendingID, err := r.RegisterConnection(context.Background(), SSHTerminalAttach{SessionID: "session", UserID: "user", Endpoint: "proxy:1", Ticket: "pending-proxy-ticket", ExpiresAt: expires})
	if err != nil {
		t.Fatal(err)
	}
	pendingTicket, _, err := r.IssueAttachTicket(context.Background(), cookie, "session", "user", pendingID, now)
	if err != nil {
		t.Fatal(err)
	}
	activeID, err := r.RegisterConnection(context.Background(), SSHTerminalAttach{SessionID: "session", UserID: "user", Endpoint: "proxy:1", Ticket: "active-proxy-ticket", ExpiresAt: expires})
	if err != nil {
		t.Fatal(err)
	}
	activeTicket, _, err := r.IssueAttachTicket(context.Background(), cookie, "session", "user", activeID, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Consume(context.Background(), cookie, activeTicket, "session", now); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	relays := NewSSHTerminalRelayRegistry()
	if !relays.BindActive("session", activeID, 0, cancel) {
		t.Fatal("could not bind process-local relay")
	}
	generation, err := r.RevokeSession(context.Background(), "session")
	if err != nil {
		t.Fatal(err)
	}
	relays.RevokeSession("session", generation)
	select {
	case <-ctx.Done():
	case <-time.After(time.Second):
		t.Fatal("active relay was not cancelled")
	}
	if _, err := r.Consume(context.Background(), cookie, pendingTicket, "session", now); err == nil {
		t.Fatal("pending attach survived revocation")
	}
	if _, _, err := r.EnsureSessionCookie(context.Background(), "session", "user", expires); err == nil {
		t.Fatal("revoked session was allowed to create a replacement cookie")
	}
}

func TestSSHTerminalSessionExpiryReleasesAttachCapacity(t *testing.T) {
	r := NewSSHTerminalSessionRegistry()
	now := time.Now()
	expires := now.Add(time.Minute)
	cookie, _, err := r.EnsureSessionCookie(context.Background(), "session", "user", expires)
	if err != nil {
		t.Fatal(err)
	}
	id, err := r.RegisterConnection(context.Background(), SSHTerminalAttach{SessionID: "session", UserID: "user", Endpoint: "proxy:1", Ticket: "proxy-ticket", ExpiresAt: expires})
	if err != nil {
		t.Fatal(err)
	}
	ticket, _, err := r.IssueAttachTicket(context.Background(), cookie, "session", "user", id, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Consume(context.Background(), cookie, ticket, "session", now); err != nil {
		t.Fatal(err)
	}
	// Force the expiration boundary deterministically under the registry lock.
	r.mu.Lock()
	r.pruneLocked(expires)
	r.mu.Unlock()
	if _, err := r.RegisterConnection(context.Background(), SSHTerminalAttach{SessionID: "session", UserID: "user", Endpoint: "proxy:1", Ticket: "new-ticket", ExpiresAt: now.Add(2 * time.Minute)}); err != nil {
		t.Fatalf("expired session retained attach capacity: %v", err)
	}
}

func TestSSHTerminalRelayRegistryRevocationWinsRaceWithActiveBinding(t *testing.T) {
	r := NewSSHTerminalRelayRegistry()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	start := make(chan struct{})
	bound := make(chan bool, 1)
	go func() { <-start; bound <- r.BindActive("session", "attach", 0, cancel) }()
	go func() { <-start; r.RevokeSession("session", 1) }()
	close(start)
	wasBound := <-bound
	if wasBound {
		select {
		case <-ctx.Done():
		case <-time.After(time.Second):
			t.Fatal("local revocation raced past bound active relay")
		}
	}
}

func TestSSHTerminalRelayRegistryRejectsAttachConsumedBeforeRevocation(t *testing.T) {
	store := NewSSHTerminalSessionRegistry()
	relays := NewSSHTerminalRelayRegistry()
	now := time.Now()
	expires := now.Add(time.Minute)
	cookie, _, err := store.EnsureSessionCookie(context.Background(), "session", "user", expires)
	if err != nil {
		t.Fatal(err)
	}
	attachID, err := store.RegisterConnection(context.Background(), SSHTerminalAttach{SessionID: "session", UserID: "user", Endpoint: "proxy:1", Ticket: "broker-ticket", ExpiresAt: expires})
	if err != nil {
		t.Fatal(err)
	}
	ticket, _, err := store.IssueAttachTicket(context.Background(), cookie, "session", "user", attachID, now)
	if err != nil {
		t.Fatal(err)
	}
	attach, err := store.Consume(context.Background(), cookie, ticket, "session", now)
	if err != nil {
		t.Fatal(err)
	}
	generation, err := store.RevokeSession(context.Background(), "session")
	if err != nil {
		t.Fatal(err)
	}
	relays.RevokeSession("session", generation)
	cancel := context.CancelFunc(func() {})
	if relays.BindActive("session", attach.AttachID, attach.Generation, cancel) {
		t.Fatal("attach consumed before revocation was bound afterwards")
	}
}

func TestSSHTerminalSessionConfirmActiveRequiresCurrentGenerationAndOwner(t *testing.T) {
	store := NewSSHTerminalSessionRegistry()
	now := time.Now()
	expires := now.Add(time.Minute)
	cookie, _, err := store.EnsureSessionCookie(context.Background(), "session", "user", expires)
	if err != nil {
		t.Fatal(err)
	}
	id, err := store.RegisterConnection(context.Background(), SSHTerminalAttach{SessionID: "session", UserID: "user", Endpoint: "proxy:1", Ticket: "broker-ticket", ExpiresAt: expires})
	if err != nil {
		t.Fatal(err)
	}
	ticket, _, err := store.IssueAttachTicket(context.Background(), cookie, "session", "user", id, now)
	if err != nil {
		t.Fatal(err)
	}
	attach, err := store.Consume(context.Background(), cookie, ticket, "session", now)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.ConfirmActive(context.Background(), "session", id, attach.Generation, "gateway-a", 30*time.Second); err != nil {
		t.Fatal(err)
	}
	if err := store.ConfirmActive(context.Background(), "session", id, attach.Generation, "gateway-b", 30*time.Second); err == nil {
		t.Fatal("second Gateway owner replaced active lease")
	}
	if _, err := store.RevokeSession(context.Background(), "session"); err != nil {
		t.Fatal(err)
	}
	if err := store.ConfirmActive(context.Background(), "session", id, attach.Generation, "gateway-a", 30*time.Second); err == nil {
		t.Fatal("stale generation was confirmed after revocation")
	}
}

func TestSSHTerminalSessionConfirmActiveRejectsInvalidLease(t *testing.T) {
	store := NewSSHTerminalSessionRegistry()
	for _, lease := range []time.Duration{0, time.Second, 3 * time.Minute} {
		if err := store.ConfirmActive(context.Background(), "s", "a", 0, "gateway", lease); err == nil {
			t.Fatalf("accepted lease %s", lease)
		}
	}
}

func TestSSHTerminalSessionStoreHonorsCancelledContexts(t *testing.T) {
	store := NewSSHTerminalSessionRegistry()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	expires := time.Now().Add(time.Minute)
	if _, _, err := store.EnsureSessionCookie(ctx, "session", "user", expires); !errors.Is(err, context.Canceled) {
		t.Fatalf("EnsureSessionCookie error=%v", err)
	}
	if _, err := store.RegisterConnection(ctx, SSHTerminalAttach{SessionID: "session", UserID: "user", Endpoint: "proxy:1", Ticket: "ticket", ExpiresAt: expires}); !errors.Is(err, context.Canceled) {
		t.Fatalf("RegisterConnection error=%v", err)
	}
	if _, _, err := store.IssueAttachTicket(ctx, "cookie", "session", "user", "attach", time.Now()); !errors.Is(err, context.Canceled) {
		t.Fatalf("IssueAttachTicket error=%v", err)
	}
	if _, err := store.Consume(ctx, "cookie", "ticket", "session", time.Now()); !errors.Is(err, context.Canceled) {
		t.Fatalf("Consume error=%v", err)
	}
	if _, err := store.RevokeSession(ctx, "session"); !errors.Is(err, context.Canceled) {
		t.Fatalf("RevokeSession error=%v", err)
	}
	if err := store.Release(ctx, "session", "attach"); !errors.Is(err, context.Canceled) {
		t.Fatalf("Release error=%v", err)
	}
}

func TestSSHTerminalRelayRegistryRejectsBindFromRevokedGeneration(t *testing.T) {
	r := NewSSHTerminalRelayRegistry()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r.RevokeSession("session", 1)
	if r.BindActive("session", "stale", 0, cancel) {
		t.Fatal("relay from a pre-revocation generation was accepted")
	}
	if !r.BindActive("session", "fresh", 1, cancel) {
		t.Fatal("relay from the current generation was rejected")
	}
	r.RevokeSession("session", 1) // Duplicate notification must be idempotent.
	select {
	case <-ctx.Done():
		t.Fatal("duplicate notification cancelled a current-generation relay")
	default:
	}
}

func TestSSHTerminalSessionReleaseReturnsPaneCapacity(t *testing.T) {
	r := NewSSHTerminalSessionRegistry()
	now := time.Now()
	expires := now.Add(time.Minute)
	cookie, _, err := r.EnsureSessionCookie(context.Background(), "session", "user", expires)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for i := 0; i < 4; i++ {
		id, err := r.RegisterConnection(context.Background(), SSHTerminalAttach{SessionID: "session", UserID: "user", Endpoint: "proxy:1", Ticket: "proxy-ticket", ExpiresAt: expires})
		if err != nil {
			t.Fatal(err)
		}
		ticket, _, err := r.IssueAttachTicket(context.Background(), cookie, "session", "user", id, now)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := r.Consume(context.Background(), cookie, ticket, "session", now); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, id)
	}
	if err := r.Release(context.Background(), "session", ids[0]); err != nil {
		t.Fatal(err)
	}
	if _, err := r.RegisterConnection(context.Background(), SSHTerminalAttach{SessionID: "session", UserID: "user", Endpoint: "proxy:1", Ticket: "replacement", ExpiresAt: expires}); err != nil {
		t.Fatalf("slot was not released after relay close: %v", err)
	}
}

func TestSSHTerminalAttachTicketIsBoundToRegisteredChannel(t *testing.T) {
	r := NewSSHTerminalSessionRegistry()
	now := time.Now()
	expires := now.Add(time.Minute)
	cookie, _, err := r.EnsureSessionCookie(context.Background(), "session-sftp", "operator", expires)
	if err != nil {
		t.Fatal(err)
	}
	attachID, err := r.RegisterConnection(context.Background(), SSHTerminalAttach{SessionID: "session-sftp", UserID: "operator", Channel: SSHSFTPAttachChannel, Endpoint: "ssh-proxy:8085", Ticket: "broker-sftp-ticket", ExpiresAt: expires})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.IssueAttachTicket(context.Background(), cookie, "session-sftp", "operator", attachID, now); err == nil {
		t.Fatal("terminal channel issued a ticket for an SFTP connection")
	}
	ticket, _, err := r.IssueAttachTicketForChannel(context.Background(), cookie, "session-sftp", "operator", attachID, SSHSFTPAttachChannel, now)
	if err != nil {
		t.Fatal(err)
	}
	attach, err := r.Consume(context.Background(), cookie, ticket, "session-sftp", now)
	if err != nil {
		t.Fatal(err)
	}
	if attach.Channel != SSHSFTPAttachChannel || attach.Ticket != "broker-sftp-ticket" {
		t.Fatalf("consumed attach channel=%q ticket=%q", attach.Channel, attach.Ticket)
	}
	if _, err := r.RegisterConnection(context.Background(), SSHTerminalAttach{SessionID: "session-sftp", UserID: "operator", Channel: "unknown", Endpoint: "ssh-proxy:8085", Ticket: "ticket", ExpiresAt: expires}); err == nil {
		t.Fatal("unknown attach channel accepted")
	}
}
