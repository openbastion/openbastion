package interfaces_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"github.com/openbastion/openbastion/services/vault/password-vault/internal/application"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/infrastructure"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/interfaces"
)

// ADR-0242 over HTTP: what each side may send, and what is answered.
func TestTargetDeclarations_OverHTTP(t *testing.T) {
	kms, _ := infrastructure.NewLocalKMS()
	store := infrastructure.NewInMemoryStore()
	svc := application.NewVaultService(store, store, store, kms, allowAll{}).WithRotation(noTarget{}, okAudit{}).
		WithTargetDiscovery(application.TargetDiscovery{Declarations: store, Namespaces: []string{"billing"}, Refused: func(netip.Addr) error { return nil },
			OpensHost: func(string) bool { return false }})
	srv := interfaces.NewHTTPServer(svc)
	call := func(method, path, body string, want int) string {
		t.Helper()
		rec := httptest.NewRecorder()
		srv.Routes().ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
		if rec.Code != want {
			t.Fatalf("%s %s %s: %d %s, want %d", method, path, body, rec.Code, rec.Body, want)
		}
		return rec.Body.String()
	}
	const report, declarations = "/vault/v1/declared-targets", "/vault/v1/target-declarations"
	const web = `{"name":"web","spec":{"protocol":"ssh","address":"web:22","username":"root"}}`

	// An absent list is not an empty one, and neither goes with a problem.
	call("PUT", report, `{"namespace":"billing"}`, 400)
	call("PUT", report, `{"namespace":"billing","declarations":null}`, 400)
	call("PUT", report, `{"namespace":"billing","problem":"unreadable","declarations":[]}`, 400)
	call("PUT", report, `{"namespace":"billing","declarations":[],"actorId":"ann"}`, 400)
	call("PUT", report, `{"namespace":"other","declarations":[]}`, 403)
	call("PUT", report, `{"namespace":"billing","declarations":[`+web+`,`+web+`]}`, 422)
	call("PUT", report, `{"namespace":"billing","problem":"whatever"}`, 422)
	call("POST", report, `{"namespace":"billing","declarations":[]}`, 405)
	call("PUT", report, `{"namespace":"billing","declarations":[`+web+`]}`, 204)

	var list struct {
		Namespaces []struct{ Namespace, ReadAt, Problem string }
		Items      []struct{ Namespace, Name, Status, Digest, TargetHost, AccountID string }
		TotalItems int
	}
	read := func(query string) {
		t.Helper()
		list.Items, list.Namespaces = nil, nil
		if err := json.Unmarshal([]byte(call("GET", declarations+"?actorRoles=vault-admin"+query, "", 200)), &list); err != nil {
			t.Fatal(err)
		}
	}
	read("&status=proposed,adopted")
	if len(list.Items) != 1 || list.Items[0].Status != "proposed" || list.Items[0].TargetHost != "web:22" || list.Namespaces[0].ReadAt == "" {
		t.Fatalf("%+v", list)
	}
	call("GET", declarations+"?status=everything", "", 400)
	digest := list.Items[0].Digest

	const adoption, dismissal = declarations + "/billing/web/adoption", declarations + "/billing/web/dismissal"
	body := func(digest, more string) string {
		return `{"digest":"` + digest + `","id":"acc_web","name":"web","rotationPolicy":"manual","initialSecret":"cHc=","hostKey":"ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIC4DoGHWLAW6lDc2nUPEk0OinOIhont/UMnJzJUQCiKK","actorRoles":["vault-admin"],"actorId":"ann"` + more + `}`
	}
	// What is declared is not said again: a request that would is refused, not half obeyed.
	for _, field := range []string{"targetHost", "username", "protocol", "databaseName", "kubernetes"} {
		call("POST", adoption, body(digest, `,"`+field+`":"x"`), 400)
	}
	call("POST", adoption, body(strings.Repeat("0", 64), ""), 409)
	call("POST", declarations+"/billing/nothing/adoption", body(digest, ""), 404)
	call("GET", "/vault/v1/accounts/acc_web", "", 404)
	call("POST", dismissal, `{"digest":"`+digest+`","actorId":"ann","actorRoles":["vault-admin"]}`, 204)
	call("POST", adoption, body(digest, ""), 201) // set aside is not forbidden
	call("POST", adoption, body(digest, ""), 409)

	listed := call("GET", "/vault/v1/accounts?actorRoles=vault-admin", "", 200)
	if !strings.Contains(listed, `"declaration":{"namespace":"billing","name":"web","state":"current"}`) {
		t.Fatalf("the account does not say where it comes from: %s", listed)
	}
	call("PUT", report, `{"namespace":"billing","declarations":[]}`, http.StatusNoContent)
	if listed := call("GET", "/vault/v1/accounts?actorRoles=vault-admin", "", 200); !strings.Contains(listed, `"state":"withdrawn"`) {
		t.Fatalf("the account does not say its declaration is gone: %s", listed)
	}
	read("&status=withdrawn")
	if len(list.Items) != 1 || list.Items[0].AccountID != "acc_web" {
		t.Fatalf("%+v", list)
	}
}
