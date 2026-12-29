package interfaces_test

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/openbastion/openbastion/pkg/kubetarget/kubetest"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/application"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/infrastructure"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/interfaces"
)

// ADR-0238: the words of a Kubernetes account on each route.
func TestKubernetesAccount_OnTheWire(t *testing.T) {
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
	quoted, _ := json.Marshal(kubetest.New(t, true).PEM)
	authority := string(quoted)
	account := func(extra string) string {
		return `{"id":"pod","name":"web","username":"bastion","targetHost":"10.0.0.9:6443","protocol":"kubernetes","rotationPolicy":"manual","initialSecret":"YWJjZGVmYWJjZGVmYWJjZGVm","actorRoles":["admin"]` + extra + `}`
	}
	call("POST", "onboard-account", account(""), 400, "settings are missing")
	call("POST", "onboard-account", account(`,"kubernetes":{"certificateAuthority":`+authority+`,"serverName":"k8s","namespace":"shop","pod":"web/0","container":"app"}`), 400, "one pod")
	call("POST", "onboard-account", account(`,"kubernetes":{"certificateAuthority":`+authority+`,"serverName":"k8s","namespace":"shop","pod":"web-0","container":"app"}`), 201, "")
	call("GET", "accounts/pod", "", 200, `"namespace":"shop","pod":"web-0","container":"app","command":["/bin/sh"],"nodeAccessAllowed":false`)
	who := `"actorId":"ann","actorRoles":["admin"]}`
	call("PUT", "accounts/pod/kubernetes-node-access", `{`+who, 400, "true or false")
	call("PUT", "accounts/pod/kubernetes-node-access", `{"nodeAccessAllowed":true,"pod":"other",`+who, 400, "true or false")
	call("POST", "accounts/pod/kubernetes-node-access", `{}`, 405, "")
	call("PUT", "accounts/pod/kubernetes-node-access", `{"nodeAccessAllowed":true,`+who, 200, `{"nodeAccessAllowed":true}`)
	call("PUT", "accounts/pod/kubernetes-authority", `{"certificateAuthority":"x","serverName":"k8s",`+who, 400, "PEM")
	call("PUT", "accounts/pod/kubernetes-authority", `{"certificateAuthority":`+authority+`,"serverName":"New.internal",`+who, 200, `"serverName":"new.internal"`)
	scope := call("POST", "authorize-scope", `{"session_id":"s1","privileged_account_id":"pod","proxy_service_id":"kubernetes-proxy","ttl_seconds":60}`, 200, "scope_")
	token := strings.Split(scope, `"`)[3]
	call("POST", "fetch-credential", `{"scope_token":"`+token+`","calling_proxy_id":"kubernetes-proxy"}`, 200, `"credential_type":"kubernetes-token"`)

	call("POST", "onboard-account", `{"id":"vnc","name":"d","username":"u","targetHost":"10.0.0.8:5900","protocol":"vnc","rotationPolicy":"manual","initialSecret":"cHc=","actorRoles":["admin"]}`, 201, "")
	if got := call("GET", "accounts/vnc", "", 200, `"protocol":"vnc"`); strings.Contains(got, "kubernetes") {
		t.Errorf("an account of another protocol speaks of a cluster: %s", got)
	}
	call("PUT", "accounts/vnc/kubernetes-node-access", `{"nodeAccessAllowed":true,`+who, 400, "Kubernetes pod")
}
