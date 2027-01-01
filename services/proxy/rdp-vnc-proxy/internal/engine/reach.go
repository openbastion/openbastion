package engine

import (
	"time"

	"github.com/openbastion/openbastion/pkg/agentlink"
	"github.com/openbastion/openbastion/pkg/proxycore"
)

const codeSiteUnreachable = "site_unreachable"

// reach is how the addresses of cred are connected to, and how long the target's may take; zero is the
// protocol's own default, which is as long as a site needs.
func reach(cred *proxycore.Credential, direct agentlink.DialFunc, sites agentlink.SiteDialer, timeout time.Duration) (agentlink.DialFunc, time.Duration) {
	if cred.Site != "" && timeout > 0 {
		timeout = max(timeout, agentlink.ConnectTimeout)
	}
	return agentlink.Through(direct, sites, agentlink.TunnelRequest{Site: cred.Site, SessionID: cred.SessionID, ActorID: cred.ActorID, AccountID: cred.AccountID}), timeout
}
