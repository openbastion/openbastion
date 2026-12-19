package infrastructure

import (
	"context"
	"crypto/tls"
	"encoding/base64"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
)

func shadowRedisPair(t *testing.T) (*ShadowAttachRedisStore, *ShadowAttachRedisStore, *redis.Client) {
	t.Helper()
	addr := os.Getenv("OPENBASTION_REDIS_TEST_ADDR")
	if addr == "" {
		t.Skip("OPENBASTION_REDIS_TEST_ADDR is not configured")
	}
	username, password := os.Getenv("OPENBASTION_REDIS_TEST_USERNAME"), os.Getenv("OPENBASTION_REDIS_TEST_PASSWORD")
	c1 := redis.NewClient(&redis.Options{Addr: addr, Username: username, Password: password, ContextTimeoutEnabled: true})
	c2 := redis.NewClient(&redis.Options{Addr: addr, Username: username, Password: password, ContextTimeoutEnabled: true})
	t.Cleanup(func() { _ = c1.Close(); _ = c2.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := c1.Ping(ctx).Err(); err != nil {
		t.Fatalf("Redis unavailable: %v", err)
	}
	suffix, err := opaqueSSHToken()
	if err != nil {
		t.Fatal(err)
	}
	cfg := SSHTerminalRedisConfig{Namespace: "openbastion:gateway:shadow:test:" + suffix, EncryptionKey: [32]byte{8, 7, 6, 5}}
	a, err := newShadowAttachRedisStore(c1, cfg)
	if err != nil {
		t.Fatal(err)
	}
	b, err := newShadowAttachRedisStore(c2, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.Verify(ctx); err != nil {
		t.Fatal(err)
	}
	return a, b, c1
}

func TestShadowAttachRedisStoreCrossReplicaOneShotAndRevocation(t *testing.T) {
	a, b, client := shadowRedisPair(t)
	ctx := context.Background()
	expires := time.Now().Add(time.Minute)
	cookie, ticket, err := a.RegisterContext(ctx, ShadowAttach{SessionID: "session-ha", UserID: "observer", RequestID: "shadow-1", Endpoint: "proxy.internal:8090", ProxyTicket: "private-proxy-capability", ExpiresAt: expires})
	if err != nil {
		t.Fatal(err)
	}
	key := a.sessionKey("session-ha")
	values, err := client.HGetAll(ctx, key).Result()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(values["sealed"], "private-proxy-capability") || values["cookie_hash"] == cookie || values["ticket_hash"] == ticket {
		t.Fatal("Redis persisted a raw browser or Proxy capability")
	}
	attach, err := b.ConsumeContext(ctx, cookie, ticket, "session-ha", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if attach.ProxyTicket != "private-proxy-capability" || attach.Endpoint != "proxy.internal:8090" || attach.RequestID != "shadow-1" {
		t.Fatalf("decrypted attach mismatch: %+v", attach)
	}
	if _, err := a.ConsumeContext(ctx, cookie, ticket, "session-ha", time.Now()); err == nil {
		t.Fatal("one-shot ticket was reusable across replicas")
	}
	cookie2, ticket2, err := a.RegisterContext(ctx, ShadowAttach{SessionID: "session-ha", UserID: "observer", RequestID: "shadow-2", Endpoint: "proxy.internal:8090", ProxyTicket: "second-capability", ExpiresAt: expires})
	if err == nil {
		t.Fatal("active observation did not block a second registration")
	}
	_ = cookie2
	_ = ticket2
	if err := b.ReleaseSessionContext(ctx, "session-ha", "shadow-1"); err != nil {
		t.Fatal(err)
	}
	cookie2, ticket2, err = a.RegisterContext(ctx, ShadowAttach{SessionID: "session-ha", UserID: "observer", RequestID: "shadow-2", Endpoint: "proxy.internal:8090", ProxyTicket: "second-capability", ExpiresAt: expires})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := b.ConsumeContext(ctx, cookie2, ticket2, "another-session", time.Now()); err == nil {
		t.Fatal("cross-session cookie accepted")
	}
	if _, err := b.ConsumeContext(ctx, cookie2, ticket2, "session-ha", expires); err == nil {
		t.Fatal("expired ticket accepted")
	}
}

func TestShadowAttachRedisStoreConcurrentConsumptionIsAtomic(t *testing.T) {
	a, b, _ := shadowRedisPair(t)
	ctx := context.Background()
	cookie, ticket, err := a.RegisterContext(ctx, ShadowAttach{SessionID: "session-race", UserID: "observer", RequestID: "shadow-race", Endpoint: "proxy.internal:8090", ProxyTicket: "capability", ExpiresAt: time.Now().Add(time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	success := 0
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			store := a
			if i%2 == 1 {
				store = b
			}
			if _, err := store.ConsumeContext(ctx, cookie, ticket, "session-race", time.Now()); err == nil {
				mu.Lock()
				success++
				mu.Unlock()
			}
		}(i)
	}
	wg.Wait()
	if success != 1 {
		t.Fatalf("successful cross-replica consumes=%d, want 1", success)
	}
}

func TestShadowAttachRedisStoreRateLimitIsSharedAcrossReplicas(t *testing.T) {
	a, b, _ := shadowRedisPair(t)
	ctx := context.Background()
	now := time.Now()
	for i := 0; i < 10; i++ {
		store := a
		if i%2 == 1 {
			store = b
		}
		ok, err := store.AllowUpgradeContext(ctx, "observer-ha", now)
		if err != nil || !ok {
			t.Fatalf("upgrade %d allowed=%v err=%v", i, ok, err)
		}
	}
	ok, err := b.AllowUpgradeContext(ctx, "observer-ha", now)
	if err != nil {
		t.Fatal(err)
	}
	if ok {
		t.Fatal("11th upgrade passed shared rate limit")
	}
}

func TestShadowAttachRedisStoreUnavailableFailsClosedAcrossReplicas(t *testing.T) {
	a, b, client := shadowRedisPair(t)
	if err := client.Close(); err != nil {
		t.Fatalf("close replica A Redis connection: %v", err)
	}
	if err := b.client.Close(); err != nil {
		t.Fatalf("close replica B Redis connection: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	expires := time.Now().Add(time.Minute)
	if _, _, err := a.RegisterContext(ctx, ShadowAttach{SessionID: "session-redis-partition", UserID: "observer", RequestID: "shadow-redis-partition", Endpoint: "proxy.internal:8090", ProxyTicket: "private-capability", ExpiresAt: expires}); err == nil {
		t.Fatal("Gateway replica A registered an attachment while Redis was unavailable")
	}
	if _, err := b.ConsumeContext(ctx, "cookie", "ticket", "session-redis-partition", time.Now()); err == nil {
		t.Fatal("Gateway replica B consumed an attachment while Redis was unavailable")
	}
	if err := b.ReleaseSessionContext(ctx, "session-redis-partition", "shadow-redis-partition"); err == nil {
		t.Fatal("Gateway replica B acknowledged release while Redis was unavailable")
	}
	if allowed, err := a.AllowUpgradeContext(ctx, "observer", time.Now()); err == nil || allowed {
		t.Fatalf("Gateway replica A bypassed the shared rate limit during Redis outage: allowed=%v err=%v", allowed, err)
	}
}

func TestShadowAttachRedisStoreMutualTLSLifecycle(t *testing.T) {
	if os.Getenv("SHADOW_ATTACH_REDIS_ADDR") == "" {
		t.Skip("SHADOW_ATTACH_REDIS_ADDR is not configured")
	}
	cfg, err := LoadShadowAttachRedisConfig(os.Getenv)
	if err != nil {
		t.Fatalf("load Shadow mTLS Redis config: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	client, err := NewShadowAttachRedisClient(ctx, cfg)
	if err != nil {
		t.Fatalf("verified Shadow mTLS Redis client: %v", err)
	}
	defer client.Close()
	store, err := NewShadowAttachRedisStore(client, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Verify(ctx); err != nil {
		t.Fatalf("Shadow mTLS Redis Lua/ACL preflight: %v", err)
	}
	expires := time.Now().Add(time.Minute)
	cookie, ticket, err := store.RegisterContext(ctx, ShadowAttach{SessionID: "session-shadow-mtls", UserID: "observer", RequestID: "shadow-mtls", Endpoint: "proxy.internal:8090", ProxyTicket: "private-shadow-capability", ExpiresAt: expires})
	if err != nil {
		t.Fatal(err)
	}
	attach, err := store.ConsumeContext(ctx, cookie, ticket, "session-shadow-mtls", time.Now())
	if err != nil || attach.ProxyTicket != "private-shadow-capability" {
		t.Fatalf("mTLS Shadow attach lifecycle failed: %+v %v", attach, err)
	}
}

func TestLoadShadowAttachRedisConfigUsesIndependentNamespaceAndCredentials(t *testing.T) {
	ca, cert, key := redisTLSFixture(t)
	base := validRedisLookup(ca, cert, key)
	values := map[string]string{"SHADOW_ATTACH_REDIS_ADDR": "shadow-redis.internal:6380", "SHADOW_ATTACH_REDIS_USERNAME": "shadow-gateway", "SHADOW_ATTACH_REDIS_PASSWORD": "shadow-secret", "SHADOW_ATTACH_REDIS_NAMESPACE": "openbastion:gateway:shadow-attach:v1", "SHADOW_ATTACH_REDIS_TLS_SERVER_NAME": "shadow-redis.internal", "SHADOW_ATTACH_REDIS_TLS_CA_FILE": ca, "SHADOW_ATTACH_REDIS_TLS_CERT_FILE": cert, "SHADOW_ATTACH_REDIS_TLS_KEY_FILE": key, "SHADOW_ATTACH_REDIS_ENCRYPTION_KEY": base64.StdEncoding.EncodeToString([]byte(strings.Repeat("s", 32)))}
	lookup := func(k string) string {
		if v, ok := values[k]; ok {
			return v
		}
		return base(k)
	}
	cfg, err := LoadShadowAttachRedisConfig(lookup)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Address != "shadow-redis.internal:6380" || cfg.Username != "shadow-gateway" || cfg.Namespace != "openbastion:gateway:shadow-attach:v1" || cfg.TLS.MinVersion != tls.VersionTLS13 {
		t.Fatalf("unexpected Shadow Redis config: %+v", cfg)
	}
	values["SHADOW_ATTACH_REDIS_NAMESPACE"] = "openbastion:gateway:ssh-terminal:v1"
	if _, err := LoadShadowAttachRedisConfig(lookup); err == nil {
		t.Fatal("Shadow store accepted the SSH terminal namespace")
	}
	values["SHADOW_ATTACH_REDIS_NAMESPACE"] = "openbastion:gateway:shadow-attach:v1"
	values["SHADOW_ATTACH_REDIS_USERNAME"] = "gateway-user"
	if _, err := LoadShadowAttachRedisConfig(lookup); err == nil {
		t.Fatal("Shadow store accepted the SSH terminal ACL identity")
	}
	values["SHADOW_ATTACH_REDIS_USERNAME"] = "shadow-gateway"
	values["SHADOW_ATTACH_REDIS_ENCRYPTION_KEY"] = base("SSH_TERMINAL_REDIS_ENCRYPTION_KEY")
	if _, err := LoadShadowAttachRedisConfig(lookup); err == nil {
		t.Fatal("Shadow store accepted the SSH terminal encryption key")
	}
}
