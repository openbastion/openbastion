package application

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strconv"

	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/domain"
)

var (
	checkpointOperationID = regexp.MustCompile(`^[a-zA-Z0-9._:-]{1,128}$`)
)

type RecordingCheckpoint struct {
	Version       int
	RecordingKind string
	OperationID   string
	SessionID     string
	LastSequence  int64
	HeadMAC       []byte
}

type RecordingCheckpointStore interface {
	AppendRecordingCheckpoint(ctx context.Context, event *domain.Event, operationID string, payloadDigest []byte) (eventID string, inserted bool, err error)
}

// EmitRecordingCheckpoint stores a signed audit event exactly once per operation id. The
// operation's canonical payload digest is bound to the id; reusing the id for different proof
// material is a conflict, never a second event or a silent success.
func (s *AuditService) EmitRecordingCheckpoint(ctx context.Context, emitter string, checkpoint RecordingCheckpoint) (string, error) {
	if checkpoint.Version != 1 || (checkpoint.RecordingKind != "command" && checkpoint.RecordingKind != "video") || !checkpointOperationID.MatchString(checkpoint.OperationID) ||
		checkpoint.LastSequence < 1 || len(checkpoint.HeadMAC) != sha256.Size ||
		validate("", "recording.checkpoint", "session", checkpoint.SessionID) != nil {
		return "", fmt.Errorf("%w: invalid recording checkpoint", domain.ErrInvalidEvent)
	}
	if err := checkEmitter(emitter); err != nil {
		return "", err
	}
	if (checkpoint.RecordingKind == "command" && emitter != "command-recorder") || (checkpoint.RecordingKind == "video" && emitter != "video-recorder") {
		return "", fmt.Errorf("%w: emitter is not authorized for this recording kind", domain.ErrInvalidEvent)
	}
	var framed [8]byte
	h := sha256.New()
	h.Write([]byte("openbastion/recording-checkpoint/v1\x00"))
	for _, value := range [][]byte{[]byte(fmt.Sprint(checkpoint.Version)), []byte(checkpoint.RecordingKind), []byte(checkpoint.OperationID), []byte(checkpoint.SessionID), []byte(fmt.Sprint(checkpoint.LastSequence)), checkpoint.HeadMAC} {
		binary.BigEndian.PutUint64(framed[:], uint64(len(value)))
		h.Write(framed[:])
		h.Write(value)
	}
	digest := h.Sum(nil)
	details := map[string]string{
		"checkpoint_version": "1",
		"recording_kind":     checkpoint.RecordingKind,
		"operation_id":       checkpoint.OperationID,
		"last_sequence":      fmt.Sprint(checkpoint.LastSequence),
		"head_mac":           hex.EncodeToString(checkpoint.HeadMAC),
		"payload_digest":     hex.EncodeToString(digest),
	}
	store, ok := s.store.(RecordingCheckpointStore)
	if !ok {
		return "", domain.ErrRecordingCheckpointUnavailable
	}
	var eventID string
	var inserted bool
	err := s.provenHead(ctx, func() error {
		event, err := s.extendChain(ctx, emitter, "", "recording.checkpoint", "session", checkpoint.SessionID, details, true, func(e *domain.Event) (err error) {
			// Never issue a new external proof on top of an audit history that cannot itself be
			// verified: everything up to the event this one is signed on (ADR-0248).
			if err := s.catchUp(ctx); errors.Is(err, errMarkLost) {
				return err
			} else if err != nil {
				return fmt.Errorf("%w: %v", domain.ErrRecordingCheckpointUnavailable, err)
			}
			if !bytes.Equal(e.PrevHash, s.watch.mark.hash) {
				return domain.ErrChainHeadMoved
			}
			eventID, inserted, err = store.AppendRecordingCheckpoint(ctx, e, checkpoint.OperationID, digest)
			return err
		})
		if err != nil || !inserted {
			return err
		}
		tip := *event
		s.tip = &tip
		s.watch.mark = &chainMark{id: event.ID, hash: event.Hash}
		return nil
	})
	if err != nil {
		return "", err
	}
	if inserted {
		return eventID, nil
	}
	if err := s.verifyCheckpointReceipt(ctx, eventID, emitter, checkpoint, digest); err != nil {
		// The idempotency projection is not itself the trust root. A retry is acknowledged only
		// when its receipt is still present in the verified signed/archived audit history.
		return "", err
	}
	return eventID, nil
}

func (s *AuditService) verifyCheckpointReceipt(ctx context.Context, eventID, emitter string, checkpoint RecordingCheckpoint, digest []byte) error {
	unavailable := fmt.Errorf("%w: cannot verify checkpoint idempotency receipt", domain.ErrRecordingCheckpointUnavailable)
	store, ok := s.store.(EventRequestStore)
	if !ok {
		return unavailable
	}
	event, err := store.DetectionSource(ctx, eventID)
	if err != nil {
		return unavailable
	}
	events := []*domain.Event{event}
	if event != nil {
		// Its own signature, as for an event sent again (ADR-0247): only the key makes one.
		if err := s.verifyEvents(events, event.PrevHash, event.HashVersion); err != nil {
			return domain.ErrRecordingCheckpointConflict
		}
	} else if events, _, _, err = s.verifiedHistory(ctx); err != nil { // it left with its month
		return unavailable
	}
	for _, event := range events {
		if event.ID != eventID {
			continue
		}
		details := event.Details
		if event.Action != "recording.checkpoint" || event.ResourceType != "session" || event.ResourceID != checkpoint.SessionID ||
			event.Emitter != emitter || details["checkpoint_version"] != "1" || details["recording_kind"] != checkpoint.RecordingKind ||
			details["operation_id"] != checkpoint.OperationID || details["last_sequence"] != fmt.Sprint(checkpoint.LastSequence) ||
			details["head_mac"] != hex.EncodeToString(checkpoint.HeadMAC) || details["payload_digest"] != hex.EncodeToString(digest) {
			return domain.ErrRecordingCheckpointConflict
		}
		return nil
	}
	return domain.ErrRecordingCheckpointConflict
}

// VerifyRecordingCheckpoint refuses replay unless the supplied local chain head matches the
// highest externally committed checkpoint in the verified retained + archived audit history.
func (s *AuditService) VerifyRecordingCheckpoint(ctx context.Context, emitter, recordingKind, sessionID string, lastSequence int64, headMAC []byte) error {
	if (recordingKind != "command" && recordingKind != "video") || sessionID == "" || lastSequence < 0 || len(headMAC) != sha256.Size {
		return domain.ErrInvalidEvent
	}
	if err := checkEmitter(emitter); err != nil {
		return err
	}
	if (recordingKind == "command" && emitter != "command-recorder") || (recordingKind == "video" && emitter != "video-recorder") {
		return domain.ErrInvalidEvent
	}
	if lastSequence == 0 {
		if !bytes.Equal(headMAC, make([]byte, sha256.Size)) {
			return domain.ErrRecordingCheckpointMismatch
		}
	}
	all, _, _, err := s.verifiedHistory(ctx)
	if err != nil {
		return fmt.Errorf("%w: audit history cannot be verified", domain.ErrRecordingCheckpointUnavailable)
	}
	var highest int64
	var highestMAC []byte
	expectedEmitter := recordingKind + "-recorder"
	for _, event := range all {
		if event.Action != "recording.checkpoint" || event.ResourceType != "session" || event.ResourceID != sessionID || event.Details["recording_kind"] != recordingKind || event.Emitter != expectedEmitter {
			continue
		}
		sequence, parseErr := strconv.ParseInt(event.Details["last_sequence"], 10, 64)
		mac, decodeErr := hex.DecodeString(event.Details["head_mac"])
		digest, digestErr := hex.DecodeString(event.Details["payload_digest"])
		if parseErr != nil || decodeErr != nil || digestErr != nil || len(mac) != sha256.Size || len(digest) != sha256.Size ||
			event.Details["checkpoint_version"] != "1" || !checkpointOperationID.MatchString(event.Details["operation_id"]) {
			return domain.ErrRecordingCheckpointMismatch
		}
		if sequence > highest {
			highest, highestMAC = sequence, mac
		} else if sequence == highest && highest != 0 && !bytes.Equal(highestMAC, mac) {
			return domain.ErrRecordingCheckpointMismatch
		}
	}
	if lastSequence == 0 && highest == 0 {
		return nil
	}
	if highest == 0 {
		return domain.ErrRecordingCheckpointNotFound
	}
	if highest != lastSequence || !bytes.Equal(highestMAC, headMAC) {
		return domain.ErrRecordingCheckpointMismatch
	}
	return nil
}
