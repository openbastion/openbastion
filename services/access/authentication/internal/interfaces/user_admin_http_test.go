package interfaces

// ADR-0229: what the routes of the account administration answer, and /auth/v1/verify, which never
// says that a token is refused when it could not be checked.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/refusalbudget"
	"github.com/openbastion/openbastion/services/access/authentication/internal/application"
	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
	"github.com/openbastion/openbastion/services/access/authentication/internal/infrastructure"
)

type switchedAudit struct{ down bool }

func (a *switchedAudit) EmitEvent(context.Context, string, string, string, string, bool) error {
	if a.down {
		return errors.New("audit-service: connection refused")
	}
	return nil
}

type switchedUsers struct {
	domain.UserRepository
	down bool
}

func (u *switchedUsers) GetByID(ctx context.Context, id string) (*domain.User, error) {
	if u.down {
		return nil, errors.New("connection refused")
	}
	return u.UserRepository.GetByID(ctx, id)
}

func TestUserAdministrationHTTP(t *testing.T) {
	store, audit := infrastructure.NewInMemoryStore(), &switchedAudit{}
	users := &switchedUsers{UserRepository: store}
	key, _ := infrastructure.GenerateSigningKey()
	svc := application.NewAuthenticationService(users, infrastructure.Argon2Hasher{}, infrastructure.NewTokenIssuer(key), time.Hour).
		WithAudit(audit, refusalbudget.New(10, 10)).WithUserAdministration(store)
	ts := httptest.NewServer(NewHTTPServer(svc).Routes())
	t.Cleanup(ts.Close)
	if err := store.Create(context.Background(), &domain.User{ID: "u_dir", Username: "ldap:1", IdentitySource: domain.SourceLDAP}); err != nil {
		t.Fatal(err)
	}
	step := func(path, body string, status int, want string) string {
		t.Helper()
		res, got := post(t, ts, path, body)
		if res.StatusCode != status || !strings.Contains(got, want) {
			t.Fatalf("%s %s: %d %q, want %d %q", path, body, res.StatusCode, got, status, want)
		}
		return got
	}
	const reason = `"reason":"left the company"`
	audit.down = true
	step("/auth/v1/users", `{"username":"dba","password":"dba-pass","roles":["dba"]}`, 503, "nothing was done")
	audit.down = false
	step("/auth/v1/users", `{"username":"dba","password":"dba-pass","roles":["dba"]}`, 201, "")
	step("/auth/v1/users", `{"username":"dba","password":"dba-pass","roles":["dba"]}`, 400, "taken")
	var login struct{ AccessToken string }
	_ = json.Unmarshal([]byte(step("/auth/v1/login", `{"username":"dba","password":"dba-pass"}`, 200, "")), &login)
	verify := `{"token":"` + login.AccessToken + `"}`
	step("/auth/v1/verify", verify, 200, `"roles":["dba"],"secondFactor":false`)
	owner, _ := store.GetByUsername(context.Background(), "dba")
	strong, _ := infrastructure.NewTokenIssuer(key).Issue(owner.ID, owner.Username, owner.Roles, owner.TokenEpoch, true, time.Now().Add(time.Hour)) // ADR-0236
	step("/auth/v1/verify", `{"token":"`+strong+`"}`, 200, `"roles":["dba"],"secondFactor":true`)
	users.down = true
	step("/auth/v1/verify", verify, 503, "cannot be checked now")
	step("/auth/v1/verify", `{"token":"forged"}`, 401, "")
	users.down = false

	step("/auth/v1/users/roles", `{"username":"dba",`+reason+`}`, 400, "roles is required")
	step("/auth/v1/users/roles", `{"username":"dba","roles":["A,B"],`+reason+`}`, 400, "role name")
	step("/auth/v1/users/roles", `{"username":"ldap:1","roles":["dba"],`+reason+`}`, 409, "identity provider")
	step("/auth/v1/users/roles", `{"username":"dba","roles":["dba"],`+reason+`}`, 200, `{"added":[],"removed":[]}`)
	audit.down = true
	step("/auth/v1/users/roles", `{"username":"dba","roles":["ops"],`+reason+`}`, 503, "nothing was done")
	step("/auth/v1/users/roles", `{"username":"dba","roles":[],`+reason+`}`, 200, `{"added":[],"removed":["dba"]}`)
	step("/auth/v1/verify", verify, 200, `"roles":[]`)
	step("/auth/v1/users/disable", `{"username":"dba",`+reason+`}`, 204, "")
	step("/auth/v1/verify", verify, 401, "")
	step("/auth/v1/users/enable", `{"username":"dba",`+reason+`}`, 503, "nothing was done")
	audit.down = false
	step("/auth/v1/login", `{"username":"dba","password":"dba-pass"}`, 401, "")
	step("/auth/v1/users/enable", `{"username":"dba",`+reason+`}`, 200, `{"enabled":true}`)
	step("/auth/v1/users/enable", `{"username":"dba",`+reason+`}`, 200, `{"enabled":false}`)
	step("/auth/v1/login", `{"username":"dba","password":"dba-pass"}`, 200, "")
	for _, path := range []string{"/auth/v1/users/disable", "/auth/v1/users/enable", "/auth/v1/users/roles"} {
		step(path, `{"username":"ghost","roles":[],`+reason+`}`, 404, "no such account")
		step(path, `{"username":"dba","roles":[],"reason":"short"}`, 400, "reason")
		if res, err := http.Get(ts.URL + path); err != nil || res.StatusCode != http.StatusMethodNotAllowed {
			t.Fatalf("GET %s: %v %v", path, res, err)
		}
	}
}
