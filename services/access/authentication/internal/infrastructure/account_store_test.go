package infrastructure_test

// domain.AccountRepository on both stores (ADR-0229): a page in the order of the names, never a
// wildcard of the client's; a code written for the state that was read; a code used once, whoever races.

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
)

type accountStore interface {
	adminStore
	domain.AccountRepository
}

func onBothAccountStores(t *testing.T, do func(t *testing.T, s accountStore, db *sql.DB)) {
	onBothStores(t, func(t *testing.T, s adminStore, db *sql.DB) { do(t, s.(accountStore), db) })
}

func revision(t *testing.T, s adminStore, id string) string {
	t.Helper()
	u, err := s.GetByID(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return u.Revision()
}

func TestSearchAccounts_APageInOrder_ByNameDisplayNameAndState(t *testing.T) {
	onBothAccountStores(t, func(t *testing.T, s accountStore, _ *sql.DB) {
		ctx, now, p := context.Background(), time.Now().UTC(), uniqueUsername("Srch")
		for i, u := range []domain.User{
			{Username: p + "_c", DisplayName: "Zoé 100%", PasswordHash: "h", Roles: []string{"dba"}},
			{Username: p + "_a", DisplayName: "Ann"},
			{Username: p + "_B", DisplayName: "Bob", PasswordHash: "h"},
			{Username: p + "_d", DisplayName: `Back\slash`, IdentitySource: domain.SourceLDAP, IdentityProvider: "corp", ExternalSubject: p},
		} {
			u.ID = fmt.Sprint(p, i)
			if err := s.Create(ctx, &u); err != nil {
				t.Fatal(err)
			}
		}
		if err := s.DisableUser(ctx, p+"2", now, domain.AuditEvent{Action: "x"}); err != nil {
			t.Fatal(err)
		}
		find := func(text, state string, offset, limit int) (names []string, total int) {
			page, total, err := s.SearchAccounts(ctx, domain.AccountSearch{Text: text, State: state, Offset: offset, Limit: limit})
			if err != nil {
				t.Fatal(err)
			}
			for _, a := range page {
				names = append(names, strings.TrimPrefix(a.Username, p+"_")+":"+a.State())
				if a.Revision != revision(t, s, a.ID) {
					t.Errorf("%s: the revision of the page is not that of the account", a.Username)
				}
			}
			return names, total
		}
		lower := strings.ToLower(p)
		for _, c := range []struct {
			text, state   string
			offset, limit int
			want          []string
			total         int
		}{
			{lower, "", 0, 50, []string{"B:disabled", "a:pending", "c:active", "d:active"}, 4},
			{lower, "", 1, 2, []string{"a:pending", "c:active"}, 4},
			{lower, "", 9, 2, nil, 4},
			{lower, "active", 0, 50, []string{"c:active", "d:active"}, 2},
			{lower, "pending", 0, 50, []string{"a:pending"}, 1},
			{lower, "disabled", 0, 50, []string{"B:disabled"}, 1},
			{lower + "%", "", 0, 50, nil, 0},
			{strings.Replace(lower, "_", "-", 1), "", 0, 50, nil, 0},
			{strings.Replace(lower, "r", "_", 1), "", 0, 50, nil, 0}, // "_" is a character, not any character
		} {
			if got, total := find(c.text, c.state, c.offset, c.limit); !slices.Equal(got, c.want) || total != c.total {
				t.Errorf("%+v: %v of %d", c, got, total)
			}
		}
		for text, want := range map[string]string{"zoé 100%": "c", `back\s`: "d"} {
			got, _ := find(text, "", 0, 50)
			if !slices.ContainsFunc(got, func(n string) bool { return n == want+":active" }) {
				t.Errorf("%q: %v", text, got)
			}
		}
	})
}

func TestActivationCode_ForTheStateThatWasRead_AndUsedOnce(t *testing.T) {
	onBothAccountStores(t, func(t *testing.T, s accountStore, _ *sql.DB) {
		ctx, now := context.Background(), time.Now().UTC().Truncate(time.Second)
		until := now.Add(time.Hour)
		u := &domain.User{ID: uniqueUsername("act"), DisplayName: "N", Roles: []string{"dba"}, IdentitySource: domain.SourceLocal}
		u.Username = u.ID
		hash := digest("code", u.ID)
		if err := s.CreateWithActivation(ctx, u, domain.ActivationCode{Hash: hash, ExpiresAt: until}); err != nil {
			t.Fatal(err)
		}
		if err := s.CreateWithActivation(ctx, &domain.User{ID: u.ID + "x", Username: u.Username}, domain.ActivationCode{Hash: hash, ExpiresAt: until}); !errors.Is(err, domain.ErrUsernameTaken) {
			t.Fatalf("%v", err)
		}
		has := func(id string, hash []byte, at time.Time, want bool) {
			t.Helper()
			if got, err := s.HasActivationCode(ctx, id, hash, at); got != want || err != nil {
				t.Fatalf("%t %v, want %t", got, err, want)
			}
		}
		has(u.ID, hash, now, true)
		has(u.ID, hash, until, false)
		has(u.ID, digest("other", u.ID), now, false)
		has(newUser(t, s), hash, now, false)

		read := revision(t, s, u.ID)
		if err := s.SetRoles(ctx, u.ID, []string{"dba"}, []string{"dba", "ops"}, nil); err != nil {
			t.Fatal(err)
		}
		has(u.ID, hash, now, false) // a role was added
		if err := s.PutActivationCode(ctx, u.ID, read, domain.ActivationCode{Hash: hash, ExpiresAt: until}); !errors.Is(err, domain.ErrUserChanged) {
			t.Fatalf("%v", err)
		}
		if err := s.PutActivationCode(ctx, u.ID, revision(t, s, u.ID), domain.ActivationCode{Hash: hash, ExpiresAt: until}); err != nil {
			t.Fatal(err)
		}
		if err := s.PutActivationCode(ctx, "nobody", "", domain.ActivationCode{Hash: hash, ExpiresAt: until}); !errors.Is(err, domain.ErrUserNotFound) {
			t.Fatalf("%v", err)
		}
		if err := s.SetRoles(ctx, u.ID, []string{"dba", "ops"}, []string{"ops"}, nil); err != nil {
			t.Fatal(err)
		}
		has(u.ID, hash, now, true) // one was taken away

		letIn(t, s, u.ID, now)
		for what, try := range map[string]func() (bool, error){
			"late":   func() (bool, error) { return s.Activate(ctx, u.ID, hash, "new", until) },
			"wrong":  func() (bool, error) { return s.Activate(ctx, u.ID, digest("other", u.ID), "new", now) },
			"nobody": func() (bool, error) { return s.Activate(ctx, "nobody", hash, "new", now) },
		} {
			if done, err := try(); done || err != nil {
				t.Fatalf("%s: %t %v", what, done, err)
			}
		}
		before, _ := s.GetByID(ctx, u.ID)
		if done, err := s.Activate(ctx, u.ID, hash, "new", now); !done || err != nil {
			t.Fatalf("%t %v", done, err)
		}
		after, _ := s.GetByID(ctx, u.ID)
		if after.PasswordHash != "new" || after.TokenEpoch != before.TokenEpoch+1 || !slices.Equal(after.Roles, []string{"ops"}) {
			t.Fatalf("%+v", after)
		}
		if left := whatLetsIn(t, s, u.ID, now); len(left) != 0 {
			t.Fatalf("left: %v", left)
		}
		if sealed, _, err := s.TOTP(ctx, u.ID); err != nil || sealed == nil {
			t.Fatalf("the second factor went with the password: %v", err)
		}
		if done, err := s.Activate(ctx, u.ID, hash, "again", now); done || err != nil {
			t.Fatalf("twice: %t %v", done, err)
		}
	})
}

func TestActivationCode_ADisabledAccountIsNotActivated_NorEnabledOnAStateOfBefore(t *testing.T) {
	onBothAccountStores(t, func(t *testing.T, s accountStore, db *sql.DB) {
		ctx, now, id := context.Background(), time.Now().UTC(), newUser(t, s, "dba")
		code := domain.ActivationCode{Hash: digest("code", id), ExpiresAt: now.Add(time.Hour)}
		cut := func() {
			if err := s.DisableUser(ctx, id, now, domain.AuditEvent{Action: "x"}); err != nil {
				t.Fatal(err)
			}
		}
		if err := s.PutActivationCode(ctx, id, "", code); err != nil {
			t.Fatal(err)
		}
		cut()
		if has, _ := s.HasActivationCode(ctx, id, code.Hash, now); has {
			t.Fatal("the code outlived the account's access")
		}
		if err := s.PutActivationCode(ctx, id, "", code); err != nil { // as if it had been written since
			t.Fatal(err)
		}
		if done, err := s.Activate(ctx, id, code.Hash, "new", now); done || err != nil {
			t.Fatalf("%t %v", done, err)
		}
		read := revision(t, s, id)
		cut() // another administrator cuts it again
		if err := s.EnableUser(ctx, id, read); !errors.Is(err, domain.ErrUserChanged) {
			t.Fatalf("%v", err)
		}
		if u, _ := s.GetByID(ctx, id); u.DisabledAt == nil {
			t.Fatal("enabled")
		}
		if err := s.EnableUser(ctx, id, revision(t, s, id)); err != nil {
			t.Fatal(err)
		}
	})
}

func TestActivationCode_RacedByTwenty_HasOneWinner(t *testing.T) {
	onBothAccountStores(t, func(t *testing.T, s accountStore, _ *sql.DB) {
		ctx, now, id := context.Background(), time.Now().UTC(), newUser(t, s, "dba")
		hash := digest("code", id)
		if err := s.PutActivationCode(ctx, id, "", domain.ActivationCode{Hash: hash, ExpiresAt: now.Add(time.Hour)}); err != nil {
			t.Fatal(err)
		}
		var won atomic.Int32
		var wg sync.WaitGroup
		for i := range 20 {
			wg.Go(func() {
				done, err := s.Activate(ctx, id, hash, fmt.Sprint("h", i), now)
				if err != nil {
					t.Error(err)
				}
				if done {
					won.Add(1)
				}
			})
		}
		wg.Wait()
		if won.Load() != 1 {
			t.Fatalf("%d winners", won.Load())
		}
	})
}

// A gesture on an account, or on a policy (ADR-0231, ADR-0232), is kept with its target and its words, and read back whole.
func TestMFAActionChallenge_OnAnAccount_IsKeptWhole_AndNeverAsAGrant(t *testing.T) {
	onBothAccountStores(t, func(t *testing.T, s accountStore, _ *sql.DB) {
		ctx, id, now := context.Background(), newUser(t, s), time.Now().UTC()
		for _, action := range []string{domain.ActionUserCreate, domain.ActionUserUpdate, domain.ActionUserEnable, domain.ActionUserReset, domain.ActionPolicyWithdraw, domain.ActionPolicyCreate} {
			c := domain.MFAActionChallenge{Hash: digest(action, id), Factors: []string{"totp"}, ExpiresAt: now.Add(time.Minute),
				Binding: domain.MFAActionGrantBinding{UserID: id, Action: action, Target: "user_x", RequestDigest: fmt.Sprintf("%x", digest("words", id))}}
			if err := s.SaveActionChallenge(ctx, c); err != nil {
				t.Fatalf("%s: %v", action, err)
			}
			if got, err := s.GetActionChallenge(ctx, c.Hash); err != nil || got.Binding != c.Binding {
				t.Fatalf("%s: %+v %v", action, got, err)
			}
			if err := s.SaveActionGrant(ctx, domain.MFAActionGrant{Hash: c.Hash, UserID: id, SessionID: "s", AccountID: "a", Protocol: "ssh", Action: action, ExpiresAt: c.ExpiresAt}); err == nil {
				t.Fatalf("%s: a grant was kept", action)
			}
		}
	})
}
