package infrastructure

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/lib/pq"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
)

// The revisions of a session the Audit Service has not attested yet (ADR-0234).

// record keeps the revision sess was just written at, in the transaction that wrote it, and makes it
// the row sess is known by. An entry already there for this revision is not of this row, which was one
// revision behind it under its lock: it is replaced, so that it never holds up the end of a session.
func (s *PostgresStore) record(ctx context.Context, q querier, sess *domain.Session, previous [32]byte) error {
	e := domain.SignUnattested(s.keys[0], sess.ID, sess.MetadataRevision, previous, domain.MetadataDigest(sess))
	if _, err := q.ExecContext(ctx, `
		INSERT INTO session_metadata_unattested (session_id, revision, previous_sha256, metadata_sha256, key_id, mac)
		VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (session_id, revision) DO UPDATE
		SET previous_sha256 = EXCLUDED.previous_sha256, metadata_sha256 = EXCLUDED.metadata_sha256,
		    key_id = EXCLUDED.key_id, mac = EXCLUDED.mac, created_at = now()`,
		sess.ID, int64(e.Revision), e.Previous[:], e.Digest[:], e.KeyID, e.MAC); err != nil {
		return fmt.Errorf("record revision %d of session %s (ADR-0234): %w", e.Revision, sess.ID, err)
	}
	sess.Stored = e.MetadataHead
	return nil
}

// catchUp attests, in order, every revision from the head to the row sess, if the entries prove each
// of them; it attests none otherwise.
//
// Entries go once attested, so a missing one may mean the head moved since it was read: that refusal
// is worth another look. Without any entry, a row one ahead is attested as ADR-0116 §5 has it: a
// Broker from before ADR-0234 wrote it.
func (s *PostgresStore) catchUp(ctx context.Context, sess *domain.Session, head domain.MetadataHead) error {
	entries, err := s.unattested(ctx, sess.ID, head.Revision, sess.MetadataRevision)
	if err != nil {
		return err
	}
	ahead := sess.MetadataRevision - head.Revision
	if len(entries) == 0 && ahead == 1 {
		return s.attestOne(ctx, sess)
	}
	if uint64(len(entries)) != ahead {
		return headRefusal{ahead: true, why: fmt.Sprintf("session %q is at revision %d, %d ahead of its head, and %d of these changes are recorded: it is not used",
			sess.ID, sess.MetadataRevision, ahead, len(entries))}
	}
	if err := domain.VerifyUnattested(s.keys, sess.ID, head, sess.Stored, entries); err != nil {
		return headRefusal{why: fmt.Sprintf("the changes recorded for session %q do not lead from its head, revision %d, to its row, revision %d: it is not used",
			sess.ID, head.Revision, sess.MetadataRevision)}
	}
	for i, e := range entries {
		err := s.attestRow(ctx, sess.ID, e.MetadataHead)
		if errors.Is(err, domain.ErrMetadataSuperseded) && i < len(entries)-1 {
			continue // somebody else attests them too, and is further
		}
		if err != nil {
			return err
		}
	}
	s.forget(ctx, sess.ID, sess.MetadataRevision)
	return nil
}

func (s *PostgresStore) unattested(ctx context.Context, id string, after, upTo uint64) ([]domain.UnattestedRevision, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT revision, previous_sha256, metadata_sha256, key_id, mac FROM session_metadata_unattested
		WHERE session_id = $1 AND revision > $2 AND revision <= $3
		ORDER BY revision`, id, int64(after), int64(upTo))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []domain.UnattestedRevision
	for rows.Next() {
		var e domain.UnattestedRevision
		var revision int64
		var previous, digest []byte
		if err := rows.Scan(&revision, &previous, &digest, &e.KeyID, &e.MAC); err != nil {
			return nil, err
		}
		e.Revision = uint64(revision)
		copy(e.Previous[:], previous)
		copy(e.Digest[:], digest)
		out = append(out, e)
	}
	return out, rows.Err()
}

// forget drops the entries up to an attested revision. One left behind proves nothing more than the
// head does, and the sweep drops it: a failure is not the caller's.
func (s *PostgresStore) forget(ctx context.Context, id string, upTo uint64) {
	if s.attestor == nil {
		return
	}
	if _, err := s.db.ExecContext(ctx, `DELETE FROM session_metadata_unattested WHERE session_id = $1 AND revision <= $2`, id, int64(upTo)); err != nil {
		log.Printf("session-broker: ADR-0234: the attested changes of session %q stay recorded until the next sweep: %v", id, err)
	}
}

// AttestationSweep attests what an outage of the Audit Service left behind, without waiting for the
// sessions to be read (ADR-0234 §7). For one goroutine.
type AttestationSweep struct {
	store   *PostgresStore
	age     time.Duration
	refused []string // named once, then left alone: only a read may still find them repaired
}

// NewAttestationSweep leaves alone the changes younger than age, whose Broker attests them itself.
func NewAttestationSweep(store *PostgresStore, age time.Duration) *AttestationSweep {
	return &AttestationSweep{store: store, age: age}
}

// Run takes up to limit sessions, the oldest change first. It stops at the first error that is not
// about one session: the Audit Service or the database does not answer.
func (w *AttestationSweep) Run(ctx context.Context, limit int) (attested int, err error) {
	rows, err := w.store.db.QueryContext(ctx, `
		SELECT session_id, max(revision) FROM session_metadata_unattested
		WHERE session_id <> ALL($1)
		GROUP BY session_id
		HAVING min(created_at) < now() - make_interval(secs => $2)
		ORDER BY min(created_at), session_id
		LIMIT $3`, pq.Array(append([]string{}, w.refused...)), w.age.Seconds(), limit)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	type owed struct {
		id       string
		revision int64
	}
	var due []owed
	for rows.Next() {
		var o owed
		if err := rows.Scan(&o.id, &o.revision); err != nil {
			return 0, err
		}
		due = append(due, o)
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	for _, o := range due {
		sess, err := w.store.read(ctx, o.id, nil)
		switch {
		case errors.Is(err, domain.ErrNotFound): // deleted since, and its entries with it
			continue
		case errors.Is(err, domain.ErrMetadataIntegrity): // read named it
			w.refused = append(w.refused, o.id)
			continue
		case err != nil:
			return attested, err
		}
		// The entry was committed with its row, before this read of the row.
		if sess.MetadataRevision < uint64(o.revision) {
			log.Printf("session-broker: ADR-0234: session %q is at revision %d, and a change is recorded at revision %d: its row was put back to an older one",
				o.id, sess.MetadataRevision, o.revision)
			w.refused = append(w.refused, o.id)
			continue
		}
		w.store.forget(ctx, o.id, sess.MetadataRevision)
		attested++
	}
	return attested, nil
}
