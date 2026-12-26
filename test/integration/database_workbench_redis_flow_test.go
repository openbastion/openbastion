package integration_test

// ADR-0237 (c): the workbench on a real Redis and a real Valkey, through the real services over
// mutual TLS.

import (
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/workbench/redistest"
)

const redisSecret = "canary-password-of-the-target"

// startRedisTargets starts both servers, each with a key and an account that reads everything.
func startRedisTargets(t *testing.T) []*redistest.Server {
	t.Helper()
	var servers []*redistest.Server
	for _, flavour := range []string{redistest.Redis, redistest.Valkey} {
		s, err := redistest.Start(flavour)
		if err != nil {
			if os.Getenv("REQUIRE_REDIS_SERVERS") != "" {
				t.Fatal(err)
			}
			t.Skipf("no %s server programs: %v", flavour, err)
		}
		t.Cleanup(s.Stop)
		s.Admin(t, "SET", "customer:1", "canary-of-the-data")
		s.Admin(t, "ACL", "SETUSER", "app", "on", ">"+redisSecret, "~*", "-@all", "+@read")
		servers = append(servers, s)
	}
	return servers
}

// redisAccount onboards an account of the target, and returns the session a person asks on it.
func (rig *workbenchRig) redisAccount(t *testing.T, target *redistest.Server, name, pin string) (account, session string) {
	t.Helper()
	account = "acc_" + name + "_" + rig.run
	rig.gateway.must(rig.admin, http.MethodPost, "/vault/accounts", map[string]any{"id": account, "name": account, "username": "app", "targetHost": target.Addr, "protocol": "redis",
		"databaseName": "0", "rotationPolicy": "manual", "initialSecret": []byte(redisSecret)}, http.StatusCreated)
	rig.gateway.must(rig.admin, http.MethodPut, "/vault/accounts/"+account+"/tls-pin", map[string]any{"tlsCertificateSha256": pin, "targetDomain": redistest.ServerName}, http.StatusOK)
	return account, jsonField(t, rig.gateway.must(rig.alice, http.MethodPost, "/sessions",
		map[string]any{"targetAccountId": account, "protocol": "redis", "justification": "ADR-0237", "durationMinutes": 10}, http.StatusCreated), "id")
}

func TestDatabaseWorkbench_RedisAndValkey_AcrossRealProcesses(t *testing.T) {
	servers := startRedisTargets(t)
	rig := startWorkbenchRig(t, 20720, "", "", servers[0].Authority, servers[1].Authority)
	for _, target := range servers {
		t.Run(target.Flavour, func(t *testing.T) { redisJourney(t, rig, target) })
	}
	for name, proc := range map[string]*mtlsProc{"audit": rig.audit, "authorization": rig.authorization, "vault": rig.vault, "recorder": rig.recorder, "proxy": rig.proxy, "broker": rig.broker} {
		if out := proc.out.String(); strings.Contains(out, "canary") || strings.Contains(out, "customer:") {
			t.Errorf("the log of %s holds a secret, data or a command:\n%s", name, out)
		}
	}
	var leaked int
	if err := rig.db.QueryRow(`SELECT count(*) FROM audit_events WHERE details::text LIKE '%canary%' OR details::text LIKE '%customer:%'`).Scan(&leaked); err != nil || leaked != 0 {
		t.Errorf("%d event(s) hold a secret, data or a command (%v)", leaked, err)
	}
}

func redisJourney(t *testing.T, rig *workbenchRig, target *redistest.Server) {
	gateway, alice := rig.gateway, rig.alice
	connected := func() bool { return strings.Contains(target.Admin(t, "CLIENT", "LIST"), "user=app") }

	// A server with another certificate than the pinned one never hears of the account.
	_, stranger := rig.redisAccount(t, target, target.Flavour+"_stranger", strings.Repeat("ab", 32))
	if got := gateway.open(alice, stranger).first; got["type"] != "end" || got["code"] != "pin_mismatch" {
		t.Fatalf("%v", got)
	}
	if n := target.Ran(t, `"AUTH"`); n != 0 {
		t.Fatalf("the account reached a server that was not proven (%d)", n)
	}

	account, id := rig.redisAccount(t, target, target.Flavour, target.Fingerprint)
	tab := gateway.open(alice, id)
	if tab.first["type"] != "ready" || tab.first["mode"] != "read_only" || tab.first["protocol"] != "redis" {
		t.Fatalf("%v", tab.first)
	}
	if got := tab.run("GET customer:1"); got["state"] != "ok" || cell(got) != "canary-of-the-data" {
		t.Fatalf("%v", got)
	}
	tab.send(map[string]any{"type": "explore", "id": "e", "what": "keys", "prefix": "customer:"})
	if got := tab.read(); got["state"] != "ok" || cell(got) != "customer:1" {
		t.Fatalf("the explorer: %v", got)
	}
	// Read only is the proxy's own list: it holds with an account that may do everything.
	target.Admin(t, "ACL", "SETUSER", "app", "+@all")
	for _, text := range []string{"SET customer:1 x", "set customer:1 x", `"\x53ET" customer:1 x`, "GETDEL customer:1", "GETEX customer:1 EX 1", "EVAL \"return redis.call('DEL','customer:1')\" 0", "FCALL f 0", "MULTI",
		"SORT customer:1 STORE x", "CONFIG SET maxmemory 1", "FLUSHALL", "MIGRATE h 1 customer:1 0 1", "SELECT 1", "GET customer:1\r\nFLUSHALL"} {
		if got := tab.run(text); got["state"] != "refused" {
			t.Errorf("%s: %v", text, got)
		}
	}
	if got := target.Admin(t, "GET", "customer:1") + target.Admin(t, "DBSIZE"); got != "canary-of-the-data1" {
		t.Fatalf("a read-only session wrote: %s", got)
	}

	rig.gateway.must(rig.admin, http.MethodPut, "/vault/accounts/"+account+"/database-mode", map[string]any{"databaseMode": "read_write"}, http.StatusOK)
	writer := gateway.open(alice, id)
	if writer.first["mode"] != "read_write" {
		t.Fatalf("%v", writer.first)
	}
	// Neither who the connection is, nor a stream of answers, whatever the account.
	for _, text := range []string{"MONITOR", "SUBSCRIBE c", "AUTH default x", "HELLO 3", "BLPOP customer:1 0", "CLIENT REPLY OFF"} {
		if got := writer.run(text); got["state"] != "refused" {
			t.Errorf("%s: %v", text, got)
		}
	}
	if got := writer.run("MULTI"); got["transaction"] != "open" {
		t.Fatalf("%v", got)
	}
	writer.run("SET customer:2 undone")
	if got := writer.run("DISCARD"); got["transaction"] != "idle" {
		t.Fatalf("%v", got)
	}
	if got := writer.run(`SET customer:3 "kept é"`); got["state"] != "ok" {
		t.Fatalf("%v", got)
	}
	if got := target.Admin(t, "GET", "customer:3") + target.Admin(t, "EXISTS", "customer:2"); got != "kept é0" {
		t.Fatalf("%q", got)
	}

	// The end of the session does not wait for the command that runs; that one is never sent again.
	for _, text := range []string{"MULTI", "INCR ran", "DEBUG SLEEP 3"} {
		if got := writer.run(text); got["state"] != "ok" {
			t.Fatalf("%s: %v", text, got)
		}
	}
	writer.send(map[string]any{"type": "query", "id": "q", "text": "EXEC"})
	time.Sleep(500 * time.Millisecond) // the server answers nobody while it runs: nothing says it has begun
	began := time.Now()
	gateway.must(alice, http.MethodDelete, "/sessions/"+id, nil, http.StatusOK)
	if took := time.Since(began); took > 2000*time.Millisecond {
		t.Errorf("ending the session took %s", took)
	}
	if got := writer.read(); got["type"] != "end" || got["code"] != "revoked" {
		t.Fatalf("%v", got)
	}
	waitUntil(t, 10*time.Second, "the connections to close on the target", func() bool { return !connected() })
	if n := target.Admin(t, "GET", "ran"); n != "1" {
		t.Fatalf("the command ran %s time(s)", n)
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
	for text, want := range map[string]string{"GET customer:1": "ok", "SCAN 0 MATCH customer:* COUNT 500": "ok", "FLUSHALL": "refused not_a_read", "MONITOR": "refused command_refused", `SET customer:3 "kept é"`: "ok"} {
		if texts[text] != want {
			t.Errorf("%s: %q, want %q", text, texts[text], want)
		}
	}
	if texts["EXEC"] != "unknown connection_lost" {
		t.Errorf("the stopped command ended %q", texts["EXEC"])
	}
	if strings.Contains(recording, "canary-of-the-data") {
		t.Error("the record holds the data")
	}
}
