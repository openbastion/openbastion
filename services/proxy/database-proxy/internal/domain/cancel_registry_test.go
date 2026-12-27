package domain

import (
	"errors"
	"net/netip"
	"testing"
)

func TestCancelRegistry_StopsItsOwnConnectionFromItsOwnAddressOnly(t *testing.T) {
	r := NewCancelRegistry()
	here, elsewhere := netip.MustParseAddr("192.0.2.10"), netip.MustParseAddr("192.0.2.11")
	var first, second int
	key, remove, err := r.Register(here, func() { first++ })
	if err != nil || key.ProcessID == 0 || key.SecretKey == 0 {
		t.Fatal(key, err)
	}
	other, _, err := r.Register(here, func() { second++ })
	if err != nil || other == key {
		t.Fatal(other, err)
	}
	for _, refused := range []struct {
		key  CancelKey
		from netip.Addr
	}{{key, elsewhere}, {CancelKey{key.ProcessID, key.SecretKey ^ 1}, here}, {CancelKey{key.ProcessID ^ 1, key.SecretKey}, here}, {CancelKey{}, here}} {
		if err := r.Cancel(refused.key, refused.from); !errors.Is(err, ErrInvalidCancelRequest) {
			t.Errorf("%v from %s: %v", refused.key, refused.from, err)
		}
	}
	// A listener on [::] sees an IPv4 client in its IPv6 form.
	if err := r.Cancel(key, netip.MustParseAddr("::ffff:192.0.2.10")); err != nil || first != 1 || second != 0 {
		t.Fatalf("%v, first %d, second %d", err, first, second)
	}
	remove()
	if err := r.Cancel(key, here); err == nil || first != 1 {
		t.Fatal("the key of a connection that ended still works")
	}
}

func TestCancelRegistry_IsBounded(t *testing.T) {
	r := NewCancelRegistry()
	here := netip.MustParseAddr("::1")
	for range MaxConnectionsHardLimit {
		if _, _, err := r.Register(here, func() {}); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := r.Register(here, func() {}); !errors.Is(err, ErrCancelRegistryCapacity) {
		t.Fatal(err)
	}
	if _, _, err := r.Register(netip.Addr{}, func() {}); !errors.Is(err, ErrInvalidCancelRequest) {
		t.Fatal(err)
	}
}
