package main

import (
	"fmt"
	"testing"
	"time"
)

func TestSettings_AWrongValueStopsTheService(t *testing.T) {
	with := func(pairs ...string) (settings, error) {
		values := map[string]string{"TARGET_DISCOVERY_NAMESPACES": "billing,shop"}
		for i := 0; i < len(pairs); i += 2 {
			values[pairs[i]] = pairs[i+1]
		}
		return settingsFrom(func(name string) string { return values[name] })
	}
	s, err := with()
	if err != nil || fmt.Sprint(s.namespaces) != "[billing shop]" || s.every != 30*time.Second || s.cluster.URL != "https://kubernetes.default.svc" {
		t.Fatalf("%+v %v", s, err)
	}
	if s, err = with("TARGET_DISCOVERY_INTERVAL_SECONDS", "5"); err != nil || s.every != 5*time.Second {
		t.Fatalf("%+v %v", s, err)
	}
	for _, bad := range [][]string{
		{"TARGET_DISCOVERY_NAMESPACES", ""}, {"TARGET_DISCOVERY_NAMESPACES", "*"}, {"TARGET_DISCOVERY_API_URL", "http://k:80"},
		{"TARGET_DISCOVERY_INTERVAL_SECONDS", "4"}, {"TARGET_DISCOVERY_INTERVAL_SECONDS", "3601"}, {"TARGET_DISCOVERY_INTERVAL_SECONDS", "1m"},
	} {
		if _, err := with(bad...); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
}
