package interfaces

// ADR-0229 §3: each refusal of the account administration has its word, which the Gateway relays, and
// what cannot be done now is a 503 that says nothing of why.

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/refusalbudget"
	"github.com/openbastion/openbastion/services/access/authentication/internal/application"
	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
	"github.com/openbastion/openbastion/services/access/authentication/internal/infrastructure"
)

func TestAccountsHTTP(t *testing.T) {
	store, audit := infrastructure.NewInMemoryStore(), &switchedAudit{}
	users := &switchedUsers{UserRepository: store}
	key, _ := infrastructure.GenerateSigningKey()
	svc := application.NewAuthenticationService(users, infrastructure.Argon2Hasher{}, infrastructure.NewTokenIssuer(key), time.Hour).
		WithAudit(audit, refusalbudget.New(10, 10)).WithUserAdministration(store)
	ts := httptest.NewServer(NewHTTPServer(svc).Routes())
	t.Cleanup(ts.Close)
	for _, u := range []domain.User{{ID: "u_dba", Username: "dba", PasswordHash: "x", Roles: []string{"dba"}, IdentitySource: domain.SourceLocal},
		{ID: "u_dir", Username: "ldap:1", IdentitySource: domain.SourceLDAP}} {
		if err := store.Create(context.Background(), &u); err != nil {
			t.Fatal(err)
		}
	}
	const root = "/auth/v1/internal/accounts"
	step := func(path, body string, status int, want string) string {
		t.Helper()
		res, got := post(t, ts, path, body)
		if res.StatusCode != status || !strings.Contains(got, want) {
			t.Fatalf("%s %s: %d %q, want %d %q", path, body, res.StatusCode, got, status, want)
		}
		if status == 200 && res.Header.Get("Cache-Control") != "no-store" {
			t.Fatalf("%s may be stored", path)
		}
		return got
	}
	read := func(id string, status int) (a accountResponse) {
		t.Helper()
		res, err := ts.Client().Get(ts.URL + root + "/" + id)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.StatusCode != status {
			t.Fatalf("%s: %d, want %d", id, res.StatusCode, status)
		}
		_ = json.NewDecoder(res.Body).Decode(&a)
		return a
	}
	change := func(actor, id, more string) string {
		return `{"actor_user_id":"` + actor + `","revision":"` + read(id, 200).Revision + `","reason":"left the company"` + more + `}`
	}
	step(root+"/search", `{"text":"db","state":"active","page":1}`, 200, `"page":1,"page_size":50,"total":1,"accounts":[{"id":"u_dba"`)
	step(root+"/search", `{"text":"nobody","page":1}`, 200, `"accounts":[]`)
	step(root+"/search", `{}`, 400, "invalid_search")
	read("nobody", 404)

	newcomer := `{"actor_user_id":"u_adm","username":"newcomer","display_name":"New","roles":["dba"],"reason":"joined the team"}`
	step(root, newcomer, 403, "second_factor_unavailable")
	step(root, strings.Replace(newcomer, "u_adm", "", 1), 400, "actor_user_id")
	step(root, strings.Replace(newcomer, "newcomer", "dba", 1), 409, "username_taken")
	step(root, strings.Replace(newcomer, "joined the team", "x", 1), 400, "reason")
	step(root+"/u_dba/activation-code", change("u_adm", "u_dba", ""), 403, "second_factor_unavailable")
	step(root+"/u_dir/activation-code", change("u_adm", "u_dir", ""), 409, "account_not_local")
	step(root+"/u_dir/roles", change("u_adm", "u_dir", `,"roles":["dba"]`), 409, "roles_from_provider")
	step(root+"/u_dba/roles", change("u_adm", "u_dba", ""), 400, "roles is required")
	step(root+"/u_dba/disable", change("u_dba", "u_dba", ""), 403, "own_account")
	step(root+"/nobody/disable", change("u_adm", "u_dba", ""), 404, "no_such_account")
	stale := change("u_adm", "u_dba", "")
	step(root+"/u_dba/roles", change("u_adm", "u_dba", `,"roles":[]`), 200, `"roles":[]`)
	step(root+"/u_dba/disable", stale, 409, "account_changed")
	step(root+"/u_dba/disable", change("u_adm", "u_dba", ""), 200, `"state":"disabled"`)
	step(root+"/u_dba/activation-code", change("u_adm", "u_dba", ""), 409, "account_disabled")
	step(root+"/u_dba/enable", change("u_adm", "u_dba", ""), 403, "second_factor_unavailable")
	step("/auth/v1/users/activation-code", `{"username":"dba","reason":"left the company"}`, 409, "disabled")
	step("/auth/v1/users/enable", `{"username":"dba","reason":"came back to us"}`, 200, "")

	const proof = "/auth/v1/internal/policy-proof" // ADR-0231
	step(proof, `{"actor_user_id":"u_adm","policy_id":"p","reason":"the incident is over"}`, 403, "second_factor_unavailable")
	step(proof, `{"actor_user_id":"","policy_id":"p","reason":"the incident is over"}`, 400, "required")
	step(proof, `{"actor_user_id":"u_adm","policy_id":"","reason":"the incident is over"}`, 400, "required")
	step(proof, `{"actor_user_id":"u_adm","policy_id":"p"}`, 400, "required")

	const policy = `{"name":"n","role":"r","resource_pattern":"x","action_pattern":"y","effect":"allow"}` // ADR-0232
	step(proof, `{"actor_user_id":"u_adm","creates":`+policy+`}`, 403, "second_factor_unavailable")
	step(proof, `{"actor_user_id":"","creates":`+policy+`}`, 400, "required")
	step(proof, `{"actor_user_id":"u_adm","policy_id":"p","reason":"the incident is over","creates":`+policy+`}`, 400, "required")
	step(proof, `{"actor_user_id":"u_adm","reason":"the incident is over","creates":`+policy+`}`, 400, "required")
	step(proof, `{"actor_user_id":"u_adm","policy_id":"p","creates":`+policy+`}`, 400, "required")
	for _, missing := range []string{"n", "r", "x", "y", "allow"} {
		step(proof, `{"actor_user_id":"u_adm","creates":`+strings.Replace(policy, `:"`+missing+`"`, `:""`, 1)+`}`, 400, "required")
	}
	// ADR-0236 §16: conditions have their own field, and neither field passes for the other.
	under := strings.TrimSuffix(policy, "}") + `,"conditions":"{}"}`
	step(proof, `{"actor_user_id":"u_adm","creates_conditional":`+under+`}`, 403, "second_factor_unavailable")
	step(proof, `{"actor_user_id":"u_adm","creates":`+under+`}`, 400, "creates_conditional")
	step(proof, `{"actor_user_id":"u_adm","creates_conditional":`+policy+`}`, 400, "creates_conditional")
	step(proof, `{"actor_user_id":"u_adm","creates":`+policy+`,"creates_conditional":`+under+`}`, 400, "creates_conditional")
	step(proof, `{"actor_user_id":"u_adm","creates":`+under+`,"creates_conditional":`+under+`}`, 400, "creates_conditional")

	audit.down = true
	step("/auth/v1/users/activation-code", `{"username":"dba","reason":"lost the password"}`, 503, "nothing was done")
	audit.down = false
	var c accountCodeResponse
	_ = json.Unmarshal([]byte(step("/auth/v1/users/activation-code", `{"username":"dba","reason":"lost the password"}`, 200, "activation_code_expires_at")), &c)
	activate := func(code, password string) string {
		return `{"username":"dba","code":"` + code + `","password":"` + password + `"}`
	}
	step("/auth/v1/activate", activate(c.Code, "short"), 400, "12")
	step("/auth/v1/activate", activate("wrong", "correct horse battery"), 401, "activation_refused")
	users.down = true
	if got := step(root+"/u_dir/disable", `{"actor_user_id":"u_adm","revision":"x","reason":"left the company"}`, 503, ""); strings.Contains(got, "refused") {
		t.Fatalf("an internal error in the answer: %q", got)
	}
	users.down = false
	if got := step("/auth/v1/activate", activate(c.Code, "correct horse battery"), 204, ""); got != "" {
		t.Fatalf("%q", got)
	}
	step("/auth/v1/activate", activate(c.Code, "correct horse battery"), 401, "activation_refused")
}

func TestAccountsHTTP_TheSecondFactorIsAskedByA428(t *testing.T) {
	rec := httptest.NewRecorder()
	accountError(rec, "enable", &application.ProofRequiredError{Challenge: application.MFAActionChallenge{Challenge: "ch", ExpiresIn: 2 * time.Minute, Factors: []string{"totp"}}})
	if rec.Code != 428 || strings.TrimSpace(rec.Body.String()) != `{"challenge":"ch","expires_in":120,"factors":["totp"]}` || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}
