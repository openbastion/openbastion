package application

import (
	"errors"

	"github.com/openbastion/openbastion/pkg/agentlink"
)

// The accounts whose target is reached through the agents of a remote site (ADR-0250).
var (
	ErrBadSite      = errors.New("a site is named by 1 to 63 lowercase letters, digits and dashes")
	ErrSitesOff     = errors.New("the Vault reaches no remote site (AGENT_CONTROL_URL): it can neither rotate the account nor create accounts for its sessions")
	ErrSiteMismatch = errors.New("the session was not prepared for the site of the account")
)

// WithSites says that what reaches the targets, for a rotation or to make the account of a session, goes
// through the agents of their sites.
func (s *VaultService) WithSites(reached bool) *VaultService {
	s.sites = reached
	return s
}

func checkSite(site string) error {
	if site != "" && !agentlink.ValidName(site) {
		return ErrBadSite
	}
	return nil
}
