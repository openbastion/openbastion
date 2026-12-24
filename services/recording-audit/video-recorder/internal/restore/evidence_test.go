package restore

import (
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// evidenceFindings are the reports an exercise must leave (issue #595) and what each one must say.
var evidenceFindings = map[string][]FindingCode{
	"report-valid.json":                              nil,
	"report-missing-s3-version.json":                 {FindingMissingVersion},
	"report-ciphertext-digest-mismatch.json":         {FindingManifestMismatch, FindingDigestMismatch},
	"report-missing-audit-checkpoint.json":           {FindingCheckpointMissing},
	"report-historical-transit-key-unavailable.json": {FindingKeyUnavailable},
	"report-damaged-object.json":                     {FindingMissingVersion, FindingDigestMismatch},
}

// TestRestoreEvidence_ReportsAndManifestsAreSignedAndSayWhatTheScenarioMust reads again the evidence of
// the ADR-0221 exercises: those in the repository, or the one of RESTORE_EVIDENCE_DIR. The public keys
// stand beside the reports: this detects a file changed afterwards, not a folder forged as a whole.
func TestRestoreEvidence_ReportsAndManifestsAreSignedAndSayWhatTheScenarioMust(t *testing.T) {
	dirs := []string{os.Getenv("RESTORE_EVIDENCE_DIR")}
	if dirs[0] == "" {
		found, err := filepath.Glob("../../../../../docs/deployment/evidence/adr-0221/*/exercise.json")
		if err != nil {
			t.Fatal(err)
		}
		if len(found) == 0 {
			t.Skip("no evidence of an exercise in the repository yet")
		}
		dirs = nil
		for _, f := range found {
			dirs = append(dirs, filepath.Dir(f))
		}
	}
	for _, dir := range dirs {
		for name, codes := range evidenceFindings {
			key := "report.pub.hex"
			if name == "report-damaged-object.json" {
				key = "report-damaged-object.pub.hex"
			}
			var report Report
			readEvidence(t, dir, name, &report)
			if err := report.Verify(evidenceKey(t, dir, key)); err != nil {
				t.Errorf("%s/%s: %v", dir, name, err)
			}
			if report.Valid != (len(codes) == 0) || (len(codes) > 0 && !reportHasOneOf(report, codes)) {
				t.Errorf("%s/%s: valid=%v, findings %+v; want one of %v", dir, name, report.Valid, report.Findings, codes)
			}
			report.CheckedObjects++
			if report.Verify(evidenceKey(t, dir, key)) == nil {
				t.Errorf("%s/%s: a changed report keeps a valid signature", dir, name)
			}
		}
		manifests, err := filepath.Glob(filepath.Join(dir, "manifest*.json"))
		if err != nil || len(manifests) != 5 {
			t.Errorf("%s: %d manifests, want the backup's and the four negative ones (%v)", dir, len(manifests), err)
		}
		for _, path := range manifests {
			key := "negative-manifests.pub.hex"
			if filepath.Base(path) == "manifest.json" {
				key = "manifest.pub.hex"
			}
			var manifest Manifest
			readEvidence(t, dir, filepath.Base(path), &manifest)
			if err := manifest.Verify(evidenceKey(t, dir, key)); err != nil {
				t.Errorf("%s: %v", path, err)
			}
		}
	}
}

func reportHasOneOf(r Report, codes []FindingCode) bool {
	for _, f := range r.Findings {
		for _, code := range codes {
			if f.Code == code {
				return true
			}
		}
	}
	return false
}

func readEvidence(t *testing.T, dir, name string, into any) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, into); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
}

func evidenceKey(t *testing.T, dir, name string) ed25519.PublicKey {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	key, err := hex.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil || len(key) != ed25519.PublicKeySize {
		t.Fatalf("%s is not an Ed25519 public key: %v", name, err)
	}
	return key
}
