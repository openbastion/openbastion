package application

// The archives of the chain, copied off this host and signed before they leave the database
// (ADR-0230 §4 and §11).

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"time"

	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/domain"
)

// archiveCopyTimeout bounds the copy of one archive, 256 MiB at most, and its point.
const archiveCopyTimeout = 15 * time.Minute

// sameArchive: the same events, in the same bytes. When it was made, under which chain key its MAC
// is and how many anchors it covers may differ after a failure.
func sameArchive(a, b *domain.Checkpoint) bool {
	return a.Archive == b.Archive && bytes.Equal(a.SHA256, b.SHA256) && a.Count == b.Count &&
		a.FirstID == b.FirstID && bytes.Equal(a.PrevHash, b.PrevHash) &&
		a.LastID == b.LastID && bytes.Equal(a.LastHash, b.LastHash) && a.LastVersion == b.LastVersion
}

// secureArchive copies the archive of c and signs its point, unless the last one is already it: the
// failure came after. events are the archive's. Nothing is done without remote points.
func (s *AuditService) secureArchive(ctx context.Context, c domain.Checkpoint, events []*domain.Event) error {
	r := s.remote
	if r == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, archiveCopyTimeout)
	defer cancel()
	content, err := s.archive.to.Content(ctx, c.Archive)
	if err != nil {
		return err
	}
	if !bytes.Equal(sha256Of(content), c.SHA256) {
		return fmt.Errorf("archive %s is not the one its checkpoint names", c.Archive)
	}
	if err := r.store.KeepArchive(ctx, c.Archive, content); err != nil {
		return fmt.Errorf("copying it off this host: %w", err)
	}
	r.op.Lock()
	defer r.op.Unlock()
	if err := r.load(ctx); err != nil {
		return err
	}
	if err := r.flush(ctx); err != nil {
		return err
	}
	head, last, _ := r.heads()
	if last != nil && last.Archive.Archive == c.Archive {
		if !sameArchive(last.Archive, &c) {
			return fmt.Errorf("%w: remote checkpoint %d signed another archive %s", domain.ErrRemotePointsDisagree, last.Sequence, c.Archive)
		}
		return nil
	}
	all := head == nil || last != nil && last.Sequence > head.Sequence && last.HeadsArchived
	if !all {
		at := indexOf(events, head.EventID)
		all = at >= 0 && bytes.Equal(events[at].Hash, head.Hash)
	}
	return r.append(ctx, &domain.RemotePoint{EventID: c.LastID, Hash: c.LastHash, At: s.now().UTC().Truncate(time.Microsecond), Archive: &c, HeadsArchived: all})
}

// secureEarlierArchives copies and signs, in order, the archives made while no point was published
// (ADR-0230 §11). All are verified before the first is copied. The oldest ones may be gone, at the
// end of their legal retention; one missing after one that is there is refused.
func (s *AuditService) secureEarlierArchives(ctx context.Context) error {
	r := s.remote
	if r == nil {
		return nil
	}
	r.op.Lock()
	err := r.load(ctx)
	r.op.Unlock()
	if err != nil {
		return refused("%w", err)
	}
	checkpoints, err := s.anchors.Checkpoints(ctx)
	if err != nil {
		return err
	}
	head, last, _ := r.heads()
	next := 0
	if last != nil {
		for next < len(checkpoints) && !sameArchive(&checkpoints[next], last.Archive) {
			next++
		}
		next++ // past it; or past the end, and then only the month being archived can be the one signed
	}
	if next >= len(checkpoints) {
		return nil
	}
	if _, err := s.startOfChain(nil, checkpoints); err != nil {
		return refused("archive checkpoints cannot be verified: %v", err)
	}
	anchors, err := s.anchors.All(ctx)
	if err != nil {
		return err
	}
	lost := false // the event of the last head is nowhere yet
	if lookup, ok := s.store.(EventLookup); ok && head != nil && !(last != nil && last.Sequence > head.Sequence && last.HeadsArchived) {
		hash, err := lookup.HashOf(ctx, head.EventID)
		if err != nil {
			return err
		}
		lost = !bytes.Equal(hash, head.Hash)
	}
	first := -1
	for i := next; i < len(checkpoints); i++ {
		if _, err := s.archive.to.Sum(ctx, checkpoints[i].Archive); last == nil && first < 0 && errors.Is(err, fs.ErrNotExist) {
			continue
		}
		events, err := s.verifyArchive(ctx, s.archive.to, checkpoints, i, anchors)
		if err != nil {
			return err
		}
		if first < 0 {
			first = i
		}
		if lost {
			at := indexOf(events, head.EventID)
			lost = at < 0 || !bytes.Equal(events[at].Hash, head.Hash)
		}
	}
	if lost {
		return refused("%w", pointHolds(head, nil))
	}
	for i := first; i >= 0 && i < len(checkpoints); i++ {
		events, _, err := s.archive.to.Read(ctx, checkpoints[i].Archive)
		if err != nil {
			return err
		}
		if err := s.secureArchive(ctx, checkpoints[i], events); err != nil {
			return refused("securing %s, archived earlier: %w", checkpoints[i].Archive, err)
		}
	}
	return nil
}
