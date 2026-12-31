// Package infrastructure — this file implements domain.CommandRepository
// against a real PostgreSQL database (github.com/lib/pq), encrypting every
// command at rest (envelope.go). Mirrors
// services/access/session-broker/internal/infrastructure/postgres_store.go.
package infrastructure

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"sort"
	"time"

	"github.com/lib/pq" // the driver, and pq.Array

	"github.com/openbastion/openbastion/pkg/dbpool"
	"github.com/openbastion/openbastion/pkg/migrate"
	"github.com/openbastion/openbastion/services/recording-audit/command-recorder/internal/domain"
	"github.com/openbastion/openbastion/services/recording-audit/command-recorder/migrations"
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
		db.Close()
		return nil, err
	}
	res, err := migrate.Apply(ctx, db, "command-recorder", migrations.Files)
	if err != nil {
		db.Close()
		return nil, err
	}
	res.Log("command-recorder", log.Printf)
	return db, nil
}

type PostgresStore struct {
	db  *sql.DB
	kek KeyWrapper
	// previous are the keys held for reading only (ADR-0049): recordings whose key was wrapped
	// under one of them stay readable; nothing new is wrapped under them.
	previous map[string]KeyWrapper
}

// NewPostgresStore returns a store that seals every command under a
// per-session data key wrapped by kek. Before it returns, any plaintext rows
// left by a version of this service that predated encryption are sealed and
// their plaintext column dropped — "nothing is stored in the clear" is made
// true by construction, not by hoping no old row remains.
//
// previous are earlier keys, held to read what they wrapped (ADR-0049); none may share an id
// with kek or with each other.
func NewPostgresStore(ctx context.Context, db *sql.DB, kek KeyWrapper, previous ...KeyWrapper) (*PostgresStore, error) {
	s := &PostgresStore{db: db, kek: kek, previous: map[string]KeyWrapper{}}
	for _, p := range previous {
		if p.KeyID() == kek.KeyID() || s.previous[p.KeyID()] != nil {
			return nil, fmt.Errorf("the key %q is given twice", p.KeyID())
		}
		s.previous[p.KeyID()] = p
	}
	if err := s.sealLegacyPlaintext(ctx); err != nil {
		return nil, fmt.Errorf("sealing rows stored before encryption: %w", err)
	}
	return s, nil
}

// querier is the part of *sql.DB and *sql.Tx the key handling needs, so the
// same code serves a batch inside a transaction and a plain read.
type querier interface {
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

type snapshotQuerier interface {
	querier
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// Ready reports whether a write could succeed now: the database answers, and it
// accepts writes. The second part is the one a bare ping misses — a hot standby,
// or a primary being demoted in a failover, still answers queries but refuses
// every INSERT, and a recorder that said "ready" then would admit sessions it
// cannot record. (Ready is a pre-flight; the per-command acknowledgement is the
// guarantee.)
//
// The check runs in a transaction opened exactly as AppendBatch opens its own
// (BeginTx with default options, which lib/pq sends as BEGIN READ WRITE), so it
// answers "would MY write be accepted", not "is the server's default read-only":
// a database with default_transaction_read_only=on still takes writes from a
// READ WRITE transaction, and reporting it not ready would refuse sessions that
// could have been recorded.
func (s *PostgresStore) Ready(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("database not reachable: %w", err)
	}
	defer tx.Rollback()
	var readOnly string
	var inRecovery bool
	if err := tx.QueryRowContext(ctx, `SELECT current_setting('transaction_read_only'), pg_is_in_recovery()`).Scan(&readOnly, &inRecovery); err != nil {
		return fmt.Errorf("database not reachable: %w", err)
	}
	return writableOrError(readOnly, inRecovery)
}

// writableOrError is Ready's decision, apart from the query that feeds it, so
// the branch a single-server test cannot provoke (a real standby) is still
// tested.
func writableOrError(transactionReadOnly string, inRecovery bool) error {
	if inRecovery || transactionReadOnly != "off" {
		return errors.New("database is read-only (replica, or a failover in progress)")
	}
	return nil
}

// loadDEK returns the unwrapped data key of a session, or found=false if the
// session has none. The caller zeroes the key when done.
func (s *PostgresStore) loadDEK(ctx context.Context, q querier, sessionID string) (dek []byte, found bool, err error) {
	var kekID string
	var wrapped []byte
	err = q.QueryRowContext(ctx, `SELECT kek_id, wrapped_dek FROM session_recording_keys WHERE session_id = $1`, sessionID).Scan(&kekID, &wrapped)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	kek := s.kek
	if kekID != s.kek.KeyID() {
		p, held := s.previous[kekID]
		if !held {
			return nil, false, fmt.Errorf("the recording key of session %q was wrapped under KEK %q, which this process does not hold (it holds %q)", sessionID, kekID, s.kek.KeyID())
		}
		kek = p
	}
	dek, err = kek.Unwrap(wrapped, dekAAD(kekID, sessionID))
	if err != nil {
		return nil, false, fmt.Errorf("cannot unwrap the recording key of session %q under %q (the wrong key, Transit unreachable, or the row was altered): %w", sessionID, kekID, err)
	}
	return dek, true, nil
}

// dekForWrite returns the session's data key, creating and storing it (wrapped)
// on first use. Two batches racing to create the same session's key are
// harmless: the insert is ON CONFLICT DO NOTHING and both then read back the
// winner's, so there is exactly one key per session.
func (s *PostgresStore) dekForWrite(ctx context.Context, q querier, sessionID string) ([]byte, error) {
	if dek, found, err := s.loadDEK(ctx, q, sessionID); err != nil || found {
		return dek, err
	}
	fresh, err := newDEK()
	if err != nil {
		return nil, err
	}
	wrapped, err := s.kek.Wrap(fresh, dekAAD(s.kek.KeyID(), sessionID))
	zero(fresh) // we always re-read the stored key below, so the winner's is the one used
	if err != nil {
		return nil, err
	}
	if _, err := q.ExecContext(ctx,
		`INSERT INTO session_recording_keys (session_id, kek_id, wrapped_dek) VALUES ($1, $2, $3) ON CONFLICT (session_id) DO NOTHING`,
		sessionID, s.kek.KeyID(), wrapped); err != nil {
		return nil, err
	}
	dek, found, err := s.loadDEK(ctx, q, sessionID)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, fmt.Errorf("recording key of session %q missing right after creation", sessionID)
	}
	return dek, nil
}

// AppendBatch seals and inserts every entry in one transaction. Per-session
// state rows serialize concurrent writers; multi-session batches lock sessions
// in lexical order to avoid lock-order deadlocks.
func (s *PostgresStore) AppendBatch(ctx context.Context, entries []domain.CommandEntry) error {
	_, err := s.appendBatch(ctx, "", entries, false)
	return err
}

// AppendBatchWithCheckpoints writes each session's chain head and an outbox row in the same
// transaction as its command entries. No caller can receive a success acknowledgement before
// the Audit Service confirms every returned checkpoint.
func (s *PostgresStore) AppendBatchWithCheckpoints(ctx context.Context, requestID string, entries []domain.CommandEntry) ([]domain.IntegrityCheckpoint, error) {
	return s.appendBatch(ctx, requestID, entries, true)
}

func (s *PostgresStore) appendBatch(ctx context.Context, requestID string, entries []domain.CommandEntry, checkpoint bool) ([]domain.IntegrityCheckpoint, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	grouped := make(map[string][]domain.CommandEntry)
	sessionIDs := make([]string, 0)
	for _, e := range entries {
		if _, ok := grouped[e.SessionID]; !ok {
			sessionIDs = append(sessionIDs, e.SessionID)
		}
		grouped[e.SessionID] = append(grouped[e.SessionID], e)
	}
	sort.Strings(sessionIDs)
	var checkpoints []domain.IntegrityCheckpoint

	for _, sessionID := range sessionIDs {
		// Sequence numbers represent replay order, not request-array order. Preserve the
		// capture order for equal timestamps, matching the historical (ts, id) contract.
		sort.SliceStable(grouped[sessionID], func(i, j int) bool { return grouped[sessionID][i].Timestamp.Before(grouped[sessionID][j].Timestamp) })
		dek, err := s.dekForWrite(ctx, tx, sessionID)
		if err != nil {
			return nil, err
		}
		defer zero(dek)

		if _, err := tx.ExecContext(ctx, `INSERT INTO session_recording_integrity
			(session_id, last_sequence, head_mac, integrity_status) VALUES ($1, 0, decode(repeat('00', 32), 'hex'), 'verified')
			ON CONFLICT (session_id) DO NOTHING`, sessionID); err != nil {
			return nil, err
		}

		var sequence int64
		var previous []byte
		var integrityStatus string
		if err := tx.QueryRowContext(ctx, `SELECT last_sequence, head_mac, integrity_status
			FROM session_recording_integrity WHERE session_id = $1 FOR UPDATE`, sessionID).Scan(&sequence, &previous, &integrityStatus); err != nil {
			return nil, err
		}
		if integrityStatus != "verified" {
			return nil, fmt.Errorf("session %q is %s; refusing to append to an unverified recording", sessionID, integrityStatus)
		}
		var legacy int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM session_command_entries
			WHERE session_id = $1 AND sequence_no IS NULL`, sessionID).Scan(&legacy); err != nil {
			return nil, err
		}
		if legacy != 0 {
			return nil, fmt.Errorf("session %q contains legacy-unanchored entries; refusing to append until its integrity transition is handled", sessionID)
		}
		if _, _, err := s.verifiedSessionSnapshotFrom(ctx, tx, sessionID); err != nil {
			return nil, fmt.Errorf("session %q failed pre-append integrity verification: %w", sessionID, err)
		}

		var digest []byte
		if requestID != "" {
			if digest, err = requestDigest(dek, sessionID, grouped[sessionID]); err != nil {
				return nil, err
			}
			// Under the lock of the session's row: a concurrent sending of the same batch waited there.
			first, found, err := recordedRequest(ctx, tx, sessionID, requestID, digest)
			if err != nil {
				return nil, err
			}
			if found {
				checkpoints = append(checkpoints, first)
				continue
			}
		}

		for _, e := range grouped[sessionID] {
			sequence++
			ts := e.Timestamp.UTC().Truncate(time.Microsecond)
			text, err := entryText(e)
			if err != nil {
				return nil, err
			}
			sealed, err := sealCommand(dek, sessionID, ts, text)
			if err != nil {
				return nil, err
			}
			var id int64
			if err := tx.QueryRowContext(ctx, `INSERT INTO session_command_entries
				(session_id, ts, command_sealed, sequence_no, previous_mac, integrity_mac)
				VALUES ($1, $2, $3, $4, $5, decode(repeat('00', 32), 'hex')) RETURNING id`,
				sessionID, ts, sealed, sequence, previous).Scan(&id); err != nil {
				return nil, err
			}

			macKey := deriveIntegrityKey(dek, sessionID)
			mac := commandEntryMAC(macKey, sessionID, id, sequence, ts, previous, sealed)
			zero(macKey)
			if _, err := tx.ExecContext(ctx, `UPDATE session_command_entries SET integrity_mac = $1 WHERE id = $2`, mac, id); err != nil {
				return nil, err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE session_recording_integrity
				SET last_sequence = $2, head_mac = $3, updated_at = now() WHERE session_id = $1`,
				sessionID, sequence, mac); err != nil {
				return nil, err
			}
			previous = mac
		}
		if checkpoint {
			var operationBytes [16]byte
			if _, err := rand.Read(operationBytes[:]); err != nil {
				return nil, fmt.Errorf("generating checkpoint operation id: %w", err)
			}
			operationBytes[6] = (operationBytes[6] & 0x0f) | 0x40
			operationBytes[8] = (operationBytes[8] & 0x3f) | 0x80
			operationID := fmt.Sprintf("%x-%x-%x-%x-%x", operationBytes[0:4], operationBytes[4:6], operationBytes[6:8], operationBytes[8:10], operationBytes[10:16])
			if _, err := tx.ExecContext(ctx, `INSERT INTO recording_checkpoint_outbox
				(operation_id, session_id, last_sequence, head_mac, status, attempts, next_attempt_at, request_id, request_digest)
				VALUES ($1, $2, $3, $4, 'pending', 0, now(), NULLIF($5, ''), $6)`, operationID, sessionID, sequence, previous, requestID, digest); err != nil {
				return nil, fmt.Errorf("persisting recording checkpoint outbox: %w", err)
			}
			checkpoints = append(checkpoints, domain.IntegrityCheckpoint{OperationID: operationID, SessionID: sessionID, LastSequence: sequence, HeadMAC: append([]byte(nil), previous...)})
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return checkpoints, nil
}

// recordedRequest finds what a session already holds under requestID: the checkpoint of the first time.
func recordedRequest(ctx context.Context, q querier, sessionID, requestID string, digest []byte) (domain.IntegrityCheckpoint, bool, error) {
	first := domain.IntegrityCheckpoint{SessionID: sessionID}
	var recorded []byte
	err := q.QueryRowContext(ctx, `SELECT operation_id, last_sequence, head_mac, request_digest
		FROM recording_checkpoint_outbox WHERE session_id = $1 AND request_id = $2`, sessionID, requestID).
		Scan(&first.OperationID, &first.LastSequence, &first.HeadMAC, &recorded)
	if errors.Is(err, sql.ErrNoRows) {
		return first, false, nil
	}
	if err != nil {
		return first, false, err
	}
	if !hmac.Equal(recorded, digest) {
		return first, false, domain.ErrRequestReused
	}
	return first, true, nil
}

// PendingCheckpoints returns a bounded, ordered snapshot of due durable checkpoint work.
func (s *PostgresStore) PendingCheckpoints(ctx context.Context, limit int) ([]domain.IntegrityCheckpoint, error) {
	if limit < 1 || limit > 1000 {
		return nil, fmt.Errorf("checkpoint batch limit must be between 1 and 1000")
	}
	rows, err := s.db.QueryContext(ctx, `SELECT operation_id, session_id, last_sequence, head_mac
		FROM recording_checkpoint_outbox WHERE status = 'pending' AND next_attempt_at <= now()
		ORDER BY created_at, operation_id LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.IntegrityCheckpoint
	for rows.Next() {
		var item domain.IntegrityCheckpoint
		if err := rows.Scan(&item.OperationID, &item.SessionID, &item.LastSequence, &item.HeadMAC); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// PendingCheckpointsForSession returns all pending receipts for one session, including rows
// whose global dispatcher backoff has not elapsed. It is used by session-scoped reconciliation.
func (s *PostgresStore) PendingCheckpointsForSession(ctx context.Context, sessionID string, limit int) ([]domain.IntegrityCheckpoint, error) {
	if limit < 1 || limit > 1000 {
		return nil, fmt.Errorf("checkpoint batch limit must be between 1 and 1000")
	}
	rows, err := s.db.QueryContext(ctx, `SELECT operation_id, session_id, last_sequence, head_mac FROM recording_checkpoint_outbox
		WHERE status = 'pending' AND session_id = $1 ORDER BY created_at, operation_id LIMIT $2`, sessionID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.IntegrityCheckpoint
	for rows.Next() {
		var item domain.IntegrityCheckpoint
		if err := rows.Scan(&item.OperationID, &item.SessionID, &item.LastSequence, &item.HeadMAC); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// MarkCheckpointDelivered only transitions a pending operation and records the external proof.
func (s *PostgresStore) MarkCheckpointDelivered(ctx context.Context, operationID, auditEventID string) error {
	if operationID == "" || auditEventID == "" {
		return fmt.Errorf("checkpoint acknowledgement is incomplete")
	}
	result, err := s.db.ExecContext(ctx, `UPDATE recording_checkpoint_outbox
		SET status = 'delivered', audit_event_id = $2, delivered_at = now(), last_error = NULL
		WHERE operation_id = $1 AND status = 'pending'`, operationID, auditEventID)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		var existing string
		err := s.db.QueryRowContext(ctx, `SELECT audit_event_id FROM recording_checkpoint_outbox WHERE operation_id = $1 AND status = 'delivered'`, operationID).Scan(&existing)
		if err != nil {
			return err
		}
		if existing != auditEventID {
			return fmt.Errorf("checkpoint operation was acknowledged with a different audit event")
		}
	}
	return nil
}

// RetryCheckpoint persists bounded exponential backoff; the row remains durable across restarts.
func (s *PostgresStore) RetryCheckpoint(ctx context.Context, operationID string, cause error) error {
	// Persist only a generic diagnostic: network errors may include internal addresses.
	message := "audit checkpoint delivery failed"
	_ = cause
	_, err := s.db.ExecContext(ctx, `UPDATE recording_checkpoint_outbox SET
		attempts = LEAST(attempts + 1, 30),
		next_attempt_at = now() + make_interval(secs => LEAST(3600, (1 << LEAST(attempts, 12))::int)),
		last_error = $2 WHERE operation_id = $1 AND status = 'pending'`, operationID, message)
	return err
}

type verifiedCommandRow struct {
	id           int64
	ts           time.Time
	sealed       []byte
	sequence     int64
	previousMAC  []byte
	integrityMAC []byte
}

func (s *PostgresStore) verifiedSession(ctx context.Context, sessionID string) ([]domain.CommandEntry, error) {
	entries, _, err := s.verifiedSessionSnapshot(ctx, sessionID)
	return entries, err
}

func (s *PostgresStore) verifiedSessionSnapshot(ctx context.Context, sessionID string) ([]domain.CommandEntry, domain.IntegrityCheckpoint, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return nil, domain.IntegrityCheckpoint{SessionID: sessionID}, err
	}
	defer tx.Rollback()
	entries, checkpoint, err := s.verifiedSessionSnapshotFrom(ctx, tx, sessionID)
	if err != nil {
		return nil, checkpoint, err
	}
	if err := tx.Commit(); err != nil {
		return nil, checkpoint, err
	}
	return entries, checkpoint, nil
}

func (s *PostgresStore) verifiedSessionSnapshotFrom(ctx context.Context, q snapshotQuerier, sessionID string) ([]domain.CommandEntry, domain.IntegrityCheckpoint, error) {
	checkpoint := domain.IntegrityCheckpoint{SessionID: sessionID, HeadMAC: make([]byte, 32)}
	var integrityStatus string
	err := q.QueryRowContext(ctx, `SELECT integrity_status, last_sequence, head_mac FROM session_recording_integrity WHERE session_id = $1 FOR SHARE`, sessionID).Scan(&integrityStatus, &checkpoint.LastSequence, &checkpoint.HeadMAC)
	if errors.Is(err, sql.ErrNoRows) {
		var count int
		if countErr := q.QueryRowContext(ctx, `SELECT count(*) FROM session_command_entries WHERE session_id = $1`, sessionID).Scan(&count); countErr != nil {
			return nil, checkpoint, countErr
		}
		if count == 0 {
			return []domain.CommandEntry{}, checkpoint, nil
		}
		return nil, checkpoint, fmt.Errorf("session %q has no integrity classification; refusing replay", sessionID)
	}
	if err != nil {
		return nil, checkpoint, err
	}
	if integrityStatus != "verified" {
		return nil, checkpoint, fmt.Errorf("session %q is %s; refusing replay", sessionID, integrityStatus)
	}
	rows, err := q.QueryContext(ctx, `SELECT id, ts, command_sealed, sequence_no, previous_mac, integrity_mac FROM session_command_entries WHERE session_id = $1 ORDER BY sequence_no FOR SHARE`, sessionID)
	if err != nil {
		return nil, checkpoint, err
	}
	var stored []verifiedCommandRow
	for rows.Next() {
		var row verifiedCommandRow
		if err := rows.Scan(&row.id, &row.ts, &row.sealed, &row.sequence, &row.previousMAC, &row.integrityMAC); err != nil {
			rows.Close()
			return nil, checkpoint, err
		}
		stored = append(stored, row)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, checkpoint, err
	}
	rows.Close()
	if len(stored) == 0 {
		if checkpoint.LastSequence != 0 || !hmac.Equal(checkpoint.HeadMAC, make([]byte, 32)) {
			return nil, checkpoint, fmt.Errorf("recording integrity failure for session %q: all entries are missing but the chain head is not empty", sessionID)
		}
		return []domain.CommandEntry{}, checkpoint, nil
	}
	dek, found, err := s.loadDEK(ctx, q, sessionID)
	if err != nil {
		return nil, checkpoint, err
	}
	if !found {
		return nil, checkpoint, fmt.Errorf("session %q has recorded entries but no recording key", sessionID)
	}
	defer zero(dek)
	macKey := deriveIntegrityKey(dek, sessionID)
	defer zero(macKey)
	entries := make([]domain.CommandEntry, 0, len(stored))
	previous := make([]byte, 32)
	for i, row := range stored {
		wantSequence := int64(i + 1)
		if row.sequence != wantSequence {
			return nil, checkpoint, fmt.Errorf("recording integrity failure for session %q: sequence gap or duplicate at entry %d", sessionID, row.id)
		}
		if !hmac.Equal(row.previousMAC, previous) {
			return nil, checkpoint, fmt.Errorf("recording integrity failure for session %q: previous-entry link mismatch at entry %d", sessionID, row.id)
		}
		wantMAC := commandEntryMAC(macKey, sessionID, row.id, row.sequence, row.ts, row.previousMAC, row.sealed)
		if !hmac.Equal(row.integrityMAC, wantMAC) {
			return nil, checkpoint, fmt.Errorf("recording integrity failure for session %q: authentication failed at entry %d", sessionID, row.id)
		}
		command, err := openCommand(dek, sessionID, row.ts, row.sealed)
		if err != nil {
			return nil, checkpoint, fmt.Errorf("recording entry %d failed encryption authentication", row.id)
		}
		entry, err := entryFromText(domain.CommandEntry{ID: row.id, SessionID: sessionID, Timestamp: row.ts}, command)
		if err != nil {
			return nil, checkpoint, fmt.Errorf("recording entry %d is not one this version reads", row.id)
		}
		entries = append(entries, entry)
		previous = row.integrityMAC
	}
	if checkpoint.LastSequence != int64(len(stored)) || !hmac.Equal(checkpoint.HeadMAC, previous) {
		return nil, checkpoint, fmt.Errorf("recording integrity failure for session %q: stored head does not match the verified chain", sessionID)
	}
	return entries, checkpoint, nil
}

// ListBySession verifies the complete chain before returning even one page.
func (s *PostgresStore) ListBySession(ctx context.Context, sessionID string, page, pageSize int) ([]domain.CommandEntry, int, error) {
	entries, total, _, err := s.ListBySessionWithIntegrity(ctx, sessionID, page, pageSize)
	return entries, total, err
}

// ListBySessionWithIntegrity returns the exact verified chain head alongside the page.
func (s *PostgresStore) ListBySessionWithIntegrity(ctx context.Context, sessionID string, page, pageSize int) ([]domain.CommandEntry, int, domain.IntegrityCheckpoint, error) {
	entries, checkpoint, err := s.verifiedSessionSnapshot(ctx, sessionID)
	if err != nil {
		return nil, 0, checkpoint, err
	}
	total := len(entries)
	start := (page - 1) * pageSize
	if start >= total {
		return []domain.CommandEntry{}, total, checkpoint, nil
	}
	end := start + pageSize
	if end > total {
		end = total
	}
	return entries[start:end], total, checkpoint, nil
}

// RecordingsStartedBetween is domain.CommandRepository.RecordingsStartedBetween: the creation
// of a session's key is when its recording started. Nothing is unwrapped.
func (s *PostgresStore) RecordingsStartedBetween(ctx context.Context, from, to time.Time, limit int) ([]domain.SearchCandidate, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT session_id, created_at FROM session_recording_keys
		WHERE created_at >= $1 AND created_at < $2
		ORDER BY created_at DESC, session_id
		LIMIT $3`, from, to, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.SearchCandidate
	for rows.Next() {
		var c domain.SearchCandidate
		if err := rows.Scan(&c.SessionID, &c.StartedAt); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// EachCommand verifies the complete recording before invoking the callback.
// No prefix is exposed if a later entry in the chain is corrupt.
func (s *PostgresStore) EachCommand(ctx context.Context, sessionID string, fn func(domain.CommandEntry) bool) error {
	_, err := s.EachCommandWithIntegrity(ctx, sessionID, fn)
	return err
}

// EachCommandWithIntegrity hands over commands from a fully verified snapshot and returns
// the exact external-checkpoint candidate for that same snapshot.
func (s *PostgresStore) EachCommandWithIntegrity(ctx context.Context, sessionID string, fn func(domain.CommandEntry) bool) (domain.IntegrityCheckpoint, error) {
	entries, checkpoint, err := s.verifiedSessionSnapshot(ctx, sessionID)
	if err != nil {
		return checkpoint, err
	}
	for _, entry := range entries {
		if !fn(entry) {
			break
		}
	}
	return checkpoint, nil
}

// sealLegacyPlaintext upgrades a table created before encryption existed: it
// seals every plaintext row under its session's key, then drops the plaintext
// column, all in one transaction under an exclusive lock — so a second replica
// starting at the same moment waits, then finds nothing to do. On a table that
// was created with the encrypted shape it is a no-op.
func (s *PostgresStore) sealLegacyPlaintext(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx, `LOCK TABLE session_command_entries IN ACCESS EXCLUSIVE MODE`); err != nil {
		return err
	}
	var legacy int
	if err := tx.QueryRowContext(ctx, `
		SELECT count(*) FROM information_schema.columns
		WHERE table_schema = current_schema() AND table_name = 'session_command_entries' AND column_name = 'command'`).Scan(&legacy); err != nil {
		return err
	}
	if legacy == 0 {
		return tx.Commit()
	}

	if _, err := tx.ExecContext(ctx, `ALTER TABLE session_command_entries ADD COLUMN IF NOT EXISTS command_sealed BYTEA`); err != nil {
		return err
	}

	deks := map[string][]byte{}
	defer func() {
		for _, dek := range deks {
			zero(dek)
		}
	}()

	for {
		type legacyRow struct {
			id        int64
			sessionID string
			ts        time.Time
			command   string
		}
		rows, err := tx.QueryContext(ctx, `
			SELECT id, session_id, ts, command FROM session_command_entries
			WHERE command_sealed IS NULL ORDER BY id LIMIT 500`)
		if err != nil {
			return err
		}
		var batch []legacyRow
		for rows.Next() {
			var r legacyRow
			if err := rows.Scan(&r.id, &r.sessionID, &r.ts, &r.command); err != nil {
				rows.Close()
				return err
			}
			batch = append(batch, r)
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return err
		}
		rows.Close()
		if len(batch) == 0 {
			break
		}
		for _, r := range batch {
			dek, ok := deks[r.sessionID]
			if !ok {
				if dek, err = s.dekForWrite(ctx, tx, r.sessionID); err != nil {
					return err
				}
				deks[r.sessionID] = dek
			}
			ts := r.ts.UTC().Truncate(time.Microsecond)
			sealed, err := sealCommand(dek, r.sessionID, ts, r.command)
			if err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `UPDATE session_command_entries SET command_sealed = $1 WHERE id = $2`, sealed, r.id); err != nil {
				return err
			}
		}
	}

	if _, err := tx.ExecContext(ctx, `ALTER TABLE session_command_entries ALTER COLUMN command_sealed SET NOT NULL`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `ALTER TABLE session_command_entries DROP COLUMN command`); err != nil {
		return err
	}
	return tx.Commit()
}

// RewrapBatch is how many session keys one sweep re-wraps at most (ADR-0055).
const RewrapBatch = 50

// rewrapRace is nil, except in a test that plays another process re-wrapping the same key between
// RewrapDue's read and its write: what the compare-and-swap is for.
var rewrapRace func(sessionID string)

// Rewrapped is what one call to RewrapDue did.
type Rewrapped struct {
	Rewrapped int    // session keys now under the current key
	Skipped   int    // keys the earlier key does not unwrap: they stay as they are
	Found     int    // keys on this page
	Next      string // where the next call starts; "" when this page was the last
}

// RewrapDue re-wraps under the current key a page of up to RewrapBatch session keys still
// wrapped under an earlier key this store holds, after the session id after (ADR-0055). The
// data key itself does not change — the recording is not touched — and each re-wrap is a
// compare-and-swap on the old key; a key that does not unwrap is skipped and counted, never a
// reason to stop the others.
func (s *PostgresStore) RewrapDue(ctx context.Context, after string) (Rewrapped, error) {
	var out Rewrapped
	if len(s.previous) == 0 {
		return out, nil
	}
	var ids []string
	for id := range s.previous {
		ids = append(ids, id)
	}
	rows, err := s.db.QueryContext(ctx, `SELECT session_id, kek_id, wrapped_dek FROM session_recording_keys
		WHERE kek_id = ANY($1) AND session_id > $2 ORDER BY session_id LIMIT $3`, pq.Array(ids), after, RewrapBatch)
	if err != nil {
		return out, err
	}
	type row struct {
		session, kek string
		wrapped      []byte
	}
	var due []row
	for rows.Next() {
		var r row
		if err := rows.Scan(&r.session, &r.kek, &r.wrapped); err != nil {
			rows.Close()
			return out, err
		}
		due = append(due, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return out, err
	}
	out.Found = len(due)
	if len(due) == RewrapBatch {
		out.Next = due[len(due)-1].session
	}
	for _, r := range due {
		dek, err := s.previous[r.kek].Unwrap(r.wrapped, dekAAD(r.kek, r.session))
		if err != nil {
			out.Skipped++
			log.Printf("command-recorder: the recording key of session %s does not unwrap under %s: left as it is (%v)", r.session, r.kek, err)
			continue
		}
		wrapped, err := s.kek.Wrap(dek, dekAAD(s.kek.KeyID(), r.session))
		zero(dek)
		if err != nil {
			return out, err
		}
		if rewrapRace != nil {
			rewrapRace(r.session) // tests only: what another process does between the read and the write
		}
		res, err := s.db.ExecContext(ctx, `UPDATE session_recording_keys SET kek_id = $3, wrapped_dek = $4
			WHERE session_id = $1 AND kek_id = $2`, r.session, r.kek, s.kek.KeyID(), wrapped)
		if err != nil {
			return out, err
		}
		if c, _ := res.RowsAffected(); c == 1 {
			out.Rewrapped++
		}
	}
	return out, nil
}
