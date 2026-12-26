package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/openbastion/openbastion/pkg/dbpool"
	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/pkg/transit"
	"github.com/openbastion/openbastion/services/recording-audit/video-recorder/internal/infrastructure"
	"github.com/openbastion/openbastion/services/recording-audit/video-recorder/internal/restore"
	"github.com/spf13/cobra"
)

const maxRestoreManifestBytes = 16 << 20

func newValidateRestoreCommand() *cobra.Command {
	var manifestPath string
	var manifestPublicKeyPath string
	var reportPrivateKeyPath string
	cmd := &cobra.Command{
		Use:   "validate-restore",
		Short: "Valide une restauration PostgreSQL et S3 en lecture seule",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if manifestPath == "" || manifestPublicKeyPath == "" || reportPrivateKeyPath == "" {
				return errors.New("--manifest, --manifest-public-key-file and --report-private-key-file are required")
			}
			return runValidateRestore(cmd.Context(), cmd.OutOrStdout(), manifestPath, manifestPublicKeyPath, reportPrivateKeyPath)
		},
	}
	cmd.Flags().StringVar(&manifestPath, "manifest", "", "Manifeste de restauration signé")
	cmd.Flags().StringVar(&manifestPublicKeyPath, "manifest-public-key-file", "", "Fichier hexadécimal de la clé publique du manifeste")
	cmd.Flags().StringVar(&reportPrivateKeyPath, "report-private-key-file", "", "Fichier 0600 contenant la clé privée Ed25519 du rapport")
	return cmd
}

func runValidateRestore(parent context.Context, output io.Writer, manifestPath, manifestPublicKeyPath, reportPrivateKeyPath string) error {
	ctx, cancel := context.WithTimeout(parent, 30*time.Minute)
	defer cancel()

	manifestBytes, err := readBoundedFile(manifestPath, maxRestoreManifestBytes)
	if err != nil {
		return fmt.Errorf("reading restore manifest: %w", err)
	}
	var manifest restore.Manifest
	decoder := json.NewDecoder(bytes.NewReader(manifestBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&manifest); err != nil {
		return fmt.Errorf("decoding restore manifest: %w", err)
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return errors.New("restore manifest contains trailing JSON data")
	}

	manifestPublicKeyBytes, err := readHexKeyFile(manifestPublicKeyPath, false)
	if err != nil {
		return fmt.Errorf("reading manifest verification key: %w", err)
	}
	if len(manifestPublicKeyBytes) != ed25519.PublicKeySize {
		return errors.New("manifest public key must contain exactly 32 bytes")
	}
	reportPrivateKeyBytes, err := readHexKeyFile(reportPrivateKeyPath, true)
	if err != nil {
		return fmt.Errorf("reading report signing key: %w", err)
	}
	if len(reportPrivateKeyBytes) != ed25519.PrivateKeySize {
		return errors.New("restore report private key must contain exactly 64 bytes")
	}

	runtime, err := mtls.Setup(mtls.VideoRecorder)
	if err != nil {
		return fmt.Errorf("initializing Video Recorder mTLS identity: %w", err)
	}
	trustDomain := mtls.DefaultTrustDomain
	if runtime.Credentials() != nil {
		trustDomain = runtime.Credentials().TrustDomain()
	}

	dsn := os.Getenv("RESTORE_DATABASE_URL")
	if dsn == "" {
		return errors.New("RESTORE_DATABASE_URL is required; the validator never uses the recorder write credential")
	}
	poolConfig, err := dbpool.ParseEnv(os.LookupEnv)
	if err != nil {
		return fmt.Errorf("database pool configuration: %w", err)
	}
	db, err := infrastructure.OpenPostgresReadOnly(ctx, dsn, poolConfig)
	if err != nil {
		return fmt.Errorf("opening read-only restored PostgreSQL database: %w", err)
	}
	defer db.Close()

	accessKey, secretKey := os.Getenv("S3_RESTORE_ACCESS_KEY"), os.Getenv("S3_RESTORE_SECRET_KEY")
	if accessKey == "" || secretKey == "" {
		return errors.New("S3_RESTORE_ACCESS_KEY and S3_RESTORE_SECRET_KEY are required")
	}
	objects, err := infrastructure.NewS3ReadOnlyObjectStore(
		os.Getenv("S3_ENDPOINT"), os.Getenv("S3_BUCKET"), accessKey, secretKey,
		os.Getenv("S3_CA_FILE"), os.Getenv("S3_TLS_SERVICE"), trustDomain,
		runtime.Credentials(), strictBoolEnv("S3_ALLOW_HTTP", false),
	)
	if err != nil {
		return fmt.Errorf("configuring read-only S3 restore access: %w", err)
	}
	if err := objects.RequireDefaultRetention(uint(boundedIntEnv("S3_RETENTION_DAYS", 365, 1, 36500))); err != nil {
		return err
	}
	readyCtx, readyCancel := context.WithTimeout(ctx, 15*time.Second)
	err = objects.Ready(readyCtx)
	readyCancel()
	if err != nil {
		return fmt.Errorf("restored S3 bucket WORM readiness: %w", err)
	}

	auditService, err := serviceUpstream(runtime, mtls.AuditService, envOr("AUDIT_URL", runtime.DefaultAddress(mtls.AuditService, "127.0.0.1:8082")))
	if err != nil {
		return fmt.Errorf("configuring Audit Service mTLS client: %w", err)
	}
	transitClient, configured, err := transit.FromEnv(os.Getenv)
	if err != nil {
		return fmt.Errorf("Transit configuration: %w", err)
	}
	if !configured || transitClient == nil {
		return errors.New("Transit is required to verify historical recording key versions")
	}

	expected := infrastructure.RestoreBackupCoordinates{
		PostgreSQLBackupID:      os.Getenv("RESTORE_POSTGRES_BACKUP_ID"),
		PostgreSQLSystemID:      os.Getenv("RESTORE_POSTGRES_SYSTEM_ID"),
		PostgreSQLWALStart:      os.Getenv("RESTORE_POSTGRES_WAL_START"),
		PostgreSQLWALEnd:        os.Getenv("RESTORE_POSTGRES_WAL_END"),
		PostgreSQLSchemaVersion: os.Getenv("RESTORE_POSTGRES_SCHEMA_VERSION"),
		ObjectProvider:          os.Getenv("RESTORE_OBJECT_PROVIDER"),
		ObjectBucket:            os.Getenv("RESTORE_OBJECT_BUCKET"),
		ObjectBackupID:          os.Getenv("RESTORE_OBJECT_BACKUP_ID"),
		ObjectReplicationPoint:  os.Getenv("RESTORE_OBJECT_REPLICATION_POINT"),
	}
	audit := &infrastructure.AuditHTTPClient{BaseURL: auditService.BaseURL, Client: auditService.Client}
	validator := restore.Validator{
		Objects:            objects,
		Inventory:          objects,
		Catalog:            infrastructure.NewPostgresStore(db),
		Proofs:             infrastructure.AuditCheckpointProofReader{Audit: audit},
		Keys:               infrastructure.TransitKeyAvailability{Client: transitClient},
		KeyCatalog:         infrastructure.NewPostgresStore(db),
		KeyProofAuditor:    infrastructure.AuditKeyProofRecorder{Audit: audit},
		Backups:            infrastructure.RestoreBackupIdentityVerifier{DB: db, Objects: objects, Expected: expected},
		Intents:            infrastructure.NewPostgresStore(db),
		PendingGracePeriod: boundedDurationEnv("RESTORE_PENDING_INTENT_GRACE", 10*time.Minute, time.Minute, 24*time.Hour),
	}
	report, err := validator.Validate(ctx, manifest, manifestPublicKeyBytes)
	if err != nil {
		return fmt.Errorf("restore validation could not complete: %w", err)
	}
	reportKeyID := strings.TrimSpace(os.Getenv("RESTORE_REPORT_SIGNING_KEY_ID"))
	if reportKeyID == "" {
		return errors.New("RESTORE_REPORT_SIGNING_KEY_ID is required")
	}
	if err := report.Sign(reportKeyID, ed25519.PrivateKey(reportPrivateKeyBytes)); err != nil {
		return fmt.Errorf("signing restore validation report: %w", err)
	}
	if err := report.Verify(ed25519.PrivateKey(reportPrivateKeyBytes).Public().(ed25519.PublicKey)); err != nil {
		return fmt.Errorf("verifying signed restore report: %w", err)
	}
	encoder := json.NewEncoder(output)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(report); err != nil {
		return fmt.Errorf("writing signed restore report: %w", err)
	}
	if !report.Valid {
		return errors.New("restore validation failed; replay remains blocked")
	}
	return nil
}

func readBoundedFile(path string, limit int64) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("file exceeds %d bytes", limit)
	}
	return data, nil
}

func readHexKeyFile(path string, requirePrivate bool) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("key file must be a regular file")
	}
	if requirePrivate && info.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("private key file permissions must be 0600 or stricter, got %#o", info.Mode().Perm())
	}
	raw, err := io.ReadAll(io.LimitReader(file, 257))
	if err != nil {
		return nil, err
	}
	if len(raw) > 256 {
		return nil, errors.New("key file exceeds 256 bytes")
	}
	key, err := hex.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil {
		return nil, errors.New("key file must contain hexadecimal only")
	}
	return key, nil
}
