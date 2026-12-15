package sshtunnel_test

import (
	"errors"
	"testing"

	"github.com/openbastion/openbastion/pkg/sshtunnel"
)

func TestPolicyNormalizedCanonicalizesAndRejectsDuplicates(t *testing.T) {
	got, err := (sshtunnel.Policy{Destinations: []sshtunnel.Destination{
		{Host: "DB.INTERNAL.", Port: 5432},
		{Host: "2001:0db8::1", Port: 443},
	}}).Normalized()
	if err != nil {
		t.Fatal(err)
	}
	if got.Destinations[0] != (sshtunnel.Destination{Host: "db.internal", Port: 5432}) ||
		got.Destinations[1] != (sshtunnel.Destination{Host: "2001:db8::1", Port: 443}) {
		t.Fatalf("normalized policy = %+v", got)
	}
	if _, err := (sshtunnel.Policy{Destinations: []sshtunnel.Destination{{Host: "DB.internal", Port: 5432}, {Host: "db.internal.", Port: 5432}}}).Normalized(); !errors.Is(err, sshtunnel.ErrInvalidPolicy) {
		t.Fatalf("duplicate destination accepted: %v", err)
	}
}

func TestPolicyRejectsUnboundedOrMalformedDestinations(t *testing.T) {
	for name, destination := range map[string]sshtunnel.Destination{
		"empty host": {Port: 22}, "URL": {Host: "tcp://db.internal", Port: 5432},
		"wildcard": {Host: "*.internal", Port: 5432}, "non-ASCII": {Host: "déb.internal", Port: 5432},
		"empty DNS label": {Host: "db..internal", Port: 5432}, "leading hyphen": {Host: "-db.internal", Port: 5432},
		"port zero": {Host: "db.internal", Port: 0}, "port overflow": {Host: "db.internal", Port: 65536},
		"path": {Host: "db.internal/path", Port: 5432},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := destination.Normalize(); !errors.Is(err, sshtunnel.ErrInvalidPolicy) {
				t.Fatalf("destination accepted: %v", err)
			}
		})
	}
	tooMany := sshtunnel.Policy{Destinations: make([]sshtunnel.Destination, sshtunnel.MaxDestinations+1)}
	for i := range tooMany.Destinations {
		tooMany.Destinations[i] = sshtunnel.Destination{Host: "db.internal", Port: i + 1}
	}
	if _, err := tooMany.Normalized(); !errors.Is(err, sshtunnel.ErrInvalidPolicy) {
		t.Fatalf("%d destinations accepted: %v", len(tooMany.Destinations), err)
	}
}

func TestPolicyAllowsOnlyExactNormalizedHostAndPort(t *testing.T) {
	p, err := (sshtunnel.Policy{Destinations: []sshtunnel.Destination{{Host: "db.internal", Port: 5432}}}).Normalized()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		host string
		port uint32
		want bool
	}{
		{"db.internal", 5432, true}, {"DB.INTERNAL.", 5432, true},
		{"db.internal", 5433, false}, {"other.internal", 5432, false},
		{"127.0.0.1", 5432, false}, {"db.internal", 0, false}, {"db.internal", 65536, false},
	} {
		if got := p.Allows(tc.host, tc.port); got != tc.want {
			t.Errorf("Allows(%q, %d) = %v, want %v", tc.host, tc.port, got, tc.want)
		}
	}
}

func TestPolicyDigestIsStableAcrossHostCaseAndEntryOrder(t *testing.T) {
	a := sshtunnel.Policy{Destinations: []sshtunnel.Destination{{Host: "DB.INTERNAL.", Port: 5432}, {Host: "cache.internal", Port: 6379}}}
	b := sshtunnel.Policy{Destinations: []sshtunnel.Destination{{Host: "CACHE.INTERNAL", Port: 6379}, {Host: "db.internal", Port: 5432}}}
	digestA, err := a.Digest()
	if err != nil {
		t.Fatal(err)
	}
	digestB, err := b.Digest()
	if err != nil {
		t.Fatal(err)
	}
	if digestA != digestB || len(digestA) != 64 {
		t.Fatalf("digest A=%q B=%q", digestA, digestB)
	}
	b.Destinations[0].Port++
	digestB, err = b.Digest()
	if err != nil {
		t.Fatal(err)
	}
	if digestA == digestB {
		t.Fatal("digest did not change when a destination port changed")
	}
}
