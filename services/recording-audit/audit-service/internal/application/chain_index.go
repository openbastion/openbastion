package application

// Reading a part of the chain without verifying all of it (ADR-0249): the index says where to read
// and what must be found there. What is served is always read again, and verified.

import (
	"context"
	"crypto/hmac"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/domain"
)

// blockEvents bounds a block: a read costs the blocks that its period touches.
const blockEvents = 1000

// chainBlock is a run of events that were verified, all of one month: a month that leaves the
// database takes whole blocks with it.
type chainBlock struct {
	firstID, lastID string
	before, hash    []byte // the hash that the block follows, and that of its last event
	version         int    // of its first event
	count           int
	month           time.Time
	min, max        time.Time // a clock may go back: neither is the time of an end
}

// chainIndex is the blocks of the verified chain in the database, up to the mark. It is kept in memory
// only: whoever alters the chain must not be able to alter it.
type chainIndex struct {
	closed []chainBlock // never changed once there: a copy of the slice is enough to read them
	open   chainBlock

	injections injectionIndex
}

// add takes the next event of the verified chain; the last one, taken again, changes nothing.
func (x *chainIndex) add(e *domain.Event) {
	b := &x.open
	if b.count > 0 && b.lastID == e.ID {
		return
	}
	if month := monthOf(e.Timestamp); b.count == 0 || b.count == blockEvents || !b.month.Equal(month) {
		if b.count > 0 {
			x.closed = append(x.closed, *b)
		}
		*b = chainBlock{firstID: e.ID, before: e.PrevHash, version: e.HashVersion, month: month, min: e.Timestamp, max: e.Timestamp}
	}
	b.lastID, b.hash = e.ID, e.Hash
	b.count++
	if e.Timestamp.Before(b.min) {
		b.min = e.Timestamp
	}
	if e.Timestamp.After(b.max) {
		b.max = e.Timestamp
	}
	x.injections.add(e)
}

// startAt forgets the blocks before the one that starts with event id: they were archived.
func (x *chainIndex) startAt(id string) {
	if x.open.firstID == id {
		x.closed = nil
	} else if i := slices.IndexFunc(x.closed, func(b chainBlock) bool { return b.firstID == id }); i > 0 {
		x.closed = slices.Clone(x.closed[i:])
	}
}

func (x *chainIndex) blocks() []chainBlock {
	out := slices.Clone(x.closed)
	if x.open.count > 0 {
		out = append(out, x.open)
	}
	return out
}

// onIndex calls look on the index once what came since is verified too, with s.mu held. A chain that the
// last full check refused gives none.
func (s *AuditService) onIndex(ctx context.Context, look func(*chainIndex)) error {
	return s.onVerifiedChain(ctx, func() error {
		if s.watch.index == nil {
			return errHeadsUnread
		}
		if err := s.catchUp(ctx); err != nil {
			return err
		}
		look(s.watch.index)
		return nil
	})
}

func (s *AuditService) verifiedBlocks(ctx context.Context) (blocks []chainBlock, err error) {
	err = s.onIndex(ctx, func(x *chainIndex) { blocks = x.blocks() })
	return blocks, err
}

func (s *AuditService) verifiedInjections(ctx context.Context) (blocks []chainBlock, places []injectionPlace, err error) {
	err = s.onIndex(ctx, func(x *chainIndex) { blocks, places = x.blocks(), slices.Clone(x.injections.places) })
	return blocks, places, err
}

// touching says whether what goes from first to last, both included, may hold what is looked for.
type touching func(first, last time.Time) bool

func inPeriod(from, to time.Time) touching {
	return func(first, last time.Time) bool { return !last.Before(from) && first.Before(to) }
}

// chainRead counts the events that a read verified and visited.
type chainRead struct{ retained, archived int }

func (r chainRead) coverage() string {
	if r.archived > 0 {
		return "verified_archives_and_retained_chain"
	}
	return "retained_audit_chain"
}

// readPeriod visits, in the order of the chain, every event of each block and of each archive that may
// hold one of [from, to). What it visited may be served only if it returns nil.
func (s *AuditService) readPeriod(ctx context.Context, from, to time.Time, visit func(*domain.Event)) error {
	blocks, err := s.verifiedBlocks(ctx)
	if err != nil {
		return err
	}
	_, err = s.readTouching(ctx, blocks, inPeriod(from, to), visit)
	return err
}

func (s *AuditService) readTouching(ctx context.Context, blocks []chainBlock, touches touching, visit func(*domain.Event)) (read chainRead, err error) {
	err = s.store.Snapshot(ctx, func(chain domain.ChainReader) error {
		left, err := s.archivedSince(ctx, chain, blocks)
		if err != nil {
			return err
		}
		for i := range left.archives {
			month, err := archiveMonth(left.checkpoints[i].Archive)
			if err != nil {
				return err
			}
			if !touches(month, month.AddDate(0, 1, 0).Add(-1)) {
				continue
			}
			events, err := s.readArchive(ctx, left, i)
			if err != nil {
				return err
			}
			read.archived += len(events)
			for _, e := range events {
				visit(e)
			}
		}
		for i := left.blocks; i < len(blocks); i++ {
			if !touches(blocks[i].min, blocks[i].max) {
				continue
			}
			end := i + 1
			for end < len(blocks) && touches(blocks[end].min, blocks[end].max) {
				end++
			}
			if err := s.readBlocks(ctx, chain, blocks, left.blocks, i, end, func(e *domain.Event) {
				read.retained++
				visit(e)
			}); err != nil {
				return err
			}
			i = end
		}
		return nil
	})
	return read, err
}

// readEvent finds one event, whatever its age, and verifies what holds it; nil when the chain, verified
// whole after the request, does not have it.
func (s *AuditService) readEvent(ctx context.Context, id string) (*domain.Event, error) {
	blocks, err := s.verifiedBlocks(ctx)
	if err != nil {
		return nil, err
	}
	var found *domain.Event
	find := func(e *domain.Event) {
		if e.ID == id {
			found = e
		}
	}
	err = s.store.Snapshot(ctx, func(chain domain.ChainReader) error {
		left, err := s.archivedSince(ctx, chain, blocks)
		if err != nil {
			return err
		}
		var claimed *domain.Event // not verified: it only says which block to read
		if err := chain.EventsFromAtMost(ctx, id, 1, func(e *domain.Event) error { claimed = e; return nil }); err != nil {
			return err
		}
		if claimed != nil {
			for i := left.blocks; i < len(blocks) && found == nil; i++ {
				if b := &blocks[i]; claimed.Timestamp.Before(b.min) || claimed.Timestamp.After(b.max) {
					continue
				}
				if err := s.readBlocks(ctx, chain, blocks, left.blocks, i, i+1, find); err != nil {
					return err
				}
			}
			if found == nil {
				return fmt.Errorf("event %s is in the database, and not in the verified chain", id)
			}
			return nil
		}
		for i := left.archives - 1; i >= 0 && found == nil; i-- {
			events, err := s.readArchive(ctx, left, i)
			if err != nil {
				return err
			}
			for _, e := range events {
				find(e)
			}
		}
		return nil
	})
	if err != nil || found != nil {
		return found, err
	}
	// Deleted, or never there: only the whole chain says which, read since. The archives were, above; a
	// cut of the end is what the mark tells.
	if _, err := s.readRetained(ctx, func(*domain.Event) {}); err != nil {
		return nil, err
	}
	_, err = s.verifiedBlocks(ctx)
	return nil, err
}

// readBlocks reads blocks[i:end], one event before when there is one from start on, and one after: a
// row put between two blocks is met too.
func (s *AuditService) readBlocks(ctx context.Context, chain domain.ChainReader, blocks []chainBlock, start, i, end int, visit func(*domain.Event)) error {
	first, last := &blocks[i], &blocks[end-1]
	from, lead, count := first.firstID, 0, 0
	if i > start {
		from, lead = blocks[i-1].lastID, 1
	}
	for _, b := range blocks[i:end] {
		count += b.count
	}
	walk := chainWalk{previous: first.before, version: first.version}
	at := -lead
	err := chain.EventsFromAtMost(ctx, from, lead+count+1, func(e *domain.Event) error {
		defer func() { at++ }()
		if at < 0 {
			return nil
		}
		if err := s.verifyNext(&walk, e); err != nil {
			return err
		}
		if at == count-1 && !hmac.Equal(e.Hash, last.hash) {
			return fmt.Errorf("event %s does not have the hash it was verified with — the chain was rewritten", e.ID)
		}
		if at < count {
			visit(e)
		}
		return nil
	})
	if err != nil {
		return err
	}
	if at < count {
		return fmt.Errorf("%d events after %s, and %d were verified — the chain was cut", max(at, 0), first.firstID, count)
	}
	return nil
}

// leftChain says what of the chain is no longer in the database: the first archives, and the first
// blocks of the index, which those archives hold.
type leftChain struct {
	checkpoints      []domain.Checkpoint
	anchors          []domain.Anchor
	archives, blocks int
}

// archivedSince compares the index with the checkpoints. The database never says that a month is not
// archived: it may only confirm that one of the index is still there, whose blocks are then read.
func (s *AuditService) archivedSince(ctx context.Context, chain domain.ChainReader, blocks []chainBlock) (left leftChain, err error) {
	if s.anchors != nil {
		// A checkpoint is written before its events leave: once this instant is fixed, all those that say
		// what it lacks can be read.
		if len(blocks) > 0 {
			if _, err := chain.HashOf(ctx, blocks[0].firstID); err != nil {
				return left, err
			}
		}
		if left.checkpoints, err = s.anchors.Checkpoints(ctx); err != nil {
			return left, fmt.Errorf("%w: %v", domain.ErrAnchorsUnavailable, err)
		}
		if left.anchors, err = s.anchors.All(ctx); err != nil {
			return left, fmt.Errorf("%w: %v", domain.ErrAnchorsUnavailable, err)
		}
		if _, err := s.startOfChain(nil, left.checkpoints); err != nil {
			return left, refused("archive checkpoints cannot be verified: %v", err)
		}
	} else if s.archive != nil {
		return left, errors.New("archive reader is configured without an anchor/checkpoint source")
	}
	if len(blocks) > 0 && len(blocks[0].before) > 0 && !slices.ContainsFunc(left.checkpoints, func(c domain.Checkpoint) bool {
		return hmac.Equal(c.LastHash, blocks[0].before)
	}) {
		return left, fmt.Errorf("no checkpoint names what event %s follows any more — a checkpoint is missing", blocks[0].firstID)
	}
	for i, c := range left.checkpoints {
		at := slices.IndexFunc(blocks, func(b chainBlock) bool { return b.lastID == c.LastID })
		if at >= 0 {
			if !hmac.Equal(blocks[at].hash, c.LastHash) {
				return left, fmt.Errorf("checkpoint %d (%s): event %s does not have the hash it was archived with — the chain was rewritten", i, c.Archive, c.LastID)
			}
			hash, err := chain.HashOf(ctx, c.LastID)
			if err != nil {
				return left, err
			}
			if hash != nil {
				break
			}
			left.blocks = at + 1
		}
		left.archives = i + 1
	}
	return left, nil
}

func (s *AuditService) readArchive(ctx context.Context, left leftChain, i int) ([]*domain.Event, error) {
	if s.archive == nil || s.archive.to == nil {
		return nil, refused("archive %s is needed but no archive reader is configured", left.checkpoints[i].Archive)
	}
	return s.verifyArchive(ctx, s.archive.to, left.checkpoints, i, left.anchors)
}

// newest keeps the last events of a read in the order of the chain, without holding them all.
type newest[T any] struct {
	keep  int
	total int
	items []T
}

func (n *newest[T]) add(item T) {
	n.total++
	if len(n.items) >= 2*n.keep {
		n.items = append(n.items[:0], n.items[len(n.items)-n.keep:]...)
	}
	n.items = append(n.items, item)
}

// from gives at most count items, the newest first, once skip of them are passed.
func (n *newest[T]) from(skip, count int) []T {
	out := []T{}
	for i := len(n.items) - 1 - skip; i >= 0 && len(out) < count; i-- {
		out = append(out, n.items[i])
	}
	return out
}
