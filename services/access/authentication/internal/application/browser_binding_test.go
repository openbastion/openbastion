package application_test

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/url"
	"testing"

	"github.com/openbastion/openbastion/services/access/authentication/internal/application"
)

func challengeOf(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// ADR-0243 rule 6: a federated login ends in the browser tab that began it. The attack: someone
// begins a login, authenticates as themselves, and has their victim open the return link.
func TestBrowserBinding_OnlyTheTabThatBeganALoginEndsIt(t *testing.T) {
	const mine, other = "secret-of-my-tab", "secret-of-another-tab"
	for name, c := range map[string]struct {
		challenge, secret string
		accepted          bool
	}{
		"the tab that began it":                          {challengeOf(mine), mine, true},
		"another tab, which began a login of its own":    {challengeOf(mine), other, false},
		"a tab that began none":                          {challengeOf(mine), "", false},
		"the digest in place of the secret":              {challengeOf(mine), challengeOf(mine), false},
		"begun without a tab, ended in one with its own": {"", other, false},
		"begun and ended without a tab (a script)":       {"", "", true},
	} {
		t.Run(name, func(t *testing.T) {
			svc, corp, _, _, audit := portalWorld(t)
			ctx := context.Background()
			u, err := svc.StartOIDCBound(ctx, "corp", application.ApplicationAdminUI, "", c.challenge)
			if err != nil {
				t.Fatal(err)
			}
			parsed, _ := url.Parse(u)
			state := parsed.Query().Get("state")
			token, _, err := svc.FinishOIDCBound(ctx, "code", state, application.ApplicationAdminUI, c.secret)
			if c.accepted {
				if err != nil || token == "" {
					t.Fatalf("refused: %v", err)
				}
				return
			}
			if !errors.Is(err, application.ErrOIDCRejected) || token != "" {
				t.Fatalf("token %q, error %v", token, err)
			}
			if len(corp.exchangedFor) != 0 {
				t.Fatal("the code was exchanged before the tab was checked")
			}
			if got := audit.last(t, application.ActionLoginRefused)["reason"]; got != "wrong_browser" {
				t.Fatalf("audited reason %q", got)
			}
			// Taken all the same: the right secret cannot be tried next.
			if _, _, err := svc.FinishOIDCBound(ctx, "code", state, application.ApplicationAdminUI, mine); !errors.Is(err, application.ErrOIDCRejected) {
				t.Fatalf("the attempt outlived the refusal: %v", err)
			}
		})
	}
}

func TestBrowserBinding_AChallengeThatIsNotADigestStartsNothing(t *testing.T) {
	svc, corp, _, _, _ := portalWorld(t)
	for _, bad := range []string{"short", challengeOf("x") + "A", challengeOf("x")[:42], challengeOf("x")[:42] + "=", challengeOf("x")[:42] + "/"} {
		if _, err := svc.StartOIDCBound(context.Background(), "corp", application.ApplicationAdminUI, "", bad); !errors.Is(err, application.ErrBadBrowserChallenge) {
			t.Fatalf("%q: %v", bad, err)
		}
	}
	if len(corp.authorized) != 0 {
		t.Fatal("a login was started")
	}
}
