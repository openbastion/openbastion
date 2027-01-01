package application_test

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/agentlink/hostevents"
	. "github.com/openbastion/openbastion/services/recording-audit/host-telemetry/internal/application"
	"github.com/openbastion/openbastion/services/recording-audit/host-telemetry/internal/domain"
	"github.com/openbastion/openbastion/services/recording-audit/host-telemetry/internal/infrastructure"
)

func TestParseBastion(t *testing.T) {
	for _, bad := range []string{"bastion.example", "10.0.0.0/7", "0.0.0.0/0", "::/0", "2001:db8::/31", "::ffff:10.0.0.0/104", "10.0.0.1/33", "=10.0.0.1", "Lyon=10.0.0.1", "lyon=", "a=b=10.0.0.1", "10.0.0.1 10.0.0.2"} {
		if b, err := ParseBastion(bad); err == nil {
			t.Errorf("%q: %v", bad, b)
		}
	}
	for _, good := range []string{"", " , ", "10.0.0.1", " 10.0.0.0/8 ,2001:db8::1", "::ffff:10.0.0.1", "lyon=10.0.0.0/24,lyon=10.0.1.0/24"} {
		if _, err := ParseBastion(good); err != nil {
			t.Errorf("%q: %v", good, err)
		}
	}
}

// Where a login came from, and no more than is known of it (ADR-0251 §18).
func TestWhereALoginCameFrom(t *testing.T) {
	store, audit := infrastructure.NewMemoryStore(), &trail{}
	var mu sync.Mutex
	down, asked := true, map[string]domain.Claim{}
	b := broker(func(c domain.Claim) string {
		mu.Lock()
		defer mu.Unlock()
		if down {
			return "down"
		}
		asked[c.Session] = c
		return map[string]string{"sess_ours": ""}[c.Session] + map[string]string{"sess_forged": "unknown_session", "sess_lyon": "other_host"}[c.Session]
	})
	bastion, err := ParseBastion("10.1.0.0/24,::ffff:10.2.0.1,lyon=10.9.0.5")
	if err != nil {
		t.Fatal(err)
	}
	s := NewService(store, policy, audit, b, bastion, 30)
	ctx := t.Context()
	for _, h := range [][2]string{{"web-1", ""}, {"web-2", "lyon"}} {
		e, err := s.Declare(ctx, admin, h[0], h[1], []string{"10.0.0.1"})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.Enrol(ctx, e.Token, "k-"+h[0], ""); err != nil {
			t.Fatal(err)
		}
	}
	at := time.Now().Add(-time.Minute).UTC().Truncate(time.Second)
	login := func(account, address, session string) hostevents.Event {
		return hostevents.Event{Kind: hostevents.KindLogin, At: at, Account: account, Method: "publickey", Address: address, Port: 1, Session: session}
	}
	for key, events := range map[string][]hostevents.Event{
		"k-web-1": {login("by-range", "10.1.0.77", ""), login("by-address", "10.2.0.1", ""), login("elsewhere", "10.3.0.1", ""), login("lyons-address", "10.9.0.5", ""),
			login("ours", "203.0.113.9", "sess_ours"), login("forged", "10.1.0.77", "sess_forged"), {Kind: hostevents.KindSudo, At: at, Account: "x", Target: "root"}},
		"k-web-2": {login("its-own", "10.9.0.5", ""), login("the-others", "10.1.0.77", ""), login("lyon", "10.9.0.5", "sess_lyon")},
	} {
		if _, err := s.Take(ctx, key, hostevents.Batch{First: 1, Events: events}, "s"); err != nil {
			t.Fatal(err)
		}
	}
	audit.said()
	origins := func() map[string]string {
		page, err := s.Read(ctx, reader, Query{})
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for _, e := range page.Events {
			out[e.Account] = e.Origin + " " + e.OriginReason
		}
		return out
	}
	settled := map[string]string{"by-range": "bastion ", "by-address": "bastion ", "elsewhere": "outside ", "lyons-address": "outside ", "its-own": "bastion ", "the-others": "outside ", "x": " "}
	expect := func(more map[string]string) {
		t.Helper()
		got := origins()
		for _, want := range []map[string]string{settled, more} {
			for account, origin := range want {
				if got[account] != origin {
					t.Errorf("%s: %q, want %q", account, got[account], origin)
				}
			}
		}
	}
	expect(map[string]string{"ours": "pending ", "forged": "pending ", "lyon": "pending "})

	run := func(every time.Duration, until func() bool) {
		t.Helper()
		ctx, stop := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() { defer close(done); s.Run(ctx, every) }()
		for deadline := time.Now().Add(5 * time.Second); !until() && time.Now().Before(deadline); {
			time.Sleep(5 * time.Millisecond)
		}
		stop()
		<-done
	}
	// A Broker that does not answer leaves them waiting, and keeps back no alert.
	var said []domain.Event
	run(time.Millisecond, func() bool {
		audit.mu.Lock()
		defer audit.mu.Unlock()
		said = slices.DeleteFunc(slices.Clone(audit.events), func(e domain.Event) bool { return e.Action != domain.AlertOutside })
		return len(said) >= 2
	})
	expect(map[string]string{"ours": "pending ", "forged": "pending ", "lyon": "pending "})
	slices.SortFunc(said, func(a, b domain.Event) int { return slices.Compare([]byte(a.ResourceID), []byte(b.ResourceID)) })
	if len(said) != 2 || said[0].Success || said[0].Details["count"] != "2" || said[0].Details["account"] != "lyons-address" || said[0].Details["said_by"] != "agent" || said[1].Details["count"] != "1" || said[1].Details["address"] != "10.1.0.77" {
		t.Fatalf("%+v", said)
	}
	mu.Lock()
	down = false
	mu.Unlock()
	run(time.Millisecond, func() bool { mu.Lock(); defer mu.Unlock(); return len(asked) == 3 })
	expect(map[string]string{"ours": "session ", "forged": "outside unknown_session", "lyon": "outside other_host"})
	if c := asked["sess_lyon"]; c.Site != "lyon" || !slices.Equal(c.Addresses, []string{"10.0.0.1"}) || c.Account != "lyon" || !c.At.Equal(at) {
		t.Errorf("the Broker was told %+v", c)
	}
	if page, err := s.Read(ctx, reader, Query{Origin: domain.OriginOutside}); err != nil || len(page.Events) != 5 {
		t.Errorf("%+v %v", page, err)
	}
}
