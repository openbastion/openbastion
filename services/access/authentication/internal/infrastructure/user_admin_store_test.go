package infrastructure_test

// ADR-0229, on both stores: what a disabling takes with it and what it leaves, all of it or nothing;
// the roles changed only if they are those that were read; an owed event given to one at a time, and
// kept until it was taken.

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/authentication/internal/application"
	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
	"github.com/openbastion/openbastion/services/access/authentication/internal/infrastructure"
)

type adminStore interface {
	domain.UserRepository
	domain.UserAdministrationRepository
	domain.MFARepository
	domain.MFAActionRepository
	domain.LoginApprovalRepository
	domain.TrustedDeviceRepository
}

func onBothStores(t *testing.T, do func(t *testing.T, s adminStore, db *sql.DB)) {
	t.Run("memory", func(t *testing.T) { do(t, infrastructure.NewInMemoryStore(), nil) })
	t.Run("postgres", func(t *testing.T) {
		db := testDB(t)
		if _, err := db.Exec(`DELETE FROM authentication_audit_owed`); err != nil {
			t.Fatal(err)
		}
		do(t, infrastructure.NewPostgresStore(db), db)
	})
}

func newUser(t *testing.T, s adminStore, roles ...string) string {
	t.Helper()
	name := uniqueUsername("adr229")
	if err := s.Create(context.Background(), &domain.User{ID: name, Username: name, Roles: roles, IdentitySource: domain.SourceLocal}); err != nil {
		t.Fatal(err)
	}
	return name
}

func digest(what, id string) []byte {
	h := sha256.Sum256([]byte(what + id))
	return h[:]
}

func actionGrantOf(id string, now time.Time) domain.MFAActionGrant {
	return domain.MFAActionGrant{Hash: digest("grant", id), UserID: id, SessionID: "s", AccountID: "a", Protocol: "ssh", Action: "secret:inject", ExpiresAt: now.Add(time.Hour)}
}

// letIn gives id one of everything a disabling must take away, and a second factor, which it leaves.
func letIn(t *testing.T, s adminStore, id string, now time.Time) {
	t.Helper()
	ctx, later, grant := context.Background(), now.Add(time.Hour), actionGrantOf(id, now)
	for _, err := range []error{
		s.SaveChallenge(ctx, domain.MFAChallenge{Hash: digest("login", id), UserID: id, Kind: domain.MFAVerify, LoginSource: "local", LoginName: id, ExpiresAt: later}),
		s.CreateLoginApproval(ctx, domain.LoginApproval{ID: "la_" + id, UserID: id, ChallengeHash: digest("login", id), NumberHash: digest("number", id), Application: "admin", SourceAddress: "192.0.2.10", RequestedAt: now, ExpiresAt: later}, 3),
		s.CreateTrustedDevice(ctx, domain.TrustedDevice{ID: digest("device id", id)[:16], UserID: id, TokenHash: digest("device", id), Name: "n", CreatedAt: now, LastUsedAt: now, ExpiresAt: later}, 10),
		s.SaveActionChallenge(ctx, domain.MFAActionChallenge{Hash: digest("action", id), Binding: actionGrantBinding(grant), Factors: []string{"totp"}, ExpiresAt: later}),
		s.SaveActionGrant(ctx, grant),
		s.SetTOTP(ctx, id, []byte("sealed"), 1),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
}

// whatLetsIn is what is left of letIn, the second factor aside. It uses the grant.
func whatLetsIn(t *testing.T, s adminStore, id string, now time.Time) (left []string) {
	t.Helper()
	ctx := context.Background()
	if _, err := s.GetChallenge(ctx, digest("login", id)); err == nil {
		left = append(left, "challenge")
	}
	if _, ok, err := s.PendingLoginApproval(ctx, id, now); err != nil {
		t.Fatal(err)
	} else if ok {
		left = append(left, "approval")
	}
	if _, ok, err := s.TrustedDeviceOwner(ctx, digest("device", id), now); err != nil {
		t.Fatal(err)
	} else if ok {
		left = append(left, "device")
	}
	if _, err := s.GetActionChallenge(ctx, digest("action", id)); err == nil {
		left = append(left, "action challenge")
	}
	if ok, err := s.ConsumeActionGrant(ctx, digest("grant", id), actionGrantBinding(actionGrantOf(id, now)), now); err != nil {
		t.Fatal(err)
	} else if ok {
		left = append(left, "action grant")
	}
	return left
}

func TestDisableUser_TakesWhatLetsIn_LeavesTheRest_AndTheOtherAccounts(t *testing.T) {
	onBothStores(t, func(t *testing.T, s adminStore, db *sql.DB) {
		ctx, now := context.Background(), time.Now().UTC().Truncate(time.Microsecond)
		id, other := newUser(t, s, "dba"), newUser(t, s, "dba")
		letIn(t, s, id, now)
		letIn(t, s, other, now)
		if err := s.DisableUser(ctx, id, now, domain.AuditEvent{ActorID: "a", Action: "x", ResourceType: "account", ResourceID: id}); err != nil {
			t.Fatal(err)
		}
		if left := whatLetsIn(t, s, id, now); len(left) != 0 {
			t.Errorf("left: %v", left)
		}
		if left := whatLetsIn(t, s, other, now); len(left) != 5 {
			t.Errorf("another account keeps only %v", left)
		}
		if sealed, _, err := s.TOTP(ctx, id); err != nil || string(sealed) != "sealed" {
			t.Errorf("the second factor went: %q %v", sealed, err)
		}
		u, _ := s.GetByID(ctx, id)
		if u.DisabledAt == nil || !u.DisabledAt.Equal(now) || u.TokenEpoch != 1 || !slices.Equal(u.Roles, []string{"dba"}) {
			t.Fatalf("%+v", u)
		}
		if db != nil {
			var told int
			if err := db.QueryRow(`SELECT count(*) FROM authentication_access_changes WHERE subject = $1`, id).Scan(&told); err != nil || told != 1 {
				t.Errorf("told to the Session Broker: %d %v", told, err)
			}
		}
		// Again: the first date, one more epoch.
		if err := s.DisableUser(ctx, id, now.Add(time.Hour), domain.AuditEvent{}); err != nil {
			t.Fatal(err)
		}
		if u, _ := s.GetByUsername(ctx, id); !u.DisabledAt.Equal(now) || u.TokenEpoch != 2 {
			t.Fatalf("again: %+v", u)
		}
		if err := s.EnableUser(ctx, id, ""); err != nil {
			t.Fatal(err)
		}
		if u, _ := s.GetByID(ctx, id); u.DisabledAt != nil || u.TokenEpoch != 3 {
			t.Fatalf("enabled: %+v", u)
		}
		if err := s.DisableUser(ctx, "nobody", now, domain.AuditEvent{}); !errors.Is(err, domain.ErrUserNotFound) {
			t.Errorf("disable nobody: %v", err)
		}
		if err := s.EnableUser(ctx, "nobody", ""); !errors.Is(err, domain.ErrUserNotFound) {
			t.Errorf("enable nobody: %v", err)
		}
	})
}

func TestSetRoles_OnlyIfTheRolesAreThoseThatWereRead(t *testing.T) {
	onBothStores(t, func(t *testing.T, s adminStore, db *sql.DB) {
		ctx := context.Background()
		id := newUser(t, s, "a", "b")
		if err := s.SetRoles(ctx, id, []string{"a"}, []string{"c"}, &domain.AuditEvent{Action: "x"}); !errors.Is(err, domain.ErrUserChanged) {
			t.Fatalf("not those that were read: %v", err)
		}
		if _, due, _ := s.NextOwedAudit(ctx, time.Minute); due {
			t.Fatal("an event is owed for a change that was refused")
		}
		if err := s.SetRoles(ctx, id, []string{"b", "a"}, nil, nil); err != nil { // a set: the order is nothing
			t.Fatal(err)
		}
		if u, _ := s.GetByID(ctx, id); len(u.Roles) != 0 || u.TokenEpoch != 0 {
			t.Fatalf("%+v", u)
		}
		if err := s.SetRoles(ctx, "nobody", nil, nil, nil); !errors.Is(err, domain.ErrUserNotFound) {
			t.Fatalf("nobody: %v", err)
		}
		if db != nil {
			var told int
			if err := db.QueryRow(`SELECT count(*) FROM authentication_access_changes WHERE subject = $1`, id).Scan(&told); err != nil || told != 1 {
				t.Errorf("told to the Session Broker: %d %v", told, err)
			}
		}
	})
}

func TestOwedAudit_OneAtATime_OldestFirst_ARefusedOneGoesBehind_AndKeptUntilTaken(t *testing.T) {
	onBothStores(t, func(t *testing.T, s adminStore, _ *sql.DB) {
		ctx := context.Background()
		id := newUser(t, s)
		details := map[string]string{"reason": "é \"quoted\"", "user_id": id}
		owe := func(action string) {
			t.Helper()
			if err := s.DisableUser(ctx, id, time.Now(), domain.AuditEvent{ActorID: "admin-cli", Action: action, ResourceType: "account", ResourceID: id, Details: details}); err != nil {
				t.Fatal(err)
			}
		}
		for i := range 3 {
			owe(fmt.Sprint("e", i))
		}
		next := func(lease time.Duration) domain.AuditEvent {
			t.Helper()
			e, due, err := s.NextOwedAudit(ctx, lease)
			if err != nil || !due {
				t.Fatalf("%v %v", due, err)
			}
			return e
		}
		first := next(time.Minute)
		if first.Action != "e0" || first.ActorID != "admin-cli" || first.ResourceType != "account" || first.ResourceID != id || !reflect.DeepEqual(first.Details, details) {
			t.Fatalf("%+v", first)
		}
		second := next(time.Minute)
		if second.Action != "e1" {
			t.Fatalf("held back by the one before: %+v", second)
		}
		if err := s.OwedAuditSent(ctx, second.Seq); err != nil {
			t.Fatal(err)
		}
		if e := next(time.Minute); e.Action != "e2" {
			t.Fatalf("%+v", e)
		}
		if e, due, _ := s.NextOwedAudit(ctx, time.Minute); due {
			t.Fatalf("given twice within its lease: %+v", e)
		}
		// The short lease comes last: nothing after it has to finish before it ends, however slow the
		// machine is.
		const lease = 50 * time.Millisecond
		owe("e3")
		refused := next(lease)
		if refused.Action != "e3" {
			t.Fatalf("%+v", refused)
		}
		time.Sleep(2 * lease)
		if e := next(time.Minute); e.Seq != refused.Seq {
			t.Fatalf("not sent, and not given again: %+v", e)
		}
	})
}

func TestOwedAudit_TwoReplicasNeverHoldTheSameEvent(t *testing.T) {
	onBothStores(t, func(t *testing.T, s adminStore, _ *sql.DB) {
		ctx := context.Background()
		id := newUser(t, s)
		const events = 20
		for range events {
			if err := s.DisableUser(ctx, id, time.Now(), domain.AuditEvent{Action: "x"}); err != nil {
				t.Fatal(err)
			}
		}
		var mu sync.Mutex
		given := map[int64]int{}
		var wg sync.WaitGroup
		for range 8 {
			wg.Go(func() {
				for {
					e, due, err := s.NextOwedAudit(ctx, time.Minute)
					if err != nil {
						t.Error(err)
					}
					if !due {
						return
					}
					mu.Lock()
					given[e.Seq]++
					mu.Unlock()
				}
			})
		}
		wg.Wait()
		for seq, n := range given {
			if n != 1 {
				t.Errorf("event %d given %d times", seq, n)
			}
		}
		if len(given) == 0 {
			t.Error("nothing given")
		}
	})
}

// All of it or nothing: the event cannot be kept, so nothing else is done.
func TestPostgres_ADisablingIsAllOrNothing(t *testing.T) {
	db := testDB(t)
	s := infrastructure.NewPostgresStore(db)
	ctx, now := context.Background(), time.Now().UTC()
	id := newUser(t, s, "dba")
	letIn(t, s, id, now)
	if _, err := db.Exec(`ALTER TABLE authentication_audit_owed RENAME TO authentication_audit_owed_away`); err != nil {
		t.Fatal(err)
	}
	back := sync.OnceFunc(func() {
		if _, err := db.Exec(`ALTER TABLE authentication_audit_owed_away RENAME TO authentication_audit_owed`); err != nil {
			t.Error(err)
		}
	})
	defer back()
	if err := s.DisableUser(ctx, id, now, domain.AuditEvent{Action: "x"}); err == nil {
		t.Fatal("disabled without its event kept")
	}
	if err := s.SetRoles(ctx, id, []string{"dba"}, nil, &domain.AuditEvent{Action: "x"}); err == nil {
		t.Fatal("roles changed without the event kept")
	}
	back()
	u, _ := s.GetByID(ctx, id)
	if u.DisabledAt != nil || u.TokenEpoch != 0 || !slices.Equal(u.Roles, []string{"dba"}) {
		t.Fatalf("half done: %+v", u)
	}
	if left := whatLetsIn(t, s, id, now); len(left) != 5 {
		t.Fatalf("half done: only %v is left", left)
	}
}

// Disabled by hand in the database, as before this command existed: refused at once, and its tokens
// stay refused once the command enables it.
func TestPostgres_AnAccountDisabledByHand_ItsTokensStayRefusedOnceEnabled(t *testing.T) {
	db := testDB(t)
	s := infrastructure.NewPostgresStore(db)
	ctx := context.Background()
	id := newUser(t, s, "dba")
	key, _ := infrastructure.GenerateSigningKey()
	tokens := infrastructure.NewTokenIssuer(key)
	svc := application.NewAuthenticationService(s, infrastructure.Argon2Hasher{}, tokens, time.Hour).WithUserAdministration(s)
	token, err := tokens.Issue(id, id, []string{"dba"}, 0, false, time.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, _, err := svc.VerifyToken(ctx, token); err != nil {
		t.Fatalf("before: %v", err)
	}
	if _, err := db.Exec(`UPDATE users SET disabled_at = now() WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}
	if _, _, _, _, err := svc.VerifyToken(ctx, token); !errors.Is(err, application.ErrTokenRevoked) {
		t.Fatalf("disabled by hand: %v", err)
	}
	if done, err := svc.EnableUser(ctx, "admin-cli", id, "came back to the team"); err != nil || !done {
		t.Fatalf("enable: %v %v", done, err)
	}
	if _, _, _, _, err := svc.VerifyToken(ctx, token); !errors.Is(err, application.ErrTokenRevoked) {
		t.Fatalf("then enabled: %v", err)
	}
}
