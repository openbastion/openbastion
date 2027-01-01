package application_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/authentication/internal/application"
	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
)

// ADR-0252: only a secret made here says anything; whoever knows none makes no alert.
func TestSCIMSilence_ASecretOfBeforeIsToldAndAnUnknownOneIsNot(t *testing.T) {
	ctx, w := context.Background(), newSCIMWorld(t, false)
	start := *w.now
	said := func() int {
		t.Helper()
		if err := w.svc.TellSCIMSilences(ctx, start); err != nil {
			t.Fatal(err)
		}
		n, err := w.svc.SendOwedAudit(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	old, oldToken, err := w.svc.CreateSCIMToken(ctx, "admin-cli", "corp", 60)
	if err != nil {
		t.Fatal(err)
	}
	refuse := func(secret string) {
		t.Helper()
		if _, err := w.svc.AuthenticateSCIM(ctx, secret); !errors.Is(err, application.ErrSCIMUnauthorized) {
			t.Fatalf("not refused: %v", err)
		}
	}
	for i := range 10_000 {
		refuse(fmt.Sprintf("obscim_%d", i))
	}
	if n := said(); n != 0 {
		t.Fatalf("%d said for secrets nobody made", n)
	}
	next, _, err := w.svc.CreateSCIMToken(ctx, "admin-cli", "corp", 60)
	if err != nil {
		t.Fatal(err)
	}
	if err := w.svc.RevokeSCIMToken(ctx, "admin-cli", oldToken.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := w.svc.SendOwedAudit(ctx); err != nil {
		t.Fatal(err)
	}
	refuse(old)
	if n := said(); n != 1 {
		t.Fatalf("%d said", n)
	}
	last := w.audit.detailed[len(w.audit.detailed)-1]
	if last.action != application.ActionSCIMProviderSilent || last.resourceID != "corp" || last.details["reason"] != "secret_refused" ||
		last.details["scim_token"] != oldToken.ID || last.details["since"] != "" {
		t.Fatalf("%+v", last)
	}
	refuse(old)
	if n := said(); n != 0 {
		t.Fatal("said twice")
	}
	if _, err := w.svc.AuthenticateSCIM(ctx, next); err != nil {
		t.Fatal(err)
	}
	if n := said(); n != 1 {
		t.Fatalf("%d said of its return", n)
	}
	last = w.audit.detailed[len(w.audit.detailed)-1]
	if last.action != application.ActionSCIMProviderHeard || last.details["heard_at"] == "" {
		t.Fatalf("%+v", last)
	}
}

// What a provider declares is what it is held to, once this service has been there an hour to hear it.
func TestSCIMSilence_IsSuspectedByTheThresholdOfTheProvider(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct {
		hours int
		up    time.Duration
		want  int
	}{
		"its threshold is past":           {2, 2 * time.Hour, 1},
		"it is not":                       {4, 2 * time.Hour, 0},
		"it has none":                     {0, 2 * time.Hour, 0},
		"this service has just come back": {2, 59 * time.Minute, 0},
	} {
		t.Run(name, func(t *testing.T) {
			w := newSCIMWorldWith(t, application.SCIMOptions{SilenceAlertHours: c.hours})
			*w.now = w.now.Add(-3 * time.Hour)
			if _, _, err := w.svc.CreateSCIMToken(ctx, "admin-cli", "corp", 60); err != nil {
				t.Fatal(err)
			}
			*w.now = w.now.Add(3 * time.Hour)
			if err := w.svc.TellSCIMSilences(ctx, w.now.Add(-c.up)); err != nil {
				t.Fatal(err)
			}
			if n, err := w.svc.SendOwedAudit(ctx); err != nil || n != c.want {
				t.Fatalf("%d said, want %d (%v)", n, c.want, err)
			}
		})
	}
}

// A valid secret of a provider that no longer declares SCIM is refused too: declared again, it was
// never one of before.
func TestSCIMSilence_ASecretRefusedForItsProviderIsNotOneOfBefore(t *testing.T) {
	ctx, w := context.Background(), newSCIMWorld(t, false)
	secret := "obscim_of-plain"
	hash := sha256.Sum256([]byte(secret))
	if err := w.store.SaveSCIMToken(ctx, domain.SCIMToken{ID: "t", Provider: "plain", Hash: hash[:], CreatedAt: *w.now, ExpiresAt: w.now.Add(time.Hour)}, 2); err != nil {
		t.Fatal(err)
	}
	if _, err := w.svc.AuthenticateSCIM(ctx, secret); !errors.Is(err, application.ErrSCIMUnauthorized) {
		t.Fatal(err)
	}
	if got, err := w.store.SCIMTokenByHash(ctx, hash[:]); err != nil || got.RefusedAt != nil {
		t.Fatalf("%+v %v", got, err)
	}
}
