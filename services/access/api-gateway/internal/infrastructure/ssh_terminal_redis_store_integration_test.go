package infrastructure

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

func redisStoreIntegrationPair(t *testing.T) (*SSHTerminalRedisStore, *SSHTerminalRedisStore, *redis.Client) {
	t.Helper()
	addr := os.Getenv("OPENBASTION_REDIS_TEST_ADDR")
	if addr == "" {
		t.Skip("OPENBASTION_REDIS_TEST_ADDR is not configured")
	}
	client1 := redis.NewClient(&redis.Options{Addr: addr, Username: os.Getenv("OPENBASTION_REDIS_TEST_USERNAME"), Password: os.Getenv("OPENBASTION_REDIS_TEST_PASSWORD"), ContextTimeoutEnabled: true})
	client2 := redis.NewClient(&redis.Options{Addr: addr, Username: os.Getenv("OPENBASTION_REDIS_TEST_USERNAME"), Password: os.Getenv("OPENBASTION_REDIS_TEST_PASSWORD"), ContextTimeoutEnabled: true})
	t.Cleanup(func() { _ = client1.Close(); _ = client2.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := client1.Ping(ctx).Err(); err != nil {
		t.Fatalf("Redis integration endpoint unavailable: %v", err)
	}
	suffix, err := opaqueSSHToken()
	if err != nil {
		t.Fatal(err)
	}
	cfg := SSHTerminalRedisConfig{Namespace: "openbastion:gateway:ssh-terminal:test:" + suffix, EncryptionKey: [32]byte{1, 2, 3, 4}}
	first, err := newSSHTerminalRedisStore(client1, cfg)
	if err != nil {
		t.Fatal(err)
	}
	second, err := newSSHTerminalRedisStore(client2, cfg)
	if err != nil {
		t.Fatal(err)
	}
	return first, second, client1
}

func registerRedisAttach(t *testing.T, store *SSHTerminalRedisStore, session, user string, expires time.Time) (string, string, string) {
	t.Helper()
	ctx := context.Background()
	cookie, _, err := store.EnsureSessionCookie(ctx, session, user, expires)
	if err != nil {
		t.Fatal(err)
	}
	attachID, err := store.RegisterConnection(ctx, SSHTerminalAttach{SessionID: session, UserID: user, Endpoint: "ssh-proxy.internal:8085", Ticket: "broker-ticket-sensitive", ExpiresAt: expires})
	if err != nil {
		t.Fatal(err)
	}
	ticket, _, err := store.IssueAttachTicket(ctx, cookie, session, user, attachID, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return cookie, attachID, ticket
}

func TestSSHTerminalRedisStoreCrossReplicaLifecycleAndRevocation(t *testing.T) {
	first, second, client := redisStoreIntegrationPair(t)
	ctx := context.Background()
	expires := time.Now().Add(2 * time.Minute)
	cookie, attachID, ticket := registerRedisAttach(t, first, "session-lifecycle", "operator", expires)
	cookie2, _, err := second.EnsureSessionCookie(ctx, "session-lifecycle", "operator", expires)
	if err != nil {
		t.Fatal(err)
	}
	if cookie2 != cookie {
		t.Fatal("independent Gateway stores did not return the same cookie")
	}
	sessionHash := first.sessionHash("session-lifecycle")
	sealed, err := client.HGet(ctx, first.sessionKey("attach", sessionHash, attachID), "sealed").Result()
	if err != nil {
		t.Fatal(err)
	}
	if sealed == "" || containsAny(sealed, "ssh-proxy.internal", "broker-ticket-sensitive") {
		t.Fatal("private proxy data was not sealed in Redis")
	}
	keys, err := client.Keys(ctx, first.key("*")).Result()
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range keys {
		if strings.Contains(key, cookie) || strings.Contains(key, ticket) {
			t.Fatal("raw browser cookie or attach ticket appeared in a Redis key")
		}
	}
	if decoded, decodeErr := first.open(sealed, "session-lifecycle", attachID); decodeErr != nil || decoded.Ticket != "broker-ticket-sensitive" {
		t.Fatalf("stored proxy payload could not be decrypted: %v", decodeErr)
	}
	attach, err := second.Consume(ctx, cookie, ticket, "session-lifecycle", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if attach.Endpoint != "ssh-proxy.internal:8085" || attach.Ticket != "broker-ticket-sensitive" || attach.AttachID != attachID {
		t.Fatalf("decrypted attach mismatch: %#v", attach)
	}
	pendingID, err := first.RegisterConnection(ctx, SSHTerminalAttach{SessionID: "session-lifecycle", UserID: "operator", Endpoint: "ssh-proxy.internal:8085", Ticket: "pending-broker-ticket", ExpiresAt: expires})
	if err != nil {
		t.Fatal(err)
	}
	pendingTicket, _, err := first.IssueAttachTicket(ctx, cookie, "session-lifecycle", "operator", pendingID, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := first.ConfirmActive(ctx, "session-lifecycle", attachID, attach.Generation, "gateway-b", 30*time.Second); err != nil {
		t.Fatal(err)
	}
	if err := second.ConfirmActive(ctx, "session-lifecycle", attachID, attach.Generation, "gateway-a", 30*time.Second); err == nil {
		t.Fatal("another replica stole the active lease")
	}
	if _, err := first.Consume(ctx, cookie, ticket, "session-lifecycle", time.Now()); err == nil {
		t.Fatal("one-shot ticket was consumed twice")
	}
	sub := client.Subscribe(ctx, first.key("revocations"))
	defer sub.Close()
	if _, err := sub.Receive(ctx); err != nil {
		t.Fatal(err)
	}
	revocations := sub.Channel()
	generation, err := first.RevokeSession(ctx, "session-lifecycle")
	if err != nil {
		t.Fatal(err)
	}
	if generation != 1 {
		t.Fatalf("generation=%d", generation)
	}
	select {
	case message := <-revocations:
		var event struct {
			Session    string `json:"session"`
			Generation uint64 `json:"generation"`
		}
		if err := json.Unmarshal([]byte(message.Payload), &event); err != nil {
			t.Fatal(err)
		}
		if event.Session != sessionHash || event.Generation != generation || strings.Contains(message.Payload, "session-lifecycle") {
			t.Fatalf("unexpected revocation event: %s", message.Payload)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Redis revocation notification was not published")
	}
	if err := second.ConfirmActive(ctx, "session-lifecycle", attachID, attach.Generation, "gateway-b", 30*time.Second); err == nil {
		t.Fatal("revoked reservation was confirmed")
	}
	if _, err := second.Consume(ctx, cookie, ticket, "session-lifecycle", time.Now()); err == nil {
		t.Fatal("revoked cookie/ticket remained usable")
	}
	if _, err := second.Consume(ctx, cookie, pendingTicket, "session-lifecycle", time.Now()); err == nil {
		t.Fatal("revocation did not remove a pending attach ticket")
	}
	if _, err := second.RegisterConnection(ctx, SSHTerminalAttach{SessionID: "session-lifecycle", UserID: "operator", Endpoint: "proxy:8085", Ticket: "stale", ExpiresAt: expires}); err == nil {
		t.Fatal("revoked session accepted a new pending connection")
	}
	if _, _, err := second.EnsureSessionCookie(ctx, "session-lifecycle", "operator", expires); err == nil {
		t.Fatal("revoked session was allowed to issue a replacement cookie")
	}
}

func TestSSHTerminalRedisStoreEnforcesFourSlotsAcrossReplicas(t *testing.T) {
	first, second, _ := redisStoreIntegrationPair(t)
	expires := time.Now().Add(2 * time.Minute)
	cookie, _, err := first.EnsureSessionCookie(context.Background(), "session-capacity", "operator", expires)
	if err != nil {
		t.Fatal(err)
	}
	ids := make([]string, 0, 4)
	for i := 0; i < 4; i++ {
		id, err := first.RegisterConnection(context.Background(), SSHTerminalAttach{SessionID: "session-capacity", UserID: "operator", Endpoint: "proxy:8085", Ticket: "ticket", ExpiresAt: expires})
		if err != nil {
			t.Fatalf("register %d: %v", i, err)
		}
		ids = append(ids, id)
	}
	if _, err := second.RegisterConnection(context.Background(), SSHTerminalAttach{SessionID: "session-capacity", UserID: "operator", Endpoint: "proxy:8085", Ticket: "fifth", ExpiresAt: expires}); err == nil {
		t.Fatal("fifth pending slot was accepted by second replica")
	}
	if err := second.Release(context.Background(), "session-capacity", ids[0]); err != nil {
		t.Fatal(err)
	}
	if _, err := second.RegisterConnection(context.Background(), SSHTerminalAttach{SessionID: "session-capacity", UserID: "operator", Endpoint: "proxy:8085", Ticket: "replacement", ExpiresAt: expires}); err != nil {
		t.Fatalf("slot was not released: %v", err)
	}
	if cookie == "" {
		t.Fatal("empty cookie")
	}
}

func TestSSHTerminalRedisStoreTicketConsumptionIsAtomicAcrossReplicas(t *testing.T) {
	first, second, _ := redisStoreIntegrationPair(t)
	expires := time.Now().Add(2 * time.Minute)
	cookie, id, ticket := registerRedisAttach(t, first, "session-race", "operator", expires)
	results := make(chan error, 32)
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			store := first
			if i%2 == 1 {
				store = second
			}
			_, err := store.Consume(context.Background(), cookie, ticket, "session-race", time.Now())
			results <- err
		}(i)
	}
	wg.Wait()
	close(results)
	success := 0
	for err := range results {
		if err == nil {
			success++
		}
	}
	if success != 1 {
		t.Fatalf("atomic consume successes=%d, want 1", success)
	}
	if err := first.Release(context.Background(), "session-race", id); err != nil {
		t.Fatal(err)
	}
}

func containsAny(value string, forbidden ...string) bool {
	for _, item := range forbidden {
		if item != "" && strings.Contains(value, item) {
			return true
		}
	}
	return false
}

func TestSSHTerminalRedisStoreExpiresUnconsumedPendingReservations(t *testing.T) {
	first, _, _ := redisStoreIntegrationPair(t)
	expires := time.Now().Add(180 * time.Millisecond)
	for i := 0; i < 4; i++ {
		if _, err := first.RegisterConnection(context.Background(), SSHTerminalAttach{SessionID: "session-pending-expiry", UserID: "operator", Endpoint: "proxy:8085", Ticket: "pending", ExpiresAt: expires}); err != nil {
			t.Fatalf("register pending %d: %v", i, err)
		}
	}
	time.Sleep(220 * time.Millisecond)
	if _, err := first.RegisterConnection(context.Background(), SSHTerminalAttach{SessionID: "session-pending-expiry", UserID: "operator", Endpoint: "proxy:8085", Ticket: "fresh", ExpiresAt: time.Now().Add(time.Minute)}); err != nil {
		t.Fatalf("expired pending reservations still occupied capacity: %v", err)
	}
}

func TestSSHTerminalRedisMonitorCancelsLocalRelayOnRemoteRevocation(t *testing.T) {
	store, _, client := redisStoreIntegrationPair(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	expires := time.Now().Add(time.Minute)
	cookie, attachID, ticket := registerRedisAttach(t, store, "session-monitor", "operator", expires)
	attach, err := store.Consume(ctx, cookie, ticket, "session-monitor", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	registry := NewSSHTerminalRelayRegistry()
	registry.ObserveSession("session-monitor")
	if err := store.ConfirmActive(ctx, "session-monitor", attachID, attach.Generation, "gateway-monitor", 30*time.Second); err != nil {
		t.Fatal(err)
	}
	cancelled := make(chan struct{})
	if !registry.BindActive("session-monitor", attachID, attach.Generation, func() { close(cancelled) }) {
		t.Fatal("could not bind local relay")
	}
	go RunSSHTerminalRedisMonitor(ctx, store, registry, "gateway-monitor")
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		subscribers, err := client.PubSubNumSub(ctx, store.key("revocations")).Result()
		if err == nil && subscribers[store.key("revocations")] > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := store.RevokeSession(ctx, "session-monitor"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-cancelled:
	case <-time.After(2 * time.Second):
		t.Fatal("remote revocation did not cancel local relay")
	}
}

func TestSSHTerminalRedisMonitorReconcilesGeneration(t *testing.T) {
	store, _, client := redisStoreIntegrationPair(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	expires := time.Now().Add(time.Minute)
	cookie, attachID, ticket := registerRedisAttach(t, store, "session-reconcile", "operator", expires)
	attach, err := store.Consume(ctx, cookie, ticket, "session-reconcile", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	registry := NewSSHTerminalRelayRegistry()
	registry.ObserveSession("session-reconcile")
	if err := store.ConfirmActive(ctx, "session-reconcile", attachID, attach.Generation, "gateway-reconcile", 30*time.Second); err != nil {
		t.Fatal(err)
	}
	cancelled := make(chan struct{})
	if !registry.BindActive("session-reconcile", attachID, attach.Generation, func() { close(cancelled) }) {
		t.Fatal("could not bind local relay")
	}
	go RunSSHTerminalRedisMonitor(ctx, store, registry, "gateway-reconcile")
	generationKey := store.sessionKey("session", store.sessionHash("session-reconcile"), "generation")
	if err := client.Incr(ctx, generationKey).Err(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-cancelled:
	case <-time.After(7 * time.Second):
		t.Fatal("periodic generation reconciliation did not cancel stale relay")
	}
}

func TestSSHTerminalRedisMonitorFailsClosedWhenRedisIsUnavailable(t *testing.T) {
	store, _, client := redisStoreIntegrationPair(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	expires := time.Now().Add(time.Minute)
	cookie, attachID, ticket := registerRedisAttach(t, store, "session-outage", "operator", expires)
	attach, err := store.Consume(ctx, cookie, ticket, "session-outage", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	registry := NewSSHTerminalRelayRegistry()
	registry.ObserveSession("session-outage")
	if err := store.ConfirmActive(ctx, "session-outage", attachID, attach.Generation, "gateway-outage", 30*time.Second); err != nil {
		t.Fatal(err)
	}
	cancelled := make(chan struct{})
	if !registry.BindActive("session-outage", attachID, attach.Generation, func() { close(cancelled) }) {
		t.Fatal("could not bind local relay")
	}
	go RunSSHTerminalRedisMonitor(ctx, store, registry, "gateway-outage")
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		subscribers, err := client.PubSubNumSub(ctx, store.key("revocations")).Result()
		if err == nil && subscribers[store.key("revocations")] > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-cancelled:
	case <-time.After(3 * time.Second):
		t.Fatal("Redis outage did not fail-close the local relay")
	}
}

func TestSSHTerminalRedisStoreReclaimsExpiredActiveLease(t *testing.T) {
	store, _, client := redisStoreIntegrationPair(t)
	expires := time.Now().Add(time.Minute)
	cookie, attachID, ticket := registerRedisAttach(t, store, "session-lease-expiry", "operator", expires)
	attach, err := store.Consume(context.Background(), cookie, ticket, "session-lease-expiry", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := store.ConfirmActive(context.Background(), "session-lease-expiry", attachID, attach.Generation, "gateway-crashed", 5*time.Second); err != nil {
		t.Fatal(err)
	}
	time.Sleep(5200 * time.Millisecond)
	if _, err := store.RegisterConnection(context.Background(), SSHTerminalAttach{SessionID: "session-lease-expiry", UserID: "operator", Endpoint: "proxy:8085", Ticket: "replacement", ExpiresAt: expires}); err != nil {
		t.Fatalf("expired active lease still occupied a slot: %v", err)
	}
	if _, err := client.HGet(context.Background(), store.sessionKey("attach", store.sessionHash("session-lease-expiry"), attachID), "state").Result(); err != redis.Nil {
		t.Fatalf("expired active reservation was not removed: %v", err)
	}
	if err := store.ConfirmActive(context.Background(), "session-lease-expiry", attachID, attach.Generation, "gateway-crashed", 5*time.Second); err == nil {
		t.Fatal("expired active reservation was renewed after its slot was reclaimed")
	}
}
