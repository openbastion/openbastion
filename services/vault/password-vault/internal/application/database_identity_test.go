package application_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/targetdial"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/application"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/domain"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/infrastructure"
)

type fakeCreators struct {
	application.SessionAccounts
	err    error
	asked  []application.CreatorTarget
	secret string
	during func()
}

func (f *fakeCreators) CheckCreator(_ context.Context, target application.CreatorTarget, secret []byte) error {
	f.asked, f.secret = append(f.asked, target), string(secret)
	if f.during != nil {
		f.during()
	}
	return f.err
}

var databasePin = strings.Repeat("ab", 32)

func onboardDatabase(t *testing.T, svc *application.VaultService, change func(*application.OnboardInput)) string {
	t.Helper()
	in := databaseInput()
	change(&in)
	if err := svc.OnboardPinned(context.Background(), adminRoles, in); err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.SetTLSPin(context.Background(), "ann", adminRoles, in.ID, databasePin, "db.internal"); err != nil {
		t.Fatal(err)
	}
	return in.ID
}

func TestSetDatabasePerSession_AsksTheTarget_ThenTheAudit_ThenChanges(t *testing.T) {
	svc, store, authz, audit := pinnedService(t)
	ctx := context.Background()
	id := onboardDatabase(t, svc, func(*application.OnboardInput) {})
	if err := svc.SetDatabasePerSession(ctx, "ann", adminRoles, id, "app_ro"); !errors.Is(err, application.ErrPerSessionOff) {
		t.Fatalf("a Vault that creates no account: %v", err)
	}
	creators := &fakeCreators{}
	svc.WithPerSessionAccounts(creators, store)
	mysql := onboardDatabase(t, svc, func(in *application.OnboardInput) { in.ID, in.Name, in.Protocol = "my", "my", domain.ProtocolMySQL })
	unpinned := databaseInput()
	unpinned.ID, unpinned.Name = "unpinned", "unpinned"
	if err := svc.OnboardPinned(ctx, adminRoles, unpinned); err != nil {
		t.Fatal(err)
	}
	if err := onboardTest(svc, ctx, adminRoles, "shell", "s", "root", host, "ssh", domain.RotationManual, []byte("pw")); err != nil {
		t.Fatal(err)
	}
	refused := func(name string, want error, account, profile string, asked int, events ...string) {
		t.Helper()
		before := len(audit.events)
		creators.asked = nil
		if err := svc.SetDatabasePerSession(ctx, "ann", adminRoles, account, profile); !errors.Is(err, want) {
			t.Errorf("%s: %v, want %v", name, err, want)
		}
		if len(creators.asked) != asked {
			t.Errorf("%s: the target was asked %d times", name, len(creators.asked))
		}
		if got := audit.events[before:]; len(got) != len(events) || (len(events) > 0 && !reflect.DeepEqual(got, events)) {
			t.Errorf("%s: audited %v, want %v", name, got, events)
		}
		if a, _ := store.Get(ctx, id); a.DatabaseIdentity != domain.DatabaseShared || a.DatabaseProfile != "" {
			t.Fatalf("%s: changed to %s %q", name, a.DatabaseIdentity, a.DatabaseProfile)
		}
	}
	for _, profile := range []string{"", strings.Repeat("a", 64), "a\x00", "a\n", "\xff"} {
		refused("the profile "+profile, domain.ErrInvalidDatabaseProfile, id, profile, 0)
	}
	refused("unknown", domain.ErrNotFound, "none", "app_ro", 0)
	refused("another engine", application.ErrPerSessionEngine, mysql, "app_ro", 0)
	refused("a shell", application.ErrNotDatabase, "shell", "app_ro", 0)
	refused("nobody pinned it", application.ErrNoTLSPin, "unpinned", "app_ro", 0)
	gone := onboardDatabase(t, svc, func(in *application.OnboardInput) { in.ID, in.Name = "gone", "gone" })
	if err := svc.DisableAccount(ctx, "ann", adminRoles, gone); err != nil {
		t.Fatal(err)
	}
	refused("disabled", domain.ErrNotFound, gone, "app_ro", 0)
	failed := "ann|vault.database_identity_set|" + id + "|false"
	authz.allowed = false
	refused("no right", application.ErrAccessDenied, id, "app_ro", 0, failed)
	if authz.lastAction != application.DatabaseIdentityAction {
		t.Errorf("asked for %q", authz.lastAction)
	}
	audit.down = true
	refused("no right, and no audit", application.ErrAuditUnavailable, id, "app_ro", 0)
	authz.allowed = true
	refused("no audit", application.ErrAuditUnavailable, id, "app_ro", 1)
	audit.down = false
	creators.err = errors.New("connection reset by db.internal")
	refused("the target is silent", application.ErrCreatorUnreached, id, "app_ro", 1)
	creators.err = fmt.Errorf("dial: %w", &targetdial.RefusedError{Category: targetdial.CategoryUnreadable})
	refused("an address that is not a target's", application.ErrCreatorUnreached, id, "app_ro", 1, "ann|vault.target_refused|"+id+"|false")
	creators.err = &application.CreatorRefused{Reason: "creator_too_powerful"}
	before := len(audit.events)
	var why *application.CreatorRefused
	if err := svc.SetDatabasePerSession(ctx, "ann", adminRoles, id, "app_ro"); !errors.As(err, &why) || !strings.Contains(err.Error(), "superuser") {
		t.Errorf("the target says no: %v", err)
	}
	if got := audit.events[before:]; !reflect.DeepEqual(got, []string{failed}) || audit.details[len(audit.details)-1]["reason"] != "creator_too_powerful" {
		t.Errorf("audited %v %v", got, audit.details[len(audit.details)-1])
	}

	creators.err = nil
	creators.during = func() {
		if a, _ := store.Get(ctx, id); a.DatabaseIdentity != domain.DatabaseShared {
			t.Error("changed before the target answered")
		}
	}
	if err := svc.SetDatabasePerSession(ctx, "ann", adminRoles, id, "app_ro"); err != nil {
		t.Fatal(err)
	}
	want := application.CreatorTarget{Host: "10.0.0.7:5432", TLSCertificateSHA256: databasePin, ServerName: "db.internal", Database: "Sales 2026", Creator: "reader", Profile: "app_ro", AccountID: id, ActorID: "ann"}
	if creators.asked[len(creators.asked)-1] != want || creators.secret != "pw" {
		t.Errorf("asked %+v with %q", creators.asked, creators.secret)
	}
	if a, _ := store.Get(ctx, id); a.DatabaseIdentity != domain.DatabasePerSession || a.DatabaseProfile != "app_ro" {
		t.Fatalf("stored %s %q", a.DatabaseIdentity, a.DatabaseProfile)
	}
	if got := audit.events[len(audit.events)-1]; got != "ann|vault.database_identity_set|"+id+"|true" {
		t.Errorf("audited %q", got)
	}
	if got := audit.details[len(audit.details)-1]; !reflect.DeepEqual(got, map[string]string{"identity": "per_session", "profile": "app_ro"}) {
		t.Errorf("audited %v", got)
	}
}

// ADR-0240 §6: the creator is given to nobody, under any record, nor through a scope of before.
func TestCreator_IsNeverGiven(t *testing.T) {
	svc, store, _, _ := pinnedService(t)
	svc.WithPerSessionAccounts(&fakeCreators{}, store)
	ctx := context.Background()
	id := onboardDatabase(t, svc, func(*application.OnboardInput) {})
	record := func(account string, change func(*application.OnboardInput)) string {
		return onboardDatabase(t, svc, func(in *application.OnboardInput) { in.ID, in.Name = account, account; change(in) })
	}
	sameAddress := record("same-address", func(in *application.OnboardInput) { in.DatabaseName = "other" })
	if _, _, err := svc.SetTLSPin(ctx, "ann", adminRoles, sameAddress, strings.Repeat("cd", 32), "db.internal"); err != nil {
		t.Fatal(err)
	}
	sameServer := record("same-server", func(in *application.OnboardInput) { in.TargetHost = "db.internal:5432" })
	otherUser := record("other-user", func(in *application.OnboardInput) { in.Username = "someone" })
	otherServer := record("other-server", func(in *application.OnboardInput) { in.TargetHost = "10.0.0.8:5432" })
	if _, _, err := svc.SetTLSPin(ctx, "ann", adminRoles, otherServer, strings.Repeat("ef", 32), "db2.internal"); err != nil {
		t.Fatal(err)
	}
	all := []string{id, sameAddress, sameServer, otherUser, otherServer}
	earlier := map[string]string{}
	for _, account := range all {
		token, _, err := svc.AuthorizeScope(ctx, "s-"+account, account, "database-proxy", time.Minute)
		if err != nil {
			t.Fatalf("%s, before: %v", account, err)
		}
		earlier[account] = token
	}
	if err := svc.SetDatabasePerSession(ctx, "ann", adminRoles, id, "app_ro"); err != nil {
		t.Fatal(err)
	}
	check := func(when string) {
		t.Helper()
		for i, account := range all {
			var want error
			if i < 3 {
				want = application.ErrCreatorNeverGiven
			}
			if _, _, err := svc.AuthorizeScope(ctx, "s2", account, "database-proxy", time.Minute); account != id && !errors.Is(err, want) {
				t.Errorf("%s, a scope for %s: %v", when, account, err)
			}
		}
	}
	check("after")
	if _, _, err := svc.AuthorizeScope(ctx, "s2", id, "database-proxy", time.Minute); !errors.Is(err, application.ErrCreatorNeverGiven) {
		t.Errorf("a scope for the creator: %v", err)
	}
	for i, account := range all {
		got, err := svc.FetchCredential(ctx, earlier[account], "database-proxy", "")
		if i < 3 && (!errors.Is(err, application.ErrCreatorNeverGiven) || len(got.Material) != 0) || i >= 3 && err != nil {
			t.Errorf("an earlier scope for %s: %q, %v", account, got.Material, err)
		}
	}
	// Its record is disabled; its account on the server is what it was.
	if err := svc.DisableAccount(ctx, "ann", adminRoles, id); err != nil {
		t.Fatal(err)
	}
	check("once disabled")
	if a, _ := store.Get(ctx, sameServer); a.DatabaseIdentity != domain.DatabaseShared {
		t.Error("another record changed")
	}
}

// A store that cannot say who the creators are gives nothing.
type unsureStore struct {
	*infrastructure.InMemoryStore
	err error
}

func (s *unsureStore) IsDatabaseCreator(ctx context.Context, a *domain.PrivilegedAccount) (bool, error) {
	if s.err != nil {
		return false, s.err
	}
	return s.InMemoryStore.IsDatabaseCreator(ctx, a)
}

func TestCreator_WhenTheStoreCannotSay_NothingIsGiven(t *testing.T) {
	kms, _ := infrastructure.NewLocalKMS()
	memory := infrastructure.NewInMemoryStore()
	store := &unsureStore{InMemoryStore: memory}
	svc := application.NewVaultService(store, memory, memory, kms, &fakeAuthz{allowed: true}).WithRotation(newFakeTarget(), &fakeAudit{})
	id := onboardDatabase(t, svc, func(*application.OnboardInput) {})
	token, _, err := svc.AuthorizeScope(context.Background(), "s1", id, "database-proxy", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	store.err = errors.New("the database is down")
	if got, err := svc.FetchCredential(context.Background(), token, "database-proxy", ""); !errors.Is(err, store.err) || len(got.Material) != 0 {
		t.Errorf("delivered %q, %v", got.Material, err)
	}
	if _, _, err := svc.AuthorizeScope(context.Background(), "s2", id, "database-proxy", time.Minute); !errors.Is(err, store.err) {
		t.Errorf("a scope: %v", err)
	}
}
