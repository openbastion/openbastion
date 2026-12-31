package application

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math/rand/v2"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/domain"
	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/infrastructure"
)

// indexed is an Audit Service on a real PostgreSQL that holds five events a month, from January to May
// 2025, and the retention of which is one month. It is 30 May.
type indexed struct {
	t       *testing.T
	db      *sql.DB
	svc     *AuditService
	clock   *clock
	anchors *memoryAnchors
	arch    *memoryArchiver
}

func newIndexed(t *testing.T) *indexed {
	t.Helper()
	base := os.Getenv("TEST_DATABASE_URL")
	if base == "" {
		t.Skip("TEST_DATABASE_URL not set — skipping PostgreSQL-backed tests (see /NOTES_SANDBOX.md)")
	}
	admin, err := sql.Open("postgres", base)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Close() })
	name := fmt.Sprintf("t_index_%d", time.Now().UnixNano())
	if _, err := admin.Exec(`CREATE DATABASE ` + name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = admin.Exec(`DROP DATABASE ` + name + ` WITH (FORCE)`) })
	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	u.Path = "/" + name
	x := &indexed{t: t, clock: &clock{}, anchors: &memoryAnchors{}, arch: &memoryArchiver{files: map[string][]byte{}, events: map[string][]*domain.Event{}}}
	if x.db, err = infrastructure.OpenPostgres(context.Background(), u.String()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = x.db.Close() })
	x.svc = x.start()
	for month := time.January; month <= time.May; month++ {
		for i := range 5 {
			x.clock.t = day(2025, month, 2+i)
			x.emit(x.svc, fmt.Sprintf("%02d-%d", month, i))
		}
	}
	x.clock.t = day(2025, time.May, 30)
	// Room between two events, for whoever adds one.
	x.exec(`UPDATE audit_events SET seq = seq * 10 + 100000`)
	x.exec(`SELECT setval(pg_get_serial_sequence('audit_events', 'seq'), 200000)`)
	x.check()
	return x
}

func (x *indexed) start() *AuditService {
	svc := NewAuditService(infrastructure.NewPostgresStore(x.db)).WithChainKeys(mustKeys(x.t, keyA, "")).WithAnchors(x.anchors).WithArchive(x.arch, 1)
	svc.now = x.clock.now
	return svc
}

func (x *indexed) emit(svc *AuditService, resource string) {
	x.t.Helper()
	if _, err := svc.EmitEventAs(context.Background(), "session-broker", "alice", "session.started", "session", resource, true); err != nil {
		x.t.Fatal(err)
	}
}

func (x *indexed) check() {
	x.t.Helper()
	if _, err := x.svc.CheckWholeChain(context.Background()); err != nil {
		x.t.Fatal(err)
	}
}

func (x *indexed) exec(statement string, args ...any) {
	x.t.Helper()
	if _, err := x.db.Exec(statement, args...); err != nil {
		x.t.Fatal(err)
	}
}

func (x *indexed) archive(svc *AuditService, want int) {
	x.t.Helper()
	if names, err := svc.ArchiveDue(context.Background()); err != nil || len(names) != want {
		x.t.Fatalf("archived %v, %v: want %d", names, err, want)
	}
}

func (x *indexed) id(resource string) (id string) {
	x.t.Helper()
	if err := x.db.QueryRow(`SELECT id FROM audit_events WHERE resource_id = $1`, resource).Scan(&id); err != nil {
		x.t.Fatal(err)
	}
	return id
}

// read asks for the sessions started in a month, by the journal and by the user's own activity.
func (x *indexed) read(svc *AuditService, month time.Month) (string, error) {
	x.t.Helper()
	from := monthOf(day(2025, month, 1))
	to := from.AddDate(0, 0, 28)
	page, err := svc.Journal(context.Background(), JournalQuery{ReaderID: "auditor", Action: "session.started", From: from, To: to, Page: 1, PageSize: 100})
	mine, myErr := svc.MyActivity(context.Background(), "alice", "", from, to)
	if (err == nil) != (myErr == nil) {
		x.t.Fatalf("the journal says %v, the activity %v", err, myErr)
	}
	if err != nil {
		if page != nil || mine != nil {
			x.t.Fatal("a refused read gave something")
		}
		return "", err
	}
	var served, own []string
	for _, e := range page.Events {
		served = append(served, e.ResourceID)
	}
	for _, e := range mine.Events {
		own = append(own, e.ResourceID)
	}
	if !slices.Equal(served, own) || page.Total != len(served) {
		x.t.Fatalf("the journal serves %v of %d, the activity %v", served, page.Total, own)
	}
	return strings.Join(served, " "), nil
}

func (x *indexed) serves(svc *AuditService, month time.Month) {
	x.t.Helper()
	got, err := x.read(svc, month)
	if want := strings.ReplaceAll("M-4 M-3 M-2 M-1 M-0", "M", fmt.Sprintf("%02d", month)); err != nil || got != want {
		x.t.Fatalf("%s: %q, %v: want %q", month, got, err, want)
	}
}

const forged = `INSERT INTO audit_events (seq, id, ts, actor_id, action, resource_type, resource_id, details, success, prev_hash, hash, hash_version, emitter, chain_key_id)
	SELECT seq %s, 'evt_forged', ts, actor_id, action, resource_type, 'forged', details, success, prev_hash, hash, hash_version, emitter, chain_key_id
	FROM audit_events WHERE resource_id = '%s'`

// ADR-0249 §5: whatever is changed in what a period reads, that read is refused at once. Elsewhere, it is
// served, right, until the next full check.
func TestPostgresIndex_WhatIsServedIsVerified(t *testing.T) {
	for name, attack := range map[string]string{
		"an event changed":                      `UPDATE audit_events SET actor_id = 'mallory' WHERE resource_id = '03-2'`,
		"the first changed":                     `UPDATE audit_events SET actor_id = 'mallory' WHERE resource_id = '03-0'`,
		"the last changed":                      `UPDATE audit_events SET actor_id = 'mallory' WHERE resource_id = '03-4'`,
		"its time changed, out of the period":   `UPDATE audit_events SET ts = ts - interval '40 days' WHERE resource_id = '03-2'`,
		"the first's time changed":              `UPDATE audit_events SET ts = ts - interval '40 days' WHERE resource_id = '03-0'`,
		"an event deleted":                      `DELETE FROM audit_events WHERE resource_id = '03-2'`,
		"the first deleted":                     `DELETE FROM audit_events WHERE resource_id = '03-0'`,
		"the last deleted":                      `DELETE FROM audit_events WHERE resource_id = '03-4'`,
		"all deleted":                           `DELETE FROM audit_events WHERE resource_id LIKE '03-%'`,
		"an event added":                        fmt.Sprintf(forged, "+ 5", "03-2"),
		"an event added before the first":       fmt.Sprintf(forged, "- 5", "03-0"),
		"an event added after the last":         fmt.Sprintf(forged, "+ 5", "03-4"),
		"two events exchanged":                  `UPDATE audit_events SET seq = seq + CASE resource_id WHEN '03-1' THEN 15 ELSE -5 END WHERE resource_id IN ('03-1', '03-2')`,
		"the first moved before":                `UPDATE audit_events SET seq = seq - 15 WHERE resource_id = '03-0'`,
		"the last moved to the end":             `UPDATE audit_events SET seq = seq + 1000 WHERE resource_id = '03-4'`,
		"an event that cannot be read":          `UPDATE audit_events SET details = '[]' WHERE resource_id = '03-2'`,
		"an event said to be of an old version": `UPDATE audit_events SET hash_version = 1 WHERE resource_id = '03-2'`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			x := newIndexed(t)
			x.serves(x.svc, time.March)
			x.exec(attack)
			if got, err := x.read(x.svc, time.March); err == nil {
				t.Fatalf("served %q", got)
			}
			x.serves(x.svc, time.January)
			if _, err := x.svc.CheckWholeChain(context.Background()); err == nil {
				t.Fatal("a full check verified the chain")
			}
			if got, err := x.read(x.svc, time.January); err == nil {
				t.Fatalf("served %q after a full check that failed", got)
			}
		})
	}
}

// Whoever has the key signs a chain that verifies: it is not the one that was verified.
func TestPostgresIndex_AChainSignedAgainIsNotTheOneVerified(t *testing.T) {
	for name, from := range map[string]string{"within the block": "03-2", "from its first event": "03-0", "from the block before": "02-4"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			x := newIndexed(t)
			all, err := x.svc.store.All(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			at := slices.IndexFunc(all, func(e *domain.Event) bool { return e.ResourceID == from })
			prev := all[at].PrevHash
			for i, e := range all[at:] {
				if e.PrevHash = prev; i == 0 {
					e.ActorID = "mallory"
				}
				e.Hash = computeHashV3(x.svc.keys.keys[e.KeyID], e)
				prev = e.Hash
				x.exec(`UPDATE audit_events SET actor_id = $2, prev_hash = $3, hash = $4 WHERE id = $1`, e.ID, e.ActorID, e.PrevHash, e.Hash)
			}
			if err := x.start().VerifyChain(context.Background()); err != nil {
				t.Fatalf("the chain signed again does not verify, this test proves nothing: %v", err)
			}
			// The mark would tell: what is tried here is the block alone.
			blocks := x.svc.watch.index.blocks()
			if err := x.svc.readBlocks(context.Background(), x.svc.store, blocks, 0, 2, 3, func(*domain.Event) {}); err == nil {
				t.Fatal("the block signed again was read")
			}
			if got, err := x.read(x.svc, time.March); err == nil {
				t.Fatalf("served %q", got)
			}
		})
	}
}

// What came since the last read is verified, wherever the period is.
func TestPostgresIndex_TheEndOfTheChainIsVerifiedFirst(t *testing.T) {
	x := newIndexed(t)
	x.serves(x.svc, time.January)
	x.emit(x.svc, "new-1")
	x.emit(x.svc, "new-2")
	x.exec(`UPDATE audit_events SET actor_id = 'mallory' WHERE resource_id = 'new-1'`)
	if got, err := x.read(x.svc, time.January); err == nil {
		t.Fatalf("served %q", got)
	}
}

// What is written while a process that has just started reads the chain is served too.
func TestPostgresIndex_WhatComesDuringTheFirstCheckIsServed(t *testing.T) {
	ctx := context.Background()
	x := newIndexed(t)
	if _, err := x.svc.Anchor(ctx); err != nil {
		t.Fatal(err)
	}
	svc := x.start()
	svc.store = &pausedStore{PostgresStore: infrastructure.NewPostgresStore(x.db), after: func() {
		x.emit(svc, "during")
		// A line moves the mark, from the anchor.
		if _, err := svc.EmitRecordingCheckpoint(ctx, "command-recorder", RecordingCheckpoint{Version: 1, RecordingKind: "command",
			OperationID: "op-1", SessionID: "s-1", LastSequence: 1, HeadMAC: make([]byte, 32)}); err != nil {
			t.Error(err)
		}
	}}
	x.clock.t = x.clock.t.Add(time.Hour)
	if _, err := svc.CheckWholeChain(ctx); err != nil {
		t.Fatal(err)
	}
	x.clock.t = x.clock.t.Add(time.Hour)
	page, err := svc.Journal(ctx, JournalQuery{ReaderID: "auditor", Action: "session.started", Page: 1, PageSize: 1})
	if err != nil || len(page.Events) != 1 || page.Events[0].ResourceID != "during" {
		t.Fatalf("%+v, %v", page, err)
	}
}

// ADR-0249 §8: an event that was deleted never reads as one that never was.
func TestPostgresIndex_AnEventIsFoundVerifiedOrRefused(t *testing.T) {
	ctx := context.Background()
	t.Run("whatever its age", func(t *testing.T) {
		t.Parallel()
		x := newIndexed(t)
		ids := map[string]string{}
		for month := 1; month <= 5; month++ {
			for i := range 5 {
				r := fmt.Sprintf("%02d-%d", month, i)
				ids[r] = x.id(r)
			}
		}
		for range 2 {
			for resource, id := range ids {
				got, err := x.svc.JournalEventByID(ctx, "auditor", id)
				if err != nil || got.Event.ID != id || got.Event.ResourceID != resource {
					t.Fatalf("%s: %+v, %v", resource, got, err)
				}
			}
			if _, err := x.svc.JournalEventByID(ctx, "auditor", "evt_unknown"); !errors.Is(err, ErrJournalEventNotFound) {
				t.Fatalf("an event that never was: %v", err)
			}
			if _, err := x.svc.ArchiveDue(ctx); err != nil {
				t.Fatal(err)
			}
		}
	})
	for name, attack := range map[string]string{
		"deleted":             `DELETE FROM audit_events WHERE id = $1`,
		"deleted with others": `DELETE FROM audit_events WHERE seq >= (SELECT seq FROM audit_events WHERE id = $1)`,
		"changed":             `UPDATE audit_events SET actor_id = 'mallory' WHERE id = $1`,
		"another time":        `UPDATE audit_events SET ts = ts + interval '30 days' WHERE id = $1`,
		"a time of no block":  `UPDATE audit_events SET ts = ts - interval '10 years' WHERE id = $1`,
		"another block":       `UPDATE audit_events SET seq = seq + 1000 WHERE id = $1`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			x := newIndexed(t)
			id := x.id("03-2")
			x.exec(attack, id)
			if got, err := x.svc.JournalEventByID(ctx, "auditor", id); err == nil || errors.Is(err, ErrJournalEventNotFound) {
				t.Fatalf("%+v, %v", got, err)
			}
		})
	}
	t.Run("deleted with the end of the chain while it is looked for", func(t *testing.T) {
		t.Parallel()
		x := newIndexed(t)
		id := x.id("05-1")
		x.exec(`UPDATE audit_events SET id = 'evt_hidden' WHERE id = $1`, id)
		x.svc.store = &pausedStore{PostgresStore: infrastructure.NewPostgresStore(x.db), after: func() {
			x.exec(`DELETE FROM audit_events WHERE seq >= (SELECT seq FROM audit_events WHERE id = 'evt_hidden')`)
		}}
		if got, err := x.svc.JournalEventByID(ctx, "auditor", id); err == nil || errors.Is(err, ErrJournalEventNotFound) {
			t.Fatalf("%+v, %v", got, err)
		}
	})
	t.Run("deleted while a full check that had read it runs", func(t *testing.T) {
		t.Parallel()
		x := newIndexed(t)
		id := x.id("03-2")
		read, goOn := make(chan struct{}), make(chan struct{})
		store := &pausedStore{PostgresStore: infrastructure.NewPostgresStore(x.db), after: func() { close(read); <-goOn }}
		x.svc.store = store
		checked := make(chan error, 1)
		go func() { _, err := x.svc.CheckWholeChain(ctx); checked <- err }()
		<-read
		x.exec(`DELETE FROM audit_events WHERE id = $1`, id)
		answer := make(chan error, 1)
		go func() { _, err := x.svc.JournalEventByID(ctx, "auditor", id); answer <- err }()
		time.Sleep(50 * time.Millisecond) // the event is looked for, and the check still runs
		close(goOn)
		if err := <-checked; err != nil {
			t.Fatalf("the check had read the chain as it was: %v", err)
		}
		if err := <-answer; err == nil || errors.Is(err, ErrJournalEventNotFound) {
			t.Fatalf("a deleted event: %v", err)
		}
	})
}

// pausedStore calls after once, when the first read of a whole snapshot ends.
type pausedStore struct {
	*infrastructure.PostgresStore
	after func()
}

func (p *pausedStore) Snapshot(ctx context.Context, read func(domain.ChainReader) error) error {
	return p.PostgresStore.Snapshot(ctx, func(chain domain.ChainReader) error { return read(pausedReader{chain, p}) })
}

type pausedReader struct {
	domain.ChainReader
	store *pausedStore
}

func (r pausedReader) EventsFrom(ctx context.Context, id string, visit func(*domain.Event) error) error {
	err := r.ChainReader.EventsFrom(ctx, id, visit)
	if after := r.store.after; after != nil {
		r.store.after = nil
		after()
	}
	return err
}

// HashOf is the first call of a served read: what comes after it is not in its snapshot.
func (r pausedReader) HashOf(ctx context.Context, id string) ([]byte, error) {
	hash, err := r.ChainReader.HashOf(ctx, id)
	if after := r.store.after; after != nil {
		r.store.after = nil
		after()
	}
	return hash, err
}

// A month leaves the database: neither missing, nor counted twice, nor refused.
func TestPostgresIndex_AMonthThatLeavesIsServedAllTheSame(t *testing.T) {
	everyMonth := func(x *indexed, svc *AuditService) {
		x.t.Helper()
		for month := time.January; month <= time.May; month++ {
			x.serves(svc, month)
		}
	}
	t.Run("before the read", func(t *testing.T) {
		t.Parallel()
		x := newIndexed(t)
		x.archive(x.svc, 3)
		everyMonth(x, x.svc)
		x.check()
		if first := x.svc.watch.index.blocks()[0]; !first.month.Equal(monthOf(day(2025, time.April, 1))) {
			t.Errorf("the index still starts in %s", first.month)
		}
		everyMonth(x, x.svc)
		everyMonth(x, x.start())
	})
	t.Run("during the read", func(t *testing.T) {
		t.Parallel()
		x := newIndexed(t)
		other := x.start()
		for _, month := range []time.Month{time.January, time.March, time.April} {
			archived := false
			x.svc.store = &pausedStore{PostgresStore: infrastructure.NewPostgresStore(x.db), after: func() {
				archived = true
				x.archive(other, map[time.Month]int{time.January: 3}[month])
			}}
			x.serves(x.svc, month)
			if !archived {
				t.Fatal("nothing happened during the read")
			}
		}
	})
	t.Run("archived, and not deleted yet", func(t *testing.T) {
		t.Parallel()
		x := newIndexed(t)
		x.exec(`CREATE FUNCTION no() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE 'the database went away'; END $$`)
		x.exec(`CREATE TRIGGER no BEFORE DELETE ON audit_events FOR EACH STATEMENT EXECUTE FUNCTION no()`)
		if _, err := x.svc.ArchiveDue(context.Background()); err == nil || len(x.anchors.checkpoints) != 1 {
			t.Fatalf("%d checkpoints, %v", len(x.anchors.checkpoints), err)
		}
		everyMonth(x, x.svc)
		everyMonth(x, x.start())
	})
	t.Run("by the other Audit Service of an update, which also writes", func(t *testing.T) {
		t.Parallel()
		x := newIndexed(t)
		other := x.start()
		for range 3 {
			x.emit(other, "other")
			x.emit(x.svc, "mine")
			x.serves(x.svc, time.February)
			x.serves(other, time.February)
			if _, err := other.ArchiveDue(context.Background()); err != nil {
				t.Fatal(err)
			}
		}
		everyMonth(x, x.svc)
		everyMonth(x, other)
	})
}

// The database cannot hide that a month was archived, nor the archives what they hold.
func TestPostgresIndex_AnArchivedMonthCannotBeHidden(t *testing.T) {
	lastOf := func(x *indexed, archive int) *domain.Event {
		c := x.anchors.checkpoints[archive]
		events, _, err := x.arch.Read(context.Background(), c.Archive)
		if err != nil {
			x.t.Fatal(err)
		}
		return events[len(events)-1]
	}
	putBack := func(x *indexed, e *domain.Event) {
		x.exec(`INSERT INTO audit_events (seq, id, ts, actor_id, action, resource_type, resource_id, details, success, prev_hash, hash, hash_version, emitter, chain_key_id)
			VALUES (1, $1, $2, $3, $4, $5, $6, '{}', $7, $8, $9, $10, $11, $12)`,
			e.ID, e.Timestamp, e.ActorID, e.Action, e.ResourceType, e.ResourceID, e.Success, e.PrevHash, e.Hash, e.HashVersion, e.Emitter, e.KeyID)
	}
	t.Run("its last event put back, the index knows the month", func(t *testing.T) {
		t.Parallel()
		x := newIndexed(t)
		x.archive(x.svc, 3)
		putBack(x, lastOf(x, 1))
		if got, err := x.read(x.svc, time.February); err == nil {
			t.Fatalf("served %q", got)
		}
	})
	t.Run("its last event put back, the index does not", func(t *testing.T) {
		t.Parallel()
		x := newIndexed(t)
		x.archive(x.svc, 3)
		svc := x.start()
		x.serves(svc, time.April)
		putBack(x, lastOf(x, 1))
		x.serves(svc, time.February)
	})
	t.Run("the checkpoints cut", func(t *testing.T) {
		for name, cut := range map[string]func([]domain.Checkpoint) []domain.Checkpoint{
			"all":       func([]domain.Checkpoint) []domain.Checkpoint { return nil },
			"the last":  func(c []domain.Checkpoint) []domain.Checkpoint { return c[:2] },
			"the first": func(c []domain.Checkpoint) []domain.Checkpoint { return c[1:] },
		} {
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				x := newIndexed(t)
				x.archive(x.svc, 3)
				old := x.svc
				svc := x.start()
				x.serves(svc, time.April)
				x.serves(old, time.April)
				x.anchors.checkpoints = cut(x.anchors.checkpoints)
				for _, s := range []*AuditService{svc, old} {
					if got, err := x.read(s, time.March); err == nil {
						t.Errorf("served %q", got)
					}
				}
			})
		}
	})
	t.Run("the archive changed", func(t *testing.T) {
		t.Parallel()
		x := newIndexed(t)
		x.archive(x.svc, 3)
		x.serves(x.svc, time.February)
		x.arch.files["audit-2025-02.jsonl"] = append(x.arch.files["audit-2025-02.jsonl"], '\n')
		if got, err := x.read(x.svc, time.February); err == nil {
			t.Fatalf("served %q", got)
		}
		x.serves(x.svc, time.March)
	})
	t.Run("an archived event is not found in a changed archive", func(t *testing.T) {
		t.Parallel()
		x := newIndexed(t)
		id := x.id("02-2")
		x.archive(x.svc, 3)
		x.arch.files["audit-2025-02.jsonl"] = append(x.arch.files["audit-2025-02.jsonl"], '\n')
		if got, err := x.svc.JournalEventByID(context.Background(), "auditor", id); err == nil || errors.Is(err, ErrJournalEventNotFound) {
			t.Fatalf("%+v, %v", got, err)
		}
	})
}

// The same answers as the whole history gives, on chains of more than one block, whose clock goes back
// and whose months leave.
func TestIndex_ReadsWhatTheWholeHistoryHolds(t *testing.T) {
	ctx := context.Background()
	for seed := range uint64(6) {
		t.Run(fmt.Sprint(seed), func(t *testing.T) {
			t.Parallel()
			r := rand.New(rand.NewPCG(seed, 249))
			c := &clock{t: day(2025, time.January, 1)}
			store := infrastructure.NewInMemoryStore()
			svc := NewAuditService(store).WithChainKeys(mustKeys(t, keyA, "")).WithAnchors(&memoryAnchors{}).
				WithArchive(&memoryArchiver{files: map[string][]byte{}, events: map[string][]*domain.Event{}}, 1)
			svc.now = c.now
			start := c.t
			for month := range 4 {
				first := monthOf(start).AddDate(0, month, 0)
				for i, n := 0, 1+r.IntN(2500); i < n; i++ {
					// Never out of its month, whose archive would be refused; often back.
					at := i
					if seed%2 == 1 { // and sometimes by more than a block
						at = i % 1700
					}
					c.t = first.Add(time.Duration(float64(27*24*time.Hour) * (float64(at) + 50*r.Float64()) / float64(n+50)))
					emitN(t, svc, 1)
				}
				if month > 0 && r.IntN(2) == 0 {
					if _, err := svc.CheckWholeChain(ctx); err != nil {
						t.Fatal(err)
					}
				}
			}
			end := monthOf(start).AddDate(0, 4, 0)
			for round := range 20 {
				if c.t = end; round == 10 {
					if names, err := svc.ArchiveDue(ctx); err != nil || len(names) == 0 {
						t.Fatalf("archived %v, %v", names, err)
					}
				}
				from := start.Add(time.Duration(r.Int64N(int64(end.Sub(start)))))
				to := from.Add(time.Duration(1 + r.Int64N(int64(20*24*time.Hour))))
				all, _, _, err := svc.verifiedHistory(ctx)
				if err != nil {
					t.Fatal(err)
				}
				var want, got []string
				for _, e := range all {
					if !e.Timestamp.Before(from) && e.Timestamp.Before(to) {
						want = append(want, e.ID)
					}
				}
				read := 0
				if err := svc.readPeriod(ctx, from, to, func(e *domain.Event) {
					read++
					if !e.Timestamp.Before(from) && e.Timestamp.Before(to) {
						got = append(got, e.ID)
					}
				}); err != nil {
					t.Fatal(err)
				}
				if !slices.Equal(got, want) {
					t.Fatalf("%s to %s: %d events, want %d", from, to, len(got), len(want))
				}
				if round < 10 && read > len(want)+4*blockEvents {
					t.Errorf("%d events read to serve %d", read, len(want))
				}
			}
		})
	}
}

// Nothing is read of the database but the blocks of the period, and never more than asked.
func TestPostgresIndex_AReadStopsWithItsBlocks(t *testing.T) {
	x := newIndexed(t)
	n := 0
	if err := x.svc.store.EventsFromAtMost(context.Background(), x.id("02-0"), 3, func(*domain.Event) error { n++; return nil }); err != nil || n != 3 {
		t.Fatalf("%d events, %v", n, err)
	}
	n = 0
	if err := x.svc.readPeriod(context.Background(), day(2025, time.March, 1), day(2025, time.March, 20), func(*domain.Event) { n++ }); err != nil || n != 5 {
		t.Fatalf("%d events, %v", n, err)
	}
}

func TestNewest_KeepsTheEnd(t *testing.T) {
	for _, total := range []int{0, 1, 4, 5, 9, 10, 11, 57} {
		n := newest[int]{keep: 5}
		for i := range total {
			n.add(i)
		}
		if len(n.items) > 10 || n.total != total {
			t.Fatalf("%d kept of %d, total %d", len(n.items), total, n.total)
		}
		var want []int
		for i := total - 1 - 2; i >= 0 && len(want) < 3; i-- {
			want = append(want, i)
		}
		if got := n.from(2, 3); !slices.Equal(got, want) {
			t.Errorf("%d: %v, want %v", total, got, want)
		}
	}
}

// A clock that went back puts events of one day in two blocks, with others between them.
func TestIndex_BlocksOfAPeriodNeedNotFollowEachOther(t *testing.T) {
	c := &clock{}
	svc := NewAuditService(infrastructure.NewInMemoryStore())
	svc.now = c.now
	for _, d := range []int{3, 10, 3, 10} {
		c.t = day(2025, time.March, d)
		emitN(t, svc, blockEvents)
	}
	c.t = day(2025, time.March, 20)
	n := 0
	if err := svc.readPeriod(context.Background(), day(2025, time.March, 2), day(2025, time.March, 4), func(*domain.Event) { n++ }); err != nil || n != 2*blockEvents {
		t.Fatalf("%d events, %v", n, err)
	}
}
