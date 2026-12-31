package application

// Every event of the chain, verified, as reads did before ADR-0249: what they are compared with.

import (
	"context"
	"fmt"

	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/domain"
)

// verifiedRetainedChain is one read of the retained chain, verified as read: what a projection
// counts is exactly what was verified, not a second read that may hold events appended since.
type verifiedRetainedChain struct {
	events      []*domain.Event
	anchors     []domain.Anchor
	checkpoints []domain.Checkpoint
}

func (s *AuditService) verifiedRetained(ctx context.Context) (*verifiedRetainedChain, error) {
	var events []*domain.Event
	read, err := s.readRetained(ctx, func(e *domain.Event) { events = append(events, e) })
	if err != nil {
		return nil, err
	}
	return &verifiedRetainedChain{events: events, anchors: read.anchors, checkpoints: read.checkpoints}, nil
}

// verifiedHistory is the whole history a projection may count: every archived event, read back
// and verified against its checkpoint and anchors (ADR-0032), then the retained chain, verified
// in the same read. Anything that cannot be verified is a refusal, never a shorter history
// (ADR-0112 §5 and §7).
func (s *AuditService) verifiedHistory(ctx context.Context) (all []*domain.Event, retained, archived int, err error) {
	chain, err := s.verifiedRetained(ctx)
	if err != nil {
		return nil, 0, 0, fmt.Errorf("verify audit chain: %w", err)
	}
	var archivedEvents []*domain.Event
	if s.anchors != nil {
		archivedEvents, archived, err = s.readVerifiedArchives(ctx, chain.checkpoints, chain.anchors)
		if err != nil {
			return nil, 0, 0, err
		}
	} else if s.archive != nil {
		return nil, 0, 0, fmt.Errorf("archive reader is configured without an anchor/checkpoint source")
	}
	all = make([]*domain.Event, 0, len(archivedEvents)+len(chain.events))
	all = append(all, archivedEvents...)
	all = append(all, chain.events...)
	return all, len(chain.events), archived, nil
}

// readVerifiedArchives loads every checkpointed archive and verifies each one as
// verifyArchive does (ADR-0032, ADR-0192): exact bytes, event count, boundary metadata, hash
// chain, key ownership, month, and the anchors it covers. It is read-only: neither archives nor
// checkpoints are repaired or rewritten.
func (s *AuditService) readVerifiedArchives(ctx context.Context, checkpoints []domain.Checkpoint, anchors []domain.Anchor) ([]*domain.Event, int, error) {
	var archivedEvents []*domain.Event
	err := s.eachVerifiedArchive(ctx, checkpoints, anchors, func(events []*domain.Event) {
		archivedEvents = append(archivedEvents, events...)
	})
	if err != nil {
		return nil, 0, err
	}
	return archivedEvents, len(archivedEvents), nil
}
