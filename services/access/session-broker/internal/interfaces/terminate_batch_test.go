package interfaces_test

import (
	"bytes"
	"encoding/json"
	"log"
	"net/http"
	"strings"
	"testing"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/application"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/infrastructure"
)

func batchBody(caller, reason string, ids ...string) string {
	b, _ := json.Marshal(map[string]any{"sessionIds": ids, "reason": reason, "callerId": caller, "actorRoles": []string{"dba"}})
	return string(b)
}

func TestTerminateBatchOverHTTP(t *testing.T) {
	svc := terminateService(terminateAuthz{authority: false})
	id := openOverHTTP(t, svc)
	const reason = "incident 42, access cut"

	for name, tc := range map[string]struct {
		body string
		code int
	}{
		"no body":          {"", 400},
		"an unknown field": {`{"sessionIds":["` + id + `"],"reason":"` + reason + `","callerId":"alice","filter":"all"}`, 400},
		"two bodies":       {batchBody("alice", reason, id) + batchBody("alice", reason, id), 400},
		"past the bound":   {batchBody("alice", reason, id) + strings.Repeat(" ", 1<<17), 400},
		"no reason":        {batchBody("alice", "", id), 400},
		"no caller":        {batchBody("", reason, id), 403},
	} {
		if rec := send(svc, http.MethodPost, "/sessions/terminate", tc.body); rec.Code != tc.code {
			t.Errorf("%s: %d %s, want %d", name, rec.Code, rec.Body, tc.code)
		}
	}
	if rec := send(svc, http.MethodDelete, "/sessions/terminate", batchBody("alice", reason, id)); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("DELETE: %d", rec.Code)
	}
	if rec := send(svc, http.MethodGet, "/sessions/"+id+"?callerId=alice", ""); !strings.Contains(rec.Body.String(), `"status":"active"`) {
		t.Fatalf("a refused batch ended the session: %s", rec.Body)
	}

	if rec := send(svc, http.MethodPost, "/sessions/terminate", batchBody("mallory", reason, id)); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"results":[{"sessionId":"`+id+`","outcome":"forbidden"}]`) {
		t.Fatalf("somebody else: %d %s", rec.Code, rec.Body)
	}
	rec := send(svc, http.MethodPost, "/sessions/terminate", batchBody("alice", reason, id, "session_nope"))
	var out map[string]any
	if rec.Code != 200 || rec.Header().Get("Cache-Control") != "no-store" || json.Unmarshal(rec.Body.Bytes(), &out) != nil || len(out) != 2 || out["batchId"] == "" ||
		!strings.Contains(rec.Body.String(), `"results":[{"sessionId":"`+id+`","outcome":"terminated"},{"sessionId":"session_nope","outcome":"not_found"}]`) {
		t.Fatalf("the requester: %d %s", rec.Code, rec.Body)
	}
}

func TestTerminateBatchOverHTTP_TheCauseIsInTheLogAlone(t *testing.T) {
	previous := log.Writer()
	var logged bytes.Buffer
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(previous) })
	svc := application.NewSessionBrokerService(infrastructure.NewInMemoryStore(), allowAuthz{}, okVault{}, quietAudit{}, oneAccount{}, downProxy{}, everyoneActive{})
	id := openOverHTTP(t, svc)
	rec := send(svc, http.MethodPost, "/sessions/terminate", batchBody("alice", "incident 42, access cut", id))
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"outcome":"unavailable"`) || strings.Contains(rec.Body.String(), leak) {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if !strings.Contains(logged.String(), id) || !strings.Contains(logged.String(), leak) {
		t.Fatalf("the cause is not in the log: %q", logged.String())
	}
}
