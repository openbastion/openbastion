package application

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/domain"
	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/infrastructure"
)

func TestRecordingHeads_WhatTheProofsSayOfARecording(t *testing.T) {
	proof := func(sequence, mac string, change ...string) *domain.Event {
		e := &domain.Event{Action: "recording.checkpoint", ResourceType: "session", ResourceID: "s-1", Emitter: "command-recorder", Details: map[string]string{
			"checkpoint_version": "1", "recording_kind": "command", "operation_id": "op-1", "last_sequence": sequence,
			"head_mac": strings.Repeat(mac, 32), "payload_digest": strings.Repeat("00", 32)}}
		for i := 0; i < len(change); i += 2 {
			e.Details[change[i]] = change[i+1]
		}
		return e
	}
	of := func(e *domain.Event, change func(*domain.Event)) *domain.Event { change(e); return e }
	mismatch, unknown := domain.ErrRecordingCheckpointMismatch, domain.ErrRecordingCheckpointNotFound
	for name, c := range map[string]struct {
		proofs   []*domain.Event
		sequence int64
		want     error
	}{
		"the last proof":                    {[]*domain.Event{proof("1", "aa"), proof("2", "bb")}, 2, nil},
		"an earlier end":                    {[]*domain.Event{proof("1", "bb"), proof("2", "bb")}, 1, mismatch},
		"a later end":                       {[]*domain.Event{proof("1", "bb")}, 2, mismatch},
		"another end":                       {[]*domain.Event{proof("2", "aa")}, 2, mismatch},
		"no line, one proven":               {[]*domain.Event{proof("1", "bb")}, 0, mismatch},
		"no line, none proven":              {nil, 0, nil},
		"no proof":                          {nil, 2, unknown},
		"the same proof twice":              {[]*domain.Event{proof("2", "bb"), proof("2", "bb")}, 2, nil},
		"an older proof afterwards":         {[]*domain.Event{proof("2", "bb"), proof("1", "aa")}, 2, nil},
		"two proofs of the same end":        {[]*domain.Event{proof("2", "aa"), proof("2", "bb")}, 2, mismatch},
		"two proofs of an end, then a last": {[]*domain.Event{proof("1", "aa"), proof("1", "cc"), proof("2", "bb")}, 2, mismatch},
		"a sequence that is not one":        {[]*domain.Event{proof("2", "bb"), proof("x", "bb")}, 2, mismatch},
		"a head that is not one":            {[]*domain.Event{proof("2", "bb"), proof("1", "a")}, 2, mismatch},
		"a digest that is not one":          {[]*domain.Event{proof("2", "bb", "payload_digest", "00")}, 2, mismatch},
		"another version":                   {[]*domain.Event{proof("2", "bb", "checkpoint_version", "2")}, 2, mismatch},
		"no operation":                      {[]*domain.Event{proof("2", "bb", "operation_id", "")}, 2, mismatch},
		"a proof of the video":              {[]*domain.Event{proof("2", "bb", "recording_kind", "video")}, 2, unknown},
		"a proof of another service":        {[]*domain.Event{of(proof("2", "bb"), func(e *domain.Event) { e.Emitter = "ssh-proxy" })}, 2, unknown},
		"a proof of another session":        {[]*domain.Event{of(proof("2", "bb"), func(e *domain.Event) { e.ResourceID = "s-2" })}, 2, unknown},
		"an event that is not a proof":      {[]*domain.Event{of(proof("2", "bb"), func(e *domain.Event) { e.Action = "session.started" })}, 2, unknown},
	} {
		heads := recordingHeads{}
		for _, e := range c.proofs {
			heads.add(e)
		}
		mac := []byte(strings.Repeat("\xbb", 32))
		if c.sequence == 0 {
			mac = make([]byte, 32)
		}
		if err := heads.verify(recordingID{"command", "s-1"}, c.sequence, mac); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
}

// openedReads runs opening when a full check has read the mark and is about to read the events.
type openedReads struct {
	*pausedReads
	opening func()
}

func (o *openedReads) Snapshot(ctx context.Context, read func(domain.ChainReader) error) error {
	if opening := o.opening; opening != nil {
		o.opening = nil
		opening()
	}
	return o.pausedReads.Snapshot(ctx, read)
}

type headsRig struct {
	t     *testing.T
	store *openedReads
	svc   *AuditService
	fresh func() *AuditService // another Audit Service on the same chain
}

func newHeadsRig(t *testing.T) *headsRig {
	archives, err := infrastructure.NewFileArchiver(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	r := &headsRig{t: t, store: &openedReads{pausedReads: &pausedReads{InMemoryStore: infrastructure.NewInMemoryStore()}}}
	sink, keys := &memoryAnchors{}, RandomChainKeys()
	r.fresh = func() *AuditService {
		return NewAuditService(r.store).WithChainKeys(keys).WithAnchors(sink).WithArchive(archives, 1)
	}
	r.svc = r.fresh()
	return r
}

func (r *headsRig) record(svc *AuditService, session string, n int64) {
	r.t.Helper()
	if _, err := svc.EmitRecordingCheckpoint(context.Background(), "command-recorder", RecordingCheckpoint{Version: 1, RecordingKind: "command",
		OperationID: fmt.Sprintf("op-%s-%d", session, n), SessionID: session, LastSequence: n, HeadMAC: make([]byte, 32)}); err != nil {
		r.t.Fatal(err)
	}
}

// ends asserts that the last proof of session is the one of line n, and not the one before.
func (r *headsRig) ends(svc *AuditService, session string, n int64) {
	r.t.Helper()
	verify := func(n int64) error {
		return svc.VerifyRecordingCheckpoint(context.Background(), "command-recorder", "command", session, n, make([]byte, 32))
	}
	if err := verify(n); err != nil {
		r.t.Errorf("%s at line %d: %v", session, n, err)
	}
	if n > 1 && verify(n-1) == nil {
		r.t.Errorf("%s is served up to line %d of %d", session, n-1, n)
	}
}

func (r *headsRig) check(svc *AuditService) {
	r.t.Helper()
	if _, err := svc.CheckWholeChain(context.Background()); err != nil {
		r.t.Fatal(err)
	}
}

// The first full check knows every line, those recorded while it reads included, here or by another
// Audit Service.
func TestRecordingHeads_LinesRecordedDuringTheFirstFullCheckCount(t *testing.T) {
	for name, during := range map[string]func(r *headsRig, other *AuditService){
		"here":                  func(r *headsRig, _ *AuditService) { r.record(r.svc, "s-1", 3) },
		"by another":            func(r *headsRig, other *AuditService) { r.record(other, "s-1", 3) },
		"by another, then here": func(r *headsRig, other *AuditService) { r.record(other, "s-1", 3); r.record(r.svc, "s-2", 1) },
		"here, then by another": func(r *headsRig, other *AuditService) { r.record(r.svc, "s-2", 1); r.record(other, "s-1", 3) },
		"here, on an anchor just made": func(r *headsRig, other *AuditService) {
			r.record(other, "s-1", 3)
			r.anchor(other)
			r.record(r.svc, "s-2", 1)
		},
	} {
		for when, hook := range map[string]func(r *headsRig, run func()){
			"before the events": func(r *headsRig, run func()) { r.store.opening = run },
			"after the events":  func(r *headsRig, run func()) { r.store.reading = run },
		} {
			t.Run(name+", "+when, func(t *testing.T) {
				r := newHeadsRig(t)
				other := r.svc
				r.record(other, "s-1", 1)
				r.record(other, "s-1", 2)
				r.anchor(other)
				r.svc = r.fresh()
				hook(r, func() { during(r, other) })
				r.check(r.svc)
				if r.svc.watch.heads == nil {
					t.Fatal("the first full check did not read the proofs")
				}
				r.ends(r.svc, "s-1", 3)
			})
		}
	}
}

func (r *headsRig) anchor(svc *AuditService) {
	r.t.Helper()
	if wrote, err := svc.Anchor(context.Background()); err != nil || !wrote {
		r.t.Fatalf("anchor: %v, %v", wrote, err)
	}
}

// A proof that left with its month still counts: after a restart, and when it left before this service
// had read it.
func TestRecordingHeads_AnArchivedProofCounts(t *testing.T) {
	r := newHeadsRig(t)
	other := r.fresh()
	old := func() time.Time { return time.Now().AddDate(0, -3, 0) }
	r.svc.now, other.now = old, old
	r.record(r.svc, "s-1", 1)
	r.check(r.svc) // r.svc knows line 1 only
	r.record(other, "s-1", 2)
	r.record(other, "s-2", 2)
	r.anchor(other)
	r.svc.now, other.now = time.Now, time.Now
	if names, err := other.ArchiveDue(context.Background()); err != nil || len(names) != 1 {
		t.Fatalf("archived %v: %v", names, err)
	}
	r.ends(r.svc, "s-1", 2)
	r.ends(r.fresh(), "s-1", 2)
	r.record(other, "s-1", 3)
	for _, svc := range []*AuditService{r.svc, other, r.fresh()} {
		r.ends(svc, "s-1", 3)
		r.ends(svc, "s-2", 2)
	}
}

// Whoever cuts what a line left while the first full check reads is found by that check.
func TestRecordingHeads_ACutDuringTheFirstFullCheckIsFound(t *testing.T) {
	ctx := context.Background()
	store := &cutDuring{cuttableStore: &cuttableStore{InMemoryStore: infrastructure.NewInMemoryStore()}}
	svc := NewAuditService(store).WithAnchors(&memoryAnchors{})
	emitN(t, svc, 2)
	if wrote, err := svc.Anchor(ctx); err != nil || !wrote { // the line starts from it, without waiting for the check
		t.Fatalf("anchor: %v, %v", wrote, err)
	}
	store.during = func() {
		if _, err := svc.EmitRecordingCheckpoint(ctx, "command-recorder", RecordingCheckpoint{Version: 1, RecordingKind: "command",
			OperationID: "op-1", SessionID: "s-1", LastSequence: 1, HeadMAC: make([]byte, 32)}); err != nil {
			t.Error(err)
		}
		store.keep = 2
	}
	if _, err := svc.CheckWholeChain(ctx); err == nil {
		t.Error("a chain cut meanwhile was verified")
	}
}

type cutDuring struct {
	*cuttableStore
	during func()
}

func (c *cutDuring) Snapshot(ctx context.Context, read func(domain.ChainReader) error) error {
	return c.cuttableStore.Snapshot(ctx, func(chain domain.ChainReader) error {
		err := read(chain)
		if during := c.during; during != nil {
			c.during = nil
			during()
		}
		return err
	})
}
