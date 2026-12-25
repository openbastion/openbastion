package domain_test

import (
	"errors"
	"testing"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
)

// ADR-0234 §2 and §3: entries lead from the head to the row, or prove nothing.
func TestVerifyUnattested(t *testing.T) {
	digest := func(b byte) (d [32]byte) { d[0] = b; return d }
	head := domain.MetadataHead{Revision: 1, Digest: digest(1), KeyID: "k1"}
	last := domain.MetadataHead{Revision: 3, Digest: digest(3), KeyID: "k1"}
	chain := func() []domain.UnattestedRevision {
		return []domain.UnattestedRevision{
			domain.SignUnattested(testKey, "s", 2, digest(1), digest(2)),
			domain.SignUnattested(testKey, "s", 3, digest(2), digest(3)),
		}
	}
	keys := []domain.MetadataKey{testKey}
	verify := func(e []domain.UnattestedRevision) error {
		return domain.VerifyUnattested(keys, "s", head, last, e)
	}
	if err := verify(chain()); err != nil {
		t.Fatalf("a sound chain: %v", err)
	}
	stranger := testKey
	stranger.Key = append([]byte(nil), testKey.Key...)
	stranger.Key[0] ^= 1
	// resigned keeps the MAC of what was signed and changes one field of the last entry.
	resigned := func(change func(*domain.UnattestedRevision)) []domain.UnattestedRevision {
		c := chain()
		change(&c[1])
		return c
	}
	for name, c := range map[string][]domain.UnattestedRevision{
		"none":                                nil,
		"the last missing":                    chain()[:1],
		"the first missing":                   chain()[1:],
		"out of order":                        {chain()[1], chain()[0]},
		"signed under a key of the same name": {chain()[0], domain.SignUnattested(stranger, "s", 3, digest(2), digest(3))},
		"another session's":                   {chain()[0], domain.SignUnattested(testKey, "t", 3, digest(2), digest(3))},
		"made from another":                   {chain()[0], domain.SignUnattested(testKey, "s", 3, digest(9), digest(3))},
		"another row's":                       {chain()[0], domain.SignUnattested(testKey, "s", 3, digest(2), digest(9))},
		"a number skipped":                    {domain.SignUnattested(testKey, "s", 3, digest(1), digest(3))},
		"a number twice":                      {chain()[0], domain.SignUnattested(testKey, "s", 2, digest(2), digest(2)), chain()[1]},
		"no MAC":                              resigned(func(e *domain.UnattestedRevision) { e.MAC = nil }),
		"the key renamed":                     resigned(func(e *domain.UnattestedRevision) { e.KeyID = "other" }),
		"signed for another revision": resigned(func(e *domain.UnattestedRevision) {
			e.MAC = domain.SignUnattested(testKey, "s", 4, digest(2), digest(3)).MAC
		}),
		"signed for another digest": resigned(func(e *domain.UnattestedRevision) {
			e.MAC = domain.SignUnattested(testKey, "s", 3, digest(2), digest(9)).MAC
		}),
		"signed from another digest": resigned(func(e *domain.UnattestedRevision) {
			e.MAC = domain.SignUnattested(testKey, "s", 3, digest(9), digest(3)).MAC
		}),
	} {
		if err := verify(c); !errors.Is(err, domain.ErrMetadataIntegrity) {
			t.Errorf("%s: %v, want ErrMetadataIntegrity", name, err)
		}
	}
}
