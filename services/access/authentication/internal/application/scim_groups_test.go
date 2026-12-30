package application_test

// ADR-0244 (b): what a group taken away is worth, to somebody signed in and to a login under way; and
// a mass departure, which waits for an administrator.

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/authentication/internal/application"
	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
	"github.com/openbastion/openbastion/services/access/authentication/internal/infrastructure"
)

func members(only bool, in bool, ids ...string) domain.SCIMGroupChange {
	c := &domain.SCIMMembersChange{Only: only, Member: map[string]bool{}}
	for _, id := range ids {
		c.Member[id] = in
	}
	return domain.SCIMGroupChange{Members: c}
}

func (w *scimWorld) group(t *testing.T, provider, external, name string, persons ...string) domain.SCIMGroup {
	t.Helper()
	c := members(false, true, persons...)
	c.DisplayName, c.ExternalID = &name, &external
	g, err := w.svc.CreateGroup(context.Background(), provider, c)
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func (w *scimWorld) rolesOf(t *testing.T, token string) []string {
	t.Helper()
	_, _, roles, _, err := w.svc.VerifyToken(context.Background(), token)
	if err != nil {
		t.Fatal(err)
	}
	return roles
}

func (w *scimWorld) sendOwed(t *testing.T, want int) {
	t.Helper()
	if n, err := w.svc.SendOwedAudit(context.Background()); n != want || err != nil {
		t.Fatalf("%d events owed, want %d: %v", n, want, err)
	}
}

func TestSCIMGroups_AGroupLeftTakesItsRolesFromTheTokenOfBefore(t *testing.T) {
	ctx, w := context.Background(), newSCIMWorld(t, false)
	w.svc = w.with(application.RoleMap{"admins": {"dba"}, "0f-net": {"net"}, "Network": {"net-reader"}})
	w.provider.next.Groups = []string{"admins", "0f-net"}
	token, err := w.oidc(t)
	if err != nil {
		t.Fatal(err)
	}
	p := w.announce(t, "entra", "oid-1", true)
	admins := w.group(t, "entra", "", "admins", p.ID)
	network := w.group(t, "entra", "0f-net", "Network", p.ID) // by its identifier, as Entra ID signs it
	w.audit.down = true                                       // a loss does not wait for the audit
	if _, err := w.svc.ChangeGroup(ctx, "entra", network.ID, members(false, false, p.ID)); err != nil {
		t.Fatal(err)
	}
	if r := w.rolesOf(t, token); !slices.Equal(r, []string{"dba"}) {
		t.Fatalf("%v", r)
	}
	w.audit.down = false
	w.sendOwed(t, 1)
	last := w.audit.detailed[len(w.audit.detailed)-1]
	if d := last.details; last.action != application.ActionSCIMRolesReduced || d["roles_removed"] != "net" || d["roles_left"] != "dba" || d["changed_at"] == "" || d["reason"] != "" {
		t.Fatalf("%+v", last)
	}
	// The assertion of before does not bring it back; the audit says why nothing is left.
	next, err := w.oidc(t)
	if err != nil {
		t.Fatal(err)
	}
	if r := w.rolesOf(t, next); !slices.Equal(r, []string{"dba"}) {
		t.Fatalf("%v", r)
	}
	if err := w.svc.DeleteGroup(ctx, "entra", admins.ID); err != nil {
		t.Fatal(err)
	}
	for _, tok := range []string{token, next} {
		if _, _, _, _, err := w.svc.VerifyToken(ctx, tok); !errors.Is(err, application.ErrTokenRevoked) {
			t.Fatalf("%v", err)
		}
	}
	w.sendOwed(t, 1)
	if d := w.audit.last(t, application.ActionSCIMUserRevoked); d["reason"] != "no_mapped_group" || d["roles_removed"] != "dba" {
		t.Fatalf("%v", d)
	}
	_, err = w.oidc(t)
	w.wantRefusal(t, err, "scim_roles_withheld")
	// Another provider's group of the same name is another group.
	if _, err := w.svc.Group(ctx, "corp", network.ID, true); !errors.Is(err, application.ErrGroupNotFound) {
		t.Fatalf("%v", err)
	}
}

// A stolen secret puts itself in every group it likes: no account gains a role by it.
func TestSCIMGroups_NothingAnnouncedGivesARole(t *testing.T) {
	ctx, w := context.Background(), newSCIMWorld(t, false)
	w.svc = w.with(application.RoleMap{"admins": {"dba"}, "root": {"platform-admin"}})
	token, err := w.oidc(t)
	if err != nil {
		t.Fatal(err)
	}
	p := w.announce(t, "entra", "oid-1", true)
	g := w.group(t, "entra", "x", "Any", p.ID)
	name := "root"
	c := members(true, true, p.ID)
	c.DisplayName, c.ExternalID = &name, &name
	if _, err := w.svc.ChangeGroup(ctx, "entra", g.ID, c); err != nil {
		t.Fatal(err)
	}
	w.group(t, "entra", "", "root", p.ID)
	if r := w.rolesOf(t, token); !slices.Equal(r, []string{"dba"}) {
		t.Fatalf("%v", r)
	}
	if next, err := w.oidc(t); err != nil || !slices.Equal(w.rolesOf(t, next), []string{"dba"}) {
		t.Fatalf("%v", err)
	}
	w.sendOwed(t, 0)
}

// with is the service of w with this role map for entra.
func (w *scimWorld) with(roles application.RoleMap) *application.AuthenticationService {
	return w.svc.WithOIDCProviders([]application.OIDCEntry{{ID: "entra", Label: "E", Provider: w.provider, Roles: roles, SCIM: &application.SCIMOptions{}}}, w.store).WithSCIM(w.store)
}

func TestSCIMGroups_WhatIsRefused(t *testing.T) {
	ctx, w := context.Background(), newSCIMWorld(t, false)
	s := func(v string) *string { return &v }
	for name, c := range map[string]domain.SCIMGroupChange{
		"no name": {ExternalID: s("a")}, "an empty name": {DisplayName: s(" ")}, "a control character": {DisplayName: s("a\nb")}, "an externalId of none": {DisplayName: s("a"), ExternalID: s("\xff")},
	} {
		if _, err := w.svc.CreateGroup(ctx, "corp", c); !errors.Is(err, application.ErrInvalidSCIMValue) {
			t.Errorf("%s: %v", name, err)
		}
	}
	g := w.group(t, "corp", "", "a")
	if _, err := w.svc.ChangeGroup(ctx, "corp", g.ID, domain.SCIMGroupChange{DisplayName: s("")}); !errors.Is(err, application.ErrInvalidSCIMValue) {
		t.Fatalf("%v", err)
	}
	if _, err := w.svc.CreateGroup(ctx, "plain", domain.SCIMGroupChange{DisplayName: s("a")}); !errors.Is(err, application.ErrSCIMOff) {
		t.Fatalf("%v", err)
	}
	if _, err := w.svc.ChangeGroup(ctx, "plain", g.ID, domain.SCIMGroupChange{}); !errors.Is(err, application.ErrSCIMOff) {
		t.Fatalf("%v", err)
	}
	if err := w.svc.DeleteGroup(ctx, "plain", g.ID); !errors.Is(err, application.ErrSCIMOff) {
		t.Fatalf("%v", err)
	}
}

func TestSCIMGuard_ItIsSaid_AndAnAdministratorDecides(t *testing.T) {
	ctx, w := context.Background(), newSCIMWorld(t, false)
	var all []string
	for i := range 12 {
		id := fmt.Sprintf("e%d", i)
		if err := w.store.Create(ctx, &domain.User{ID: id, Username: id, Roles: []string{"dba"}, IdentitySource: domain.SourceSAML, IdentityProvider: "corp", ExternalSubject: id}); err != nil {
			t.Fatal(err)
		}
		all = append(all, w.announce(t, "corp", id, true).ID)
	}
	g := w.group(t, "corp", "", "admins", all...)
	var held *domain.SCIMHeldError
	for range 2 {
		if err := w.svc.DeleteGroup(ctx, "corp", g.ID); !errors.As(err, &held) {
			t.Fatalf("%v", err)
		}
	}
	if _, err := w.svc.ChangeGroup(ctx, "corp", g.ID, members(true, true)); !errors.As(err, &held) {
		t.Fatalf("%v", err)
	}
	w.sendOwed(t, 1) // said once
	last := w.audit.detailed[len(w.audit.detailed)-1]
	if d := last.details; last.action != application.ActionSCIMDeparturesHeld || last.resourceID != "corp" || d["accounts"] != "12" || d["cut"] != "0" || d["would_cut"] != "12" {
		t.Fatalf("%+v", last)
	}

	for _, c := range []struct {
		provider string
		hours    int
		want     error
	}{{"plain", 1, application.ErrSCIMOff}, {"corp", -1, application.ErrInvalidSCIMValue}, {"corp", 25, application.ErrInvalidSCIMValue}} {
		if _, err := w.svc.ConfirmSCIMDepartures(ctx, "admin-cli", c.provider, c.hours); !errors.Is(err, c.want) {
			t.Fatalf("%+v: %v", c, err)
		}
	}
	w.audit.down = true
	if _, err := w.svc.ConfirmSCIMDepartures(ctx, "admin-cli", "corp", 2); !errors.Is(err, application.ErrAuditUnavailable) {
		t.Fatalf("lifted without a word: %v", err)
	}
	w.audit.down = false
	if err := w.svc.DeleteGroup(ctx, "corp", g.ID); !errors.As(err, &held) {
		t.Fatalf("%v", err)
	}
	until, err := w.svc.ConfirmSCIMDepartures(ctx, "admin-cli", "corp", 2)
	if err != nil || !until.Equal(w.now.UTC().Add(2*time.Hour)) {
		t.Fatalf("%v %v", until, err)
	}
	if d := w.audit.last(t, application.ActionSCIMDeparturesConfirmed); d["until"] != until.Format(time.RFC3339) {
		t.Fatalf("%v", d)
	}
	if err := w.svc.DeleteGroup(ctx, "corp", g.ID); err != nil {
		t.Fatal(err)
	}
	w.sendOwed(t, 12)
}

var _ domain.SCIMRepository = (*infrastructure.PostgresStore)(nil)
