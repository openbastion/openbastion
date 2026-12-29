package integration_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
)

// TestKubernetesCommands_AShellInAPodRunsWhatThePolicyLets is ADR-0238 (c): the proofs of ADR-0228, on the
// shell of a real pod, whose /bin/sh is that of BusyBox. What ran is read in the pod.
func TestKubernetesCommands_AShellInAPodRunsWhatThePolicyLets(t *testing.T) {
	rig := startKubernetesRig(t, 20930, "", "")
	gateway := rig.gateway
	account := rig.account("commands", nil)
	setPolicy := func(token, policy string, want int) {
		t.Helper()
		gateway.must(token, http.MethodPut, "/vault/accounts/"+account+"/command-policy", map[string]any{"commandPolicy": json.RawMessage(policy)}, want)
	}
	open := func() (string, *podTerminal) {
		t.Helper()
		id := rig.session(account)
		term, ready := gateway.attachPod(rig.alice, id)
		if !ready {
			t.Fatalf("no shell: %+v\n%s", term.closed, rig.proxy.out)
		}
		term.typeKeys("\r")
		term.until("# ")
		return id, term
	}
	typeKeys := func(term *podTerminal, keys ...string) {
		t.Helper()
		for _, k := range keys {
			term.typeKeys(k)
			time.Sleep(350 * time.Millisecond) // a person: what follows a refusal at once is dropped
		}
	}
	made := func(name string) bool {
		return rig.cluster.inPod(t, "web-0", "test -e /tmp/"+name+" && echo yes || echo no") == "yes"
	}
	appears := func(name string) {
		t.Helper()
		waitUntil(t, 10*time.Second, name+" to be made", func() bool { return made(name) })
	}
	resize := func(term *podTerminal, columns int) {
		t.Helper()
		if err := term.conn.Write(context.Background(), websocket.MessageText, fmt.Appendf(nil, `{"type":"resize","cols":%d,"rows":40}`, columns)); err != nil {
			t.Fatal(err)
		}
		time.Sleep(500 * time.Millisecond)
	}

	const policy = `{"rules":[{"command":"touch","outcome":"deny"},{"command":"mkdir","outcome":"alert"},{"command":"rmdir","outcome":"review"}],"otherwise":"allow"}`
	setPolicy(rig.alice, policy, http.StatusForbidden)
	before, bare := open() // before the policy
	typeKeys(bare, "cd /tmp\r", "x")
	resize(bare, 101)
	typeKeys(bare, "touch lost\r")
	appears("lost") // the shell of BusyBox forgot the "x": this is what the guard has to stand
	setPolicy(rig.admin, policy, http.StatusOK)
	typeKeys(bare, "touch two\r") // a session keeps the policy it was connected with
	appears("two")

	id, term := open()
	connected, earlier := rig.events(t, id, "session.connect"), rig.events(t, before, "session.connect")
	if len(connected) != 1 || len(connected[0]["command_policy_sha256"]) != 64 || connected[0]["command_rule_count"] != "3" || connected[0]["account_id"] != account ||
		connected[0]["command_policy_sha256"] == earlier[0]["command_policy_sha256"] {
		t.Errorf("session.connect says %v, and %v before the policy", connected, earlier)
	}
	t.Run("refused and signalled", func(t *testing.T) {
		typeKeys(term, "cd /tmp\r", "touch bad\r", "\r", `t\ouch bad`+"\r", "\r", "true;/bin/'touch' bad\r", "\r", "tou\tch bad\r", "\r", "sh -c 'touch bad'\r", "\r",
			"xtouch bad\x01\x04\r", "touch bad", "\x03", "\r", "mkdir three\r")
		appears("three")
		if made("bad") {
			t.Fatal("a refused command ran")
		}
		refused, alerted := rig.events(t, id, "session.command_refused"), rig.events(t, id, "session.command_alerted")
		if len(refused) != 5 || refused[0]["program"] != "touch" || refused[0]["rule"] != "1" || refused[0]["account_id"] != account {
			t.Errorf("refused %v", refused)
		}
		if len(alerted) != 1 || alerted[0]["rule"] != "2" || strings.Contains(fmt.Sprint(alerted), "three") {
			t.Errorf("alerted %v", alerted)
		}
	})
	t.Run("a resize within a line", func(t *testing.T) {
		typeKeys(term, "\r", "x")
		resize(term, 102)
		typeKeys(term, "touch resized\r", "\r", "mkdir after-resize\r")
		appears("after-resize")
		if made("resized") {
			t.Fatal("a refused command ran: its beginning was lost at the resize")
		}
		term.until("xtouch: not found")
	})

	type review struct {
		ID, SessionID, AccountID, Program string
		Lines                             []string
	}
	pending := func(token string) []review {
		t.Helper()
		var list struct{ Items []review }
		if err := json.Unmarshal([]byte(gateway.must(token, http.MethodGet, "/command-reviews", nil, http.StatusOK)), &list); err != nil {
			t.Fatal(err)
		}
		return list.Items
	}
	waiting := func() review {
		t.Helper()
		var got []review
		waitUntil(t, 10*time.Second, "a review to wait", func() bool { got = pending(rig.oncall); return len(got) == 1 })
		return got[0]
	}
	decide := func(token string, r review, decision string, want int) {
		t.Helper()
		gateway.must(token, http.MethodPost, "/command-reviews/"+r.ID+"/"+decision, map[string]any{"revision": 1}, want)
	}
	t.Run("approved by another person", func(t *testing.T) {
		typeKeys(term, "rmdir three\r")
		r := waiting()
		if r.SessionID != id || r.AccountID != account || r.Program != "rmdir" || len(pending(rig.alice)) != 0 {
			t.Errorf("the list says %+v", r)
		}
		decide(rig.alice, r, "approve", http.StatusNotFound) // alice has the right, and it is her line
		var shown review
		if raw := gateway.must(rig.oncall, http.MethodGet, "/command-reviews/"+r.ID, nil, http.StatusOK); json.Unmarshal([]byte(raw), &shown) != nil || len(shown.Lines) != 1 || shown.Lines[0] != "rmdir three" {
			t.Errorf("the reviewer reads %s", raw)
		}
		if !made("three") {
			t.Fatal("the line ran before anyone approved it")
		}
		resize(term, 103) // the shell loses the line that waits: it is typed again
		decide(rig.oncall, r, "approve", http.StatusOK)
		waitUntil(t, 10*time.Second, "the directory to go", func() bool { return !made("three") })
		typeKeys(term, "\r", "rmdir after-resize\r")
		decide(rig.oncall, waiting(), "reject", http.StatusOK)
		term.until("it was rejected")
		time.Sleep(350 * time.Millisecond)
	})
	t.Run("ended while a line waits", func(t *testing.T) {
		cutID, cut := open()
		typeKeys(cut, "cd /tmp\r", "rmdir after-resize\r")
		r := waiting()
		gateway.must(rig.alice, http.MethodDelete, "/sessions/"+cutID, nil, http.StatusOK)
		if got := cut.end(); got != "session_revoked" {
			t.Errorf("ended %q", got)
		}
		if status, _, _ := gateway.call(rig.oncall, http.MethodPost, "/command-reviews/"+r.ID+"/approve", map[string]any{"revision": 1}); status == http.StatusOK {
			t.Error("a line of a session that is over is approved")
		}
	})
	recording := gateway.must(rig.auditor, http.MethodGet, "/sessions/"+id+"/recording?pageSize=100", nil, http.StatusOK)
	if n := strings.Count(recording, "the line above was refused and not run"); n != 6 || !strings.Contains(recording, "touch bad") {
		t.Errorf("%d refusals in the recording, want 6: %s", n, recording)
	}

	_ = rig.workflow.cmd.Process.Kill()
	_, _ = rig.workflow.cmd.Process.Wait()
	typeKeys(term, "\r", "rmdir after-resize\r")
	term.until("could not be asked for")
	time.Sleep(350 * time.Millisecond)
	typeKeys(term, "\r", "echo > still\r")
	appears("still")
	// Without the audit, the recorder already takes no line: the session ends, and nothing runs.
	_ = rig.audit.cmd.Process.Kill()
	_, _ = rig.audit.cmd.Process.Wait()
	typeKeys(term, "mkdir unsignalled\r")
	if got := term.end(); got != "recording_unavailable" {
		t.Errorf("ended %q", got)
	}
	if made("unsignalled") || !made("after-resize") {
		t.Error("a line ran without its audit or its review")
	}
}
