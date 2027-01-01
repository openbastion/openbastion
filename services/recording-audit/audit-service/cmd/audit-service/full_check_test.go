package main

import (
	"testing"
	"time"
)

func TestParseFullCheck_RefusesWhatIsOutOfBounds(t *testing.T) {
	for value, want := range map[string]time.Duration{"": 5 * time.Minute, "60": time.Minute, "3600": time.Hour} {
		if got, err := parseFullCheck(value); err != nil || got != want {
			t.Errorf("%q: %v, %v", value, got, err)
		}
	}
	for _, value := range []string{"59", "3601", "0", "-60", "5m", " 300", "99999999999999999999"} {
		if got, err := parseFullCheck(value); err == nil {
			t.Errorf("%q was accepted: %v", value, got)
		}
	}
}
