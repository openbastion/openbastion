package infrastructure_test

// A session changed while the Audit Service is down is attested from its signed entries afterwards
// (ADR-0234), and from nothing else. Skipped without TEST_DATABASE_URL.

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"log"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/infrastructure"
)

func dropEntries(t *testing.T, db *sql.DB, id string) {
	t.Helper()
	if _, err := db.Exec(`DELETE FROM session_metadata_unattested WHERE session_id = $1`, id); err != nil {
		t.Fatal(err)
	}
}

func entries(t *testing.T, db *sql.DB, id string) (n int) {
	t.Helper()
	if err := db.QueryRow(`SELECT count(*) FROM session_metadata_unattested WHERE session_id = $1`, id).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// changedInOutage is a session attested at revision 1, then changed n times with the Audit Service down.
func changedInOutage(t *testing.T, store *infrastructure.PostgresStore, ledger *fakeLedger, n int) *domain.Session {
	t.Helper()
	sess := attestedSession(t, store, domain.StatusActive)
	ledger.down = errors.New("connection refused")
	defer func() { ledger.down = nil }()
	for i := 0; i < n; i++ {
		if err := owe(store, sess, i%2 == 0); !errors.Is(err, domain.ErrUnavailable) {
			t.Fatalf("change %d during the outage: %v, want ErrUnavailable", i, err)
		}
	}
	return sess
}

func captureLog(t *testing.T) *bytes.Buffer {
	var out bytes.Buffer
	was := log.Writer()
	log.SetOutput(&out)
	t.Cleanup(func() { log.SetOutput(was) })
	return &out
}

func TestUnattested_AnOutageIsRepairedInOrder(t *testing.T) {
	ctx := context.Background()
	db, _ := isolatedDB(t)
	ledger := &fakeLedger{}
	store := brokerOn(db, ledger)
	inOrder := func(t *testing.T, id string, last uint64) {
		t.Helper()
		past := ledger.past[id]
		if len(past) != int(last) {
			t.Fatalf("%d revisions attested, want each of %d", len(past), last)
		}
		for i, h := range past {
			if h.Revision != uint64(i+1) {
				t.Fatalf("attested out of order: %+v", past)
			}
		}
		if n := entries(t, db, id); n != 0 {
			t.Fatalf("%d entries left once attested", n)
		}
	}

	t.Run("with the Audit Service up, no entry stays", func(t *testing.T) {
		sess := attestedSession(t, store, domain.StatusActive)
		if err := owe(store, sess, true); err != nil {
			t.Fatal(err)
		}
		inOrder(t, sess.ID, 2)
	})
	t.Run("by a read", func(t *testing.T) {
		sess := changedInOutage(t, store, ledger, 4)
		if got, err := store.Get(ctx, sess.ID); err != nil || got.MetadataRevision != 5 {
			t.Fatalf("%+v %v", got, err)
		}
		inOrder(t, sess.ID, 5)
	})
	t.Run("by the next change", func(t *testing.T) {
		sess := changedInOutage(t, store, ledger, 3)
		if err := owe(store, sess, false); err != nil {
			t.Fatal(err)
		}
		inOrder(t, sess.ID, 5)
	})
	t.Run("the Broker stops between two attestations", func(t *testing.T) {
		sess := changedInOutage(t, store, ledger, 3)
		l := &interruptedLedger{fakeLedger: ledger}
		l.beforeAttest = func() { l.beforeAttest = func() { ledger.down = errors.New("stopped") } }
		_, err := brokerOn(db, l).Get(ctx, sess.ID)
		ledger.down = nil
		if !errors.Is(err, domain.ErrUnavailable) || ledger.heads[sess.ID].Revision != 2 {
			t.Fatalf("stopped half-way: %v, head %+v, want revision 2", err, ledger.heads[sess.ID])
		}
		if got, err := store.Get(ctx, sess.ID); err != nil || got.MetadataRevision != 4 {
			t.Fatalf("%+v %v", got, err)
		}
		inOrder(t, sess.ID, 4)
	})
	t.Run("another Broker repairs it between the head and the entries", func(t *testing.T) {
		sess := changedInOutage(t, store, ledger, 3)
		l := &interruptedLedger{fakeLedger: ledger}
		l.afterHead = func() {
			if _, err := store.Get(ctx, sess.ID); err != nil {
				t.Fatal(err)
			}
		}
		if got, err := brokerOn(db, l).Get(ctx, sess.ID); err != nil || got.MetadataRevision != 4 {
			t.Fatalf("%+v %v", got, err)
		}
	})
	t.Run("another Broker is further with the same entries", func(t *testing.T) {
		sess := changedInOutage(t, store, ledger, 3)
		l := &interruptedLedger{fakeLedger: ledger}
		l.beforeAttest = func() {
			if _, err := store.Get(ctx, sess.ID); err != nil {
				t.Fatal(err)
			}
		}
		if got, err := brokerOn(db, l).Get(ctx, sess.ID); err != nil || got.MetadataRevision != 4 {
			t.Fatalf("%+v %v", got, err)
		}
		inOrder(t, sess.ID, 4)
	})
	t.Run("many Brokers at once", func(t *testing.T) {
		sess := changedInOutage(t, store, ledger, 9)
		var readers sync.WaitGroup
		for i := 0; i < 8; i++ {
			readers.Add(1)
			go func() {
				defer readers.Done()
				if got, err := brokerOn(db, ledger).Get(ctx, sess.ID); err != nil || got.MetadataRevision != 10 {
					t.Errorf("%+v %v", got, err)
				}
			}()
		}
		readers.Wait()
		inOrder(t, sess.ID, 10)
	})
	t.Run("a session created during the outage", func(t *testing.T) {
		silent := infrastructure.NewPostgresStore(db, testMetadataKey)
		sess := attestedSession(t, silent, domain.StatusActive)
		if n := entries(t, db, sess.ID); n != 1 {
			t.Fatalf("%d entries, want the first revision's", n)
		}
		if _, err := store.Get(ctx, sess.ID); err != nil {
			t.Fatal(err)
		}
		inOrder(t, sess.ID, 1)
	})
	t.Run("one change of a Broker from before ADR-0234", func(t *testing.T) {
		sess := changedInOutage(t, store, ledger, 1)
		dropEntries(t, db, sess.ID)
		if got, err := store.Get(ctx, sess.ID); err != nil || got.MetadataRevision != 2 {
			t.Fatalf("%+v %v", got, err)
		}
	})
	t.Run("the change is not made without its entry", func(t *testing.T) {
		sess := attestedSession(t, store, domain.StatusActive)
		if _, err := db.Exec(`ALTER TABLE session_metadata_unattested RENAME TO away`); err != nil {
			t.Fatal(err)
		}
		err := owe(store, sess, true)
		if _, back := db.Exec(`ALTER TABLE away RENAME TO session_metadata_unattested`); back != nil {
			t.Fatal(back)
		}
		if err == nil || snapshot(t, db, sess.ID).revision != 1 {
			t.Fatalf("changed without its entry: %v", err)
		}
	})
}

// What somebody who can write the table, without the key, may try during the outage.
func TestUnattested_AttacksAreRefused(t *testing.T) {
	ctx := context.Background()
	db, _ := isolatedDB(t)
	ledger := &fakeLedger{}
	store := brokerOn(db, ledger)
	exec := func(t *testing.T, q string, args ...any) {
		t.Helper()
		if res, err := db.Exec(q, args...); err != nil {
			t.Fatal(err)
		} else if n, _ := res.RowsAffected(); n == 0 {
			t.Fatalf("the attack changed nothing: %s", q)
		}
	}
	const entry = `UPDATE session_metadata_unattested SET `
	for name, attack := range map[string]func(*testing.T, *domain.Session){
		"an entry removed": func(t *testing.T, s *domain.Session) {
			exec(t, `DELETE FROM session_metadata_unattested WHERE session_id = $1 AND revision = 3`, s.ID)
		},
		"all of them removed": func(t *testing.T, s *domain.Session) { dropEntries(t, db, s.ID) },
		"a MAC altered": func(t *testing.T, s *domain.Session) {
			exec(t, entry+`mac = sha256(mac) WHERE session_id = $1 AND revision = 2`, s.ID)
		},
		"a digest altered, and the next entry with it": func(t *testing.T, s *domain.Session) {
			exec(t, entry+`metadata_sha256 = sha256('x') WHERE session_id = $1 AND revision = 2`, s.ID)
			exec(t, entry+`previous_sha256 = sha256('x') WHERE session_id = $1 AND revision = 3`, s.ID)
		},
		"another key named": func(t *testing.T, s *domain.Session) {
			exec(t, entry+`key_id = 'k-unknown' WHERE session_id = $1 AND revision = 2`, s.ID)
		},
		"the entries of another session": func(t *testing.T, s *domain.Session) {
			other := changedInOutage(t, store, ledger, 3)
			dropEntries(t, db, s.ID)
			exec(t, entry+`session_id = $1 WHERE session_id = $2`, s.ID, other.ID)
		},
		"the row altered with its entries sound": func(t *testing.T, s *domain.Session) {
			exec(t, `UPDATE sessions SET justification = justification || '!' WHERE id = $1`, s.ID)
		},
	} {
		t.Run(name, func(t *testing.T) {
			sess := changedInOutage(t, store, ledger, 3)
			attack(t, sess)
			for i := 0; i < 2; i++ {
				if _, err := store.Get(ctx, sess.ID); !errors.Is(err, domain.ErrMetadataIntegrity) {
					t.Fatalf("read %d: %v, want ErrMetadataIntegrity", i, err)
				}
			}
			if head := ledger.heads[sess.ID]; head.Revision != 1 {
				t.Fatalf("the head moved to %+v", head)
			}
		})
	}
	t.Run("the row put back once repaired", func(t *testing.T) {
		sess := changedInOutage(t, store, ledger, 1)
		second := snapshot(t, db, sess.ID)
		ledger.down = errors.New("connection refused")
		if err := owe(store, sess, false); !errors.Is(err, domain.ErrUnavailable) {
			t.Fatal(err)
		}
		ledger.down = nil
		if _, err := store.Get(ctx, sess.ID); err != nil {
			t.Fatal(err)
		}
		restore(t, db, sess.ID, second)
		exec(t, `UPDATE sessions SET after_use_owed = true WHERE id = $1`, sess.ID)
		if _, err := store.Get(ctx, sess.ID); !errors.Is(err, domain.ErrMetadataIntegrity) {
			t.Fatalf("%v, want ErrMetadataIntegrity", err)
		}
	})

	// Two histories from one row, each signed: the first is wiped, the second is the session's.
	fork := func(t *testing.T) (sess *domain.Session, wiped string) {
		sess = attestedSession(t, store, domain.StatusActive)
		first := snapshot(t, db, sess.ID)
		ledger.down = errors.New("connection refused")
		defer func() { ledger.down = nil }()
		now := time.Now()
		ended := *sess
		ended.Status, ended.TerminatedAt = domain.StatusTerminated, &now
		if err := store.Save(ctx, &ended); !errors.Is(err, domain.ErrUnavailable) {
			t.Fatal(err)
		}
		if err := db.QueryRow(`SELECT row_to_json(e) FROM session_metadata_unattested e WHERE session_id = $1`, sess.ID).Scan(&wiped); err != nil {
			t.Fatal(err)
		}
		restore(t, db, sess.ID, first)
		for _, owed := range []bool{true, false} {
			if err := owe(store, sess, owed); !errors.Is(err, domain.ErrUnavailable) {
				t.Fatal(err)
			}
		}
		return sess, wiped
	}
	t.Run("a history wiped does not hold up the next", func(t *testing.T) {
		sess, _ := fork(t)
		if got, err := store.Get(ctx, sess.ID); err != nil || got.MetadataRevision != 3 {
			t.Fatalf("%+v %v", got, err)
		}
	})
	t.Run("an entry of a history wiped", func(t *testing.T) {
		sess, wiped := fork(t)
		exec(t, `DELETE FROM session_metadata_unattested WHERE session_id = $1 AND revision = 2`, sess.ID)
		exec(t, `INSERT INTO session_metadata_unattested SELECT * FROM json_populate_record(NULL::session_metadata_unattested, $1::json)`, wiped)
		if _, err := store.Get(ctx, sess.ID); !errors.Is(err, domain.ErrMetadataIntegrity) || ledger.heads[sess.ID].Revision != 1 {
			t.Fatalf("%v, head %+v", err, ledger.heads[sess.ID])
		}
	})
}

func TestUnattested_TheSweep(t *testing.T) {
	ctx := context.Background()
	db, _ := isolatedDB(t)
	ledger := &fakeLedger{}
	store := brokerOn(db, ledger)
	sweep := infrastructure.NewAttestationSweep(store, time.Minute)
	old := func(t *testing.T, id string) {
		t.Helper()
		if _, err := db.Exec(`UPDATE session_metadata_unattested SET created_at = created_at - interval '2 minutes' WHERE session_id = $1`, id); err != nil {
			t.Fatal(err)
		}
	}
	run := func(t *testing.T, limit, want int) {
		t.Helper()
		if n, err := sweep.Run(ctx, limit); err != nil || n != want {
			t.Fatalf("%d attested, %v; want %d", n, err, want)
		}
	}

	young := changedInOutage(t, store, ledger, 2)
	run(t, 10, 0)
	if entries(t, db, young.ID) != 2 {
		t.Fatal("a change its own Broker may still attest was taken")
	}

	var ids []string
	for i := 0; i < 3; i++ {
		s := changedInOutage(t, store, ledger, 2)
		old(t, s.ID)
		ids = append(ids, s.ID)
	}
	ledger.down = errors.New("connection refused")
	if n, err := sweep.Run(ctx, 10); n != 0 || !errors.Is(err, domain.ErrUnavailable) {
		t.Fatalf("with the Audit Service down: %d %v", n, err)
	}
	ledger.down = nil
	run(t, 2, 2) // a batch
	run(t, 2, 1)
	for _, id := range ids {
		if ledger.heads[id].Revision != 3 || entries(t, db, id) != 0 {
			t.Fatalf("session %s: head %+v, %d entries", id, ledger.heads[id], entries(t, db, id))
		}
	}

	// An entry left behind by a failed delete goes.
	left := attestedSession(t, infrastructure.NewPostgresStore(db, testMetadataKey), domain.StatusActive)
	if err := ledger.AttestMetadata(ctx, left.ID, 1, domain.MetadataDigest(left), testMetadataKey.ID); err != nil {
		t.Fatal(err)
	}
	old(t, left.ID)
	run(t, 10, 1)
	if entries(t, db, left.ID) != 0 {
		t.Fatal("an attested entry stays")
	}

	// Sessions that cannot be repaired are named once, and do not hold up the others behind them.
	out := captureLog(t)
	forged := changedInOutage(t, store, ledger, 2)
	if _, err := db.Exec(`UPDATE session_metadata_unattested SET mac = sha256(mac) WHERE session_id = $1`, forged.ID); err != nil {
		t.Fatal(err)
	}
	old(t, forged.ID)
	put := attestedSession(t, store, domain.StatusActive)
	first := snapshot(t, db, put.ID)
	ledger.down = errors.New("connection refused")
	if err := owe(store, put, true); !errors.Is(err, domain.ErrUnavailable) {
		t.Fatal(err)
	}
	ledger.down = nil
	restore(t, db, put.ID, first)
	if _, err := db.Exec(`UPDATE sessions SET after_use_owed = false WHERE id = $1`, put.ID); err != nil {
		t.Fatal(err)
	}
	old(t, put.ID)
	behind := changedInOutage(t, store, ledger, 2)
	old(t, behind.ID)
	run(t, 1, 0)
	run(t, 1, 0)
	run(t, 1, 1)
	run(t, 10, 0)
	for _, id := range []string{forged.ID, put.ID} {
		if n := strings.Count(out.String(), id); n != 1 {
			t.Errorf("session %s is named %d times:\n%s", id, n, out)
		}
	}
	if !strings.Contains(out.String(), "put back to an older one") {
		t.Errorf("the row put back is not said:\n%s", out)
	}
}

// ADR-0234 §9: an outage in the middle of a key rotation.
func TestUnattested_TheOldKeyIsNeededWhileAnEntryIsUnderIt(t *testing.T) {
	ctx := context.Background()
	db, _ := isolatedDB(t)
	old := domain.MetadataKey{ID: "test-k0", Key: []byte("fedcba9876543210fedcba9876543210")}
	ledger := &fakeLedger{}
	before, rotating := brokerOn(db, ledger, old), brokerOn(db, ledger, testMetadataKey, old)
	sess := changedInOutage(t, before, ledger, 2)
	ledger.down = errors.New("connection refused")
	if err := owe(rotating, sess, true); !errors.Is(err, domain.ErrUnavailable) { // the row is under the new key
		t.Fatal(err)
	}
	if done, remaining, err := rotating.Reattest(ctx, 10); err != nil || done != 0 || remaining != 2 {
		t.Fatalf("%d re-signed, %d remaining, %v; want the two entries under the old key", done, remaining, err)
	}
	ledger.down = nil
	if got, err := rotating.Get(ctx, sess.ID); err != nil || got.MetadataRevision != 4 {
		t.Fatalf("%+v %v", got, err)
	}
	if _, remaining, err := rotating.Reattest(ctx, 10); err != nil || remaining != 0 {
		t.Fatalf("%d remaining, %v", remaining, err)
	}

	// A row still under the old key, two changes ahead: repaired, then re-signed.
	sess = changedInOutage(t, before, ledger, 2)
	if done, remaining, err := rotating.Reattest(ctx, 10); err != nil || done != 1 || remaining != 0 {
		t.Fatalf("%d re-signed, %d remaining, %v", done, remaining, err)
	}
	if got, err := brokerOn(db, ledger).Get(ctx, sess.ID); err != nil || got.MetadataRevision != 4 {
		t.Fatalf("under the new key alone: %+v %v", got, err)
	}
}
