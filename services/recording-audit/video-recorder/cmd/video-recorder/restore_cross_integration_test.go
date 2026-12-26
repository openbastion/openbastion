package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/openbastion/openbastion/services/recording-audit/video-recorder/internal/restore"
)

// TestValidateRestoreAgainstIndependentBackupAndReplicationPoint is an opt-in disaster-recovery
// exercise. The target PostgreSQL database and S3 bucket must already have been restored
// independently from the backup IDs named by the signed manifest and RESTORE_* catalog values.
// The test never writes to either restored data store; its only writes are signed proof events
// to the independent Audit Service, as required by ADR-0221.
//
// RESTORE_EVIDENCE_DIR, an absolute path outside both restored systems, keeps what a reviewer needs:
// each signed report, the negative manifests and the public keys. No private key is ever written there.
func TestValidateRestoreAgainstIndependentBackupAndReplicationPoint(t *testing.T) {
	if os.Getenv("RESTORE_CROSS_INTEGRATION") != "1" {
		t.Skip("set RESTORE_CROSS_INTEGRATION=1 with a pre-restored PostgreSQL/S3 target to run the DR exercise")
	}
	manifestPath := strings.TrimSpace(os.Getenv("RESTORE_TEST_MANIFEST_FILE"))
	publicKeyPath := strings.TrimSpace(os.Getenv("RESTORE_TEST_MANIFEST_PUBLIC_KEY_FILE"))
	if manifestPath == "" || publicKeyPath == "" {
		t.Fatal("RESTORE_TEST_MANIFEST_FILE and RESTORE_TEST_MANIFEST_PUBLIC_KEY_FILE are required")
	}
	for _, name := range []string{
		"RESTORE_DATABASE_URL", "S3_ENDPOINT", "S3_BUCKET", "S3_RESTORE_ACCESS_KEY", "S3_RESTORE_SECRET_KEY",
		"AUDIT_URL", "TRANSIT_TOKEN_FILE",
		"RESTORE_POSTGRES_BACKUP_ID", "RESTORE_POSTGRES_SYSTEM_ID", "RESTORE_POSTGRES_WAL_START",
		"RESTORE_POSTGRES_WAL_END", "RESTORE_POSTGRES_SCHEMA_VERSION", "RESTORE_OBJECT_PROVIDER",
		"RESTORE_OBJECT_BUCKET", "RESTORE_OBJECT_BACKUP_ID", "RESTORE_OBJECT_REPLICATION_POINT",
		"TRANSIT_ADDR", "TRANSIT_KEY", "RESTORE_REPORT_SIGNING_KEY_ID",
	} {
		if strings.TrimSpace(os.Getenv(name)) == "" {
			t.Fatalf("%s is required for the independent restore exercise", name)
		}
	}

	manifestBytes, err := readBoundedFile(manifestPath, maxRestoreManifestBytes)
	if err != nil {
		t.Fatalf("read signed backup manifest: %v", err)
	}
	var base restore.Manifest
	if err := json.Unmarshal(manifestBytes, &base); err != nil {
		t.Fatalf("decode signed backup manifest: %v", err)
	}
	publicKeyBytes, err := readHexKeyFile(publicKeyPath, false)
	if err != nil {
		t.Fatalf("read independent manifest public key: %v", err)
	}
	if len(publicKeyBytes) != ed25519.PublicKeySize {
		t.Fatal("manifest public key must contain exactly 32 bytes")
	}
	if err := base.Verify(ed25519.PublicKey(publicKeyBytes)); err != nil {
		t.Fatalf("the independent backup manifest is not validly signed: %v", err)
	}
	if len(base.Objects) == 0 || len(base.ExternalProofs) == 0 || len(base.KeyVersions) == 0 {
		t.Fatal("the cross-restore fixture must contain object, checkpoint and historical-key inventories")
	}

	reportPublic, reportPrivate, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	temp := t.TempDir()
	reportKeyPath := filepath.Join(temp, "report-signing.key.hex")
	if err := os.WriteFile(reportKeyPath, []byte(hex.EncodeToString(reportPrivate)), 0o600); err != nil {
		t.Fatal(err)
	}

	evidenceDir := strings.TrimSpace(os.Getenv("RESTORE_EVIDENCE_DIR"))
	if evidenceDir != "" && !filepath.IsAbs(evidenceDir) {
		t.Fatal("RESTORE_EVIDENCE_DIR must be an absolute path: go test runs in the package's directory")
	}
	keep := func(name string, content []byte) {
		t.Helper()
		if evidenceDir == "" {
			return
		}
		if err := os.WriteFile(filepath.Join(evidenceDir, name), content, 0o644); err != nil {
			t.Fatalf("keep %s: %v", name, err)
		}
	}
	keep("report.pub.hex", []byte(hex.EncodeToString(reportPublic)+"\n"))

	run := func(name string, manifest restore.Manifest, manifestPublicKey []byte, wantFinding restore.FindingCode) {
		t.Helper()
		path := filepath.Join(temp, name+".manifest.json")
		payload, err := json.Marshal(manifest)
		if err != nil {
			t.Fatalf("%s: encode manifest: %v", name, err)
		}
		if err := os.WriteFile(path, payload, 0o600); err != nil {
			t.Fatalf("%s: write manifest: %v", name, err)
		}
		pubPath := filepath.Join(temp, name+".manifest.pub.hex")
		if err := os.WriteFile(pubPath, []byte(hex.EncodeToString(manifestPublicKey)), 0o600); err != nil {
			t.Fatalf("%s: write manifest public key: %v", name, err)
		}
		var output bytes.Buffer
		err = runValidateRestore(context.Background(), &output, path, pubPath, reportKeyPath)
		var report restore.Report
		if decodeErr := json.Unmarshal(output.Bytes(), &report); decodeErr != nil {
			t.Fatalf("%s: decode signed validation report (run error %v): %v; output=%q", name, err, decodeErr, output.String())
		}
		if verifyErr := report.Verify(reportPublic); verifyErr != nil {
			t.Fatalf("%s: report signature is invalid: %v", name, verifyErr)
		}
		keep("report-"+name+".json", output.Bytes())
		if wantFinding == "" {
			if err != nil || !report.Valid || len(report.KeyProofs) == 0 {
				t.Fatalf("%s: valid independent restore rejected: err=%v report=%+v", name, err, report)
			}
			for _, proof := range report.KeyProofs {
				if proof.AuditEventID == "" {
					t.Fatalf("%s: key proof has no Audit Service event ID: %+v", name, proof)
				}
			}
			return
		}
		if err == nil || report.Valid {
			t.Fatalf("%s: invalid restore unexpectedly passed: err=%v report=%+v", name, err, report)
		}
		for _, finding := range report.Findings {
			if finding.Code == wantFinding {
				return
			}
		}
		t.Fatalf("%s: expected finding %q, got %+v", name, wantFinding, report.Findings)
	}

	// Positive control: the externally signed manifest must match the independent backup catalog,
	// the restored PostgreSQL target, exact S3 versions, Audit checkpoints and Transit DEKs.
	run("valid", base, ed25519.PublicKey(publicKeyBytes), "")

	testPublic, testPrivate, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	keep("negative-manifests.pub.hex", []byte(hex.EncodeToString(testPublic)+"\n"))
	clone := func() restore.Manifest {
		raw, marshalErr := json.Marshal(base)
		if marshalErr != nil {
			t.Fatal(marshalErr)
		}
		var copy restore.Manifest
		if unmarshalErr := json.Unmarshal(raw, &copy); unmarshalErr != nil {
			t.Fatal(unmarshalErr)
		}
		return copy
	}
	signNegative := func(name string, manifest restore.Manifest, finding restore.FindingCode) {
		t.Helper()
		manifest.ManifestID = fmt.Sprintf("%s-%s", base.ManifestID, name)
		if err := manifest.Sign("restore-dr-negative-test", testPrivate); err != nil {
			t.Fatalf("%s: sign negative manifest: %v", name, err)
		}
		payload, err := json.Marshal(manifest)
		if err != nil {
			t.Fatalf("%s: encode negative manifest: %v", name, err)
		}
		keep("manifest-"+name+".json", payload)
		run(name, manifest, testPublic, finding)
	}

	missingVersion := clone()
	missingVersion.Objects[0].VersionID = "adr0221-deliberately-absent-version"
	signNegative("missing-s3-version", missingVersion, restore.FindingMissingVersion)

	digestMismatch := clone()
	digestMismatch.Objects[0].SHA256Ciphertext = strings.Repeat("f", 64)
	signNegative("ciphertext-digest-mismatch", digestMismatch, restore.FindingManifestMismatch)

	checkpointMissing := clone()
	checkpointMissing.ExternalProofs[0].SessionID = "adr0221-deliberately-missing-checkpoint"
	signNegative("missing-audit-checkpoint", checkpointMissing, restore.FindingCheckpointMissing)

	historicalKeyUnavailable := clone()
	historicalKeyUnavailable.KeyVersions[0].Version = "18446744073709551615"
	signNegative("historical-transit-key-unavailable", historicalKeyUnavailable, restore.FindingKeyUnavailable)
}
