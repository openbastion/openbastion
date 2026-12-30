package infrastructure

import (
	"context"
	"os"
	"testing"

	"github.com/redis/go-redis/v9"
)

// AttachRedisForTest gives n stores of one registry, each on its own connections as n Gateways have,
// on the plain Redis of OPENBASTION_REDIS_TEST_ADDR, and a client to look at what they write.
func AttachRedisForTest(t *testing.T, places, n int) ([]*ScreenAttachRedisStore, *redis.Client) {
	t.Helper()
	addr := os.Getenv("OPENBASTION_REDIS_TEST_ADDR")
	if addr == "" {
		t.Skip("OPENBASTION_REDIS_TEST_ADDR is not configured")
	}
	suffix, err := opaqueScreenToken()
	if err != nil {
		t.Fatal(err)
	}
	cfg := SSHTerminalRedisConfig{Namespace: "openbastion:gateway:screen-attach:test:" + suffix, EncryptionKey: [32]byte{4, 3, 2, 1}}
	client := func() *redis.Client {
		c := redis.NewClient(&redis.Options{Addr: addr, MaxRetries: -1, ContextTimeoutEnabled: true})
		t.Cleanup(func() { _ = c.Close() })
		return c
	}
	var stores []*ScreenAttachRedisStore
	for range n {
		s, err := newScreenAttachRedisStore(client(), cfg, "screen", places)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Verify(context.Background()); err != nil {
			t.Fatal(err)
		}
		stores = append(stores, s)
	}
	return stores, client()
}

func (s *ScreenAttachRedisStore) KeyForTest(sessionID string) string {
	return s.namespace + ":{" + shadowRedisDigest(sessionID) + "}"
}

// RedisConfigForTest is a complete SCREEN_ATTACH_REDIS_* configuration, with real certificate files.
func RedisConfigForTest(t *testing.T) map[string]string {
	ca, cert, key := redisTLSFixture(t)
	valid, env := validRedisLookup(ca, cert, key), map[string]string{}
	for _, name := range []string{"ADDR", "USERNAME", "PASSWORD", "NAMESPACE", "TLS_SERVER_NAME", "TLS_CA_FILE", "TLS_CERT_FILE", "TLS_KEY_FILE", "ENCRYPTION_KEY"} {
		env["SCREEN_ATTACH_REDIS_"+name] = valid("SSH_TERMINAL_REDIS_" + name)
	}
	return env
}
