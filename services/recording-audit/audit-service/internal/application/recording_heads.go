package application

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"strconv"

	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/domain"
)

// recordingHeads holds the last proof of every recording the verified chain has carried, archived
// months included (ADR-0248). It is only ever fed with events that were verified; nothing leaves it.
type recordingHeads map[recordingID]recordingHead

type recordingID struct{ kind, session string }

type recordingHead struct {
	sequence int64
	mac      [sha256.Size]byte
	// refused: a proof that cannot be read, or two different ones for the same end.
	refused bool
}

func recordingProof(e *domain.Event) (recordingID, bool) {
	kind := e.Details["recording_kind"]
	return recordingID{kind, e.ResourceID}, e.Action == "recording.checkpoint" && e.ResourceType == "session" &&
		(kind == "command" || kind == "video") && e.Emitter == kind+"-recorder"
}

// add takes the next event of the chain; one that was taken already changes nothing.
func (h recordingHeads) add(e *domain.Event) {
	id, proof := recordingProof(e)
	if !proof {
		return
	}
	sequence, parseErr := strconv.ParseInt(e.Details["last_sequence"], 10, 64)
	mac, decodeErr := hex.DecodeString(e.Details["head_mac"])
	digest, digestErr := hex.DecodeString(e.Details["payload_digest"])
	next := recordingHead{sequence: sequence}
	next.refused = parseErr != nil || decodeErr != nil || digestErr != nil || len(mac) != sha256.Size || len(digest) != sha256.Size ||
		e.Details["checkpoint_version"] != "1" || !checkpointOperationID.MatchString(e.Details["operation_id"])
	copy(next.mac[:], mac)
	h.merge(id, next)
}

func (h recordingHeads) merge(id recordingID, next recordingHead) {
	head, known := h[id]
	switch {
	case !known:
		head = next
	case head.refused || next.refused || next.sequence == head.sequence && next.mac != head.mac:
		head.refused = true
	case next.sequence > head.sequence:
		head = next
	}
	h[id] = head
}

// verify compares the end that a Recorder holds with the last proof.
func (h recordingHeads) verify(id recordingID, sequence int64, mac []byte) error {
	head, known := h[id]
	switch {
	case head.refused:
		return domain.ErrRecordingCheckpointMismatch
	case !known && sequence == 0:
		return nil
	case !known:
		return domain.ErrRecordingCheckpointNotFound
	case head.sequence != sequence || !bytes.Equal(head.mac[:], mac):
		return domain.ErrRecordingCheckpointMismatch
	}
	return nil
}
