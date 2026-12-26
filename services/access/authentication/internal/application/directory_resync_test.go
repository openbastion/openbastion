package application_test

// ADR-0229 §12: what a directory no longer says of an account takes its roles and its tokens; what it
// does not say because it is silent, or because it is asked the wrong question, takes nothing.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/refusalbudget"
	"github.com/openbastion/openbastion/services/access/authentication/internal/application"
	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
	"github.com/openbastion/openbastion/services/access/authentication/internal/infrastructure"
)

const every = 15 * time.Minute

// company is a directory of many people: their groups, by stable identifier.
type company struct {
	groups map[string][]string
	down   bool
	onRead func()
	reads  int
}

func (c *company) Authenticate(_ context.Context, username, _ string) (application.DirectoryIdentity, error) {
	g, ok := c.groups[username]
	if !ok {
		return application.DirectoryIdentity{}, application.ErrDirectoryRejected
	}
	return application.DirectoryIdentity{ID: username, Groups: g}, nil
}

func (c *company) ReadAccounts(ctx context.Context, ids []string) (map[string]application.DirectoryIdentity, error) {
	c.reads++
	if until, ok := ctx.Deadline(); !ok || time.Until(until) >= every {
		return nil, errors.New("a pass that may outlast its interval: two replicas could read at once")
	}
	if c.onRead != nil {
		c.onRead()
	}
	if c.down {
		return nil, errors.New("cannot be reached")
	}
	out := map[string]application.DirectoryIdentity{}
	for _, id := range ids {
		if g, ok := c.groups[id]; ok {
			out[id] = application.DirectoryIdentity{ID: id, Groups: g}
		}
	}
	return out, nil
}

// alwaysDue makes each pass due at once.
type alwaysDue struct{ *infrastructure.InMemoryStore }

func (r alwaysDue) ClaimDirectoryResync(ctx context.Context, provider string, every time.Duration) (bool, error) {
	_, err := r.InMemoryStore.ClaimDirectoryResync(ctx, provider, every)
	return true, err
}

type resyncWorld struct {
	svc   *application.AuthenticationService
	store *infrastructure.InMemoryStore
	dir   *company
	audit *detailedAudit
}

// staff logs in people named p00, p01…, each in the groups given: "dba" and "ops" are mapped.
func staff(t *testing.T, n int, groups ...string) *resyncWorld {
	t.Helper()
	key, _ := infrastructure.GenerateSigningKey()
	w := &resyncWorld{store: infrastructure.NewInMemoryStore(), dir: &company{groups: map[string][]string{}}, audit: &detailedAudit{}}
	w.svc = application.NewAuthenticationService(w.store, infrastructure.Argon2Hasher{}, infrastructure.NewTokenIssuer(key), time.Hour).
		WithDirectories([]application.DirectoryEntry{{ID: "corp", Directory: w.dir, Roles: application.RoleMap{"dba": {"dba"}, "ops": {"ops"}}}}).
		WithAudit(w.audit, refusalbudget.New(100, 100)).WithUserAdministration(w.store).WithDirectoryResync(alwaysDue{w.store}, every)
	for i := range n {
		w.dir.groups[person(i)] = groups
		w.login(t, i)
	}
	return w
}

func person(i int) string { return fmt.Sprintf("p%02d", i) }

func (w *resyncWorld) login(t *testing.T, i int) string {
	t.Helper()
	token, _, err := w.svc.LoginLDAP(context.Background(), "corp", person(i), "pw")
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func (w *resyncWorld) pass(t *testing.T) error {
	t.Helper()
	n, err := w.svc.ResyncDirectories(context.Background())
	if n != 1 {
		t.Fatalf("%d passes", n)
	}
	return err
}

func (w *resyncWorld) account(t *testing.T, i int) *domain.User {
	t.Helper()
	u, err := w.store.GetByExternalSubject(context.Background(), domain.SourceLDAP, "corp", person(i))
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func (w *resyncWorld) withRoles(t *testing.T, n int) (out int) {
	t.Helper()
	for i := range n {
		if len(w.account(t, i).Roles) > 0 {
			out++
		}
	}
	return out
}

func (w *resyncWorld) tokenRoles(token string) ([]string, error) {
	_, _, roles, _, err := w.svc.VerifyToken(context.Background(), token)
	return roles, err
}

func TestResync_WhoLeftHasNoRoleNorToken_EvenWithTheAuditDown(t *testing.T) {
	for name, c := range map[string]struct {
		leave  func(*company)
		reason string
	}{
		"gone or disabled": {func(c *company) { delete(c.groups, person(0)) }, "absent_or_disabled"},
		"no group":         {func(c *company) { c.groups[person(0)] = nil }, "no_mapped_group"},
		"an unmapped one":  {func(c *company) { c.groups[person(0)] = []string{"football"} }, "no_mapped_group"},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			w := staff(t, 2, "dba", "ops")
			token, other := w.login(t, 0), w.login(t, 1)
			c.leave(w.dir)
			w.audit.down = true
			if err := w.pass(t); err != nil {
				t.Fatal(err)
			}
			if _, err := w.tokenRoles(token); !errors.Is(err, application.ErrTokenRevoked) {
				t.Fatalf("its token: %v", err)
			}
			if roles, err := w.tokenRoles(other); err != nil || len(roles) != 2 {
				t.Fatalf("somebody else's: %v %v", roles, err)
			}
			u := w.account(t, 0)
			if len(u.Roles) != 0 || u.DisabledAt != nil {
				t.Fatalf("%+v", u)
			}
			// Nothing more to take: neither another event, nor another epoch.
			if err := w.pass(t); err != nil || w.account(t, 0).TokenEpoch != u.TokenEpoch {
				t.Fatalf("a second pass: %v %+v", err, w.account(t, 0))
			}
			w.audit.down = false
			if n, err := w.svc.SendOwedAudit(ctx); n != 1 || err != nil {
				t.Fatalf("%d events sent: %v", n, err)
			}
			e := w.audit.find("auth.user_directory_revoked")
			if len(e) != 1 || e[0].resourceID != u.Username || e[0].details["reason"] != c.reason || e[0].details["roles_removed"] != "dba,ops" ||
				e[0].details["identity_provider"] != "corp" || e[0].details["changed_at"] == "" {
				t.Fatalf("%+v", e)
			}

			// Back in its group: its old token stays refused, a new login is as before.
			w.dir.groups[person(0)] = []string{"dba"}
			if err := w.pass(t); err != nil || !slices.Equal(w.account(t, 0).Roles, []string{"dba"}) {
				t.Fatalf("back: %v %+v", err, w.account(t, 0))
			}
			if _, err := w.tokenRoles(token); !errors.Is(err, application.ErrTokenRevoked) {
				t.Fatalf("its old token, once back: %v", err)
			}
			if roles, err := w.tokenRoles(w.login(t, 0)); err != nil || !slices.Equal(roles, []string{"dba"}) {
				t.Fatalf("a new login: %v %v", roles, err)
			}
		})
	}
}

func TestResync_ARoleTakenDoesNotWaitForTheAudit_OneGivenDoes(t *testing.T) {
	w := staff(t, 1, "dba")
	token := w.login(t, 0)
	w.dir.groups[person(0)] = []string{"ops"}
	w.audit.down = true
	if err := w.pass(t); !errors.Is(err, application.ErrAuditUnavailable) {
		t.Fatalf("%v", err)
	}
	// One group for another, the audit down: the old role is gone, the new one is not given.
	if roles, err := w.tokenRoles(token); err != nil || len(roles) != 0 {
		t.Fatalf("the token: %v %v", roles, err)
	}
	if u := w.account(t, 0); len(u.Roles) != 0 {
		t.Fatalf("given with no audit: %v", u.Roles)
	}
	w.audit.down = false
	if err := w.pass(t); err != nil || !slices.Equal(w.account(t, 0).Roles, []string{"ops"}) {
		t.Fatalf("%v %v", err, w.account(t, 0).Roles)
	}
	if _, err := w.svc.SendOwedAudit(context.Background()); err != nil {
		t.Fatal(err)
	}
	var given, taken []string
	for _, e := range w.audit.find("auth.user_roles_changed") {
		given, taken = append(given, e.details["roles_added"]), append(taken, e.details["roles_removed"])
	}
	if !slices.Equal(given, []string{"ops", ""}) || !slices.Equal(taken, []string{"", "dba"}) {
		t.Fatalf("added %q removed %q", given, taken)
	}
	// The token of before does not gain it: it may require a second factor.
	if roles, err := w.tokenRoles(token); err != nil || len(roles) != 0 {
		t.Fatalf("the token: %v %v", roles, err)
	}
	writes := len(w.audit.detailed)
	if err := w.pass(t); err != nil || len(w.audit.detailed) != writes {
		t.Fatalf("a pass with nothing to change: %v, %d events more", err, len(w.audit.detailed)-writes)
	}
}

// brokenFor cannot write one account.
type brokenFor struct {
	alwaysDue
	id string
}

func (r *brokenFor) RevokeDirectoryAccount(ctx context.Context, id string, expected []string, owed domain.AuditEvent) error {
	if id == r.id {
		return errors.New("deadlock detected")
	}
	return r.alwaysDue.RevokeDirectoryAccount(ctx, id, expected, owed)
}

// One account that cannot be written is said, and does not keep the others in.
func TestResync_AFailureOnOneAccountIsReported_AndTheOthersAreCut(t *testing.T) {
	w := staff(t, 5, "dba")
	broken := &brokenFor{alwaysDue{w.store}, w.account(t, 2).ID}
	w.svc.WithDirectoryResync(broken, every)
	clear(w.dir.groups)
	if err := w.pass(t); err == nil || w.withRoles(t, 5) != 1 {
		t.Fatalf("%v, %d with roles", err, w.withRoles(t, 5))
	}
	broken.id = ""
	if err := w.pass(t); err != nil || w.withRoles(t, 5) != 0 {
		t.Fatalf("the next pass: %v, %d with roles", err, w.withRoles(t, 5))
	}
}

func TestResync_ASilentDirectoryChangesNothing_AndIsSaidOnce(t *testing.T) {
	w := staff(t, 3, "dba")
	token := w.login(t, 0)
	delete(w.dir.groups, person(0))
	w.dir.down = true
	alerts := func() []detailedEvent { return w.audit.find("auth.directory_resync_failed") }

	w.audit.down = true
	if err := w.pass(t); err == nil {
		t.Fatal("no error")
	}
	w.audit.down = false
	for range 3 { // said once the audit is back, then no more
		_ = w.pass(t)
	}
	if roles, err := w.tokenRoles(token); err != nil || len(roles) != 1 || w.withRoles(t, 3) != 3 {
		t.Fatalf("changed by a silent directory: %v %v", roles, err)
	}
	if a := alerts(); len(a) != 1 || a[0].resourceType != "directory" || a[0].resourceID != "corp" || a[0].details["reason"] != "directory_unavailable" || a[0].details["accounts"] != "3" || a[0].success {
		t.Fatalf("%+v", a)
	}
	w.dir.down = false
	if err := w.pass(t); err != nil || w.withRoles(t, 3) != 2 {
		t.Fatalf("back: %v, %d with roles", err, w.withRoles(t, 3))
	}
	w.dir.down = true
	if _ = w.pass(t); len(alerts()) != 2 {
		t.Fatalf("another failure: %d alerts", len(alerts()))
	}
}

func TestResync_APassThatWouldCutMostOfADirectoryAppliesNothing(t *testing.T) {
	for _, c := range []struct {
		people, leave int
		applied       bool
	}{
		{9, 9, true},    // fewer than ten
		{10, 10, false}, // ten, all of them
		{19, 10, false}, // more than half
		{20, 10, true},  // half
	} {
		t.Run(fmt.Sprintf("%d of %d", c.leave, c.people), func(t *testing.T) {
			w := staff(t, c.people, "dba")
			for i := range c.leave {
				delete(w.dir.groups, person(i))
			}
			w.dir.groups[person(c.people-1)] = append(w.dir.groups[person(c.people-1)], "ops") // a change of its own
			if c.leave == c.people {
				delete(w.dir.groups, person(c.people-1))
			}
			err := w.pass(t)
			if c.applied {
				if err != nil || w.withRoles(t, c.people) != c.people-c.leave {
					t.Fatalf("%v, %d with roles", err, w.withRoles(t, c.people))
				}
				return
			}
			if err == nil || w.withRoles(t, c.people) != c.people || len(w.account(t, c.people-1).Roles) != 1 {
				t.Fatalf("applied: %v, %d with roles", err, w.withRoles(t, c.people))
			}
			a := w.audit.find("auth.directory_resync_failed")
			if len(a) != 1 || a[0].details["reason"] != "mass_revocation" || a[0].details["accounts"] != fmt.Sprint(c.people) || a[0].details["would_revoke"] != fmt.Sprint(c.leave) {
				t.Fatalf("%+v", a)
			}
			// Somebody confirms by disabling some who really left: the rest follows.
			for i := range c.leave - 9 {
				if err := w.svc.DisableUser(context.Background(), "admin-cli", w.account(t, i).Username, "left with the merger"); err != nil {
					t.Fatal(err)
				}
			}
			if err := w.pass(t); err != nil || w.withRoles(t, c.people) != c.people-c.leave {
				t.Fatalf("once confirmed: %v, %d with roles", err, w.withRoles(t, c.people))
			}
		})
	}
}

// Those who left long ago, and hold nothing, are not lost again at each pass: departures one after
// another never add up to a mistake.
func TestResync_DeparturesDoNotAddUp(t *testing.T) {
	w := staff(t, 15, "dba")
	for i := range 14 {
		delete(w.dir.groups, person(i))
		if err := w.pass(t); err != nil || w.withRoles(t, 15) != 14-i {
			t.Fatalf("departure %d: %v, %d with roles", i+1, err, w.withRoles(t, 15))
		}
	}
}

// Nor do they make the directory look larger than it is.
func TestResync_WhoHasNothingToLoseDoesNotCount(t *testing.T) {
	w := staff(t, 24, "dba")
	for i := range 9 {
		delete(w.dir.groups, person(i))
	}
	if err := w.pass(t); err != nil {
		t.Fatal(err)
	}
	for i := 9; i < 19; i++ { // ten of the fifteen left
		delete(w.dir.groups, person(i))
	}
	if err := w.pass(t); err == nil || w.withRoles(t, 24) != 15 {
		t.Fatalf("%v, %d with roles", err, w.withRoles(t, 24))
	}
}

// Somebody who logs in while the directory is read has roles more recent than what was read.
func TestResync_ALoginMeanwhileWins(t *testing.T) {
	w := staff(t, 1, "dba")
	w.dir.groups[person(0)] = []string{"ops"}
	w.dir.onRead = func() {
		w.dir.onRead = nil
		w.dir.groups[person(0)] = []string{"dba", "ops"}
		w.login(t, 0)
		w.dir.groups[person(0)] = []string{"ops"}
	}
	if err := w.pass(t); err != nil {
		t.Fatal(err)
	}
	if u := w.account(t, 0); !slices.Equal(u.Roles, []string{"dba", "ops"}) || len(w.audit.find("auth.user_roles_changed")) != 0 {
		t.Fatalf("%v %+v", u.Roles, w.audit.detailed)
	}
	if err := w.pass(t); err != nil || !slices.Equal(w.account(t, 0).Roles, []string{"ops"}) {
		t.Fatalf("the next pass: %v %v", err, w.account(t, 0).Roles)
	}
}

// Another directory's accounts, those of a provider and the local ones are not this directory's.
func TestResync_OnlyTheAccountsOfTheDirectoryAreRead(t *testing.T) {
	ctx := context.Background()
	w := staff(t, 1, "dba")
	for i, u := range []domain.User{{IdentitySource: domain.SourceLDAP, IdentityProvider: "other", ExternalSubject: "x"},
		{IdentitySource: domain.SourceOIDC, IdentityProvider: "corp", ExternalSubject: "x"}, {IdentitySource: domain.SourceLocal}} {
		u.ID, u.Username, u.Roles = fmt.Sprint("u", i), fmt.Sprint("u", i), []string{"dba"}
		if err := w.store.Create(ctx, &u); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.pass(t); err != nil {
		t.Fatal(err)
	}
	for i := range 3 {
		if u, _ := w.store.GetByID(ctx, fmt.Sprint("u", i)); len(u.Roles) != 1 {
			t.Errorf("%+v", u)
		}
	}
}

func TestResync_APassIsMadeOnceAnInterval(t *testing.T) {
	ctx := context.Background()
	w := staff(t, 1, "dba")
	w.svc.WithDirectoryResync(w.store, every)
	for i, want := range []int{1, 0, 0} {
		if n, err := w.svc.ResyncDirectories(ctx); n != want || err != nil || w.dir.reads != 1 {
			t.Fatalf("%d: %d passes, %d reads, %v", i, n, w.dir.reads, err)
		}
	}
}

// A list of roles too long for an event does not keep anybody in.
func TestResync_ManyRolesAreTakenAllTheSame(t *testing.T) {
	ctx := context.Background()
	w := staff(t, 1, "dba")
	var many []string
	for i := range 60 {
		many = append(many, fmt.Sprintf("a-role-with-a-rather-long-name-%02d", i))
	}
	u := w.account(t, 0)
	if err := w.store.UpdateIdentity(ctx, u.ID, "", many); err != nil {
		t.Fatal(err)
	}
	delete(w.dir.groups, person(0))
	if err := w.pass(t); err != nil || w.withRoles(t, 1) != 0 {
		t.Fatalf("%v", err)
	}
	if _, err := w.svc.SendOwedAudit(ctx); err != nil {
		t.Fatal(err)
	}
	if e := w.audit.find("auth.user_directory_revoked"); len(e) != 1 || e[0].details["roles_removed"] != "60 roles" {
		t.Fatalf("%+v", e)
	}
}

func TestParseDirectoryResyncInterval(t *testing.T) {
	for v, want := range map[string]time.Duration{"": every, "5m": 5 * time.Minute, "24h": 24 * time.Hour, "4m59s": 0, "24h1s": 0, "0": 0, "15": 0, "-15m": 0} {
		if d, err := application.ParseDirectoryResyncInterval(v); d != want || (err == nil) != (want != 0) {
			t.Errorf("%q: %v %v", v, d, err)
		}
	}
}
