package integration_test

// ADR-0237 (g) on real processes over mutual TLS: the own clients of Redis and Valkey, through the
// public address of the Database Proxy, with a ticket and never the target's secret.

import (
	"encoding/json"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/workbench/redistest"
)

func TestDatabaseNativeRedis_AcrossRealProcesses_OverMutualTLS(t *testing.T) {
	servers := startRedisTargets(t)
	rig := startWorkbenchRig(t, 20800, "", "", servers[0].Authority, servers[1].Authority)
	for _, target := range servers {
		t.Run(target.Flavour, func(t *testing.T) { nativeRedisJourney(t, rig, target) })
	}
	for name, proc := range map[string]*mtlsProc{"audit": rig.audit, "vault": rig.vault, "recorder": rig.recorder, "proxy": rig.proxy, "broker": rig.broker} {
		if out := proc.out.String(); strings.Contains(out, "canary") || strings.Contains(out, "customer:") {
			t.Errorf("the log of %s holds a secret, data or a command:\n%s", name, out)
		}
	}
	for query, want := range map[string]int{
		`SELECT count(*) FROM audit_events WHERE action = 'session.database_opened' AND details->>'client' = 'native' AND details->>'protocol' = 'redis'`: 4,
		`SELECT count(*) FROM audit_events WHERE action = 'session.database_identity_refused'`:                                                            2,
		`SELECT count(*) FROM audit_events WHERE details::text LIKE '%canary%' OR details::text LIKE '%customer:%'`:                                       0,
	} {
		var n int
		if err := rig.db.QueryRow(query).Scan(&n); err != nil || n != want {
			t.Errorf("%s: %d, want %d (%v)", query, n, want, err)
		}
	}
}

func nativeRedisJourney(t *testing.T, rig *workbenchRig, target *redistest.Server) {
	account, id := rig.redisAccount(t, target, "native_"+target.Flavour, target.Fingerprint)
	ticket := func() string { return rig.nativeTicketOf(t, id, "redis", rig.nativeRedis, "0").Ticket }
	_, port, _ := net.SplitHostPort(rig.nativeRedis)
	cli := func(user, password, script string) string {
		t.Helper()
		cmd := target.Client("-h", "127.0.0.1", "-p", port, "--tls", "--sni", redistest.ServerName, "--cacert", rig.nativeAuthority, "--user", user)
		cmd.Env = append(cmd.Env, "REDISCLI_AUTH="+password)
		cmd.Stdin = strings.NewReader(script)
		timer := time.AfterFunc(time.Minute, func() { _ = cmd.Process.Kill() })
		defer timer.Stop()
		out, _ := cmd.CombinedOutput()
		return string(out)
	}

	// It reads, and the proxy keeps it from writing whatever the account may do.
	target.Admin(t, "ACL", "SETUSER", "app", "+@all")
	first := ticket()
	if out := cli("app", first, "GET customer:1\nSET customer:1 changed\n"); !strings.Contains(out, "canary-of-the-data") || !strings.Contains(out, "read-only in the bastion") {
		t.Fatalf("%s", out)
	}
	if got := target.Admin(t, "GET", "customer:1"); got != "canary-of-the-data" {
		t.Fatalf("a read-only session wrote %q", got)
	}
	for name, password := range map[string]string{"a spent ticket": first, "the target's secret": redisSecret} {
		if out := cli("app", password, "GET customer:1\n"); !strings.Contains(out, "WRONGPASS") || strings.Contains(out, "canary") {
			t.Errorf("%s: %s", name, out)
		}
	}
	if out := cli("default", ticket(), "GET customer:1\n"); !strings.Contains(out, "another user") || strings.Contains(out, "canary") {
		t.Errorf("another user: %s", out)
	}
	if status, out, _ := rig.gateway.call(rig.admin, http.MethodPost, "/sessions/"+id+"/connect", map[string]any{"transport": "native"}); status != http.StatusForbidden {
		t.Errorf("somebody else's session: %d %s", status, out)
	}

	// It writes once the administrator says so; the end of the session ends what runs, and its ticket.
	rig.gateway.must(rig.admin, http.MethodPut, "/vault/accounts/"+account+"/database-mode", map[string]any{"databaseMode": "read_write"}, http.StatusOK)
	ran, ended := ticket(), make(chan string, 1)
	go func() { ended <- cli("app", ran, "SET customer:2 kept\nDEBUG SLEEP 5\n") }()
	waitUntil(t, 10*time.Second, "the write", func() bool { return target.Admin(t, "EXISTS", "customer:2") == "1" })
	time.Sleep(300 * time.Millisecond) // the server answers nobody while it sleeps: nothing says it has begun
	unused, began := ticket(), time.Now()
	rig.gateway.must(rig.alice, http.MethodDelete, "/sessions/"+id, nil, http.StatusOK)
	if took := time.Since(began); took > 2*time.Second {
		t.Errorf("ending the session took %s", took)
	}
	<-ended
	if out := cli("app", unused, "GET customer:1\n"); strings.Contains(out, "canary") || !strings.Contains(out, "WRONGPASS") {
		t.Errorf("a ticket outlived its session: %s", out)
	}
	waitUntil(t, 10*time.Second, "the connections to close on the target", func() bool { return !strings.Contains(target.Admin(t, "CLIENT", "LIST"), "user=app") })

	recording := rig.gateway.must(rig.auditor, http.MethodGet, "/sessions/"+id+"/recording?pageSize=100", nil, http.StatusOK)
	for _, text := range []string{"GET customer:1", "SET customer:1 changed", "SET customer:2 kept", "DEBUG SLEEP 5"} {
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
