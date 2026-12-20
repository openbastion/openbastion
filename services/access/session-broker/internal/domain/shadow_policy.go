package domain

import "errors"

var ErrShadowDisabled = errors.New("Shadow observation is disabled for this account")

// ShadowPolicy is the minimal, secret-free policy projection read from Password Vault.
type ShadowPolicy struct {
	Enabled                bool
	ConsentRequired        bool
	DefaultDurationMinutes int
}

func (p ShadowPolicy) Validate() error {
	if p.DefaultDurationMinutes < 1 || p.DefaultDurationMinutes > ShadowMaximumMinutes {
		return ErrInvalidShadowRequest
	}
	return nil
}
