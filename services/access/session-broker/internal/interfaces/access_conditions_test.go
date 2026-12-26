package interfaces_test

// The refusal of a client whose conditions of access are not met (ADR-0236 §13, §14): its shape, and
// where the facts are read — the Gateway's header, never the body.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"

	"github.com/openbastion/openbastion/pkg/accesscontext"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/application"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/interfaces"
)

type officeOnly struct{ allowAuthz }

func (officeOnly) CheckAccessUnder(_ context.Context, known accesscontext.Facts, _ []string, _, action string) (application.AccessDecision, error) {
	if action != "session:create" { // a capability has no conditions
		return application.AccessDecision{Allowed: true}, nil
	}
	if known.SecondFactor && known.SourceAddress == netip.MustParseAddr("10.0.0.7") {
		return application.AccessDecision{Allowed: true, Conditional: true}, nil
	}
	return application.AccessDecision{Unmet: []string{"network", "second_factor"}, Conditional: true}, nil
}

func TestConditionsOverHTTP(t *testing.T) {
	routes := interfaces.NewHTTPServer(terminateService(officeOnly{})).Routes()
	call := func(path, body string, from string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
		if from != "" {
			accesscontext.Facts{SourceAddress: netip.MustParseAddr(from), SecondFactor: true}.Write(req.Header)
		}
		rec := httptest.NewRecorder()
		routes.ServeHTTP(rec, req)
		return rec
	}
	const refusal = `{"code":"access_conditions_not_met","message":"the conditions of this access are not met","unmet":["network","second_factor"]}`
	refused := func(rec *httptest.ResponseRecorder) {
		t.Helper()
		if rec.Code != http.StatusForbidden || strings.TrimSpace(rec.Body.String()) != refusal || rec.Header().Get("Content-Type") != "application/json" {
			t.Fatalf("%d %s", rec.Code, rec.Body)
		}
	}
	ask := func(extra string) string {
		return `{` + extra + `"requestedBy":"alice","actorRoles":["dba"],"targetAccountId":"acc1","protocol":"ssh","justification":"routine","durationMinutes":20}`
	}
	refused(call("/sessions", ask(""), ""))
	refused(call("/sessions", ask(""), "10.0.0.8"))
	refused(call("/sessions", ask(`"context":{"source_address":"10.0.0.7","second_factor":true},`), ""))
	rec := call("/sessions", ask(""), "10.0.0.7")
	if rec.Code != http.StatusCreated || strings.Contains(rec.Body.String(), "10.0.0.7") {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	_, rest, _ := strings.Cut(rec.Body.String(), `"id":"`)
	id, _, _ := strings.Cut(rest, `"`)
	refused(call("/sessions/"+id+"/connect", `{"callerId":"alice"}`, "10.0.0.8"))
	refused(call("/sessions/"+id+"/connect", `{"callerId":"alice"}`, ""))
	refused(call("/sessions/"+id+"/connect", `{"callerId":"alice","transport":"web_sftp"}`, "10.0.0.8"))
	if rec := call("/sessions/"+id+"/connect", `{"callerId":"alice"}`, "10.0.0.7"); rec.Code == http.StatusForbidden {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}
