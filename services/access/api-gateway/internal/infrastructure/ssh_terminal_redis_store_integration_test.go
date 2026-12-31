package infrastructure

import (
	"context"
	"encoding/json"
	"errors"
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
	if err := first.Verify(ctx); err != nil {
		t.Fatalf("Redis preflight failed: %v", err)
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
	monitorDone := make(chan struct{})
	go func() { defer close(monitorDone); RunSSHTerminalRedisMonitor(ctx, store, registry, "gateway-monitor") }()
	defer func() { cancel(); <-monitorDone }()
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

// Seconds without a revocation are not an outage: no relay is cut, through a reconciliation as well, and
// the subscription still hears the next revocation at once.
func TestSSHTerminalRedisMonitorLeavesARelayAloneWhileNothingIsRevoked(t *testing.T) {
	store, _, _ := redisStoreIntegrationPair(t)
	ctx, cancel := context.WithCancel(context.Background())
	cookie, attachID, ticket := registerRedisAttach(t, store, "session-quiet", "operator", time.Now().Add(time.Minute))
	attach, err := store.Consume(ctx, cookie, ticket, "session-quiet", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	registry := NewSSHTerminalRelayRegistry()
	registry.ObserveSession("session-quiet")
	if err := store.ConfirmActive(ctx, "session-quiet", attachID, attach.Generation, "gateway-quiet", 30*time.Second); err != nil {
		t.Fatal(err)
	}
	cancelled, begun := make(chan struct{}), time.Now()
	if !registry.BindActive("session-quiet", attachID, attach.Generation, func() { close(cancelled) }) {
		t.Fatal("could not bind local relay")
	}
	monitorDone := make(chan struct{})
	go func() { defer close(monitorDone); RunSSHTerminalRedisMonitor(ctx, store, registry, "gateway-quiet") }()
	defer func() { cancel(); <-monitorDone }()
	select {
	case <-cancelled:
		t.Fatalf("the relay was cut after %v, and nobody revoked anything", time.Since(begun).Round(time.Millisecond))
	case <-time.After(SSHTerminalRedisDefaultReconcileInterval + 1500*time.Millisecond):
	}
	if _, err := store.RevokeSession(ctx, "session-quiet"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-cancelled:
	case <-time.After(time.Second): // sooner than the next reconciliation
		t.Fatal("the revocation was not heard")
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
	monitorDone := make(chan struct{})
	go func() {
		defer close(monitorDone)
		RunSSHTerminalRedisMonitor(ctx, store, registry, "gateway-reconcile")
	}()
	defer func() { cancel(); <-monitorDone }()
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
	monitorDone := make(chan struct{})
	go func() { defer close(monitorDone); RunSSHTerminalRedisMonitor(ctx, store, registry, "gateway-outage") }()
	defer func() { cancel(); <-monitorDone }()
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

func TestSSHTerminalRedisStoreSurvivesGatewayClientRestart(t *testing.T) {
	first, _, client := redisStoreIntegrationPair(t)
	ctx := context.Background()
	expires := time.Now().Add(time.Minute)
	cookie, attachID, ticket := registerRedisAttach(t, first, "session-restart", "operator", expires)
	attach, err := first.Consume(ctx, cookie, ticket, "session-restart", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := first.ConfirmActive(ctx, "session-restart", attachID, attach.Generation, "gateway-before-restart", 5*time.Second); err != nil {
		t.Fatal(err)
	}
	if err := client.Close(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(5200 * time.Millisecond)
	restartedClient := redis.NewClient(&redis.Options{Addr: os.Getenv("OPENBASTION_REDIS_TEST_ADDR"), Username: os.Getenv("OPENBASTION_REDIS_TEST_USERNAME"), Password: os.Getenv("OPENBASTION_REDIS_TEST_PASSWORD"), ContextTimeoutEnabled: true})
	defer restartedClient.Close()
	if err := restartedClient.Ping(ctx).Err(); err != nil {
		t.Fatal(err)
	}
	restarted, err := newSSHTerminalRedisStore(restartedClient, SSHTerminalRedisConfig{Namespace: first.namespace, EncryptionKey: first.encryptionKey, ActiveLease: first.activeLease, ReconcileInterval: first.reconcileInterval})
	if err != nil {
		t.Fatal(err)
	}
	if err := restarted.Verify(ctx); err != nil {
		t.Fatalf("restarted Gateway Redis preflight failed: %v", err)
	}
	reusedCookie, _, err := restarted.EnsureSessionCookie(ctx, "session-restart", "operator", expires)
	if err != nil {
		t.Fatal(err)
	}
	if reusedCookie != cookie {
		t.Fatal("browser cookie changed across a Gateway process restart")
	}
	if err := restarted.ConfirmActive(ctx, "session-restart", attachID, attach.Generation, "gateway-after-restart", 5*time.Second); err != nil {
		t.Fatalf("new Gateway could not take over the expired owner lease: %v", err)
	}
}

func TestSSHTerminalRedisStoreRevocationWinsConcurrentConsumeAndConfirm(t *testing.T) {
	first, second, _ := redisStoreIntegrationPair(t)
	expires := time.Now().Add(time.Minute)
	cookie, attachID, ticket := registerRedisAttach(t, first, "session-revoke-race", "operator", expires)
	start := make(chan struct{})
	var wg sync.WaitGroup
	var consumed SSHTerminalAttach
	var consumeErr, revokeErr error
	wg.Add(2)
	go func() {
		defer wg.Done()
		<-start
		consumed, consumeErr = second.Consume(context.Background(), cookie, ticket, "session-revoke-race", time.Now())
		if consumeErr == nil {
			_ = second.ConfirmActive(context.Background(), "session-revoke-race", attachID, consumed.Generation, "gateway-race", 5*time.Second)
		}
	}()
	go func() {
		defer wg.Done()
		<-start
		_, revokeErr = first.RevokeSession(context.Background(), "session-revoke-race")
	}()
	close(start)
	wg.Wait()
	if revokeErr != nil {
		t.Fatal(revokeErr)
	}
	if err := second.ConfirmActive(context.Background(), "session-revoke-race", attachID, 0, "gateway-race", 5*time.Second); err == nil {
		t.Fatal("a consumed reservation remained confirmable after concurrent revocation")
	}
	if _, err := first.Consume(context.Background(), cookie, ticket, "session-revoke-race", time.Now()); err == nil {
		t.Fatal("ticket remained consumable after concurrent revocation")
	}
	if _, _, err := first.IssueAttachTicket(context.Background(), cookie, "session-revoke-race", "operator", attachID, time.Now()); err == nil {
		t.Fatal("revoked cookie issued a new ticket")
	}
}

func TestSSHTerminalRedisStoreRevocationWinsConcurrentRegistrations(t *testing.T) {
	first, second, client := redisStoreIntegrationPair(t)
	expires := time.Now().Add(time.Minute)
	if _, _, err := first.EnsureSessionCookie(context.Background(), "session-register-race", "operator", expires); err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	var wg sync.WaitGroup
	results := make(chan error, 17)
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			store := first
			if i%2 == 1 {
				store = second
			}
			_, err := store.RegisterConnection(context.Background(), SSHTerminalAttach{SessionID: "session-register-race", UserID: "operator", Endpoint: "proxy:8085", Ticket: "ticket", ExpiresAt: expires})
			results <- err
		}(i)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		<-start
		_, err := second.RevokeSession(context.Background(), "session-register-race")
		results <- err
	}()
	close(start)
	wg.Wait()
	close(results)
	for err := range results {
		if err != nil && !errors.Is(err, ErrSSHTerminalSessionInvalid) {
			t.Fatalf("unexpected registration/revocation error: %v", err)
		}
	}
	if _, err := first.RegisterConnection(context.Background(), SSHTerminalAttach{SessionID: "session-register-race", UserID: "operator", Endpoint: "proxy:8085", Ticket: "after-revoke", ExpiresAt: expires}); err == nil {
		t.Fatal("registration succeeded after revocation")
	}
	slots, err := client.ZCard(context.Background(), first.sessionKey("session", first.sessionHash("session-register-race"), "slots")).Result()
	if err != nil {
		t.Fatal(err)
	}
	if slots != 0 {
		t.Fatalf("revocation left %d capacity slots", slots)
	}
}

func TestSSHTerminalRedisStoreRejectsIncompatibleScriptVersion(t *testing.T) {
	store, _, client := redisStoreIntegrationPair(t)
	if err := client.Set(context.Background(), store.key("metadata", "script-version"), "unsupported-script-version", 0).Err(); err != nil {
		t.Fatal(err)
	}
	if err := store.Verify(context.Background()); err == nil {
		t.Fatal("incompatible Redis script version was accepted")
	}
}

func TestSSHTerminalRedisPreflightRejectsMissingPublishPermission(t *testing.T) {
	addr := os.Getenv("OPENBASTION_REDIS_TEST_ADDR")
	if addr == "" {
		t.Skip("OPENBASTION_REDIS_TEST_ADDR is not configured")
	}
	admin := redis.NewClient(&redis.Options{Addr: addr, Username: os.Getenv("OPENBASTION_REDIS_TEST_USERNAME"), Password: os.Getenv("OPENBASTION_REDIS_TEST_PASSWORD"), ContextTimeoutEnabled: true})
	defer admin.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	suffix, err := opaqueSSHToken()
	if err != nil {
		t.Fatal(err)
	}
	namespace := "openbastion:gateway:ssh-terminal:acl:" + suffix
	username, password := "ob-gateway-test-"+suffix[:12], "test-acl-password-"+suffix[:12]
	if err := admin.Do(ctx, "ACL", "SETUSER", username, "reset", "on", ">"+password, "~"+namespace+":*", "&"+namespace+":revocations", "+@all", "-publish").Err(); err != nil {
		t.Fatalf("create restricted Redis ACL user: %v", err)
	}
	client := redis.NewClient(&redis.Options{Addr: addr, Username: username, Password: password, ContextTimeoutEnabled: true})
	defer client.Close()
	store, err := newSSHTerminalRedisStore(client, SSHTerminalRedisConfig{Namespace: namespace, EncryptionKey: [32]byte{9, 8, 7, 6}})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Verify(ctx); err == nil {
		t.Fatal("Redis preflight accepted an ACL user without PUBLISH permission")
	}
}

func TestSSHTerminalRedisStoreMutualTLSLifecycle(t *testing.T) {
	if os.Getenv("SSH_TERMINAL_REDIS_ADDR") == "" {
		t.Skip("SSH_TERMINAL_REDIS_ADDR is not configured")
	}
	cfg, err := LoadSSHTerminalRedisConfig(os.Getenv)
	if err != nil {
		t.Fatalf("load mTLS Redis configuration: %v", err)
	}
	sessionSuffix, err := opaqueSSHToken()
	if err != nil {
		t.Fatal(err)
	}
	sessionID := "session-mtls-lifecycle-" + sessionSuffix[:12]
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	missingIdentityTLS := cfg.TLS.Clone()
	missingIdentityTLS.GetClientCertificate = nil
	missingIdentityTLS.Certificates = nil
	missingIdentityClient := redis.NewClient(&redis.Options{Addr: cfg.Address, Username: cfg.Username, Password: cfg.Password, TLSConfig: missingIdentityTLS, DialTimeout: 3 * time.Second, ContextTimeoutEnabled: true})
	if err := missingIdentityClient.Ping(ctx).Err(); err == nil {
		_ = missingIdentityClient.Close()
		t.Fatal("Redis TLS endpoint did not require a client identity")
	}
	_ = missingIdentityClient.Close()
	wrongNameTLS := cfg.TLS.Clone()
	wrongNameTLS.ServerName = "wrong.redis.test"
	wrongNameClient := redis.NewClient(&redis.Options{Addr: cfg.Address, Username: cfg.Username, Password: cfg.Password, TLSConfig: wrongNameTLS, DialTimeout: 3 * time.Second, ContextTimeoutEnabled: true})
	if err := wrongNameClient.Ping(ctx).Err(); err == nil {
		_ = wrongNameClient.Close()
		t.Fatal("Redis TLS endpoint accepted a mismatched server name")
	}
	_ = wrongNameClient.Close()
	client, err := NewSSHTerminalRedisClient(ctx, cfg)
	if err != nil {
		t.Fatalf("verified mTLS Redis connection: %v", err)
	}
	defer client.Close()
	store, err := NewSSHTerminalRedisStore(client, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Verify(ctx); err != nil {
		t.Fatalf("mTLS Redis script/ACL/PubSub preflight: %v", err)
	}
	expires := time.Now().Add(time.Minute)
	cookie, _, err := store.EnsureSessionCookie(ctx, sessionID, "operator", expires)
	if err != nil {
		t.Fatal(err)
	}
	attachID, err := store.RegisterConnection(ctx, SSHTerminalAttach{SessionID: sessionID, UserID: "operator", Endpoint: "ssh-proxy.internal:8085", Ticket: "broker-ticket-mtls", ExpiresAt: expires})
	if err != nil {
		t.Fatal(err)
	}
	ticket, _, err := store.IssueAttachTicket(ctx, cookie, sessionID, "operator", attachID, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	attach, err := store.Consume(ctx, cookie, ticket, sessionID, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := store.ConfirmActive(ctx, sessionID, attachID, attach.Generation, "gateway-mtls-test", 30*time.Second); err != nil {
		t.Fatal(err)
	}
	if _, err := store.RevokeSession(ctx, sessionID); err != nil {
		t.Fatal(err)
	}
	if err := store.ConfirmActive(ctx, sessionID, attachID, attach.Generation, "gateway-mtls-test", 30*time.Second); err == nil {
		t.Fatal("active lease remained valid after revocation")
	}
}

func TestSSHTerminalRedisRevocationRacesLocalBind(t *testing.T) {
	first, second, _ := redisStoreIntegrationPair(t)
	expires := time.Now().Add(time.Minute)
	cookie, attachID, ticket := registerRedisAttach(t, first, "session-bind-revoke-race", "operator", expires)
	attach, err := second.Consume(context.Background(), cookie, ticket, "session-bind-revoke-race", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	registry := NewSSHTerminalRelayRegistry()
	registry.ObserveSession("session-bind-revoke-race")
	if err := first.ConfirmActive(context.Background(), "session-bind-revoke-race", attachID, attach.Generation, "gateway-bind-race", 30*time.Second); err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	cancelled := make(chan struct{})
	var wg sync.WaitGroup
	var bound bool
	wg.Add(2)
	go func() {
		defer wg.Done()
		<-start
		bound = registry.BindActive("session-bind-revoke-race", attachID, attach.Generation, func() { close(cancelled) })
	}()
	go func() {
		defer wg.Done()
		<-start
		generation, err := second.RevokeSession(context.Background(), "session-bind-revoke-race")
		if err != nil {
			t.Errorf("revoke: %v", err)
			return
		}
		registry.RevokeSessionHash(first.sessionHash("session-bind-revoke-race"), generation)
	}()
	close(start)
	wg.Wait()
	if bound {
		select {
		case <-cancelled:
		default:
			t.Fatal("revocation raced after local bind but did not cancel the relay")
		}
	}
	if active := registry.ActiveRelays(); len(active) != 0 {
		t.Fatalf("revocation race left %d local relays active", len(active))
	}
	if err := first.ConfirmActive(context.Background(), "session-bind-revoke-race", attachID, attach.Generation, "gateway-bind-race", 30*time.Second); err == nil {
		t.Fatal("revoked reservation remained confirmable")
	}
}

func TestSSHTerminalRedisStoreEnforcesFourSlotsUnderConcurrentLoad(t *testing.T) {
	first, second, client := redisStoreIntegrationPair(t)
	expires := time.Now().Add(time.Minute)
	if _, _, err := first.EnsureSessionCookie(context.Background(), "session-slot-load", "operator", expires); err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	results := make(chan error, 64)
	var wg sync.WaitGroup
	for i := 0; i < 64; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			store := first
			if i%2 == 1 {
				store = second
			}
			_, err := store.RegisterConnection(context.Background(), SSHTerminalAttach{SessionID: "session-slot-load", UserID: "operator", Endpoint: "proxy:8085", Ticket: "ticket", ExpiresAt: expires})
			results <- err
		}(i)
	}
	close(start)
	wg.Wait()
	close(results)
	successes := 0
	for err := range results {
		if err == nil {
			successes++
		}
	}
	if successes != 4 {
		t.Fatalf("concurrent registration successes=%d, want exactly four", successes)
	}
	slots, err := client.ZCard(context.Background(), first.sessionKey("session", first.sessionHash("session-slot-load"), "slots")).Result()
	if err != nil {
		t.Fatal(err)
	}
	if slots != 4 {
		t.Fatalf("shared Redis slot count=%d, want 4", slots)
	}
}

func TestSSHTerminalRedisRevocationCancelsPendingRelaySetup(t *testing.T) {
	first, second, _ := redisStoreIntegrationPair(t)
	expires := time.Now().Add(time.Minute)
	cookie, attachID, ticket := registerRedisAttach(t, first, "session-relay-setup", "operator", expires)
	attach, err := second.Consume(context.Background(), cookie, ticket, "session-relay-setup", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	registry := NewSSHTerminalRelayRegistry()
	registry.ObserveSession("session-relay-setup")
	if err := first.ConfirmActive(context.Background(), "session-relay-setup", attachID, attach.Generation, "gateway-setup", 30*time.Second); err != nil {
		t.Fatal(err)
	}
	setupCtx, cancelSetup := context.WithCancel(context.Background())
	defer cancelSetup()
	if !registry.BindActive("session-relay-setup", attachID, attach.Generation, cancelSetup) {
		t.Fatal("could not bind pending relay setup cancellation")
	}
	setupStarted := make(chan struct{})
	setupCancelled := make(chan struct{})
	go func() { close(setupStarted); <-setupCtx.Done(); close(setupCancelled) }()
	<-setupStarted
	generation, err := second.RevokeSession(context.Background(), "session-relay-setup")
	if err != nil {
		t.Fatal(err)
	}
	registry.RevokeSessionHash(first.sessionHash("session-relay-setup"), generation)
	select {
	case <-setupCancelled:
	case <-time.After(2 * time.Second):
		t.Fatal("revocation did not cancel pending relay setup")
	}
	if err := first.ConfirmActive(context.Background(), "session-relay-setup", attachID, attach.Generation, "gateway-setup", 30*time.Second); err == nil {
		t.Fatal("revoked relay reservation remained valid")
	}
}

func TestSSHTerminalRedisMonitorReconcilesAfterPubSubReconnect(t *testing.T) {
	first, second, _ := redisStoreIntegrationPair(t)
	ctx, cancel := context.WithCancel(context.Background())
	expires := time.Now().Add(time.Minute)
	cookie, attachID, ticket := registerRedisAttach(t, first, "session-pubsub-before", "operator", expires)
	attach, err := first.Consume(ctx, cookie, ticket, "session-pubsub-before", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	registry := NewSSHTerminalRelayRegistry()
	registry.ObserveSession("session-pubsub-before")
	if err := first.ConfirmActive(ctx, "session-pubsub-before", attachID, attach.Generation, "gateway-reconnect", 30*time.Second); err != nil {
		t.Fatal(err)
	}
	beforeCancelled := make(chan struct{})
	if !registry.BindActive("session-pubsub-before", attachID, attach.Generation, func() { close(beforeCancelled) }) {
		t.Fatal("could not bind pre-reconnect relay")
	}
	monitorDone := make(chan struct{})
	go func() {
		defer close(monitorDone)
		RunSSHTerminalRedisMonitor(ctx, first, registry, "gateway-reconnect")
	}()
	defer func() { cancel(); <-monitorDone }()
	channel := first.key("revocations")
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		subs, err := second.client.PubSubNumSub(ctx, channel).Result()
		if err == nil && subs[channel] > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	killed, err := second.client.Do(ctx, "CLIENT", "KILL", "TYPE", "PUBSUB", "SKIPME", "yes").Int64()
	if err != nil {
		t.Fatal(err)
	}
	if killed < 1 {
		t.Fatal("test did not interrupt the Redis Pub/Sub connection")
	}
	select {
	case <-beforeCancelled:
	case <-time.After(2 * time.Second):
		t.Fatal("Gateway did not fail-close its relay when Pub/Sub disconnected")
	}
	deadline = time.Now().Add(3 * time.Second)
	reconnected := false
	for time.Now().Before(deadline) {
		subs, err := second.client.PubSubNumSub(ctx, channel).Result()
		if err == nil && subs[channel] > 0 {
			reconnected = true
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !reconnected {
		t.Fatal("Redis Pub/Sub subscriber did not reconnect")
	}
	newCookie, newAttachID, newTicket := registerRedisAttach(t, first, "session-pubsub-after", "operator", expires)
	newAttach, err := second.Consume(ctx, newCookie, newTicket, "session-pubsub-after", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	registry.ObserveSession("session-pubsub-after")
	if err := first.ConfirmActive(ctx, "session-pubsub-after", newAttachID, newAttach.Generation, "gateway-reconnect", 30*time.Second); err != nil {
		t.Fatal(err)
	}
	afterCancelled := make(chan struct{})
	if !registry.BindActive("session-pubsub-after", newAttachID, newAttach.Generation, func() { close(afterCancelled) }) {
		t.Fatal("could not bind post-reconnect relay")
	}
	if _, err := second.RevokeSession(ctx, "session-pubsub-after"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-afterCancelled:
	case <-time.After(2 * time.Second):
		t.Fatal("reconnected Pub/Sub did not deliver the next revocation")
	}
}

func TestSSHTerminalRedisStoreBindsTicketToChannelAcrossReplicas(t *testing.T) {
	first, second, _ := redisStoreIntegrationPair(t)
	ctx := context.Background()
	for _, channel := range []string{SSHSFTPAttachChannel, KubernetesAttachChannel} {
		session := "session-channel-" + channel
		expires := time.Now().Add(time.Minute)
		cookie, _, err := first.EnsureSessionCookie(ctx, session, "operator", expires)
		if err != nil {
			t.Fatal(err)
		}
		attachID, err := first.RegisterConnection(ctx, SSHTerminalAttach{SessionID: session, UserID: "operator", Channel: channel, Endpoint: "proxy.internal:8085", Ticket: "broker-ticket", ExpiresAt: expires})
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := second.IssueAttachTicket(ctx, cookie, session, "operator", attachID, time.Now()); err == nil {
			t.Fatal("terminal ticket method accepted an attachment of " + channel)
		}
		ticket, _, err := second.IssueAttachTicketForChannel(ctx, cookie, session, "operator", attachID, channel, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		attach, err := first.Consume(ctx, cookie, ticket, session, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		if attach.Channel != channel || attach.Ticket != "broker-ticket" {
			t.Fatalf("cross-replica attachment channel=%q ticket=%q", attach.Channel, attach.Ticket)
		}
	}
}
