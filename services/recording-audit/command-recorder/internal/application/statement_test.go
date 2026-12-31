package application

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/recording-audit/command-recorder/internal/domain"
)

// ADR-0237 §9: a statement is recorded as it is run, or refused; the lines of a shell are still repaired.
func TestRecord_AStatementIsKeptWordForWord_OrRefused(t *testing.T) {
	svc, _, _ := newService()
	ctx, at := context.Background(), time.Date(2026, 12, 26, 10, 0, 0, 123456789, time.UTC)
	text := "  SELECT 'é\t<b>' -- fin\n" + strings.Repeat("x", 3*MaxCommandBytes)
	statement := domain.CommandEntry{SessionID: "s1", Timestamp: at, Kind: domain.KindStatement, Statement: 1, Command: text}
	outcome := domain.CommandEntry{SessionID: "s1", Timestamp: at, Kind: domain.KindOutcome, Statement: 1,
		Outcome: &domain.Outcome{State: domain.OutcomeError, Duration: 12 * time.Millisecond, Rows: 3, Code: "42P01"}}
	if _, seq, err := svc.Record(ctx, "", []domain.CommandEntry{statement, outcome}); err != nil || seq["s1"] != 2 {
		t.Fatalf("%v %v", seq, err)
	}
	got, _, err := svc.GetRecording(ctx, "ann", []string{"auditor"}, "s1", 1, 10)
	if err != nil || len(got) != 2 || got[0].Command != text || got[0].Kind != "statement" || got[0].Statement != 1 ||
		got[1].Kind != "outcome" || got[1].Command != "" || *got[1].Outcome != *outcome.Outcome || !got[0].Timestamp.Equal(at.Truncate(time.Microsecond)) {
		t.Fatalf("%+v %v", got, err)
	}

	for name, change := range map[string]func(s, o *domain.CommandEntry){
		"an unknown kind":           func(s, _ *domain.CommandEntry) { s.Kind = "result" },
		"no number":                 func(s, _ *domain.CommandEntry) { s.Statement = 0 },
		"no text":                   func(s, _ *domain.CommandEntry) { s.Command = " \n" },
		"too long":                  func(s, _ *domain.CommandEntry) { s.Command = strings.Repeat("x", domain.MaxStatementBytes+1) },
		"not UTF-8":                 func(s, _ *domain.CommandEntry) { s.Command = "SELECT '\xff'" },
		"a zero byte":               func(s, _ *domain.CommandEntry) { s.Command = "SELECT 1\x00" },
		"a statement that ended":    func(s, o *domain.CommandEntry) { s.Outcome = o.Outcome },
		"an outcome without one":    func(_, o *domain.CommandEntry) { o.Outcome = nil },
		"an outcome with a text":    func(_, o *domain.CommandEntry) { o.Command = "duplicate key (ann@example.org)" },
		"an unknown state":          func(_, o *domain.CommandEntry) { o.Outcome = &domain.Outcome{State: "fine"} },
		"a code that is a sentence": func(_, o *domain.CommandEntry) { o.Outcome = &domain.Outcome{State: "error", Code: "key (ann)"} },
		"a long code": func(_, o *domain.CommandEntry) {
			o.Outcome = &domain.Outcome{State: "error", Code: strings.Repeat("a", 65)}
		},
		"a negative count":    func(_, o *domain.CommandEntry) { o.Outcome = &domain.Outcome{State: "ok", Rows: -1} },
		"a negative duration": func(_, o *domain.CommandEntry) { o.Outcome = &domain.Outcome{State: "ok", Duration: -1} },
	} {
		s, o := statement, outcome
		s.SessionID, o.SessionID = "s2", "s2"
		change(&s, &o)
		if _, _, err := svc.Record(ctx, "", []domain.CommandEntry{s, o}); !errors.Is(err, domain.ErrInvalidEntry) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, total, _ := svc.GetRecording(ctx, "ann", []string{"auditor"}, "s2", 1, 10); total != 0 {
		t.Errorf("%d entries of a refused batch", total)
	}
	s := statement
	s.SessionID, s.Command = "s3", strings.Repeat("x", domain.MaxStatementBytes)
	if _, _, err := svc.Record(ctx, "", []domain.CommandEntry{s}); err != nil {
		t.Errorf("the longest statement: %v", err)
	}
	// A shell cannot type what a database session records.
	line := domain.CommandEntry{SessionID: "s4", Timestamp: at, Command: "\x00{\"kind\":\"outcome\",\"statement\":1,\"state\":\"ok\"}"}
	if _, _, err := svc.Record(ctx, "", []domain.CommandEntry{line}); err != nil {
		t.Fatal(err)
	}
	if got, _, _ := svc.GetRecording(ctx, "ann", []string{"auditor"}, "s4", 1, 10); got[0].Kind != "" || strings.ContainsRune(got[0].Command, 0) {
		t.Errorf("a line passes for an outcome: %+v", got[0])
	}
}

func TestSearch_FindsAStatement_AndShowsItsBeginning(t *testing.T) {
	w := newSearchWorld(t)
	ctx := context.Background()
	long := "SELECT * FROM salaries " + strings.Repeat("é", MaxCommandBytes)
	if err := w.store.AppendBatch(ctx, []domain.CommandEntry{
		{SessionID: "db", Timestamp: time.Now(), Kind: domain.KindStatement, Statement: 1, Command: long},
		{SessionID: "db", Timestamp: time.Now(), Kind: domain.KindOutcome, Statement: 1, Outcome: &domain.Outcome{State: "ok"}},
	}); err != nil {
		t.Fatal(err)
	}
	w.authz.allow["db"] = true
	got, err := w.svc.Search(ctx, "ann", []string{"auditor"}, "from SALARIES", time.Now().Add(-time.Hour), time.Now().Add(time.Hour))
	if err != nil || len(got.Sessions) != 1 || len(got.Sessions[0].Hits) != 1 {
		t.Fatalf("%+v %v", got, err)
	}
	if hit := got.Sessions[0].Hits[0].Command; len(hit) > MaxCommandBytes || len(hit) < MaxCommandBytes-1 || !strings.HasPrefix(long, hit) {
		t.Errorf("a hit of %d bytes", len(hit))
	}
}
