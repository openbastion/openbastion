package integration_test

// ADR-0237 (i) on real processes over mutual TLS: MongoDB's own shell, through the public address of the
// Database Proxy, with a ticket and never the target's secret.

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/workbench/mongotest"
)

func TestDatabaseNativeMongoDB_AcrossRealProcesses_OverMutualTLS(t *testing.T) {
	servers := startMongoDBTargets(t)
	rig := startWorkbenchRig(t, 20840, "", "", servers[0].Authority, servers[1].Authority)
	for _, target := range servers {
		t.Run(target.Flavour, func(t *testing.T) { nativeMongoDBJourney(t, rig, target) })
	}
	for name, proc := range map[string]*mtlsProc{"audit": rig.audit, "vault": rig.vault, "recorder": rig.recorder, "proxy": rig.proxy, "broker": rig.broker} {
		if out := proc.out.String(); strings.Contains(out, "canary") || strings.Contains(out, "customers") {
			t.Errorf("the log of %s holds a secret, data or a command:\n%s", name, out)
		}
	}
	for query, want := range map[string]int{
		`SELECT count(*) FROM audit_events WHERE action = 'session.database_opened' AND details->>'client' = 'native' AND details->>'protocol' = 'mongodb'`: 4,
		`SELECT count(*) FROM audit_events WHERE action = 'session.database_identity_refused'`:                                                              2,
		`SELECT count(*) FROM audit_events WHERE details::text LIKE '%canary%' OR details::text LIKE '%customers%'`:                                         0,
	} {
		var n int
		if err := rig.db.QueryRow(query).Scan(&n); err != nil || n != want {
			t.Errorf("%s: %d, want %d (%v)", query, n, want, err)
		}
	}
}

func nativeMongoDBJourney(t *testing.T, rig *workbenchRig, target *mongotest.Server) {
	account, id := rig.mongoAccount(t, target, "native_"+target.Flavour, target.Fingerprint)
	ticket := func() string { return rig.nativeTicketOf(t, id, "mongodb", rig.nativeMongoDB, "shop").Ticket }
	shell := func(user, password, script string) string {
		t.Helper()
		// The command of the console, but for the name: the certificate is not for 127.0.0.1.
		cmd := target.Client("mongodb://"+rig.nativeMongoDB+"/shop?tls=true&maxPoolSize=1", "--username="+user, "--authenticationMechanism=PLAIN", "--password="+password,
			"--tlsCAFile", rig.nativeAuthority, "--tlsAllowInvalidHostnames")
		cmd.Stdin = strings.NewReader(script)
		timer := time.AfterFunc(time.Minute, func() { _ = cmd.Process.Kill() })
		defer timer.Stop()
		out, _ := cmd.CombinedOutput()
		return string(out)
	}

	first := ticket()
	if out := shell("app", first, "db.customers.find()\ndb.customers.deleteMany({})\n"); !strings.Contains(out, "canary-of-the-data") || !strings.Contains(out, "read-only in the bastion") {
		t.Fatalf("%s", out)
	}
	if got := target.Shop(t, `db.customers.countDocuments()`); got != "1" {
		t.Fatalf("a read-only session wrote: %s", got)
	}
	for name, password := range map[string]string{"a spent ticket": first, "the target's secret": mongoSecret} {
		if out := shell("app", password, "db.customers.find()\n"); !strings.Contains(out, "already used") || strings.Contains(out, "canary") {
			t.Errorf("%s: %s", name, out)
		}
	}
	if out := shell("root", ticket(), "db.customers.find()\n"); !strings.Contains(out, "another user") || strings.Contains(out, "canary") {
		t.Errorf("another user: %s", out)
	}
	if status, out, _ := rig.gateway.call(rig.admin, http.MethodPost, "/sessions/"+id+"/connect", map[string]any{"transport": "native"}); status != http.StatusForbidden {
		t.Errorf("somebody else's session: %d %s", status, out)
	}

	// It writes once the administrator says so; the end of the session ends what runs, and its ticket.
	rig.gateway.must(rig.admin, http.MethodPut, "/vault/accounts/"+account+"/database-mode", map[string]any{"databaseMode": "read_write"}, http.StatusOK)
	ran, ended := ticket(), make(chan string, 1)
	go func() {
		ended <- shell("app", ran, "db.customers.insertOne({_id: 2, name: 'kept'})\ndb.customers.find({$where: 'sleep(30000) || true'})\n")
	}()
	open := func(more string) string {
		return target.Admin(t, `db.getSiblingDB("admin").aggregate([{$currentOp: {idleConnections: true, allUsers: true}}, {$match: {appName: "openbastion"`+more+`}}]).toArray().length`)
	}
	running := func() bool { return open(`, "command.filter.$where": {$exists: true}`) != "0" }
	waitUntil(t, 20*time.Second, "the command to run", running)
	unused, began := ticket(), time.Now()
	rig.gateway.must(rig.alice, http.MethodDelete, "/sessions/"+id, nil, http.StatusOK)
	if took := time.Since(began); took > 2*time.Second {
		t.Errorf("ending the session took %s", took)
	}
	<-ended
	waitUntil(t, 10*time.Second, "the command to stop", func() bool { return !running() })
	if out := shell("app", unused, "db.customers.find()\n"); strings.Contains(out, "canary") || !strings.Contains(out, "already used") {
		t.Errorf("a ticket outlived its session: %s", out)
	}
	waitUntil(t, 10*time.Second, "the connections to close on the target", func() bool { return open("") == "0" })
	if got := target.Shop(t, `db.customers.findOne({_id: 2}).name`); got != `"kept"` {
		t.Errorf("what it wrote before is gone: %q", got)
	}

	recording := rig.gateway.must(rig.auditor, http.MethodGet, "/sessions/"+id+"/recording?pageSize=100", nil, http.StatusOK)
	for _, text := range []string{`{"find":"customers","filter":{}}`, `{"delete":"customers","deletes":[{"q":{},"limit":0}],"ordered":true}`, `{"insert":"customers","documents":[{"_id":2,"name":"kept"}],"ordered":true}`, `{"find":"customers","filter":{"$where":"sleep(30000) || true"}}`} {
		quoted, _ := json.Marshal(text)
		if !strings.Contains(recording, string(quoted)) {
			t.Errorf("%s is not in the record", text)
		}
	}
	for _, secret := range []string{"canary", first, ran, unused} {
		if strings.Contains(recording, secret) || strings.Contains(rig.proxy.out.String()+rig.broker.out.String(), secret) {
			t.Error("a record or a log holds a secret, a ticket or data")
		}
	}
}
