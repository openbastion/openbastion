package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

const testKey = "000102030405060708090a0b0c0d0e0f101112131415161718191a1b1c1d1e1f"

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

// The verifier refuses before reading anything when it lacks what it needs, never repeats a key,
// and never creates the anchor file it was pointed at (ADR-0192: read-only).
func TestVerifyArchive_RefusesWithoutWhatItNeeds_AndWritesNothing(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "anchors.jsonl")
	for name, c := range map[string]struct {
		env           map[string]string
		anchors, arch string
		want          string
	}{
		"no flags":          {map[string]string{"AUDIT_CHAIN_KEY_HEX": testKey}, "", "", "--anchors and --dir are required"},
		"no key":            {nil, missing, dir, "AUDIT_CHAIN_KEY_HEX is required"},
		"a malformed key":   {map[string]string{"AUDIT_CHAIN_KEY_HEX": "not-hex-secret-value"}, missing, dir, "AUDIT_CHAIN_KEY_HEX"},
		"a relative path":   {map[string]string{"AUDIT_CHAIN_KEY_HEX": testKey}, "anchors.jsonl", dir, "absolute path"},
		"no anchor file":    {map[string]string{"AUDIT_CHAIN_KEY_HEX": testKey}, missing, dir, "the anchor file is gone"},
		"no archive folder": {map[string]string{"AUDIT_CHAIN_KEY_HEX": testKey}, writeEmpty(t, dir), filepath.Join(dir, "nope"), "archive directory does not exist"},
		"no checkpoint":     {map[string]string{"AUDIT_CHAIN_KEY_HEX": testKey}, writeEmpty(t, dir), dir, "holds no checkpoint"},
	} {
		t.Run(name, func(t *testing.T) {
			var out bytes.Buffer
			err := verifyArchives(&cobra.Command{}, &out, env(c.env), c.anchors, c.arch, "")
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("got %v, want a refusal saying %q", err, c.want)
			}
			if strings.Contains(err.Error(), "not-hex-secret-value") || out.Len() != 0 {
				t.Fatalf("the refusal repeated the key, or reported something verified: %v / %q", err, out.String())
			}
		})
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatalf("the verifier created the anchor file it was pointed at: %v", err)
	}
}

func writeEmpty(t *testing.T, dir string) string {
	t.Helper()
	p := filepath.Join(dir, "empty-anchors.jsonl")
	if err := os.WriteFile(p, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}
