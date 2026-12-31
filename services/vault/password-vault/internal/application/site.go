package application

import (
	"errors"

	"github.com/openbastion/openbastion/pkg/agentlink"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/domain"
)

// The accounts whose target is reached through the agents of a remote site (ADR-0250). Increment (a):
// SSH accounts, which the Vault itself does not reach.
var (
	ErrBadSite         = errors.New("a site is named by 1 to 63 lowercase letters, digits and dashes")
	ErrSiteUnsupported = errors.New("only an ssh account can name a site for now")
	ErrSiteRotation    = errors.New("the Vault does not reach the target of a site yet: the account has rotationPolicy manual and no reconciliation account")
	ErrSiteMismatch    = errors.New("the session was not prepared for the site of the account")
)

func checkSite(in OnboardInput) error {
	switch {
	case in.Site == "":
		return nil
	case !agentlink.ValidName(in.Site):
		return ErrBadSite
	case in.Protocol != "ssh":
		return ErrSiteUnsupported
	case in.Policy != domain.RotationManual || in.ReconciliationAccountID != "":
		return ErrSiteRotation
	}
	return nil
}
