package interfaces_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/authorization/internal/application"
	"github.com/openbastion/openbastion/services/access/authorization/internal/domain"
	"github.com/openbastion/openbastion/services/access/authorization/internal/infrastructure"
	"github.com/openbastion/openbastion/services/access/authorization/internal/interfaces"
)

// The words of the three answers, as the Gateway relays them (ADR-0225).
func TestReadings_WhatTheClientReads(t *testing.T) {
	s, a := infrastructure.NewInMemoryStore(), &audit{}
	at := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	for _, p := range []domain.Policy{
		{ID: "p1", Name: "read", Role: "admin", ResourcePattern: application.PolicyAdminResource, ActionPattern: "authz:*", Effect: "allow", CreatedBy: "boss", CreatedAt: at},
		{ID: "p2", Name: "stop", Role: "ops", ResourcePattern: "vault:*", ActionPattern: "open", Effect: "deny", CreatedBy: "boss", CreatedAt: at},
	} {
		if err := s.Create(context.Background(), &p, func() error { return nil }); err != nil {
			t.Fatal(err)
		}
	}
	routes := interfaces.NewHTTPServer(application.NewAuthorizationService(s, a)).Routes()
	call := func(route, body string) (int, string) {
		rec := httptest.NewRecorder()
		routes.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/authz/v1/policies/"+route, strings.NewReader(body)))
		if rec.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("%s: may be kept", route)
		}
		return rec.Code, strings.TrimSpace(rec.Body.String())
	}
	const who = `"actorId":"u","actorRoles":["admin"]`
	const p2 = `{"id":"p2","name":"stop","role":"ops","resourcePattern":"vault:*","actionPattern":"open","effect":"deny","createdBy":"boss","createdAt":"2026-12-24T10:00:00Z"}`
	for _, tc := range []struct {
		route, body string
		status      int
		want        string
	}{
		{"list", `{` + who + `,"role":"ops","page":1,"pageSize":50}`, 200, `{"page":1,"pageSize":50,"totalItems":1,"items":[` + p2 + `]}`},
		{"list", `{` + who + `,"role":"none","page":1,"pageSize":50}`, 200, `{"page":1,"pageSize":50,"totalItems":0,"items":[]}`},
		{"list", `{` + who + `,"page":1,"pageSize":500}`, 400, "out of its bounds"},
		{"explain", `{` + who + `,"roles":["ops"],"resource":"vault:x","action":"open"}`, 200,
			`{"allowed":false,"outcome":"denied_by_policy","roles":["ops"],"policies":[{"policy":` + p2 + `,"part":"decides"}],"totalPolicies":1}`},
		{"explain", `{` + who + `,"userId":"usr_1","roles":[],"resource":"vault:x","action":"open"}`, 200, `{"allowed":false,"outcome":"no_policy","roles":[],"policies":[],"totalPolicies":0}`},
		{"explain", `{` + who + `,"roles":["ops"],"resource":"vault:x","action":"open","why":1}`, 400, "not of this route"},
		{"simulate", `{` + who + `,"policy":{"name":"n","role":"ops","resourcePattern":"vault:x","actionPattern":"open","effect":"allow"},"questions":[{"roles":["ops"],"resource":"vault:x","action":"open"}]}`, 200,
			`{"overlaps":{"sameRole":{"policies":[` + p2 + `],"total":1},"otherRoles":{"policies":[],"total":0}},"questions":[{"before":{"allowed":false,"outcome":"denied_by_policy"},"after":{"allowed":false,"outcome":"denied_by_policy"}}]}`},
		{"simulate", `{` + who + `,"policy":{"name":"n","role":"ops","resourcePattern":"vault:x","actionPattern":"open","effect":"deny"}}`, 200,
			`{"redundant":` + p2 + `,"overlaps":{"sameRole":{"policies":[],"total":0},"otherRoles":{"policies":[],"total":0}},"questions":[]}`},
		{"simulate", `{` + who + `,"policy":{"name":"n","role":"ops","resourcePattern":"vault:x","actionPattern":"open","effect":"no"}}`, 200, `{"refusal":"invalid_effect",`},
		{"list", `{"actorId":"u","actorRoles":["ops"],"page":1,"pageSize":50}`, 403, "access denied"},
	} {
		status, got := call(tc.route, tc.body)
		if status != tc.status || !strings.Contains(got, tc.want) || status == 200 && !json.Valid([]byte(got)) {
			t.Errorf("%s %s: %d %s", tc.route, tc.body, status, got)
		}
	}
	a.down = true
	if status, got := call("list", `{`+who+`,"page":1,"pageSize":50}`); status != 503 || strings.Contains(got, "p2") || strings.Contains(got, "10.9.8.2") {
		t.Errorf("without the audit: %d %s", status, got)
	}
}
