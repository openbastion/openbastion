package application

import (
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"github.com/openbastion/openbastion/services/proxy/agent-control/internal/infrastructure"
)

func TestHub_ASiteWithoutItsAgentIsAlertedOnce_AfterTwoMinutes_ThenItsReturn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		b := &bench{store: &store{Store: infrastructure.NewMemoryStore()}, trail: &trail{}}
		b.hub = NewHub("one", b.store, b.trail)
		b.Service = NewService(b.store, allowAll{}, b.trail, b.hub)
		by := Actor{ID: "root"}
		if _, err := b.CreateSite(t.Context(), by, "paris", ""); err != nil {
			t.Fatal(err)
		}
		if _, err := b.CreateSite(t.Context(), by, "empty", ""); err != nil { // no agent: never down
			t.Fatal(err)
		}
		e, err := b.DeclareAgent(t.Context(), by, "paris", "a")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := b.Enrol(t.Context(), e.Token, "key", "v"); err != nil {
			t.Fatal(err)
		}
		alerts := func() (out []string) {
			for _, a := range b.trail.actions() {
				if a == "agent.site_down:false" || a == "agent.site_up:true" {
					out = append(out, a)
				}
			}
			return out
		}
		is := func(when string, want ...string) {
			t.Helper()
			synctest.Wait()
			if got := alerts(); !slices.Equal(got, want) {
				t.Fatalf("%s: %v, want %v", when, got, want)
			}
		}
		go b.hub.Run(t.Context())
		time.Sleep(SiteDownAfter - RegisterInterval)
		is("before two minutes")

		b.trail.set(true)
		time.Sleep(3 * RegisterInterval)
		is("without an audit")
		b.trail.set(false)
		time.Sleep(5 * time.Minute)
		is("after two minutes", "agent.site_down:false")
		if e := b.trail.last("agent.site_down"); e.ResourceType != "agent_site" || e.ResourceID != "paris" || e.Details["since"] == "" {
			t.Fatalf("%+v", e)
		}
		sites, err := b.Sites(t.Context(), by)
		if err != nil || len(sites) != 2 || !sites[0].DownSince.IsZero() || sites[1].DownSince.IsZero() {
			t.Fatalf("the sites: %+v %v", sites, err)
		}

		link := newFakeLink(nil)
		go func() { _ = b.hub.Wait(t.Context(), "key", "run", "v", "amd64", link) }()
		time.Sleep(3 * RegisterInterval)
		is("its agent is back", "agent.site_down:false", "agent.site_up:true")
		link.Close() // an agent that restarts
		time.Sleep(time.Minute)
		go func() { _ = b.hub.Wait(t.Context(), "key", "run", "v", "amd64", newFakeLink(nil)) }()
		time.Sleep(5 * time.Minute)
		is("its agent restarted", "agent.site_down:false", "agent.site_up:true")
	})
}

// Every instance stopped while a site was down for a moment: its agent is given the time to come back.
func TestHub_AnInstanceThatStartsDoesNotAlertAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, audit := infrastructure.NewMemoryStore(), &trail{}
		service := NewService(s, allowAll{}, audit, NewHub("one", s, audit))
		by := Actor{ID: "root"}
		if _, err := service.CreateSite(t.Context(), by, "paris", ""); err != nil {
			t.Fatal(err)
		}
		e, err := service.DeclareAgent(t.Context(), by, "paris", "a")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := service.Enrol(t.Context(), e.Token, "key", "v"); err != nil {
			t.Fatal(err)
		}
		NewHub("one", s, audit).CheckSites(t.Context(), true) // down, then nobody is there
		time.Sleep(time.Hour)
		next := NewHub("two", s, audit)
		go next.Run(t.Context())
		time.Sleep(SiteDownAfter - RegisterInterval)
		synctest.Wait()
		if got := audit.last("agent.site_down"); got.Action != "" {
			t.Fatalf("alerted before the agents could come back: %+v", got)
		}
		time.Sleep(2 * RegisterInterval)
		synctest.Wait()
		if got := audit.last("agent.site_down"); got.Action == "" {
			t.Fatal("never alerted")
		}
	})
}
