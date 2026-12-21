package restore

import (
 "context"
 "crypto/ed25519"
 "crypto/rand"
 "crypto/sha256"
 "encoding/hex"
 "errors"
 "testing"
 "time"
)
type inventoryFake struct{items []InventoryObject}
func(f inventoryFake)ListObjectVersions(context.Context,int)([]InventoryObject,error){return f.items,nil}
type objectsFake map[string][]byte
func(f objectsFake)ReadVersion(_ context.Context,k,v string)([]byte,error){b,ok:=f[k+"\x00"+v];if !ok{return nil,errors.New("missing")};return b,nil}
type catalogFake struct{refs map[string]string;legacy []LegacyReference}
func(f catalogFake)ReferencedVersions(context.Context)(map[string]string,[]LegacyReference,error){return f.refs,f.legacy,nil}
type proofFake struct{err error}
func(f proofFake)VerifyProof(context.Context,ExternalProof)error{return f.err}
type keyFake struct{err error}
func(f keyFake)VerifyKeyVersion(context.Context,KeyVersion)error{return f.err}
type backupFake struct{err error}
func(f backupFake)VerifyPostgreSQLBackup(context.Context,PostgreSQLBackup)error{return f.err}
func(f backupFake)VerifyObjectBackup(context.Context,ObjectBackup)error{return f.err}
func TestValidatorAcceptsExactRestoredVersion(t *testing.T){
 data:=[]byte("ciphertext-only");sum:=sha256.Sum256(data);digest:=hex.EncodeToString(sum[:]);pub,priv,_:=ed25519.GenerateKey(rand.Reader)
 m:=Manifest{SchemaVersion:ManifestSchemaVersion,ManifestID:"m1",CreatedAt:time.Now().UTC(),CreatedBy:"test",PostgreSQL:PostgreSQLBackup{BackupID:"pg",SystemID:"sys",WALStart:"1",WALEnd:"2",SchemaVersion:"7"},ObjectStore:ObjectBackup{Provider:"s3",Bucket:"worm",BackupID:"s3",ReplicationPoint:"2026-12-21T11:59:00Z"},ExternalProofs:[]ExternalProof{{Kind:"checkpoint",Reference:"session:1",Digest:"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}},KeyVersions:[]KeyVersion{{Provider:"transit",KeyID:"video-dek",Version:"4"}},Objects:[]ObjectVersion{{ObjectKey:"k",VersionID:"v",SHA256Ciphertext:digest,Size:int64(len(data))}}}
 if err:=m.Sign("test-key",priv);err!=nil{t.Fatal(err)}
 v:=Validator{Inventory:inventoryFake{items:[]InventoryObject{{ObjectKey:"k",VersionID:"v",Size:int64(len(data))},{ObjectKey:"orphan",VersionID:"v2",Size:9}}},Objects:objectsFake{"k\x00v":data},Catalog:catalogFake{refs:map[string]string{"k\x00v":digest}},Proofs:proofFake{},Keys:keyFake{},Backups:backupFake{}}
 r,err:=v.Validate(context.Background(),m,pub);if err!=nil{t.Fatal(err)};if !r.Valid{t.Fatalf("expected valid: %+v",r)};if len(r.OrphanVersions)!=1||r.OrphanVersions[0].ObjectKey!="orphan"{t.Fatalf("orphan version was not reported: %+v",r.OrphanVersions)}
}
func TestValidatorFailsClosedOnMissingAndDigestMismatch(t *testing.T){
 data:=[]byte("not-the-expected-ciphertext");pub,priv,_:=ed25519.GenerateKey(rand.Reader)
 m:=Manifest{SchemaVersion:ManifestSchemaVersion,ManifestID:"m2",CreatedAt:time.Now().UTC(),CreatedBy:"test",PostgreSQL:PostgreSQLBackup{BackupID:"pg",SystemID:"sys",WALStart:"1",WALEnd:"2",SchemaVersion:"7"},ObjectStore:ObjectBackup{Provider:"s3",Bucket:"worm",BackupID:"s3",ReplicationPoint:"2026-12-21T11:59:00Z"},ExternalProofs:[]ExternalProof{{Kind:"checkpoint",Reference:"session:1",Digest:"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}},KeyVersions:[]KeyVersion{{Provider:"transit",KeyID:"video-dek",Version:"4"}},Objects:[]ObjectVersion{{ObjectKey:"k",VersionID:"v",SHA256Ciphertext:"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}}}
 if err:=m.Sign("test-key",priv);err!=nil{t.Fatal(err)}
 v:=Validator{Inventory:inventoryFake{items:[]InventoryObject{{ObjectKey:"k",VersionID:"v",Size:int64(len(data))}}},Objects:objectsFake{"k\x00v":data},Catalog:catalogFake{refs:map[string]string{"k\x00v":m.Objects[0].SHA256Ciphertext}},Proofs:proofFake{},Keys:keyFake{},Backups:backupFake{}}
 r,err:=v.Validate(context.Background(),m,pub);if err!=nil{t.Fatal(err)};if r.Valid||len(r.Findings)==0||r.Findings[0].Code!=FindingDigestMismatch{t.Fatalf("expected digest mismatch: %+v",r)}
}
func TestValidatorReportsLegacyAsUnverified(t *testing.T){
 pub,priv,_:=ed25519.GenerateKey(rand.Reader);m:=Manifest{SchemaVersion:ManifestSchemaVersion,ManifestID:"m3",CreatedAt:time.Now().UTC(),CreatedBy:"test",PostgreSQL:PostgreSQLBackup{BackupID:"pg",SystemID:"sys",WALStart:"1",WALEnd:"2",SchemaVersion:"7"},ObjectStore:ObjectBackup{Provider:"s3",Bucket:"worm",BackupID:"s3",ReplicationPoint:"2026-12-21T11:59:00Z"},ExternalProofs:[]ExternalProof{{Kind:"checkpoint",Reference:"session:1",Digest:"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}},KeyVersions:[]KeyVersion{{Provider:"transit",KeyID:"video-dek",Version:"4"}},Objects:[]ObjectVersion{{ObjectKey:"k",VersionID:"v",SHA256Ciphertext:"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}}};if err:=m.Sign("k",priv);err!=nil{t.Fatal(err)}
 v:=Validator{Inventory:inventoryFake{items:[]InventoryObject{{ObjectKey:"k",VersionID:"v",Size:int64(len(data))}}},Objects:objectsFake{"k\x00v":[]byte{}},Catalog:catalogFake{refs:map[string]string{"k\x00v":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},legacy:[]LegacyReference{{ObjectKey:"legacy",SessionID:"s"}}},Proofs:proofFake{},Keys:keyFake{},Backups:backupFake{}}
 r,e:=v.Validate(context.Background(),m,pub);if e!=nil{t.Fatal(e)};if r.Valid{t.Fatal("legacy reference was treated as verified")}
}

func TestReportSignatureDetectsTampering(t *testing.T) {
 pub,priv,err:=ed25519.GenerateKey(rand.Reader);if err!=nil{t.Fatal(err)}
 report:=Report{ManifestID:"restore-1",Valid:false,CheckedObjects:2,Findings:[]Finding{{Code:FindingDigestMismatch,ObjectKey:"k",VersionID:"v",Detail:"digest mismatch"}}}
 if err:=report.Sign("restore-verifier",priv);err!=nil{t.Fatal(err)}
 if err:=report.Verify(pub);err!=nil{t.Fatalf("verify report: %v",err)}
 report.Valid=true
 if !errors.Is(report.Verify(pub),ErrInvalidSignature){t.Fatal("tampered report accepted")}
}

func TestValidatorReportsMissingCheckpointAndUnavailableKey(t *testing.T) {
 data:=[]byte("ciphertext-only");sum:=sha256.Sum256(data);digest:=hex.EncodeToString(sum[:]);pub,priv,_:=ed25519.GenerateKey(rand.Reader)
 m:=Manifest{SchemaVersion:ManifestSchemaVersion,ManifestID:"m4",CreatedAt:time.Now().UTC(),CreatedBy:"test",PostgreSQL:PostgreSQLBackup{BackupID:"pg",SystemID:"sys",WALStart:"1",WALEnd:"2",SchemaVersion:"7"},ObjectStore:ObjectBackup{Provider:"s3",Bucket:"worm",BackupID:"s3",ReplicationPoint:"point"},ExternalProofs:[]ExternalProof{{Kind:"checkpoint",Reference:"session:1",Digest:"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}},KeyVersions:[]KeyVersion{{Provider:"transit",KeyID:"video-dek",Version:"4"}},Objects:[]ObjectVersion{{ObjectKey:"k",VersionID:"v",SHA256Ciphertext:digest,Size:int64(len(data))}}}
 if err:=m.Sign("test-key",priv);err!=nil{t.Fatal(err)}
 v:=Validator{Inventory:inventoryFake{items:[]InventoryObject{{ObjectKey:"k",VersionID:"v",Size:int64(len(data))}}},Objects:objectsFake{"k\x00v":data},Catalog:catalogFake{refs:map[string]string{"k\x00v":digest}},Proofs:proofFake{err:ErrProofMissing},Keys:keyFake{err:errors.New("key version unavailable")},Backups:backupFake{}}
 report,err:=v.Validate(context.Background(),m,pub);if err!=nil{t.Fatal(err)}
 foundCheckpoint,foundKey:=false,false
 for _,finding:=range report.Findings {if finding.Code==FindingCheckpointMissing{foundCheckpoint=true};if finding.Code==FindingKeyUnavailable{foundKey=true}}
 if !foundCheckpoint||!foundKey||report.Valid{t.Fatalf("missing checkpoint/key did not fail closed: %+v",report)}
}

func TestValidatorRejectsBackupIdentityMismatch(t *testing.T) {
 data:=[]byte("ciphertext-only");sum:=sha256.Sum256(data);digest:=hex.EncodeToString(sum[:]);pub,priv,_:=ed25519.GenerateKey(rand.Reader)
 m:=Manifest{SchemaVersion:ManifestSchemaVersion,ManifestID:"m5",CreatedAt:time.Now().UTC(),CreatedBy:"test",PostgreSQL:PostgreSQLBackup{BackupID:"pg",SystemID:"sys",WALStart:"1",WALEnd:"2",SchemaVersion:"7"},ObjectStore:ObjectBackup{Provider:"s3",Bucket:"worm",BackupID:"s3",ReplicationPoint:"point"},ExternalProofs:[]ExternalProof{{Kind:"checkpoint",Reference:"session:1",Digest:"bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"}},KeyVersions:[]KeyVersion{{Provider:"transit",KeyID:"video-dek",Version:"4"}},Objects:[]ObjectVersion{{ObjectKey:"k",VersionID:"v",SHA256Ciphertext:digest,Size:int64(len(data))}}}
 if err:=m.Sign("test-key",priv);err!=nil{t.Fatal(err)}
 v:=Validator{Inventory:inventoryFake{items:[]InventoryObject{{ObjectKey:"k",VersionID:"v",Size:int64(len(data))}}},Objects:objectsFake{"k\x00v":data},Catalog:catalogFake{refs:map[string]string{"k\x00v":digest}},Proofs:proofFake{},Keys:keyFake{},Backups:backupFake{err:errors.New("wrong backup")}}
 report,err:=v.Validate(context.Background(),m,pub);if err!=nil{t.Fatal(err)}
 if report.Valid||len(report.Findings)==0||report.Findings[0].Code!=FindingManifestMismatch{t.Fatalf("backup mismatch accepted: %+v",report)}
}

func TestReportSignatureIsIndependentOfFindingAndInventoryOrder(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	first := Report{
		ManifestID: "restore-order",
		Valid:      false,
		CheckedObjects: 2,
		Findings: []Finding{
			{Code: FindingDigestMismatch, ObjectKey: "b", VersionID: "2", Detail: "digest"},
			{Code: FindingMissingVersion, ObjectKey: "a", VersionID: "1", Detail: "missing"},
		},
		OrphanVersions: []InventoryObject{
			{ObjectKey: "z", VersionID: "v2", Size: 2},
			{ObjectKey: "a", VersionID: "v1", Size: 1},
		},
	}
	second := Report{
		ManifestID: "restore-order",
		Valid:      false,
		CheckedObjects: 2,
		Findings: []Finding{
			{Code: FindingMissingVersion, ObjectKey: "a", VersionID: "1", Detail: "missing"},
			{Code: FindingDigestMismatch, ObjectKey: "b", VersionID: "2", Detail: "digest"},
		},
		OrphanVersions: []InventoryObject{
			{ObjectKey: "a", VersionID: "v1", Size: 1},
			{ObjectKey: "z", VersionID: "v2", Size: 2},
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
}
