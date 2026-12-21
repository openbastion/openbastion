package restore

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"strings"
	"testing"
	"time"
)

type inventoryFake struct{ items []InventoryObject }

func (f inventoryFake) ListObjectVersions(context.Context, int) ([]InventoryObject, error) {
	return f.items, nil
}

type objectsFake map[string][]byte

func (f objectsFake) ReadVersion(_ context.Context, k, v string) ([]byte, error) {
	b, ok := f[k+"\x00"+v]
	if !ok {
		return nil, errors.New("missing")
	}
	return b, nil
}

type catalogFake struct {
	refs   map[string]string
	legacy []LegacyReference
}

func (f catalogFake) ReferencedVersions(context.Context) (map[string]string, []LegacyReference, error) {
	return f.refs, f.legacy, nil
}

type proofFake struct{ err error }

func (f proofFake) VerifyProof(context.Context, ExternalProof) error { return f.err }

type keyFake struct{ err error }

func (f keyFake) VerifyKeyVersion(context.Context, KeyVersion) error { return f.err }
func (f keyFake) VerifyWrappedKey(_ context.Context, version KeyVersion, wrapped WrappedKey) error {
	if f.err != nil {
		return f.err
	}
	if !strings.HasPrefix(string(wrapped.Ciphertext), "vault:v"+version.Version+":") {
		return errors.New("wrapped key uses another historical version")
	}
	return nil
}

type keyProofAuditFake struct{ err error }

func (f keyProofAuditFake) RecordKeyProof(_ context.Context, manifestID string, wrapped WrappedKey, version KeyVersion) (string, error) {
	if f.err != nil {
		return "", f.err
	}
	if manifestID == "" || wrapped.SessionID == "" || wrapped.KeyID != version.KeyID || version.Version == "" {
		return "", errors.New("invalid key proof audit coordinates")
	}
	return "audit-key-proof-" + wrapped.SessionID + "-v" + version.Version, nil
}

type wrappedKeyFake []WrappedKey

func (f wrappedKeyFake) WrappedKeys(context.Context) ([]WrappedKey, error) {
	return []WrappedKey(f), nil
}
func fixtureWrappedKeys() wrappedKeyFake {
	return wrappedKeyFake{{SessionID: "session-1", KeyID: "transit:transit/video-dek", Ciphertext: []byte("vault:v4:opaque")}}
}

type intentFake struct {
	items []IntentSnapshot
	err   error
}

func (f intentFake) ListRestoreIntents(context.Context) ([]IntentSnapshot, error) {
	return f.items, f.err
}

type backupFake struct{ err error }

func (f backupFake) VerifyPostgreSQLBackup(context.Context, PostgreSQLBackup) error { return f.err }
func (f backupFake) VerifyObjectBackup(context.Context, ObjectBackup) error         { return f.err }
func TestValidatorAcceptsExactRestoredVersion(t *testing.T) {
	data := []byte("ciphertext-only")
	sum := sha256.Sum256(data)
	digest := hex.EncodeToString(sum[:])
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	m := Manifest{SchemaVersion: ManifestSchemaVersion, ManifestID: "m1", CreatedAt: time.Now().UTC(), CreatedBy: "test", PostgreSQL: PostgreSQLBackup{BackupID: "pg", SystemID: "sys", WALStart: "1", WALEnd: "2", SchemaVersion: "007"}, ObjectStore: ObjectBackup{Provider: "s3", Bucket: "worm", BackupID: "s3", ReplicationPoint: "2026-12-21T11:59:00Z"}, ExternalProofs: []ExternalProof{{Kind: "video-checkpoint", Reference: "audit-event-1", SessionID: "session-1", LastSequence: 1, Digest: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}}, KeyVersions: []KeyVersion{{Provider: "transit", KeyID: "transit:transit/video-dek", Version: "4"}}, Objects: []ObjectVersion{{ObjectKey: "k", VersionID: "v", SHA256Ciphertext: digest, Size: int64(len(data))}}}
	if err := m.Sign("test-key", priv); err != nil {
		t.Fatal(err)
	}
	v := Validator{Inventory: inventoryFake{items: []InventoryObject{{ObjectKey: "k", VersionID: "v", Size: int64(len(data))}, {ObjectKey: "orphan", VersionID: "v2", Size: 9}}}, Objects: objectsFake{"k\x00v": data}, Catalog: catalogFake{refs: map[string]string{"k\x00v": digest}}, Proofs: proofFake{}, Keys: keyFake{}, KeyCatalog: fixtureWrappedKeys(), KeyProofAuditor: keyProofAuditFake{}, Intents: intentFake{items: []IntentSnapshot{{
		IntentID: "abandoned-1", SessionID: "session-1", ObjectKey: "old-object",
		SHA256Ciphertext: digest, Status: "abandoned", CreatedAt: time.Now().Add(-24 * time.Hour),
	}}}, Backups: backupFake{}}
	r, err := v.Validate(context.Background(), m, pub)
	if err != nil {
		t.Fatal(err)
	}
	if !r.Valid {
		t.Fatalf("expected valid: %+v", r)
	}
	if len(r.KeyProofs) != 1 || r.KeyProofs[0].AuditEventID == "" {
		t.Fatalf("signed report omitted its durable key proof event: %+v", r.KeyProofs)
	}
	if len(r.OrphanVersions) != 1 || r.OrphanVersions[0].ObjectKey != "orphan" {
		t.Fatalf("orphan version was not reported: %+v", r.OrphanVersions)
	}
	if len(r.AbandonedIntents) != 1 || r.AbandonedIntents[0].IntentID != "abandoned-1" {
		t.Fatalf("abandoned intent was not reported separately: %+v", r.AbandonedIntents)
	}
}
func TestValidatorFailsClosedOnMissingAndDigestMismatch(t *testing.T) {
	data := []byte("not-the-expected-ciphertext")
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	m := Manifest{SchemaVersion: ManifestSchemaVersion, ManifestID: "m2", CreatedAt: time.Now().UTC(), CreatedBy: "test", PostgreSQL: PostgreSQLBackup{BackupID: "pg", SystemID: "sys", WALStart: "1", WALEnd: "2", SchemaVersion: "007"}, ObjectStore: ObjectBackup{Provider: "s3", Bucket: "worm", BackupID: "s3", ReplicationPoint: "2026-12-21T11:59:00Z"}, ExternalProofs: []ExternalProof{{Kind: "video-checkpoint", Reference: "audit-event-1", SessionID: "session-1", LastSequence: 1, Digest: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}}, KeyVersions: []KeyVersion{{Provider: "transit", KeyID: "transit:transit/video-dek", Version: "4"}}, Objects: []ObjectVersion{{ObjectKey: "k", VersionID: "v", SHA256Ciphertext: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Size: int64(len(data))}}}
	if err := m.Sign("test-key", priv); err != nil {
		t.Fatal(err)
	}
	v := Validator{Inventory: inventoryFake{items: []InventoryObject{{ObjectKey: "k", VersionID: "v", Size: int64(len(data))}}}, Objects: objectsFake{"k\x00v": data}, Catalog: catalogFake{refs: map[string]string{"k\x00v": m.Objects[0].SHA256Ciphertext}}, Proofs: proofFake{}, Keys: keyFake{}, KeyCatalog: fixtureWrappedKeys(), KeyProofAuditor: keyProofAuditFake{}, Intents: intentFake{}, Backups: backupFake{}}
	r, err := v.Validate(context.Background(), m, pub)
	if err != nil {
		t.Fatal(err)
	}
	if r.Valid || len(r.Findings) == 0 || r.Findings[0].Code != FindingDigestMismatch {
		t.Fatalf("expected digest mismatch: %+v", r)
	}
}
func TestValidatorReportsLegacyAsUnverified(t *testing.T) {
	data := []byte("legacy-ciphertext")
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	m := Manifest{SchemaVersion: ManifestSchemaVersion, ManifestID: "m3", CreatedAt: time.Now().UTC(), CreatedBy: "test", PostgreSQL: PostgreSQLBackup{BackupID: "pg", SystemID: "sys", WALStart: "1", WALEnd: "2", SchemaVersion: "007"}, ObjectStore: ObjectBackup{Provider: "s3", Bucket: "worm", BackupID: "s3", ReplicationPoint: "2026-12-21T11:59:00Z"}, ExternalProofs: []ExternalProof{{Kind: "video-checkpoint", Reference: "audit-event-1", SessionID: "session-1", LastSequence: 1, Digest: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}}, KeyVersions: []KeyVersion{{Provider: "transit", KeyID: "transit:transit/video-dek", Version: "4"}}, Objects: []ObjectVersion{{ObjectKey: "k", VersionID: "v", SHA256Ciphertext: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Size: int64(len(data))}}}
	if err := m.Sign("k", priv); err != nil {
		t.Fatal(err)
	}
	v := Validator{Inventory: inventoryFake{items: []InventoryObject{{ObjectKey: "k", VersionID: "v", Size: int64(len(data))}}}, Objects: objectsFake{"k\x00v": []byte{}}, Catalog: catalogFake{refs: map[string]string{"k\x00v": "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}, legacy: []LegacyReference{{ObjectKey: "legacy", SessionID: "s"}}}, Proofs: proofFake{}, Keys: keyFake{}, KeyCatalog: fixtureWrappedKeys(), KeyProofAuditor: keyProofAuditFake{}, Intents: intentFake{}, Backups: backupFake{}}
	r, e := v.Validate(context.Background(), m, pub)
	if e != nil {
		t.Fatal(e)
	}
	if r.Valid {
		t.Fatal("legacy reference was treated as verified")
	}
}

func TestReportSignatureDetectsTampering(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	report := Report{ManifestID: "restore-1", Valid: false, CheckedObjects: 2, Findings: []Finding{{Code: FindingDigestMismatch, ObjectKey: "k", VersionID: "v", Detail: "digest mismatch"}}}
	if err := report.Sign("restore-verifier", priv); err != nil {
		t.Fatal(err)
	}
	if err := report.Verify(pub); err != nil {
		t.Fatalf("verify report: %v", err)
	}
	report.Valid = true
	if !errors.Is(report.Verify(pub), ErrInvalidSignature) {
		t.Fatal("tampered report accepted")
	}
}

func TestValidatorReportsMissingCheckpointAndUnavailableKey(t *testing.T) {
	data := []byte("ciphertext-only")
	sum := sha256.Sum256(data)
	digest := hex.EncodeToString(sum[:])
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	m := Manifest{SchemaVersion: ManifestSchemaVersion, ManifestID: "m4", CreatedAt: time.Now().UTC(), CreatedBy: "test", PostgreSQL: PostgreSQLBackup{BackupID: "pg", SystemID: "sys", WALStart: "1", WALEnd: "2", SchemaVersion: "007"}, ObjectStore: ObjectBackup{Provider: "s3", Bucket: "worm", BackupID: "s3", ReplicationPoint: "point"}, ExternalProofs: []ExternalProof{{Kind: "video-checkpoint", Reference: "audit-event-1", SessionID: "session-1", LastSequence: 1, Digest: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}}, KeyVersions: []KeyVersion{{Provider: "transit", KeyID: "transit:transit/video-dek", Version: "4"}}, Objects: []ObjectVersion{{ObjectKey: "k", VersionID: "v", SHA256Ciphertext: digest, Size: int64(len(data))}}}
	if err := m.Sign("test-key", priv); err != nil {
		t.Fatal(err)
	}
	v := Validator{Inventory: inventoryFake{items: []InventoryObject{{ObjectKey: "k", VersionID: "v", Size: int64(len(data))}}}, Objects: objectsFake{"k\x00v": data}, Catalog: catalogFake{refs: map[string]string{"k\x00v": digest}}, Proofs: proofFake{err: ErrProofMissing}, Keys: keyFake{err: errors.New("key version unavailable")}, KeyCatalog: fixtureWrappedKeys(), KeyProofAuditor: keyProofAuditFake{}, Intents: intentFake{}, Backups: backupFake{}}
	report, err := v.Validate(context.Background(), m, pub)
	if err != nil {
		t.Fatal(err)
	}
	foundCheckpoint, foundKey := false, false
	for _, finding := range report.Findings {
		if finding.Code == FindingCheckpointMissing {
			foundCheckpoint = true
		}
		if finding.Code == FindingKeyUnavailable {
			foundKey = true
		}
	}
	if !foundCheckpoint || !foundKey || report.Valid {
		t.Fatalf("missing checkpoint/key did not fail closed: %+v", report)
	}
}

func TestValidatorRejectsBackupIdentityMismatch(t *testing.T) {
	data := []byte("ciphertext-only")
	sum := sha256.Sum256(data)
	digest := hex.EncodeToString(sum[:])
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	m := Manifest{SchemaVersion: ManifestSchemaVersion, ManifestID: "m5", CreatedAt: time.Now().UTC(), CreatedBy: "test", PostgreSQL: PostgreSQLBackup{BackupID: "pg", SystemID: "sys", WALStart: "1", WALEnd: "2", SchemaVersion: "007"}, ObjectStore: ObjectBackup{Provider: "s3", Bucket: "worm", BackupID: "s3", ReplicationPoint: "point"}, ExternalProofs: []ExternalProof{{Kind: "video-checkpoint", Reference: "audit-event-1", SessionID: "session-1", LastSequence: 1, Digest: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}}, KeyVersions: []KeyVersion{{Provider: "transit", KeyID: "transit:transit/video-dek", Version: "4"}}, Objects: []ObjectVersion{{ObjectKey: "k", VersionID: "v", SHA256Ciphertext: digest, Size: int64(len(data))}}}
	if err := m.Sign("test-key", priv); err != nil {
		t.Fatal(err)
	}
	v := Validator{Inventory: inventoryFake{items: []InventoryObject{{ObjectKey: "k", VersionID: "v", Size: int64(len(data))}}}, Objects: objectsFake{"k\x00v": data}, Catalog: catalogFake{refs: map[string]string{"k\x00v": digest}}, Proofs: proofFake{}, Keys: keyFake{}, KeyCatalog: fixtureWrappedKeys(), KeyProofAuditor: keyProofAuditFake{}, Intents: intentFake{}, Backups: backupFake{err: errors.New("wrong backup")}}
	report, err := v.Validate(context.Background(), m, pub)
	if err != nil {
		t.Fatal(err)
	}
	if report.Valid || len(report.Findings) == 0 || report.Findings[0].Code != FindingManifestMismatch {
		t.Fatalf("backup mismatch accepted: %+v", report)
	}
}

func TestReportSignatureIsIndependentOfFindingAndInventoryOrder(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	first := Report{
		ManifestID:     "restore-order",
		Valid:          false,
		CheckedObjects: 2,
		Findings: []Finding{
			{Code: FindingDigestMismatch, ObjectKey: "b", VersionID: "2", Detail: "digest"},
			{Code: FindingMissingVersion, ObjectKey: "a", VersionID: "1", Detail: "missing"},
		},
		OrphanVersions: []InventoryObject{
			{ObjectKey: "z", VersionID: "v2", Size: 2},
			{ObjectKey: "a", VersionID: "v1", Size: 1},
		},
		KeyProofs: []KeyProof{
			{SessionID: "session-b", KeyID: "transit:key", Version: "4", AuditEventID: "evt-b"},
			{SessionID: "session-a", KeyID: "transit:key", Version: "3", AuditEventID: "evt-a"},
		},
	}
	second := Report{
		ManifestID:     "restore-order",
		Valid:          false,
		CheckedObjects: 2,
		Findings: []Finding{
			{Code: FindingMissingVersion, ObjectKey: "a", VersionID: "1", Detail: "missing"},
			{Code: FindingDigestMismatch, ObjectKey: "b", VersionID: "2", Detail: "digest"},
		},
		OrphanVersions: []InventoryObject{
			{ObjectKey: "a", VersionID: "v1", Size: 1},
			{ObjectKey: "z", VersionID: "v2", Size: 2},
		},
		KeyProofs: []KeyProof{
			{SessionID: "session-a", KeyID: "transit:key", Version: "3", AuditEventID: "evt-a"},
			{SessionID: "session-b", KeyID: "transit:key", Version: "4", AuditEventID: "evt-b"},
		},
	}
	if err := first.Sign("restore-report", priv); err != nil {
		t.Fatal(err)
	}
	if err := second.Sign("restore-report", priv); err != nil {
		t.Fatal(err)
	}
	if first.Signature.Value != second.Signature.Value {
		t.Fatal("report signature changed when finding or inventory order changed")
	}
	if err := first.Verify(pub); err != nil {
		t.Fatalf("first report failed verification: %v", err)
	}
	if err := second.Verify(pub); err != nil {
		t.Fatalf("second report failed verification: %v", err)
	}
	first.KeyProofs[0].AuditEventID = "evt-tampered"
	if !errors.Is(first.Verify(pub), ErrInvalidSignature) {
		t.Fatal("tampered key-proof audit reference was accepted")
	}
}

func TestValidatorKeepsPendingIntentsFailClosedWithoutMutation(t *testing.T) {
	data := []byte("ciphertext-only")
	sum := sha256.Sum256(data)
	digest := hex.EncodeToString(sum[:])
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	manifest := Manifest{
		SchemaVersion: ManifestSchemaVersion, ManifestID: "pending-restore",
		CreatedAt: time.Now().UTC(), CreatedBy: "test",
		PostgreSQL:     PostgreSQLBackup{BackupID: "pg", SystemID: "sys", WALStart: "1", WALEnd: "2", SchemaVersion: "007"},
		ObjectStore:    ObjectBackup{Provider: "s3", Bucket: "worm", BackupID: "s3", ReplicationPoint: "point"},
		ExternalProofs: []ExternalProof{{Kind: "video-checkpoint", Reference: "audit-event-1", SessionID: "session-1", LastSequence: 1, Digest: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}},
		KeyVersions:    []KeyVersion{{Provider: "transit", KeyID: "transit:transit/video-dek", Version: "4"}},
		Objects:        []ObjectVersion{{ObjectKey: "k", VersionID: "v", SHA256Ciphertext: digest, Size: int64(len(data))}},
	}
	if err := manifest.Sign("test-key", priv); err != nil {
		t.Fatal(err)
	}
	base := Validator{
		Inventory: inventoryFake{items: []InventoryObject{{ObjectKey: "k", VersionID: "v", Size: int64(len(data))}}},
		Objects:   objectsFake{"k\x00v": data},
		Catalog:   catalogFake{refs: map[string]string{"k\x00v": digest}},
		Proofs:    proofFake{}, Keys: keyFake{}, KeyCatalog: fixtureWrappedKeys(), KeyProofAuditor: keyProofAuditFake{}, Backups: backupFake{},
		PendingGracePeriod: 10 * time.Minute,
	}
	base.Intents = intentFake{items: []IntentSnapshot{{
		IntentID: "pending-1", SessionID: "session-1", ObjectKey: "pending-key",
		SHA256Ciphertext: digest, Status: "pending", CreatedAt: time.Now().Add(-time.Minute),
	}}}
	report, err := base.Validate(context.Background(), manifest, pub)
	if err != nil {
		t.Fatal(err)
	}
	foundReplication := false
	for _, finding := range report.Findings {
		if finding.Code == FindingPendingReplication {
			foundReplication = true
		}
	}
	if !foundReplication || report.Valid {
		t.Fatalf("recent pending intent was not kept fail-closed: %+v", report)
	}

	base.Intents = intentFake{items: []IntentSnapshot{{
		IntentID: "pending-2", SessionID: "session-1", ObjectKey: "pending-key",
		SHA256Ciphertext: digest, Status: "pending", CreatedAt: time.Now().Add(-time.Hour),
	}}}
	report, err = base.Validate(context.Background(), manifest, pub)
	if err != nil {
		t.Fatal(err)
	}
	foundMissing := false
	for _, finding := range report.Findings {
		if finding.Code == FindingPendingObjectMissing {
			foundMissing = true
		}
	}
	if !foundMissing || report.Valid {
		t.Fatalf("expired pending intent was not reported without abandonment: %+v", report)
	}

	base.Intents = intentFake{items: []IntentSnapshot{{
		IntentID: "integrity-failed-1", SessionID: "session-1", ObjectKey: "failed-key",
		SHA256Ciphertext: digest, Status: "integrity_failed", CreatedAt: time.Now().Add(-time.Hour),
	}}}
	report, err = base.Validate(context.Background(), manifest, pub)
	if err != nil {
		t.Fatal(err)
	}
	foundIntegrityFailure := false
	for _, finding := range report.Findings {
		if finding.Code == FindingIntentIntegrityFailed {
			foundIntegrityFailure = true
		}
	}
	if !foundIntegrityFailure || report.Valid {
		t.Fatalf("integrity_failed intent did not block restore: %+v", report)
	}
}

func TestValidatorReportsDigestMatchingPendingIntentAsRecoverableButNotValid(t *testing.T) {
	data := []byte("pending-ciphertext")
	sum := sha256.Sum256(data)
	digest := hex.EncodeToString(sum[:])
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	manifest := Manifest{
		SchemaVersion: ManifestSchemaVersion, ManifestID: "pending-recoverable",
		CreatedAt: time.Now().UTC(), CreatedBy: "test",
		PostgreSQL:     PostgreSQLBackup{BackupID: "pg", SystemID: "sys", WALStart: "1", WALEnd: "2", SchemaVersion: "007"},
		ObjectStore:    ObjectBackup{Provider: "s3", Bucket: "worm", BackupID: "s3", ReplicationPoint: "point"},
		ExternalProofs: []ExternalProof{{Kind: "video-checkpoint", Reference: "audit-event-1", SessionID: "session-1", LastSequence: 1, Digest: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}},
		KeyVersions:    []KeyVersion{{Provider: "transit", KeyID: "transit:transit/video-dek", Version: "4"}},
		Objects:        []ObjectVersion{{ObjectKey: "k", VersionID: "v", SHA256Ciphertext: digest, Size: int64(len(data))}},
	}
	if err := manifest.Sign("test-key", priv); err != nil {
		t.Fatal(err)
	}
	validator := Validator{
		Inventory: inventoryFake{items: []InventoryObject{{ObjectKey: "k", VersionID: "v", Size: int64(len([]byte("ciphertext-only")))}, {ObjectKey: "pending-key", VersionID: "pending-version", Size: int64(len(data))}}},
		Objects:   objectsFake{"k\x00v": []byte("ciphertext-only"), "pending-key\x00pending-version": data},
		Catalog:   catalogFake{refs: map[string]string{"k\x00v": sha256Hex([]byte("ciphertext-only"))}},
		Proofs:    proofFake{}, Keys: keyFake{}, KeyCatalog: fixtureWrappedKeys(), KeyProofAuditor: keyProofAuditFake{}, Backups: backupFake{},
		Intents: intentFake{items: []IntentSnapshot{{IntentID: "pending-3", SessionID: "session-1", ObjectKey: "pending-key", SHA256Ciphertext: digest, Status: "pending", CreatedAt: time.Now()}}},
	}
	manifest.Objects[0].SHA256Ciphertext = sha256Hex([]byte("ciphertext-only"))
	manifest.Objects[0].Size = int64(len([]byte("ciphertext-only")))
	if err := manifest.Sign("test-key", priv); err != nil {
		t.Fatal(err)
	}
	report, err := validator.Validate(context.Background(), manifest, pub)
	if err != nil {
		t.Fatal(err)
	}
	foundRecoverable := false
	for _, finding := range report.Findings {
		if finding.Code == FindingPendingRecoverable {
			foundRecoverable = true
		}
	}
	if !foundRecoverable || report.Valid {
		t.Fatalf("recoverable pending intent incorrectly passed restore gate: %+v", report)
	}
}

func TestValidatorMatchesMultipleHistoricalVersionsOfSameTransitKey(t *testing.T) {
	data := []byte("ciphertext-only")
	digest := sha256Hex(data)
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	keyID := "transit:transit/video-dek"
	manifest := Manifest{
		SchemaVersion: ManifestSchemaVersion, ManifestID: "multiple-key-versions",
		CreatedAt: time.Now().UTC(), CreatedBy: "test",
		PostgreSQL:     PostgreSQLBackup{BackupID: "pg", SystemID: "sys", WALStart: "1", WALEnd: "2", SchemaVersion: "007"},
		ObjectStore:    ObjectBackup{Provider: "s3", Bucket: "worm", BackupID: "s3", ReplicationPoint: "point"},
		ExternalProofs: []ExternalProof{{Kind: "video-checkpoint", Reference: "audit", SessionID: "session-v3", LastSequence: 1, Digest: strings.Repeat("b", 64)}},
		KeyVersions:    []KeyVersion{{Provider: "transit", KeyID: keyID, Version: "3"}, {Provider: "transit", KeyID: keyID, Version: "4"}},
		Objects:        []ObjectVersion{{ObjectKey: "k", VersionID: "v", SHA256Ciphertext: digest, Size: int64(len(data))}},
	}
	if err := manifest.Sign("test", priv); err != nil {
		t.Fatal(err)
	}
	validator := Validator{
		Inventory: inventoryFake{items: []InventoryObject{{ObjectKey: "k", VersionID: "v", Size: int64(len(data))}}},
		Objects:   objectsFake{"k\x00v": data}, Catalog: catalogFake{refs: map[string]string{"k\x00v": digest}},
		Proofs: proofFake{}, Keys: keyFake{}, Backups: backupFake{}, Intents: intentFake{},
		KeyProofAuditor: keyProofAuditFake{}, KeyCatalog: wrappedKeyFake{
			{SessionID: "session-v3", KeyID: keyID, Ciphertext: []byte("vault:v3:wrapped-v3")},
			{SessionID: "session-v4", KeyID: keyID, Ciphertext: []byte("vault:v4:wrapped-v4")},
		},
	}
	report, err := validator.Validate(context.Background(), manifest, pub)
	if err != nil {
		t.Fatal(err)
	}
	if !report.Valid {
		t.Fatalf("both historical versions should be verified independently: %+v", report)
	}
}

func TestValidatorFailsClosedWhenHistoricalKeyProofCannotBeAudited(t *testing.T) {
	data := []byte("ciphertext-only")
	digest := sha256Hex(data)
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	manifest := Manifest{
		SchemaVersion: ManifestSchemaVersion, ManifestID: "audit-proof-unavailable",
		CreatedAt: time.Now().UTC(), CreatedBy: "test",
		PostgreSQL:     PostgreSQLBackup{BackupID: "pg", SystemID: "sys", WALStart: "1", WALEnd: "2", SchemaVersion: "007"},
		ObjectStore:    ObjectBackup{Provider: "s3", Bucket: "worm", BackupID: "s3", ReplicationPoint: "point"},
		ExternalProofs: []ExternalProof{{Kind: "video-checkpoint", Reference: "audit", SessionID: "session-1", LastSequence: 1, Digest: strings.Repeat("b", 64)}},
		KeyVersions:    []KeyVersion{{Provider: "transit", KeyID: "transit:transit/video-dek", Version: "4"}},
		Objects:        []ObjectVersion{{ObjectKey: "k", VersionID: "v", SHA256Ciphertext: digest, Size: int64(len(data))}},
	}
	if err := manifest.Sign("test", priv); err != nil {
		t.Fatal(err)
	}
	validator := Validator{
		Inventory: inventoryFake{items: []InventoryObject{{ObjectKey: "k", VersionID: "v", Size: int64(len(data))}}},
		Objects:   objectsFake{"k\x00v": data}, Catalog: catalogFake{refs: map[string]string{"k\x00v": digest}},
		Proofs: proofFake{}, Keys: keyFake{}, KeyCatalog: fixtureWrappedKeys(),
		KeyProofAuditor: keyProofAuditFake{err: errors.New("audit service unavailable")},
		Backups:         backupFake{}, Intents: intentFake{},
	}
	report, err := validator.Validate(context.Background(), manifest, pub)
	if err != nil {
		t.Fatal(err)
	}
	if report.Valid || len(report.KeyProofs) != 0 {
		t.Fatalf("restore passed without durable audit proof: %+v", report)
	}
	found := false
	for _, finding := range report.Findings {
		if finding.Code == FindingKeyUnavailable && strings.Contains(finding.Detail, "audit proof") {
			found = true
		}
	}
	if !found {
		t.Fatalf("missing fail-closed audit proof finding: %+v", report.Findings)
	}
}
