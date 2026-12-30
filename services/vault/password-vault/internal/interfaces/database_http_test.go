package interfaces_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/vault/password-vault/internal/application"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/domain"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/infrastructure"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/interfaces"
)

// ADR-0237: the words of a database account on each route.
func TestDatabaseAccount_OnTheWire(t *testing.T) {
	kms, err := infrastructure.NewLocalKMS()
	if err != nil {
		t.Fatal(err)
	}
	store := infrastructure.NewInMemoryStore()
	svc := application.NewVaultService(store, store, store, kms, allowAll{}).WithRotation(nil, tlsPinAudit{})
	server := interfaces.NewHTTPServer(svc).Routes()
	call := func(method, path, body string, status int, want string) string {
		t.Helper()
		rec := httptest.NewRecorder()
		server.ServeHTTP(rec, httptest.NewRequest(method, "/vault/v1/"+path, strings.NewReader(body)))
		if rec.Code != status || !strings.Contains(rec.Body.String(), want) {
			t.Fatalf("%s %s: %d %s", method, path, rec.Code, rec.Body)
		}
		return rec.Body.String()
	}
	account := func(extra string) string {
		return `{"id":"db","name":"sales","username":"reader","targetHost":"10.0.0.7:5432","protocol":"postgresql","rotationPolicy":"manual","initialSecret":"cHc=","actorRoles":["admin"]` + extra + `}`
	}
	call("POST", "onboard-account", account(""), 400, "names one database")
	call("POST", "onboard-account", account(`,"databaseName":"sales"`), 201, "")
	call("GET", "accounts/db", "", 200, `"databaseName":"sales","databaseMode":"read_only"`)
	call("PUT", "accounts/db/database-mode", `{"actorId":"ann","actorRoles":["admin"]}`, 400, "read_only or read_write")
	call("PUT", "accounts/db/database-mode", `{"databaseMode":"all","actorId":"ann","actorRoles":["admin"]}`, 400, "read_only or read_write")
	call("PUT", "accounts/db/database-mode", `{"databaseMode":"read_write","mode":1,"actorId":"ann","actorRoles":["admin"]}`, 400, "")
	call("POST", "accounts/db/database-mode", `{}`, 405, "")
	call("PUT", "accounts/db/database-mode", `{"databaseMode":"read_write","actorId":"ann","actorRoles":["admin"]}`, 200, `{"databaseMode":"read_write"}`)
	call("PUT", "accounts/db/tls-pin", `{"tlsCertificateSha256":"`+strings.Repeat("a", 64)+`","targetDomain":"db.internal","actorId":"ann","actorRoles":["admin"]}`, 200, "")
	scope := call("POST", "authorize-scope", `{"session_id":"s1","privileged_account_id":"db","proxy_service_id":"database-proxy","ttl_seconds":60}`, 200, "scope_")
	token := strings.Split(scope, `"`)[3]
	call("POST", "fetch-credential", `{"scope_token":"`+token+`","calling_proxy_id":"database-proxy"}`, http.StatusOK, `"database_name":"sales","database_mode":"read_write"`)

	// ADR-0240: the creator of an account for each session.
	call("GET", "accounts/db", "", 200, `"databaseIdentity":"shared"`)
	const perSession = `{"databaseIdentity":"per_session","databaseProfile":"app_ro","actorId":"ann","actorRoles":["admin"]}`
	call("PUT", "accounts/db/database-identity", perSession, 409, "does not create database accounts")
	call("GET", "accounts/db/session-accounts?actorRoles=admin", "", 409, "does not create database accounts")
	if got := call("GET", "accounts/db", "", 200, ""); strings.Contains(got, "sessionRefusal") {
		t.Errorf("a shared account: %s", got)
	}
	answer := &creatorAnswer{}
	svc.WithPerSessionAccounts(answer, store)
	call("POST", "accounts/db/database-identity", perSession, 405, "")
	for _, body := range []string{`{}`, strings.Replace(perSession, "per_session", "shared", 1), strings.Replace(perSession, `{`, `{"creator":"x",`, 1)} {
		call("PUT", "accounts/db/database-identity", body, 400, "not made shared again")
	}
	call("PUT", "accounts/db/database-identity", strings.Replace(perSession, "app_ro", "", 1), 400, "name of a PostgreSQL role")
	answer.err = &application.CreatorRefused{Reason: "profile_missing"}
	call("PUT", "accounts/db/database-identity", perSession, 409, "(profile_missing): the profile does not exist")
	answer.err = errors.New("dial 10.0.0.7: refused")
	if got := call("PUT", "accounts/db/database-identity", perSession, 409, "could not be asked"); strings.Contains(got, "10.0.0.7") {
		t.Errorf("the text of the target reached the client: %s", got)
	}
	answer.err = nil
	call("PUT", "accounts/db/database-identity", perSession, 200, `{"databaseIdentity":"per_session","databaseProfile":"app_ro"}`)
	// It opens sessions now; another record of the same role opens none, and says so before it is asked.
	if got := call("GET", "accounts/db", "", 200, `"databaseIdentity":"per_session","databaseProfile":"app_ro"`); strings.Contains(got, "sessionRefusal") {
		t.Errorf("an account that makes one for each session: %s", got)
	}
	call("POST", "onboard-account", strings.Replace(account(`,"databaseName":"sales"`), `"id":"db","name":"sales"`, `"id":"twin","name":"twin"`, 1), 201, "")
	call("GET", "accounts/twin", "", 200, `"sessionRefusal":"creator_never_given"`)
	off := httptest.NewRecorder() // a Vault that makes no accounts
	interfaces.NewHTTPServer(application.NewVaultService(store, store, store, kms, allowAll{})).Routes().ServeHTTP(off, httptest.NewRequest("GET", "/vault/v1/accounts/db", nil))
	if !strings.Contains(off.Body.String(), `"sessionRefusal":"creator_never_given"`) {
		t.Errorf("with the option off: %s", off.Body)
	}
	call("POST", "authorize-scope", `{"session_id":"s2","privileged_account_id":"db","proxy_service_id":"database-proxy","ttl_seconds":60}`, 409, `"code":"creator_never_given"`)

	// With whose session it is and when it ends, an account is made for it (ADR-0240).
	open := func(session, ends string, status int, want string) string {
		t.Helper()
		out := call("POST", "authorize-scope", `{"session_id":"`+session+`","privileged_account_id":"db","proxy_service_id":"database-proxy","ttl_seconds":60,"operator_id":"alice","session_ends_at":"`+ends+`"}`, status, want)
		if status != 200 {
			return ""
		}
		return `{"scope_token":"` + strings.Split(out, `"`)[3] + `","calling_proxy_id":"database-proxy"}`
	}
	later := time.Now().Add(time.Hour).Format(time.RFC3339Nano)
	open("s3", "2020-01-01T00:00:00Z", 409, `"code":"session_ended"`)
	made := call("POST", "fetch-credential", open("s3", later, 200, "scope_"), 200, `"target_user":"ob_`)
	if !strings.Contains(made, `"client_user":"app_ro"`) {
		t.Errorf("what a native client says is missing: %s", made)
	}
	if strings.Contains(made, `"cHc="`) || strings.Contains(made, "reader") {
		t.Errorf("the creator went out: %s", made)
	}
	role := `"role":"` + strings.Split(strings.Split(made, `"target_user":"`)[1], `"`)[0] + `"`
	call("POST", "accounts/db/session-accounts", "", 405, "")
	call("GET", "accounts/none/session-accounts?actorRoles=admin", "", 404, "")
	call("GET", "accounts/twin/session-accounts?actorRoles=admin", "", 200, `{"items":[],"maxPendingRemovals":10,"totalItems":0}`)
	if got := call("GET", "accounts/db/session-accounts?actorRoles=admin", "", 200, `"operatorId":"alice","profile":"app_ro","state":"active"`); !strings.Contains(got, role) || !strings.Contains(got, `"sessionId":"s3"`) || !strings.Contains(got, `"totalItems":1`) || strings.Contains(got, "reason") {
		t.Errorf("%s", got)
	}
	denied := httptest.NewRecorder()
	interfaces.NewHTTPServer(application.NewVaultService(store, store, store, kms, denyAll{}).WithPerSessionAccounts(answer, store)).Routes().
		ServeHTTP(denied, httptest.NewRequest("GET", "/vault/v1/accounts/db/session-accounts?actorRoles=admin", nil))
	if denied.Code != 403 || strings.Contains(denied.Body.String(), "ob_") {
		t.Errorf("without the right: %d %s", denied.Code, denied.Body)
	}
	if got := call("GET", "accounts?actorRoles=admin", "", 200, ""); strings.Contains(got, "stuckSessionAccounts") {
		t.Errorf("nothing failed: %s", got)
	}
	ended := open("s3", later, 200, "scope_")
	call("POST", "rotate-after-use", `{"accountId":"db","sessionId":"s3"}`, 200, `"owed":false`)
	if len(answer.removed) != 1 || !strings.Contains(made, answer.removed[0]) {
		t.Errorf("removed %v", answer.removed)
	}
	call("POST", "fetch-credential", ended, 409, `"code":"session_ended"`)
	// One that cannot be removed is counted in the list, and says why; its creator may be disabled since.
	answer.removeErr = &application.RemovalFailed{Reason: application.RemovalObjectsElsewhere, Err: errors.New("secret text of the target")}
	call("POST", "fetch-credential", open("s7", later, 200, "scope_"), 200, `"target_user":"ob_`)
	call("POST", "rotate-after-use", `{"accountId":"db","sessionId":"s7"}`, 200, "")
	call("GET", "accounts?actorRoles=admin", "", 200, `"stuckSessionAccounts":1`)
	if got := call("GET", "accounts/db/session-accounts?actorRoles=admin", "", 200, `"attempts":1,"reason":"objects_elsewhere"`); strings.Contains(got, "secret text") || !strings.Contains(got, `"removingSince":"`) {
		t.Errorf("%s", got)
	}
	answer.removeErr = nil
	for range domain.MaxAccountsPerSession {
		call("POST", "fetch-credential", open("s5", later, 200, "scope_"), 200, `"target_user":"ob_`)
	}
	call("POST", "fetch-credential", open("s5", later, 200, "scope_"), 409, `"code":"session_accounts_limit"`)
	call("POST", "fetch-credential", open("s6", later, 200, "scope_"), 200, `"target_user":"ob_`) // another session is not held
	answer.err = errors.New("dial 10.0.0.7: refused")
	if got := call("POST", "fetch-credential", open("s4", later, 200, "scope_"), 409, `"code":"session_account_failed"`); strings.Contains(got, "10.0.0.7") {
		t.Errorf("the text of the target reached the proxy: %s", got)
	}

	call("POST", "onboard-account", `{"id":"vnc","name":"d","username":"u","targetHost":"10.0.0.8:5900","protocol":"vnc","rotationPolicy":"manual","initialSecret":"cHc=","actorRoles":["admin"]}`, 201, "")
	if got := call("GET", "accounts/vnc", "", 200, `"protocol":"vnc"`); strings.Contains(got, "database") {
		t.Errorf("an account that opens no database speaks of one: %s", got)
	}
	call("PUT", "accounts/vnc/database-mode", `{"databaseMode":"read_write","actorId":"ann","actorRoles":["admin"]}`, 400, "does not open a database")
}

type creatorAnswer struct {
	err       error
	removeErr error
	removed   []string
}

func (a *creatorAnswer) CheckCreator(context.Context, application.CreatorTarget, []byte) error {
	return a.err
}

func (a *creatorAnswer) CreateAccount(context.Context, application.CreatorTarget, []byte, application.NewSessionAccount) error {
	return a.err
}

func (a *creatorAnswer) RemoveAccount(_ context.Context, _ application.CreatorTarget, _ []byte, role string) error {
	a.removed = append(a.removed, role)
	return errors.Join(a.err, a.removeErr)
}
