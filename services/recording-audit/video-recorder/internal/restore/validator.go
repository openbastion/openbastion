package restore

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

type FindingCode string

const (
	FindingValid                 FindingCode = "valid"
	FindingMissingVersion        FindingCode = "missing_version"
	FindingDigestMismatch        FindingCode = "digest_mismatch"
	FindingManifestMismatch      FindingCode = "manifest_mismatch"
	FindingCheckpointMissing     FindingCode = "checkpoint_missing"
	FindingCheckpointMismatch    FindingCode = "checkpoint_mismatch"
	FindingKeyUnavailable        FindingCode = "key_unavailable"
	FindingLegacyUnverified      FindingCode = "legacy_unverified"
	FindingPendingReplication    FindingCode = "pending_replication"
	FindingPendingObjectMissing  FindingCode = "pending_object_missing"
	FindingPendingRecoverable    FindingCode = "pending_recoverable"
	FindingIntentIntegrityFailed FindingCode = "intent_integrity_failed"
)

type Finding struct {
	Code      FindingCode `json:"code"`
	ObjectKey string      `json:"object_key,omitempty"`
	VersionID string      `json:"version_id,omitempty"`
	Reference string      `json:"reference,omitempty"`
	Detail    string      `json:"detail"`
}
type InventoryObject struct {
	ObjectKey    string `json:"object_key"`
	VersionID    string `json:"version_id"`
	Size         int64  `json:"size"`
	DeleteMarker bool   `json:"delete_marker"`
}
type IntentSnapshot struct {
	IntentID         string    `json:"intent_id"`
	SessionID        string    `json:"session_id"`
	ObjectKey        string    `json:"object_key"`
	SHA256Ciphertext string    `json:"sha256_ciphertext"`
	Status           string    `json:"status"`
	CreatedAt        time.Time `json:"created_at"`
	VersionID        string    `json:"version_id,omitempty"`
}

type KeyProof struct {
	SessionID    string `json:"session_id"`
	KeyID        string `json:"key_id"`
	Version      string `json:"version"`
	AuditEventID string `json:"audit_event_id"`
}
type Report struct {
	ManifestID       string            `json:"manifest_id"`
	Valid            bool              `json:"valid"`
	CheckedObjects   int               `json:"checked_objects"`
	Findings         []Finding         `json:"findings"`
	KeyProofs        []KeyProof        `json:"key_proofs,omitempty"`
	OrphanVersions   []InventoryObject `json:"orphan_versions"`
	AbandonedIntents []IntentSnapshot  `json:"abandoned_intents"`
	Signature        Signature         `json:"signature"`
}

type ObjectReader interface {
	ReadVersion(context.Context, string, string) ([]byte, error)
}
type ObjectInventory interface {
	ListObjectVersions(context.Context, int) ([]InventoryObject, error)
}
type SegmentCatalog interface {
	ReferencedVersions(context.Context) (map[string]string, []LegacyReference, error)
}
type ProofReader interface {
	VerifyProof(context.Context, ExternalProof) error
}
type WrappedKey struct {
	SessionID  string
	KeyID      string
	Ciphertext []byte
}
type WrappedKeyCatalog interface {
	WrappedKeys(context.Context) ([]WrappedKey, error)
}
type KeyAvailability interface {
	VerifyKeyVersion(context.Context, KeyVersion) error
	VerifyWrappedKey(context.Context, KeyVersion, WrappedKey) error
}
type KeyProofAuditor interface {
	RecordKeyProof(context.Context, string, WrappedKey, KeyVersion) (string, error)
}
type BackupIdentityVerifier interface {
	VerifyPostgreSQLBackup(context.Context, PostgreSQLBackup) error
	VerifyObjectBackup(context.Context, ObjectBackup) error
}
type IntentReader interface {
	ListRestoreIntents(context.Context) ([]IntentSnapshot, error)
}
type LegacyReference struct {
	ObjectKey string
	SessionID string
	Reason    string
}

func sha256Hex(b []byte) string { s := sha256.Sum256(b); return hex.EncodeToString(s[:]) }

type Validator struct {
	Objects            ObjectReader
	Inventory          ObjectInventory
	Catalog            SegmentCatalog
	Proofs             ProofReader
	Keys               KeyAvailability
	KeyCatalog         WrappedKeyCatalog
	KeyProofAuditor    KeyProofAuditor
	Backups            BackupIdentityVerifier
	Intents            IntentReader
	PendingGracePeriod time.Duration
}

func (v Validator) Validate(ctx context.Context, m Manifest, publicKey []byte) (Report, error) {
	report := Report{ManifestID: m.ManifestID, Findings: make([]Finding, 0), OrphanVersions: make([]InventoryObject, 0), AbandonedIntents: make([]IntentSnapshot, 0)}
	if err := m.Verify(ed25519.PublicKey(publicKey)); err != nil {
		report.Findings = append(report.Findings, Finding{Code: FindingManifestMismatch, Detail: "manifest signature or structure is invalid"})
		return report, nil
	}
	if v.Objects == nil || v.Inventory == nil || v.Catalog == nil || v.Proofs == nil || v.Keys == nil || v.KeyCatalog == nil || v.KeyProofAuditor == nil || v.Backups == nil || v.Intents == nil {
		return report, errors.New("restore validator dependencies are incomplete")
	}
	refs, legacy, err := v.Catalog.ReferencedVersions(ctx)
	if err != nil {
		return report, fmt.Errorf("loading restored PostgreSQL references: %w", err)
	}
	if err := v.Backups.VerifyPostgreSQLBackup(ctx, m.PostgreSQL); err != nil {
		report.Findings = append(report.Findings, Finding{Code: FindingManifestMismatch, Reference: m.PostgreSQL.BackupID, Detail: "restored PostgreSQL backup coordinates do not match the signed manifest"})
	}
	if err := v.Backups.VerifyObjectBackup(ctx, m.ObjectStore); err != nil {
		report.Findings = append(report.Findings, Finding{Code: FindingManifestMismatch, Reference: m.ObjectStore.BackupID, Detail: "restored object-store coordinates do not match the signed manifest"})
	}
	report.CheckedObjects = len(m.Objects)
	inventory, inventoryErr := v.Inventory.ListObjectVersions(ctx, 100000)
	if inventoryErr != nil {
		return report, fmt.Errorf("listing complete restored S3 version inventory: %w", inventoryErr)
	}
	report.OrphanVersions = make([]InventoryObject, 0)
	inventoryByID := make(map[string]InventoryObject, len(inventory))
	inventoryByKey := make(map[string][]InventoryObject)
	for _, item := range inventory {
		if item.ObjectKey == "" || item.VersionID == "" || item.Size < 0 {
			return report, errors.New("restored S3 inventory contains an incomplete version")
		}
		if item.DeleteMarker {
			continue
		}
		id := item.ObjectKey + "\x00" + item.VersionID
		inventoryByID[id] = item
		inventoryByKey[item.ObjectKey] = append(inventoryByKey[item.ObjectKey], item)
		if _, referenced := refs[id]; !referenced {
			report.OrphanVersions = append(report.OrphanVersions, item)
		}
	}
	intents, intentErr := v.Intents.ListRestoreIntents(ctx)
	if intentErr != nil {
		return report, fmt.Errorf("loading restored segment write intents: %w", intentErr)
	}
	grace := v.PendingGracePeriod
	if grace <= 0 {
		grace = 10 * time.Minute
	}
	now := time.Now()
	for _, intent := range intents {
		if intent.IntentID == "" || intent.SessionID == "" || intent.ObjectKey == "" || !validDigest(intent.SHA256Ciphertext) || intent.CreatedAt.IsZero() {
			return report, errors.New("restored segment intent contains incomplete identity or digest")
		}
		switch intent.Status {
		case "abandoned":
			report.AbandonedIntents = append(report.AbandonedIntents, intent)
		case "integrity_failed":
			report.Findings = append(report.Findings, Finding{Code: FindingIntentIntegrityFailed, ObjectKey: intent.ObjectKey, Reference: intent.IntentID, Detail: "restored write intent is marked integrity_failed"})
		case "completed":
			if intent.VersionID == "" {
				report.Findings = append(report.Findings, Finding{Code: FindingManifestMismatch, ObjectKey: intent.ObjectKey, Reference: intent.IntentID, Detail: "completed intent has no exact S3 VersionId"})
				continue
			}
			id := strings.Join([]string{intent.ObjectKey, intent.VersionID}, string(rune(0)))
			digest, ok := refs[id]
			if !ok || digest != intent.SHA256Ciphertext {
				report.Findings = append(report.Findings, Finding{Code: FindingManifestMismatch, ObjectKey: intent.ObjectKey, VersionID: intent.VersionID, Reference: intent.IntentID, Detail: "completed intent does not match its finalized PostgreSQL segment"})
				continue
			}
		case "pending":
			versions := inventoryByKey[intent.ObjectKey]
			if len(versions) == 0 {
				code := FindingPendingReplication
				if now.Sub(intent.CreatedAt) > grace {
					code = FindingPendingObjectMissing
				}
				report.Findings = append(report.Findings, Finding{Code: code, ObjectKey: intent.ObjectKey, Reference: intent.IntentID, Detail: "pending intent has no visible object version; no abandonment or mutation was performed"})
				continue
			}
			if len(versions) != 1 {
				report.Findings = append(report.Findings, Finding{Code: FindingManifestMismatch, ObjectKey: intent.ObjectKey, Reference: intent.IntentID, Detail: "pending intent maps to multiple S3 versions and cannot be recovered unambiguously"})
				continue
			}
			version := versions[0]
			data, readErr := v.Objects.ReadVersion(ctx, intent.ObjectKey, version.VersionID)
			if readErr != nil || sha256Hex(data) != intent.SHA256Ciphertext {
				report.Findings = append(report.Findings, Finding{Code: FindingDigestMismatch, ObjectKey: intent.ObjectKey, VersionID: version.VersionID, Reference: intent.IntentID, Detail: "pending intent object version is unreadable or has a different ciphertext digest"})
				continue
			}
			report.Findings = append(report.Findings, Finding{Code: FindingPendingRecoverable, ObjectKey: intent.ObjectKey, VersionID: version.VersionID, Reference: intent.IntentID, Detail: "pending intent has one exact digest-matching S3 version; explicit recovery is required before replay"})
		default:
			return report, fmt.Errorf("unknown restored segment intent status %q", intent.Status)
		}
	}
	seen := make(map[string]struct{}, len(m.Objects))
	for _, o := range m.Objects {
		id := o.ObjectKey + "\x00" + o.VersionID
		seen[id] = struct{}{}
		listed, listedOK := inventoryByID[id]
		if !listedOK {
			report.Findings = append(report.Findings, Finding{Code: FindingMissingVersion, ObjectKey: o.ObjectKey, VersionID: o.VersionID, Detail: "exact S3 version is absent from the complete version inventory"})
			continue
		}
		if listed.Size != o.Size {
			report.Findings = append(report.Findings, Finding{Code: FindingManifestMismatch, ObjectKey: o.ObjectKey, VersionID: o.VersionID, Detail: "S3 object size differs from signed manifest"})
			continue
		}
		digest, ok := refs[id]
		if !ok {
			report.Findings = append(report.Findings, Finding{Code: FindingMissingVersion, ObjectKey: o.ObjectKey, VersionID: o.VersionID, Detail: "manifest object version is not referenced by restored PostgreSQL"})
			continue
		}
		if digest != o.SHA256Ciphertext {
			report.Findings = append(report.Findings, Finding{Code: FindingManifestMismatch, ObjectKey: o.ObjectKey, VersionID: o.VersionID, Detail: "PostgreSQL ciphertext digest differs from signed manifest"})
			continue
		}
		data, readErr := v.Objects.ReadVersion(ctx, o.ObjectKey, o.VersionID)
		if readErr != nil {
			report.Findings = append(report.Findings, Finding{Code: FindingMissingVersion, ObjectKey: o.ObjectKey, VersionID: o.VersionID, Detail: "exact S3 object version is missing or unreadable"})
			continue
		}
		sum := sha256Hex(data)
		if sum != o.SHA256Ciphertext {
			report.Findings = append(report.Findings, Finding{Code: FindingDigestMismatch, ObjectKey: o.ObjectKey, VersionID: o.VersionID, Detail: "exact S3 version ciphertext digest differs from manifest"})
			continue
		}
	}
	for id := range refs {
		if _, ok := seen[id]; !ok {
			report.Findings = append(report.Findings, Finding{Code: FindingManifestMismatch, Reference: id, Detail: "PostgreSQL references a version absent from signed manifest"})
		}
	}
	for _, p := range m.ExternalProofs {
		if err := v.Proofs.VerifyProof(ctx, p); err != nil {
			code := FindingCheckpointMismatch
			if errors.Is(err, ErrProofMissing) {
				code = FindingCheckpointMissing
			}
			report.Findings = append(report.Findings, Finding{Code: code, Reference: p.Reference, Detail: "external proof could not be verified"})
		}
	}
	keyVersionsByKey := make(map[string][]KeyVersion, len(m.KeyVersions))
	keyVersionIdentity := func(version KeyVersion) string {
		return strings.Join([]string{version.Provider, version.KeyID, version.Version}, string(rune(0)))
	}
	for _, keyVersion := range m.KeyVersions {
		identity := keyVersion.Provider + "\x00" + keyVersion.KeyID
		keyVersionsByKey[identity] = append(keyVersionsByKey[identity], keyVersion)
		if err := v.Keys.VerifyKeyVersion(ctx, keyVersion); err != nil {
			report.Findings = append(report.Findings, Finding{Code: FindingKeyUnavailable, Reference: keyVersion.Provider + ":" + keyVersion.KeyID + ":" + keyVersion.Version, Detail: "required historical key version is unavailable"})
		}
	}
	wrappedKeys, wrappedKeysErr := v.KeyCatalog.WrappedKeys(ctx)
	if wrappedKeysErr != nil {
		return report, fmt.Errorf("loading restored recording key material: %w", wrappedKeysErr)
	}
	verifiedKeyVersions := make(map[string]bool, len(m.KeyVersions))
	seenKeySessions := make(map[string]struct{}, len(wrappedKeys))
	for _, wrappedKey := range wrappedKeys {
		if wrappedKey.SessionID == "" || wrappedKey.KeyID == "" || len(wrappedKey.Ciphertext) == 0 {
			return report, errors.New("restored recording key catalog contains incomplete key material")
		}
		if _, duplicate := seenKeySessions[wrappedKey.SessionID]; duplicate {
			return report, errors.New("restored recording key catalog contains duplicate sessions")
		}
		seenKeySessions[wrappedKey.SessionID] = struct{}{}
		candidates := keyVersionsByKey["transit\x00"+wrappedKey.KeyID]
		if len(candidates) == 0 {
			report.Findings = append(report.Findings, Finding{Code: FindingKeyUnavailable, Reference: wrappedKey.SessionID, Detail: "restored recording references a key absent from the signed manifest"})
			continue
		}
		matched := false
		for _, candidate := range candidates {
			if err := v.Keys.VerifyWrappedKey(ctx, candidate, wrappedKey); err != nil {
				continue
			}
			eventID, auditErr := v.KeyProofAuditor.RecordKeyProof(ctx, m.ManifestID, wrappedKey, candidate)
			if auditErr != nil || eventID == "" {
				report.Findings = append(report.Findings, Finding{Code: FindingKeyUnavailable, Reference: wrappedKey.SessionID, Detail: "historical DEK decryption succeeded but its signed audit proof could not be durably recorded"})
				break
			}
			report.KeyProofs = append(report.KeyProofs, KeyProof{SessionID: wrappedKey.SessionID, KeyID: wrappedKey.KeyID, Version: candidate.Version, AuditEventID: eventID})
			verifiedKeyVersions[keyVersionIdentity(candidate)] = true
			matched = true
			break
		}
		if !matched {
			report.Findings = append(report.Findings, Finding{Code: FindingKeyUnavailable, Reference: wrappedKey.SessionID, Detail: "wrapped recording data key could not be decrypted with a signed historical key version and its original associated data"})
		}
	}
	for _, versions := range keyVersionsByKey {
		for _, keyVersion := range versions {
			if !verifiedKeyVersions[keyVersionIdentity(keyVersion)] {
				report.Findings = append(report.Findings, Finding{Code: FindingKeyUnavailable, Reference: keyVersion.Provider + ":" + keyVersion.KeyID + ":" + keyVersion.Version, Detail: "signed historical key version has no matching restored wrapped data key"})
			}
		}
	}
	for _, l := range legacy {
		report.Findings = append(report.Findings, Finding{Code: FindingLegacyUnverified, ObjectKey: l.ObjectKey, Reference: l.SessionID, Detail: "legacy recording has no exact S3 VersionId; it is not WORM-verified"})
	}
	sort.Slice(report.KeyProofs, func(i, j int) bool {
		a, b := report.KeyProofs[i], report.KeyProofs[j]
		if a.SessionID != b.SessionID {
			return a.SessionID < b.SessionID
		}
		if a.KeyID != b.KeyID {
			return a.KeyID < b.KeyID
		}
		return a.Version < b.Version
	})
	sort.Slice(report.Findings, func(i, j int) bool {
		a, b := report.Findings[i], report.Findings[j]
		left := strings.Join([]string{string(a.Code), a.ObjectKey, a.VersionID, a.Reference, a.Detail}, string(rune(0)))
		right := strings.Join([]string{string(b.Code), b.ObjectKey, b.VersionID, b.Reference, b.Detail}, string(rune(0)))
		return left < right
	})
	report.Valid = len(report.Findings) == 0
	if len(report.Findings) == 0 {
		report.Findings = append(report.Findings, Finding{Code: FindingValid, Detail: "all signed manifest, PostgreSQL, exact S3 versions, checkpoints and key references verified"})
	}
	return report, nil
}

var ErrProofMissing = errors.New("external proof missing")

// Sign attaches an Ed25519 signature to the complete validation report. Reports are
// persisted outside the restored PostgreSQL database and object bucket.
func (r Report) Validate() error {
	if r.ManifestID == "" || r.CheckedObjects < 0 || len(r.Findings) == 0 {
		return ErrInvalidSignature
	}
	validFinding := 0
	for _, finding := range r.Findings {
		if finding.Code == FindingValid {
			validFinding++
		}
	}
	if r.Valid && (validFinding != 1 || len(r.Findings) != 1) {
		return ErrInvalidSignature
	}
	if !r.Valid && validFinding != 0 {
		return ErrInvalidSignature
	}
	seenKeyProofs := make(map[string]struct{}, len(r.KeyProofs))
	for _, proof := range r.KeyProofs {
		if proof.SessionID == "" || proof.KeyID == "" || proof.Version == "" || proof.AuditEventID == "" {
			return ErrInvalidSignature
		}
		identity := strings.Join([]string{proof.SessionID, proof.KeyID, proof.Version}, string(rune(0)))
		if _, exists := seenKeyProofs[identity]; exists {
			return ErrInvalidSignature
		}
		seenKeyProofs[identity] = struct{}{}
	}
	return nil
}

func (r *Report) Sign(keyID string, privateKey ed25519.PrivateKey) error {
	if r == nil || len(privateKey) != ed25519.PrivateKeySize || keyID == "" {
		return ErrInvalidSignature
	}
	if err := r.Validate(); err != nil {
		return err
	}
	payload, err := r.signingBytes()
	if err != nil {
		return err
	}
	r.Signature = Signature{Algorithm: "Ed25519", KeyID: keyID, Value: hex.EncodeToString(ed25519.Sign(privateKey, payload))}
	return nil
}

func (r Report) Verify(publicKey ed25519.PublicKey) error {
	if err := r.Validate(); err != nil {
		return err
	}
	if len(publicKey) != ed25519.PublicKeySize || r.Signature.Algorithm != "Ed25519" || r.Signature.KeyID == "" {
		return ErrInvalidSignature
	}
	sig, err := hex.DecodeString(r.Signature.Value)
	if err != nil || len(sig) != ed25519.SignatureSize {
		return ErrInvalidSignature
	}
	payload, err := r.signingBytes()
	if err != nil {
		return err
	}
	if !ed25519.Verify(publicKey, payload, sig) {
		return ErrInvalidSignature
	}
	return nil
}

func (r Report) signingBytes() ([]byte, error) {
	report := r
	report.Signature = Signature{}
	report.Findings = append([]Finding(nil), r.Findings...)
	report.KeyProofs = append([]KeyProof(nil), r.KeyProofs...)
	report.OrphanVersions = append([]InventoryObject(nil), r.OrphanVersions...)
	report.AbandonedIntents = append([]IntentSnapshot(nil), r.AbandonedIntents...)
	sort.Slice(report.Findings, func(i, j int) bool {
		a, b := report.Findings[i], report.Findings[j]
		left := strings.Join([]string{string(a.Code), a.ObjectKey, a.VersionID, a.Reference, a.Detail}, string(rune(0)))
		right := strings.Join([]string{string(b.Code), b.ObjectKey, b.VersionID, b.Reference, b.Detail}, string(rune(0)))
		return left < right
	})
	sort.Slice(report.KeyProofs, func(i, j int) bool {
		a, b := report.KeyProofs[i], report.KeyProofs[j]
		if a.SessionID != b.SessionID {
			return a.SessionID < b.SessionID
		}
		if a.KeyID != b.KeyID {
			return a.KeyID < b.KeyID
		}
		return a.Version < b.Version
	})
	sort.Slice(report.OrphanVersions, func(i, j int) bool {
		a, b := report.OrphanVersions[i], report.OrphanVersions[j]
		if a.ObjectKey != b.ObjectKey {
			return a.ObjectKey < b.ObjectKey
		}
		if a.VersionID != b.VersionID {
			return a.VersionID < b.VersionID
		}
		if a.DeleteMarker != b.DeleteMarker {
			return !a.DeleteMarker
		}
		return a.Size < b.Size
	})
	sort.Slice(report.AbandonedIntents, func(i, j int) bool { return report.AbandonedIntents[i].IntentID < report.AbandonedIntents[j].IntentID })
	return json.Marshal(report)
}
