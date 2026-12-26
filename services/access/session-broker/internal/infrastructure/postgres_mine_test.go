package infrastructure_test

// One's own sessions on a real PostgreSQL (ADR-0161 § 2): the requester's rows, and none at all
// when one of them was changed outside the Broker.

import (
	"context"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/accesscontext"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/application"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/infrastructure"
)

type allowNothing struct{}

func (allowNothing) CheckAccess(context.Context, []string, string, string) (bool, string, error) {
	return false, "", nil
}

func TestPostgres_MySessions_TheRequestersRows_AndNoPageOnceOneIsTampered(t *testing.T) {
	db := testDB(t)
	store := infrastructure.NewPostgresStore(db, testMetadataKey)
	ctx := context.Background()
	alice, bob := uniqueID("u_alice"), uniqueID("u_bob")
	now := time.Now().UTC().Truncate(time.Microsecond)
	ids := []string{uniqueID("mine_old"), uniqueID("mine_new"), uniqueID("theirs")}
	for i, s := range []*domain.Session{
		{ID: ids[0], RequesterID: alice, Status: domain.StatusTerminated, CreatedAt: now.Add(-2 * time.Hour)},
		{ID: ids[1], RequesterID: alice, Status: domain.StatusActive, CreatedAt: now.Add(-time.Hour)},
		{ID: ids[2], RequesterID: bob, Status: domain.StatusActive, CreatedAt: now.Add(-30 * time.Minute)},
	} {
		s.Protocol, s.PrivilegedAccountID, s.Justification, s.ExpiresAt = "ssh", "acc", "j", now.Add(time.Hour)
		if err := store.Save(ctx, s); err != nil {
			t.Fatalf("Save %d: %v", i, err)
		}
	}
	var index int
	if err := db.QueryRow(`SELECT count(*) FROM pg_indexes WHERE indexname = 'sessions_requester_created_idx'`).Scan(&index); err != nil || index == 0 {
		t.Fatalf("migration 009's index: %d, %v", index, err)
	}
	broker := application.NewSessionBrokerService(store, allowNothing{}, nil, nil, nil, nil, everyoneActive{})
	r, err := broker.MySessions(ctx, alice, application.MySessionsRequest{})
	if err != nil || len(r.Sessions) != 2 || r.Sessions[0].ID != ids[1] || r.Sessions[1].ID != ids[0] {
		t.Fatalf("alice's sessions: %v, %v", r.Sessions, err)
	}
	if _, err := db.Exec(`UPDATE sessions SET justification = 'changed outside the Broker' WHERE id = $1`, ids[0]); err != nil {
		t.Fatal(err)
	}
	if r, err := broker.MySessions(ctx, alice, application.MySessionsRequest{}); err == nil || len(r.Sessions) != 0 {
		t.Fatalf("a tampered row: served %d sessions, %v; want none and an error", len(r.Sessions), err)
	}
	// Bob's page does not hold the tampered row: it is served.
	if r, err := broker.MySessions(ctx, bob, application.MySessionsRequest{}); err != nil || len(r.Sessions) != 1 {
		t.Fatalf("bob's sessions: %d, %v", len(r.Sessions), err)
	}
}

func (a allowNothing) CheckAccessUnder(ctx context.Context, _ accesscontext.Facts, roles []string, resource, action string) (application.AccessDecision, error) {
	allowed, reason, err := a.CheckAccess(ctx, roles, resource, action)
	return application.AccessDecision{Allowed: allowed, Reason: reason}, err
}
