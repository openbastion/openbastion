package infrastructure_test

// Taking a policy out of force (ADR-0231), on PostgreSQL: whole or not at all, kept, and one at a time.

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/authorization/internal/application"
	"github.com/openbastion/openbastion/services/access/authorization/internal/domain"
	"github.com/openbastion/openbastion/services/access/authorization/internal/infrastructure"
)

func anyone([]*domain.Policy) error { return nil }

func TestPostgresStore_WithdrawKeepsThePolicyAndTellsWhoMustKnow(t *testing.T) {
	db := testDB(t)
	store, ctx := infrastructure.NewPostgresStore(db), context.Background()
	recorded := func() error { return nil }
	count := func(query string, args ...any) (n int) {
		t.Helper()
		if err := db.QueryRow(query, args...).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	for _, effect := range []domain.Effect{domain.EffectAllow, domain.EffectDeny} {
		id := uniqueID("policy")
		// The tests that count the waiting events share this database.
		t.Cleanup(func() { _, _ = db.Exec(`DELETE FROM authorization_access_changes WHERE subject = $1`, id) })
		p := &domain.Policy{ID: id, Name: "n", Role: id, ResourcePattern: "r", ActionPattern: "a", Effect: effect, CreatedBy: "c"}
		if err := store.Create(ctx, p, recorded); err != nil {
			t.Fatal(err)
		}
		told := count(`SELECT count(*) FROM authorization_access_changes WHERE subject = $1`, id)
		w := domain.Withdrawal{PolicyID: id, By: "usr_1", Reason: "no longer needed"}
		inForce := func() int { got, _ := store.ForRoles(ctx, []string{id}); return len(got) }

		no := errors.New("no")
		if err := store.Withdraw(ctx, w, func(all []*domain.Policy) error {
			if !slices.ContainsFunc(all, func(q *domain.Policy) bool { return q.ID == id }) {
				t.Error("the guard does not see the policy")
			}
			return no
		}, recorded); !errors.Is(err, no) || inForce() != 1 {
			t.Fatalf("the guard refused: %v", err)
		}
		if err := store.Withdraw(ctx, w, anyone, func() error { return no }); !errors.Is(err, no) || inForce() != 1 {
			t.Fatalf("not recorded: %v", err)
		}
		if n := count(`SELECT count(*) FROM policies_withdrawn WHERE id = $1`, id); n != 0 {
			t.Fatal("kept as withdrawn though it is in force")
		}

		if err := store.WithdrawOwing(ctx, w, anyone, domain.AuditEvent{ActorID: "usr_1", Action: "x", ResourceID: id}); err != nil || inForce() != 0 {
			t.Fatalf("%s: %v", effect, err)
		}
		if n := count(`SELECT count(*) FROM policies_withdrawn WHERE id = $1 AND name = 'n' AND role = $1 AND resource_pattern = 'r' AND action_pattern = 'a' AND effect = $2
			AND created_by = 'c' AND created_at <= withdrawn_at AND withdrawn_by = 'usr_1' AND reason = 'no longer needed' AND withdrawn_at > now() - interval '1 minute'`, id, string(effect)); n != 1 {
			t.Fatalf("%s: not kept whole", effect)
		}
		if n := count(`SELECT count(*) FROM authorization_audit_owed WHERE resource_id = $1`, id); n != 1 {
			t.Fatalf("%s: %d owed events", effect, n)
		}
		want := map[domain.Effect]int{domain.EffectAllow: 1, domain.EffectDeny: 0}[effect]
		if n := count(`SELECT count(*) FROM authorization_access_changes WHERE subject = $1`, id) - told; n != want {
			t.Fatalf("%s: the Broker is told %d times, want %d", effect, n, want)
		}
		if err := store.Withdraw(ctx, w, anyone, recorded); !errors.Is(err, domain.ErrNoSuchPolicy) {
			t.Fatalf("again: %v", err)
		}
		again := *p
		again.ID = uniqueID("policy")
		if err := store.Create(ctx, &again, recorded); err != nil {
			t.Fatalf("created again: %v", err)
		}
	}
}

type quiet struct{}

func (quiet) Emit(context.Context, domain.AuditEvent, bool) error { return nil }

// Two administrators take each other's right away at the same instant: one of them wins, never both.
func TestPostgresStore_TwoAdministratorsNeverLockEachOtherOut(t *testing.T) {
	store, ctx := infrastructure.NewPostgresStore(testDB(t)), context.Background()
	svc := application.NewAuthorizationService(store, quiet{})
	for name, cut := range map[string]func(by, other string) error{
		"withdraw": func(by, other string) error {
			_, err := svc.WithdrawPolicy(ctx, application.Actor{ID: by, Roles: []string{by}}, other, "a long enough reason", nil)
			return err
		},
		"deny": func(by, other string) error {
			_, err := svc.CreatePolicy(ctx, []string{by}, "n", other, "authz:policy-admin", "*", domain.EffectDeny, by, by, nil)
			return err
		},
	} {
		for range 15 {
			a, b := uniqueID("a"), uniqueID("b")
			for _, id := range []string{a, b} {
				if err := store.Create(ctx, &domain.Policy{ID: id, Name: "n", Role: id, ResourcePattern: "authz:policy-admin", ActionPattern: "*", Effect: domain.EffectAllow}, func() error { return nil }); err != nil {
					t.Fatal(err)
				}
			}
			start, done := make(chan struct{}), make(chan error, 2)
			for _, pair := range [][2]string{{a, b}, {b, a}} {
				go func() { <-start; done <- cut(pair[0], pair[1]) }()
			}
			close(start)
			first, second := <-done, <-done
			if (first == nil) == (second == nil) || !errors.Is(errors.Join(first, second), application.ErrAccessDenied) {
				t.Fatalf("%s: %v / %v", name, first, second)
			}
		}
	}
}

func TestProofHTTPClient_OnlyA204IsAProof(t *testing.T) {
	var status int
	var body, retry, got string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw := new(strings.Builder)
		_, _ = raw.WriteString(r.Method + " " + r.URL.Path + " ")
		b := make([]byte, 4096)
		n, _ := r.Body.Read(b)
		got = raw.String() + string(b[:n])
		w.Header().Set("Retry-After", retry)
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	defer ts.Close()
	c := &infrastructure.ProofHTTPClient{BaseURL: ts.URL, Client: ts.Client()}
	prove := func(s int, b string, proof string) error {
		status, body = s, b
		return c.Prove(context.Background(), domain.Withdrawal{PolicyID: "p", By: "u", Reason: "why"}, []byte(proof))
	}
	if err := prove(204, "", `{"challenge":"c"}`); err != nil || got != `POST /auth/v1/internal/policy-proof {"actor_user_id":"u","policy_id":"p","reason":"why","proof":{"challenge":"c"}}` {
		t.Fatalf("%v %s", err, got)
	}
	status, body = 204, ""
	if err := c.ProveCreation(context.Background(), "u", domain.Policy{Name: "n", Role: "r", ResourcePattern: "x", ActionPattern: "y", Effect: "allow"}, []byte(`{"code":"1"}`)); err != nil ||
		got != `POST /auth/v1/internal/policy-proof {"actor_user_id":"u","creates":{"name":"n","role":"r","resource_pattern":"x","action_pattern":"y","effect":"allow"},"proof":{"code":"1"}}` {
		t.Fatalf("%v %s", err, got)
	}
	status, body = 400, "actor_user_id, policy_id and reason are required" // an Authentication Service of before ADR-0232
	// Conditions go in another field, which an earlier version refuses rather than ignores (ADR-0236).
	_ = c.ProveCreation(context.Background(), "u", domain.Policy{Name: "n", Role: "r", ResourcePattern: "x", ActionPattern: "y", Effect: "allow",
		Conditions: domain.ReadConditions([]byte(`{"secondFactor":"required"}`))}, []byte(`{"code":"1"}`))
	if got != `POST /auth/v1/internal/policy-proof {"actor_user_id":"u","creates_conditional":{"name":"n","role":"r","resource_pattern":"x","action_pattern":"y","effect":"allow","conditions":"{\"secondFactor\":\"required\"}"},"proof":{"code":"1"}}` {
		t.Fatalf("a policy with conditions: %s", got)
	}
	if err := c.ProveCreation(context.Background(), "u", domain.Policy{Name: "n"}, nil); err == nil || errors.As(err, new(*application.ProofRefusedError)) {
		t.Fatal(err)
	}
	var need *application.ProofRequiredError
	if err := prove(428, `{"challenge":"c","expires_in":120,"factors":["totp"],"webauthn":{"a":1}}`, ""); !errors.As(err, &need) || need.ExpiresIn != 120 || need.Factors[0] != "totp" || string(need.WebAuthn) != `{"a":1}` || strings.Contains(got, "proof\"") {
		t.Fatalf("%v %s", err, got)
	}
	var refused *application.ProofRefusedError
	if err := prove(403, "second_factor_not_enrolled\n", ""); !errors.As(err, &refused) || refused.Word != "second_factor_not_enrolled" {
		t.Fatal(err)
	}
	retry = "30"
	var locked *application.ProofLockedError
	if err := prove(429, "", ""); !errors.As(err, &locked) || locked.RetryAfter != 30*time.Second {
		t.Fatal(err)
	}
	retry = ""
	for _, bad := range []struct {
		status int
		body   string
	}{{200, "{}"}, {403, "caller not allowed"}, {428, "{}"}, {428, `{"challenge":"c","expires_in":1,"factors":[]}`}, {429, ""}, {500, ""}, {400, "x"}, {200, strings.Repeat("x", 70_000)}} {
		if err := prove(bad.status, bad.body, ""); err == nil || errors.As(err, &refused) && bad.status != 403 || errors.As(err, new(*application.ProofRequiredError)) || errors.As(err, new(*application.ProofLockedError)) {
			t.Errorf("%d %.20q: %v", bad.status, bad.body, err)
		}
	}
}
