package domain

import "errors"

var ErrShadowDisabled = errors.New("Shadow observation is disabled for this account")

// ShadowPolicy is the minimal, secret-free policy projection read from Password Vault.
type ShadowPolicy struct {
	Enabled                bool
	ConsentRequired        bool
	DefaultDurationMinutes int
	// TakeoverMaxMinutes is the longest takeover the account allows (ADR-0206). Zero: the Vault did
	// not say, and no takeover opens; observation does not depend on it.
	TakeoverMaxMinutes int
}

func (p ShadowPolicy) Validate() error {
	if p.DefaultDurationMinutes < 1 || p.DefaultDurationMinutes > ShadowMaximumMinutes ||
		p.TakeoverMaxMinutes < 0 || p.TakeoverMaxMinutes > TakeoverMaximumMinutes {
		return ErrInvalidShadowRequest
	}
	return nil
}
