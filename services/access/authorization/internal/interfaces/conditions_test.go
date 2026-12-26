package interfaces_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"context"

	"github.com/openbastion/openbastion/services/access/authorization/internal/application"
	"github.com/openbastion/openbastion/services/access/authorization/internal/domain"
	"github.com/openbastion/openbastion/services/access/authorization/internal/infrastructure"
	"github.com/openbastion/openbastion/services/access/authorization/internal/interfaces"
)

// ADR-0236: the words of the conditions on each route.
func TestConditions_OnTheWire(t *testing.T) {
	s := infrastructure.NewInMemoryStore()
	if err := s.Create(context.Background(), &domain.Policy{ID: "p1", Role: "admin", ResourcePattern: application.PolicyAdminResource, ActionPattern: "*", Effect: "allow"}, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	noon := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	routes := interfaces.NewHTTPServer(application.NewAuthorizationService(s, &audit{}).WithProofs(&proofs{}).WithClock(func() time.Time { return noon })).Routes()
	step := func(route, body string, status int, want string) {
		t.Helper()
		rec := httptest.NewRecorder()
		routes.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/authz/v1/"+route, strings.NewReader(body)))
		got, exact := strings.TrimSpace(rec.Body.String()), strings.HasPrefix(want, "{")
		if rec.Code != status || !strings.Contains(got, want) || exact && got != want {
			t.Errorf("%s %s: %d %s", route, body, rec.Code, got)
		}
	}
	const hours = `{"time":{"days":["thu"],"from":"08:00","to":"18:00","timeZone":"UTC"},"networks":["192.0.2.0/24"]}`
	const rule = `"name":"n","role":"ops","resourcePattern":"vault:account:*","actionPattern":"session:create","effect":"allow"`
	const who = `"actorId":"usr_a","actorRoles":["admin"]`
	step("policies/conditional", `{`+rule+`,`+who+`,"conditions":{"networks":["10.0.0.1/8"]}}`, 400, "without host bits")
	step("policies/conditional", `{`+rule+`,`+who+`,"conditions":`+hours+`}`, 201, `policy_`)
	step("policies/list", `{`+who+`,"role":"ops","page":1,"pageSize":10}`, 200, `"effect":"allow","conditions":`+hours)

	const q = `"resource":"vault:account:1","action":"session:create"`
	// A caller that sends no context reads the answer of before: some refuse a field they do not know.
	step("check-access", `{"actor_roles":["ops"],`+q+`}`, 200, `{"allowed":false,"requires_approval":false,"decision_reason":"the conditions of the access are not met"}`)
	step("capabilities", `{"actor_roles":["ops"],"queries":[{`+q+`}]}`, 200, `{"allowed":[false]}`)
	step("check-access", `{"actor_roles":["ops"],`+q+`,"context":{}}`, 200, `{"allowed":false,"requires_approval":false,"decision_reason":"the conditions of the access are not met","outcome":"conditions_not_met","unmet":["network"],"conditional":true}`)
	step("check-access", `{"actor_roles":["ops"],`+q+`,"context":{"source_address":"192.0.2.1"}}`, 200, `"outcome":"allowed","conditional":true,"allowed_until":"2026-12-24T18:00:00Z"}`)
	step("capabilities", `{"actor_roles":["ops"],"queries":[{`+q+`},{"resource":"x","action":"y"}],"context":{}}`, 200, `{"allowed":[false,false],"unmet":[["network"],null]}`)
	step("capabilities", `{"actor_roles":["ops"],"queries":[{`+q+`}],"context":{"source_address":"192.0.2.1"}}`, 200, `{"allowed":[true]}`)
	step("policies/explain", `{`+who+`,"roles":["ops"],`+q+`,"context":{"at":"2026-12-25T12:00:00Z","sourceAddress":"192.0.2.1"}}`, 200, `"part":"unmet","unmet":["time"]`)
	step("policies/explain", `{`+who+`,"roles":["ops"],`+q+`,"context":{"sourceAddress":"192.0.2.1"}}`, 200, `"allowed":true,"outcome":"allowed","allowedUntil":"2026-12-24T18:00:00Z"`)
	step("policies/explain", `{`+who+`,"roles":["ops"],`+q+`,"context":{"moon":"full"}}`, 400, "not of this route")
	step("policies/simulate", `{`+who+`,"policy":{`+rule+`,"conditions":{"secondFactor":"required"}},"questions":[{"roles":["ops"],`+q+`}],"context":{"secondFactor":true}}`, 200,
		`"questions":[{"before":{"allowed":false,"outcome":"conditions_not_met"},"after":{"allowed":true,"outcome":"allowed"}}]`)
	step("policies/simulate", `{`+who+`,"policy":{`+rule+`,"conditions":{}}}`, 200, `"refusal":"invalid_conditions"`)
}
