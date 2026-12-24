package application

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"math"

	"github.com/openbastion/openbastion/services/recording-audit/video-recorder/internal/domain"
)

// maxAuthorScan bounds the inputs one page of authors reads: a pointer moves tens of times a
// second, and a session's inputs are not read in one request.
const maxAuthorScan = 100_000

type VideoAuthorPage struct {
	Runs       []domain.VideoInputRun
	NextCursor string
}

type videoAuthorCursor struct {
	SessionID string `json:"s"`
	Sequence  uint64 `json:"n"`
}

// ReadVideoAuthors says who typed and pointed in a session (ADR-0206), as runs of consecutive
// inputs. It is authorized and audited like ReadVideoEvents, page by page.
func (s *RecorderService) ReadVideoAuthors(ctx context.Context, actorID string, roles []string, sessionID, cursor string, limit int) (VideoAuthorPage, error) {
	return s.readVideoAuthors(ctx, actorID, roles, sessionID, cursor, limit, maxAuthorScan)
}

func (s *RecorderService) readVideoAuthors(ctx context.Context, actorID string, roles []string, sessionID, cursor string, limit, maxScan int) (VideoAuthorPage, error) {
	if limit == 0 {
		limit = DefaultVideoEventPageSize
	}
	after, ok := decodeVideoAuthorCursor(sessionID, cursor)
	if err := s.authorizeTimelineRead(ctx, actorID, roles, sessionID, "video_input_authors", limit, ok); err != nil {
		return VideoAuthorPage{}, err
	}
	depCtx, cancel := dependencyContext(ctx)
	defer cancel()
	page := VideoAuthorPage{}
	more, scanned := false, 0
	// One input past the bound tells a page that was cut from a recording that ended.
	err := s.repo.ScanVideoInputs(depCtx, sessionID, after, maxScan+1, func(input domain.VideoRecordingEvent) bool {
		if scanned == maxScan {
			more = true
			return false
		}
		scanned++
		if n := len(page.Runs); n == 0 || !sameAuthor(page.Runs[n-1], input) {
			if n == limit {
				more = true
				return false
			}
			page.Runs = append(page.Runs, domain.VideoInputRun{
				ActorUserID: input.ActorUserID, ActorKind: input.ActorKind,
				TakeoverRequestID: input.TakeoverRequestID, TakeoverMode: input.TakeoverMode,
				FirstSequence: input.InputSequence, StartedAt: input.OccurredAt,
			})
		}
		run := &page.Runs[len(page.Runs)-1]
		run.LastSequence, run.EndedAt = input.InputSequence, input.OccurredAt
		run.Inputs++
		switch input.InputKind {
		case "key":
			run.Keys++
		case "pointer":
			run.Pointers++
		}
		return true
	})
	if err != nil {
		return VideoAuthorPage{}, err
	}
	if more {
		value, _ := json.Marshal(videoAuthorCursor{SessionID: sessionID, Sequence: page.Runs[len(page.Runs)-1].LastSequence})
		page.NextCursor = base64.RawURLEncoding.EncodeToString(value)
	}
	return page, nil
}

func sameAuthor(run domain.VideoInputRun, input domain.VideoRecordingEvent) bool {
	return run.ActorUserID == input.ActorUserID && run.ActorKind == input.ActorKind &&
		run.TakeoverRequestID == input.TakeoverRequestID && run.TakeoverMode == input.TakeoverMode
}

func decodeVideoAuthorCursor(sessionID, cursor string) (uint64, bool) {
	if cursor == "" {
		return 0, true
	}
	if len(cursor) > maxVideoEventCursorBytes {
		return 0, false
	}
	data, err := base64.RawURLEncoding.DecodeString(cursor)
	if err != nil {
		return 0, false
	}
	var value videoAuthorCursor
	if json.Unmarshal(data, &value) != nil || value.SessionID != sessionID || value.Sequence == 0 || value.Sequence > math.MaxInt64 {
		return 0, false
	}
	return value.Sequence, true
}
