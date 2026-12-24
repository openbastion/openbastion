package application_test

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/openbastion/openbastion/services/recording-audit/video-recorder/internal/application"
	"github.com/openbastion/openbastion/services/recording-audit/video-recorder/internal/domain"
)

type typed struct{ actor, kind, request, mode, input string }

var (
	aliceKey    = typed{"u-alice", "requester", "", "", "key"}
	aliceMoves  = typed{"u-alice", "requester", "", "", "pointer"}
	aliceShared = typed{"u-alice", "requester", "tak_1", "shared", "key"}
	adminKey    = typed{"u-admin", "administrator", "tak_1", "shared", "key"}
	adminMoves  = typed{"u-admin", "administrator", "tak_1", "shared", "pointer"}
	releaseAll  = typed{"system:rdp-vnc-proxy", "system", "tak_1", "shared", "release_all"}
)

func recordInputs(t *testing.T, svc *application.RecorderService, sessionID string, inputs ...typed) {
	t.Helper()
	for i, input := range inputs {
		if _, err := svc.RecordVideoEvent(context.Background(), domain.VideoRecordingEvent{
			EventID: fmt.Sprintf("input-%s-%d", sessionID, i+1), SessionID: sessionID, EventType: "screen_input", Protocol: "rdp",
			Source: input.kind, AccountID: "account-1", ActorUserID: input.actor, ActorKind: input.kind, TakeoverRequestID: input.request,
			TakeoverMode: input.mode, InputSequence: uint64(i + 1), InputKind: input.input, InputSHA256: strings.Repeat("a", 64),
		}); err != nil {
			t.Fatal(err)
		}
	}
}

func runsOf(runs []domain.VideoInputRun) string {
	var out []string
	for _, run := range runs {
		out = append(out, fmt.Sprintf("%s/%s/%s/%s %d-%d n%d k%d p%d", run.ActorUserID, run.ActorKind, run.TakeoverRequestID, run.TakeoverMode,
			run.FirstSequence, run.LastSequence, run.Inputs, run.Keys, run.Pointers))
	}
	return strings.Join(out, "\n")
}

// ADR-0206: two authors are never merged, and an author's inputs before, during and after a takeover
// are told apart.
func TestReadVideoAuthors_NeverMergesTwoAuthors(t *testing.T) {
	audit := &auditEmitter{}
	svc := newRecorder(t, &authorization{allowed: true}, audit, newObjectStore())
	recordInputs(t, svc, "s1", aliceKey, aliceMoves, aliceShared, adminKey, adminMoves, aliceShared, releaseAll, aliceKey)
	recordInputs(t, svc, "s2", adminKey)
	if _, err := svc.RecordVideoEvent(context.Background(), domain.VideoRecordingEvent{EventID: "vault", SessionID: "s1", EventType: application.VideoEventSecretInjectionStarted, Protocol: "rdp", Source: "vault", AccountID: "account-1"}); err != nil {
		t.Fatal(err)
	}
	page, err := svc.ReadVideoAuthors(context.Background(), "auditor-1", []string{"auditor"}, "s1", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	want := `u-alice/requester// 1-2 n2 k1 p1
u-alice/requester/tak_1/shared 3-3 n1 k1 p0
u-admin/administrator/tak_1/shared 4-5 n2 k1 p1
u-alice/requester/tak_1/shared 6-6 n1 k1 p0
system:rdp-vnc-proxy/system/tak_1/shared 7-7 n1 k0 p0
u-alice/requester// 8-8 n1 k1 p0`
	if got := runsOf(page.Runs); got != want || page.NextCursor != "" {
		t.Fatalf("runs:\n%s\nwant:\n%s\ncursor %q", got, want, page.NextCursor)
	}
	for _, run := range page.Runs {
		if run.StartedAt.IsZero() || run.EndedAt.Before(run.StartedAt) {
			t.Fatalf("run without its times: %+v", run)
		}
	}
	if len(audit.events) != 1 || audit.events[0].actor != "auditor-1" || audit.events[0].action != application.AuditActionRead || audit.events[0].resourceID != "s1" || audit.details[0]["recording_kind"] != "video_input_authors" {
		t.Fatalf("audit = %+v %+v", audit.events, audit.details)
	}
}

// One difference is enough: another administrator of the same takeover, the same person on either
// side, the next takeover, a change of mode.
func TestReadVideoAuthors_AnyDifferenceStartsARun(t *testing.T) {
	for name, next := range map[string]typed{
		"another person":    {"u-admin-2", "administrator", "tak_1", "shared", "key"},
		"another capacity":  {"u-admin", "requester", "tak_1", "shared", "key"},
		"the next takeover": {"u-admin", "administrator", "tak_2", "shared", "key"},
		"another mode":      {"u-admin", "administrator", "tak_1", "exclusive", "key"},
	} {
		t.Run(name, func(t *testing.T) {
			svc := newRecorder(t, &authorization{allowed: true}, &auditEmitter{}, newObjectStore())
			recordInputs(t, svc, "s1", adminKey, next)
			page, err := svc.ReadVideoAuthors(context.Background(), "auditor-1", []string{"auditor"}, "s1", "", 0)
			if err != nil || len(page.Runs) != 2 {
				t.Fatalf("%s\n%v, want two runs", runsOf(page.Runs), err)
			}
		})
	}
}

// Whatever cuts the pages, their runs put end to end are the recording's, none lost or read twice.
func TestReadVideoAuthors_PagesCoverEveryInputOnce(t *testing.T) {
	inputs := []typed{aliceKey, aliceKey, aliceKey, adminKey, aliceShared, aliceShared, aliceKey}
	for name, bound := range map[string]struct{ limit, scan, pages int }{
		"one run a page":      {1, 100, 4},
		"two inputs a page":   {100, 2, 4},
		"exactly the runs":    {4, 100, 1},
		"exactly the inputs":  {100, 7, 1},
		"one input too short": {100, 6, 2},
	} {
		t.Run(name, func(t *testing.T) {
			audit := &auditEmitter{}
			svc := newRecorder(t, &authorization{allowed: true}, audit, newObjectStore())
			recordInputs(t, svc, "s1", inputs...)
			cursor, next, pages := "", uint64(1), 0
			for {
				page, err := svc.ReadVideoAuthorsScanning(context.Background(), "auditor-1", []string{"auditor"}, "s1", cursor, bound.limit, bound.scan)
				if err != nil {
					t.Fatal(err)
				}
				pages++
				for _, run := range page.Runs {
					if run.FirstSequence != next || run.Inputs != run.LastSequence-run.FirstSequence+1 {
						t.Fatalf("page %d: %+v, want it to start at %d", pages, run, next)
					}
					for n := run.FirstSequence; n <= run.LastSequence; n++ {
						if inputs[n-1].actor != run.ActorUserID || inputs[n-1].request != run.TakeoverRequestID {
							t.Fatalf("input %d attributed to %s", n, run.ActorUserID)
						}
					}
					next = run.LastSequence + 1
				}
				if cursor = page.NextCursor; cursor == "" {
					break
				}
			}
			if next != uint64(len(inputs)+1) || pages != bound.pages || len(audit.events) != pages {
				t.Fatalf("read up to %d in %d pages with %d audit events, want %d pages", next-1, pages, len(audit.events), bound.pages)
			}
		})
	}
}

func TestReadVideoAuthors_RefusesBeforeReading(t *testing.T) {
	other := base64.RawURLEncoding.EncodeToString([]byte(`{"s":"s2","n":1}`))
	zero := base64.RawURLEncoding.EncodeToString([]byte(`{"s":"s1","n":0}`))
	huge := base64.RawURLEncoding.EncodeToString([]byte(`{"s":"s1","n":9223372036854775808}`))
	for name, c := range map[string]struct {
		allowed  bool
		auditErr error
		cursor   string
		limit    int
		want     error
	}{
		"no right to read":         {want: domain.ErrForbidden},
		"audit unavailable":        {allowed: true, auditErr: errors.New("offline"), want: domain.ErrUnavailable},
		"another session's cursor": {allowed: true, cursor: other, want: domain.ErrInvalidSegment},
		"a cursor before any":      {allowed: true, cursor: zero, want: domain.ErrInvalidSegment},
		"a cursor past int64":      {allowed: true, cursor: huge, want: domain.ErrInvalidSegment},
		"a cursor of nothing":      {allowed: true, cursor: "not a cursor", want: domain.ErrInvalidSegment},
		"a cursor too long":        {allowed: true, cursor: strings.Repeat("A", 1025), want: domain.ErrInvalidSegment},
		"too large a page":         {allowed: true, limit: 101, want: domain.ErrInvalidSegment},
	} {
		t.Run(name, func(t *testing.T) {
			svc := newRecorder(t, &authorization{allowed: c.allowed}, &auditEmitter{err: c.auditErr}, newObjectStore())
			recordInputs(t, svc, "s1", aliceKey)
			page, err := svc.ReadVideoAuthors(context.Background(), "u-1", []string{"viewer"}, "s1", c.cursor, c.limit)
			if !errors.Is(err, c.want) || len(page.Runs) != 0 {
				t.Fatalf("%+v, %v, want %v", page, err, c.want)
			}
		})
	}
}

func TestReadVideoMarkers_LeavesOutTheInputs(t *testing.T) {
	audit := &auditEmitter{}
	svc := newRecorder(t, &authorization{allowed: true}, audit, newObjectStore())
	recordInputs(t, svc, "s1", aliceKey, aliceMoves)
	for _, id := range []string{"vault-1", "vault-2"} {
		if _, err := svc.RecordVideoEvent(context.Background(), domain.VideoRecordingEvent{EventID: id, SessionID: "s1", EventType: application.VideoEventSecretInjectionStarted, Protocol: "rdp", Source: "vault", AccountID: "account-1"}); err != nil {
			t.Fatal(err)
		}
	}
	first, err := svc.ReadVideoMarkers(context.Background(), "u-1", []string{"auditor"}, "s1", "", 1)
	if err != nil || len(first.Events) != 1 || first.Events[0].EventID != "vault-1" || first.NextCursor == "" {
		t.Fatalf("%+v, %v", first, err)
	}
	second, err := svc.ReadVideoMarkers(context.Background(), "u-1", []string{"auditor"}, "s1", first.NextCursor, 1)
	if err != nil || len(second.Events) != 1 || second.Events[0].EventID != "vault-2" || second.NextCursor != "" {
		t.Fatalf("%+v, %v", second, err)
	}
	if len(audit.details) != 2 || audit.details[0]["recording_kind"] != "video_markers" {
		t.Fatalf("audit = %+v", audit.details)
	}
	all, err := svc.ReadVideoEvents(context.Background(), "u-1", []string{"auditor"}, "s1", "", 10)
	if err != nil || len(all.Events) != 4 {
		t.Fatalf("unfiltered events = %+v, %v", all, err)
	}
}
