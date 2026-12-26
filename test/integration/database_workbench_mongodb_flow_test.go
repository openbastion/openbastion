package integration_test

// ADR-0237 (d): the workbench on real MongoDB servers, one alone and one member of a replica set,
// through the real services over mutual TLS.

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/workbench/mongotest"
)

const mongoSecret = "app-secret"

// startMongoDBTargets starts both servers, each with a document and the account "app".
func startMongoDBTargets(t *testing.T) []*mongotest.Server {
	t.Helper()
	var servers []*mongotest.Server
	for _, flavour := range []string{mongotest.Alone, mongotest.Member} {
		s, err := mongotest.Start(flavour)
		if err != nil {
			if os.Getenv("REQUIRE_MONGODB_SERVERS") != "" {
				t.Fatal(err)
			}
			t.Skipf("no %s server programs: %v", flavour, err)
		}
		t.Cleanup(s.Stop)
		s.Shop(t, `db.customers.insertOne({_id: 1, name: "canary-of-the-data"}).acknowledged`)
		servers = append(servers, s)
	}
	return servers
}

// mongoAccount onboards an account of the target, and returns the session a person asks on it.
func (rig *workbenchRig) mongoAccount(t *testing.T, target *mongotest.Server, name, pin string) (account, session string) {
	t.Helper()
	account = "acc_" + name + "_" + rig.run
	rig.gateway.must(rig.admin, http.MethodPost, "/vault/accounts", map[string]any{"id": account, "name": account, "username": "app", "targetHost": target.Addr, "protocol": "mongodb",
		"databaseName": mongotest.Database, "rotationPolicy": "manual", "initialSecret": []byte(mongoSecret)}, http.StatusCreated)
	rig.gateway.must(rig.admin, http.MethodPut, "/vault/accounts/"+account+"/tls-pin", map[string]any{"tlsCertificateSha256": pin, "targetDomain": mongotest.ServerName}, http.StatusOK)
	return account, jsonField(t, rig.gateway.must(rig.alice, http.MethodPost, "/sessions",
		map[string]any{"targetAccountId": account, "protocol": "mongodb", "justification": "ADR-0237", "durationMinutes": 10}, http.StatusCreated), "id")
}

func TestDatabaseWorkbench_MongoDB_AcrossRealProcesses(t *testing.T) {
	servers := startMongoDBTargets(t)
	rig := startWorkbenchRig(t, 20740, "", "", servers[0].Authority, servers[1].Authority)
	for _, target := range servers {
		t.Run(target.Flavour, func(t *testing.T) { mongoJourney(t, rig, target) })
	}
	for name, proc := range map[string]*mtlsProc{"audit": rig.audit, "authorization": rig.authorization, "vault": rig.vault, "recorder": rig.recorder, "proxy": rig.proxy, "broker": rig.broker} {
		if out := proc.out.String(); strings.Contains(out, "canary") || strings.Contains(out, mongoSecret) || strings.Contains(out, "customers") {
			t.Errorf("the log of %s holds a secret, data or a command:\n%s", name, out)
		}
	}
	var leaked int
	if err := rig.db.QueryRow(`SELECT count(*) FROM audit_events WHERE details::text LIKE '%canary%' OR details::text LIKE '%app-secret%' OR details::text LIKE '%customers%'`).Scan(&leaked); err != nil || leaked != 0 {
		t.Errorf("%d event(s) hold a secret, data or a command (%v)", leaked, err)
	}
}

func mongoJourney(t *testing.T, rig *workbenchRig, target *mongotest.Server) {
	gateway, alice := rig.gateway, rig.alice
	// What the proxy has open on the target, running or not.
	open := func(more string) string {
		return target.Admin(t, `db.getSiblingDB("admin").aggregate([{$currentOp: {idleConnections: true, allUsers: true}}, {$match: {appName: "openbastion"`+more+`}}]).toArray().length`)
	}

	// A server with another certificate than the pinned one never hears of the account.
	_, stranger := rig.mongoAccount(t, target, target.Flavour+"_stranger", strings.Repeat("ab", 32))
	if got := gateway.open(alice, stranger).first; got["type"] != "end" || got["code"] != "pin_mismatch" {
		t.Fatalf("%v", got)
	}
	if n := target.Ran(t, `"saslStart"`); n != 0 {
		t.Fatalf("the account reached a server that was not proven (%d)", n)
	}

	account, id := rig.mongoAccount(t, target, target.Flavour, target.Fingerprint)
	tab := gateway.open(alice, id)
	if tab.first["type"] != "ready" || tab.first["mode"] != "read_only" || tab.first["protocol"] != "mongodb" {
		t.Fatalf("%v", tab.first)
	}
	const find = `{"find": "customers", "filter": {"_id": 1}}`
	if got := tab.run(find); got["state"] != "ok" || !strings.Contains(cell(got), "canary-of-the-data") {
		t.Fatalf("%v", got)
	}
	tab.send(map[string]any{"type": "explore", "id": "e", "what": "collections"})
	if got := tab.read(); got["state"] != "ok" || !strings.Contains(cell(got), `"customers"`) {
		t.Fatalf("the explorer: %v", got)
	}
	// Read only is the proxy's own list: it holds with an account that may write.
	before := target.Shop(t, `[db.customers.find().toArray(), db.getCollectionNames()]`)
	for _, text := range []string{
		`{"insert": "customers", "documents": [{"_id": 2}]}`,
		`{"delete": "customers", "deletes": [{"q": {}, "limit": 0}]}`,
		`{"drop": "customers"}`,
		`{"aggregate": "customers", "pipeline": [{"$out": "copy"}], "cursor": {}}`,
		`{"aggregate": "customers", "pipeline": [{"$facet": {"a": [{"$out": "copy"}]}}], "cursor": {}}`,
		`{"aggregate": "customers", "pipeline": [{"$lookup": {"from": "customers", "as": "a", "pipeline": [{"$merge": "copy"}]}}], "cursor": {}}`,
		`{"aggregate": "customers", "pipeline": [{"\u0024out": "copy"}], "cursor": {}}`,
		`{"find": "customers", "filter": {"$where": "true"}}`,
		`{"find": "customers", "filter": {"$expr": {"$function": {"body": "function() { return true }", "args": [], "lang": "js"}}}}`,
		`{"explain": {"delete": "customers", "deletes": [{"q": {}, "limit": 0}]}, "verbosity": "executionStats"}`,
		`{"find": "customers", "$db": "admin"}`,
		`{"getMore": {"$numberLong": "1"}, "collection": "customers"}`,
		`{"find": "customers"} {"drop": "customers"}`,
	} {
		if got := tab.run(text); got["state"] != "refused" {
			t.Errorf("%s: %v", text, got)
		}
	}
	if after := target.Shop(t, `[db.customers.find().toArray(), db.getCollectionNames()]`); after != before {
		t.Fatalf("a read-only session wrote: %s, then %s", before, after)
	}

	gateway.must(rig.admin, http.MethodPut, "/vault/accounts/"+account+"/database-mode", map[string]any{"databaseMode": "read_write"}, http.StatusOK)
	writer := gateway.open(alice, id)
	if writer.first["mode"] != "read_write" {
		t.Fatalf("%v", writer.first)
	}
	// Neither who the connection is, nor another database, nor a transaction, whatever the account.
	for _, text := range []string{`{"logout": 1}`, `{"saslStart": 1}`, `{"hello": 1}`, `{"insert": "customers", "documents": [{}], "$db": "admin"}`, `{"insert": "customers", "documents": [{}], "txnNumber": {"$numberLong": "1"}, "autocommit": false, "startTransaction": true}`} {
		if got := writer.run(text); got["state"] != "refused" {
			t.Errorf("%s: %v", text, got)
		}
	}
	const insert = `{"insert": "customers", "documents": [{"_id": 3, "name": "kept é", "n": {"$numberLong": "9007199254740993"}}]}`
	if got := writer.run(insert); got["state"] != "ok" {
		t.Fatalf("%v", got)
	}
	if got := target.Shop(t, `[db.customers.findOne({_id: 3}).name, String(db.customers.findOne({_id: 3}).n)]`); got != `["kept é","9007199254740993"]` {
		t.Fatalf("%s", got)
	}

	// The end of the session does not wait for the command that runs; that one is never sent again.
	const slow = `{"update": "customers", "updates": [{"q": {"_id": 3, "$where": "sleep(5000) || true"}, "u": {"$inc": {"ran": 1}}}]}`
	writer.send(map[string]any{"type": "query", "id": "q", "text": slow})
	waitUntil(t, 10*time.Second, "the command to run", func() bool { return open(`, "active": true, "op": "update"`) != "0" })
	began := time.Now()
	gateway.must(alice, http.MethodDelete, "/sessions/"+id, nil, http.StatusOK)
	if took := time.Since(began); took > 2000*time.Millisecond {
		t.Errorf("ending the session took %s", took)
	}
	if got := writer.read(); got["type"] != "end" || got["code"] != "revoked" {
		t.Fatalf("%v", got)
	}
	waitUntil(t, 15*time.Second, "the connections to close on the target", func() bool { return open("") == "0" })
	if n := target.Shop(t, `(db.customers.findOne({_id: 3}).ran || 0) <= 1`); n != "true" {
		t.Fatal("the command ran more than once")
	}

	recording := gateway.must(rig.auditor, http.MethodGet, "/sessions/"+id+"/recording?pageSize=100", nil, http.StatusOK)
	var page struct {
		Entries []struct {
			Kind, Command string
			Statement     int64
			Outcome       struct{ State, Code string }
		}
	}
	if err := json.Unmarshal([]byte(recording), &page); err != nil {
		t.Fatal(err)
	}
	ended := map[int64]string{}
	for _, e := range page.Entries {
		if e.Kind == "outcome" {
			ended[e.Statement] = strings.TrimSpace(e.Outcome.State + " " + e.Outcome.Code)
		}
	}
	texts := map[string]string{}
	for _, e := range page.Entries {
		if e.Kind == "statement" {
			texts[e.Command] = ended[e.Statement]
		}
	}
	for text, want := range map[string]string{find: "ok", insert: "ok", `{"drop": "customers"}`: "refused not_a_read", `{"logout": 1}`: "refused command_refused", slow: "unknown connection_lost"} {
		if texts[text] != want {
			t.Errorf("%s: %q, want %q", text, texts[text], want)
		}
	}
	explored := false
	for text, state := range texts {
		explored = explored || (strings.Contains(text, `"listCollections"`) && state == "ok")
	}
	if !explored {
		t.Errorf("the explorer's read is not recorded: %v", texts)
	}
	if strings.Contains(recording, "canary-of-the-data") {
		t.Error("the record holds the data")
	}
}
