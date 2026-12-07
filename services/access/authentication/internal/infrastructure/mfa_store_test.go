package infrastructure_test

// domain.MFARepository (ADR-0062) on both stores: what makes a code used once and a challenge
// end after its failures holds in memory and in PostgreSQL alike.

import (
	"bytes"
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
	"github.com/openbastion/openbastion/services/access/authentication/internal/infrastructure"
)

type mfaStore interface {
	domain.UserRepository
	domain.MFARepository
}

func mfaStores(t *testing.T) map[string]func(*testing.T) mfaStore {
	return map[string]func(*testing.T) mfaStore{
		"memory":   func(*testing.T) mfaStore { return infrastructure.NewInMemoryStore() },
		"postgres": func(t *testing.T) mfaStore { return infrastructure.NewPostgresStore(testDB(t)) },
	}
}

func TestPostgresMFA_AStepIsTakenOnce_AChallengeEndsAtItsLimit_ACodeIsTakenOnce(t *testing.T) {
	for name, open := range mfaStores(t) {
		t.Run(name, func(t *testing.T) {
			s, ctx := open(t), context.Background()
			id := fmt.Sprintf("user_mfa_%d", time.Now().UnixNano())
			if err := s.Create(ctx, &domain.User{ID: id, Username: id, DisplayName: id, PasswordHash: "x", Roles: []string{"platform-admin"}, IdentitySource: domain.SourceLocal}); err != nil {
				t.Fatal(err)
			}
			if sealed, last, err := s.TOTP(ctx, id); err != nil || sealed != nil || last != 0 {
				t.Fatalf("a new account: %x %d %v", sealed, last, err)
			}
			if took, _ := s.AdvanceTOTPStep(ctx, id, 10); took {
				t.Fatal("a step taken by an account with no secret")
			}
			if err := s.SetTOTP(ctx, id, []byte("sealed-secret"), 100); err != nil {
				t.Fatal(err)
			}
			for step, want := range map[int64]bool{100: false, 99: false} {
				if took, _ := s.AdvanceTOTPStep(ctx, id, step); took != want {
					t.Fatalf("step %d after 100: %v", step, took)
				}
			}
			if took, _ := s.AdvanceTOTPStep(ctx, id, 101); !took {
				t.Fatal("step 101 after 100 not taken")
			}
			if took, _ := s.AdvanceTOTPStep(ctx, id, 101); took {
				t.Fatal("step 101 taken twice")
			}
			if sealed, last, _ := s.TOTP(ctx, id); !bytes.Equal(sealed, []byte("sealed-secret")) || last != 101 {
				t.Fatalf("%q %d", sealed, last)
			}

			hash := []byte(fmt.Sprintf("challenge-%d-0123456789abcdef", time.Now().UnixNano()))
			if err := s.SaveChallenge(ctx, domain.MFAChallenge{Hash: hash, UserID: id, Roles: []string{"platform-admin"}, Kind: domain.MFAEnroll,
				LoginSource: domain.SourceLocal, LoginName: id, ExpiresAt: time.Now().Add(time.Minute)}); err != nil {
				t.Fatal(err)
			}
			if set, _ := s.SetPendingSecret(ctx, hash, []byte("pending"), []byte("code-hash")); !set {
				t.Fatal("first pending secret not set")
			}
			if set, _ := s.SetPendingSecret(ctx, hash, []byte("other"), []byte("other")); set {
				t.Fatal("a second pending secret replaced the first")
			}
			c, err := s.GetChallenge(ctx, hash)
			if err != nil || c.UserID != id || fmt.Sprint(c.Roles) != "[platform-admin]" || c.Kind != domain.MFAEnroll || string(c.PendingSecret) != "pending" || string(c.EnrollmentCodeHash) != "code-hash" {
				t.Fatalf("challenge %+v %v", c, err)
			}
			for i := 1; i <= 3; i++ {
				gone, err := s.FailChallenge(ctx, hash, 3)
				if err != nil || gone != (i == 3) {
					t.Fatalf("failure %d of 3: gone %v %v", i, gone, err)
				}
			}
			if _, err := s.GetChallenge(ctx, hash); err != domain.ErrChallengeNotFound {
				t.Fatalf("after its limit: %v", err)
			}

			now := time.Now()
			_ = s.PutEnrollmentCode(ctx, domain.SourceLDAP, id, []byte("old"), now.Add(time.Hour))
			_ = s.PutEnrollmentCode(ctx, domain.SourceLDAP, id, []byte("new"), now.Add(time.Hour))
			for code, want := range map[string]bool{"old": false, "new": true} {
				if ok, _ := s.EnrollmentCodeMatches(ctx, domain.SourceLDAP, id, []byte(code), now); ok != want {
					t.Fatalf("code %s: %v", code, ok)
				}
			}
			if ok, _ := s.EnrollmentCodeMatches(ctx, domain.SourceLocal, id, []byte("new"), now); ok {
				t.Fatal("a directory code matches the local account of the same name")
			}
			if ok, _ := s.TakeEnrollmentCode(ctx, domain.SourceLDAP, id, []byte("new"), now.Add(2*time.Hour)); ok {
				t.Fatal("an expired code taken")
			}
			if ok, _ := s.TakeEnrollmentCode(ctx, domain.SourceLDAP, id, []byte("new"), now); !ok {
				t.Fatal("the code not taken")
			}
			if ok, _ := s.TakeEnrollmentCode(ctx, domain.SourceLDAP, id, []byte("new"), now); ok {
				t.Fatal("the code taken twice")
			}
			if err := s.ResetTOTP(ctx, id); err != nil {
				t.Fatal(err)
			}
			if sealed, last, _ := s.TOTP(ctx, id); sealed != nil || last != 0 {
				t.Fatalf("after a reset: %q %d", sealed, last)
			}
		})
	}
}

// ADR-0066 on both stores: a verify challenge becomes a registration once; one key is revoked,
// the others stay; the last use of a key is kept.
func TestPostgresMFA_AChallengeBecomesARegistrationOnce_OneKeyIsRevoked_ItsLastUseIsKept(t *testing.T) {
	for name, open := range mfaStores(t) {
		t.Run(name, func(t *testing.T) {
			s, ctx := open(t), context.Background()
			id := fmt.Sprintf("user_keys_%d", time.Now().UnixNano())
			if err := s.Create(ctx, &domain.User{ID: id, Username: id, DisplayName: id, PasswordHash: "x", IdentitySource: domain.SourceLocal}); err != nil {
				t.Fatal(err)
			}
			hash := []byte(fmt.Sprintf("verify-%d-0123456789abcdef", time.Now().UnixNano()))
			_ = s.SaveChallenge(ctx, domain.MFAChallenge{Hash: hash, UserID: id, Kind: domain.MFAVerify, LoginSource: "local", LoginName: id,
				WebAuthnSession: []byte("login"), ExpiresAt: time.Now().Add(time.Minute)})
			if ok, _ := s.ToRegistration(ctx, hash, []byte("registration"), []byte("code")); !ok {
				t.Fatal("not converted")
			}
			if ok, _ := s.ToRegistration(ctx, hash, []byte("again"), []byte("code")); ok {
				t.Fatal("converted twice")
			}
			c, _ := s.GetChallenge(ctx, hash)
			if c.Kind != domain.MFAEnroll || string(c.WebAuthnSession) != "registration" || string(c.EnrollmentCodeHash) != "code" {
				t.Fatalf("after the conversion: %+v", c)
			}
			for _, k := range []string{"k1", "k2"} {
				if ok, _ := s.AddWebAuthnCredential(ctx, id, domain.WebAuthnCredential{ID: []byte(k + id), Data: []byte("{}")}, 5); !ok {
					t.Fatalf("add %s", k)
				}
			}
			used := time.Now().UTC().Truncate(time.Second)
			if err := s.UpdateWebAuthnCredential(ctx, id, domain.WebAuthnCredential{ID: []byte("k1" + id), Data: []byte("{}"), SignCount: 7, LastUsedAt: used}); err != nil {
				t.Fatal(err)
			}
			if ok, _ := s.RevokeWebAuthnCredential(ctx, id, []byte("k2"+id)); !ok {
				t.Fatal("not revoked")
			}
			if ok, _ := s.RevokeWebAuthnCredential(ctx, id, []byte("k2"+id)); ok {
				t.Fatal("revoked twice")
			}
			keys, _ := s.WebAuthnCredentials(ctx, id)
			if len(keys) != 1 || string(keys[0].ID) != "k1"+id || keys[0].SignCount != 7 || !keys[0].LastUsedAt.Equal(used) {
				t.Fatalf("keys after a revocation: %+v", keys)
			}
		})
	}
}

// ADR-0175: a key keeps the name given at its enrollment; a rename names one key of its account
// only; a login (UpdateWebAuthnCredential) keeps the name.
func TestPostgresMFA_AKeyKeepsItsName_ARenameNamesOneKeyOfItsAccount(t *testing.T) {
	for name, open := range mfaStores(t) {
		t.Run(name, func(t *testing.T) {
			s, ctx := open(t), context.Background()
			stamp := time.Now().UnixNano()
			alice, bob := fmt.Sprintf("user_names_a_%d", stamp), fmt.Sprintf("user_names_b_%d", stamp)
			for _, id := range []string{alice, bob} {
				if err := s.Create(ctx, &domain.User{ID: id, Username: id, DisplayName: id, PasswordHash: "x", IdentitySource: domain.SourceLocal}); err != nil {
					t.Fatal(err)
				}
			}
			ka, kb := []byte("ka"+alice), []byte("kb"+bob)
			if ok, _ := s.AddWebAuthnCredential(ctx, alice, domain.WebAuthnCredential{ID: ka, Data: []byte("{}"), Name: "Clé USB"}, 5); !ok {
				t.Fatal("add alice's key")
			}
			if ok, _ := s.AddWebAuthnCredential(ctx, bob, domain.WebAuthnCredential{ID: kb, Data: []byte("{}")}, 5); !ok {
				t.Fatal("add bob's key")
			}
			if keys, _ := s.WebAuthnCredentials(ctx, alice); len(keys) != 1 || keys[0].Name != "Clé USB" {
				t.Fatalf("alice's key at enrollment: %+v", keys)
			}
			if keys, _ := s.WebAuthnCredentials(ctx, bob); len(keys) != 1 || keys[0].Name != "" {
				t.Fatalf("a key enrolled without a name: %+v", keys)
			}
			if ok, err := s.RenameWebAuthnCredential(ctx, bob, ka, "pris"); ok || err != nil {
				t.Fatalf("bob renamed alice's key: %v %v", ok, err)
			}
			if ok, err := s.RenameWebAuthnCredential(ctx, alice, ka, "Bureau"); !ok || err != nil {
				t.Fatalf("rename: %v %v", ok, err)
			}
			if err := s.UpdateWebAuthnCredential(ctx, alice, domain.WebAuthnCredential{ID: ka, Data: []byte("{}"), SignCount: 3, LastUsedAt: time.Now()}); err != nil {
				t.Fatal(err)
			}
			if keys, _ := s.WebAuthnCredentials(ctx, alice); len(keys) != 1 || keys[0].Name != "Bureau" || keys[0].SignCount != 3 {
				t.Fatalf("after a rename and a login: %+v", keys)
			}
			if ok, _ := s.RenameWebAuthnCredential(ctx, alice, []byte("no-such-key"), "x"); ok {
				t.Fatal("renamed a key that does not exist")
			}
		})
	}
}
