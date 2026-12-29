package main

import "testing"

func TestSettings_OffByDefault_AndAWrongValueStopsTheService(t *testing.T) {
	from := func(name, value string) (settings, error) {
		return settingsFrom(func(asked string) string {
			if asked == name {
				return value
			}
			return ""
		})
	}
	if s, err := from("", ""); err != nil || s.enabled || s.maxSessions != 100 || s.rate != 1<<20 {
		t.Fatalf("%+v %v", s, err)
	}
	if s, err := from("KUBERNETES_ENABLED", "true"); err != nil || !s.enabled {
		t.Fatalf("%+v %v", s, err)
	}
	if s, err := from("KUBERNETES_MAX_SESSIONS", "7"); err != nil || s.maxSessions != 7 {
		t.Fatalf("%+v %v", s, err)
	}
	for name, values := range map[string][]string{
		"KUBERNETES_ENABLED":                       {"1", "TRUE", "yes", " true"},
		"KUBERNETES_MAX_SESSIONS":                  {"0", "1001", "ten"},
		"KUBERNETES_TERMINAL_MAX_BYTES_PER_SECOND": {"0", "1", "fast"},
	} {
		for _, value := range values {
			if _, err := from(name, value); err == nil {
				t.Errorf("%s=%q was accepted", name, value)
			}
		}
	}
}
