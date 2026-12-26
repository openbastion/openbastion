package interfaces_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/openbastion/openbastion/services/vault/password-vault/internal/application"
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

	call("POST", "onboard-account", `{"id":"vnc","name":"d","username":"u","targetHost":"10.0.0.8:5900","protocol":"vnc","rotationPolicy":"manual","initialSecret":"cHc=","actorRoles":["admin"]}`, 201, "")
	if got := call("GET", "accounts/vnc", "", 200, `"protocol":"vnc"`); strings.Contains(got, "database") {
		t.Errorf("an account that opens no database speaks of one: %s", got)
	}
	call("PUT", "accounts/vnc/database-mode", `{"databaseMode":"read_write","actorId":"ann","actorRoles":["admin"]}`, 400, "does not open a database")
}
