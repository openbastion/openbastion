package infrastructure_test

import (
	"errors"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/api-gateway/internal/infrastructure"
)

// onEachStore runs a test on the registry of one Gateway and on the one several share, which must
// behave alike. Redis: OPENBASTION_REDIS_TEST_ADDR, like the other registries.
func onEachStore(t *testing.T, places int, test func(*testing.T, infrastructure.ScreenAttachStore)) {
	t.Run("memory", func(t *testing.T) {
		if places == 1 {
			test(t, infrastructure.NewScreenAttachRegistry())
		} else {
			test(t, infrastructure.NewWorkbenchAttachRegistry())
		}
	})
	t.Run("redis", func(t *testing.T) { test(t, redisAttachStores(t, places, 1)[0]) })
}

func holds(t *testing.T, r infrastructure.ScreenAttachStore, cookie, sessionID string, now time.Time) bool {
	t.Helper()
	held, err := r.HoldsCookie(t.Context(), cookie, sessionID, now)
	if err != nil {
		t.Fatal(err)
	}
	return held
}

func allowed(t *testing.T, r infrastructure.ScreenAttachStore, userID string, now time.Time) bool {
	t.Helper()
	ok, err := r.AllowUpgrade(t.Context(), userID, now)
	if err != nil {
		t.Fatal(err)
	}
	return ok
}

func screenConnection(sessionID, userID, ticket string, expires time.Time) infrastructure.ScreenAttach {
	return infrastructure.ScreenAttach{SessionID: sessionID, UserID: userID, Protocol: "vnc", Endpoint: "proxy:8090", Ticket: ticket, ExpiresAt: expires}
}

func screenCookie(t *testing.T, r infrastructure.ScreenAttachStore, sessionID, userID string, expires time.Time) string {
	t.Helper()
	cookie, _, err := r.EnsureSessionCookie(t.Context(), sessionID, userID, expires)
	if err != nil {
		t.Fatal(err)
	}
	return cookie
}

// screenTicket opens a connection and exchanges it for its one-use ticket.
func screenTicket(t *testing.T, r infrastructure.ScreenAttachStore, cookie string, a infrastructure.ScreenAttach, now time.Time) string {
	t.Helper()
	id, err := r.Register(t.Context(), a)
	if err != nil {
		t.Fatal(err)
	}
	ticket, got, err := r.IssueAttachTicket(t.Context(), cookie, a.SessionID, a.UserID, id, now)
	if err != nil {
		t.Fatal(err)
	}
	if got.AttachID != id || got.Protocol != a.Protocol {
		t.Fatalf("ticket issued for %#v", got)
	}
	return ticket
}

func TestScreenAttachRegistryIsSessionBoundAndSingleUse(t *testing.T) {
	onEachStore(t, 1, func(t *testing.T, r infrastructure.ScreenAttachStore) {
		now := time.Now()
		later := now.Add(time.Minute)
		cookieA := screenCookie(t, r, "session-a", "operator-a", later)
		cookieB := screenCookie(t, r, "session-b", "operator-b", later)
		ticket := screenTicket(t, r, cookieA, screenConnection("session-a", "operator-a", "secret-ticket", later), now)

		// None of these spends the ticket: whoever learnt one half must not be able to void it.
		for name, c := range map[string]struct{ cookie, ticket, session string }{
			"another session's path":         {cookieA, ticket, "session-b"},
			"another session's cookie":       {cookieB, ticket, "session-a"},
			"another session, whole":         {cookieB, ticket, "session-b"},
			"the cookie alone":               {cookieA, "", "session-a"},
			"the ticket alone":               {"", ticket, "session-a"},
			"the cookie in the ticket place": {cookieA, cookieA, "session-a"},
		} {
			if _, err := r.Consume(t.Context(), c.cookie, c.ticket, c.session, now); !errors.Is(err, infrastructure.ErrScreenAttachInvalid) {
				t.Errorf("%s: error=%v", name, err)
			}
		}
		got, err := r.Consume(t.Context(), cookieA, ticket, "session-a", now)
		if err != nil || got.SessionID != "session-a" || got.Ticket != "secret-ticket" {
			t.Fatalf("the owner's attach: %#v err=%v", got, err)
		}
		_ = r.Release(t.Context(), "session-a", got.AttachID)
		if _, err := r.Consume(t.Context(), cookieA, ticket, "session-a", now); !errors.Is(err, infrastructure.ErrScreenAttachInvalid) {
			t.Fatalf("replay error=%v", err)
		}
		// The cookie stays the same for the next connection, which needs a ticket of its own.
		if again := screenCookie(t, r, "session-a", "operator-a", later); again != cookieA {
			t.Fatal("the session's cookie changed between two connections")
		}
		second := screenTicket(t, r, cookieA, screenConnection("session-a", "operator-a", "secret-two", later), now)
		if got, err := r.Consume(t.Context(), cookieA, second, "session-a", now); err != nil || got.Ticket != "secret-two" {
			t.Fatalf("second connection: %#v err=%v", got, err)
		}
	})
}

func TestScreenAttachRegistryIssuesATicketToTheConnectionsOwnerOnce(t *testing.T) {
	onEachStore(t, 1, func(t *testing.T, r infrastructure.ScreenAttachStore) {
		now := time.Now()
		later := now.Add(time.Minute)
		cookie := screenCookie(t, r, "s", "u", later)
		other := screenCookie(t, r, "s", "intruder", later)
		id, err := r.Register(t.Context(), screenConnection("s", "u", "t", later))
		if err != nil {
			t.Fatal(err)
		}
		for name, c := range map[string]struct{ cookie, session, user, id string }{
			"no cookie":                {"", "s", "u", id},
			"another user, own cookie": {other, "s", "intruder", id},
			"another user, the cookie": {cookie, "s", "intruder", id},
			"another user's cookie":    {other, "s", "u", id},
			"another session":          {cookie, "s2", "u", id},
			"an unknown connection":    {cookie, "s", "u", "unknown"},
		} {
			if _, _, err := r.IssueAttachTicket(t.Context(), c.cookie, c.session, c.user, c.id, now); !errors.Is(err, infrastructure.ErrScreenAttachInvalid) {
				t.Errorf("%s: error=%v", name, err)
			}
		}
		if _, _, err := r.IssueAttachTicket(t.Context(), cookie, "s", "u", id, now); err != nil {
			t.Fatalf("the owner: %v", err)
		}
		if _, _, err := r.IssueAttachTicket(t.Context(), cookie, "s", "u", id, now); !errors.Is(err, infrastructure.ErrScreenAttachInvalid) {
			t.Fatalf("a second ticket for one connection: error=%v", err)
		}
	})
}

// One person with two sessions: what was opened for one is nothing on the other's path, whatever the
// cookie presented.
func TestScreenAttachRegistryKeepsTheSessionsOfOnePersonApart(t *testing.T) {
	onEachStore(t, 1, func(t *testing.T, r infrastructure.ScreenAttachStore) {
		now := time.Now()
		later := now.Add(time.Minute)
		cookieA := screenCookie(t, r, "session-a", "operator", later)
		cookieB := screenCookie(t, r, "session-b", "operator", later)
		connection := screenConnection("session-a", "operator", "secret-ticket", later)
		id, err := r.Register(t.Context(), connection)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := r.IssueAttachTicket(t.Context(), cookieB, "session-b", "operator", id, now); !errors.Is(err, infrastructure.ErrScreenAttachInvalid) {
			t.Fatalf("a ticket for the other session's connection: error=%v", err)
		}
		ticket := screenTicket(t, r, cookieA, connection, now)
		if _, err := r.Consume(t.Context(), cookieB, ticket, "session-b", now); !errors.Is(err, infrastructure.ErrScreenAttachInvalid) {
			t.Fatalf("the ticket on the other session's path: error=%v", err)
		}
		// Nor does the ticket serve another person who holds a cookie of the same session.
		other := screenCookie(t, r, "session-a", "somebody-else", later)
		if _, err := r.Consume(t.Context(), other, ticket, "session-a", now); !errors.Is(err, infrastructure.ErrScreenAttachInvalid) {
			t.Fatalf("the ticket with another person's cookie: error=%v", err)
		}
		if _, err := r.Consume(t.Context(), cookieA, ticket, "session-a", now); err != nil {
			t.Fatalf("the ticket on its own path: error=%v", err)
		}
	})
}

func TestScreenAttachRegistryRejectsWhatHasExpired(t *testing.T) {
	onEachStore(t, 1, func(t *testing.T, r infrastructure.ScreenAttachStore) {
		now := time.Now()
		soon := now.Add(30 * time.Second)
		cookie := screenCookie(t, r, "s", "u", now.Add(time.Hour))
		id, err := r.Register(t.Context(), screenConnection("s", "u", "t", soon))
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := r.IssueAttachTicket(t.Context(), cookie, "s", "u", id, soon); !errors.Is(err, infrastructure.ErrScreenAttachInvalid) {
			t.Fatalf("a ticket for an expired connection: error=%v", err)
		}
		ticket := screenTicket(t, r, cookie, screenConnection("s", "u", "t", soon), now)
		if _, err := r.Consume(t.Context(), cookie, ticket, "s", soon); !errors.Is(err, infrastructure.ErrScreenAttachInvalid) {
			t.Fatalf("an expired ticket: error=%v", err)
		}
		short := screenCookie(t, r, "s2", "u", soon)
		if !holds(t, r, short, "s2", now) || holds(t, r, short, "s2", soon) || holds(t, r, short, "s", now) || holds(t, r, "", "s2", now) {
			t.Fatal("a cookie stands for its session, until it expires")
		}
	})
}

func TestScreenAttachRegistryAllowsOneActiveSocketPerSession(t *testing.T) {
	onEachStore(t, 1, func(t *testing.T, r infrastructure.ScreenAttachStore) {
		now := time.Now()
		later := now.Add(time.Minute)
		cookie := screenCookie(t, r, "s", "u", later)
		ticket := screenTicket(t, r, cookie, screenConnection("s", "u", "t", later), now)
		open, err := r.Consume(t.Context(), cookie, ticket, "s", now)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := r.Register(t.Context(), screenConnection("s", "u", "t2", later)); !errors.Is(err, infrastructure.ErrScreenAttachInvalid) {
			t.Fatalf("parallel attach registration error=%v", err)
		}
		_ = r.Release(t.Context(), "s", open.AttachID)
		if _, err := r.Register(t.Context(), screenConnection("s", "u", "t3", later)); err != nil {
			t.Fatalf("registration after disconnect: %v", err)
		}
	})
}

func TestScreenAttachRegistryRevokesTheCookieAndTheUnspentTicketsOfASession(t *testing.T) {
	onEachStore(t, 1, func(t *testing.T, r infrastructure.ScreenAttachStore) {
		now := time.Now()
		later := now.Add(time.Minute)
		cookie, kept := screenCookie(t, r, "s", "u", later), screenCookie(t, r, "other", "u", later)
		ticket := screenTicket(t, r, cookie, screenConnection("s", "u", "t", later), now)
		keptTicket := screenTicket(t, r, kept, screenConnection("other", "u", "t", later), now)
		if err := r.RevokeSession(t.Context(), "s"); err != nil {
			t.Fatal(err)
		}
		if holds(t, r, cookie, "s", now) {
			t.Fatal("the cookie outlived its session")
		}
		// Even a cookie given afterwards does not bring the ticket back.
		if _, err := r.Consume(t.Context(), screenCookie(t, r, "s", "u", later), ticket, "s", now); !errors.Is(err, infrastructure.ErrScreenAttachInvalid) {
			t.Fatalf("a ticket outlived its session: %v", err)
		}
		if _, err := r.Consume(t.Context(), kept, keptTicket, "other", now); err != nil {
			t.Fatalf("another session was revoked with it: %v", err)
		}
	})
}

func TestScreenAttachRegistryLimitsUpgradesPerUser(t *testing.T) {
	onEachStore(t, 1, func(t *testing.T, r infrastructure.ScreenAttachStore) {
		now := time.Now()
		for i := 0; i < 10; i++ {
			if !allowed(t, r, "operator", now) {
				t.Fatalf("upgrade %d unexpectedly refused", i+1)
			}
		}
		if allowed(t, r, "operator", now) {
			t.Fatal("11th upgrade in one minute was allowed")
		}
		if !allowed(t, r, "another-operator", now) {
			t.Fatal("rate limit leaked across users")
		}
		// Redis counts on its own clock.
		if _, memory := r.(*infrastructure.ScreenAttachRegistry); memory && !allowed(t, r, "operator", now.Add(time.Minute)) {
			t.Fatal("upgrade budget did not reset after a minute")
		}
	})
}

func TestScreenAttachRegistryReplacesOlderPendingTicketForSameSession(t *testing.T) {
	onEachStore(t, 1, func(t *testing.T, r infrastructure.ScreenAttachStore) {
		now := time.Now()
		later := now.Add(time.Minute)
		cookie := screenCookie(t, r, "s", "u", later)
		first := screenTicket(t, r, cookie, screenConnection("s", "u", "ticket-one", later), now)
		second := screenTicket(t, r, cookie, screenConnection("s", "u", "ticket-two", later), now)
		if _, err := r.Consume(t.Context(), cookie, first, "s", now); !errors.Is(err, infrastructure.ErrScreenAttachInvalid) {
			t.Fatalf("older pending ticket remained usable: %v", err)
		}
		attach, err := r.Consume(t.Context(), cookie, second, "s", now)
		if err != nil {
			t.Fatal(err)
		}
		if attach.Ticket != "ticket-two" {
			t.Fatalf("ticket=%q, want newest ticket", attach.Ticket)
		}
	})
}

// A workbench has several places (ADR-0237): a new connection takes one, and evicts none.
func TestWorkbenchAttachRegistryCountsWhatWaitsAndWhatIsOpen(t *testing.T) {
	onEachStore(t, 4, func(t *testing.T, r infrastructure.ScreenAttachStore) {
		now := time.Now()
		cookie, _, err := r.EnsureSessionCookie(t.Context(), "s1", "alice", now.Add(time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		register := func() (string, error) {
			return r.Register(t.Context(), infrastructure.ScreenAttach{SessionID: "s1", UserID: "alice", Protocol: "postgresql", Endpoint: "p:1", Ticket: "t", ExpiresAt: now.Add(time.Minute)})
		}
		var ids []string
		for range 4 {
			id, err := register()
			if err != nil {
				t.Fatal(err)
			}
			ids = append(ids, id)
		}
		if _, err := register(); err == nil {
			t.Fatal("a fifth connection waits")
		}
		for i, id := range ids { // the first is still there
			ticket, _, err := r.IssueAttachTicket(t.Context(), cookie, "s1", "alice", id, now)
			if err != nil {
				t.Fatalf("connection %d: %v", i, err)
			}
			if i == 0 {
				if _, err := r.Consume(t.Context(), cookie, ticket, "s1", now); err != nil {
					t.Fatal(err)
				}
			}
		}
		if _, err := register(); err == nil {
			t.Fatal("one is open, three wait, and a fifth is taken")
		}
		_ = r.Release(t.Context(), "s1", ids[0])
		if _, err := register(); err != nil {
			t.Fatalf("a place was given back: %v", err)
		}
	})
}
