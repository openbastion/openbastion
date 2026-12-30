package infrastructure_test

import (
	"encoding/base64"
	"errors"
	"maps"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/api-gateway/internal/infrastructure"
)

func redisAttachStores(t *testing.T, places, n int) []infrastructure.ScreenAttachStore {
	t.Helper()
	stores, _ := infrastructure.AttachRedisForTest(t, places, n)
	var out []infrastructure.ScreenAttachStore
	for _, s := range stores {
		out = append(out, s)
	}
	return out
}

// The three steps of one opening may each reach another Gateway (ADR-0241 §16).
func TestScreenAttachRedisOpensAcrossGateways(t *testing.T) {
	g, now := redisAttachStores(t, 1, 3), time.Now()
	later := now.Add(time.Minute)
	id, err := g[0].Register(t.Context(), screenConnection("s", "u", "proxy-ticket", later))
	if err != nil {
		t.Fatal(err)
	}
	cookie := screenCookie(t, g[0], "s", "u", later)
	if again := screenCookie(t, g[1], "s", "u", later); again != cookie {
		t.Fatal("another Gateway gave the session another cookie")
	}
	ticket, _, err := g[1].IssueAttachTicket(t.Context(), cookie, "s", "u", id, now)
	if err != nil {
		t.Fatal(err)
	}
	// Spent once, wherever it is presented, and all at the same time.
	var spent atomic.Int32
	var wg sync.WaitGroup
	for i := range 30 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if a, err := g[i%3].Consume(t.Context(), cookie, ticket, "s", now); err == nil {
				spent.Add(1)
				if a.Ticket != "proxy-ticket" || a.Endpoint != "proxy:8090" || a.AttachID != id || a.UserID != "u" {
					t.Errorf("the connection came back changed: %#v", a)
				}
			}
		}()
	}
	wg.Wait()
	if spent.Load() != 1 {
		t.Fatalf("spent %d times", spent.Load())
	}
	if _, err := g[0].Register(t.Context(), screenConnection("s", "u", "t2", later)); !errors.Is(err, infrastructure.ErrScreenAttachInvalid) {
		t.Fatalf("a second screen on another Gateway: %v", err)
	}
	if err := g[1].Release(t.Context(), "s", id); err != nil {
		t.Fatal(err)
	}
	if _, err := g[0].Register(t.Context(), screenConnection("s", "u", "t3", later)); err != nil {
		t.Fatalf("after the end of the first: %v", err)
	}
	// Ended by the Broker at one Gateway, it is ended at all.
	if err := g[2].RevokeSession(t.Context(), "s"); err != nil {
		t.Fatal(err)
	}
	if holds(t, g[0], cookie, "s", now) {
		t.Fatal("the cookie outlived its session on another Gateway")
	}
}

// Whoever reads Redis learns no cookie, ticket, proxy address, session or user.
func TestScreenAttachRedisHoldsNothingUsable(t *testing.T) {
	stores, client := infrastructure.AttachRedisForTest(t, 1, 1)
	r, now := stores[0], time.Now()
	later := now.Add(time.Minute)
	cookie := screenCookie(t, r, "session-secret", "user-secret", later)
	ticket := screenTicket(t, r, cookie, screenConnection("session-secret", "user-secret", "proxy-ticket", later), now)
	keys, err := client.Keys(t.Context(), strings.SplitN(r.KeyForTest("x"), ":{", 2)[0]+"*").Result()
	if err != nil {
		t.Fatal(err)
	}
	var all strings.Builder
	for _, key := range keys {
		all.WriteString(key)
		if client.Type(t.Context(), key).Val() == "hash" {
			for field, value := range client.HGetAll(t.Context(), key).Val() {
				all.WriteString(" " + field + "=" + value)
			}
		}
	}
	if !strings.Contains(all.String(), "t:") {
		t.Fatalf("nothing was read: %s", all.String())
	}
	for _, secret := range []string{cookie, ticket, "proxy-ticket", "proxy:8090", "session-secret", "user-secret"} {
		if strings.Contains(all.String(), secret) || strings.Contains(all.String(), base64.RawStdEncoding.EncodeToString([]byte(secret))) {
			t.Errorf("Redis holds %q", secret)
		}
	}
	if ttl := client.PTTL(t.Context(), r.KeyForTest("session-secret")).Val(); ttl <= 0 || ttl > time.Minute {
		t.Errorf("the session's entry lives %s, want until its last expiry", ttl)
	}
}

// Whoever writes to Redis cannot make a Gateway open a connection it did not register: what is
// sealed for one session does not open for another.
func TestScreenAttachRedisRefusesWhatWasMovedOrAltered(t *testing.T) {
	stores, client := infrastructure.AttachRedisForTest(t, 1, 1)
	r, now := stores[0], time.Now()
	later := now.Add(time.Minute)
	cookie := screenCookie(t, r, "victim", "u", later)
	ticket := screenTicket(t, r, cookie, screenConnection("victim", "u", "proxy-ticket", later), now)
	from, to := r.KeyForTest("victim"), r.KeyForTest("mine")
	entries := client.HGetAll(t.Context(), from).Val()
	moved := maps.Clone(entries)
	if err := client.HSet(t.Context(), to, moved).Err(); err != nil {
		t.Fatal(err)
	}
	if a, err := r.Consume(t.Context(), cookie, ticket, "mine", now); !errors.Is(err, infrastructure.ErrScreenAttachInvalid) {
		t.Fatalf("a connection moved to another session opened: %#v %v", a, err)
	}
	if _, _, err := r.EnsureSessionCookie(t.Context(), "mine", "u", later); err == nil {
		t.Fatal("a cookie moved to another session was given")
	}
	for field, value := range entries {
		if strings.HasPrefix(field, "t:") {
			altered := []byte(value)
			altered[len(altered)-3] ^= 1
			client.HSet(t.Context(), from, field, string(altered))
		}
	}
	if _, err := r.Consume(t.Context(), cookie, ticket, "victim", now); !errors.Is(err, infrastructure.ErrScreenAttachInvalid) {
		t.Fatalf("an altered connection opened: %v", err)
	}
}

// A Gateway that is killed releases nothing: its places come back when their lease ends, and a
// Gateway alive keeps its own.
func TestScreenAttachRedisAPlaceIsALease(t *testing.T) {
	stores, client := infrastructure.AttachRedisForTest(t, 1, 2)
	now := time.Now()
	later := now.Add(time.Minute)
	cookie := screenCookie(t, stores[0], "s", "u", later)
	ticket := screenTicket(t, stores[0], cookie, screenConnection("s", "u", "t", later), now)
	a, err := stores[0].Consume(t.Context(), cookie, ticket, "s", now)
	if err != nil {
		t.Fatal(err)
	}
	key, field := stores[0].KeyForTest("s"), "a:"+a.AttachID
	lease := func() time.Duration {
		ms, _, _ := strings.Cut(client.HGet(t.Context(), key, field).Val(), "|")
		d, err := time.ParseDuration(ms + "ms")
		if err != nil {
			t.Fatal(err)
		}
		return time.Until(time.UnixMilli(d.Milliseconds()))
	}
	if left := lease(); left < 25*time.Second || left > 31*time.Second {
		t.Fatalf("a lease of %s, want 30 s", left)
	}
	expire := func() { client.HSet(t.Context(), key, field, "1000|") }
	expire()
	if err := stores[0].Keep(t.Context(), "s", a.AttachID); err != nil {
		t.Fatalf("a place nobody took is not given back to its holder: %v", err)
	}
	if left := lease(); left < 25*time.Second {
		t.Fatalf("not renewed: %s", left)
	}
	// The holder comes back while another opening waits: the one place is not given twice.
	expire()
	cookie = screenCookie(t, stores[1], "s", "u", later)
	late := screenTicket(t, stores[1], cookie, screenConnection("s", "u", "t1", later), now)
	if err := stores[0].Keep(t.Context(), "s", a.AttachID); err != nil {
		t.Fatal(err)
	}
	if _, err := stores[1].Consume(t.Context(), cookie, late, "s", now); !errors.Is(err, infrastructure.ErrScreenAttachInvalid) {
		t.Fatalf("the place its holder took back was given to another: %v", err)
	}
	expire()
	cookie = screenCookie(t, stores[1], "s", "u", later)
	next := screenTicket(t, stores[1], cookie, screenConnection("s", "u", "t2", later), now)
	if _, err := stores[1].Consume(t.Context(), cookie, next, "s", now); err != nil {
		t.Fatalf("the place of a dead Gateway did not come back: %v", err)
	}
	if err := stores[0].Keep(t.Context(), "s", a.AttachID); !errors.Is(err, infrastructure.ErrScreenAttachInvalid) {
		t.Fatalf("two streams hold the one place: %v", err)
	}
}

func TestScreenAttachRedisUnreachableIsNotARefusal(t *testing.T) {
	stores, client := infrastructure.AttachRedisForTest(t, 1, 1)
	r, later := stores[0], time.Now().Add(time.Minute)
	if err := client.Set(t.Context(), r.KeyForTest("s"), "not a hash", time.Minute).Err(); err != nil {
		t.Fatal(err)
	}
	_, err1 := r.Register(t.Context(), screenConnection("s", "u", "t", later))
	_, _, err2 := r.EnsureSessionCookie(t.Context(), "s", "u", later)
	_, err3 := r.HoldsCookie(t.Context(), "c", "s", time.Now())
	_, _, err4 := r.IssueAttachTicket(t.Context(), "c", "s", "u", "a", time.Now())
	_, err5 := r.Consume(t.Context(), "c", "t", "s", time.Now())
	for i, err := range []error{err1, err2, err3, err4, err5, r.Keep(t.Context(), "s", "a"), r.Release(t.Context(), "s", "a"), r.RevokeSession(t.Context(), "s")} {
		if !errors.Is(err, infrastructure.ErrAttachStoreUnavailable) {
			t.Errorf("operation %d: %v, want ErrAttachStoreUnavailable", i+1, err)
		}
	}
}

func TestScreenAttachRedisConfigurationIsItsOwn(t *testing.T) {
	env := infrastructure.RedisConfigForTest(t)
	load := func(changes map[string]string) error {
		e := maps.Clone(env)
		maps.Copy(e, changes)
		_, err := infrastructure.LoadScreenAttachRedisConfig(func(k string) string { return e[k] })
		return err
	}
	if err := load(nil); err != nil {
		t.Fatal(err)
	}
	for name := range env {
		if err := load(map[string]string{name: ""}); err == nil {
			t.Errorf("%s may be left out", name)
		} else if strings.Contains(err.Error(), "SSH") {
			t.Errorf("%s: the refusal names another registry: %v", name, err)
		}
	}
	for _, other := range []string{"SSH_TERMINAL", "SHADOW_ATTACH", "TAKEOVER_ATTACH"} {
		for _, what := range []string{"USERNAME", "PASSWORD", "NAMESPACE", "ENCRYPTION_KEY"} {
			if err := load(map[string]string{other + "_REDIS_" + what: env["SCREEN_ATTACH_REDIS_"+what]}); err == nil {
				t.Errorf("the %s of %s is accepted", what, other)
			}
		}
	}
}
