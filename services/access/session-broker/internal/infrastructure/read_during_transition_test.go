package infrastructure_test

// A read made while another Broker changes the session is a read of before or of after, never a row that
// was altered (ADR-0116 §6, ADR-0205, ADR-0206). Skipped without TEST_DATABASE_URL.

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/infrastructure"
)

// interruptedLedger is the ledger of one Broker, during whose calls somebody else acts, once each.
type interruptedLedger struct {
	*fakeLedger
	beforeHead, afterHead, beforeAttest func()
	heads                               int
}

func once(f *func()) {
	if act := *f; act != nil {
		*f = nil
		act()
	}
}

func (l *interruptedLedger) MetadataHead(ctx context.Context, id string) (domain.MetadataHead, bool, error) {
	l.heads++
	once(&l.beforeHead)
	head, found, err := l.fakeLedger.MetadataHead(ctx, id)
	once(&l.afterHead)
	return head, found, err
}

func (l *interruptedLedger) AttestMetadata(ctx context.Context, id string, revision uint64, digest [32]byte, keyID string) error {
	once(&l.beforeAttest)
	return l.fakeLedger.AttestMetadata(ctx, id, revision, digest, keyID)
}

func TestPostgresRead_DuringATransitionIsNotAnAlteration(t *testing.T) {
	ctx := context.Background()
	db, _ := isolatedDB(t)
	ledger := &fakeLedger{}
	other := infrastructure.NewPostgresStore(db, testMetadataKey).WithAttestor(ledger).WithHeads(ledger)
	silent := infrastructure.NewPostgresStore(db, testMetadataKey) // commits, and has not attested yet
	reader := func() (*infrastructure.PostgresStore, *interruptedLedger) {
		l := &interruptedLedger{fakeLedger: ledger}
		return infrastructure.NewPostgresStore(db, testMetadataKey).WithAttestor(l).WithHeads(l), l
	}
	change := func(t *testing.T, store *infrastructure.PostgresStore, sess *domain.Session) *domain.Session {
		t.Helper()
		next := *sess
		next.AfterUseOwed = !sess.AfterUseOwed
		if ok, err := store.SaveIfStatus(ctx, &next, domain.StatusActive); !ok || err != nil {
			t.Fatalf("change: %v %v", ok, err)
		}
		return &next
	}

	t.Run("the session changes between its row and its head", func(t *testing.T) {
		sess := attestedSession(t, other, domain.StatusActive)
		store, l := reader()
		l.beforeHead = func() { change(t, other, sess) }
		if got, err := store.Get(ctx, sess.ID); err != nil || got.MetadataRevision != 2 {
			t.Fatalf("%+v %v", got, err)
		}
	})
	t.Run("it changes again while the read attests what it found", func(t *testing.T) {
		sess := attestedSession(t, other, domain.StatusActive)
		second := change(t, silent, sess)
		store, l := reader()
		l.beforeAttest = func() {
			if _, err := other.Get(ctx, sess.ID); err != nil { // attests the second revision
				t.Fatal(err)
			}
			change(t, other, second)
		}
		if got, err := store.Get(ctx, sess.ID); err != nil || got.MetadataRevision != 3 {
			t.Fatalf("%+v %v", got, err)
		}
	})
	t.Run("two changes are written by a Broker from before ADR-0234, and their attestations are on their way", func(t *testing.T) {
		sess := attestedSession(t, other, domain.StatusActive)
		second := change(t, silent, sess)
		change(t, silent, second)
		dropEntries(t, db, sess.ID)
		late := make(chan error, 1)
		store, l := reader()
		l.beforeHead = func() {
			go func() {
				time.Sleep(30 * time.Millisecond)
				late <- ledger.AttestMetadata(ctx, sess.ID, 2, domain.MetadataDigest(second), testMetadataKey.ID)
			}()
		}
		got, err := store.Get(ctx, sess.ID)
		if attested := <-late; attested != nil {
			t.Fatal(attested)
		}
		if err != nil || got.MetadataRevision != 3 {
			t.Fatalf("%+v %v", got, err)
		}
	})
	for name, c := range map[string]struct {
		ask     func(*testing.T, *infrastructure.PostgresStore, bool) asked
		decide  func(asked) (bool, error)
		read    func(*infrastructure.PostgresStore, asked) (string, error)
		current func(*infrastructure.PostgresStore, asked) (string, error)
	}{
		"a takeover": {askTakeover,
			func(r asked) (bool, error) {
				return other.DecideTakeoverRequest(ctx, r.session, r.id, r.requester, domain.TakeoverDecisionApprove, time.Now())
			},
			func(s *infrastructure.PostgresStore, r asked) (string, error) {
				got, err := s.GetTakeoverRequest(ctx, r.session, r.id)
				if err != nil {
					return "", err
				}
				return got.Status, nil
			},
			func(s *infrastructure.PostgresStore, r asked) (string, error) {
				got, err := s.CurrentTakeoverRequest(ctx, r.session)
				if err != nil {
					return "", err
				}
				return got.Status, nil
			}},
		"an observation": {askShadow,
			func(r asked) (bool, error) {
				return other.DecideShadowRequest(ctx, r.session, r.id, r.requester, domain.ShadowDecisionApprove, time.Now())
			},
			func(s *infrastructure.PostgresStore, r asked) (string, error) {
				got, _, err := s.GetShadowRequest(ctx, r.session, r.id)
				if err != nil {
					return "", err
				}
				return got.Status, nil
			},
			func(s *infrastructure.PostgresStore, r asked) (string, error) {
				got, _, err := s.CurrentShadowRequest(ctx, r.session)
				if err != nil {
					return "", err
				}
				return got.Status, nil
			}},
	} {
		for how, read := range map[string]func(*infrastructure.PostgresStore, asked) (string, error){"by identifier": c.read, "the current one": c.current} {
			t.Run(name+" is answered while it is read, "+how, func(t *testing.T) {
				r := c.ask(t, other, false)
				store, l := reader()
				l.afterHead = func() {
					if ok, err := c.decide(r); !ok || err != nil {
						t.Fatalf("decide: %v %v", ok, err)
					}
				}
				// Before the answer or after it: both are true.
				if status, err := read(store, r); err != nil || status != "pending_consent" && status != "approved" {
					t.Fatalf("%q %v", status, err)
				}
				if status, err := read(store, r); err != nil || status != "approved" {
					t.Fatalf("afterwards: %q %v", status, err)
				}
			})
		}
	}
	t.Run("a takeover another one replaced is not found, not altered", func(t *testing.T) {
		first := askTakeover(t, other, false)
		if _, ended, err := other.EndTakeover(ctx, first.session, first.id, domain.TakeoverEnd{ActorID: first.requester, Status: domain.TakeoverRevoked, ReasonCode: "requester_restore", ProxyConfirmed: true, At: time.Now()}); err != nil || !ended {
			t.Fatalf("end: %v %v", ended, err)
		}
		old, err := other.GetTakeoverRequest(ctx, first.session, first.id)
		if err != nil {
			t.Fatal(err)
		}
		next := *old
		next.ID, next.Status, next.Revision = uniqueTakeoverID(), domain.TakeoverPendingConsent, 1
		next.EndedAt, next.DecidedAt, next.EndReasonCode = nil, nil, ""
		if err := other.CreateTakeoverRequest(ctx, &next); err != nil {
			t.Fatal(err)
		}
		if _, err := other.GetTakeoverRequest(ctx, first.session, first.id); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("the replaced takeover: %v, want ErrNotFound", err)
		}
	})
}

// What is altered stays refused, at once: reading again gives nobody a second chance.
func TestPostgresRead_AnAlterationIsRefusedOnASecondLook(t *testing.T) {
	ctx := context.Background()
	db, _ := isolatedDB(t)
	ledger := &fakeLedger{}
	writer := infrastructure.NewPostgresStore(db, testMetadataKey).WithAttestor(ledger).WithHeads(ledger)
	l := &interruptedLedger{fakeLedger: ledger}
	store := infrastructure.NewPostgresStore(db, testMetadataKey).WithAttestor(l).WithHeads(l)

	sess := attestedSession(t, writer, domain.StatusActive)
	first := snapshot(t, db, sess.ID)
	next := *sess
	next.AfterUseOwed = true
	if ok, err := writer.SaveIfStatus(ctx, &next, domain.StatusActive); !ok || err != nil {
		t.Fatal(ok, err)
	}
	second := snapshot(t, db, sess.ID)
	last := next
	now := time.Now()
	last.Status, last.TerminatedAt = domain.StatusTerminated, &now
	if ok, err := writer.SaveIfStatus(ctx, &last, domain.StatusActive); !ok || err != nil {
		t.Fatal(ok, err)
	}
	put := func(r rowState, owed bool) {
		restore(t, db, sess.ID, r)
		if _, err := db.Exec(`UPDATE sessions SET after_use_owed = $2 WHERE id = $1`, sess.ID, owed); err != nil {
			t.Fatal(err)
		}
	}

	put(first, false)
	if _, err := store.Get(ctx, sess.ID); !errors.Is(err, domain.ErrMetadataIntegrity) || l.heads != 1 {
		t.Fatalf("a rolled-back row: %v after %d head(s), want a refusal after one", err, l.heads)
	}

	// Somebody who can write the table puts one old row after the other, for as long as it is read.
	l.heads = 0
	old := true
	var swap func()
	swap = func() {
		if old = !old; old {
			put(first, false)
		} else {
			put(second, true)
		}
		l.beforeHead = swap
	}
	l.beforeHead = swap
	if _, err := store.Get(ctx, sess.ID); !errors.Is(err, domain.ErrMetadataIntegrity) || l.heads > 10 {
		t.Fatalf("old rows in turn: %v after %d heads", err, l.heads)
	}

	// An altered request beside a valid session.
	r := askTakeover(t, writer, false)
	if _, err := db.Exec(`UPDATE session_takeover_requests SET status = 'approved', decided_at = now() WHERE id = $1`, r.id); err != nil {
		t.Fatal(err)
	}
	if _, err := store.CurrentTakeoverRequest(ctx, r.session); !errors.Is(err, domain.ErrMetadataIntegrity) {
		t.Fatalf("an altered takeover: %v", err)
	}
}

// The same without a script: one Broker opens and ends takeovers and observations while others read.
func TestPostgresRead_WhileAnotherBrokerWorks(t *testing.T) {
	ctx := context.Background()
	db, _ := isolatedDB(t)
	ledger := &fakeLedger{}
	broker := func() *infrastructure.PostgresStore {
		return infrastructure.NewPostgresStore(db, testMetadataKey).WithAttestor(ledger).WithHeads(ledger)
	}
	writer := broker()
	for i := 0; i < 15; i++ {
		tak, shd := askTakeover(t, writer, false), askShadow(t, writer, false)
		stop, reads := make(chan struct{}), sync.WaitGroup{}
		for n := 0; n < 4; n++ {
			store := broker()
			reads.Add(1)
			go func() {
				defer reads.Done()
				for {
					select {
					case <-stop:
						return
					default:
					}
					if _, err := store.GetTakeoverRequest(ctx, tak.session, tak.id); err != nil {
						t.Errorf("takeover: %v", err)
						return
					}
					if _, _, err := store.GetShadowRequest(ctx, shd.session, shd.id); err != nil {
						t.Errorf("observation: %v", err)
						return
					}
				}
			}()
		}
		at := time.Now()
		if _, err := writer.DecideTakeoverRequest(ctx, tak.session, tak.id, tak.requester, domain.TakeoverDecisionApprove, at); err != nil {
			t.Errorf("decide: %v", err)
		}
		if _, err := writer.StartTakeover(ctx, tak.session, tak.id, uniqueShadowLeaseID(t), at.Add(time.Minute), at.Add(time.Millisecond)); err != nil {
			t.Errorf("start: %v", err)
		}
		if _, _, err := writer.EndTakeover(ctx, tak.session, tak.id, domain.TakeoverEnd{ActorID: tak.requester, Status: domain.TakeoverRevoked, ReasonCode: "requester_restore", ProxyConfirmed: true, At: at.Add(time.Second)}); err != nil {
			t.Errorf("end: %v", err)
		}
		if _, err := writer.DecideShadowRequest(ctx, shd.session, shd.id, shd.requester, domain.ShadowDecisionApprove, at); err != nil {
			t.Errorf("shadow decide: %v", err)
		}
		if _, err := writer.ReserveShadowBudget(ctx, shd.session, shd.id, 60, at.Add(time.Millisecond)); err != nil {
			t.Errorf("reserve: %v", err)
		}
		close(stop)
		reads.Wait()
		if t.Failed() {
			return
		}
	}
}
