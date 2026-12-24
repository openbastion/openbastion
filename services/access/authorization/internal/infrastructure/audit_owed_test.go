package infrastructure_test

// The audit events of the policies (ADR-0225 §9): with the policy or not at all, on PostgreSQL.

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/authorization/internal/domain"
	"github.com/openbastion/openbastion/services/access/authorization/internal/infrastructure"
)

func denyNamed(id string) *domain.Policy {
	return &domain.Policy{ID: id, Name: "n", Role: id, ResourcePattern: "r", ActionPattern: "a", Effect: domain.EffectDeny}
}

func TestPostgresStore_AnAllowExistsOnlyOnceRecorded(t *testing.T) {
	store, ctx := infrastructure.NewPostgresStore(testDB(t)), context.Background()
	p := denyNamed(uniqueID("policy"))
	p.Effect = domain.EffectAllow
	down := errors.New("audit down")
	if err := store.Create(ctx, p, func() error { return down }); !errors.Is(err, down) {
		t.Fatal(err)
	}
	if got, _ := store.ForRoles(ctx, []string{p.Role}); len(got) != 0 {
		t.Fatal("the policy is there though it was not recorded")
	}
	calls := 0
	recorded := func() error { calls++; return nil }
	if err := store.Create(ctx, p, recorded); err != nil {
		t.Fatal(err)
	}
	twin := *p
	twin.ID = uniqueID("policy")
	if err := store.Create(ctx, &twin, recorded); !errors.Is(err, domain.ErrAlreadyExists) || calls != 1 {
		t.Fatalf("a duplicate: %v, recorded %d times", err, calls)
	}
}

func TestPostgresStore_ADenyAndItsOwedEvent(t *testing.T) {
	db := testDB(t)
	store, ctx := infrastructure.NewPostgresStore(db), context.Background()
	if _, err := db.Exec(`TRUNCATE authorization_audit_owed`); err != nil {
		t.Fatal(err)
	}
	event := func(id string) domain.AuditEvent {
		return domain.AuditEvent{ActorID: "usr", Action: "authz.policy_created", ResourceType: "policy", ResourceID: id, Details: map[string]string{"effect": "deny"}}
	}
	first, second := denyNamed(uniqueID("policy")), denyNamed(uniqueID("policy2"))
	for _, p := range []*domain.Policy{first, second} {
		if err := store.CreateOwing(ctx, p, event(p.ID), nil); err != nil {
			t.Fatal(err)
		}
	}
	twin := *first
	twin.ID = uniqueID("policy")
	if err := store.CreateOwing(ctx, &twin, event(twin.ID), nil); !errors.Is(err, domain.ErrAlreadyExists) {
		t.Fatal(err)
	}

	// A replica in the middle of taking the first does not hold another back: it gets the second.
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(`SELECT 1 FROM authorization_audit_owed WHERE resource_id = $1 FOR UPDATE`, first.ID); err != nil {
		t.Fatal(err)
	}
	soon, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if e, due, err := store.NextOwedAudit(soon, 0); err != nil || !due || e.ResourceID != second.ID {
		t.Fatalf("beside a replica: %+v %v %v", e, due, err)
	}
	_ = tx.Rollback()

	a, due, err := store.NextOwedAudit(ctx, time.Minute)
	if err != nil || !due || a.ResourceID != first.ID || a.ActorID != "usr" || a.Action != "authz.policy_created" || a.ResourceType != "policy" || a.Details["effect"] != "deny" {
		t.Fatalf("%+v %v %v", a, due, err)
	}
	// Leased: another replica gets the next one, then none.
	b, due, err := store.NextOwedAudit(ctx, 0)
	if err != nil || !due || b.ResourceID != second.ID {
		t.Fatalf("%+v %v %v", b, due, err)
	}
	if err := store.OwedAuditSent(ctx, b.Seq); err != nil {
		t.Fatal(err)
	}
	if e, due, err := store.NextOwedAudit(ctx, 0); due || err != nil {
		t.Fatalf("%+v %v", e, err)
	}
	// Not sent within its lease: due again.
	if _, err := db.Exec(`UPDATE authorization_audit_owed SET next_attempt_at = now()`); err != nil {
		t.Fatal(err)
	}
	if e, due, _ := store.NextOwedAudit(ctx, time.Minute); !due || e.Seq != a.Seq {
		t.Fatalf("%+v %v", e, due)
	}
}

func TestPostgresStore_NoOwedEventNoDeny(t *testing.T) {
	db := testDB(t)
	store, ctx := infrastructure.NewPostgresStore(db), context.Background()
	p := denyNamed(uniqueID("policy"))
	if _, err := db.Exec(`ALTER TABLE authorization_audit_owed RENAME TO authorization_audit_owed_away`); err != nil {
		t.Fatal(err)
	}
	err := store.CreateOwing(ctx, p, domain.AuditEvent{}, nil)
	if _, e := db.Exec(`ALTER TABLE authorization_audit_owed_away RENAME TO authorization_audit_owed`); e != nil {
		t.Fatal(e)
	}
	if got, _ := store.ForRoles(ctx, []string{p.Role}); err == nil || len(got) != 0 {
		t.Fatalf("%v, %d policies: written without its event", err, len(got))
	}
}

func TestAuditHTTPClient_OnlyA200IsTaken(t *testing.T) {
	status := http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/audit/v1/emit-event" {
			t.Errorf("%s %s", r.Method, r.URL)
		}
		w.WriteHeader(status)
	}))
	defer srv.Close()
	c := &infrastructure.AuditHTTPClient{BaseURL: srv.URL, Client: srv.Client()}
	if err := c.Emit(context.Background(), domain.AuditEvent{}, true); err != nil {
		t.Fatal(err)
	}
	for _, status = range []int{http.StatusAccepted, http.StatusBadRequest, http.StatusForbidden, http.StatusServiceUnavailable} {
		if c.Emit(context.Background(), domain.AuditEvent{}, true) == nil {
			t.Errorf("a %d was taken for a yes", status)
		}
	}
}
