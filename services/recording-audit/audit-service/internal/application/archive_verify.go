package application

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"fmt"
	"time"

	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/domain"
)

// ArchiveReader reads an archive back, with the SHA-256 of its bytes on disk. The service's
// Archiver is one; the offline verifier (ADR-0192) needs nothing more.
type ArchiveReader interface {
	Read(ctx context.Context, name string) ([]*domain.Event, []byte, error)
}

// verifyArchive verifies the archive of checkpoints[i] alone, against its checkpoint and the
// checkpoint before it (ADR-0032 §10): its exact bytes, its event count and boundaries, its
// calendar month, its hash chain from the previous checkpoint's last hash, under keys this
// process holds, and the anchors it covers — anchors[prev.AnchorsCovered:c.AnchorsCovered] are
// genuine, each names an event of this archive with the hash it was anchored with, in the
// chain's order, and the next anchor does not name one of its events. The checkpoint series
// itself (MACs, and each checkpoint's prev_hash the last hash of the one before) must already
// have been verified by startOfChain: the archive's first prev_hash is then checked against its
// own checkpoint only. Read-only.
//
// It needs only the checkpoint before, never the archive before: an archive whose predecessors
// were destroyed at the end of their legal retention still verifies.
func (s *AuditService) verifyArchive(ctx context.Context, from ArchiveReader, checkpoints []domain.Checkpoint, i int, anchors []domain.Anchor) ([]*domain.Event, error) {
	checkpoint := checkpoints[i]
	var prev domain.Checkpoint
	previousVersion := domain.HashV1
	if i > 0 {
		prev = checkpoints[i-1]
		previousVersion = prev.LastVersion
	}
	if checkpoint.Count <= 0 || len(checkpoint.SHA256) != sha256.Size || checkpoint.FirstID == "" || checkpoint.LastID == "" ||
		checkpoint.LastVersion < domain.HashV1 || checkpoint.LastVersion > domain.HashV4 || checkpoint.At.IsZero() {
		return nil, refused("checkpoint %d (%s) has invalid boundary metadata", i, checkpoint.Archive)
	}
	if checkpoint.AnchorsCovered < prev.AnchorsCovered || checkpoint.AnchorsCovered > len(anchors) {
		return nil, refused("checkpoint %d (%s) has an invalid anchor coverage count", i, checkpoint.Archive)
	}
	events, sum, err := from.Read(ctx, checkpoint.Archive)
	if err != nil {
		return nil, refused("archive %s cannot be read: %v", checkpoint.Archive, err)
	}
	if !hmac.Equal(sum, checkpoint.SHA256) {
		return nil, refused("archive %s does not match its checkpoint SHA-256", checkpoint.Archive)
	}
	if len(events) != checkpoint.Count {
		return nil, refused("archive %s contains %d events, checkpoint declares %d", checkpoint.Archive, len(events), checkpoint.Count)
	}
	first, last := events[0], events[len(events)-1]
	if first.ID != checkpoint.FirstID || last.ID != checkpoint.LastID ||
		!hmac.Equal(first.PrevHash, checkpoint.PrevHash) || !hmac.Equal(last.Hash, checkpoint.LastHash) ||
		last.HashVersion != checkpoint.LastVersion {
		return nil, refused("archive %s does not match its checkpoint boundary", checkpoint.Archive)
	}
	month := monthOf(first.Timestamp)
	if i > 0 {
		// The month of the archive before is in its name, which its checkpoint's MAC covers:
		// the order of months holds without reading that archive.
		if before, err := archiveMonth(prev.Archive); err != nil || !month.After(before) {
			return nil, refused("archive %s is not after the preceding archive month", checkpoint.Archive)
		}
	}
	if checkpoint.At.Before(last.Timestamp) {
		return nil, refused("checkpoint %s predates its last archived event", checkpoint.Archive)
	}
	if checkpoint.Archive != fmt.Sprintf("audit-%04d-%02d.jsonl", month.Year(), int(month.Month())) {
		return nil, refused("archive %s does not match its events' calendar month", checkpoint.Archive)
	}
	position := make(map[string]int, len(events))
	for j, event := range events {
		if monthOf(event.Timestamp) != month {
			return nil, refused("archive %s contains an event from another month", checkpoint.Archive)
		}
		if _, duplicate := position[event.ID]; duplicate {
			return nil, refused("archive %s repeats event %s", checkpoint.Archive, event.ID)
		}
		position[event.ID] = j
	}
	if err := s.verifyEvents(events, prev.LastHash, previousVersion); err != nil {
		return nil, refused("archive %s has an invalid event chain: %v", checkpoint.Archive, err)
	}
	lastAt := -1
	for k := prev.AnchorsCovered; k < checkpoint.AnchorsCovered; k++ {
		a := anchors[k]
		key, held := s.keys.keys[a.KeyID]
		if !held || !hmac.Equal(anchorMAC(key, a), a.MAC) {
			return nil, refused("archive %s: anchor %d is not genuine under a chain key this process holds", checkpoint.Archive, k)
		}
		at, in := position[a.EventID]
		if !in {
			return nil, refused("checkpoint %d (%s) anchor coverage is inconsistent with archived events", i, checkpoint.Archive)
		}
		if !hmac.Equal(events[at].Hash, a.Hash) {
			return nil, refused("archive %s: anchor %d: event %s does not have the hash it was anchored with — the archive was rewritten", checkpoint.Archive, k, a.EventID)
		}
		if at < lastAt {
			return nil, refused("archive %s: anchor %d names an event before the event of an earlier anchor", checkpoint.Archive, k)
		}
		lastAt = at
	}
	if next := checkpoint.AnchorsCovered; next < len(anchors) {
		if _, in := position[anchors[next].EventID]; in {
			return nil, refused("checkpoint %d (%s) anchor coverage is inconsistent with archived events", i, checkpoint.Archive)
		}
	}
	return events, nil
}

// archiveMonth is the month that the name of an archive says.
func archiveMonth(name string) (time.Time, error) {
	var y, m int
	if _, err := fmt.Sscanf(name, "audit-%04d-%02d.jsonl", &y, &m); err != nil {
		return time.Time{}, refused("archive %q does not name a month: %v", name, err)
	}
	return time.Date(y, time.Month(m), 1, 0, 0, 0, 0, time.UTC), nil
}

// VerifiedArchive is what the offline verifier reports for an archive that verified.
type VerifiedArchive struct {
	Archive         string
	Count           int
	FirstID, LastID string
	SHA256          []byte
}

// VerifyArchivesOffline is the offline verifier of ADR-0192 (ADR-0032 §10): with only the chain
// keys, the anchor file and the archives — no database, no network — it verifies the checkpoint
// series (each genuine, each following the one before), then each archive named by a checkpoint
// as verifyArchive does: every one when only is empty, otherwise the archive named only. An
// error is a refusal: nothing is reported as verified unless all of it is. Read-only.
func (s *AuditService) VerifyArchivesOffline(ctx context.Context, from ArchiveReader, anchors []domain.Anchor, checkpoints []domain.Checkpoint, only string) ([]VerifiedArchive, error) {
	if len(checkpoints) == 0 {
		return nil, refused("the anchor file holds no checkpoint: nothing was archived, or this is not the anchor file of the archives")
	}
	if _, err := s.startOfChain(nil, checkpoints); err != nil {
		return nil, refused("archive checkpoints cannot be verified: %v", err)
	}
	var out []VerifiedArchive
	for i, c := range checkpoints {
		if only != "" && c.Archive != only {
			continue
		}
		if _, err := s.verifyArchive(ctx, from, checkpoints, i, anchors); err != nil {
			return nil, err
		}
		out = append(out, VerifiedArchive{Archive: c.Archive, Count: c.Count, FirstID: c.FirstID, LastID: c.LastID, SHA256: c.SHA256})
	}
	if only != "" && len(out) == 0 {
		return nil, refused("no checkpoint names archive %s: it cannot be vouched for", only)
	}
	return out, nil
}
