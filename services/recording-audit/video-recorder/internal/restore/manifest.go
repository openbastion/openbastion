package restore

import (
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

const ManifestSchemaVersion = "openbastion.video-restore/v1"

var (
	ErrInvalidManifest  = errors.New("invalid video restore manifest")
	ErrInvalidSignature = errors.New("invalid video restore manifest signature")
)

type PostgreSQLBackup struct {
	BackupID      string `json:"backup_id"`
	SystemID      string `json:"system_id"`
	WALStart      string `json:"wal_start"`
	WALEnd        string `json:"wal_end"`
	SchemaVersion string `json:"schema_version"`
}
type ObjectBackup struct {
	Provider         string `json:"provider"`
	Bucket           string `json:"bucket"`
	BackupID         string `json:"backup_id"`
	ReplicationPoint string `json:"replication_point"`
}
type ObjectVersion struct {
	ObjectKey        string `json:"object_key"`
	VersionID        string `json:"version_id"`
	SHA256Ciphertext string `json:"sha256_ciphertext"`
	Size             int64  `json:"size"`
}
type ExternalProof struct {
	Kind         string `json:"kind"`
	Reference    string `json:"reference"`
	SessionID    string `json:"session_id,omitempty"`
	LastSequence int64  `json:"last_sequence,omitempty"`
	Digest       string `json:"digest"`
}
type KeyVersion struct {
	Provider string `json:"provider"`
	KeyID    string `json:"key_id"`
	Version  string `json:"version"`
}
type Signature struct {
	Algorithm string `json:"algorithm"`
	KeyID     string `json:"key_id"`
	Value     string `json:"value"`
}

// Manifest contains recovery coordinates and ciphertext digests only. It must never contain
// secrets, credentials, DEKs, plaintext, or ciphertext payloads.
type Manifest struct {
	SchemaVersion  string           `json:"schema_version"`
	ManifestID     string           `json:"manifest_id"`
	CreatedAt      time.Time        `json:"created_at"`
	CreatedBy      string           `json:"created_by"`
	PostgreSQL     PostgreSQLBackup `json:"postgresql"`
	ObjectStore    ObjectBackup     `json:"object_store"`
	Objects        []ObjectVersion  `json:"objects"`
	ExternalProofs []ExternalProof  `json:"external_proofs"`
	KeyVersions    []KeyVersion     `json:"key_versions"`
	Signature      Signature        `json:"signature"`
}

func (m Manifest) Validate() error {
	if m.SchemaVersion != ManifestSchemaVersion || strings.TrimSpace(m.ManifestID) == "" || m.CreatedAt.IsZero() || strings.TrimSpace(m.CreatedBy) == "" ||
		m.PostgreSQL.BackupID == "" || m.PostgreSQL.SystemID == "" || m.PostgreSQL.WALStart == "" || m.PostgreSQL.WALEnd == "" || (len(m.PostgreSQL.SchemaVersion) != 3 || strings.Trim(m.PostgreSQL.SchemaVersion, "0123456789") != "") ||
		m.ObjectStore.Provider == "" || m.ObjectStore.Bucket == "" || m.ObjectStore.BackupID == "" || m.ObjectStore.ReplicationPoint == "" {
		return fmt.Errorf("%w: missing identity or backup coordinates", ErrInvalidManifest)
	}
	if len(m.Objects) == 0 {
		return fmt.Errorf("%w: object inventory is empty", ErrInvalidManifest)
	}
	if len(m.ExternalProofs) == 0 || len(m.KeyVersions) == 0 {
		return fmt.Errorf("%w: external proof and key version inventories are required", ErrInvalidManifest)
	}
	seen := make(map[string]struct{}, len(m.Objects))
	for _, o := range m.Objects {
		if o.ObjectKey == "" || o.VersionID == "" || o.Size <= 0 || !validDigest(o.SHA256Ciphertext) {
			return fmt.Errorf("%w: invalid object version", ErrInvalidManifest)
		}
		k := o.ObjectKey + "\x00" + o.VersionID
		if _, ok := seen[k]; ok {
			return fmt.Errorf("%w: duplicate object version", ErrInvalidManifest)
		}
		seen[k] = struct{}{}
	}
	proofs := make(map[string]struct{}, len(m.ExternalProofs))
	for _, p := range m.ExternalProofs {
		if p.Kind == "" || p.Reference == "" || !validDigest(p.Digest) {
			return fmt.Errorf("%w: invalid external proof", ErrInvalidManifest)
		}
		if p.Kind == "video-checkpoint" && (p.SessionID == "" || p.LastSequence < 1) {
			return fmt.Errorf("%w: video checkpoint requires session and sequence", ErrInvalidManifest)
		}
		id := strings.Join([]string{p.Kind, p.Reference}, string(rune(0)))
		if _, ok := proofs[id]; ok {
			return fmt.Errorf("%w: duplicate external proof reference", ErrInvalidManifest)
		}
		proofs[id] = struct{}{}
	}
	keyVersions := make(map[string]struct{}, len(m.KeyVersions))
	for _, k := range m.KeyVersions {
		if k.Provider == "" || k.KeyID == "" || k.Version == "" {
			return fmt.Errorf("%w: incomplete key version", ErrInvalidManifest)
		}
		id := strings.Join([]string{k.Provider, k.KeyID, k.Version}, string(rune(0)))
		if _, ok := keyVersions[id]; ok {
			return fmt.Errorf("%w: duplicate key version", ErrInvalidManifest)
		}
		keyVersions[id] = struct{}{}
	}
	if m.Signature.Algorithm != "" && m.Signature.Algorithm != "Ed25519" {
		return fmt.Errorf("%w: unsupported signature algorithm", ErrInvalidManifest)
	}
	return nil
}
func validDigest(v string) bool {
	if len(v) != sha256.Size*2 || strings.ToLower(v) != v {
		return false
	}
	b, e := hex.DecodeString(v)
	return e == nil && len(b) == sha256.Size
}
func (m *Manifest) Sign(keyID string, privateKey ed25519.PrivateKey) error {
	if m == nil || len(privateKey) != ed25519.PrivateKeySize || strings.TrimSpace(keyID) == "" {
		return ErrInvalidManifest
	}
	m.Signature = Signature{}
	if e := m.Validate(); e != nil {
		return e
	}
	b, e := m.signingBytes()
	if e != nil {
		return e
	}
	m.Signature = Signature{Algorithm: "Ed25519", KeyID: keyID, Value: hex.EncodeToString(ed25519.Sign(privateKey, b))}
	return nil
}
func (m Manifest) Verify(publicKey ed25519.PublicKey) error {
	if e := m.Validate(); e != nil {
		return e
	}
	if m.Signature.Algorithm != "Ed25519" || m.Signature.KeyID == "" || len(publicKey) != ed25519.PublicKeySize {
		return ErrInvalidSignature
	}
	sig, e := hex.DecodeString(m.Signature.Value)
	if e != nil || len(sig) != ed25519.SignatureSize {
		return ErrInvalidSignature
	}
	b, e := m.signingBytes()
	if e != nil {
		return e
	}
	if !ed25519.Verify(publicKey, b, sig) {
		return ErrInvalidSignature
	}
	return nil
}
func (m Manifest) signingBytes() ([]byte, error) {
	m.Signature = Signature{}
	sort.Slice(m.Objects, func(i, j int) bool {
		if m.Objects[i].ObjectKey == m.Objects[j].ObjectKey {
			return m.Objects[i].VersionID < m.Objects[j].VersionID
		}
		return m.Objects[i].ObjectKey < m.Objects[j].ObjectKey
	})
	sort.Slice(m.ExternalProofs, func(i, j int) bool {
		a, b := m.ExternalProofs[i], m.ExternalProofs[j]
		return strings.Join([]string{a.Kind, a.Reference, a.SessionID, fmt.Sprint(a.LastSequence), a.Digest}, string(rune(0))) < strings.Join([]string{b.Kind, b.Reference, b.SessionID, fmt.Sprint(b.LastSequence), b.Digest}, string(rune(0)))
	})
	sort.Slice(m.KeyVersions, func(i, j int) bool {
		a, b := m.KeyVersions[i], m.KeyVersions[j]
		return strings.Join([]string{a.Provider, a.KeyID, a.Version}, string(rune(0))) < strings.Join([]string{b.Provider, b.KeyID, b.Version}, string(rune(0)))
	})
	return json.Marshal(m)
}
