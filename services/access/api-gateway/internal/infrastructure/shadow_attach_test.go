package infrastructure

import (
	"errors"
	"testing"
	"time"
)

func TestShadowAttachRegistryRequiresCookieAndOneTimeAppTicket(t *testing.T) {
	r := NewShadowAttachRegistry()
	now := time.Now().UTC()
	expires := now.Add(30 * time.Second)
	cookie, ticket, err := r.Register(ShadowAttach{SessionID: "session-1", UserID: "observer", RequestID: "shd_1", Endpoint: "proxy:8090", ProxyTicket: "proxy-only", ExpiresAt: expires})
	if err != nil || cookie == "" || ticket == "" || cookie == ticket {
		t.Fatalf("register cookie=%q ticket=%q err=%v", cookie, ticket, err)
	}
	if _, err := r.Consume(cookie, "wrong-ticket", "session-1", now); !errors.Is(err, ErrShadowAttachInvalid) {
		t.Fatalf("wrong app ticket accepted: %v", err)
	}
	if _, err := r.Consume(cookie, ticket, "other-session", now); !errors.Is(err, ErrShadowAttachInvalid) {
		t.Fatalf("cross-session cookie accepted: %v", err)
	}
	attach, err := r.Consume(cookie, ticket, "session-1", now)
	if err != nil || attach.UserID != "observer" || attach.ProxyTicket != "proxy-only" {
		t.Fatalf("consume attach=%+v err=%v", attach, err)
	}
	if _, err := r.Consume(cookie, ticket, "session-1", now); !errors.Is(err, ErrShadowAttachInvalid) {
		t.Fatalf("app ticket reused: %v", err)
	}
	r.ReleaseSession("session-1", "shd_1")
	cookie2, ticket2, err := r.Register(ShadowAttach{SessionID: "session-1", UserID: "observer", RequestID: "shd_2", Endpoint: "proxy:8090", ProxyTicket: "proxy-only-2", ExpiresAt: expires})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Consume(cookie2, ticket2, "session-1", expires); !errors.Is(err, ErrShadowAttachInvalid) {
		t.Fatalf("expired attach accepted: %v", err)
	}
}

func TestShadowAttachRegistryAllowsOnlyOnePendingOrActiveObserverPerSession(t *testing.T) {
	r := NewShadowAttachRegistry()
	expires := time.Now().Add(time.Minute)
	cookie, ticket, err := r.Register(ShadowAttach{SessionID: "session-1", UserID: "observer", RequestID: "shd_1", Endpoint: "proxy:8090", ProxyTicket: "proxy", ExpiresAt: expires})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.Register(ShadowAttach{SessionID: "session-1", UserID: "other", RequestID: "shd_2", Endpoint: "proxy:8090", ProxyTicket: "proxy2", ExpiresAt: expires}); err != nil {
		t.Fatalf("replacement of pending ticket failed: %v", err)
	}
	if _, err := r.Consume(cookie, ticket, "session-1", time.Now()); !errors.Is(err, ErrShadowAttachInvalid) {
		t.Fatal("superseded ticket remained valid")
	}
	// The replacement is active only once; a second pending ticket is rejected while active.
	cookie2, ticket2, err := r.Register(ShadowAttach{SessionID: "session-1", UserID: "other", RequestID: "shd_3", Endpoint: "proxy:8090", ProxyTicket: "proxy3", ExpiresAt: expires})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Consume(cookie2, ticket2, "session-1", time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, _, err := r.Register(ShadowAttach{SessionID: "session-1", UserID: "other", RequestID: "shd_4", Endpoint: "proxy:8090", ProxyTicket: "proxy4", ExpiresAt: expires}); !errors.Is(err, ErrShadowAttachInvalid) {
		t.Fatalf("second active observer accepted: %v", err)
	}
}
