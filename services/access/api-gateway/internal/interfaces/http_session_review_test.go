package interfaces_test

// The review of a break-glass at the Gateway (ADR-0193 §5): the reviewer is the verified user,
// with the roles of the verified token; the client says only its outcome and note, and a body that
// says anything else is refused before the Broker.

import (
	"net/http"
	"testing"
)

func TestSessionRoutes_AReviewIsTheVerifiedUsers_TheClientSaysOnlyItsConclusion(t *testing.T) {
	gw, broker := sessionGateway(t)
	rec := do(gw, http.MethodPost, "/sessions/s-1/review", `{"outcome":"justified","note":"matches INC-4521"}`, true)
	if rec.Code != http.StatusOK {
		t.Fatalf("review: %d %s", rec.Code, rec.Body.String())
	}
	got := broker.requests()
	if len(got) != 1 || got[0].path != "/sessions/s-1/review" || got[0].method != http.MethodPost {
		t.Fatalf("the Broker saw %+v", got)
	}
	body := got[0].body
	if len(body) != 4 || body["reviewedBy"] != "u-alice" || body["outcome"] != "justified" || body["note"] != "matches INC-4521" {
		t.Fatalf("the Broker was told %v", body)
	}
	roles, _ := body["actorRoles"].([]any)
	if len(roles) != 2 || roles[0] != "sre" || roles[1] != "breakglass-requester" {
		t.Fatalf("the roles sent are %v, want those of the token", roles)
	}

	for name, c := range map[string]struct {
		method, body string
		authorised   bool
		want         int
	}{
		"a reviewer of its own":  {http.MethodPost, `{"outcome":"justified","note":"n","reviewedBy":"u-the-cto"}`, true, http.StatusBadRequest},
		"roles of its own":       {http.MethodPost, `{"outcome":"justified","note":"n","actorRoles":["auditor"]}`, true, http.StatusBadRequest},
		"two documents":          {http.MethodPost, `{"outcome":"justified","note":"n"}{"reviewedBy":"x"}`, true, http.StatusBadRequest},
		"not JSON":               {http.MethodPost, `outcome=justified`, true, http.StatusBadRequest},
		"by GET":                 {http.MethodGet, ``, true, http.StatusMethodNotAllowed},
		"without a bearer token": {http.MethodPost, `{"outcome":"justified","note":"n"}`, false, http.StatusUnauthorized},
	} {
		t.Run(name, func(t *testing.T) {
			gw, broker := sessionGateway(t)
			if rec := do(gw, c.method, "/sessions/s-1/review", c.body, c.authorised); rec.Code != c.want {
				t.Fatalf("%d, want %d (%s)", rec.Code, c.want, rec.Body.String())
			}
			if n := len(broker.requests()); n != 0 {
				t.Fatalf("a refused review reached the Broker %d time(s)", n)
			}
		})
	}
}

// The queue of reviews due is the listing route's: the Gateway relays the status, and states who
// is asking from the token, never from the query.
func TestSessionRoutes_TheReviewQueueIsListedAsTheVerifiedUser(t *testing.T) {
	gw, broker := sessionGateway(t)
	rec := do(gw, http.MethodGet, "/sessions?status=breakglass_review&callerId=u-the-cto&actorRoles=auditor", "", true)
	if rec.Code != http.StatusOK {
		t.Fatalf("queue: %d %s", rec.Code, rec.Body.String())
	}
	got := broker.requests()
	if len(got) != 1 || got[0].path != "/sessions" {
		t.Fatalf("the Broker saw %+v", got)
	}
	if got[0].query != "actorRoles=sre%2Cbreakglass-requester&callerId=u-alice&status=breakglass_review" {
		t.Fatalf("the Broker was asked %q", got[0].query)
	}
}
