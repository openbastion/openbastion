package domain_test

// ADR-0193 §2: the review a break-glass owes is under the row's MAC, as an optional tail of the
// canonical form, so that every row signed before still verifies.

import (
	"bytes"
	"encoding/hex"
	"errors"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
)

// The digest and the MAC (key k1, revision 3) of sampleSession, computed by the code as it was
// before ADR-0193 — by the commit that merged ADR-0191. A row without a review must encode exactly
// as it did: otherwise every row already signed would stop verifying.
const (
	goldenDigestBeforeADR0193 = "335410dc172da92a120a5d88eb208cfa9bde163528a799b1fd1087974ab8efa6"
	goldenMACBeforeADR0193    = "0c3a100c754f3d3efc72760ac3ad999566e8ca88367f90a4da21573eb857166b"
)

func TestReviewMetadata_ARowWithoutAReviewEncodesAsBefore(t *testing.T) {
	d := domain.MetadataDigest(sampleSession())
	if got := hex.EncodeToString(d[:]); got != goldenDigestBeforeADR0193 {
		t.Fatalf("the canonical form of a row without a review changed: digest %s, want %s", got, goldenDigestBeforeADR0193)
	}
	mac, _ := hex.DecodeString(goldenMACBeforeADR0193)
	if err := domain.VerifyMetadata([]domain.MetadataKey{testKey}, "k1", mac, sampleSession(), 3); err != nil {
		t.Fatalf("a MAC written before ADR-0193 no longer verifies: %v", err)
	}
}

func reviewedSession() *domain.Session {
	s := sampleSession()
	at := time.Date(2026, 11, 23, 9, 0, 0, 0, time.UTC)
	s.BreakGlass, s.ReviewOwed, s.ReviewedBy, s.ReviewedAt, s.ReviewOutcome = true, true, "carol", &at, domain.ReviewJustified
	return s
}

func TestReviewMetadata_EveryFieldOfTheReviewIsCovered(t *testing.T) {
	for name, base := range map[string]func() *domain.Session{
		"owed": func() *domain.Session {
			s := sampleSession()
			s.BreakGlass, s.ReviewOwed = true, true
			return s
		},
		"reviewed": reviewedSession,
	} {
		mac := domain.SignMetadata(testKey, base(), 3)
		if err := domain.VerifyMetadata([]domain.MetadataKey{testKey}, "k1", mac, base(), 3); err != nil {
			t.Fatalf("%s, as signed: %v", name, err)
		}
		later := time.Date(2026, 11, 24, 9, 0, 0, 0, time.UTC)
		for change, apply := range map[string]func(*domain.Session){
			"debt cleared": func(s *domain.Session) { s.ReviewOwed = false },
			"whole tail cleared": func(s *domain.Session) {
				s.ReviewOwed, s.ReviewedBy, s.ReviewedAt, s.ReviewOutcome = false, "", nil, ""
			},
			"reviewer":       func(s *domain.Session) { s.ReviewedBy = "mallory" },
			"review time":    func(s *domain.Session) { s.ReviewedAt = &later },
			"no review time": func(s *domain.Session) { s.ReviewedAt = nil },
			"outcome":        func(s *domain.Session) { s.ReviewOutcome = domain.ReviewUnjustified },
		} {
			if name == "owed" && change == "no review time" {
				continue // never reviewed: there is no review time to remove
			}
			s := base()
			apply(s)
			if err := domain.VerifyMetadata([]domain.MetadataKey{testKey}, "k1", mac, s, 3); !errors.Is(err, domain.ErrMetadataIntegrity) {
				t.Errorf("%s, %s: %v, want ErrMetadataIntegrity", name, change, err)
			}
		}
	}
}

// The tail cannot be confused with the fields before it: a row with a debt is another encoding
// than every row without one, even one whose last string ends with the tail's bytes.
func TestReviewMetadata_TheTailIsUnambiguous(t *testing.T) {
	owed := sampleSession()
	owed.ReviewOwed = true
	if bytes.Equal(domain.CanonicalMetadata(owed), domain.CanonicalMetadata(sampleSession())) {
		t.Fatal("a debt does not change the encoding")
	}
	if !bytes.HasPrefix(domain.CanonicalMetadata(owed), domain.CanonicalMetadata(sampleSession())) {
		t.Fatal("the review is not a tail: the fields before it moved")
	}
	a, b := reviewedSession(), reviewedSession()
	a.ReviewedBy, a.ReviewOutcome = "carol", "justified"
	b.ReviewedBy, b.ReviewOutcome = "caroljustified", ""
	if bytes.Equal(domain.CanonicalMetadata(a), domain.CanonicalMetadata(b)) {
		t.Fatal("two reviews encode alike")
	}
}

func TestReviewMetadata_DueAndReviewable(t *testing.T) {
	now := time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC) // after sampleSession's end (11:00)
	s := sampleSession()
	s.BreakGlass, s.ReviewOwed = true, true
	if !s.ReviewDue() || !s.CanBeReviewed(now) {
		t.Fatal("an ended break-glass that owes its review is not reviewable")
	}
	if s.CanBeReviewed(time.Date(2026, 11, 22, 10, 30, 0, 0, time.UTC)) {
		t.Fatal("a running break-glass is reviewable")
	}
	s.Status = domain.StatusDenied
	if s.CanBeReviewed(now) {
		t.Fatal("a denied session is reviewable")
	}
	r := reviewedSession()
	if r.ReviewDue() || r.CanBeReviewed(now) {
		t.Fatal("a reviewed break-glass is still due")
	}
	o := sampleSession()
	o.ReviewOwed = true // not a break-glass
	if o.ReviewDue() {
		t.Fatal("an ordinary session is due a break-glass review")
	}
}
