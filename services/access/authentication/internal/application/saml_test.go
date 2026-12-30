package application_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/authentication/internal/application"
	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
	"github.com/openbastion/openbastion/services/access/authentication/internal/infrastructure"
)

// fakeSAML verifies nothing: the verification has its own tests. It answers next, or refuses.
type fakeSAML struct {
	next    application.SAMLIdentity
	refusal *application.SAMLRefusal
	apps    []string
}

func (f *fakeSAML) AuthnRequestURL(id string) (string, error) { return id, nil }
func (f *fakeSAML) Applications() []string                    { return f.apps }
func (f *fakeSAML) VerifyResponse(string) (application.SAMLIdentity, error) {
	if f.refusal != nil {
		return application.SAMLIdentity{}, f.refusal
	}
	return f.next, nil
}

const samlTabSecret = "secret-of-my-tab"

func samlWorld(t *testing.T) (*application.AuthenticationService, *fakeSAML, *fakeSAML, *infrastructure.InMemoryStore, *detailedAudit, *time.Time) {
	t.Helper()
	key, _ := infrastructure.GenerateSigningKey()
	store := infrastructure.NewInMemoryStore()
	both := []string{application.ApplicationAdminUI, application.ApplicationUserPortal}
	corp := &fakeSAML{apps: both, next: application.SAMLIdentity{Subject: "7", Name: "Alice", Groups: []string{"admins"}}}
	partner := &fakeSAML{apps: both[:1], next: corp.next}
	audit := &detailedAudit{}
	now := time.Now()
	roles := application.RoleMap{"admins": {"dba"}}
	svc := application.NewAuthenticationService(store, infrastructure.Argon2Hasher{}, infrastructure.NewTokenIssuer(key), time.Hour).WithClock(func() time.Time { return now }).
		WithSAML([]application.SAMLEntry{{ID: "corp", Label: "Corp", Provider: corp, Roles: roles}, {ID: "partner", Label: "Partner", Provider: partner, Roles: roles}}, store, store).WithAudit(audit, nil)
	return svc, corp, partner, store, audit, &now
}

// begin starts a login at corp; its answer, when verified, answers that request.
func begin(t *testing.T, svc *application.AuthenticationService, p *fakeSAML, app string) {
	t.Helper()
	id, err := svc.StartSAML(context.Background(), "corp", app, challengeOf(samlTabSecret))
	if err != nil {
		t.Fatal(err)
	}
	p.next.InResponseTo = id
}

func wantSAMLReason(t *testing.T, audit *detailedAudit, reason string) {
	t.Helper()
	d := audit.last(t, application.ActionLoginRefused)
	if d["reason"] != reason || d["identity_source"] != domain.SourceSAML {
		t.Fatalf("audited %v, want the reason %s", d, reason)
	}
}

func TestSAMLLogin_BeginsHere_AndEndsOnceInItsTab(t *testing.T) {
	svc, corp, _, store, audit, _ := samlWorld(t)
	ctx := context.Background()
	for _, app := range []string{application.ApplicationAdminUI, application.ApplicationUserPortal} {
		begin(t, svc, corp, app)
		got, code, err := svc.AcceptSAML(ctx, "corp", "r")
		if err != nil || got != app || code == "" {
			t.Fatalf("%q %q %v", got, code, err)
		}
		token, _, err := svc.FinishSAML(ctx, code, app, samlTabSecret)
		if err != nil || token == "" {
			t.Fatalf("%q %v", token, err)
		}
		if _, _, err := svc.FinishSAML(ctx, code, app, samlTabSecret); !errors.Is(err, application.ErrOIDCRejected) {
			t.Fatalf("the code served twice: %v", err)
		}
		wantSAMLReason(t, audit, "unknown_attempt")
		if _, _, err := svc.AcceptSAML(ctx, "corp", "r"); !errors.Is(err, application.ErrOIDCRejected) {
			t.Fatalf("the answer served twice: %v", err)
		}
	}
	u, err := store.GetByUsername(ctx, "saml:corp:7")
	if err != nil || u.IdentitySource != domain.SourceSAML || u.DisplayName != "Alice" {
		t.Fatalf("%+v %v", u, err)
	}
	if p := svc.SAMLProviders(); len(p) != 2 || p[0].ID != "corp" || len(p[0].Applications) != 2 || len(p[1].Applications) != 1 {
		t.Fatalf("%+v", p)
	}
}

func TestSAMLStart_IsRefusedWithoutATabOrWhereItIsNotOffered(t *testing.T) {
	svc, _, _, _, _, _ := samlWorld(t)
	for name, c := range map[string]struct {
		provider, app, challenge string
		want                     error
	}{
		"no tab":                    {"corp", "admin-ui", "", application.ErrBadBrowserChallenge},
		"a tab that is not one":     {"corp", "admin-ui", "x", application.ErrBadBrowserChallenge},
		"an unknown application":    {"corp", "wiki", challengeOf("s"), application.ErrUnknownApplication},
		"an unknown provider":       {"other", "admin-ui", challengeOf("s"), application.ErrUnknownProvider},
		"not offered to the portal": {"partner", "user-portal", challengeOf("s"), application.ErrNotOffered},
	} {
		if _, err := svc.StartSAML(context.Background(), c.provider, c.app, c.challenge); !errors.Is(err, c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestSAMLAnswer_RefusedForItsReason_AndNoCodeIsGiven(t *testing.T) {
	for name, c := range map[string]struct {
		provider string
		change   func(corp, partner *fakeSAML, now *time.Time)
		reason   string
		want     error
	}{
		"not verified": {"corp", func(c, _ *fakeSAML, _ *time.Time) {
			c.refusal = &application.SAMLRefusal{Reason: application.SAMLSignatureRefused}
		}, "signature_refused", application.ErrOIDCRejected},
		"to no request of ours": {"corp", func(c, _ *fakeSAML, _ *time.Time) { c.next.InResponseTo = "_other" }, "unknown_attempt", application.ErrOIDCRejected},
		"of another provider":   {"partner", func(c, p *fakeSAML, _ *time.Time) { p.next.InResponseTo = c.next.InResponseTo }, "wrong_provider", application.ErrOIDCRejected},
		"too late":              {"corp", func(_, _ *fakeSAML, now *time.Time) { *now = now.Add(application.AttemptTTL) }, "expired_attempt", application.ErrOIDCRejected},
		"no role":               {"corp", func(c, _ *fakeSAML, _ *time.Time) { c.next.Groups = []string{"others"} }, "no_role", application.ErrNoRole},
	} {
		t.Run(name, func(t *testing.T) {
			svc, corp, partner, store, audit, now := samlWorld(t)
			begin(t, svc, corp, "admin-ui")
			c.change(corp, partner, now)
			if _, code, err := svc.AcceptSAML(context.Background(), c.provider, "r"); !errors.Is(err, c.want) || code != "" {
				t.Fatalf("code %q, error %v", code, err)
			}
			wantSAMLReason(t, audit, c.reason)
			if _, err := store.GetByUsername(context.Background(), "saml:corp:7"); err == nil {
				t.Fatal("an account was made")
			}
		})
	}
}

func TestSAMLFinish_OnlyInItsTabItsApplicationAndItsMinute(t *testing.T) {
	for name, c := range map[string]struct {
		app, secret string
		later       time.Duration
		reason      string
	}{
		"another tab":                       {"admin-ui", "secret-of-another-tab", 0, "wrong_browser"},
		"no tab":                            {"admin-ui", "", 0, "wrong_browser"},
		"the digest in place of the secret": {"admin-ui", challengeOf(samlTabSecret), 0, "wrong_browser"},
		"another application":               {"user-portal", samlTabSecret, 0, "wrong_application"},
		"a minute later":                    {"admin-ui", samlTabSecret, application.SAMLLoginTTL, "expired_attempt"},
	} {
		t.Run(name, func(t *testing.T) {
			svc, corp, _, _, audit, now := samlWorld(t)
			ctx := context.Background()
			begin(t, svc, corp, "admin-ui")
			_, code, err := svc.AcceptSAML(ctx, "corp", "r")
			if err != nil {
				t.Fatal(err)
			}
			*now = now.Add(c.later)
			if token, _, err := svc.FinishSAML(ctx, code, c.app, c.secret); !errors.Is(err, application.ErrOIDCRejected) || token != "" {
				t.Fatalf("token %q, error %v", token, err)
			}
			wantSAMLReason(t, audit, c.reason)
			// Taken all the same.
			if _, _, err := svc.FinishSAML(ctx, code, "admin-ui", samlTabSecret); !errors.Is(err, application.ErrOIDCRejected) {
				t.Fatalf("a second try: %v", err)
			}
		})
	}
}

func TestSAMLFinish_ADisabledAccountIsRefused(t *testing.T) {
	svc, corp, _, store, audit, _ := samlWorld(t)
	ctx := context.Background()
	login := func() error {
		begin(t, svc, corp, "admin-ui")
		_, code, err := svc.AcceptSAML(ctx, "corp", "r")
		if err != nil {
			t.Fatal(err)
		}
		_, _, err = svc.FinishSAML(ctx, code, "admin-ui", samlTabSecret)
		return err
	}
	if err := login(); err != nil {
		t.Fatal(err)
	}
	u, err := store.GetByUsername(ctx, "saml:corp:7")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.DisableUser(ctx, u.ID, time.Now(), domain.AuditEvent{}); err != nil {
		t.Fatal(err)
	}
	if err := login(); !errors.Is(err, application.ErrOIDCRejected) {
		t.Fatalf("a disabled account: %v", err)
	}
	wantSAMLReason(t, audit, "account_disabled")
}
