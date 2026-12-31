package application

// A month leaves the database only once its archive is copied off this host and signed
// (ADR-0230 §4, §5, §6, §8 and §11).

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/domain"
	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/infrastructure"
)

var errDead = errors.New("the process is gone")

// process counts what it changes outside itself, and stops before or after one of those changes.
type process struct {
	steps int
	at    int // 0: never
	after bool
	dead  bool
}

func (p *process) do(change func() error) error {
	if p.dead {
		return errDead
	}
	p.steps++
	if p.steps == p.at {
		p.dead = true
		if p.after {
			_ = change()
		}
		return errDead
	}
	return change()
}

type stoppedStore struct {
	*infrastructure.InMemoryStore
	p *process
}

func (s stoppedStore) Append(ctx context.Context, e *domain.Event) error {
	return s.p.do(func() error { return s.InMemoryStore.Append(ctx, e) })
}

func (s stoppedStore) DeleteThrough(ctx context.Context, id string, n int) error {
	return s.p.do(func() error { return s.InMemoryStore.DeleteThrough(ctx, id, n) })
}

type stoppedAnchors struct {
	*memoryAnchors
	p *process
}

func (s stoppedAnchors) AppendCheckpoint(ctx context.Context, c domain.Checkpoint) error {
	return s.p.do(func() error { return s.memoryAnchors.AppendCheckpoint(ctx, c) })
}

type stoppedArchiver struct {
	*memoryArchiver
	p *process
}

func (s stoppedArchiver) Write(ctx context.Context, name string, events []*domain.Event) (sum []byte, err error) {
	err = s.p.do(func() (err error) { sum, err = s.memoryArchiver.Write(ctx, name, events); return err })
	return sum, err
}

type stoppedPoints struct {
	*memoryPoints
	p *process
}

func (s stoppedPoints) Put(ctx context.Context, n uint64, archive bool, content []byte) error {
	return s.p.do(func() error { return s.memoryPoints.Put(ctx, n, archive, content) })
}

func (s stoppedPoints) KeepArchive(ctx context.Context, name string, content []byte) error {
	return s.p.do(func() error { return s.memoryPoints.KeepArchive(ctx, name, content) })
}

// archivedChain is archivingService with a bucket, and its state outlives the process.
type archivedChain struct {
	svc    *AuditService
	store  *flakyStore
	sink   *memoryAnchors
	arch   *memoryArchiver
	clock  *clock
	points *memoryPoints
	ring   *keyring
	p      *process
}

func newArchivedChain(t *testing.T) *archivedChain {
	t.Helper()
	svc, store, sink, arch, clk := archivingService(t)
	c := &archivedChain{svc: svc, store: store, sink: sink, arch: arch, clock: clk, points: &memoryPoints{objects: map[uint64][][]byte{}}, ring: newKeyring(1)}
	c.restart(t, true)
	return c
}

func (c *archivedChain) restart(t *testing.T, signed bool) {
	t.Helper()
	c.p = &process{}
	c.svc = NewAuditService(stoppedStore{c.store.InMemoryStore, c.p}).WithChainKeys(mustKeys(t, keyA, "")).
		WithAnchors(stoppedAnchors{c.sink, c.p}).WithArchive(stoppedArchiver{c.arch, c.p}, 1)
	c.svc.now = c.clock.now
	if signed {
		c.svc.WithRemotePoints(stoppedPoints{c.points, c.p}, c.ring, c.ring.keys)
	}
}

func (c *archivedChain) archive(t *testing.T) []string {
	t.Helper()
	names, err := c.svc.ArchiveDue(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return names
}

// Find reads the copies as the auditor's directory does.
func (c *archivedChain) Find(_ context.Context, name string, sum []byte) ([]*domain.Event, error) {
	for _, content := range c.points.archives[name] {
		if bytes.Equal(sha256Of(content), sum) {
			return cloneArchiveEvents(c.arch.events[name]), nil
		}
	}
	return nil, nil
}

func (c *archivedChain) series(t *testing.T) *PointSeries {
	t.Helper()
	s, err := VerifyRemotePoints(context.Background(), c.points, c, c.ring.public(), c.store)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func (c *archivedChain) publish(t *testing.T) {
	t.Helper()
	if wrote, err := c.svc.PublishRemotePoint(context.Background()); !wrote || err != nil {
		t.Fatalf("PublishRemotePoint = %v, %v", wrote, err)
	}
}

// left is what the database still holds, by event.
func (c *archivedChain) left(t *testing.T) map[string]bool {
	t.Helper()
	all, _ := c.store.All(context.Background())
	out := map[string]bool{}
	for _, e := range all {
		out[e.ID] = true
	}
	return out
}

func TestSignedArchives_AMonthLeavesOnceCopiedAndSigned(t *testing.T) {
	ctx := context.Background()
	c := newArchivedChain(t)
	c.publish(t) // names March: neither archive holds it
	if got := fmt.Sprint(c.archive(t)); got != "[audit-2025-01.jsonl audit-2025-02.jsonl]" {
		t.Fatal(got)
	}
	s := c.series(t)
	if s.Count != 3 || len(s.Archives) != 2 || s.Archived != 0 || s.Archives[0].Count != 3 || s.Archives[1].Count != 2 {
		t.Fatalf("%+v", s)
	}
	for name, content := range c.arch.files {
		if v := c.points.archives[name]; len(v) != 1 || !bytes.Equal(v[0], content) {
			t.Fatalf("%s: the copy is not the archive", name)
		}
	}
	for i := range s.Archives {
		if !sameArchive(&s.Archives[i], &c.sink.checkpoints[i]) || s.Archives[i].AnchorsCovered != i+1 {
			t.Fatalf("signed %+v, checkpoint %+v", s.Archives[i], c.sink.checkpoints[i])
		}
	}
	// March leaves too, with the event the first point names.
	c.publish(t)
	c.clock.t = day(2025, time.May, 20)
	if got := fmt.Sprint(c.archive(t)); got != "[audit-2025-03.jsonl]" {
		t.Fatal(got)
	}
	for _, when := range []string{"before a restart", "after a restart"} {
		if err := c.svc.VerifyChain(ctx); err != nil {
			t.Fatalf("%s: %v", when, err)
		}
		c.publishMaybe(t)
		c.restart(t, true)
	}
	if s := c.series(t); s.Archived != 1 || len(s.Archives) != 3 {
		t.Fatalf("%+v", s)
	}
	// April, archived in June, takes the event of the second point away.
	c.clock.t = day(2025, time.July, 20)
	emitN(t, c.svc, 1)
	c.publish(t)
	c.archive(t)
	c.restart(t, true)
	if err := c.svc.VerifyChain(ctx); err != nil {
		t.Fatal(err)
	}
	if s := c.series(t); s.Archived < 2 {
		t.Fatalf("%+v", s)
	}
}

func (c *archivedChain) publishMaybe(t *testing.T) {
	t.Helper()
	if _, err := c.svc.PublishRemotePoint(context.Background()); err != nil {
		t.Fatal(err)
	}
}

// The process stops before, then after, each thing it changes outside itself. Nothing is lost, the
// next one finishes, and the series has neither a hole nor two points for one archive.
func TestSignedArchives_AStopAtAnyStepLosesNothing(t *testing.T) {
	ctx := context.Background()
	whole := newArchivedChain(t)
	whole.archive(t)
	steps := whole.p.steps
	if steps != 12 { // for each month: archive, copy, point, checkpoint, event, deletion
		t.Fatalf("%d steps, want 12", steps)
	}
	for at := 1; at <= steps; at++ {
		for _, after := range []bool{false, true} {
			t.Run(fmt.Sprintf("step %d, after %v", at, after), func(t *testing.T) {
				c := newArchivedChain(t)
				before, _ := c.store.All(ctx)
				c.p.at, c.p.after = at, after
				if _, err := c.svc.ArchiveDue(ctx); err == nil {
					t.Fatal("stopped, and nothing said")
				}
				left := c.left(t)
				for i, archived := range [][]*domain.Event{before[:3], before[3:5]} {
					if left[archived[0].ID] {
						continue
					}
					s, err := VerifyRemotePoints(ctx, c.points, c, c.ring.public(), nil)
					if err != nil || len(s.Archives) <= i || len(c.sink.checkpoints) <= i {
						t.Fatalf("month %d left the database and is not secured: %+v, %v", i+1, s, err)
					}
				}
				c.restart(t, true)
				c.publishMaybe(t) // the heads do not wait for the archives
				c.archive(t)
				if err := c.svc.VerifyChain(ctx); err != nil {
					t.Fatal(err)
				}
				if s := c.series(t); len(s.Archives) != 2 || s.Ignored != 0 {
					t.Fatalf("%+v", s)
				}
				if left := c.left(t); left[before[4].ID] || !left[before[5].ID] || c.points.copies != 2 {
					t.Fatalf("left %v, %d copies", left, c.points.copies)
				}
				for n, versions := range c.points.objects {
					if len(versions) != 1 {
						t.Fatalf("point %d written %d times", n, len(versions))
					}
				}
			})
		}
	}
}

func TestSignedArchives_AnOutageKeepsTheMonthInTheDatabase(t *testing.T) {
	ctx := context.Background()
	down := errors.New("no route to host")
	for name, stop := range map[string]func(*archivedChain, error){
		"storage, everything": func(c *archivedChain, err error) { c.points.err = err },
		"the copy":            func(c *archivedChain, err error) { c.points.keepErr = err },
		"Transit":             func(c *archivedChain, err error) { c.ring.err = err },
		"the point":           func(c *archivedChain, err error) { c.points.putErr = err },
	} {
		c := newArchivedChain(t)
		stop(c, down)
		for i := 0; i < 2; i++ {
			mustRefuse(t, name, func() error { _, err := c.svc.ArchiveDue(ctx); return err }(), domain.ErrArchiveRefused, "no route")
		}
		emitN(t, c.svc, 1) // written all the same
		if n := len(c.left(t)); n != 8 || len(c.sink.checkpoints) != 0 {
			t.Fatalf("%s: %d events left, %d checkpoints: nothing may leave", name, n, len(c.sink.checkpoints))
		}
		stop(c, nil)
		c.archive(t)
		if s := c.series(t); len(s.Archives) != 2 || s.Count != 2 {
			t.Fatalf("%s: %+v", name, s)
		}
	}
	// The point is written, its answer is lost: the same point, once.
	c := newArchivedChain(t)
	c.points.lose = true
	if _, err := c.svc.ArchiveDue(ctx); err == nil || len(c.left(t)) != 7 {
		t.Fatalf("an unknown answer was taken for a success: %v", err)
	}
	c.clock.t = c.clock.t.Add(time.Hour)
	c.archive(t)
	if s := c.series(t); s.Count != 2 || c.points.puts != 2 {
		t.Fatalf("%+v, %d writes", s, c.points.puts)
	}
}

func TestSignedArchives_WhoWritesTheDatabaseAndTheAnchorsIsStillFound(t *testing.T) {
	ctx := context.Background()
	drop := func(t *testing.T, c *archivedChain, n int) {
		all, _ := c.store.All(ctx)
		if err := c.store.InMemoryStore.DeleteThrough(ctx, all[n-1].ID, n); err != nil {
			t.Fatal(err)
		}
	}
	for name, a := range map[string]struct {
		attack func(*testing.T, *archivedChain)
		want   string
	}{
		"the archive's checkpoint removed, the whole chain with it": {func(t *testing.T, c *archivedChain) {
			drop(t, c, len(c.left(t)))
			c.sink.checkpoints, c.sink.list = nil, nil
		}, "neither in the database nor vouched for"},
		"another archive under its name": {func(_ *testing.T, c *archivedChain) {
			c.sink.checkpoints[1].SHA256 = []byte("another")
		}, "neither in the database nor vouched for"},
		"the last head cut": {func(t *testing.T, c *archivedChain) {
			c.publish(t)
			drop(t, c, len(c.left(t)))
		}, "not in the chain"},
	} {
		t.Run(name, func(t *testing.T) {
			c := newArchivedChain(t)
			c.archive(t)
			a.attack(t, c)
			for i := 0; i < 2; i++ {
				mustRefuse(t, "verify-chain", c.svc.VerifyChain(ctx), domain.ErrRemotePointsDisagree, a.want)
				mustRefuse(t, "the full check", c.svc.checkWholeChain(ctx), domain.ErrRemotePointsDisagree, a.want)
				_, err := c.svc.PublishRemotePoint(ctx)
				mustRefuse(t, "publishing", err, domain.ErrRemotePointsDisagree, a.want)
				c.restart(t, true)
			}
		})
	}

	t.Run("a head older than an archive that does not hold it", func(t *testing.T) {
		c := newArchivedChain(t)
		c.publish(t) // names the last event of March
		c.archive(t)
		all, _ := c.store.All(ctx)
		if at := indexOf(all, c.series(t).First.EventID); at != 1 {
			t.Fatalf("the head's event is at %d", at)
		}
		drop(t, c, 2)
		mustRefuse(t, "verify-chain", c.svc.VerifyChain(ctx), domain.ErrRemotePointsDisagree, "not in the chain")
		mustRefuse(t, "the full check", c.svc.checkWholeChain(ctx), domain.ErrRemotePointsDisagree, "not in the chain")
	})

	t.Run("an event rewritten before it was archived again", func(t *testing.T) {
		c := newArchivedChain(t)
		c.p.at = 4 // copied and signed, no checkpoint
		_, _ = c.svc.ArchiveDue(ctx)
		c.restart(t, true)
		all, _ := c.store.All(ctx)
		key := mustKeys(t, keyA, "")
		var prev []byte
		for _, e := range all {
			e.ResourceID, e.PrevHash = "s_forged", prev
			e.Hash = computeHashV4(key.keys[key.current], e)
			prev = e.Hash
		}
		c.sink.list, c.arch.files = nil, map[string][]byte{}
		mustRefuse(t, "verify-chain", c.svc.VerifyChain(ctx), domain.ErrRemotePointsDisagree, "was rewritten")
		if c.svc.checkWholeChain(ctx) == nil { // it reads the events before the points
			t.Error("the full check verified a chain that was rewritten")
		}
		_, err := c.svc.ArchiveDue(ctx)
		mustRefuse(t, "archiving", err, domain.ErrArchiveRefused, "was rewritten")
		if len(c.left(t)) != 7 || c.points.copies != 1 {
			t.Fatal("the rewritten month left")
		}
	})
}

// ADR-0230 §11: the archives made before the points were turned on.
func TestSignedArchives_EarlierOnesAreVerifiedThenSignedInOrder(t *testing.T) {
	ctx := context.Background()
	earlier := func(t *testing.T) *archivedChain {
		c := newArchivedChain(t)
		c.restart(t, false)
		c.archive(t)
		if len(c.points.archives)+len(c.points.objects) != 0 {
			t.Fatal("something was copied without points")
		}
		c.restart(t, true)
		return c
	}
	names := func(s *PointSeries) (out []string) {
		for _, a := range s.Archives {
			out = append(out, a.Archive)
		}
		return out
	}
	c := earlier(t)
	c.publish(t) // a head may come first: it is in the chain
	c.archive(t)
	if got := fmt.Sprint(names(c.series(t))); got != "[audit-2025-01.jsonl audit-2025-02.jsonl]" {
		t.Fatal(got)
	}
	c.restart(t, true)
	c.archive(t)
	if s := c.series(t); s.Count != 3 || c.points.copies != 2 {
		t.Fatalf("done again: %+v", s)
	}

	t.Run("stopped at each step", func(t *testing.T) {
		for at := 1; at <= 4; at++ {
			for _, after := range []bool{false, true} {
				c := earlier(t)
				c.p.at, c.p.after = at, after
				if _, err := c.svc.ArchiveDue(ctx); err == nil {
					t.Fatal("stopped, and nothing said")
				}
				c.restart(t, true)
				c.archive(t)
				if s := c.series(t); s.Count != 2 || c.points.copies != 2 {
					t.Fatalf("step %d, after %v: %+v, %d copies", at, after, s, c.points.copies)
				}
			}
		}
	})

	t.Run("one that does not verify: none is signed", func(t *testing.T) {
		c := earlier(t)
		c.arch.files["audit-2025-02.jsonl"] = append(c.arch.files["audit-2025-02.jsonl"], 'x')
		_, err := c.svc.ArchiveDue(ctx)
		mustRefuse(t, "a second archive altered", err, domain.ErrArchiveRefused, "does not match its checkpoint")
		if len(c.points.archives)+len(c.points.objects) != 0 {
			t.Fatal("copied before all were verified")
		}
		c = earlier(t)
		c.sink.checkpoints[1].Count = 9
		_, err = c.svc.ArchiveDue(ctx)
		mustRefuse(t, "a checkpoint altered", err, domain.ErrArchiveRefused, "tampered")
	})

	t.Run("the oldest destroyed at the end of its retention", func(t *testing.T) {
		c := earlier(t)
		delete(c.arch.files, "audit-2025-01.jsonl")
		c.archive(t)
		if got := fmt.Sprint(names(c.series(t))); got != "[audit-2025-02.jsonl]" {
			t.Fatal(got)
		}
		// Once signed, the local ones may go.
		delete(c.arch.files, "audit-2025-02.jsonl")
		delete(c.arch.events, "audit-2025-02.jsonl")
		c.restart(t, true)
		c.archive(t)
		for name, firstSigned := range map[string]bool{"one missing after one that is there": false, "one missing after one that is signed": true} {
			c = earlier(t)
			if firstSigned {
				c.p.at, c.p.after = 2, true
				_, _ = c.svc.ArchiveDue(ctx)
				c.restart(t, true)
			}
			delete(c.arch.files, "audit-2025-02.jsonl")
			delete(c.arch.events, "audit-2025-02.jsonl")
			_, err := c.svc.ArchiveDue(ctx)
			mustRefuse(t, name, err, domain.ErrArchiveRefused, "cannot be read")
		}
	})

	t.Run("points turned off, a month archived, points turned on", func(t *testing.T) {
		off := func(t *testing.T) *archivedChain {
			c := newArchivedChain(t)
			c.publish(t) // names March
			c.restart(t, false)
			c.clock.t = day(2025, time.May, 20)
			c.archive(t)
			c.restart(t, true)
			return c
		}
		c := off(t)
		c.archive(t)
		if err := c.svc.VerifyChain(ctx); err != nil {
			t.Fatal(err)
		}
		if s := c.series(t); s.Archived != 1 || len(s.Archives) != 3 {
			t.Fatalf("%+v", s)
		}
		// Unless the event of the last head is in none of them.
		for name, change := range map[string]func(*domain.RemotePoint){
			"a chain cut meanwhile":       func(p *domain.RemotePoint) { p.EventID = "evt_gone" },
			"a chain rewritten meanwhile": func(p *domain.RemotePoint) { p.Hash = []byte{1} },
		} {
			c = off(t)
			p, _ := decodePoint(c.points.objects[1][0])
			change(p)
			p.Signature, p.KeyVersion, _ = c.ring.Sign(ctx, pointMessage(p))
			raw, _ := encodePoint(p)
			c.points.objects[1] = [][]byte{raw}
			_, err := c.svc.ArchiveDue(ctx)
			mustRefuse(t, name, err, domain.ErrArchiveRefused, "not in the chain")
			if len(c.points.archives) != 0 {
				t.Fatalf("%s: it was copied", name)
			}
		}
	})
}

// The last head names January: February's archive has no head of its own, and what January's took
// away stays accounted for.
func TestSignedArchives_AHeadArchivedStaysArchived(t *testing.T) {
	ctx := context.Background()
	january := func(t *testing.T) *archivedChain {
		c := newArchivedChain(t)
		c.store.InMemoryStore = infrastructure.NewInMemoryStore()
		c.sink.list = nil
		c.restart(t, true)
		c.clock.t = day(2025, time.January, 3)
		emitN(t, c.svc, 2)
		c.publish(t)
		c.clock.t = day(2025, time.February, 3)
		emitN(t, c.svc, 1)
		c.clock.t = day(2025, time.March, 3)
		emitN(t, c.svc, 1)
		return c
	}
	c := january(t)
	c.clock.t = day(2025, time.April, 20)
	c.archive(t)
	for n := uint64(2); n <= 3; n++ {
		if p, err := decodePoint(c.points.objects[n][0]); err != nil || !p.HeadsArchived {
			t.Fatalf("point %d: %+v, %v; want every head archived", n, p, err)
		}
	}
	if err := c.svc.VerifyChain(ctx); err != nil {
		t.Fatal(err)
	}
	c.series(t)

	// The same, February archived while the points were off.
	c = january(t)
	c.clock.t = day(2025, time.March, 20)
	c.archive(t)
	c.restart(t, false)
	c.clock.t = day(2025, time.April, 20)
	c.archive(t)
	c.restart(t, true)
	c.archive(t)
	if s := c.series(t); len(s.Archives) != 2 || s.Archived != 1 {
		t.Fatalf("%+v", s)
	}

	// Signed, not deleted yet: the event of the head is still held to its hash.
	c = january(t)
	c.clock.t = day(2025, time.March, 20)
	c.p.at = c.p.steps + 4 // archive, copy, point, then the checkpoint never comes
	_, _ = c.svc.ArchiveDue(ctx)
	c.restart(t, true)
	all, _ := c.store.All(ctx)
	p, _ := decodePoint(c.points.objects[1][0])
	at := indexOf(all, p.EventID)
	if q, _ := decodePoint(c.points.objects[2][0]); at != 1 || q.EventID != p.EventID || !q.HeadsArchived {
		t.Fatalf("event %d, %+v", at, q)
	}
	all[at].Hash = []byte{1}
	_, err := c.svc.PublishRemotePoint(ctx)
	mustRefuse(t, "publishing", err, domain.ErrRemotePointsDisagree, "remote checkpoint 1: ")
}

// The archive just signed holds the head of the chain: a point naming it again would outlive it in
// the series, and its event gone from the database would read as a cut.
func TestSignedArchives_AnArchivedHeadIsNotSignedAgain(t *testing.T) {
	ctx := context.Background()
	c := newArchivedChain(t)
	c.store.InMemoryStore = infrastructure.NewInMemoryStore()
	c.sink.list = nil
	c.restart(t, true)
	c.clock.t = day(2025, time.January, 3)
	emitN(t, c.svc, 2)
	c.clock.t = day(2025, time.April, 20)
	c.p.at = c.p.steps + 4 // archive, copy, point, then the checkpoint never comes
	_, _ = c.svc.ArchiveDue(ctx)
	c.restart(t, true)
	if wrote, err := c.svc.PublishRemotePoint(ctx); wrote || err != nil {
		t.Fatalf("PublishRemotePoint = %v, %v", wrote, err)
	}
	c.archive(t)
	if err := c.svc.VerifyChain(ctx); err != nil {
		t.Fatal(err)
	}
	c.series(t)
}

// changingArchiver gives other bytes than those it wrote.
type changingArchiver struct{ stoppedArchiver }

func (changingArchiver) Content(context.Context, string) ([]byte, error) { return []byte("x"), nil }

func TestSecureArchive_SignsNothingElseThanItsCheckpoint(t *testing.T) {
	ctx := context.Background()
	c := newArchivedChain(t)
	c.svc.archive.to = changingArchiver{stoppedArchiver{c.arch, c.p}}
	_, err := c.svc.ArchiveDue(ctx)
	mustRefuse(t, "a file changed since it was written", err, domain.ErrArchiveRefused, "is not the one its checkpoint names")
	if c.points.copies != 0 || len(c.left(t)) != 7 {
		t.Fatal("copied, or gone")
	}

	c = newArchivedChain(t)
	c.archive(t)
	last := c.sink.checkpoints[1]
	last.Count++
	mustRefuse(t, "another archive of the same name", c.svc.secureArchive(ctx, last, nil), domain.ErrRemotePointsDisagree, "signed another archive")

	// An event of the archive with the name of the head's, not its hash, is not the head's.
	c = newArchivedChain(t)
	events, _ := c.store.All(ctx)
	c.publish(t)
	sum, _ := c.arch.Write(ctx, "audit-2025-01.jsonl", events)
	forged := cloneArchiveEvents(events)
	forged[6].Hash = []byte{1}
	if err := c.svc.secureArchive(ctx, domain.Checkpoint{Archive: "audit-2025-01.jsonl", SHA256: sum, At: c.clock.t}, forged); err != nil {
		t.Fatal(err)
	}
	if p, err := decodePoint(c.points.objects[2][0]); err != nil || p.HeadsArchived {
		t.Fatalf("%+v, %v", p, err)
	}

	a := domain.Checkpoint{Archive: "a", SHA256: []byte{1}, Count: 1, FirstID: "f", PrevHash: []byte{2}, LastID: "l", LastHash: []byte{3}, LastVersion: 4}
	for i, change := range []func(*domain.Checkpoint){
		func(c *domain.Checkpoint) { c.Archive = "x" }, func(c *domain.Checkpoint) { c.SHA256 = nil }, func(c *domain.Checkpoint) { c.Count++ },
		func(c *domain.Checkpoint) { c.FirstID = "x" }, func(c *domain.Checkpoint) { c.PrevHash = nil }, func(c *domain.Checkpoint) { c.LastID = "x" },
		func(c *domain.Checkpoint) { c.LastHash = nil }, func(c *domain.Checkpoint) { c.LastVersion++ },
	} {
		b := a
		if change(&b); sameArchive(&a, &b) {
			t.Errorf("change %d: taken for the same archive", i)
		}
	}
}

func TestVerifyRemotePoints_VerifiesTheArchives(t *testing.T) {
	ctx := context.Background()
	c := newArchivedChain(t)
	c.publish(t)
	c.clock.t = day(2025, time.May, 20)
	c.archive(t) // 1: head on March; 2, 3, 4: the archives
	c.series(t)
	resign := func(m *memoryPoints, n uint64, change func(*domain.RemotePoint)) {
		p, err := decodePoint(m.objects[n][0])
		if err != nil {
			t.Fatal(err)
		}
		change(p)
		p.Signature, p.KeyVersion, _ = c.ring.Sign(ctx, pointMessage(p))
		raw, _ := encodePoint(p)
		m.objects[n] = [][]byte{raw}
	}
	for name, a := range map[string]struct {
		attack func(*memoryPoints)
		want   string
	}{
		"a copy missing": {func(m *memoryPoints) { delete(m.archives, "audit-2025-02.jsonl") }, "no copy of archive audit-2025-02"},
		"a copy altered": {func(m *memoryPoints) { m.archives["audit-2025-02.jsonl"] = [][]byte{[]byte("x")} }, "no copy of archive audit-2025-02"},
		"another count":  {func(m *memoryPoints) { resign(m, 4, func(p *domain.RemotePoint) { p.Archive.Count++ }) }, "is not what checkpoint 4 says"},
		"another first":  {func(m *memoryPoints) { resign(m, 4, func(p *domain.RemotePoint) { p.Archive.FirstID = "x" }) }, "is not what checkpoint 4 says"},
		"another last":   {func(m *memoryPoints) { resign(m, 4, func(p *domain.RemotePoint) { p.Archive.LastID = "x" }) }, "is not what checkpoint 4 says"},
		"another hash":   {func(m *memoryPoints) { resign(m, 4, func(p *domain.RemotePoint) { p.Archive.LastHash = []byte{1} }) }, "is not what checkpoint 4 says"},
		"another past":   {func(m *memoryPoints) { resign(m, 4, func(p *domain.RemotePoint) { p.Archive.PrevHash = []byte{1} }) }, "does not follow archive audit-2025-02"},
		"another first past": {func(m *memoryPoints) {
			delete(m.objects, 1)
			delete(m.objects, 2)
			delete(m.objects, 4)
			resign(m, 3, func(p *domain.RemotePoint) { p.Archive.PrevHash = []byte{1} })
		}, "is not what checkpoint 3 says"},
		"a claim about the heads": {func(m *memoryPoints) {
			delete(m.objects, 3)
			delete(m.objects, 4)
			resign(m, 2, func(p *domain.RemotePoint) { p.HeadsArchived = true })
		}, "those of 1 are not"},
	} {
		m := c.points.clone()
		m.archives = maps.Clone(m.archives)
		a.attack(m)
		attacked := *c
		attacked.points = m
		if s, err := VerifyRemotePoints(ctx, m, &attacked, c.ring.public(), nil); !errors.Is(err, domain.ErrRemotePointsDisagree) || !strings.Contains(err.Error(), a.want) {
			t.Errorf("%s: %+v, %v; want a refusal with %q", name, s, err, a.want)
		}
	}
	// A head in an archive, with another hash: the chain was rewritten before it was archived.
	m := c.points.clone()
	for _, n := range []uint64{1, 2, 3, 4} {
		var prev *domain.RemotePoint
		if n > 1 {
			prev, _ = decodePoint(m.objects[n-1][0])
		}
		resign(m, n, func(p *domain.RemotePoint) {
			if prev == nil {
				p.Hash = []byte{1}
			} else {
				p.Previous = pointDigest(prev)
			}
		})
	}
	_, err := VerifyRemotePoints(ctx, m, c, c.ring.public(), nil)
	mustRefuse(t, "a head rewritten in its archive", err, domain.ErrRemotePointsDisagree, "was rewritten")
}

// The last archive is found behind heads, whatever else has the name of one; a key we lack stops.
func TestSignedArchives_TheLastArchiveIsFoundAfterARestart(t *testing.T) {
	ctx := context.Background()
	c := newArchivedChain(t)
	c.archive(t)
	for i := 0; i < 3; i++ {
		emitN(t, c.svc, 1)
		c.publish(t)
	}
	junk := []byte(`{"kind":"archive"}`)
	// Signed under a version nobody has, and beyond the last point: it must stop nothing.
	planted, _ := decodePoint(c.points.objects[2][0])
	planted.Sequence, planted.KeyVersion = 99, 7
	raw, _ := encodePoint(planted)
	c.points.objects[99] = [][]byte{raw}
	c.points.objects[4] = append(c.points.objects[4], junk)
	c.restart(t, true)
	if err := c.svc.VerifyChain(ctx); err != nil {
		t.Fatal(err)
	}
	head, archive, _ := c.svc.remote.heads()
	if head == nil || head.Sequence != 5 || archive == nil || archive.Sequence != 2 || archive.Archive.Archive != "audit-2025-02.jsonl" {
		t.Fatalf("head %+v, archive %+v", head, archive)
	}
	c.ring.private = append(c.ring.private, newKeyring(2).private...)
	emitN(t, c.svc, 1)
	c.publish(t)
	c.restart(t, true)
	c.svc.remote.keys = func() (domain.PointKeys, error) {
		k := c.ring.public()
		delete(k, 1)
		return k, nil
	}
	mustRefuse(t, "the key of the archives gone", c.svc.VerifyChain(ctx), domain.ErrRemotePointsUnavailable, "version 1 of the key")
}

// What is signed is fixed: computed independently (Python's struct).
func TestPointMessage_OfAnArchiveIsFixed(t *testing.T) {
	c := &domain.Checkpoint{Archive: "audit-2025-01.jsonl", SHA256: []byte{0xaa, 0xbb}, FirstID: "evt_1", LastID: "evt_9", LastHash: []byte{0xcc}, KeyID: "k1",
		Count: 9, LastVersion: 4, AnchorsCovered: 2, At: time.Unix(0, 1790000000000001000).UTC()}
	p := &domain.RemotePoint{Sequence: 3, EventID: "evt_9", Hash: []byte{0xcc}, Previous: []byte{0xdd}, At: time.Unix(0, 1790000000123456000).UTC(), Archive: c, HeadsArchived: true}
	const want = "6f70656e62617374696f6e2e61756469742e72656d6f74652d636865636b706f696e742e76310000000007617263686976650000001361756469742d323032352d30312e6a736f6e6c00000002aabb000000056576745f3100000000000000056576745f3900000001cc000000026b3100000001dd000000000000000318d75b842b4eca0000000000000000090000000000000004000000000000000218d75b8423f303e80000000000000001"
	if got := hex.EncodeToString(pointMessage(p)); got != want {
		t.Fatalf("signed bytes changed:\n%s\nwant\n%s", got, want)
	}
	ring := newKeyring(1)
	p.Signature, p.KeyVersion, _ = ring.Sign(context.Background(), pointMessage(p))
	raw, err := encodePoint(p)
	if err != nil {
		t.Fatal(err)
	}
	got, err := decodePoint(raw)
	if err != nil || !genuine(got, ring.public()) || got.EventID != p.EventID || !bytes.Equal(got.Hash, p.Hash) {
		t.Fatalf("%+v, %v", got, err)
	}
	for name, change := range map[string][2]string{
		"an event beside the archive": {`"kind":"archive"`, `"kind":"archive","event_id":"evt_x"`},
		"a hash beside the archive":   {`"kind":"archive"`, `"kind":"archive","hash":"aa"`},
		"a head with an archive":      {`"kind":"archive"`, `"kind":"head"`},
		"a date that wraps":           {"2026-09-21T14:13:20.000001Z", "2611-04-13T13:47:53.709552617Z"},
	} {
		changed := strings.Replace(string(raw), change[0], change[1], 1)
		if changed == string(raw) {
			t.Fatalf("%s: nothing changed in %s", name, raw)
		}
		if got, err := decodePoint([]byte(changed)); err == nil {
			t.Errorf("%s: read as %+v", name, got)
		}
	}
	// Every field is signed.
	for i, change := range []func(*domain.RemotePoint){
		func(p *domain.RemotePoint) { p.Archive.Archive = "x" }, func(p *domain.RemotePoint) { p.Archive.SHA256 = nil },
		func(p *domain.RemotePoint) { p.Archive.Count++ }, func(p *domain.RemotePoint) { p.Archive.FirstID = "x" },
		func(p *domain.RemotePoint) { p.Archive.PrevHash = []byte{1} }, func(p *domain.RemotePoint) { p.Archive.LastID = "x" },
		func(p *domain.RemotePoint) { p.Archive.LastHash = nil }, func(p *domain.RemotePoint) { p.Archive.LastVersion++ },
		func(p *domain.RemotePoint) { p.Archive.AnchorsCovered++ }, func(p *domain.RemotePoint) { p.Archive.KeyID = "x" },
		func(p *domain.RemotePoint) { p.Archive.At = p.At }, func(p *domain.RemotePoint) { p.HeadsArchived = false },
	} {
		q, _ := decodePoint(raw)
		change(q)
		if genuine(q, ring.public()) {
			t.Errorf("change %d is not covered by the signature", i)
		}
	}
}
