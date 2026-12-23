package application

// The offline verifier of the signed points and of the archives they name (ADR-0230 §8).

import (
	"bytes"
	"context"
	"fmt"

	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/domain"
)

// ArchiveCopies reads the copies of the archives: every version kept under a name.
type ArchiveCopies interface {
	// Find returns the events of the copy of name whose SHA-256 is sum, nil if there is none.
	Find(ctx context.Context, name string, sum []byte) ([]*domain.Event, error)
}

// PointSeries is what VerifyRemotePoints reports of a series that verified.
type PointSeries struct {
	Count       int
	First, Last *domain.RemotePoint
	Archives    []domain.Checkpoint // each one's copy holds the signed bytes
	Archived    int                 // heads whose event is in one of these archives
	Ignored     int                 // objects that are not genuine points: noise, or someone trying
}

// VerifyRemotePoints verifies a series with nothing but the public keys: every number from the first
// present to the last holds one genuine point, each naming the one before; and each archive signed
// is there, with the signed bytes, following the one before. A start other than 1 is what is left
// once the retention of the first points ended: the caller must say it. A missing end cannot be told
// from a series that stops there: the date of the last point is all there is.
//
// With events, the event of each head must also be in the chain, or in an archive, with the hash
// that was signed: that is what betrays a chain rewritten by whoever holds the chain key. It reports
// nothing unless all of it verified.
func VerifyRemotePoints(ctx context.Context, from PointReader, archives ArchiveCopies, keys domain.PointKeys, events EventLookup) (*PointSeries, error) {
	sequences, _, err := from.Sequences(ctx)
	if err != nil {
		return nil, err
	}
	out := &PointSeries{}
	pending := map[string]*domain.RemotePoint{} // the heads whose event no archive read so far holds
	disagree := func(format string, args ...any) error {
		return fmt.Errorf("%w: "+format, append([]any{domain.ErrRemotePointsDisagree}, args...)...)
	}
	for _, n := range sequences {
		p, ignored, _, err := readPoint(ctx, from, keys, n)
		if err != nil {
			return nil, err
		}
		out.Ignored += ignored
		if p == nil {
			continue
		}
		if out.Last != nil && n != out.Last.Sequence+1 {
			return nil, disagree("no genuine checkpoint %d, but there is a checkpoint %d (%d object(s) no public key given vouches for)", out.Last.Sequence+1, n, out.Ignored)
		}
		if out.Last != nil && !bytes.Equal(p.Previous, pointDigest(out.Last)) || out.Last == nil && (n == 1) != (len(p.Previous) == 0) {
			return nil, disagree("checkpoint %d does not follow the one before it", n)
		}
		if p.Archive == nil {
			pending[p.EventID] = p
		} else if err := out.archive(ctx, archives, p, pending, disagree); err != nil {
			return nil, err
		}
		if out.First == nil {
			out.First = p
		}
		out.Last = p
		out.Count++
	}
	if out.Count == 0 {
		return nil, fmt.Errorf("no genuine checkpoint (%d object(s) no public key given vouches for)", out.Ignored)
	}
	if events != nil {
		for _, p := range pending {
			hash, err := events.HashOf(ctx, p.EventID)
			if err != nil {
				return nil, err
			}
			if err := pointHolds(p, hash); err != nil {
				return nil, err
			}
		}
	}
	return out, nil
}

// archive verifies the copy of the archive p names, and takes the heads it holds out of pending.
func (out *PointSeries) archive(ctx context.Context, archives ArchiveCopies, p *domain.RemotePoint, pending map[string]*domain.RemotePoint, disagree func(string, ...any) error) error {
	c := p.Archive
	if n := len(out.Archives); n > 0 && !bytes.Equal(c.PrevHash, out.Archives[n-1].LastHash) {
		return disagree("archive %s of checkpoint %d does not follow archive %s", c.Archive, p.Sequence, out.Archives[n-1].Archive)
	}
	events, err := archives.Find(ctx, c.Archive, c.SHA256)
	if err != nil {
		return err
	}
	if events == nil {
		return disagree("no copy of archive %s holds the bytes checkpoint %d signed", c.Archive, p.Sequence)
	}
	if n := len(events); n != c.Count || events[0].ID != c.FirstID || events[n-1].ID != c.LastID ||
		!bytes.Equal(events[0].PrevHash, c.PrevHash) || !bytes.Equal(events[n-1].Hash, c.LastHash) {
		return disagree("archive %s is not what checkpoint %d says of it", c.Archive, p.Sequence)
	}
	for _, e := range events {
		head := pending[e.ID]
		if head == nil {
			continue
		}
		if err := pointHolds(head, e.Hash); err != nil {
			return err
		}
		delete(pending, e.ID)
		out.Archived++
	}
	if p.HeadsArchived && len(pending) > 0 {
		return disagree("checkpoint %d says that the events of every checkpoint before it are archived: those of %d are not", p.Sequence, len(pending))
	}
	out.Archives = append(out.Archives, *c)
	return nil
}
