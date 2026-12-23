package integration_test

// Several sessions ended in one gesture (ADR-0224), on real processes: Audit, Authorization,
// Authentication, the Vault, the Command Recorder, two SSH proxies, the Session Broker and two API
// Gateways, with real SSH clients and a real target.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestSessionTerminateBatch_AcrossRealProcesses(t *testing.T) {
	root := repoRoot(t)
	auditBin := buildBinary(t, root, "./services/recording-audit/audit-service/cmd/audit-service", "audit-service-224")
	authzBin := buildBinary(t, root, "./services/access/authorization/cmd/authorization", "authorization-224")
	authnBin := buildBinary(t, root, "./services/access/authentication/cmd/authentication", "authentication-224")
	vaultBin := buildBinary(t, root, "./services/vault/password-vault/cmd/password-vault", "password-vault-224")
	recorderBin := buildBinary(t, root, "./services/recording-audit/command-recorder/cmd/command-recorder", "command-recorder-224")
	proxyBin := buildBinary(t, root, "./services/proxy/ssh-proxy/cmd/ssh-proxy", "ssh-proxy-224")
	brokerBin := buildBinary(t, root, "./services/access/session-broker/cmd/session-broker", "session-broker-224")
	gatewayBin := buildBinary(t, root, "./services/access/api-gateway/cmd/api-gateway", "api-gateway-224")

	audit := startService(t, root, auditBin, "20401")
	authz := startService(t, root, authzBin, "20402")
	authn := startService(t, root, authnBin, "20403", "SKIP_DEMO_SEED=1")
	vault := startService(t, root, vaultBin, "20404", "SKIP_DEMO_SEED=1", "AUTHORIZATION_URL="+authz.baseURL)
	recorder := startService(t, root, recorderBin, "20405", "AUTHORIZATION_URL="+authz.baseURL, "AUDIT_URL="+audit.baseURL)
	spy := startAuditSpy(t, audit.baseURL)
	proxyEnv := func(sshAddr string) []string {
		return []string{"VAULT_URL=" + vault.baseURL, "AUDIT_URL=" + spy.baseURL, "PROXY_SERVICE_ID=ssh-proxy",
			"RECORDER_URL=" + recorder.baseURL, "RECORDING_POLICY=required", "SSH_PUBLIC_ENDPOINT=" + sshAddr}
	}
	const ssh2 = "localhost:20409"
	startServiceWithExtraPort(t, root, proxyBin, "20406", "20407", proxyEnv("localhost:20407")...)
	second := startServiceWithExtraPort(t, root, proxyBin, "20408", "20409", proxyEnv(ssh2)...)
	broker := startService(t, root, brokerBin, "20410",
		"AUTHORIZATION_URL="+authz.baseURL, "AUTHENTICATION_URL="+authn.baseURL, "VAULT_URL="+vault.baseURL, "AUDIT_URL="+spy.baseURL,
		"SSH_PROXY_URLS=http://127.0.0.1:20406,http://127.0.0.1:20408")
	gatewayEnv := func(burst string) []string {
		return []string{"AUTHENTICATION_URL=" + authn.baseURL, "SESSION_BROKER_URL=" + broker.baseURL, "AUTHORIZATION_URL=" + authz.baseURL,
			"AUDIT_URL=" + audit.baseURL, "COMMAND_RECORDER_URL=" + recorder.baseURL, "SESSION_REQUEST_BURST=500", "CLIENT_REQUEST_BURST=2000", "SESSION_ACTION_BURST=" + burst}
	}
	gw := startService(t, root, gatewayBin, "20411", gatewayEnv("200")...)
	strict := startService(t, root, gatewayBin, "20412", gatewayEnv("5")...)

	const targetSecret = "terminate-batch-target-secret"
	targetAddr := startObservedInteractiveTargetSSHServer(t, targetSecret, func(string) {})
	admin := []string{"platform-admin"}
	authzCreatePolicy(t, authz.baseURL, admin, "vault-admin", "vault:account-admin:*", "allow")
	const cut, kept = "acc_batch_cut", "acc_batch_kept"
	for _, id := range []string{cut, kept} {
		onboardAccountFull(t, vault.baseURL, id, id, "root", targetAddr, targetSecret, []string{"vault-admin"})
		authzCreatePolicy(t, authz.baseURL, admin, "dba", "vault:account:"+id, "allow")
	}
	authzCreatePolicy(t, authz.baseURL, admin, "oncall", "session-terminate:account:"+cut, "allow")
	authzCreatePolicy(t, authz.baseURL, admin, "auditor", "audit:journal:all", "allow")
	login := func(user string, roles ...string) string {
		authCreateUser(t, authn.baseURL, user, user, user+"-password-123", roles)
		tok, status := gatewayLogin(t, gw.baseURL, user, user+"-password-123")
		if status != http.StatusOK {
			t.Fatalf("login %s: %d", user, status)
		}
		return tok
	}
	operator, carol, auditor := login("operator", "dba"), login("carol", "oncall"), login("auditor", "auditor")
	carolID := userIDOf(t, carol)

	create := func(account string) string {
		t.Helper()
		sess, status := gatewayCreateSession(t, gw.baseURL, operator, "", nil, account)
		if status != http.StatusCreated || sess == nil || sess.Status != "active" {
			t.Fatalf("session on %s: %d %+v", account, status, sess)
		}
		return sess.ID
	}
	open := func(account string) (string, *shell, string) {
		t.Helper()
		id := create(account)
		endpoint, ticket, status := gatewayConnect(t, gw.baseURL, operator, id)
		if status != http.StatusOK {
			t.Fatalf("connect: %d", status)
		}
		return id, openShell(t, endpoint, ticket), endpoint
	}
	statusOf := func(id string) string {
		s, _ := gatewayGetSession(t, gw.baseURL, operator, id)["status"].(string)
		return s
	}
	const reason = "incident 42 : compte compromis"
	type answer struct {
		BatchID string `json:"batchId"`
		Results []struct{ SessionID, Outcome string }
	}
	end := func(base, token string, ids ...string) (int, answer, string) {
		t.Helper()
		body, _ := json.Marshal(map[string]any{"sessionIds": ids, "reason": reason})
		code, _, text := rawRequest(t, http.MethodPost, base+"/sessions/terminate", token, string(body))
		var out answer
		if code == http.StatusOK {
			if err := json.Unmarshal([]byte(text), &out); err != nil || len(out.Results) != len(ids) {
				t.Fatalf("%v %s", err, text)
			}
		}
		return code, out, text
	}
	count := func(out answer, outcome string) (n int) {
		for _, r := range out.Results {
			if r.Outcome == outcome {
				n++
			}
		}
		return n
	}

	var batch answer
	var ended string
	t.Run("the shells she may cut are cut on both proxies, the other stays open, and each is on the record", func(t *testing.T) {
		type opened struct {
			id string
			sh *shell
		}
		onProxy := map[string]opened{}
		for i := 0; i < 12 && len(onProxy) < 2; i++ {
			id, sh, endpoint := open(cut)
			if _, have := onProxy[endpoint]; !have {
				onProxy[endpoint] = opened{id, sh}
			}
		}
		if len(onProxy) != 2 {
			t.Fatalf("the sessions reached %d proxy instance(s), want both", len(onProxy))
		}
		keptID, keptShell, _ := open(kept)
		var ids []string
		for _, o := range onProxy {
			ids = append(ids, o.id)
		}
		forged := `{"sessionIds":["` + ids[0] + `"],"reason":"` + reason + `","callerId":"` + userIDOf(t, operator) + `","actorRoles":["dba"]}`
		if code, _, text := rawRequest(t, http.MethodPost, gw.baseURL+"/sessions/terminate", carol, forged); code != http.StatusBadRequest || statusOf(ids[0]) != "active" {
			t.Fatalf("a body that says who asks: %d %s", code, text)
		}

		code, out, text := end(gw.baseURL, carol, append(ids, keptID)...)
		if code != http.StatusOK || out.Results[0].Outcome != "terminated" || out.Results[1].Outcome != "terminated" || out.Results[2].Outcome != "forbidden" {
			t.Fatalf("%d %s", code, text)
		}
		batch, ended = out, ids[0]
		for endpoint, o := range onProxy {
			if !o.sh.closedWithin(2 * time.Second) {
				t.Fatalf("the shell on %s is still open", endpoint)
			}
			if s := statusOf(o.id); s != "terminated" {
				t.Fatalf("the session is %q", s)
			}
		}
		_, _ = keptShell.stdin.Write([]byte("still-here\r"))
		keptShell.waitFor("out:still-here")
		for i, id := range append(ids, keptID) {
			waitUntil(t, 5*time.Second, "the event", func() bool { return len(spy.cuts(id)) > 0 })
			got := spy.cuts(id)
			if e := got[0]; len(got) != 1 || e.ActorID != carolID || e.Success != (i < 2) || e.Details["reason"] != reason || e.Details["batch_id"] != out.BatchID || e.Details["protocol"] != "ssh" {
				t.Fatalf("the events of session %d: %+v", i, got)
			}
		}
	})

	t.Run("the reason is read in the detail of the event, not in the list", func(t *testing.T) {
		code, _, list := rawRequest(t, http.MethodGet, gw.baseURL+"/audit/events?pageSize=100&action=session.terminate&actor="+carolID, auditor, "")
		var page struct {
			Items []struct{ ID, ResourceID string }
		}
		if code != http.StatusOK || json.Unmarshal([]byte(list), &page) != nil || len(page.Items) != 3 || strings.Contains(list, "incident 42") {
			t.Fatalf("%d %s", code, list)
		}
		for _, e := range page.Items {
			if e.ResourceID != ended {
				continue
			}
			var got struct{ TerminationReason, TerminationBatchID string }
			code, _, text := rawRequest(t, http.MethodGet, gw.baseURL+"/audit/events/"+e.ID, auditor, "")
			if code != http.StatusOK || json.Unmarshal([]byte(text), &got) != nil || got.TerminationReason != reason || got.TerminationBatchID != batch.BatchID {
				t.Fatalf("%d %s", code, text)
			}
			return
		}
		t.Fatalf("the event of %s is not in %s", ended, list)
	})

	t.Run("two people at once: one end and one success for each session", func(t *testing.T) {
		var ids []string
		for range 10 {
			ids = append(ids, create(cut))
		}
		got := make(chan answer, 2)
		for _, token := range []string{carol, operator} {
			go func() {
				body, _ := json.Marshal(map[string]any{"sessionIds": ids, "reason": reason})
				req, _ := http.NewRequest(http.MethodPost, gw.baseURL+"/sessions/terminate", strings.NewReader(string(body)))
				req.Header.Set("Authorization", "Bearer "+token)
				var out answer
				if resp, err := http.DefaultClient.Do(req); err == nil {
					_ = json.NewDecoder(resp.Body).Decode(&out)
					resp.Body.Close()
				}
				got <- out
			}()
		}
		a, b := <-got, <-got
		if count(a, "terminated")+count(b, "terminated") != 10 || count(a, "not_active")+count(b, "not_active") != 10 {
			t.Fatalf("%+v\n%+v", a, b)
		}
		for _, id := range ids {
			if n := len(spy.cuts(id)); n != 1 {
				t.Fatalf("%d ends of %s on the record, want one", n, id)
			}
		}
	})

	t.Run("the client goes away: the batch goes on", func(t *testing.T) {
		var ids []string
		for range 50 {
			ids = append(ids, create(cut))
		}
		body, _ := json.Marshal(map[string]any{"sessionIds": ids, "reason": reason})
		ctx, cancel := context.WithCancel(context.Background())
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost, gw.baseURL+"/sessions/terminate", strings.NewReader(string(body)))
		req.Header.Set("Authorization", "Bearer "+carol)
		// A proxy that does not answer holds the batch while the client leaves.
		if err := second.cmd.Process.Signal(syscall.SIGSTOP); err != nil {
			t.Fatal(err)
		}
		time.AfterFunc(500*time.Millisecond, cancel)
		if _, err := http.DefaultClient.Do(req); err == nil {
			t.Fatal("the batch was over before the client left")
		}
		if spy.anyCut(ids) {
			t.Fatal("a session was ended although a proxy had not confirmed")
		}
		if err := second.cmd.Process.Signal(syscall.SIGCONT); err != nil {
			t.Fatal(err)
		}
		waitUntil(t, 10*time.Second, "every session to be ended", func() bool { return statusOf(ids[49]) == "terminated" })
		for _, id := range ids {
			if s := statusOf(id); s != "terminated" {
				t.Fatalf("%s is %s", id, s)
			}
		}
	})

	t.Run("a batch the budget refuses does not reach the Broker, and one of 50 costs 5", func(t *testing.T) {
		var ids []string
		for range 50 {
			ids = append(ids, create(cut))
		}
		start := time.Now()
		code, out, text := end(strict.baseURL, carol, ids...)
		if code != http.StatusOK || count(out, "terminated") != 50 {
			t.Fatalf("a burst of 5 pays for 50 sessions: %d %s", code, text)
		}
		t.Logf("50 sessions ended in %s", time.Since(start).Round(time.Millisecond))
		one := create(cut)
		if code, _, text := end(strict.baseURL, carol, one); code != http.StatusTooManyRequests || statusOf(one) != "active" {
			t.Fatalf("the sixth token: %d %s", code, text)
		}
	})

	t.Run("the audit down does not keep access open", func(t *testing.T) {
		id, sh, _ := open(cut)
		spy.setDown(true)
		defer spy.setDown(false)
		if code, out, text := end(gw.baseURL, carol, id); code != http.StatusOK || out.Results[0].Outcome != "terminated" || !sh.closedWithin(2*time.Second) {
			t.Fatalf("%d %s", code, text)
		}
	})

	t.Run("a proxy instance down: nothing is claimed, and the same batch finishes when it is back", func(t *testing.T) {
		ids := []string{create(cut), create(cut)}
		_ = second.cmd.Process.Kill()
		_, _ = second.cmd.Process.Wait()
		if code, out, text := end(gw.baseURL, carol, ids...); code != http.StatusOK || count(out, "unavailable") != 2 {
			t.Fatalf("%d %s", code, text)
		}
		for _, id := range ids {
			if s := statusOf(id); s != "active" {
				t.Fatalf("%s is %s", id, s)
			}
		}
		startServiceWithExtraPort(t, root, proxyBin, "20408", "20409", proxyEnv(ssh2)...)
		waitUntil(t, 20*time.Second, "the same batch to finish", func() bool {
			_, out, _ := end(gw.baseURL, carol, ids...)
			return count(out, "unavailable") == 0
		})
		if got := fmt.Sprint(statusOf(ids[0]), statusOf(ids[1])); got != "terminatedterminated" {
			t.Fatal(got)
		}
	})
}

func (s *auditSpy) anyCut(ids []string) bool {
	for _, id := range ids {
		if len(s.cuts(id)) > 0 {
			return true
		}
	}
	return false
}
