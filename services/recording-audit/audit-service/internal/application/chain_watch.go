package application

// Recording without verifying the whole chain again at every line (ADR-0248): a mark kept in memory,
// what follows it verified before each proof, and the whole chain verified in the background.

import (
	"context"
	"crypto/hmac"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/domain"
)

const (
	ActionChainUnverified = "audit.chain_unverified"

	DefaultFullCheck = 5 * time.Minute
	MinFullCheck     = time.Minute
	MaxFullCheck     = time.Hour

	fullCheckRetry = 10 * time.Second
	// A full check takes at most a tenth of the time.
	fullCheckRest = 10
	// How many delays may pass without a full check that succeeds.
	fullCheckMissed = 3
)

// chainMark is an event that was verified, as it was: nothing after it was yet. With no id, a chain
// that had no event.
type chainMark struct {
	id   string
	hash []byte
}

var (
	errMarkLost = errors.New("the last verified event of the chain is gone or changed")
	// Replay waits for the first full check: only the whole chain says which proof is the last.
	errHeadsUnread = errors.New("the whole chain was not read yet")
	errChainLate   = errors.New("the whole chain was not verified for too long")

	errChainUnverified = errors.New("audit history cannot be verified")
)

type chainWatch struct {
	mark *chainMark // guarded by AuditService.mu; nil = nothing verified yet
	// heads is what the chain says up to the mark, whose own proof the next catch-up may add; guarded by
	// AuditService.mu, nil until the whole chain was read once.
	heads recordingHeads
	index *chainIndex // the same, for what is read of the chain (ADR-0249); nil when heads is

	mu       sync.Mutex // guards what follows; never held during a call
	every    time.Duration
	delay    time.Duration // between two full checks: every, or more when one takes long
	provenAt time.Time     // the start of the last full check that succeeded; at first, of this process
	failed   error         // what the last full check found; nil once one succeeds
	reported bool          // audit.chain_unverified was written in this episode
	running  *fullCheckRun
	wake     chan struct{}
}

type fullCheckRun struct {
	done chan struct{}
	err  error
	took time.Duration
}

func newChainWatch() *chainWatch {
	return &chainWatch{every: DefaultFullCheck, delay: DefaultFullCheck, provenAt: time.Now(), wake: make(chan struct{}, 1)}
}

// WithFullCheck sets how often the whole chain is verified (WatchChain).
func (s *AuditService) WithFullCheck(every time.Duration) *AuditService {
	s.watch.every, s.watch.delay = every, every
	return s
}

// refusal says why nothing may be proven now, nil if something may.
func (w *chainWatch) refusal() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.failed != nil {
		return w.failed
	}
	if late := time.Since(w.provenAt); late > fullCheckMissed*w.delay {
		return fmt.Errorf("%w: %s", errChainLate, late.Round(time.Second))
	}
	return nil
}

// WatchChain verifies the whole chain now, then again and again until ctx ends. What it finds is
// logged once per episode.
func (s *AuditService) WatchChain(ctx context.Context, logf func(format string, args ...any)) {
	w := s.watch
	failing := false
	for {
		took, err := s.CheckWholeChain(ctx)
		wait := fullCheckRetry
		switch {
		case err == nil:
			w.mu.Lock()
			wait = w.delay
			w.mu.Unlock()
			if failing {
				logf("the whole chain verifies again")
			}
			failing = false
			logf("the whole chain was verified in %s; next in %s", took.Round(time.Millisecond), wait)
		case !failing:
			logf("the whole chain could not be verified (written once until it can): %v", err)
			failing = true
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		case <-w.wake: // a check asked by a line failed while this one slept
			timer.Stop()
			select {
			case <-ctx.Done():
				return
			case <-time.After(fullCheckRetry):
			}
		}
	}
}

// CheckWholeChain verifies the whole chain, or waits for the check that is running: one at a time. A
// caller that gives up does not stop it.
func (s *AuditService) CheckWholeChain(ctx context.Context) (time.Duration, error) {
	w := s.watch
	w.mu.Lock()
	run := w.running
	if run == nil {
		run = &fullCheckRun{done: make(chan struct{})}
		w.running = run
		limit := fullCheckMissed * w.delay
		go func() {
			// One that hangs ends when recording has been refused already: the next can start.
			ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), limit)
			defer cancel()
			began := time.Now()
			err := s.checkWholeChain(ctx)
			s.concludeCheck(ctx, run, began, err)
		}()
	}
	w.mu.Unlock()
	select {
	case <-run.done:
		return run.took, run.err
	case <-ctx.Done():
		return 0, ctx.Err()
	}
}

func (s *AuditService) concludeCheck(ctx context.Context, run *fullCheckRun, began time.Time, err error) {
	w := s.watch
	run.err, run.took = err, time.Since(began)
	w.mu.Lock()
	switch {
	case err == nil:
		w.failed, w.reported, w.provenAt = nil, false, began
		w.delay = max(w.every, fullCheckRest*run.took)
	case errors.Is(err, domain.ErrAuditStoreUnavailable) || ctx.Err() != nil:
		// The chain was not read: nothing says it was altered. This may not last (refusal).
	default:
		w.failed = err
	}
	w.mu.Unlock()
	if err != nil {
		s.reportUnverified(context.WithoutCancel(ctx))
		select {
		case w.wake <- struct{}{}:
		default:
		}
	}
	w.mu.Lock()
	w.running = nil
	w.mu.Unlock()
	close(run.done)
}

// reportUnverified writes the alert of this episode, once, as soon as it can be written.
func (s *AuditService) reportUnverified(ctx context.Context) {
	w := s.watch
	why := w.refusal()
	w.mu.Lock()
	reported := w.reported
	w.mu.Unlock()
	if why == nil || reported {
		return
	}
	reason := "altered"
	if errors.Is(why, errChainLate) {
		reason = "late"
	}
	ctx, cancel := context.WithTimeout(ctx, fullCheckRetry)
	defer cancel()
	if _, err := s.EmitEventAsWithDetails(ctx, selfEmitter, "", ActionChainUnverified, "audit", "chain", map[string]string{"reason": reason}, false); err != nil {
		return // the next check tries again
	}
	w.mu.Lock()
	w.reported = true
	w.mu.Unlock()
}

// checkWholeChain verifies the chain and every archive, event by event and without the lock of the
// chain, and that the event verified last is still there. The mark then moves to the end of the chain.
func (s *AuditService) checkWholeChain(ctx context.Context) error {
	for attempt := 1; ; attempt++ {
		err := s.readWholeChain(ctx)
		// What the mark met while the chain was read is settled by reading it again.
		if attempt == 3 || !errors.Is(err, errMarkLost) {
			return err
		}
	}
}

func (s *AuditService) readWholeChain(ctx context.Context) error {
	s.mu.Lock()
	before := s.watch.mark
	collect := s.watch.heads == nil
	s.mu.Unlock()
	heads, archived, index := recordingHeads{}, recordingHeads{}, &chainIndex{}
	first, since := "", false

	markThere := before == nil || before.id == ""
	read, err := s.readRetained(ctx, func(e *domain.Event) {
		if first == "" {
			first = e.ID
		}
		if before != nil && e.ID == before.id {
			markThere = hmac.Equal(e.Hash, before.hash)
		}
		if collect {
			heads.add(e)
			index.add(e)
		}
	})
	if err != nil {
		return err
	}
	last := read.last
	markLive := markThere
	if s.anchors != nil {
		if err := s.eachVerifiedArchive(ctx, read.checkpoints, read.anchors, func(events []*domain.Event) {
			if collect {
				for _, e := range events {
					archived.add(e)
					// A month archived since the chain was read is in both.
					if since = since || e.ID == first; !since {
						index.injections.add(e)
					}
				}
			}
			if markThere {
				return
			}
			if at := indexOf(events, before.id); at >= 0 {
				markThere = hmac.Equal(events[at].Hash, before.hash)
			}
		}); err != nil {
			return err
		}
	} else if s.archive != nil {
		return fmt.Errorf("archive reader is configured without an anchor/checkpoint source")
	}
	if !markThere {
		return fmt.Errorf("event %s was verified, and is neither in the chain nor archived as it was — the chain was cut or rewritten", before.id)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case collect:
		for id, head := range archived {
			heads.merge(id, head)
		}
		if s.watch.mark == before {
			s.watch.mark, s.watch.heads, s.watch.index = last, heads, index
			return nil
		}
		// Lines were recorded meanwhile: what they left must still be there, and heads lacks what came
		// after the last event read.
		if err := s.catchUp(ctx); err != nil {
			return err
		}
		reached, since, err := s.follow(ctx, last, true)
		if err != nil {
			return err
		}
		for _, e := range since {
			heads.add(e)
			index.add(e)
		}
		s.watch.mark, s.watch.heads, s.watch.index = reached, heads, index
		return nil
	case markLive || s.watch.mark != before:
		if s.watch.index != nil {
			s.watch.index.startAt(first)
		}
		return s.catchUp(ctx)
	default:
		// The mark left with its month: what followed it may have left too, and heads would miss it.
		s.watch.heads, s.watch.index = nil, nil
		return errMarkLost
	}
}

// retainedChain is what is left of a read of the chain in the database, once verified.
type retainedChain struct {
	last        *chainMark // the last event; with no id, there was none
	anchors     []domain.Anchor
	checkpoints []domain.Checkpoint
}

// readRetained verifies the chain in the database, as it was at one instant and event by event, against
// the anchors, the checkpoints and the signed points. visit gets each event once verified, but only the
// end of the read says that the chain is whole.
func (s *AuditService) readRetained(ctx context.Context, visit func(*domain.Event)) (*retainedChain, error) {
	// The order of the reads is what keeps what is written meanwhile from reading as a cut. The anchors
	// and the signed head that must hold are read before the events: one written since names an event
	// they may not have. The checkpoints are read after: one is written before its events leave.
	var signed *domain.RemotePoint
	var err error
	if s.remote != nil {
		if signed, _, err = s.remote.heads(); err != nil {
			return nil, err
		}
	}
	var held []domain.Anchor
	if s.anchors != nil {
		if held, err = s.anchors.All(ctx); err != nil {
			return nil, fmt.Errorf("%w: %v", domain.ErrAnchorsUnavailable, err)
		}
	}
	anchored := make(map[string]bool, len(held))
	for _, a := range held {
		anchored[a.EventID] = true
	}

	var anchors []domain.Anchor
	var checkpoints []domain.Checkpoint
	last := &chainMark{}
	err = s.store.Snapshot(ctx, func(chain domain.ChainReader) error {
		type place struct {
			at   int
			hash []byte
		}
		places := make(map[string]place, len(held))
		var first *domain.Event
		var walk chainWalk
		altered := chain.EventsFrom(ctx, "", func(e *domain.Event) error {
			if first == nil {
				first = e
				walk.previous = e.PrevHash // startOfChain says below whether it may start there
			}
			if err := s.verifyNext(&walk, e); err != nil {
				return err
			}
			if anchored[e.ID] {
				places[e.ID] = place{walk.count, e.Hash}
			}
			last.id, last.hash = e.ID, e.Hash
			visit(e)
			return nil
		})
		if err := ctx.Err(); err != nil {
			return err
		}
		if errors.Is(altered, domain.ErrAuditStoreUnavailable) {
			return altered
		}
		// What the signed points and the checkpoints say of an altered chain says more: it comes first.
		if s.remote != nil {
			if err := s.agreesWith(ctx, signed, func(id string) ([]byte, error) { return chain.HashOf(ctx, id) }); err != nil {
				return err
			}
		}
		if s.anchors != nil {
			if checkpoints, err = s.anchors.Checkpoints(ctx); err != nil {
				return fmt.Errorf("%w: %v", domain.ErrAnchorsUnavailable, err)
			}
			if anchors, err = s.anchors.All(ctx); err != nil {
				return fmt.Errorf("%w: %v", domain.ErrAnchorsUnavailable, err)
			}
			if len(anchors) < len(held) {
				return fmt.Errorf("%d anchors, and %d a moment ago — the anchors were cut", len(anchors), len(held))
			}
		}
		var start domain.Checkpoint
		if first == nil {
			start, err = s.startOfChain(nil, checkpoints)
		} else if start, err = s.startOfChain([]*domain.Event{first}, checkpoints); err == nil && first.HashVersion < start.LastVersion {
			err = fmt.Errorf("event %s: hash version %d after version %d — tampered", first.ID, first.HashVersion, start.LastVersion)
		}
		if err != nil {
			return err
		}
		if altered != nil {
			return altered
		}
		if err := s.checkpointsAgree(checkpoints, func(id string) ([]byte, error) { return chain.HashOf(ctx, id) }); err != nil {
			return err
		}
		return s.verifyAnchors(anchors[:len(held)], start.AnchorsCovered, func(id string) (int, []byte, bool) {
			p, there := places[id]
			return p.at, p.hash, there
		})
	})
	if err != nil {
		return nil, err
	}
	return &retainedChain{last: last, anchors: anchors, checkpoints: checkpoints}, nil
}

// markFromAnchor starts from the last anchor (ADR-0028): signed, and kept where the database does not
// control it. The caller holds s.mu.
func (s *AuditService) markFromAnchor(ctx context.Context) error {
	if s.anchors == nil {
		return errMarkLost
	}
	anchors, err := s.anchors.All(ctx)
	if err != nil || len(anchors) == 0 {
		return errMarkLost
	}
	a := anchors[len(anchors)-1]
	key, held := s.keys.keys[a.KeyID]
	if !held || !hmac.Equal(anchorMAC(key, a), a.MAC) {
		return errMarkLost
	}
	s.watch.mark = &chainMark{id: a.EventID, hash: a.Hash}
	return nil
}

// catchUp verifies that the mark is still in the chain as it was, then every event after it, and moves
// the mark to the last one. errMarkLost: only a full check can tell. The caller holds s.mu.
func (s *AuditService) catchUp(ctx context.Context) error {
	if s.remote != nil {
		if _, _, forked := s.remote.heads(); forked != nil {
			return forked
		}
	}
	if s.watch.mark == nil {
		if err := s.markFromAnchor(ctx); err != nil {
			return err
		}
	}
	reached, since, err := s.follow(ctx, s.watch.mark, s.watch.heads != nil)
	if err != nil {
		return err
	}
	s.watch.mark = reached
	for _, e := range since {
		s.watch.heads.add(e)
		s.watch.index.add(e)
	}
	return nil
}

// follow verifies that mark is in the chain as it was, and every event after it. It returns the last
// one and, if keep, those it met, mark included.
func (s *AuditService) follow(ctx context.Context, mark *chainMark, keep bool) (*chainMark, []*domain.Event, error) {
	var walk chainWalk
	var since []*domain.Event
	reached := *mark
	if err := s.store.EventsFrom(ctx, mark.id, func(e *domain.Event) error {
		if walk.count == 0 && mark.id != "" {
			if !hmac.Equal(e.Hash, mark.hash) {
				return errMarkLost
			}
			walk.previous = e.PrevHash // the hash that was verified covers it
		}
		if err := s.verifyNext(&walk, e); err != nil {
			return fmt.Errorf("%w: %v", errMarkLost, err)
		}
		if keep {
			since = append(since, e)
		}
		reached = chainMark{id: e.ID, hash: e.Hash}
		return nil
	}); err != nil {
		if errors.Is(err, domain.ErrAuditStoreUnavailable) || ctx.Err() != nil {
			return nil, nil, err
		}
		return nil, nil, fmt.Errorf("%w: %v", errMarkLost, err)
	}
	if walk.count == 0 && mark.id != "" {
		return nil, nil, errMarkLost
	}
	return &reached, since, nil
}

// provenHead is onVerifiedChain for a recording: what stops it says that no proof may be given.
func (s *AuditService) provenHead(ctx context.Context, prove func() error) error {
	err := s.onVerifiedChain(ctx, prove)
	if errors.Is(err, errChainUnverified) {
		return fmt.Errorf("%w: %v", domain.ErrRecordingCheckpointUnavailable, err)
	}
	return err
}

// onVerifiedChain calls act while the head of the chain is verified, once a full check says what became
// of a mark that is gone: archived with its month, or cut. act is called with s.mu held.
func (s *AuditService) onVerifiedChain(ctx context.Context, act func() error) error {
	for attempt := 1; ; attempt++ {
		if err := s.watch.refusal(); err != nil {
			return fmt.Errorf("%w: %v", errChainUnverified, err)
		}
		err := func() error {
			s.mu.Lock()
			defer s.mu.Unlock()
			return act()
		}()
		if !errors.Is(err, errMarkLost) && !errors.Is(err, errHeadsUnread) {
			return err
		}
		// The check that runs may have read the chain before what this call met: the second did not.
		if attempt == 3 {
			return fmt.Errorf("%w: %v", errChainUnverified, err)
		}
		if _, err := s.CheckWholeChain(ctx); err != nil {
			return fmt.Errorf("%w: %v", errChainUnverified, err)
		}
	}
}
