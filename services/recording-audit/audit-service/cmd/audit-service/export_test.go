package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestExportConfig_IsAllOrNothing(t *testing.T) {
	token := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(token, []byte("a-token-of-this-service"), 0o600); err != nil {
		t.Fatal(err)
	}
	full := map[string]string{"AUDIT_EXPORT_URL": "https://siem.test/in", "AUDIT_EXPORT_NAME": "siem", "AUDIT_EXPORT_TOKEN_FILE": token, "DATABASE_URL": "postgres://x"}
	with := func(change map[string]string) func(string) string {
		return func(k string) string {
			if v, ok := change[k]; ok {
				return v
			}
			return full[k]
		}
	}
	for start, oldest := range map[string]bool{"": false, "now": false, "oldest": true} {
		c, err := exportConfigFrom(with(map[string]string{"AUDIT_EXPORT_START": start}))
		if err != nil || c == nil || c.name != "siem" || c.fromOldest != oldest || c.sink.Where() != "https://siem.test" {
			t.Fatalf("%q: %+v, %v", start, c, err)
		}
	}
	for name, change := range map[string]map[string]string{
		"no URL":        {"AUDIT_EXPORT_URL": ""},
		"no name":       {"AUDIT_EXPORT_NAME": ""},
		"no identity":   {"AUDIT_EXPORT_TOKEN_FILE": ""},
		"no database":   {"DATABASE_URL": ""},
		"a bad URL":     {"AUDIT_EXPORT_URL": "http://siem.test"},
		"a bad name":    {"AUDIT_EXPORT_NAME": "SIEM 1"},
		"a long name":   {"AUDIT_EXPORT_NAME": strings.Repeat("a", 33)},
		"another start": {"AUDIT_EXPORT_START": "yesterday"},
	} {
		if c, err := exportConfigFrom(with(change)); err == nil {
			t.Errorf("%s: accepted: %+v", name, c)
		}
	}
	// One variable alone is a mistake, never "no export".
	for _, k := range []string{"AUDIT_EXPORT_URL", "AUDIT_EXPORT_NAME", "AUDIT_EXPORT_START", "AUDIT_EXPORT_CA_FILE", "AUDIT_EXPORT_CERT_FILE", "AUDIT_EXPORT_KEY_FILE", "AUDIT_EXPORT_TOKEN_FILE"} {
		if _, err := exportConfigFrom(func(q string) string {
			if q == k {
				return "x"
			}
			return ""
		}); err == nil {
			t.Errorf("%s alone: accepted", k)
		}
	}
	if c, err := exportConfigFrom(func(k string) string { return map[string]string{"DATABASE_URL": "postgres://x"}[k] }); c != nil || err != nil {
		t.Fatalf("%+v, %v", c, err)
	}
}
