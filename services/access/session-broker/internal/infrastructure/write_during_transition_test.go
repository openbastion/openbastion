package infrastructure_test

// Two Brokers change one session one after the other, and their attestations reach the Audit Service in
// any order: both changes are made, and both are confirmed (ADR-0116 §5). Skipped without
// TEST_DATABASE_URL.

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/infrastructure"
)

func brokerOn(db *sql.DB, l interface {
	domain.MetadataAttestor
	domain.MetadataHeadReader
}, keys ...domain.MetadataKey) *infrastructure.PostgresStore {
	if len(keys) == 0 {
		keys = []domain.MetadataKey{testMetadataKey}
	}
	return infrastructure.NewPostgresStore(db, keys[0], keys[1:]...).WithAttestor(l).WithHeads(l)
}

// distantLedger is the ledger of a Broker whose attestations take their time to arrive.
type distantLedger struct {
	*fakeLedger
	away time.Duration
}

func (l *distantLedger) AttestMetadata(ctx context.Context, id string, revision uint64, digest [32]byte, keyID string) error {
	time.Sleep(l.away)
	return l.fakeLedger.AttestMetadata(ctx, id, revision, digest, keyID)
}

// owe is one change of sess, which stays active.
func owe(store *infrastructure.PostgresStore, sess *domain.Session, owed bool) error {
	next := *sess
	next.AfterUseOwed = owed
	ok, err := store.SaveIfStatus(context.Background(), &next, domain.StatusActive)
	if err == nil && !ok {
		return errors.New("not changed")
	}
	return err
}

func TestPostgresWrite_TwoBrokersAttestInAnyOrder(t *testing.T) {
	ctx := context.Background()
	db, _ := isolatedDB(t)
	ledger := &fakeLedger{}
	other := brokerOn(db, ledger)
	silent := infrastructure.NewPostgresStore(db, testMetadataKey) // commits, and has not attested yet
	at := func(t *testing.T, id string, revision uint64) {
		t.Helper()
		got, err := other.Get(ctx, id)
		if err != nil || got.MetadataRevision != revision || ledger.heads[id].Revision != revision {
			t.Fatalf("afterwards %+v %v, head %+v, want revision %d", got, err, ledger.heads[id], revision)
		}
	}

	t.Run("too late: the next change is attested first", func(t *testing.T) {
		sess := attestedSession(t, other, domain.StatusActive)
		l := &interruptedLedger{fakeLedger: ledger}
		l.beforeAttest = func() {
			if _, err := other.Get(ctx, sess.ID); err != nil { // attests this change for its author
				t.Fatal(err)
			}
			if err := owe(other, sess, false); err != nil {
				t.Fatal(err)
			}
		}
		if err := owe(brokerOn(db, l), sess, true); err != nil {
			t.Fatalf("the first change: %v", err)
		}
		at(t, sess.ID, 3)
	})
	t.Run("too early: the change before is not attested yet", func(t *testing.T) {
		sess := attestedSession(t, other, domain.StatusActive)
		l := &interruptedLedger{fakeLedger: ledger}
		l.beforeAttest = func() {
			if err := owe(other, sess, false); err != nil {
				t.Fatalf("the second change: %v", err)
			}
		}
		if err := owe(brokerOn(db, l), sess, true); err != nil {
			t.Fatalf("the first change: %v", err)
		}
		at(t, sess.ID, 3)
	})
	t.Run("the third of three, the first on its way from a Broker from before ADR-0234", func(t *testing.T) {
		sess := attestedSession(t, other, domain.StatusActive)
		if err := owe(silent, sess, true); err != nil {
			t.Fatal(err)
		}
		first, err := silent.Get(ctx, sess.ID)
		if err != nil {
			t.Fatal(err)
		}
		if err := owe(silent, sess, false); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`DELETE FROM session_metadata_unattested WHERE session_id = $1 AND revision = 2`, sess.ID); err != nil {
			t.Fatal(err)
		}
		late := make(chan error, 1)
		go func() {
			time.Sleep(30 * time.Millisecond)
			late <- ledger.AttestMetadata(ctx, sess.ID, 2, domain.MetadataDigest(first), testMetadataKey.ID)
		}()
		err = owe(other, sess, true)
		if attested := <-late; attested != nil || err != nil {
			t.Fatalf("first %v, third %v", attested, err)
		}
		at(t, sess.ID, 4)
	})
	t.Run("the Broker of the change before died", func(t *testing.T) {
		sess := attestedSession(t, other, domain.StatusActive)
		if err := owe(silent, sess, true); err != nil {
			t.Fatal(err)
		}
		if err := owe(other, sess, false); err != nil {
			t.Fatal(err)
		}
		at(t, sess.ID, 3)
	})
	t.Run("too early, then too late", func(t *testing.T) {
		sess := attestedSession(t, other, domain.StatusActive)
		if err := owe(silent, sess, true); err != nil {
			t.Fatal(err)
		}
		before, err := silent.Get(ctx, sess.ID)
		if err != nil {
			t.Fatal(err)
		}
		l := &interruptedLedger{fakeLedger: ledger}
		l.beforeAttest = func() {
			// Refused as a jump; then, before it attests the change before, everybody else goes on.
			l.beforeAttest = func() {
				if err := ledger.AttestMetadata(ctx, sess.ID, 2, domain.MetadataDigest(before), testMetadataKey.ID); err != nil {
					t.Fatal(err)
				}
				if _, err := other.Get(ctx, sess.ID); err != nil {
					t.Fatal(err)
				}
				if err := owe(other, sess, true); err != nil {
					t.Fatal(err)
				}
			}
		}
		if err := owe(brokerOn(db, l), sess, false); err != nil {
			t.Fatalf("the change: %v", err)
		}
		at(t, sess.ID, 4)
	})
	t.Run("a Broker that has the next key reads the change first", func(t *testing.T) {
		sess := attestedSession(t, other, domain.StatusActive)
		next := testMetadataKey
		next.ID, next.Key = "k-next", append([]byte(nil), testMetadataKey.Key...)
		next.Key[0] ^= 1
		l := &interruptedLedger{fakeLedger: ledger}
		l.beforeAttest = func() {
			if _, err := brokerOn(db, ledger, next, testMetadataKey).Get(ctx, sess.ID); err != nil {
				t.Fatal(err)
			}
		}
		if err := owe(brokerOn(db, l), sess, true); err != nil {
			t.Fatalf("the change: %v", err)
		}
		at(t, sess.ID, 2)
	})
	t.Run("without a script", func(t *testing.T) {
		sess := attestedSession(t, other, domain.StatusActive)
		var brokers sync.WaitGroup
		for b := 0; b < 3; b++ {
			store := brokerOn(db, &distantLedger{fakeLedger: ledger, away: time.Duration(b) * time.Millisecond})
			brokers.Add(1)
			go func() {
				defer brokers.Done()
				for i := 0; i < 20; i++ {
					if err := owe(store, sess, (b+i)%2 == 0); err != nil {
						t.Errorf("broker %d, change %d: %v", b, i, err)
						return
					}
				}
			}()
		}
		brokers.Wait()
		if !t.Failed() {
			at(t, sess.ID, 61)
		}
	})
}

// Somebody who can write the table does not have a change confirmed that the session did not keep.
func TestPostgresWrite_AChangeThatDidNotLastIsNotConfirmed(t *testing.T) {
	ctx := context.Background()
	db, _ := isolatedDB(t)
	ledger := &fakeLedger{}
	store := brokerOn(db, ledger)
	put := func(t *testing.T, id string, r rowState, owed bool) {
		t.Helper()
		restore(t, db, id, r)
		if _, err := db.Exec(`UPDATE sessions SET after_use_owed = $2 WHERE id = $1`, id, owed); err != nil {
			t.Fatal(err)
		}
	}
	end := func(t *testing.T, sess *domain.Session) {
		t.Helper()
		now := time.Now()
		ended := *sess
		ended.Status, ended.TerminatedAt = domain.StatusTerminated, &now
		if err := store.Save(ctx, &ended); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("the same change made again on an old row", func(t *testing.T) {
		sess := attestedSession(t, store, domain.StatusActive)
		first := snapshot(t, db, sess.ID)
		if err := owe(store, sess, true); err != nil {
			t.Fatal(err)
		}
		end(t, sess)
		put(t, sess.ID, first, false)
		// Revision 2 again, byte for byte the one that was attested; the session has ended since.
		if err := owe(store, sess, true); !errors.Is(err, domain.ErrMetadataIntegrity) {
			t.Fatalf("a change of a row brought back: %v", err)
		}
	})
	t.Run("a change wiped before it was attested, and others made instead", func(t *testing.T) {
		sess := attestedSession(t, store, domain.StatusActive)
		first := snapshot(t, db, sess.ID)
		for name, changes := range map[string]int{"one": 1, "two": 2} {
			put(t, sess.ID, first, false)
			ledger.heads[sess.ID] = ledger.past[sess.ID][0]
			ledger.past[sess.ID] = ledger.past[sess.ID][:1]
			l := &interruptedLedger{fakeLedger: ledger}
			l.beforeAttest = func() {
				put(t, sess.ID, first, false)
				end(t, sess)
				if changes == 2 {
					end(t, sess)
				}
			}
			if err := owe(brokerOn(db, l), sess, true); !errors.Is(err, domain.ErrMetadataIntegrity) {
				t.Fatalf("%s: %v", name, err)
			}
		}
	})
}

// busyLedger is the ledger of a session that somebody changes before each look at its head.
type busyLedger struct {
	*fakeLedger
	change func()
}

func (l *busyLedger) MetadataHead(ctx context.Context, id string) (domain.MetadataHead, bool, error) {
	l.change()
	return l.fakeLedger.MetadataHead(ctx, id)
}

// A session found further at each look was changed, not altered: it is read until it holds, and one that
// never does is unavailable. Neither is an integrity failure.
func TestPostgresRead_ASessionThatKeepsChangingIsNotAltered(t *testing.T) {
	ctx := context.Background()
	db, _ := isolatedDB(t)
	ledger := &fakeLedger{}
	other := brokerOn(db, ledger)
	busy := func(t *testing.T, sess *domain.Session, changes int) (*infrastructure.PostgresStore, *int) {
		done := 0
		return brokerOn(db, &busyLedger{fakeLedger: ledger, change: func() {
			if done == changes {
				return
			}
			done++
			if err := owe(other, sess, done%2 == 0); err != nil {
				t.Fatal(err)
			}
		}}), &done
	}
	t.Run("a read", func(t *testing.T) {
		sess := attestedSession(t, other, domain.StatusActive)
		store, _ := busy(t, sess, 20)
		if got, err := store.Get(ctx, sess.ID); err != nil || got.MetadataRevision != 21 {
			t.Fatalf("%+v %v, want revision 21", got, err)
		}
	})
	t.Run("a change attested too late", func(t *testing.T) {
		sess := attestedSession(t, other, domain.StatusActive)
		store, _ := busy(t, sess, 20)
		l := &interruptedLedger{fakeLedger: ledger}
		l.beforeAttest = func() {
			if _, err := other.Get(ctx, sess.ID); err != nil {
				t.Fatal(err)
			}
			if err := owe(other, sess, false); err != nil {
				t.Fatal(err)
			}
		}
		if err := owe(store.WithAttestor(l), sess, true); err != nil {
			t.Fatal(err)
		}
	})
	t.Run("old rows brought back in turn", func(t *testing.T) {
		sess := attestedSession(t, other, domain.StatusActive)
		rows := []rowState{snapshot(t, db, sess.ID)}
		for _, owed := range []bool{true, false} {
			if err := owe(other, sess, owed); err != nil {
				t.Fatal(err)
			}
			rows = append(rows, snapshot(t, db, sess.ID))
		}
		n := 0
		back := func() {
			restore(t, db, sess.ID, rows[n%2])
			if _, err := db.Exec(`UPDATE sessions SET after_use_owed = $2 WHERE id = $1`, sess.ID, n%2 == 1); err != nil {
				t.Fatal(err)
			}
			n++
		}
		back()
		if _, err := brokerOn(db, &busyLedger{fakeLedger: ledger, change: back}).Get(ctx, sess.ID); !errors.Is(err, domain.ErrMetadataIntegrity) || n > 4 {
			t.Fatalf("after %d rows: %v", n, err)
		}
	})
	t.Run("for ever", func(t *testing.T) {
		sess := attestedSession(t, other, domain.StatusActive)
		store, done := busy(t, sess, -1)
		if _, err := store.Get(ctx, sess.ID); !errors.Is(err, domain.ErrUnavailable) || errors.Is(err, domain.ErrMetadataIntegrity) {
			t.Fatalf("after %d changes: %v", *done, err)
		}
	})
}
