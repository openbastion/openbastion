package main

import (
	"strings"
	"testing"
	"time"
)

func TestSettings_TheTimeLeftToTheTunnels(t *testing.T) {
	read := func(seconds string) (settings, error) {
		return settingsFrom(func(name string) string {
			return map[string]string{"AGENT_PUBLIC_ENDPOINT": "agents.test:443", "PROXY_DRAIN_SECONDS": seconds}[name]
		}, func() (string, error) { return "host", nil })
	}
	for seconds, want := range map[string]time.Duration{"": 0, "0": 0, "45": 45 * time.Second, "3600": time.Hour} {
		if s, err := read(seconds); err != nil || s.drain != want {
			t.Errorf("%q: %s, %v", seconds, s.drain, err)
		}
	}
	for _, seconds := range []string{"-1", "3601", "45s", "1.5"} {
		if _, err := read(seconds); err == nil || !strings.Contains(err.Error(), "PROXY_DRAIN_SECONDS") {
			t.Errorf("%q: %v", seconds, err)
		}
	}
}
