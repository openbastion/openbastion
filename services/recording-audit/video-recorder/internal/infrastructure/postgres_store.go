package infrastructure

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"log"
	"math"
	"time"

	pq "github.com/lib/pq"

	"github.com/openbastion/openbastion/pkg/dbpool"
	"github.com/openbastion/openbastion/pkg/migrate"
	"github.com/openbastion/openbastion/services/recording-audit/video-recorder/internal/domain"
	"github.com/openbastion/openbastion/services/recording-audit/video-recorder/migrations"
)

func OpenPostgres(ctx context.Context, dsn string) (*sql.DB, error) {
	return OpenPostgresWithPoolConfig(ctx, dsn, dbpool.Defaults())
}

// OpenPostgresWithPoolConfig applies the limits read by the service entry point (ADR-0135).
func OpenPostgresWithPoolConfig(ctx context.Context, dsn string, config dbpool.Config) (*sql.DB, error) {
	db, err := openPool(dsn, config)
	if err != nil {
		return nil, err
	}
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	result, err := migrate.Apply(ctx, db, "video-recorder", migrations.Files)
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	result.Log("video-recorder", log.Printf)
	return db, nil
}

// OpenPostgresReadOnly opens a validation-only pool without applying migrations. The
// configured database role must be SELECT-only; the privilege checks below reject elevated
// roles and write privileges before any restore metadata is read.
func OpenPostgresReadOnly(ctx context.Context, dsn string, config dbpool.Config) (*sql.DB, error) {
	db, err := openPool(dsn, config)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("connecting to restored PostgreSQL database: %w", err)
	}
	var elevated, databaseCreate, schemaCreate, tableWrite bool
	err = db.QueryRowContext(ctx, `
		SELECT r.rolsuper OR r.rolcreatedb OR r.rolcreaterole OR r.rolreplication OR r.rolbypassrls,
			has_database_privilege(current_user, current_database(), 'CREATE'),
			has_schema_privilege(current_user, current_schema(), 'CREATE'),
			COALESCE((
				SELECT bool_or(
					has_table_privilege(current_user, format('%I.%I', t.schemaname, t.tablename), 'INSERT') OR
					has_table_privilege(current_user, format('%I.%I', t.schemaname, t.tablename), 'UPDATE') OR
					has_table_privilege(current_user, format('%I.%I', t.schemaname, t.tablename), 'DELETE') OR
					has_table_privilege(current_user, format('%I.%I', t.schemaname, t.tablename), 'TRUNCATE')
				)
				FROM pg_tables t
				WHERE t.schemaname = current_schema()
					AND t.tablename IN ('video_recordings', 'video_recording_segments',
						'video_recording_manifest', 'video_recording_segment_intents',
						'video_recording_checkpoint_outbox', 'schema_migrations')
			), false)
		FROM pg_roles r WHERE r.rolname = current_user`).Scan(&elevated, &databaseCreate, &schemaCreate, &tableWrite)
	if err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("checking restore database role privileges: %w", err)
	}
	if elevated || databaseCreate || schemaCreate || tableWrite {
		_ = db.Close()
		return nil, errors.New("restore database role is not strictly read-only")
	}
	if _, err := db.ExecContext(ctx, "SET default_transaction_read_only = on"); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("enabling read-only PostgreSQL transactions: %w", err)
	}
	return db, nil
}

type PostgresStore struct{ db *sql.DB }

func NewPostgresStore(db *sql.DB) *PostgresStore { return &PostgresStore{db: db} }

type videoSnapshotQuerier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

func (s *PostgresStore) BeginRecording(ctx context.Context, sessionID, keyID string, wrappedDEK []byte) error {
	if sessionID == "" || keyID == "" || len(wrappedDEK) == 0 {
		return domain.ErrInvalidSegment
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO video_recordings
		(session_id, key_id, wrapped_dek, status, last_sequence)
		VALUES ($1, $2, $3, 'incomplete', 0)`, sessionID, keyID, wrappedDEK)
	if err != nil {
		var pqErr interface{ SQLState() string }
		if errors.As(err, &pqErr) && pqErr.SQLState() == "23505" {
			return domain.ErrAlreadyExists
		}
		return fmt.Errorf("inserting video recording: %w", err)
	}
	return nil
}

func (s *PostgresStore) CreateSegmentWriteIntent(ctx context.Context, intent domain.SegmentWriteIntent) error {
	if intent.IntentID == "" || intent.SessionID == "" || intent.FirstSequence < 1 || intent.LastSequence < intent.FirstSequence ||
		intent.ObjectKey == "" || len(intent.CiphertextSHA256) != sha256.Size {
		return domain.ErrInvalidSegment
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("beginning segment write intent: %w", err)
	}
	defer tx.Rollback()
	var status string
	var last int64
	if err := tx.QueryRowContext(ctx, `SELECT status, last_sequence FROM video_recordings WHERE session_id = $1 FOR UPDATE`, intent.SessionID).Scan(&status, &last); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return domain.ErrNotFound
		}
		return fmt.Errorf("locking recording for write intent: %w", err)
	}
	var existingStatus string
	existingErr := tx.QueryRowContext(ctx, `SELECT status FROM video_recording_segment_intents
		WHERE session_id = $1 AND first_sequence = $2 AND status IN ('pending', 'integrity_failed') FOR UPDATE`,
		intent.SessionID, intent.FirstSequence).Scan(&existingStatus)
	if existingErr == nil {
		if existingStatus == "pending" {
			return domain.ErrUnavailable
		}
		return domain.ErrIntegrity
	}
	if !errors.Is(existingErr, sql.ErrNoRows) {
		return fmt.Errorf("checking active segment write intent: %w", existingErr)
	}
	if status != "incomplete" || intent.FirstSequence != last+1 {
		return domain.ErrConflict
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO video_recording_segment_intents
		(intent_id, session_id, first_sequence, last_sequence, object_key, ciphertext_sha256, status)
		VALUES ($1, $2, $3, $4, $5, $6, 'pending')`, intent.IntentID, intent.SessionID,
		intent.FirstSequence, intent.LastSequence, intent.ObjectKey, intent.CiphertextSHA256)
	if err != nil {
		var pqErr interface{ SQLState() string }
		if errors.As(err, &pqErr) && pqErr.SQLState() == "23505" {
			return domain.ErrConflict
		}
		return fmt.Errorf("persisting segment write intent: %w", err)
	}
	if err := insertSegmentIntentAuditEvent(ctx, tx, intent, "prepared"); err != nil {
		return err
	}
	return tx.Commit()
}

// CompleteSegmentWriteIntent commits the segment, manifest, checkpoint and intent state together.
func (s *PostgresStore) CompleteSegmentWriteIntent(ctx context.Context, intentID, leaseOwner string, segment domain.SegmentMetadata) error {
	if intentID == "" || segment.SessionID == "" || segment.FirstSequence < 1 || segment.LastSequence < segment.FirstSequence ||
		segment.ObjectKey == "" || segment.VersionID == "" || len(segment.SHA256) != sha256.Size {
		return domain.ErrInvalidSegment
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("beginning segment intent finalization: %w", err)
	}
	defer tx.Rollback()
	var intentSession, objectKey, intentStatus string
	var currentLeaseOwner sql.NullString
	var leaseUntil sql.NullTime
	var first, last int64
	var expectedDigest []byte
	if err := tx.QueryRowContext(ctx, `SELECT session_id, first_sequence, last_sequence, object_key, ciphertext_sha256, status, lease_owner, lease_until
		FROM video_recording_segment_intents WHERE intent_id = $1 FOR UPDATE`, intentID).
		Scan(&intentSession, &first, &last, &objectKey, &expectedDigest, &intentStatus, &currentLeaseOwner, &leaseUntil); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return domain.ErrNotFound
		}
		return fmt.Errorf("locking segment write intent: %w", err)
	}
	if intentStatus == "completed" {
		var existingKey, existingVersion string
		var existingFirst, existingLast int64
		var existingDigest []byte
		err := tx.QueryRowContext(ctx, `SELECT object_key, s3_version_id, first_sequence, last_sequence, ciphertext_sha256
			FROM video_recording_segments WHERE write_intent_id = $1`, intentID).
			Scan(&existingKey, &existingVersion, &existingFirst, &existingLast, &existingDigest)
		if err == nil && existingKey == segment.ObjectKey && existingVersion == segment.VersionID &&
			existingFirst == segment.FirstSequence && existingLast == segment.LastSequence && bytes.Equal(existingDigest, segment.SHA256) {
			return tx.Commit()
		}
		return domain.ErrIntegrity
	}
	if intentStatus != "pending" || intentSession != segment.SessionID || first != segment.FirstSequence ||
		last != segment.LastSequence || objectKey != segment.ObjectKey || !bytes.Equal(expectedDigest, segment.SHA256) {
		return domain.ErrIntegrity
	}
	if leaseOwner == "" {
		if currentLeaseOwner.Valid {
			return domain.ErrConflict
		}
	} else if !currentLeaseOwner.Valid || currentLeaseOwner.String != leaseOwner || !leaseUntil.Valid || !leaseUntil.Time.After(time.Now()) {
		return domain.ErrConflict
	}
	var status, manifestStatus string
	var recordingLast, manifestSequence int64
	var manifestHead []byte
	if err := tx.QueryRowContext(ctx, `SELECT status, last_sequence, manifest_sequence, manifest_head, manifest_status
		FROM video_recordings WHERE session_id = $1 FOR UPDATE`, segment.SessionID).
		Scan(&status, &recordingLast, &manifestSequence, &manifestHead, &manifestStatus); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return domain.ErrNotFound
		}
		return fmt.Errorf("locking recording for intent finalization: %w", err)
	}
	if status != "incomplete" || segment.FirstSequence != recordingLast+1 {
		return domain.ErrConflict
	}
	if manifestStatus != "verified" {
		return domain.ErrIntegrity
	}
	if _, err := s.verifyManifestFrom(ctx, tx, segment.SessionID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO video_recording_segments
		(session_id, first_sequence, last_sequence, object_key, s3_version_id, ciphertext_sha256, write_intent_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`, segment.SessionID, segment.FirstSequence,
		segment.LastSequence, segment.ObjectKey, segment.VersionID, segment.SHA256, intentID); err != nil {
		return fmt.Errorf("inserting intent-backed segment metadata: %w", err)
	}
	manifestSequence++
	digest := videoManifestDigest(segment.SessionID, manifestSequence, segment.FirstSequence, segment.LastSequence, segment.ObjectKey, segment.SHA256, manifestHead)
	if _, err := tx.ExecContext(ctx, `INSERT INTO video_recording_manifest
		(session_id, manifest_sequence, first_sequence, last_sequence, object_key, ciphertext_sha256, previous_digest, digest)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, segment.SessionID, manifestSequence, segment.FirstSequence,
		segment.LastSequence, segment.ObjectKey, segment.SHA256, manifestHead, digest); err != nil {
		return fmt.Errorf("inserting intent-backed manifest entry: %w", err)
	}
	operationID, err := videoOperationID()
	if err != nil {
		return fmt.Errorf("generating video checkpoint operation id: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO video_recording_checkpoint_outbox
		(operation_id, session_id, last_sequence, head_digest, status, attempts, next_attempt_at)
		VALUES ($1, $2, $3, $4, 'pending', 0, now())`, operationID, segment.SessionID, segment.LastSequence, digest); err != nil {
		return fmt.Errorf("persisting intent-backed checkpoint outbox: %w", err)
	}
	result, err := tx.ExecContext(ctx, `UPDATE video_recordings SET last_sequence = $2, manifest_sequence = $3, manifest_head = $4
		WHERE session_id = $1 AND status = 'incomplete' AND last_sequence = $5 AND manifest_sequence = $6`,
		segment.SessionID, segment.LastSequence, manifestSequence, digest, recordingLast, manifestSequence-1)
	if err != nil {
		return fmt.Errorf("updating recording after intent finalization: %w", err)
	}
	updated, err := result.RowsAffected()
	if err != nil || updated != 1 {
		return domain.ErrConflict
	}
	result, err = tx.ExecContext(ctx, `UPDATE video_recording_segment_intents SET status = 'completed', completed_at = now(),
		updated_at = now(), lease_owner = NULL, lease_until = NULL, last_error = NULL
		WHERE intent_id = $1 AND status = 'pending'`, intentID)
	if err != nil {
		return fmt.Errorf("completing segment write intent: %w", err)
	}
	updated, err = result.RowsAffected()
	if err != nil || updated != 1 {
		return domain.ErrConflict
	}
	if err := insertSegmentIntentAuditEvent(ctx, tx, domain.SegmentWriteIntent{IntentID: intentID, SessionID: segment.SessionID,
		FirstSequence: segment.FirstSequence, LastSequence: segment.LastSequence, CiphertextSHA256: segment.SHA256}, "recovered"); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *PostgresStore) ClaimPendingSegmentWriteIntents(ctx context.Context, owner string, limit int, lease, minimumAge time.Duration) ([]domain.SegmentWriteIntent, error) {
	if owner == "" || len(owner) > 128 || limit < 1 || limit > 1000 || lease < time.Second || lease > 10*time.Minute || minimumAge < 0 || minimumAge > 24*time.Hour {
		return nil, domain.ErrInvalidSegment
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `WITH candidates AS (
		SELECT intent_id FROM video_recording_segment_intents
		WHERE status = 'pending' AND next_attempt_at <= now() AND created_at <= now() - make_interval(secs => $4)
			AND (lease_until IS NULL OR lease_until < now())
		ORDER BY created_at, intent_id LIMIT $1 FOR UPDATE SKIP LOCKED
	) UPDATE video_recording_segment_intents i SET lease_owner = $2, lease_until = now() + make_interval(secs => $3),
		attempts = attempts + 1, updated_at = now()
	FROM candidates c WHERE i.intent_id = c.intent_id
	RETURNING i.intent_id, i.session_id, i.first_sequence, i.last_sequence, i.object_key,
		i.ciphertext_sha256, i.status, i.attempts, i.next_attempt_at, i.created_at, i.lease_owner, i.lease_until`,
		limit, owner, lease.Seconds(), minimumAge.Seconds())
	if err != nil {
		return nil, fmt.Errorf("claiming pending segment write intents: %w", err)
	}
	defer rows.Close()
	var intents []domain.SegmentWriteIntent
	for rows.Next() {
		var item domain.SegmentWriteIntent
		if err := rows.Scan(&item.IntentID, &item.SessionID, &item.FirstSequence, &item.LastSequence, &item.ObjectKey,
			&item.CiphertextSHA256, &item.Status, &item.Attempts, &item.NextAttemptAt, &item.CreatedAt, &item.LeaseOwner, &item.LeaseUntil); err != nil {
			return nil, err
		}
		intents = append(intents, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return intents, nil
}

func (s *PostgresStore) RetrySegmentWriteIntent(ctx context.Context, intentID, owner string, cause error, delay time.Duration) error {
	if intentID == "" || owner == "" || delay < time.Second || delay > 24*time.Hour {
		return domain.ErrInvalidSegment
	}
	reason := "retryable dependency failure"
	if cause != nil {
		reason = cause.Error()
	}
	if len(reason) > 512 {
		reason = reason[:512]
	}
	result, err := s.db.ExecContext(ctx, `UPDATE video_recording_segment_intents SET next_attempt_at = now() + make_interval(secs => $3),
		lease_owner = NULL, lease_until = NULL, last_error = $4, updated_at = now()
		WHERE intent_id = $1 AND status = 'pending' AND lease_owner = $2`, intentID, owner, delay.Seconds(), reason)
	if err != nil {
		return err
	}
	updated, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if updated != 1 {
		return domain.ErrConflict
	}
	return nil
}

func (s *PostgresStore) AbandonSegmentWriteIntent(ctx context.Context, intentID, owner string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	intent, err := lockSegmentWriteIntent(ctx, tx, intentID, owner)
	if err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, `UPDATE video_recording_segment_intents SET status = 'abandoned', lease_owner = NULL,
		lease_until = NULL, updated_at = now(), last_error = 'no matching S3 version after recovery grace period'
		WHERE intent_id = $1 AND status = 'pending' AND lease_owner = $2`, intentID, owner)
	if err != nil {
		return err
	}
	updated, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if updated != 1 {
		return domain.ErrConflict
	}
	if err := insertSegmentIntentAuditEvent(ctx, tx, intent, "abandoned"); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *PostgresStore) FailSegmentWriteIntentIntegrity(ctx context.Context, intentID, owner, reason string) error {
	if len(reason) > 512 {
		reason = reason[:512]
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	intent, err := lockSegmentWriteIntent(ctx, tx, intentID, owner)
	if err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, `UPDATE video_recording_segment_intents SET status = 'integrity_failed', lease_owner = NULL,
		lease_until = NULL, updated_at = now(), last_error = $3
		WHERE intent_id = $1 AND status = 'pending' AND lease_owner = $2`, intentID, owner, reason)
	if err != nil {
		return err
	}
	updated, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if updated != 1 {
		return domain.ErrConflict
	}
	if err := insertSegmentIntentAuditEvent(ctx, tx, intent, "integrity_failed"); err != nil {
		return err
	}
	return tx.Commit()
}

func lockSegmentWriteIntent(ctx context.Context, tx *sql.Tx, intentID, owner string) (domain.SegmentWriteIntent, error) {
	var intent domain.SegmentWriteIntent
	var leaseOwner sql.NullString
	var leaseUntil sql.NullTime
	err := tx.QueryRowContext(ctx, `SELECT intent_id, session_id, first_sequence, last_sequence, object_key, ciphertext_sha256,
		status, attempts, created_at, lease_owner, lease_until FROM video_recording_segment_intents WHERE intent_id = $1 FOR UPDATE`, intentID).
		Scan(&intent.IntentID, &intent.SessionID, &intent.FirstSequence, &intent.LastSequence, &intent.ObjectKey,
			&intent.CiphertextSHA256, &intent.Status, &intent.Attempts, &intent.CreatedAt, &leaseOwner, &leaseUntil)
	if errors.Is(err, sql.ErrNoRows) {
		return intent, domain.ErrNotFound
	}
	if err != nil {
		return intent, err
	}
	if intent.Status != "pending" || !leaseOwner.Valid || leaseOwner.String != owner || !leaseUntil.Valid || !leaseUntil.Time.After(time.Now()) {
		return intent, domain.ErrConflict
	}
	return intent, nil
}

func insertSegmentIntentAuditEvent(ctx context.Context, tx *sql.Tx, intent domain.SegmentWriteIntent, eventType string) error {
	if intent.IntentID == "" || intent.SessionID == "" || len(intent.CiphertextSHA256) != sha256.Size {
		return domain.ErrInvalidSegment
	}
	eventID := intent.IntentID + ":" + eventType
	_, err := tx.ExecContext(ctx, `INSERT INTO video_recording_intent_audit_outbox
		(event_id, intent_id, event_type, session_id, first_sequence, last_sequence, ciphertext_sha256)
		VALUES ($1, $2, $3, $4, $5, $6, $7) ON CONFLICT (event_id) DO NOTHING`, eventID, intent.IntentID,
		eventType, intent.SessionID, intent.FirstSequence, intent.LastSequence, intent.CiphertextSHA256)
	if err != nil {
		return fmt.Errorf("persisting segment intent audit event %s: %w", eventType, err)
	}
	return nil
}

func (s *PostgresStore) ClaimSegmentIntentAuditEvents(ctx context.Context, owner string, limit int, lease time.Duration) ([]domain.SegmentIntentAuditEvent, error) {
	if owner == "" || len(owner) > 128 || limit < 1 || limit > 1000 || lease < time.Second || lease > 10*time.Minute {
		return nil, domain.ErrInvalidSegment
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `WITH candidates AS (
		SELECT event_id FROM video_recording_intent_audit_outbox WHERE status = 'pending' AND next_attempt_at <= now()
		AND (lease_until IS NULL OR lease_until < now()) ORDER BY created_at, event_id LIMIT $1 FOR UPDATE SKIP LOCKED
	) UPDATE video_recording_intent_audit_outbox e SET lease_owner = $2, lease_until = now() + make_interval(secs => $3),
		attempts = attempts + 1 FROM candidates c WHERE e.event_id = c.event_id
	RETURNING e.event_id, e.intent_id, e.event_type, e.session_id, e.first_sequence, e.last_sequence, e.ciphertext_sha256, e.attempts, e.lease_owner`,
		limit, owner, lease.Seconds())
	if err != nil {
		return nil, fmt.Errorf("claiming segment intent audit events: %w", err)
	}
	var events []domain.SegmentIntentAuditEvent
	for rows.Next() {
		var event domain.SegmentIntentAuditEvent
		if err := rows.Scan(&event.EventID, &event.IntentID, &event.EventType, &event.SessionID, &event.FirstSequence,
			&event.LastSequence, &event.SHA256, &event.Attempts, &event.LeaseOwner); err != nil {
			rows.Close()
			return nil, err
		}
		events = append(events, event)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return events, nil
}

func (s *PostgresStore) MarkSegmentIntentAuditEventDelivered(ctx context.Context, eventID, owner string) error {
	result, err := s.db.ExecContext(ctx, `UPDATE video_recording_intent_audit_outbox SET status = 'delivered', delivered_at = now(),
		lease_owner = NULL, lease_until = NULL, last_error = NULL WHERE event_id = $1 AND status = 'pending' AND lease_owner = $2`, eventID, owner)
	if err != nil {
		return err
	}
	updated, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if updated != 1 {
		return domain.ErrConflict
	}
	return nil
}

func (s *PostgresStore) RetrySegmentIntentAuditEvent(ctx context.Context, eventID, owner string, cause error, delay time.Duration) error {
	if delay < time.Second || delay > 24*time.Hour {
		return domain.ErrInvalidSegment
	}
	reason := "audit delivery failed"
	if cause != nil {
		reason = cause.Error()
	}
	if len(reason) > 512 {
		reason = reason[:512]
	}
	result, err := s.db.ExecContext(ctx, `UPDATE video_recording_intent_audit_outbox SET next_attempt_at = now() + make_interval(secs => $3),
		lease_owner = NULL, lease_until = NULL, last_error = $4 WHERE event_id = $1 AND status = 'pending' AND lease_owner = $2`, eventID, owner, delay.Seconds(), reason)
	if err != nil {
		return err
	}
	updated, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if updated != 1 {
		return domain.ErrConflict
	}
	return nil
}

func (s *PostgresStore) AppendSegment(ctx context.Context, segment domain.SegmentMetadata) error {
	if segment.SessionID == "" || segment.FirstSequence < 1 || segment.LastSequence < segment.FirstSequence ||
		segment.ObjectKey == "" || segment.VersionID == "" || len(segment.SHA256) != 32 {
		return domain.ErrInvalidSegment
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("beginning video segment transaction: %w", err)
	}
	defer tx.Rollback()

	var status, manifestStatus string
	var last, manifestSequence int64
	var manifestHead []byte
	if err := tx.QueryRowContext(ctx, `SELECT status, last_sequence, manifest_sequence, manifest_head, manifest_status FROM video_recordings
		WHERE session_id = $1 FOR UPDATE`, segment.SessionID).Scan(&status, &last, &manifestSequence, &manifestHead, &manifestStatus); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return domain.ErrNotFound
		}
		return fmt.Errorf("locking video recording: %w", err)
	}
	if status != "incomplete" || segment.FirstSequence != last+1 || segment.LastSequence < segment.FirstSequence {
		return domain.ErrConflict
	}
	if manifestStatus != "verified" {
		return domain.ErrIntegrity
	}
	if _, err := s.verifyManifestFrom(ctx, tx, segment.SessionID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO video_recording_segments
		(session_id, first_sequence, last_sequence, object_key, s3_version_id, ciphertext_sha256)
		VALUES ($1, $2, $3, $4, $5, $6)`, segment.SessionID, segment.FirstSequence,
		segment.LastSequence, segment.ObjectKey, segment.VersionID, segment.SHA256); err != nil {
		return fmt.Errorf("inserting video segment metadata: %w", err)
	}
	manifestSequence++
	digest := videoManifestDigest(segment.SessionID, manifestSequence, segment.FirstSequence, segment.LastSequence, segment.ObjectKey, segment.SHA256, manifestHead)
	if _, err := tx.ExecContext(ctx, `INSERT INTO video_recording_manifest
		(session_id, manifest_sequence, first_sequence, last_sequence, object_key, ciphertext_sha256, previous_digest, digest)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`, segment.SessionID, manifestSequence, segment.FirstSequence,
		segment.LastSequence, segment.ObjectKey, segment.SHA256, manifestHead, digest); err != nil {
		return fmt.Errorf("inserting video manifest entry: %w", err)
	}
	operationID, err := videoOperationID()
	if err != nil {
		return fmt.Errorf("generating video checkpoint operation id: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO video_recording_checkpoint_outbox
		(operation_id, session_id, last_sequence, head_digest, status, attempts, next_attempt_at)
		VALUES ($1, $2, $3, $4, 'pending', 0, now())`, operationID, segment.SessionID, segment.LastSequence, digest); err != nil {
		return fmt.Errorf("persisting video checkpoint outbox: %w", err)
	}
	result, err := tx.ExecContext(ctx, `UPDATE video_recordings SET last_sequence = $2, manifest_sequence = $3, manifest_head = $4
		WHERE session_id = $1 AND status = 'incomplete' AND last_sequence = $5 AND manifest_sequence = $6`,
		segment.SessionID, segment.LastSequence, manifestSequence, digest, last, manifestSequence-1)
	if err != nil {
		return fmt.Errorf("updating video recording sequence: %w", err)
	}
	updated, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("checking video recording sequence update: %w", err)
	}
	if updated != 1 {
		return domain.ErrConflict
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("committing video segment metadata: %w", err)
	}
	return nil
}

func (s *PostgresStore) CompleteRecording(ctx context.Context, sessionID string, throughSequence int64) error {
	if sessionID == "" || throughSequence < 0 {
		return domain.ErrInvalidSegment
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("beginning video completion transaction: %w", err)
	}
	defer tx.Rollback()

	var status, manifestStatus string
	var last int64
	if err := tx.QueryRowContext(ctx, `SELECT status, last_sequence, manifest_status FROM video_recordings
		WHERE session_id = $1 FOR UPDATE`, sessionID).Scan(&status, &last, &manifestStatus); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return domain.ErrNotFound
		}
		return fmt.Errorf("locking video recording for completion: %w", err)
	}
	if status != "incomplete" || last != throughSequence {
		return domain.ErrConflict
	}
	if manifestStatus != "verified" {
		return domain.ErrIntegrity
	}
	if _, err := s.verifyManifestFrom(ctx, tx, sessionID); err != nil {
		return err
	}
	var pending int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM video_recording_checkpoint_outbox WHERE session_id = $1 AND status = 'pending'`, sessionID).Scan(&pending); err != nil {
		return err
	}
	if pending != 0 {
		return domain.ErrUnavailable
	}
	result, err := tx.ExecContext(ctx, `UPDATE video_recordings SET status = 'complete', completed_at = now()
		WHERE session_id = $1 AND status = 'incomplete' AND last_sequence = $2`, sessionID, throughSequence)
	if err != nil {
		return fmt.Errorf("marking video recording complete: %w", err)
	}
	updated, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("checking video recording completion: %w", err)
	}
	if updated != 1 {
		return domain.ErrConflict
	}
	return tx.Commit()
}

// FindReferencedObjectVersions resolves exact key/version pairs in one bounded query.
// object_key is unique, so the result set cannot exceed the number of requested keys.
func (s *PostgresStore) FindReferencedObjectVersions(ctx context.Context, keys []string) (map[domain.ObjectVersionReference]struct{}, error) {
	references := make(map[domain.ObjectVersionReference]struct{})
	if len(keys) == 0 {
		return references, nil
	}
	if len(keys) > 100000 {
		return nil, errors.New("object version reference lookup exceeds 100000 keys")
	}
	for _, key := range keys {
		if key == "" {
			return nil, domain.ErrInvalidSegment
		}
	}
	rows, err := s.db.QueryContext(ctx, `SELECT object_key, COALESCE(s3_version_id, '') FROM video_recording_segments
		WHERE object_key = ANY($1)`, pq.Array(keys))
	if err != nil {
		return nil, fmt.Errorf("listing PostgreSQL references to S3 object versions: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var reference domain.ObjectVersionReference
		if err := rows.Scan(&reference.Key, &reference.VersionID); err != nil {
			return nil, fmt.Errorf("scanning PostgreSQL S3 object version reference: %w", err)
		}
		references[reference] = struct{}{}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating PostgreSQL S3 object version references: %w", err)
	}
	return references, nil
}

func (s *PostgresStore) GetSegment(ctx context.Context, sessionID string, firstSequence int64) (domain.StoredSegment, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return domain.StoredSegment{}, err
	}
	defer tx.Rollback()
	if _, err := s.verifyManifestFrom(ctx, tx, sessionID); err != nil {
		return domain.StoredSegment{}, err
	}
	var out domain.StoredSegment
	err = tx.QueryRowContext(ctx, `SELECT s.session_id, s.first_sequence, s.last_sequence, s.object_key,
		s.ciphertext_sha256, s.s3_version_id, r.key_id, r.wrapped_dek, (r.status = 'complete')
		FROM video_recording_segments s JOIN video_recordings r ON r.session_id = s.session_id
		WHERE s.session_id = $1 AND s.first_sequence = $2`, sessionID, firstSequence).Scan(
		&out.SessionID, &out.FirstSequence, &out.LastSequence, &out.ObjectKey, &out.SHA256, &out.VersionID, &out.KeyID, &out.WrappedDEK, &out.Complete)
	if errors.Is(err, sql.ErrNoRows) {
		return domain.StoredSegment{}, domain.ErrNotFound
	}
	if err != nil {
		return domain.StoredSegment{}, err
	}
	if err := tx.Commit(); err != nil {
		return domain.StoredSegment{}, err
	}
	return out, nil
}

func (s *PostgresStore) GetSegmentsFrom(ctx context.Context, sessionID string, firstSequence int64, limit int) ([]domain.StoredSegment, error) {
	segments, _, err := s.GetSegmentsFromWithManifest(ctx, sessionID, firstSequence, limit)
	return segments, err
}

func (s *PostgresStore) GetSegmentsFromWithManifest(ctx context.Context, sessionID string, firstSequence int64, limit int) ([]domain.StoredSegment, domain.ManifestCheckpoint, error) {
	cp := domain.ManifestCheckpoint{SessionID: sessionID, HeadDigest: make([]byte, sha256.Size)}
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return nil, cp, err
	}
	defer tx.Rollback()
	cp, err = s.verifyManifestFrom(ctx, tx, sessionID)
	if errors.Is(err, domain.ErrNotFound) {
		return nil, cp, nil
	}
	if err != nil {
		return nil, cp, err
	}
	if limit < 1 {
		if err := tx.Commit(); err != nil {
			return nil, cp, err
		}
		return nil, cp, nil
	}
	rows, err := tx.QueryContext(ctx, `SELECT s.session_id, s.first_sequence, s.last_sequence,
		s.object_key, s.ciphertext_sha256, s.s3_version_id, r.key_id, r.wrapped_dek, (r.status = 'complete')
		FROM video_recording_segments s JOIN video_recordings r ON r.session_id = s.session_id
		WHERE s.session_id = $1 AND s.first_sequence >= $2 AND s.first_sequence <= $4
		ORDER BY s.first_sequence LIMIT $3`, sessionID, firstSequence, limit, cp.LastSequence)
	if err != nil {
		return nil, cp, fmt.Errorf("reading video segment metadata: %w", err)
	}
	var out []domain.StoredSegment
	for rows.Next() {
		var segment domain.StoredSegment
		if err := rows.Scan(&segment.SessionID, &segment.FirstSequence, &segment.LastSequence, &segment.ObjectKey,
			&segment.SHA256, &segment.VersionID, &segment.KeyID, &segment.WrappedDEK, &segment.Complete); err != nil {
			rows.Close()
			return nil, cp, fmt.Errorf("reading video segment metadata: %w", err)
		}
		out = append(out, segment)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, cp, fmt.Errorf("reading video segment metadata: %w", err)
	}
	rows.Close()
	if err := tx.Commit(); err != nil {
		return nil, cp, err
	}
	return out, cp, nil
}

func (s *PostgresStore) verifyManifest(ctx context.Context, sessionID string) (domain.ManifestCheckpoint, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return domain.ManifestCheckpoint{}, err
	}
	defer tx.Rollback()
	checkpoint, err := s.verifyManifestFrom(ctx, tx, sessionID)
	if err != nil {
		return checkpoint, err
	}
	if err := tx.Commit(); err != nil {
		return domain.ManifestCheckpoint{}, err
	}
	return checkpoint, nil
}

func (s *PostgresStore) verifyManifestFrom(ctx context.Context, q videoSnapshotQuerier, sessionID string) (domain.ManifestCheckpoint, error) {
	cp := domain.ManifestCheckpoint{SessionID: sessionID, HeadDigest: make([]byte, sha256.Size)}
	var status string
	var lastSequence, manifestSequence int64
	var head []byte
	if err := q.QueryRowContext(ctx, `SELECT last_sequence, manifest_sequence, manifest_head, manifest_status FROM video_recordings WHERE session_id = $1`, sessionID).Scan(&lastSequence, &manifestSequence, &head, &status); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return cp, domain.ErrNotFound
		}
		return cp, err
	}
	if status != "verified" {
		return cp, domain.ErrIntegrity
	}
	cp.LastSequence = lastSequence
	cp.HeadDigest = append([]byte(nil), head...)
	// Readers rely on their REPEATABLE READ snapshot. Writers lock the parent
	// video_recordings row FOR UPDATE before changing the manifest, so row-level
	// read locks here are redundant and can abort readers with SQLSTATE 40001
	// when a checkpoint updates the parent row concurrently.
	rows, err := q.QueryContext(ctx, `SELECT m.manifest_sequence, m.first_sequence, m.last_sequence, m.object_key, m.ciphertext_sha256,
		m.previous_digest, m.digest, s.object_key, s.ciphertext_sha256
		FROM video_recording_manifest m JOIN video_recording_segments s
		ON s.session_id = m.session_id AND s.first_sequence = m.first_sequence
		WHERE m.session_id = $1 ORDER BY m.manifest_sequence`, sessionID)
	if err != nil {
		return cp, err
	}
	defer rows.Close()
	previous := make([]byte, sha256.Size)
	var expectedFirst int64 = 1
	var count int64
	for rows.Next() {
		var sequence, first, last int64
		var objectKey string
		var cipherHash, previousDigest, digest []byte
		var segmentObject string
		var segmentHash []byte
		if err := rows.Scan(&sequence, &first, &last, &objectKey, &cipherHash, &previousDigest, &digest, &segmentObject, &segmentHash); err != nil {
			return cp, err
		}
		count++
		if sequence != count || first != expectedFirst || last < first || segmentObject != objectKey || !bytes.Equal(segmentHash, cipherHash) || !bytes.Equal(previousDigest, previous) {
			return cp, domain.ErrIntegrity
		}
		want := videoManifestDigest(sessionID, sequence, first, last, objectKey, cipherHash, previous)
		if !bytes.Equal(want, digest) {
			return cp, domain.ErrIntegrity
		}
		previous = digest
		expectedFirst = last + 1
	}
	if err := rows.Err(); err != nil {
		return cp, err
	}
	var segmentCount int64
	if err := q.QueryRowContext(ctx, `SELECT count(*) FROM video_recording_segments WHERE session_id = $1`, sessionID).Scan(&segmentCount); err != nil {
		return cp, err
	}
	if count != manifestSequence || count != segmentCount || lastSequence != expectedFirst-1 || !bytes.Equal(previous, head) {
		return cp, domain.ErrIntegrity
	}
	return cp, nil
}

func videoManifestDigest(sessionID string, sequence, first, last int64, objectKey string, cipherHash, previous []byte) []byte {
	h := sha256.New()
	h.Write([]byte("openbastion/video-manifest/v1\x00"))
	values := [][]byte{[]byte(sessionID), []byte(fmt.Sprint(sequence)), []byte(fmt.Sprint(first)), []byte(fmt.Sprint(last)), []byte(objectKey), cipherHash, previous}
	var size [8]byte
	for _, value := range values {
		binary.BigEndian.PutUint64(size[:], uint64(len(value)))
		h.Write(size[:])
		h.Write(value)
	}
	return h.Sum(nil)
}

func videoOperationID() (string, error) {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", err
	}
	value[6] = (value[6] & 0x0f) | 0x40
	value[8] = (value[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", value[0:4], value[4:6], value[6:8], value[8:10], value[10:16]), nil
}

func (s *PostgresStore) PendingManifestCheckpoints(ctx context.Context, limit int) ([]domain.ManifestCheckpoint, error) {
	if limit < 1 || limit > 1000 {
		return nil, fmt.Errorf("video checkpoint limit must be between 1 and 1000")
	}
	rows, err := s.db.QueryContext(ctx, `SELECT operation_id, session_id, last_sequence, head_digest FROM video_recording_checkpoint_outbox
		WHERE status = 'pending' AND next_attempt_at <= now() ORDER BY created_at, operation_id LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.ManifestCheckpoint
	for rows.Next() {
		var item domain.ManifestCheckpoint
		if err := rows.Scan(&item.OperationID, &item.SessionID, &item.LastSequence, &item.HeadDigest); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// PendingManifestCheckpointsForSession includes every pending row for this session, even if
// a previous attempt scheduled backoff. A synchronous segment write must prove its own outbox
// item was delivered; a global bounded batch is not sufficient for that acknowledgement.
func (s *PostgresStore) PendingManifestCheckpointsForSession(ctx context.Context, sessionID string, limit int) ([]domain.ManifestCheckpoint, error) {
	if limit < 1 || limit > 1000 {
		return nil, fmt.Errorf("video checkpoint limit must be between 1 and 1000")
	}
	rows, err := s.db.QueryContext(ctx, `SELECT operation_id, session_id, last_sequence, head_digest FROM video_recording_checkpoint_outbox
		WHERE status = 'pending' AND session_id = $1 ORDER BY created_at, operation_id LIMIT $2`, sessionID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.ManifestCheckpoint
	for rows.Next() {
		var item domain.ManifestCheckpoint
		if err := rows.Scan(&item.OperationID, &item.SessionID, &item.LastSequence, &item.HeadDigest); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *PostgresStore) MarkManifestCheckpointDelivered(ctx context.Context, operationID, eventID string) error {
	if operationID == "" || eventID == "" {
		return fmt.Errorf("video checkpoint acknowledgement is incomplete")
	}
	result, err := s.db.ExecContext(ctx, `UPDATE video_recording_checkpoint_outbox SET status='delivered', audit_event_id=$2, delivered_at=now(), last_error=NULL WHERE operation_id=$1 AND status='pending'`, operationID, eventID)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n == 1 {
		return nil
	}
	var existing string
	if err := s.db.QueryRowContext(ctx, `SELECT audit_event_id FROM video_recording_checkpoint_outbox WHERE operation_id=$1 AND status='delivered'`, operationID).Scan(&existing); err != nil {
		return err
	}
	if existing != eventID {
		return domain.ErrEventConflict
	}
	return nil
}

func (s *PostgresStore) RetryManifestCheckpoint(ctx context.Context, operationID string, cause error) error {
	_, err := s.db.ExecContext(ctx, `UPDATE video_recording_checkpoint_outbox SET attempts=LEAST(attempts+1,30),
		next_attempt_at=now()+make_interval(secs => LEAST(3600,(1 << LEAST(attempts,12))::int)),
		last_error='audit checkpoint delivery failed' WHERE operation_id=$1 AND status='pending'`, operationID)
	_ = cause
	return err
}

func validVideoEventRow(event domain.VideoRecordingEvent) bool {
	if event.EventID == "" || len(event.EventID) > 128 || event.SessionID == "" || len(event.SessionID) > 256 ||
		(event.Protocol != "vnc" && event.Protocol != "rdp") || event.AccountID == "" || len(event.AccountID) > 256 {
		return false
	}
	noInput := event.ActorUserID == "" && event.ActorKind == "" && event.TakeoverRequestID == "" && event.InputSequence == 0 && event.InputKind == "" && event.InputSHA256 == "" && event.TakeoverMode == ""
	switch event.EventType {
	case "secret_injection_started":
		return event.Source == "vault" && event.PasteBytes == 0 && event.PasteSalt == "" && event.PasteSHA256 == "" && noInput
	case "secret_paste_started":
		return event.Source == "operator" && event.PasteBytes >= 1 && event.PasteBytes <= 512 && lowerHexEvent(event.PasteSalt, 32) && lowerHexEvent(event.PasteSHA256, 64) && noInput
	case "screen_input":
		if (event.Source != "requester" && event.Source != "administrator" && event.Source != "system") || event.ActorUserID == "" || len(event.ActorUserID) > 256 || event.ActorKind != event.Source ||
			event.InputSequence == 0 || event.InputSequence > uint64(^uint64(0)>>1) || (event.InputKind != "key" && event.InputKind != "pointer" && event.InputKind != "release_all" && event.InputKind != "resize") ||
			!lowerHexEvent(event.InputSHA256, 64) || event.PasteBytes != 0 || event.PasteSalt != "" || event.PasteSHA256 != "" {
			return false
		}
		if event.Source == "administrator" || event.Source == "system" {
			return event.TakeoverRequestID != "" && (event.TakeoverMode == "shared" || event.TakeoverMode == "exclusive")
		}
		if event.TakeoverRequestID == "" {
			return event.TakeoverMode == ""
		}
		return event.TakeoverMode == "shared" || event.TakeoverMode == "exclusive"
	default:
		return false
	}
}

func lowerHexEvent(value string, length int) bool {
	if len(value) != length {
		return false
	}
	for _, c := range value {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func (s *PostgresStore) RecordVideoEvent(ctx context.Context, event domain.VideoRecordingEvent) (domain.VideoRecordingEvent, error) {
	if !validVideoEventRow(event) {
		return domain.VideoRecordingEvent{}, domain.ErrInvalidSegment
	}
	var stored domain.VideoRecordingEvent
	var bytes sql.NullInt32
	var salt, sum, actor, actorKind, requestID, inputKind, inputSum, mode sql.NullString
	var inputSequence sql.NullInt64
	const columns = `event_id, session_id, event_type, protocol, source, account_id, occurred_at, paste_bytes, paste_salt, paste_sha256,
		actor_user_id, actor_kind, takeover_request_id, input_sequence, input_kind, input_sha256, takeover_mode`
	args := []any{event.EventID, event.SessionID, event.EventType, event.Protocol, event.Source, event.AccountID,
		nullableInt(event.PasteBytes), nullableString(event.PasteSalt), nullableString(event.PasteSHA256), nullableString(event.ActorUserID),
		nullableString(event.ActorKind), nullableString(event.TakeoverRequestID), nullableUint64(event.InputSequence), nullableString(event.InputKind), nullableString(event.InputSHA256), nullableString(event.TakeoverMode)}
	const selectScan = `event_id, session_id, event_type, protocol, source, account_id, occurred_at, paste_bytes, paste_salt, paste_sha256,
		actor_user_id, actor_kind, takeover_request_id, input_sequence, input_kind, input_sha256, takeover_mode`
	err := s.db.QueryRowContext(ctx, `INSERT INTO video_recording_events
		(event_id, session_id, event_type, protocol, source, account_id, paste_bytes, paste_salt, paste_sha256, actor_user_id, actor_kind,
		 takeover_request_id, input_sequence, input_kind, input_sha256, takeover_mode)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)
		ON CONFLICT (event_id) DO NOTHING RETURNING `+columns, args...).Scan(
		&stored.EventID, &stored.SessionID, &stored.EventType, &stored.Protocol, &stored.Source, &stored.AccountID, &stored.OccurredAt, &bytes, &salt, &sum,
		&actor, &actorKind, &requestID, &inputSequence, &inputKind, &inputSum, &mode)
	if errors.Is(err, sql.ErrNoRows) {
		err = s.db.QueryRowContext(ctx, `SELECT `+selectScan+` FROM video_recording_events WHERE event_id = $1`, event.EventID).Scan(
			&stored.EventID, &stored.SessionID, &stored.EventType, &stored.Protocol, &stored.Source, &stored.AccountID, &stored.OccurredAt, &bytes, &salt, &sum,
			&actor, &actorKind, &requestID, &inputSequence, &inputKind, &inputSum, &mode)
	}
	if err != nil {
		var pqErr interface{ SQLState() string }
		if errors.As(err, &pqErr) && pqErr.SQLState() == "23503" {
			return domain.VideoRecordingEvent{}, domain.ErrNotFound
		}
		return domain.VideoRecordingEvent{}, fmt.Errorf("recording video event: %w", err)
	}
	stored.PasteBytes, stored.PasteSalt, stored.PasteSHA256 = int(bytes.Int32), salt.String, sum.String
	stored.ActorUserID, stored.ActorKind, stored.TakeoverRequestID = actor.String, actorKind.String, requestID.String
	stored.InputSequence, stored.InputKind, stored.InputSHA256, stored.TakeoverMode = uint64(inputSequence.Int64), inputKind.String, inputSum.String, mode.String
	if stored.SessionID != event.SessionID || stored.EventType != event.EventType || stored.Protocol != event.Protocol || stored.Source != event.Source || stored.AccountID != event.AccountID || !stored.SameEvidence(event) {
		return domain.VideoRecordingEvent{}, domain.ErrEventConflict
	}
	return stored, nil
}

func nullableUint64(value uint64) any {
	if value == 0 {
		return nil
	}
	return int64(value)
}

func nullableInt(value int) any {
	if value == 0 {
		return nil
	}
	return value
}

func nullableString(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func (s *PostgresStore) GetVideoEvents(ctx context.Context, sessionID string, after domain.EventCursor, limit int) ([]domain.VideoRecordingEvent, error) {
	return s.videoEvents(ctx, sessionID, after, limit, "")
}

func (s *PostgresStore) GetVideoMarkers(ctx context.Context, sessionID string, after domain.EventCursor, limit int) ([]domain.VideoRecordingEvent, error) {
	// The predicate of idx_video_recording_events_markers (migration 009), word for word.
	return s.videoEvents(ctx, sessionID, after, limit, `AND event_type <> 'screen_input'`)
}

// ScanVideoInputs reads rows as they come: a page of authors may cover thousands of inputs.
func (s *PostgresStore) ScanVideoInputs(ctx context.Context, sessionID string, after uint64, limit int, visit func(domain.VideoRecordingEvent) bool) error {
	if sessionID == "" || limit < 1 || after > math.MaxInt64 {
		return domain.ErrInvalidSegment
	}
	rows, err := s.db.QueryContext(ctx, `SELECT input_sequence, occurred_at, actor_user_id, actor_kind, takeover_request_id, takeover_mode, input_kind
		FROM video_recording_events
		WHERE event_type = 'screen_input' AND session_id = $1 AND input_sequence > $2
		ORDER BY input_sequence ASC, event_id ASC LIMIT $3`, sessionID, int64(after), limit)
	if err != nil {
		return fmt.Errorf("querying video inputs: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		event := domain.VideoRecordingEvent{SessionID: sessionID, EventType: "screen_input"}
		var requestID, mode sql.NullString
		var sequence int64
		if err := rows.Scan(&sequence, &event.OccurredAt, &event.ActorUserID, &event.ActorKind, &requestID, &mode, &event.InputKind); err != nil {
			return fmt.Errorf("scanning video input: %w", err)
		}
		event.InputSequence, event.TakeoverRequestID, event.TakeoverMode = uint64(sequence), requestID.String, mode.String
		if !visit(event) {
			return nil
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("iterating video inputs: %w", err)
	}
	return nil
}

func (s *PostgresStore) videoEvents(ctx context.Context, sessionID string, after domain.EventCursor, limit int, filter string) ([]domain.VideoRecordingEvent, error) {
	if sessionID == "" || limit < 1 {
		return nil, domain.ErrInvalidSegment
	}
	rows, err := s.db.QueryContext(ctx, `SELECT event_id, session_id, event_type, protocol, source, account_id, occurred_at, paste_bytes, paste_salt, paste_sha256,
		actor_user_id, actor_kind, takeover_request_id, input_sequence, input_kind, input_sha256, takeover_mode
		FROM video_recording_events
		WHERE session_id = $1 AND ($2::timestamptz IS NULL OR (occurred_at, event_id) > ($2, $3)) `+filter+`
		ORDER BY occurred_at ASC, event_id ASC LIMIT $4`, sessionID, nullableTime(after.OccurredAt), after.EventID, limit)
	if err != nil {
		return nil, fmt.Errorf("querying video recording events: %w", err)
	}
	defer rows.Close()
	out := make([]domain.VideoRecordingEvent, 0, limit)
	for rows.Next() {
		var event domain.VideoRecordingEvent
		var bytes sql.NullInt32
		var salt, sum, actor, actorKind, requestID, inputKind, inputSum, mode sql.NullString
		var inputSequence sql.NullInt64
		if err := rows.Scan(&event.EventID, &event.SessionID, &event.EventType, &event.Protocol, &event.Source, &event.AccountID, &event.OccurredAt, &bytes, &salt, &sum,
			&actor, &actorKind, &requestID, &inputSequence, &inputKind, &inputSum, &mode); err != nil {
			return nil, fmt.Errorf("scanning video recording event: %w", err)
		}
		event.PasteBytes, event.PasteSalt, event.PasteSHA256 = int(bytes.Int32), salt.String, sum.String
		event.ActorUserID, event.ActorKind, event.TakeoverRequestID = actor.String, actorKind.String, requestID.String
		event.InputSequence, event.InputKind, event.InputSHA256, event.TakeoverMode = uint64(inputSequence.Int64), inputKind.String, inputSum.String, mode.String
		out = append(out, event)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterating video recording events: %w", err)
	}
	return out, nil
}

func nullableTime(value time.Time) any {
	if value.IsZero() {
		return nil
	}
	return value.UTC()
}

func (s *PostgresStore) Ready(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("opening write transaction: %w", err)
	}
	defer tx.Rollback()
	var readOnly string
	var inRecovery bool
	if err := tx.QueryRowContext(ctx, `SELECT current_setting('transaction_read_only'), pg_is_in_recovery()`).Scan(&readOnly, &inRecovery); err != nil {
		return fmt.Errorf("checking PostgreSQL readiness: %w", err)
	}
	if inRecovery || readOnly != "off" {
		return errors.New("PostgreSQL is read-only")
	}
	return nil
}

var _ domain.Repository = (*PostgresStore)(nil)
