package domain_test

import (
	"testing"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
)

func TestSession_HolderAndParties(t *testing.T) {
	ordinary := domain.Session{RequesterID: "alice"}
	launched := domain.Session{RequesterID: "admin", OnBehalfOf: "alice"}
	if ordinary.Holder() != "alice" || launched.Holder() != "alice" {
		t.Fatalf("holders %q and %q, want alice for both", ordinary.Holder(), launched.Holder())
	}
	for _, c := range []struct {
		s    domain.Session
		who  string
		want bool
	}{
		{ordinary, "alice", true}, {ordinary, "admin", false}, {ordinary, "", false},
		{launched, "alice", true}, {launched, "admin", true}, {launched, "bob", false}, {launched, "", false},
	} {
		if got := c.s.IsParty(c.who); got != c.want {
			t.Errorf("IsParty(%q) of %+v = %v", c.who, c.s, got)
		}
	}
}
