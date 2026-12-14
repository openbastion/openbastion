package infrastructure

import (
	"testing"
	"time"
)

func TestSSHTerminalSessionCookieSharedAndAttachTicketsSingleUse(t *testing.T) {
	r := NewSSHTerminalSessionRegistry()
	now := time.Now()
	expires := now.Add(5 * time.Minute)
	cookie, _, err := r.EnsureSessionCookie("s1", "u1", expires)
	if err != nil {
		t.Fatal(err)
	}
	cookie2, _, err := r.EnsureSessionCookie("s1", "u1", expires.Add(-time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if cookie != cookie2 {
		t.Fatal("session cookie changed between panes")
	}
	id, err := r.RegisterConnection(SSHTerminalAttach{SessionID: "s1", UserID: "u1", Endpoint: "ssh-proxy:8085", Ticket: "broker-secret", ExpiresAt: expires})
	if err != nil {
		t.Fatal(err)
	}
	ticket, expiry, err := r.IssueAttachTicket(cookie, "s1", "u1", id, now)
	if err != nil {
		t.Fatal(err)
	}
	if !expiry.After(now) || expiry.After(now.Add(30*time.Second)) {
		t.Fatalf("expiry=%v", expiry)
	}
	attach, err := r.Consume(cookie, ticket, "s1", now)
	if err != nil {
		t.Fatal(err)
	}
	if attach.Ticket != "broker-secret" || attach.AttachID != id {
		t.Fatalf("attach=%#v", attach)
	}
	if _, err := r.Consume(cookie, ticket, "s1", now); err == nil {
		t.Fatal("ticket reused")
	}
	if _, err := r.Consume(cookie, ticket, "s2", now); err == nil {
		t.Fatal("cross-session cookie accepted")
	}
	r.Release("s1", id)
}

func TestSSHTerminalSessionRegistryRejectsCrossUserAndLimitsFourPanes(t *testing.T) {
	r := NewSSHTerminalSessionRegistry()
	now := time.Now()
	expires := now.Add(time.Minute)
	cookie, _, err := r.EnsureSessionCookie("s", "u", expires)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 4; i++ {
		id, e := r.RegisterConnection(SSHTerminalAttach{SessionID: "s", UserID: "u", Endpoint: "proxy:1", Ticket: "t", ExpiresAt: expires})
		if e != nil {
			t.Fatal(e)
		}
		ticket, _, e := r.IssueAttachTicket(cookie, "s", "u", id, now)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = r.Consume(cookie, ticket, "s", now); e != nil {
			t.Fatal(e)
		}
	}
	if _, err := r.RegisterConnection(SSHTerminalAttach{SessionID: "s", UserID: "u", Endpoint: "proxy:1", Ticket: "fifth", ExpiresAt: expires}); err == nil {
		t.Fatal("fifth pane connection registered")
	}
	other := NewSSHTerminalSessionRegistry()
	otherCookie, _, err := other.EnsureSessionCookie("s", "u", expires)
	if err != nil {
		t.Fatal(err)
	}
	id, err := other.RegisterConnection(SSHTerminalAttach{SessionID: "s", UserID: "u", Endpoint: "proxy:1", Ticket: "ticket", ExpiresAt: expires})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = other.IssueAttachTicket(otherCookie, "s", "other", id, now); err == nil {
		t.Fatal("cross-user attach ticket issued")
	}
}

func TestSSHTerminalAttachTicketConsumptionIsAtomic(t *testing.T) {
	r := NewSSHTerminalSessionRegistry()
	now := time.Now()
	expires := now.Add(time.Minute)
	cookie, _, err := r.EnsureSessionCookie("session", "user", expires)
	if err != nil {
		t.Fatal(err)
	}
	id, err := r.RegisterConnection(SSHTerminalAttach{SessionID: "session", UserID: "user", Endpoint: "proxy:1", Ticket: "broker-ticket", ExpiresAt: expires})
	if err != nil {
		t.Fatal(err)
	}
	ticket, _, err := r.IssueAttachTicket(cookie, "session", "user", id, now)
	if err != nil {
		t.Fatal(err)
	}
	const workers = 32
	results := make(chan error, workers)
	for i := 0; i < workers; i++ {
		go func() { _, e := r.Consume(cookie, ticket, "session", now); results <- e }()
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
