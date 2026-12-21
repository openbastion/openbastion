package restore

import (
 "crypto/ed25519"
 "crypto/rand"
 "errors"
 "testing"
 "time"
)
func validManifest() Manifest { return Manifest{
 SchemaVersion:ManifestSchemaVersion,ManifestID:"restore-2026-12-21-001",CreatedAt:time.Date(2026,12,21,12,0,0,0,time.UTC),CreatedBy:"backup-controller",
 PostgreSQL:PostgreSQLBackup{BackupID:"pg-001",SystemID:"system-1",WALStart:"0/100",WALEnd:"0/200",SchemaVersion:"007"},
 ObjectStore:ObjectBackup{Provider:"s3",Bucket:"recordings-worm",BackupID:"s3-001",ReplicationPoint:"2026-12-21T11:59:00Z"},
 Objects:[]ObjectVersion{{ObjectKey:"recordings/a/1",VersionID:"v-1",SHA256Ciphertext:"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",Size:128}},
 ExternalProofs:[]ExternalProof{{Kind:"session-checkpoint",Reference:"session-a:1",Digest:"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}},
 KeyVersions:[]KeyVersion{{Provider:"transit",KeyID:"video-dek",Version:"4"}},
}}
func TestManifestSignAndVerify(t *testing.T){pub,priv,e:=ed25519.GenerateKey(rand.Reader);if e!=nil{t.Fatal(e)};m:=validManifest();if e=m.Sign("backup-signing-2026",priv);e!=nil{t.Fatal(e)};if e=m.Verify(pub);e!=nil{t.Fatalf("verify: %v",e)};m.Objects[0].VersionID="v-2";if !errors.Is(m.Verify(pub),ErrInvalidSignature){t.Fatal("tampered manifest accepted")}}
func TestManifestRejectsDuplicateVersionAndInvalidDigest(t *testing.T){m:=validManifest();m.Objects=append(m.Objects,m.Objects[0]);if !errors.Is(m.Validate(),ErrInvalidManifest){t.Fatal("duplicate version accepted")};m=validManifest();m.Objects[0].SHA256Ciphertext="invalid";if !errors.Is(m.Validate(),ErrInvalidManifest){t.Fatal("invalid digest accepted")}}
func TestManifestRequiresVersionIdentity(t *testing.T){m:=validManifest();m.Objects[0].VersionID="";if !errors.Is(m.Validate(),ErrInvalidManifest){t.Fatal("unversioned object accepted")}}
