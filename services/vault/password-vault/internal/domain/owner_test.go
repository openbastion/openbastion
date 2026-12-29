package domain

import (
	"errors"
	"strings"
	"testing"
)

func TestCheckOwner(t *testing.T) {
	for _, ok := range []string{"", "Équipe bases de données", "ops@example.org", strings.Repeat("é", MaxOwnerLength)} {
		if err := CheckOwner(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{" ops", "ops ", "a\nb", "a\x00b", "a\u202eb", "a\u200bb", "\xff", strings.Repeat("a", MaxOwnerLength+1)} {
		if err := CheckOwner(bad); !errors.Is(err, ErrBadOwner) {
			t.Errorf("%q accepted", bad)
		}
	}
}
