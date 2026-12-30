package interfaces

import (
	"context"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	gatewayinfra "github.com/openbastion/openbastion/services/access/api-gateway/internal/infrastructure"
)

// silentAttachStore is a shared registry that stops answering, in whole or for the renewals alone.
type silentAttachStore struct {
	gatewayinfra.ScreenAttachStore
	down atomic.Bool
	keep atomic.Pointer[error]
	kept atomic.Int32
	back atomic.Int32
}

func (s *silentAttachStore) unavailable() error {
	if s.down.Load() {
		return gatewayinfra.ErrAttachStoreUnavailable
	}
	return nil
}

func (s *silentAttachStore) HoldsCookie(ctx context.Context, cookie, sessionID string, now time.Time) (bool, error) {
	if err := s.unavailable(); err != nil {
		return false, err
	}
	return s.ScreenAttachStore.HoldsCookie(ctx, cookie, sessionID, now)
}

func (s *silentAttachStore) Register(ctx context.Context, a gatewayinfra.ScreenAttach) (string, error) {
	if err := s.unavailable(); err != nil {
		return "", err
	}
	return s.ScreenAttachStore.Register(ctx, a)
}

func (s *silentAttachStore) RevokeSession(ctx context.Context, sessionID string) error {
	if err := s.unavailable(); err != nil {
		return err
	}
	return s.ScreenAttachStore.RevokeSession(ctx, sessionID)
}

func (s *silentAttachStore) Keep(context.Context, string, string) error {
	s.kept.Add(1)
	if err := s.keep.Load(); err != nil {
		return *err
	}
	return nil
}

func (s *silentAttachStore) Release(ctx context.Context, sessionID, attachID string) error {
	s.back.Add(1)
	return s.ScreenAttachStore.Release(ctx, sessionID, attachID)
}

// Without its registry a Gateway opens nothing, says it is temporary, and does not call a session
// terminated while its unspent tickets may still stand (ADR-0241 §16).
func TestAttachStore_UnavailableOpensNothingAndLeavesTheTerminationPending(t *testing.T) {
	proxy := newTestDatabaseProxy(t)
	c := newWorkbenchClient(t, proxy)
	store := &silentAttachStore{ScreenAttachStore: gatewayinfra.NewWorkbenchAttachRegistry()}
	c.g.WithAttachStores(gatewayinfra.NewScreenAttachRegistry(), store)
	attached := c.connect()
	store.down.Store(true)
	for _, call := range []struct{ method, path, body, want string }{
		{http.MethodPost, "/sessions/s1/connect", `{"transport":"workbench"}`, "database workbench unavailable"},
		{http.MethodPost, "/sessions/s1/attach-ticket", `{"attachId":"` + attached.AttachID + `"}`, "attach ticket unavailable"},
		{http.MethodDelete, "/sessions/s1", "", "session termination is pending access revocation"},
	} {
		if w := c.call(call.method, call.path, call.body); w.Code != http.StatusServiceUnavailable || strings.TrimSpace(w.Body.String()) != call.want {
			t.Errorf("%s %s: %d %s, want 503 %s", call.method, call.path, w.Code, w.Body, call.want)
		}
	}
	r, _ := http.NewRequest(http.MethodGet, c.public+"/sessions/s1/workbench", nil)
	r.AddCookie(c.cookie)
	if resp, err := http.DefaultClient.Do(r); err != nil || resp.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("upgrade: %v %v, want 503", resp, err)
	}
	store.down.Store(false)
	if w := c.call(http.MethodDelete, "/sessions/s1", ""); w.Code != http.StatusNoContent {
		t.Errorf("once it answers: %d", w.Code)
	}
	if len(proxy.dialed) != 0 {
		t.Error("the proxy was dialled")
	}
}

// An open stream renews its place, outlives a silent registry, and ends when its place is taken.
func TestAttachStore_AnOpenStreamKeepsItsPlace(t *testing.T) {
	before := attachPlaceRenewal
	attachPlaceRenewal = 10 * time.Millisecond
	t.Cleanup(func() { attachPlaceRenewal = before })
	proxy := newTestDatabaseProxy(t)
	c := newWorkbenchClient(t, proxy)
	store := &silentAttachStore{ScreenAttachStore: gatewayinfra.NewWorkbenchAttachRegistry()}
	c.g.WithAttachStores(gatewayinfra.NewScreenAttachRegistry(), store)
	conn := c.open(c.ticket(c.connect().AttachID))
	answers := func(when string) {
		t.Helper()
		c.send(conn, `{"type":"query","id":"q","text":"SELECT 1"}`)
		if got := c.read(conn); !strings.Contains(got, `"id":"q"`) {
			t.Fatalf("%s: %s", when, got)
		}
	}
	renewed := func() {
		t.Helper()
		from := store.kept.Load()
		for deadline := time.Now().Add(5 * time.Second); store.kept.Load() < from+3; time.Sleep(time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal("the place is not renewed")
			}
		}
	}
	renewed()
	answers("renewed")
	silent := gatewayinfra.ErrAttachStoreUnavailable
	store.keep.Store(&silent)
	renewed()
	answers("while the registry is silent")
	if store.back.Load() != 0 {
		t.Fatal("the place was given back while open")
	}
	taken := gatewayinfra.ErrScreenAttachInvalid
	store.keep.Store(&taken)
	for deadline := time.Now().Add(5 * time.Second); store.back.Load() != 1; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("a stream goes on without its place")
		}
	}
	select {
	case <-proxy.left:
	case <-time.After(5 * time.Second):
		t.Fatal("the proxy's side stayed open")
	}
}

// Two Gateways that share only the production Redis — TLS 1.3, client certificate, its own ACL:
// each step of an opening reaches the other one.
func TestGatewayScreenAttachRedisCrossReplica(t *testing.T) {
	if os.Getenv("SCREEN_ATTACH_REDIS_ADDR") == "" {
		t.Skip("SCREEN_ATTACH_REDIS_ADDR is not configured")
	}
	cfg, err := gatewayinfra.LoadScreenAttachRedisConfig(os.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	proxy := newTestDatabaseProxy(t)
	var gateways []*workbenchClient
	for range 2 {
		client, err := gatewayinfra.NewSSHTerminalRedisClient(t.Context(), cfg)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = client.Close() })
		screens, workbenches, err := gatewayinfra.NewScreenAttachRedisStores(client, cfg)
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range []*gatewayinfra.ScreenAttachRedisStore{screens, workbenches} {
			if err := s.Verify(t.Context()); err != nil {
				t.Fatal(err)
			}
		}
		_ = workbenches.RevokeSession(t.Context(), "s1")
		c := newWorkbenchClient(t, proxy)
		c.g.WithAttachStores(screens, workbenches)
		gateways = append(gateways, c)
	}
	a, b := gateways[0], gateways[1]
	attached := a.connect()
	b.cookie = a.cookie
	ticket := b.ticket(attached.AttachID)
	conn := a.open(ticket)
	a.send(conn, `{"type":"query","id":"q1","text":"SELECT 1"}`)
	if got := a.read(conn); !strings.Contains(got, `"q1"`) {
		t.Fatalf("the workbench answered %s", got)
	}
	if got := b.read(b.open(ticket)); !strings.Contains(got, "ticket_invalid") {
		t.Fatalf("the ticket was spent twice: %s", got)
	}
	unspent := a.ticket(a.connect().AttachID)
	if w := b.call(http.MethodDelete, "/sessions/s1", ""); w.Code != http.StatusNoContent {
		t.Fatalf("termination: %d", w.Code)
	}
	r, _ := http.NewRequest(http.MethodGet, a.public+"/sessions/s1/workbench", nil)
	r.AddCookie(a.cookie)
	if resp, err := http.DefaultClient.Do(r); err != nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("the cookie outlived the session on the other Gateway: %v %v", resp, err)
	}
	if _, err := a.g.workbenchAttaches.Consume(t.Context(), a.cookie.Value, unspent, "s1", time.Now()); err == nil {
		t.Fatal("the ticket outlived the session on the other Gateway")
	}
}
