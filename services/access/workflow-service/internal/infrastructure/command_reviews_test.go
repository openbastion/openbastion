package infrastructure_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/workflow-service/internal/domain"
	"github.com/openbastion/openbastion/services/access/workflow-service/internal/infrastructure"
)

type reviewStore interface {
	domain.ApprovalRepository
	domain.AuditOutboxRepository
}

// Both stores hold the review of a command line to the same rules (ADR-0228 (c)).
func eachStore(t *testing.T, f func(t *testing.T, store reviewStore)) {
	t.Run("memory", func(t *testing.T) { f(t, infrastructure.NewMemoryStore()) })
	t.Run("postgres", func(t *testing.T) { f(t, isolatedStore(t)) })
}

func review(id, session string, now time.Time) domain.CreateApprovalInput {
	return domain.CreateApprovalInput{RequestID: id, ResourceType: "command", ResourceID: id, IdempotencyKey: id, RequesterUserID: "user_holder", InitiatorUserID: "user_launcher",
		AccountID: "acct", DecisionExpiresAt: now.Add(time.Minute),
		Command: &domain.CommandReview{SessionID: session, Rule: 2, Program: "reboot", FirstSequence: 3, LastSequence: 5}}
}

func reviewEvent(id string) domain.AuditOutboxEvent {
	return domain.AuditOutboxEvent{ID: id, Action: "workflow.test", ResourceType: "command", ResourceID: id, Details: map[string]string{}, Success: true}
}

func TestCommandReview_IsStoredOncePerSessionAndConsumedOnce(t *testing.T) {
	eachStore(t, func(t *testing.T, store reviewStore) {
		ctx, now := context.Background(), time.Now().UTC().Truncate(time.Microsecond)
		create := func(in domain.CreateApprovalInput, hash string) (*domain.ApprovalRequest, bool, error) {
			return store.CreateCommandReview(ctx, in, sha256.Sum256([]byte(hash)), now, reviewEvent("event_"+in.RequestID+hash))
		}
		created, inserted, err := create(review("rev_1", "sess_1", now), "a")
		if err != nil || !inserted || created.ApproverUserID != "" || created.Status != domain.ApprovalPending {
			t.Fatalf("%+v %v %v", created, inserted, err)
		}
		got, err := store.GetApprovalRequest(ctx, "rev_1")
		if err != nil || got.Command == nil || *got.Command != *review("", "sess_1", now).Command || got.InitiatorUserID != "user_launcher" || got.ConsumedAt != nil {
			t.Fatalf("%+v %v", got, err)
		}
		if _, inserted, err := create(review("rev_1", "sess_1", now), "a"); err != nil || inserted {
			t.Fatalf("the same request again: %v %v", inserted, err)
		}
		if _, _, err := create(review("rev_1", "sess_1", now), "b"); !errors.Is(err, domain.ErrIdempotencyConflict) {
			t.Fatalf("another request under the same id: %v", err)
		}
		if _, _, err := create(review("rev_2", "sess_1", now), "a"); !errors.Is(err, domain.ErrConflict) {
			t.Fatalf("a second line waiting in the same session: %v", err)
		}
		if _, _, err := create(review("rev_3", "sess_2", now), "a"); err != nil {
			t.Fatal(err)
		}

		// Neither party is shown it, nor is the list of the sessions.
		for user, want := range map[string]int{"user_other": 2, "user_holder": 0, "user_launcher": 0} {
			if page, err := store.ListPendingCommandReviews(ctx, user, 10, now); err != nil || len(page.Items) != want || page.Truncated {
				t.Errorf("%s: %+v %v, want %d", user, page, err, want)
			}
		}
		if page, err := store.ListPendingCommandReviews(ctx, "user_other", 1, now); err != nil || len(page.Items) != 1 || !page.Truncated {
			t.Errorf("a list cut short does not say so: %+v %v", page, err)
		}
		if page, err := store.ListPendingCommandReviews(ctx, "user_other", 10, now.Add(time.Minute)); err != nil || len(page.Items) != 0 {
			t.Errorf("past the deadline: %+v %v", page, err)
		}
		if page, err := store.ListPendingApprovals(ctx, "user_other", 1, 10, now); err != nil || len(page.Items) != 0 {
			t.Errorf("%+v %v", page, err)
		}

		consume := func(id string, at time.Time, event string) error {
			_, err := store.ConsumeCommandReview(ctx, id, at, reviewEvent(event))
			return err
		}
		if err := consume("rev_1", now, "c0"); !errors.Is(err, domain.ErrConflict) {
			t.Fatalf("consumed before it was approved: %v", err)
		}
		if _, _, err := store.DecideApprovalRequest(ctx, "rev_3", 1, domain.ApprovalRejected, "user_other", "", now, reviewEvent("d3")); err != nil {
			t.Fatal(err)
		}
		if err := consume("rev_3", now, "c3"); !errors.Is(err, domain.ErrConflict) {
			t.Fatalf("consumed after a refusal: %v", err)
		}
		if _, _, err := store.DecideApprovalRequest(ctx, "rev_1", 1, domain.ApprovalApproved, "user_other", "", now, reviewEvent("d1")); err != nil {
			t.Fatal(err)
		}
		if err := consume("rev_1", now.Add(time.Minute), "c1"); !errors.Is(err, domain.ErrConflict) {
			t.Fatalf("consumed at its deadline: %v", err)
		}
		var wg sync.WaitGroup
		results := make(chan error, 8)
		for i := range 8 {
			wg.Add(1)
			go func() { defer wg.Done(); results <- consume("rev_1", now, fmt.Sprintf("race_%d", i)) }()
		}
		wg.Wait()
		close(results)
		used := 0
		for err := range results {
			if err == nil {
				used++
			} else if !errors.Is(err, domain.ErrConflict) {
				t.Errorf("a losing consumption: %v", err)
			}
		}
		if used != 1 {
			t.Fatalf("one approval was used %d times", used)
		}
		if got, err := store.GetApprovalRequest(ctx, "rev_1"); err != nil || got.ConsumedAt == nil || !got.ConsumedAt.Equal(now) {
			t.Fatalf("%+v %v", got, err)
		}
		// The place is free again, and an end is written with what the review was about.
		if _, _, err := create(review("rev_4", "sess_1", now), "a"); err != nil {
			t.Fatal(err)
		}
		if n, err := store.ExpirePendingApprovals(ctx, now.Add(time.Minute), 10); err != nil || n != 1 {
			t.Fatalf("expired %d, %v", n, err)
		}
		events, err := store.ClaimAuditEvents(ctx, now.Add(time.Hour), time.Minute, 50)
		if err != nil {
			t.Fatal(err)
		}
		expired := 0
		for _, e := range events {
			if e.Action == "workflow.approval_request_expired" {
				expired++
				if e.ResourceType != "command" || e.Details["session_id"] != "sess_1" || e.Details["program"] != "reboot" || e.Details["rule"] != "2" || e.Details["requested_by"] != "user_launcher" {
					t.Errorf("%+v", e)
				}
			}
		}
		if expired != 1 {
			t.Errorf("%d expiries in %+v", expired, events)
		}
	})
}

// The database itself refuses a session without its approver, and a review with one.
func TestPostgresCommandReview_TheTwoKindsDoNotMix(t *testing.T) {
	store := isolatedStore(t)
	ctx, now := context.Background(), time.Now().UTC()
	for name, change := range map[string]func(*domain.CreateApprovalInput){
		"a session stored as a review": func(in *domain.CreateApprovalInput) { in.ResourceType = "session" },
		"no session":                   func(in *domain.CreateApprovalInput) { in.Command.SessionID = "" },
		"no rule":                      func(in *domain.CreateApprovalInput) { in.Command.Rule = 0 },
		"no line":                      func(in *domain.CreateApprovalInput) { in.Command.FirstSequence = 0 },
		"lines out of order":           func(in *domain.CreateApprovalInput) { in.Command.LastSequence = 1 },
	} {
		in := review("rev", "sess", now)
		change(&in)
		if _, _, err := store.CreateCommandReview(ctx, in, sha256.Sum256(nil), now, reviewEvent("e")); err == nil {
			t.Errorf("%s was stored", name)
		}
	}
}
