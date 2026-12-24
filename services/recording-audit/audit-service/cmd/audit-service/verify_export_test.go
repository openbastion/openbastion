package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

const exportedEvent = `{"schemaVersion":1,"kind":"event","export":"siem","sequence":7,"id":"evt_7","at":"2026-12-24T09:00:00Z","hash":"` +
	testKey + `","previousHash":"` + testKey + `"}`

// The verifier refuses what it cannot verify, reports nothing as linked then, and never repeats the
// address of the database (ADR-0227 §13).
func TestVerifyExport_RefusesWithoutWhatItNeeds(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "lines.ndjson")
	if err := os.WriteFile(good, []byte(exportedEvent), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		env          map[string]string
		file, export string
		want         string
	}{
		"no file":         {nil, "", "", "--file is required"},
		"a relative path": {nil, "lines.ndjson", "", "absolute path"},
		"a missing file":  {nil, filepath.Join(dir, "nope"), "", "no such file"},
		"another series":  {nil, good, "other", "no exported line to verify"},
		"no database":     {map[string]string{"DATABASE_URL": "postgres://u:secret-value@127.0.0.1:1/x?sslmode=disable"}, good, "", "DATABASE_URL"},
	} {
		t.Run(name, func(t *testing.T) {
			var out bytes.Buffer
			cmd := &cobra.Command{}
			cmd.SetContext(t.Context())
			cmd.SetOut(&out)
			err := verifyExport(cmd, env(c.env), c.file, c.export)
			if err == nil || !strings.Contains(err.Error(), c.want) || strings.Contains(err.Error(), "secret-value") || out.Len() != 0 {
				t.Fatalf("got %v / %q, want a refusal saying %q", err, out.String(), c.want)
			}
		})
	}
}

func TestVerifyExport_ReadsStandardInput_AndSaysWhatItCouldNotSee(t *testing.T) {
	var out bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetContext(t.Context())
	cmd.SetIn(strings.NewReader(exportedEvent))
	cmd.SetOut(&out)
	if err := verifyExport(cmd, env(nil), "-", ""); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`linked: export "siem", lines 7 to 7`, "WARNING: lines 1 to 6 are not there", "WARNING: no heartbeat", "database: NOT compared"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("%q is not in:\n%s", want, out.String())
		}
	}
	if strings.Contains(out.String(), "verified") {
		t.Errorf("it says the chain is verified, without its key:\n%s", out.String())
	}
}
