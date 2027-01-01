package main

import (
	"strings"
	"testing"
)

func TestSettings_WhatIsWrittenWrongStopsTheService(t *testing.T) {
	with := func(name, value string) (settings, error) {
		in := map[string]string{"HOST_AGENT_PUBLIC_ENDPOINT": "hosts.test:443"}
		in[name] = value
		return settingsFrom(func(name string) string { return in[name] })
	}
	for value, want := range map[string]int{"": 30, "1": 1, "365": 365} {
		if s, err := with("HOST_TELEMETRY_RETENTION_DAYS", value); err != nil || s.days != want || s.agentListen != ":8444" {
			t.Errorf("%q: %+v, %v", value, s, err)
		}
	}
	for name, values := range map[string][]string{"HOST_TELEMETRY_RETENTION_DAYS": {"0", "366", "-1", "30d", " 3"}, "HOST_AGENT_PUBLIC_ENDPOINT": {"", "hosts.test", ":443", "hosts.test:0", "hosts.test:x"}, "HOST_AGENT_LISTEN": {"8444"}, "HOST_TELEMETRY_BASTION_ADDRESSES": {"bastion.example", "0.0.0.0/0"}} {
		for _, value := range values {
			if _, err := with(name, value); err == nil || !strings.Contains(err.Error(), name) {
				t.Errorf("%s=%q: %v", name, value, err)
			}
		}
	}
}
