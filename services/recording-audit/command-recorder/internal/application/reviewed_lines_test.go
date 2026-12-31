package application

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/recording-audit/command-recorder/internal/domain"
)

// ADR-0228 (c): the ranks that Record returns are those that GetReviewedLines serves.
func TestReviewedLines_AreTheOnesTheRecordingNamed(t *testing.T) {
	svc, _, authz, audit := newAuditedService()
	ctx, now := context.Background(), time.Now()
	n, last, err := svc.Record(ctx, "", []domain.CommandEntry{entry("s1", "one", now), entry("s2", "other", now), entry("s1", "two", now.Add(time.Second))})
	if err != nil || n != 3 || last["s1"] != 2 || last["s2"] != 1 || len(last) != 2 {
		t.Fatalf("%d %v %v", n, last, err)
	}
	if _, last, err = svc.Record(ctx, "", []domain.CommandEntry{entry("s1", "three", now.Add(2*time.Second)), entry("s1", "four", now.Add(3*time.Second))}); err != nil || last["s1"] != 4 {
		t.Fatalf("%v %v", last, err)
	}
	lines, err := svc.GetReviewedLines(ctx, reader, auditor, "s1", "acct", 2, 3)
	if err != nil || !slices.Equal(commandsOf(lines), []string{"two", "three"}) {
		t.Fatalf("%v %v", commandsOf(lines), err)
	}
	if !slices.Equal(authz.resources, []string{"command-review:account:acct"}) || !slices.Equal(authz.actions, []string{"command:review"}) {
		t.Errorf("asked %v %v", authz.resources, authz.actions)
	}
	if want := (auditEvent{reader, "recording.command_reviewed", "session", "s1", true}); len(audit.events) != 1 || audit.events[0] != want {
		t.Errorf("%+v", audit.events)
	}
}

func TestReviewedLines_WhatIsNotServed(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct {
		caller, session, account string
		roles                    []string
		first, last              int
		want                     error
	}{
		"nobody":            {"", "s1", "acct", auditor, 1, 1, domain.ErrForbidden},
		"no right":          {reader, "s1", "acct", []string{"operator"}, 1, 1, domain.ErrForbidden},
		"no account":        {reader, "s1", "", auditor, 1, 1, domain.ErrNotASessionID},
		"no session":        {reader, "", "acct", auditor, 1, 1, domain.ErrNotASessionID},
		"line 0":            {reader, "s1", "acct", auditor, 0, 1, domain.ErrInvalidEntry},
		"out of order":      {reader, "s1", "acct", auditor, 2, 1, domain.ErrInvalidEntry},
		"65 lines":          {reader, "s1", "acct", auditor, 1, 65, domain.ErrInvalidEntry},
		"past the end":      {reader, "s1", "acct", auditor, 1, 2, domain.ErrNoSuchLines},
		"another session's": {reader, "s9", "acct", auditor, 1, 1, domain.ErrNoSuchLines},
	} {
		svc, _, _, audit := newAuditedService()
		if _, _, err := svc.Record(ctx, "", []domain.CommandEntry{entry("s1", "one", time.Now())}); err != nil {
			t.Fatal(err)
		}
		lines, err := svc.GetReviewedLines(ctx, c.caller, c.roles, c.session, c.account, c.first, c.last)
		if !errors.Is(err, c.want) || lines != nil {
			t.Errorf("%s: %v %v, want %v", name, lines, err, c.want)
		}
		if name == "no right" && (len(audit.events) != 1 || audit.events[0].success || audit.events[0].action != AuditActionReviewed) {
			t.Errorf("the refusal is not on the record as one of a review: %+v", audit.events)
		}
	}
}

func TestReviewedLines_WithoutAuthorizationOrAuditNothingIsServed(t *testing.T) {
	svc, _, authz, audit := newAuditedService()
	ctx := context.Background()
	if _, _, err := svc.Record(ctx, "", []domain.CommandEntry{entry("s1", "one", time.Now())}); err != nil {
		t.Fatal(err)
	}
	authz.err = errors.New("no answer")
	if lines, err := svc.GetReviewedLines(ctx, reader, auditor, "s1", "acct", 1, 1); !errors.Is(err, domain.ErrUnavailable) || lines != nil {
		t.Errorf("%v %v", lines, err)
	}
	authz.err, audit.err = nil, errors.New("no answer")
	if lines, err := svc.GetReviewedLines(ctx, reader, auditor, "s1", "acct", 1, 1); !errors.Is(err, domain.ErrUnavailable) || lines != nil {
		t.Errorf("%v %v", lines, err)
	}
}
