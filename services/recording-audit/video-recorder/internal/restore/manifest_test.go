package restore

import (
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"testing"
	"time"
)

func validManifest() Manifest {
	return Manifest{
		SchemaVersion: ManifestSchemaVersion,
		ManifestID:    "restore-2026-12-21-001",
		CreatedAt:     time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC),
		CreatedBy:     "backup-controller",
		PostgreSQL: PostgreSQLBackup{
			BackupID: "pg-001", SystemID: "system-1", WALStart: "0/100",
			WALEnd: "0/200", SchemaVersion: "007",
		},
		ObjectStore: ObjectBackup{
			Provider: "s3", Bucket: "recordings-worm", BackupID: "s3-001",
			ReplicationPoint: "2026-12-21T11:59:00Z",
		},
		Objects: []ObjectVersion{{
			ObjectKey: "recordings/a/1", VersionID: "v-1",
			SHA256Ciphertext: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
			Size:             128,
		}},
		ExternalProofs: []ExternalProof{{
			Kind: "video-checkpoint", Reference: "audit-event-a", SessionID: "session-a", LastSequence: 1,
			Digest: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb",
		}},
		KeyVersions: []KeyVersion{{Provider: "transit", KeyID: "transit:transit/video-dek", Version: "4"}},
	}
}

func TestManifestSignAndVerify(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	manifest := validManifest()
	if err := manifest.Sign("backup-signing-2026", priv); err != nil {
		t.Fatal(err)
	}
	if err := manifest.Verify(pub); err != nil {
		t.Fatalf("verify: %v", err)
	}
	manifest.Objects[0].VersionID = "v-2"
	if !errors.Is(manifest.Verify(pub), ErrInvalidSignature) {
		t.Fatal("tampered manifest accepted")
	}
}

func TestManifestRejectsDuplicateVersionAndInvalidDigest(t *testing.T) {
	manifest := validManifest()
	manifest.Objects = append(manifest.Objects, manifest.Objects[0])
	if !errors.Is(manifest.Validate(), ErrInvalidManifest) {
		t.Fatal("duplicate version accepted")
	}
	manifest = validManifest()
	manifest.Objects[0].SHA256Ciphertext = "invalid"
	if !errors.Is(manifest.Validate(), ErrInvalidManifest) {
		t.Fatal("invalid digest accepted")
	}
}

func TestManifestRequiresVersionIdentity(t *testing.T) {
	manifest := validManifest()
	manifest.Objects[0].VersionID = ""
	if !errors.Is(manifest.Validate(), ErrInvalidManifest) {
		t.Fatal("unversioned object accepted")
	}
}

func TestManifestSignatureIsIndependentOfInventoryOrder(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	first := validManifest()
	first.Objects = append(first.Objects, ObjectVersion{
		ObjectKey: "recordings/b/2", VersionID: "v-2",
		SHA256Ciphertext: "cccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccccc",
		Size:             256,
	})
	first.ExternalProofs = append(first.ExternalProofs, ExternalProof{
		Kind: "audit-anchor", Reference: "anchor-2",
		Digest: "dddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddddd",
	})
	first.KeyVersions = append(first.KeyVersions, KeyVersion{
		Provider: "transit", KeyID: "transit:transit/video-dek", Version: "5",
	})
	second := validManifest()
	second.Objects = append([]ObjectVersion(nil), first.Objects...)
	second.ExternalProofs = append([]ExternalProof(nil), first.ExternalProofs...)
	second.KeyVersions = append([]KeyVersion(nil), first.KeyVersions...)
	for left, right := 0, len(second.Objects)-1; left < right; left, right = left+1, right-1 {
		second.Objects[left], second.Objects[right] = second.Objects[right], second.Objects[left]
	}
	for left, right := 0, len(second.ExternalProofs)-1; left < right; left, right = left+1, right-1 {
		second.ExternalProofs[left], second.ExternalProofs[right] = second.ExternalProofs[right], second.ExternalProofs[left]
	}
	for left, right := 0, len(second.KeyVersions)-1; left < right; left, right = left+1, right-1 {
		second.KeyVersions[left], second.KeyVersions[right] = second.KeyVersions[right], second.KeyVersions[left]
	}
	if err := first.Sign("backup-signing-2026", priv); err != nil {
		t.Fatal(err)
	}
	if err := second.Sign("backup-signing-2026", priv); err != nil {
		t.Fatal(err)
	}
	if first.Signature.Value != second.Signature.Value {
		t.Fatal("manifest signature changed when inventory order changed")
	}
	if err := first.Verify(pub); err != nil {
		t.Fatalf("first manifest failed verification: %v", err)
	}
	if err := second.Verify(pub); err != nil {
		t.Fatalf("second manifest failed verification: %v", err)
	}
}

func TestManifestRequiresCanonicalSchemaVersion(t *testing.T) {
	manifest := validManifest()
	manifest.PostgreSQL.SchemaVersion = "7"
	if !errors.Is(manifest.Validate(), ErrInvalidManifest) {
		t.Fatal("non-canonical schema version accepted")
	}
	manifest = validManifest()
	manifest.KeyVersions = append(manifest.KeyVersions, manifest.KeyVersions[0])
	if !errors.Is(manifest.Validate(), ErrInvalidManifest) {
		t.Fatal("duplicate key version accepted")
	}
}

func TestManifestRejectsEmptyCiphertextAndDuplicateExternalProof(t *testing.T) {
	manifest := validManifest()
	manifest.Objects[0].Size = 0
	if !errors.Is(manifest.Validate(), ErrInvalidManifest) {
		t.Fatal("empty ciphertext object accepted")
	}
	manifest = validManifest()
	manifest.ExternalProofs = append(manifest.ExternalProofs, manifest.ExternalProofs[0])
	if !errors.Is(manifest.Validate(), ErrInvalidManifest) {
		t.Fatal("duplicate external proof accepted")
	}
}
