package domain_test

import (
	"errors"
	"testing"

	"github.com/openbastion/openbastion/services/vault/password-vault/internal/domain"
)

// ADR-0206: zero means "unchanged" in a change, and never in a stored policy.
func TestShadowPolicy_AStoredOneAlwaysBoundsTakeovers(t *testing.T) {
	policy := domain.DefaultShadowPolicy()
	if err := policy.Validate(); err != nil {
		t.Fatalf("default policy: %v", err)
	}
	policy.TakeoverMaxMinutes = 0
	if err := policy.Validate(); !errors.Is(err, domain.ErrInvalidShadowPolicy) {
		t.Fatalf("a stored policy without a takeover maximum: %v", err)
	}
	if err := policy.ValidateChange(); err != nil {
		t.Fatalf("a change that keeps the maximum: %v", err)
	}
}
