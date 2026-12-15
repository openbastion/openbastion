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

func TestBrowserSSHSFTPRequiresExplicitOptInAndBrowserSSH(t *testing.T) {
	cases := []struct {
		name, value, terminalValue string
		want                       bool
		wantErr                    bool
	}{
		{name: "unset by default", value: "", terminalValue: "true", want: false},
		{name: "explicitly disabled", value: "false", terminalValue: "true", want: false},
		{name: "enabled with browser SSH", value: "true", terminalValue: "true", want: true},
		{name: "cannot bypass browser SSH", value: "true", terminalValue: "false", wantErr: true},
		{name: "invalid value", value: "yes", terminalValue: "true", wantErr: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := browserSSHSFTPEnabled(tc.value, tc.terminalValue)
			if (err != nil) != tc.wantErr {
				t.Fatalf("error=%v, wantErr=%v", err, tc.wantErr)
			}
			if err == nil && got != tc.want {
				t.Fatalf("enabled=%v, want %v", got, tc.want)
			}
		})
	}
}
