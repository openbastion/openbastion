package infrastructure

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"
)

func terminalAttachFixture(now time.Time, id string) SSHTerminalAttach {
	return SSHTerminalAttach{SessionID: "session-a", UserID: "operator-a", AttachID: id, Endpoint: "ssh-proxy:8085", Ticket: "proxy-ticket-" + id, ExpiresAt: now.Add(time.Minute)}
}

func TestSSHTerminalAttachRegistryBindsIdentityAndIsSingleUse(t *testing.T) {
	r := NewSSHTerminalAttachRegistry()
	now := time.Now()
	token, err := r.Register(terminalAttachFixture(now, "pane-a"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = r.Consume(token, "session-b", "operator-a", "pane-a", now); !errors.Is(err, ErrSSHTerminalAttachInvalid) {
		t.Fatalf("cross-session: %v", err)
	}
	if _, err = r.Consume(token, "session-a", "operator-b", "pane-a", now); !errors.Is(err, ErrSSHTerminalAttachInvalid) {
		t.Fatalf("cross-user: %v", err)
	}
	got, err := r.Consume(token, "session-a", "operator-a", "pane-a", now)
	if err != nil || got.Ticket != "proxy-ticket-pane-a" {
		t.Fatalf("consume=%#v err=%v", got, err)
	}
	if _, err = r.Consume(token, "session-a", "operator-a", "pane-a", now); !errors.Is(err, ErrSSHTerminalAttachInvalid) {
		t.Fatalf("replay: %v", err)
	}
	r.Release("session-a", "pane-a")
}

func TestSSHTerminalAttachRegistryAllowsFourIndependentPanes(t *testing.T) {
	r := NewSSHTerminalAttachRegistry()
	now := time.Now()
	for i := 0; i < 4; i++ {
		id := fmt.Sprintf("pane-%d", i)
		token, err := r.Register(terminalAttachFixture(now, id))
		if err != nil {
			t.Fatal(err)
		}
		if _, err = r.Consume(token, "session-a", "operator-a", id, now); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := r.Register(terminalAttachFixture(now, "pane-fifth")); !errors.Is(err, ErrSSHTerminalAttachInvalid) {
		t.Fatalf("fifth pane: %v", err)
	}
	r.Release("session-a", "pane-1")
	token, err := r.Register(terminalAttachFixture(now, "pane-fifth"))
	if err != nil {
		t.Fatalf("slot not released: %v", err)
	}
	if _, err := r.Consume(token, "session-a", "operator-a", "pane-fifth", now); err != nil {
		t.Fatal(err)
	}
}

func TestSSHTerminalAttachRegistryConcurrentConsumeIsAtomic(t *testing.T) {
	r := NewSSHTerminalAttachRegistry()
	now := time.Now()
	token, err := r.Register(terminalAttachFixture(now, "pane-a"))
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	successes := 0
	var mu sync.Mutex
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := r.Consume(token, "session-a", "operator-a", "pane-a", now); err == nil {
				mu.Lock()
				successes++
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if successes != 1 {
		t.Fatalf("successful consumes=%d, want 1", successes)
	}
}

func TestSSHTerminalAttachRegistryExpiresAndReleasesSession(t *testing.T) {
	r := NewSSHTerminalAttachRegistry()
	now := time.Now()
	token, err := r.Register(terminalAttachFixture(now, "pane-a"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Consume(token, "session-a", "operator-a", "pane-a", now.Add(2*time.Minute)); !errors.Is(err, ErrSSHTerminalAttachInvalid) {
		t.Fatalf("expired: %v", err)
	}
	token, err = r.Register(terminalAttachFixture(now, "pane-b"))
	if err != nil {
		t.Fatal(err)
	}
	r.ReleaseSession("session-a")
	if _, err := r.Consume(token, "session-a", "operator-a", "pane-b", now); !errors.Is(err, ErrSSHTerminalAttachInvalid) {
		t.Fatalf("session release left pending token: %v", err)
	}
}

func TestSSHTerminalAttachRegistryRejectsDuplicateActiveAttachID(t *testing.T) {
	r := NewSSHTerminalAttachRegistry()
	now := time.Now()
	first, err := r.Register(terminalAttachFixture(now, "pane-a"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.Consume(first, "session-a", "operator-a", "pane-a", now); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Register(terminalAttachFixture(now, "pane-a")); !errors.Is(err, ErrSSHTerminalAttachInvalid) {
		t.Fatalf("duplicate active attach ID: %v", err)
	}
}
