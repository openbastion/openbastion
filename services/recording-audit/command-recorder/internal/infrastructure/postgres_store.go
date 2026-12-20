// Package infrastructure — this file implements domain.CommandRepository
// against a real PostgreSQL database (github.com/lib/pq), encrypting every
// command at rest (envelope.go). Mirrors
// services/access/session-broker/internal/infrastructure/postgres_store.go.
package infrastructure

import (
	"context"
	"crypto/hmac"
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
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil { return err }
	defer tx.Rollback()

	grouped := make(map[string][]domain.CommandEntry)
	sessionIDs := make([]string, 0)
	for _, e := range entries {
		if _, ok := grouped[e.SessionID]; !ok { sessionIDs = append(sessionIDs, e.SessionID) }
		grouped[e.SessionID] = append(grouped[e.SessionID], e)
	}
	sort.Strings(sessionIDs)

	for _, sessionID := range sessionIDs {
		dek, err := s.dekForWrite(ctx, tx, sessionID)
		if err != nil { return err }
		defer zero(dek)

		if _, err := tx.ExecContext(ctx, `INSERT INTO session_recording_integrity
			(session_id, last_sequence, head_mac) VALUES ($1, 0, decode(repeat('00', 32), 'hex'))
			ON CONFLICT (session_id) DO NOTHING`, sessionID); err != nil { return err }

		var sequence int64
		var previous []byte
		if err := tx.QueryRowContext(ctx, `SELECT last_sequence, head_mac
			FROM session_recording_integrity WHERE session_id = $1 FOR UPDATE`, sessionID).Scan(&sequence, &previous); err != nil {
			return err
		}
		var legacy int
		if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM session_command_entries
			WHERE session_id = $1 AND sequence_no IS NULL`, sessionID).Scan(&legacy); err != nil { return err }
		if legacy != 0 {
			return fmt.Errorf("session %q contains legacy-unanchored entries; refusing to append until its integrity transition is handled", sessionID)
		}

		for _, e := range grouped[sessionID] {
			sequence++
			ts := e.Timestamp.UTC().Truncate(time.Microsecond)
			sealed, err := sealCommand(dek, sessionID, ts, e.Command)
			if err != nil { return err }
			var id int64
			if err := tx.QueryRowContext(ctx, `INSERT INTO session_command_entries
				(session_id, ts, command_sealed, sequence_no, previous_mac, integrity_mac)
				VALUES ($1, $2, $3, $4, $5, decode(repeat('00', 32), 'hex')) RETURNING id`,
				sessionID, ts, sealed, sequence, previous).Scan(&id); err != nil { return err }

			macKey := deriveIntegrityKey(dek, sessionID)
			mac := commandEntryMAC(macKey, sessionID, id, sequence, ts, previous, sealed)
			zero(macKey)
			if _, err := tx.ExecContext(ctx, `UPDATE session_command_entries SET integrity_mac = $1 WHERE id = $2`, mac, id); err != nil { return err }
			if _, err := tx.ExecContext(ctx, `UPDATE session_recording_integrity
				SET last_sequence = $2, head_mac = $3, updated_at = now() WHERE session_id = $1`,
				sessionID, sequence, mac); err != nil { return err }
			previous = mac
		}
	}
	return tx.Commit()
}

type verifiedCommandRow struct {
	id int64
	ts time.Time
	sealed []byte
	sequence int64
	previousMAC []byte
	integrityMAC []byte
}

func (s *PostgresStore) verifiedSession(ctx context.Context, sessionID string) ([]domain.CommandEntry, error) {
	var legacy int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM session_command_entries
		WHERE session_id = $1 AND sequence_no IS NULL`, sessionID).Scan(&legacy); err != nil {
		return nil, err
	}
	if legacy != 0 {
		return nil, fmt.Errorf("session %q is legacy-unanchored; its historical order has no cryptographic proof", sessionID)
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, ts, command_sealed, sequence_no, previous_mac, integrity_mac
		FROM session_command_entries WHERE session_id = $1 ORDER BY sequence_no`, sessionID)
	if err != nil { return nil, err }
	var stored []verifiedCommandRow
	for rows.Next() {
		var r verifiedCommandRow
		if err := rows.Scan(&r.id, &r.ts, &r.sealed, &r.sequence, &r.previousMAC, &r.integrityMAC); err != nil {
			rows.Close(); return nil, err
		}
		stored = append(stored, r)
	}
	if err := rows.Err(); err != nil { rows.Close(); return nil, err }
	rows.Close()
	if len(stored) == 0 {
		var headSequence int64
		err := s.db.QueryRowContext(ctx, `SELECT last_sequence FROM session_recording_integrity WHERE session_id = $1`, sessionID).Scan(&headSequence)
		if errors.Is(err, sql.ErrNoRows) { return []domain.CommandEntry{}, nil }
		if err != nil { return nil, err }
		if headSequence != 0 { return nil, fmt.Errorf("recording integrity failure for session %q: all entries are missing but the chain head is not empty", sessionID) }
		return []domain.CommandEntry{}, nil
	}

	var headSequence int64
	var headMAC []byte
	if err := s.db.QueryRowContext(ctx, `SELECT last_sequence, head_mac FROM session_recording_integrity WHERE session_id = $1`, sessionID).Scan(&headSequence, &headMAC); err != nil {
		return nil, fmt.Errorf("recording integrity state missing for session %q: %w", sessionID, err)
	}
	dek, found, err := s.loadDEK(ctx, s.db, sessionID)
	if err != nil { return nil, err }
	if !found { return nil, fmt.Errorf("session %q has recorded entries but no recording key", sessionID) }
	defer zero(dek)
	macKey := deriveIntegrityKey(dek, sessionID)
	defer zero(macKey)

	entries := make([]domain.CommandEntry, 0, len(stored))
	previous := make([]byte, 32)
	for i, r := range stored {
		wantSequence := int64(i + 1)
		if r.sequence != wantSequence {
			return nil, fmt.Errorf("recording integrity failure for session %q: sequence gap or duplicate at entry %d", sessionID, r.id)
		}
		if !hmac.Equal(r.previousMAC, previous) {
			return nil, fmt.Errorf("recording integrity failure for session %q: previous-entry link mismatch at entry %d", sessionID, r.id)
		}
		wantMAC := commandEntryMAC(macKey, sessionID, r.id, r.sequence, r.ts, r.previousMAC, r.sealed)
		if !hmac.Equal(r.integrityMAC, wantMAC) {
			return nil, fmt.Errorf("recording integrity failure for session %q: authentication failed at entry %d", sessionID, r.id)
		}
		command, err := openCommand(dek, sessionID, r.ts, r.sealed)
		if err != nil { return nil, fmt.Errorf("recording entry %d failed encryption authentication", r.id) }
		entries = append(entries, domain.CommandEntry{ID:r.id, SessionID:sessionID, Timestamp:r.ts, Command:command})
		previous = r.integrityMAC
	}
	if headSequence != int64(len(stored)) || !hmac.Equal(headMAC, previous) {
		return nil, fmt.Errorf("recording integrity failure for session %q: stored head does not match the verified chain", sessionID)
	}
	return entries, nil
}

// ListBySession verifies the entire chain before returning even one page. This
// prevents a valid-looking page from being disclosed when another entry in the
// same recording has been removed or altered.
func (s *PostgresStore) ListBySession(ctx context.Context, sessionID string, page, pageSize int) ([]domain.CommandEntry, int, error) {
	entries, err := s.verifiedSession(ctx, sessionID)
	if err != nil { return nil, 0, err }
	total := len(entries)
	start := (page - 1) * pageSize
	if start >= total { return []domain.CommandEntry{}, total, nil }
	end := start + pageSize
	if end > total { end = total }
	return entries[start:end], total, nil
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

// EachCommand is domain.CommandRepository.EachCommand: one unwrap of the session's key, then
// each entry opened, handed to fn, and dropped.
func (s *PostgresStore) EachCommand(ctx context.Context, sessionID string, fn func(domain.CommandEntry) bool) error {
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, ts, command_sealed FROM session_command_entries
		WHERE session_id = $1
		ORDER BY ts, id`, sessionID)
	if err != nil {
		return err
	}
	defer rows.Close()
	var dek []byte
	defer func() { zero(dek) }()
	for rows.Next() {
		var id int64
		var ts time.Time
		var sealed []byte
		if err := rows.Scan(&id, &ts, &sealed); err != nil {
			return err
		}
		if dek == nil {
			d, found, err := s.loadDEK(ctx, s.db, sessionID)
			if err != nil {
				return err
			}
			if !found {
				return fmt.Errorf("session %q has recorded entries but no recording key", sessionID)
			}
			dek = d
		}
		command, err := openCommand(dek, sessionID, ts, sealed)
		if err != nil {
			return fmt.Errorf("recording entry %d failed authentication (altered, moved, or sealed under another key)", id)
		}
		if !fn(domain.CommandEntry{ID: id, SessionID: sessionID, Timestamp: ts, Command: command}) {
			return nil
		}
	}
	return rows.Err()
}

// EachCommand verifies the complete recording before invoking the callback.
// No prefix is exposed if a later entry in the chain is corrupt.
func (s *PostgresStore) EachCommand(ctx context.Context, sessionID string, fn func(domain.CommandEntry) bool) error {
	entries, err := s.verifiedSession(ctx, sessionID)
	if err != nil { return err }
	for _, entry := range entries {
		if !fn(entry) { break }
	}
	return nil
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
