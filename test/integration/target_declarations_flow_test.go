package integration_test

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/pkg/mtls/pki"
)

// ADR-0242 across real processes, under mutual TLS and on PostgreSQL: what target-discovery reports is a
// proposal that opens nothing, an administrator adopts what they read, and the trail is written first.
func TestPostgresFlow_ATargetDeclaredInKubernetes_IsAdoptedByAPerson_NeverByWhoDeclaresIt(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set — skipping the real PostgreSQL test")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	root, p := repoRoot(t), newTestPKI(t)
	if _, err := pki.IssueToDir(p.ca, p.dir, mtls.TargetDiscovery, pki.IssueOptions{TTL: time.Hour}); err != nil {
		t.Fatal(err)
	}
	bin := func(path, name string) string { return buildBinary(t, root, path, name+"-242") }
	at := func(port string) string { return "https://127.0.0.1:" + port }
	run := fmt.Sprint(time.Now().UnixNano())
	namespace, role, id := "team-"+run, "adm"+run, "acc_242_"+run

	truncateAuditEvents(t, db)
	t.Cleanup(func() { truncateAuditEvents(t, db) })
	auditBin, auditEnv := bin("./services/recording-audit/audit-service/cmd/audit-service", "audit"),
		[]string{"DATABASE_URL=" + dsn, "AUDIT_CHAIN_KEY_HEX=" + testKMSKeyHex(t), "AUDIT_ANCHOR_FILE=" + t.TempDir() + "/anchors.jsonl"}
	audit := startMTLSService(t, root, auditBin, "20941", p, mtls.AuditService, auditEnv...)
	startMTLSService(t, root, bin("./services/access/authorization/cmd/authorization", "authorization"), "20942", p, mtls.Authorization,
		"DATABASE_URL="+dsn, "AUDIT_URL="+at("20941"), "AUTHENTICATION_URL="+at("20943"))
	startMTLSService(t, root, bin("./services/vault/password-vault/cmd/password-vault", "password-vault"), "20944", p, mtls.PasswordVault,
		"DATABASE_URL="+dsn, "KMS_KEY_HEX="+testKMSKeyHex(t), "SKIP_DEMO_SEED=1", "AUTHORIZATION_URL="+at("20942"), "AUDIT_URL="+at("20941"),
		"TARGET_DISCOVERY_NAMESPACES="+namespace)
	insertAllow(t, db, role, "vault:account-admin:*", "vault:account:*")

	vault := at("20944") + "/vault/v1"
	discovery, gateway, broker := p.clientAs(t, mtls.TargetDiscovery), p.clientAs(t, mtls.APIGateway), p.clientAs(t, mtls.SessionBroker)
	expect := func(what string, want, got int, raw string) {
		t.Helper()
		if got != want {
			t.Fatalf("%s: %d %s, want %d", what, got, raw, want)
		}
	}
	report := func(who *http.Client, address string) (int, string) {
		return mustCall(t, who, http.MethodPut, vault+"/declared-targets", map[string]any{"namespace": namespace,
			"declarations": []any{map[string]any{"name": "web", "spec": map[string]any{"protocol": "ssh", "address": address, "username": "ops", "description": "the shop"}}}})
	}
	type proposal struct{ Name, Status, Digest, TargetHost, AccountID string }
	read := func() proposal {
		t.Helper()
		status, raw := mustCall(t, gateway, http.MethodGet, vault+"/target-declarations?actorRoles="+role, nil)
		expect("the proposals", 200, status, raw)
		var page struct{ Items []proposal }
		if err := json.Unmarshal([]byte(raw), &page); err != nil || len(page.Items) != 1 {
			t.Fatalf("%v: %s", err, raw)
		}
		return page.Items[0]
	}
	adopt := func(digest string) (int, string) {
		return mustCall(t, gateway, http.MethodPost, vault+"/target-declarations/"+namespace+"/web/adoption", map[string]any{"digest": digest, "id": id, "name": id,
			"rotationPolicy": "manual", "initialSecret": []byte("s3cret"), "hostKey": targetHostKey, "actorRoles": []string{role}, "actorId": "ann"})
	}
	trail := func() []string {
		t.Helper()
		rows, err := db.Query(`SELECT action || ' ' || resource_id || ' ' || COALESCE(actor_id, '') || ' ' || success FROM audit_events
			WHERE action LIKE 'vault.%' AND resource_id LIKE '%' || $1 || '%' ORDER BY seq`, run)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		var lines []string
		for rows.Next() {
			var line string
			if err := rows.Scan(&line); err != nil {
				t.Fatal(err)
			}
			lines = append(lines, line)
		}
		return lines
	}

	// Only target-discovery reports, and it does nothing else — not even with an administrator's role in hand.
	for _, service := range pki.StandardServices {
		if service == mtls.PasswordVault {
			continue
		}
		if status, raw := report(p.clientAs(t, service), "10.60.1.9:22"); status != http.StatusForbidden || raw != guardRefusal {
			t.Fatalf("%s reports targets: %d %s", service, status, raw)
		}
	}
	for _, route := range []string{"GET /target-declarations?actorRoles=" + role, "GET /accounts?actorRoles=" + role, "POST /onboard-account", "POST /authorize-scope",
		"POST /fetch-credential", "POST /rotate", "DELETE /accounts/" + id, "POST /target-declarations/" + namespace + "/web/adoption"} {
		method, path, _ := strings.Cut(route, " ")
		var body any
		if method == http.MethodPost {
			body = map[string]any{"actorRoles": []string{role}}
		}
		if status, raw := mustCall(t, discovery, method, vault+path, body); status != http.StatusForbidden || raw != guardRefusal {
			t.Fatalf("target-discovery calls %s: %d %s", route, status, raw)
		}
	}
	status, raw := report(discovery, "169.254.169.254:80")
	expect("a report", 204, status, raw)
	if got := read(); got.Status != "refused" {
		t.Fatalf("the metadata address of a cloud is proposed: %+v", got)
	}
	status, raw = report(discovery, "10.60.1.9:22")
	expect("a report", 204, status, raw)

	// A proposal is not an account: nothing opens on it.
	first := read()
	if first.Status != "proposed" || first.TargetHost != "10.60.1.9:22" || first.AccountID != "" {
		t.Fatalf("%+v", first)
	}
	for _, name := range []string{"web", namespace + "/web", id} {
		status, raw := mustCall(t, broker, http.MethodPost, vault+"/authorize-scope", map[string]any{"privileged_account_id": name, "session_id": "sess_" + run,
			"proxy_service_id": mtls.SSHProxy, "ttl_seconds": 60})
		if status < 400 || status >= 500 {
			t.Fatalf("a scope on the proposal %q: %d %s", name, status, raw)
		}
	}

	// It changed between the reading and the decision.
	status, raw = report(discovery, "10.60.1.10:22")
	expect("a report", 204, status, raw)
	status, raw = adopt(first.Digest)
	expect("the adoption of what was read before", 409, status, raw)
	second := read()

	// Without the audit, nothing changes.
	before := trail()
	_ = audit.cmd.Process.Kill()
	_ = audit.cmd.Wait()
	status, raw = report(discovery, "10.60.1.11:22")
	expect("a report without the audit", 503, status, raw)
	status, raw = adopt(second.Digest)
	expect("an adoption without the audit", 503, status, raw)
	if got := read(); got != second {
		t.Fatalf("%+v, want %+v", got, second)
	}
	startMTLSService(t, root, auditBin, "20941", p, mtls.AuditService, auditEnv...)
	if got := trail(); len(got) != len(before) {
		t.Fatalf("%v", got)
	}
	if status, _ := mustCall(t, gateway, http.MethodGet, vault+"/accounts/"+id, nil); status != http.StatusNotFound {
		t.Fatalf("an account nobody could audit: %d", status)
	}

	status, raw = adopt(second.Digest)
	expect("the adoption", 201, status, raw)
	if got := read(); got.Status != "adopted" || got.AccountID != id {
		t.Fatalf("%+v", got)
	}
	status, raw = mustCall(t, broker, http.MethodPost, vault+"/authorize-scope", map[string]any{"privileged_account_id": id, "session_id": "sess_" + run,
		"proxy_service_id": mtls.SSHProxy, "ttl_seconds": 60})
	expect("a scope on the account", 200, status, raw)

	// The declaration changes, then goes: the account stays as it was adopted.
	status, raw = report(discovery, "10.60.6.6:22")
	expect("a report", 204, status, raw)
	status, raw = mustCall(t, discovery, http.MethodPut, vault+"/declared-targets", map[string]any{"namespace": namespace, "declarations": []any{}})
	expect("an empty report", 204, status, raw)
	status, raw = mustCall(t, gateway, http.MethodGet, vault+"/accounts/"+id, nil)
	expect("the account", 200, status, raw)
	if !strings.Contains(raw, `"10.60.1.10:22"`) {
		t.Fatalf("the account followed its declaration: %s", raw)
	}
	status, raw = mustCall(t, gateway, http.MethodDelete, vault+"/accounts/"+id+"?actorId=ann&actorRoles="+role, nil)
	expect("the withdrawal of the account", 204, status, raw)

	web := namespace + "/web"
	want := []string{
		"vault.target_proposed " + web + "  false", "vault.target_changed " + web + "  true", "vault.target_changed " + web + "  true",
		"vault.target_adopted " + web + " ann true", "vault.account_created " + id + " ann true", "vault.target_changed " + web + "  true",
		"vault.target_withdrawn " + web + "  true", "vault.account_withdrawn " + id + " ann true",
	}
	if got := trail(); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("the trail:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
