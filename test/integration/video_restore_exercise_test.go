package integration_test

// The disaster-recovery exercise of ADR-0221, from the recording to the verdict. The validator's own
// test (TestValidateRestoreAgainstIndependentBackupAndReplicationPoint) starts from an environment
// somebody restored; this one makes that environment the way an operator would:
//
//   - a source site: a real Video Recorder on PostgreSQL with WAL archiving and on SeaweedFS under
//     Object Lock, recording sessions received from the proxy's identity;
//   - two backups that know nothing of each other: a base backup plus archived WAL up to a named
//     restore point, and, later, a copy of the object store;
//   - the source destroyed: containers, volumes and network;
//   - PostgreSQL and the object store restored in new containers, on another network;
//   - the Audit Service and Transit (a real OpenBao), which belong to neither site and survive.
//
// What it does not prove: every site runs on one machine, the recordings are synthetic, OpenBao runs
// in development mode, and nobody approves a reopening. It exercises the mechanism of a real
// restore; it is not the restore of a production site.

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"

	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/pkg/mtls/pki"
	recordingv1 "github.com/openbastion/openbastion/proto/recording/v1"
)

const (
	drBucket        = "openbastion-recordings"
	drRestorePoint  = "adr0221_exercise"
	drTransitKey    = "video-recordings"
	drRetentionDays = "365"
	drAuditPort     = "19971"
	drRecorderPort  = "19972"
	drGRPCPort      = "19973"
)

// drScenarios are the reports the validator's test must leave, and the finding each one must hold.
var drScenarios = map[string]string{
	"valid":                              "valid",
	"missing-s3-version":                 "missing_version",
	"ciphertext-digest-mismatch":         "manifest_mismatch",
	"missing-audit-checkpoint":           "checkpoint_missing",
	"historical-transit-key-unavailable": "key_unavailable",
}

func TestVideoRestoreExercise_IndependentBackupsRestoredElsewhere_AreValidatedAndLeftUntouched(t *testing.T) {
	if os.Getenv("VIDEO_RESTORE_EXERCISE") != "1" {
		t.Skip("set VIDEO_RESTORE_EXERCISE=1 to run the ADR-0221 restore exercise (Docker; docs/deployment/video-recording-restore.md)")
	}
	root := repoRoot(t)
	p := newTestPKI(t)
	postgresImage, seaweedImage := drImages(t, root)
	lab := &drLab{prefix: fmt.Sprintf("ob-dr-%d", time.Now().UnixNano())}
	started := time.Now().UTC()
	commit, changed := drCommit(t, root)
	keep := lab.evidence(t)

	auditBin := buildBinary(t, root, "./services/recording-audit/audit-service/cmd/audit-service", "audit-dr")
	recorderBin := buildBinary(t, root, "./services/recording-audit/video-recorder/cmd/video-recorder", "recorder-dr")
	provisionerBin := buildBinary(t, root, "./services/recording-audit/video-recorder/cmd/recording-provisioner", "provisioner-dr")

	// --- What belongs to neither site: Transit and the audit chain.
	independent := lab.network(t, "independent")
	bao := lab.openBaoTLS(t, independent)
	bao.call(http.MethodPost, "/v1/sys/mounts/transit", map[string]string{"type": "transit"})
	bao.call(http.MethodPost, "/v1/transit/keys/"+drTransitKey, map[string]string{"type": "aes256-gcm96"})
	recorderToken := bao.token(t, "recorder", `path "transit/encrypt/`+drTransitKey+`" { capabilities = ["update"] }
path "transit/decrypt/`+drTransitKey+`" { capabilities = ["update"] }
path "auth/token/lookup-self" { capabilities = ["read"] }
path "auth/token/renew-self" { capabilities = ["update"] }`)
	validatorToken := bao.token(t, "restore-validator", `path "transit/decrypt/`+drTransitKey+`" { capabilities = ["update"] }
path "transit/keys/`+drTransitKey+`" { capabilities = ["read"] }`)

	auditPG := lab.postgres(t, p, postgresImage, "audit-pg", independent, lab.secret(t), nil)
	auditDB := auditPG.open(t, "postgres")
	auditURL := "https://127.0.0.1:" + drAuditPort
	startMTLSService(t, root, auditBin, drAuditPort, p, mtls.AuditService, "DATABASE_URL="+auditPG.dsn("postgres", auditPG.password, "postgres"),
		"AUDIT_CHAIN_KEY_HEX="+lab.secret(t), "AUDIT_ANCHOR_FILE="+filepath.Join(t.TempDir(), "anchors.jsonl"), "AUDIT_ANCHOR_INTERVAL_SECONDS=1")

	// --- The source site.
	source := lab.network(t, "source")
	repository := lab.volume(t, "repository") // the PostgreSQL backups: the source writes them, the recovery only reads them
	lab.files(t, postgresImage, repository, 999, nil)
	sourcePG := lab.postgres(t, p, postgresImage, "source-pg", source, lab.secret(t),
		[]string{lab.volume(t, "source-pg-data") + ":/var/lib/postgresql/data", repository + ":/repository"},
		"wal_level=replica", "archive_mode=on", "archive_command=test ! -f /repository/%f && cp %p /repository/%f")
	recorderPassword, validatorPassword := lab.secret(t), lab.secret(t)
	admin := sourcePG.open(t, "postgres")
	drExec(t, admin, `CREATE ROLE video_recorder LOGIN PASSWORD '`+recorderPassword+`'`)
	drExec(t, admin, `CREATE DATABASE video_recorder OWNER video_recorder`)

	recorderS3 := lab.identity(t, "video-recorder", "Read:%s", "Read:%s/*", "Write:%s/*", "List:%s", "GetBucketObjectLockConfiguration:%s", "GetObjectRetention:%s/*")
	provisionerS3 := lab.identity(t, "recording-provisioner", "GetBucketObjectLockConfiguration:%s", "PutBucketObjectLockConfiguration:%s")
	validatorS3 := lab.identity(t, "restore-validator", "Read:%s", "Read:%s/*", "List:%s", "GetBucketObjectLockConfiguration:%s")
	sourceObjects := lab.volume(t, "source-s3-data")
	sourceS3 := lab.seaweed(t, p, seaweedImage, "source-s3", source, sourceObjects, recorderS3, provisionerS3)
	waitUntil(t, 60*time.Second, "the locked bucket", func() bool {
		return strings.Contains(sourceS3.shell("s3.bucket.create -name "+drBucket+" -withLock"), "created bucket "+drBucket)
	})
	s3Env := func(s *drSeaweed, id drIdentity, accessVar, secretVar string) []string {
		return []string{"S3_ENDPOINT=" + s.endpoint, "S3_BUCKET=" + drBucket, "S3_CA_FILE=" + pki.CAFile(p.dir), "S3_TLS_SERVICE=" + mtls.SeaweedFS,
			"S3_RETENTION_DAYS=" + drRetentionDays, accessVar + "=" + id.access, secretVar + "=" + id.secret}
	}
	waitUntil(t, 60*time.Second, "the COMPLIANCE retention of the bucket", func() bool {
		cmd := exec.Command(provisionerBin)
		cmd.Env = append(buildEnv(root), p.env(mtls.RecordingProvisioner, s3Env(sourceS3, provisionerS3, "S3_ACCESS_KEY", "S3_SECRET_KEY")...)...)
		return cmd.Run() == nil
	})
	sourceStore := sourceS3.store(t, p, recorderS3)
	sourceS3.ready(t, sourceStore)

	transitEnv := []string{"TRANSIT_ADDR=" + bao.addr, "TRANSIT_KEY=" + drTransitKey, "TRANSIT_CA_FILE=" + bao.caFile}
	recorderEnv := append(s3Env(sourceS3, recorderS3, "S3_ACCESS_KEY", "S3_SECRET_KEY"), transitEnv...)
	recorder := startMTLSService(t, root, recorderBin, drRecorderPort, p, mtls.VideoRecorder, append(recorderEnv,
		"GRPC_PORT="+drGRPCPort, "DATABASE_URL="+sourcePG.dsn("video_recorder", recorderPassword, "video_recorder"),
		"TRANSIT_TOKEN_FILE="+recorderToken, "AUDIT_URL="+auditURL)...)
	grpcURL := "https://127.0.0.1:" + drGRPCPort
	proxyTLS, err := p.runtime(t, mtls.RDPVNCProxy).GRPCClientTLS(mtls.Peer{URL: grpcURL, Service: mtls.VideoRecorder})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := grpc.NewClient(strings.TrimPrefix(grpcURL, "https://"), grpc.WithTransportCredentials(credentials.NewTLS(proxyTLS)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	proxy := recordingv1.NewVideoRecordingClient(conn)
	sourceDB := sourcePG.open(t, "video_recorder")
	// The validator's role: SELECT on what it reads, and nothing else (no pg_monitor).
	drExec(t, sourceDB, `CREATE ROLE restore_validator LOGIN PASSWORD '`+validatorPassword+`'`)
	drExec(t, sourceDB, `GRANT SELECT ON video_recordings, video_recording_segments, video_recording_segment_intents, schema_migrations TO restore_validator`)

	// Three sessions on either side of the backups: one in the base backup, one that only the
	// archived WAL holds, and one after the recovery point, which PostgreSQL must not bring back.
	const inBase, inWAL, afterPoint = "dr-session-in-base-backup", "dr-session-in-archived-wal", "dr-session-after-recovery-point"
	drRecord(t, proxy, inBase, 3)
	backupStarted := time.Now().UTC()
	lab.docker(t, nil, nil, "exec", "-u", "postgres", sourcePG.container, "pg_basebackup", "-D", "/repository/base", "-X", "stream", "-c", "fast")
	verified := lab.docker(t, nil, nil, "exec", "-u", "postgres", sourcePG.container, "pg_verifybackup", "/repository/base")
	bao.call(http.MethodPost, "/v1/transit/keys/"+drTransitKey+"/rotate", map[string]any{})
	drRecord(t, proxy, inWAL, 2)
	walEnd := drValue[string](t, admin, `SELECT pg_create_restore_point($1)::text`, drRestorePoint)

	// The signed manifest and the catalog are written now, from the source: never from what is restored.
	manifestPublic, manifestPrivate, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	manifest := drManifest{SchemaVersion: "openbastion.video-restore/v1", ManifestID: "adr0221-exercise-" + backupStarted.Format("20060102T150405Z"),
		CreatedAt: time.Now().UTC(), CreatedBy: "independent-backup-exercise",
		PostgreSQL: drPostgresPoint{BackupID: "pg-base-" + backupStarted.Format("20060102T150405Z"), WALStart: sourcePG.backupStart(t, lab), WALEnd: walEnd,
			SystemID:      drValue[string](t, admin, `SELECT system_identifier::text FROM pg_control_system()`),
			SchemaVersion: drValue[string](t, sourceDB, `SELECT to_char(max(version), 'FM000') FROM schema_migrations WHERE component = 'video-recorder'`)}}
	drInventory(t, &manifest, sourceDB, sourceStore)
	if len(manifest.Objects) != 5 || len(manifest.ExternalProofs) != 2 || len(manifest.KeyVersions) != 2 {
		t.Fatalf("the manifest should list 5 segments, 2 checkpoints and 2 Transit versions: %+v", manifest)
	}
	sourcePG.archived(t, admin)
	drRecord(t, proxy, afterPoint, 2)
	sourcePG.archived(t, admin) // the WAL of the last session is in the repository: only the recovery point leaves it out
	sourceMutations := sourceS3.mutations(t)
	if sourceMutations == 0 {
		t.Fatal("the filer logged no change while sessions were recorded: its silence during the validation would prove nothing")
	}

	// The object store is copied later than PostgreSQL's recovery point, as two real backups are.
	stopService(t, recorder.runningService)
	_ = conn.Close()
	lab.docker(t, nil, nil, "stop", "-t", "30", sourceS3.container)
	objectsBackup := filepath.Join(t.TempDir(), "s3-backup.tar")
	objectsSHA256 := lab.archive(t, seaweedImage, sourceObjects, objectsBackup)
	manifest.ObjectStore = drObjectPoint{Provider: "seaweedfs", Bucket: drBucket, BackupID: "s3-" + objectsSHA256[:32], ReplicationPoint: time.Now().UTC().Format(time.RFC3339Nano)}
	manifest.sign(t, "adr0221-exercise-backup", manifestPrivate)
	keep.json("manifest.json", manifest)
	keep.file("manifest.pub.hex", []byte(hex.EncodeToString(manifestPublic)+"\n"))

	// --- The disaster: nothing of the source is left.
	_, _ = sourceDB.Close(), admin.Close()
	for _, c := range []string{"source-pg", "source-s3"} {
		lab.docker(t, nil, nil, "rm", "-f", "-v", lab.name(c))
	}
	lab.docker(t, nil, nil, "volume", "rm", lab.name("source-pg-data"), lab.name("source-s3-data"))
	lab.docker(t, nil, nil, "network", "rm", source)
	for _, listing := range [][]string{{"ps", "-aq"}, {"volume", "ls", "-q"}, {"network", "ls", "-q"}} {
		filter := lab.name("source")
		if left := lab.docker(t, nil, nil, append(listing, "--filter", "name="+filter)...); left != "" && !strings.Contains(left, "-tls") && !strings.Contains(left, "-conf") {
			t.Fatalf("docker %s: the source is still there: %s", listing[0], left)
		}
	}

	// --- The recovery site: two restores, each from its own backup.
	recovery := lab.network(t, "recovery")
	recoveryData := lab.volume(t, "recovery-pg-data")
	lab.docker(t, nil, nil, "run", "--rm", "--user", "999:999", "--entrypoint", "sh", "-v", repository+":/repository:ro", "-v", recoveryData+":/var/lib/postgresql/data", postgresImage, "-c",
		`cp -a /repository/base/. /var/lib/postgresql/data/ && touch /var/lib/postgresql/data/recovery.signal`)
	restoredPG := lab.postgres(t, p, postgresImage, "recovery-pg", recovery, sourcePG.password,
		[]string{recoveryData + ":/var/lib/postgresql/data", repository + ":/repository:ro"},
		"restore_command=cp /repository/%f %p", "recovery_target_name="+drRestorePoint, "recovery_target_action=promote", "log_statement=all", "log_line_prefix=%u|")
	restoredDB := restoredPG.open(t, "video_recorder")
	waitUntil(t, 60*time.Second, "PostgreSQL to reach the recovery point", func() bool {
		return drValue[bool](t, restoredDB, `SELECT NOT pg_is_in_recovery()`)
	})
	var sessions []string
	rows, err := restoredDB.Query(`SELECT session_id FROM video_recordings ORDER BY session_id`)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var s string
		if err := rows.Scan(&s); err != nil {
			t.Fatal(err)
		}
		sessions = append(sessions, s)
	}
	if err := rows.Err(); err != nil || !reflect.DeepEqual(sessions, []string{inWAL, inBase}) {
		t.Fatalf("restored sessions %v (%v): want the one of the base backup and the one of the WAL, not the one after the recovery point", sessions, err)
	}
	recoveryObjects := lab.volume(t, "recovery-s3-data")
	lab.unarchive(t, seaweedImage, recoveryObjects, objectsBackup, objectsSHA256)
	restoredS3 := lab.seaweed(t, p, seaweedImage, "recovery-s3", recovery, recoveryObjects, validatorS3) // the only identity there reads
	restoredStore := restoredS3.store(t, p, validatorS3)
	restoredS3.ready(t, restoredStore)

	// --- The validation, by the test ADR-0221 names, between two inventories.
	manifestFile, publicKeyFile := filepath.Join(keep.dir, "manifest.json"), filepath.Join(keep.dir, "manifest.pub.hex")
	validatorEnv := append(append(s3Env(restoredS3, validatorS3, "S3_RESTORE_ACCESS_KEY", "S3_RESTORE_SECRET_KEY"), transitEnv...),
		"RESTORE_DATABASE_URL="+restoredPG.dsn("restore_validator", validatorPassword, "video_recorder"), "AUDIT_URL="+auditURL, "TRANSIT_TOKEN_FILE="+validatorToken,
		"RESTORE_POSTGRES_BACKUP_ID="+manifest.PostgreSQL.BackupID, "RESTORE_POSTGRES_SYSTEM_ID="+manifest.PostgreSQL.SystemID,
		"RESTORE_POSTGRES_WAL_START="+manifest.PostgreSQL.WALStart, "RESTORE_POSTGRES_WAL_END="+manifest.PostgreSQL.WALEnd,
		"RESTORE_POSTGRES_SCHEMA_VERSION="+manifest.PostgreSQL.SchemaVersion, "RESTORE_OBJECT_PROVIDER="+manifest.ObjectStore.Provider,
		"RESTORE_OBJECT_BUCKET="+manifest.ObjectStore.Bucket, "RESTORE_OBJECT_BACKUP_ID="+manifest.ObjectStore.BackupID,
		"RESTORE_OBJECT_REPLICATION_POINT="+manifest.ObjectStore.ReplicationPoint, "RESTORE_REPORT_SIGNING_KEY_ID=adr0221-exercise-report",
		"RESTORE_TEST_MANIFEST_FILE="+manifestFile, "RESTORE_TEST_MANIFEST_PUBLIC_KEY_FILE="+publicKeyFile)

	envFile := filepath.Join(t.TempDir(), "restore.env")
	if err := os.WriteFile(envFile, []byte(strings.Join(validatorEnv, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	preflight, err := exec.Command("python3", filepath.Join(root, "scripts/video-restore-preflight.py"), "--env-file", envFile).Output()
	if err != nil {
		t.Fatalf("the static preflight refuses the configuration: %v\n%s", err, preflight)
	}
	keep.file("preflight.json", preflight)

	pgBefore, s3Before := restoredPG.state(t, lab, restoredDB), restoredS3.state(t, restoredStore)
	keep.json("postgresql-before.json", pgBefore)
	keep.json("s3-before.json", s3Before)
	transitBefore := bao.keyState()
	keep.json("transit-before.json", transitBefore)
	if len(s3Before.Versions) != 7 || s3Before.MutationEvents != sourceMutations {
		t.Fatalf("the restored bucket should hold 7 versions, and its log the %d changes made at the source and no other: %+v", sourceMutations, s3Before)
	}

	validation := exec.Command("go", "test", "./services/recording-audit/video-recorder/cmd/video-recorder",
		"-run", "^TestValidateRestoreAgainstIndependentBackupAndReplicationPoint$", "-count=1", "-v")
	validation.Dir = root
	validation.Env = append(append(buildEnv(root), p.env(mtls.VideoRecorder, validatorEnv...)...), "RESTORE_CROSS_INTEGRATION=1", "RESTORE_EVIDENCE_DIR="+keep.dir)
	output, validationErr := validation.CombinedOutput()
	t.Logf("%s", output)
	keep.file("validator-test-output.txt", output)
	if validationErr != nil || !bytes.Contains(output, []byte("--- PASS: TestValidateRestoreAgainstIndependentBackupAndReplicationPoint")) {
		t.Fatalf("the validator's test did not pass on the restored site: %v", validationErr)
	}

	pgAfter, s3After := restoredPG.state(t, lab, restoredDB), restoredS3.state(t, restoredStore)
	keep.json("postgresql-after.json", pgAfter)
	keep.json("s3-after.json", s3After)
	if !reflect.DeepEqual(pgBefore, pgAfter) {
		t.Errorf("PostgreSQL changed during the validation:\nbefore %+v\nafter  %+v", pgBefore, pgAfter)
	}
	if !reflect.DeepEqual(s3Before, s3After) {
		t.Errorf("the object store changed during the validation:\nbefore %+v\nafter  %+v", s3Before, s3After)
	}
	statements := restoredPG.statementsOf(t, "restore_validator")
	keep.json("validator-sql-statements.json", statements)
	if statements["SELECT"] == 0 {
		t.Errorf("PostgreSQL logged no SELECT of the validator: the log proves nothing (%v)", statements)
	}
	for verb := range statements {
		if verb != "SELECT" && verb != "SET" {
			t.Errorf("the validator ran a %s statement: %v", verb, statements)
		}
	}

	// --- The reports, kept and signed.
	proofs := map[string]string{} // event id -> manifest id
	for scenario, finding := range drScenarios {
		raw, err := os.ReadFile(filepath.Join(keep.dir, "report-"+scenario+".json"))
		if err != nil {
			t.Errorf("no signed report was kept for %s: %v", scenario, err)
			continue
		}
		var report drReport
		if err := json.Unmarshal(raw, &report); err != nil {
			t.Fatal(err)
		}
		if report.Valid != (finding == "valid") || !report.has(finding) {
			t.Errorf("%s: valid=%v, findings %+v; want %q", scenario, report.Valid, report.Findings, finding)
		}
		if len(report.OrphanVersions) != 2 {
			t.Errorf("%s: %d orphan versions, want the 2 segments recorded after PostgreSQL's recovery point", scenario, len(report.OrphanVersions))
		}
		versions := map[string]string{}
		for _, proof := range report.KeyProofs {
			proofs[proof.AuditEventID] = report.ManifestID
			versions[proof.SessionID] = proof.Version
		}
		if finding != "key_unavailable" && !reflect.DeepEqual(versions, map[string]string{inBase: "1", inWAL: "2"}) {
			t.Errorf("%s: key proofs %v, want one per restored session, each with the Transit version of its time", scenario, versions)
		}
	}
	// --- The identities could not have written, had they tried.
	validatorDB, err := sql.Open("postgres", restoredPG.dsn("restore_validator", validatorPassword, "video_recorder"))
	if err != nil {
		t.Fatal(err)
	}
	defer validatorDB.Close()
	refused := map[string]string{}
	for name, attempt := range map[string]func() error{
		"SQL INSERT": func() error {
			_, err := validatorDB.Exec(`INSERT INTO video_recordings (session_id, key_id, wrapped_dek, status) VALUES ('x', 'x', 'x', 'incomplete')`)
			return err
		},
		"SQL UPDATE":       func() error { _, err := validatorDB.Exec(`UPDATE video_recordings SET status = status`); return err },
		"SQL DELETE":       func() error { _, err := validatorDB.Exec(`DELETE FROM video_recording_segments`); return err },
		"SQL CREATE TABLE": func() error { _, err := validatorDB.Exec(`CREATE TABLE x (y int)`); return err },
		"S3 PutObject": func() error {
			ctx, cancel := drContext()
			defer cancel()
			_, err := restoredStore.Put(ctx, "recordings/v1/"+strings.Repeat("0", 64), []byte("x"))
			return err
		},
		"S3 PutObjectLockConfiguration": func() error {
			ctx, cancel := drContext()
			defer cancel()
			return restoredS3.setRetention(ctx, t, p, validatorS3)
		},
		"S3 DeleteObjectVersion": func() error {
			ctx, cancel := drContext()
			defer cancel()
			return restoredS3.deleteVersion(ctx, t, p, validatorS3, manifest.Objects[0])
		},
	} {
		err := attempt()
		if err == nil || !(strings.Contains(err.Error(), "permission denied") || strings.Contains(err.Error(), "Access Denied")) {
			t.Errorf("%s by the validator's identity: %v, want a refusal of its rights", name, err)
			continue
		}
		refused[name] = err.Error()
	}
	keep.json("refused-writes.json", refused)
	if final := restoredS3.state(t, restoredStore); !reflect.DeepEqual(s3Before, final) {
		t.Errorf("the refused writes changed the object store: %+v", final)
	}

	// --- A store that lies, not a manifest: one byte of one restored object differs from its backup.
	damaged := filepath.Join(t.TempDir(), "s3-damaged.tar")
	damagedObject := drDamage(t, objectsBackup, damaged, restoredStore, manifest.Objects[0])
	damagedObjects := lab.volume(t, "damaged-s3-data")
	lab.unarchive(t, seaweedImage, damagedObjects, damaged, "")
	damagedS3 := lab.seaweed(t, p, seaweedImage, "damaged-s3", recovery, damagedObjects, validatorS3)
	damagedS3.ready(t, damagedS3.store(t, p, validatorS3))
	reportPublic, reportPrivate, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	reportKey := filepath.Join(t.TempDir(), "report.key.hex")
	if err := os.WriteFile(reportKey, []byte(hex.EncodeToString(reportPrivate)), 0o600); err != nil {
		t.Fatal(err)
	}
	command := exec.Command(recorderBin, "validate-restore", "--manifest", manifestFile, "--manifest-public-key-file", publicKeyFile, "--report-private-key-file", reportKey)
	command.Env = append(append(buildEnv(root), p.env(mtls.VideoRecorder, validatorEnv...)...), "S3_ENDPOINT="+damagedS3.endpoint)
	asked := time.Now()
	raw, err := command.Output()
	damagedTook := time.Since(asked).Round(time.Second)
	var damagedReport drReport
	if json.Unmarshal(raw, &damagedReport) != nil || err == nil || damagedReport.Valid || !(damagedReport.has("missing_version") || damagedReport.has("digest_mismatch")) {
		t.Errorf("a damaged object (%s) must block the restore: %v\n%s", damagedObject, err, raw)
	}
	// The control of the inventories: on a restored store, the change log does see a write.
	before := damagedS3.mutations(t)
	answer := damagedS3.shell("fs.mkdir /buckets/" + drBucket + "/control")
	if after := damagedS3.mutations(t); after != before+1 {
		t.Errorf("one write took the change log from %d to %d events: its silence during the validation proves nothing (%s)", before, after, answer)
	}
	keep.file("report-damaged-object.json", raw)
	keep.file("report-damaged-object.pub.hex", []byte(hex.EncodeToString(reportPublic)+"\n"))

	for _, proof := range damagedReport.KeyProofs {
		proofs[proof.AuditEventID] = damagedReport.ManifestID
	}

	// --- What survives both sites: the audit events, one per proof the reports name, and the keys.
	events := drAuditEvents(t, auditDB)
	keep.json("audit-events.json", events)
	if len(events) != len(proofs) {
		t.Errorf("%d proof events in the audit chain, %d named by the signed reports", len(events), len(proofs))
	}
	for _, e := range events {
		if proofs[e.ID] != e.Details["manifest_id"] || e.Emitter != mtls.VideoRecorder || !e.Success {
			t.Errorf("audit event %+v does not match the report that names it (manifest %q)", e, proofs[e.ID])
		}
	}
	status, chain := mustCall(t, p.clientAs(t, mtls.AdminCLI), http.MethodGet, auditURL+"/audit/v1/verify-chain", nil)
	if status != http.StatusOK {
		t.Errorf("verify-chain by admin-cli: %d %s", status, chain)
	}
	keep.json("audit-chain.json", map[string]any{"route": "GET /audit/v1/verify-chain", "caller": mtls.AdminCLI, "status": status})
	transitAfter := bao.keyState()
	keep.json("transit-after.json", transitAfter)
	if versions, _ := transitAfter["keys"].(map[string]any); len(versions) != 2 || !reflect.DeepEqual(transitBefore, transitAfter) {
		t.Errorf("the Transit key changed during the exercise, or lost a version:\nbefore %v\nafter  %v", transitBefore, transitAfter)
	}

	keep.json("exercise.json", map[string]any{
		"adr": "ADR-0221", "issue": "https://github.com/openbastion/openbastion/issues/595",
		"commit": commit, "uncommitted_changes": changed, "started_at": started, "finished_at": time.Now().UTC(),
		"scope": "laboratory: independent backups and restores in separate containers, volumes and networks of one machine; synthetic recordings; OpenBao in development mode; no reopening approved",
		"tools": map[string]string{"go": runtime.Version(), "docker": lab.docker(t, nil, nil, "version", "-f", "{{.Server.Version}}"),
			"postgresql": drValue[string](t, restoredDB, `SELECT version()`), "postgresql_image": postgresImage, "seaweedfs_image": seaweedImage, "openbao_image": openBaoImage},
		"postgresql_backup": map[string]any{"coordinates": manifest.PostgreSQL, "method": "pg_basebackup and archived WAL", "restore_point": drRestorePoint, "pg_verifybackup": verified},
		"object_backup":     map[string]any{"coordinates": manifest.ObjectStore, "method": "copy of the stopped store's volume", "archive_sha256": objectsSHA256},
		"source_site":       map[string]any{"network": source, "destroyed_before_restore": true, "filer_mutation_events_while_recording": sourceMutations},
		"recovery_site":     map[string]any{"network": recovery, "postgresql": restoredPG.container, "object_store": restoredS3.container},
		"independent":       map[string]any{"network": independent, "audit": "audit-service over mTLS, on its own PostgreSQL", "transit_versions": manifest.KeyVersions},
		"sessions":          map[string]string{inBase: "in the base backup", inWAL: "in the archived WAL only", afterPoint: "after the recovery point: in the object store only, reported as orphan versions"},
		"damaged_object":    map[string]string{"change": damagedObject, "validation_took": damagedTook.String()},
	})
	review := exec.Command("go", "test", "./services/recording-audit/video-recorder/internal/restore", "-run", "^TestRestoreEvidence_", "-count=1", "-v")
	review.Dir, review.Env = root, append(buildEnv(root), "RESTORE_EVIDENCE_DIR="+keep.dir)
	if out, err := review.CombinedOutput(); err != nil || !bytes.Contains(out, []byte("--- PASS: TestRestoreEvidence_")) {
		t.Errorf("the kept evidence does not verify: %v\n%s", err, out)
	}
	keep.check(t, lab)
	var kept []string
	entries, _ := os.ReadDir(keep.dir)
	for _, e := range entries {
		kept = append(kept, e.Name())
	}
	sort.Strings(kept)
	t.Logf("evidence in %s: %s", keep.dir, strings.Join(kept, ", "))
}
