package main

import "testing"

func TestAllowInMemoryWebSSHTerminalRequiresExplicitNonProductionMode(t *testing.T) {
	cases := []struct {
		environment, store string
		want               bool
	}{
		{"test", "memory", true},
		{"development", "memory", true},
		{"production", "memory", false},
		{"test", "redis", false},
		{"", "memory", false},
		{"development", "", false},
	}
	for _, tc := range cases {
		if got := allowInMemoryWebSSHTerminal(tc.environment, tc.store); got != tc.want {
			t.Errorf("allowInMemoryWebSSHTerminal(%q, %q)=%v, want %v", tc.environment, tc.store, got, tc.want)
		}
	}
}
