package application

import (
	"context"
	"log"
	"time"

	"github.com/openbastion/openbastion/services/proxy/agent-control/internal/domain"
)

// SiteDownAfter is how long a site stays without any agent before the alert: an agent that restarts, or
// an instance of Agent Control that is replaced, is back well before.
const SiteDownAfter = 2 * time.Minute

func (h *Hub) watchSites(ctx context.Context) {
	tick := time.NewTicker(RegisterInterval)
	defer tick.Stop()
	for started := h.now(); ; {
		// The agents are given the same time to come back to an instance that starts: after a stop of
		// every instance, no site is down because nobody was there to be reached.
		h.CheckSites(ctx, h.now().Sub(started) >= SiteDownAfter)
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// CheckSites says on the audit trail which sites went down and, if mayAlert, for long enough; and which
// of them are back. Each is said once by all the instances together, and again until the audit keeps it.
func (h *Hub) CheckSites(ctx context.Context, mayAlert bool) {
	after := SiteDownAfter
	if !mayAlert {
		after = 0
	}
	err := h.store.WatchSites(ctx, after, func(o domain.Outage) error {
		ctx, cancel := context.WithTimeout(ctx, auditTimeout)
		defer cancel()
		e := domain.Event{Action: "agent.site_down", ResourceType: "agent_site", ResourceID: o.Site,
			Details: map[string]string{"site": o.Site, "since": o.Since.UTC().Format(time.RFC3339)}}
		if o.Over {
			e.Action, e.Success = "agent.site_up", true
		}
		return h.audit.Emit(ctx, e)
	})
	if err != nil && ctx.Err() == nil {
		log.Printf("agent-control: whether the sites can be reached is not on the audit trail, it is tried again: %v", err)
	}
}
