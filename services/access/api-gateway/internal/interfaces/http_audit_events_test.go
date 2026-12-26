package interfaces_test

// GET /audit/events and /audit/events/{eventId} (ADR-0212): a facade on the Audit Service's
// journal, under its own permission, with the reader taken from the verified token.

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

const journalEventJSON = `{"id":"evt_1","at":"2026-12-02T10:00:00Z","actor_id":"u-alice","action":"session.create","result":"success","resource_type":"session","resource_id":"s1","resource_withheld":false,"emitter":"session-broker"}`

func journalPageJSON(page, size, total int, events ...string) string {
	return fmt.Sprintf(`{"version":3,"from":"2026-11-01T00:00:00Z","to":"2026-12-01T00:00:00Z","as_of":"2026-12-03T00:00:00Z","page":%d,"page_size":%d,"total":%d,"events":[%s]}`, page, size, total, strings.Join(events, ","))
}

var journalSignature = base64.StdEncoding.EncodeToString([]byte(strings.Repeat("k", 32)))

func journalDetailJSON() string {
	return `{"version":3,"event":` + journalEventJSON + `,"signature":"` + journalSignature + `"}`
}

func journalFixture(body string) *reportFixture {
	return &reportFixture{authzAllow: true, status: http.StatusOK, cacheControl: "no-store", body: body}
}

func getAudit(gw http.Handler, method, target, token string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rec := httptest.NewRecorder()
	gw.ServeHTTP(rec, req)
	return rec
}

func sameJSON(t *testing.T, got []byte, want string) {
	t.Helper()
	var g, w any
	if json.Unmarshal(got, &g) != nil || json.Unmarshal([]byte(want), &w) != nil || fmt.Sprint(g) != fmt.Sprint(w) {
		t.Fatalf("body %s\nwant %s", got, want)
	}
}

func askedJournalPermission(t *testing.T, f *reportFixture) {
	t.Helper()
	queries, _ := f.authzBody["queries"].([]any)
	if len(queries) != 1 {
		t.Fatalf("authorization queries %#v", f.authzBody)
	}
	q, _ := queries[0].(map[string]any)
	if q["resource"] != "audit:journal:all" || q["action"] != "audit:journal:read" || q["prefix"] == true {
		t.Fatalf("authorization query %#v, want the exact resource and action", q)
	}
	if roles, _ := f.authzBody["actor_roles"].([]any); len(roles) != 1 || roles[0] != "auditor" {
		t.Fatalf("roles %#v, want the verified token's", f.authzBody["actor_roles"])
	}
}

func TestAuditEvents_TheReaderIsTheTokens_AndTheFiltersAreRelayed(t *testing.T) {
	withheld := `{"id":"evt_2","at":"2026-12-02T09:00:00Z","actor_id":"","action":"auth.login_refused","result":"failure","resource_type":"login","resource_id":"","resource_withheld":true,"emitter":"authentication"}`
	f := journalFixture(journalPageJSON(2, 50, 52, journalEventJSON, withheld))
	rec := getAudit(f.gateway(t), http.MethodGet, "/audit/events?page=2&pageSize=50&actor=u-alice&action=session.create&dateFrom=2026-11-01T01:00:00%2B01:00&dateTo=2026-12-01T00:00:00Z", "good-token")
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" || rec.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("response %d %v %s", rec.Code, rec.Header(), rec.Body)
	}
	sameJSON(t, rec.Body.Bytes(), `{"page":2,"pageSize":50,"totalItems":52,"dateFrom":"2026-11-01T00:00:00Z","dateTo":"2026-12-01T00:00:00Z","asOf":"2026-12-03T00:00:00Z","items":[
		{"id":"evt_1","timestamp":"2026-12-02T10:00:00Z","actor":"u-alice","action":"session.create","resourceType":"session","resourceId":"s1","resourceWithheld":false,"result":"success","emitter":"session-broker"},
		{"id":"evt_2","timestamp":"2026-12-02T09:00:00Z","actor":"","action":"auth.login_refused","resourceType":"login","resourceId":"","resourceWithheld":true,"result":"failure","emitter":"authentication"}]}`)
	askedJournalPermission(t, f)
	if f.auditPath != "POST /audit/v1/journal/search" {
		t.Fatalf("Audit request %s", f.auditPath)
	}
	want := map[string]any{"reader_id": "user-verified", "actor": "u-alice", "action": "session.create", "from": "2026-11-01T00:00:00Z", "to": "2026-12-01T00:00:00Z", "page": 2.0, "page_size": 50.0}
	if fmt.Sprint(f.auditBody) != fmt.Sprint(want) {
		t.Fatalf("Audit body %v, want %v", f.auditBody, want)
	}
}

func TestAuditEvents_WithoutParameters_TheContractsDefaults(t *testing.T) {
	f := journalFixture(journalPageJSON(1, 20, 0))
	rec := getAudit(f.gateway(t), http.MethodGet, "/audit/events", "good-token")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"items":[]`) {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if want := (map[string]any{"reader_id": "user-verified", "page": 1.0, "page_size": 20.0}); fmt.Sprint(f.auditBody) != fmt.Sprint(want) {
		t.Fatalf("Audit body %v, want %v", f.auditBody, want)
	}
}

func TestAuditEvent_OneEventWithItsSignature(t *testing.T) {
	f := journalFixture(journalDetailJSON())
	rec := getAudit(f.gateway(t), http.MethodGet, "/audit/events/evt_1", "good-token")
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("response %d %s", rec.Code, rec.Body)
	}
	sameJSON(t, rec.Body.Bytes(), `{"id":"evt_1","timestamp":"2026-12-02T10:00:00Z","actor":"u-alice","action":"session.create","resourceType":"session","resourceId":"s1","resourceWithheld":false,"result":"success","emitter":"session-broker","signature":"`+journalSignature+`"}`)
	askedJournalPermission(t, f)
	if want := (map[string]any{"reader_id": "user-verified", "event_id": "evt_1"}); f.auditPath != "POST /audit/v1/journal/event" || fmt.Sprint(f.auditBody) != fmt.Sprint(want) {
		t.Fatalf("Audit request %s %v", f.auditPath, f.auditBody)
	}
}

// The reason of a grouped termination is served with its batch, for that action alone (ADR-0224 §8).
func TestAuditEvent_TheReasonOfAGroupedTermination(t *testing.T) {
	const both = `"termination_reason":"incident 42","termination_batch_id":"batch_1",`
	ended := strings.Replace(journalDetailJSON(), "session.create", "session.terminate", 1)
	with := func(body, fields string) string { return strings.Replace(body, `"signature"`, fields+`"signature"`, 1) }
	f := journalFixture(with(ended, both))
	rec := getAudit(f.gateway(t), http.MethodGet, "/audit/events/evt_1", "good-token")
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"terminationReason":"incident 42","terminationBatchId":"batch_1"`) {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	for name, body := range map[string]string{
		"another action":      with(journalDetailJSON(), both),
		"without its batch":   with(ended, `"termination_reason":"incident 42",`),
		"a control character": with(ended, strings.Replace(both, "incident 42", `a\nb`, 1)),
		"a batch too long":    with(ended, strings.Replace(both, "batch_1", strings.Repeat("b", 257), 1)),
		"in the list":         journalPageJSON(1, 20, 1, strings.Replace(journalEventJSON, `"id"`, both+`"id"`, 1)),
	} {
		target := "/audit/events/evt_1"
		if name == "in the list" {
			target = "/audit/events"
		}
		if rec := getAudit(journalFixture(body).gateway(t), http.MethodGet, target, "good-token"); rec.Code != 503 {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
}

// Who opened a session for somebody else is served with that person, for the events of sessions and of
// their approvals alone (ADR-0207 §11).
func TestAuditEvent_TheTwoIdentitiesOfASessionOnBehalf(t *testing.T) {
	const both = `"requested_by":"u-admin","on_behalf_of":"u-dylan",`
	with := func(body, fields string) string { return strings.Replace(body, `"signature"`, fields+`"signature"`, 1) }
	for _, action := range []string{"session.create", "workflow.approval_requested"} {
		body := with(strings.Replace(journalDetailJSON(), "session.create", action, 1), both)
		rec := getAudit(journalFixture(body).gateway(t), http.MethodGet, "/audit/events/evt_1", "good-token")
		if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"requestedBy":"u-admin","onBehalfOf":"u-dylan"`) {
			t.Fatalf("%s: %d %s", action, rec.Code, rec.Body)
		}
	}
	if rec := getAudit(journalFixture(journalDetailJSON()).gateway(t), http.MethodGet, "/audit/events/evt_1", "good-token"); rec.Code != 200 || strings.Contains(rec.Body.String(), "onBehalfOf") {
		t.Fatalf("an ordinary event: %d %s", rec.Code, rec.Body)
	}
	for name, body := range map[string]string{
		"another family":      with(strings.Replace(journalDetailJSON(), "session.create", "vault.account_onboarded", 1), both),
		"without who asked":   with(journalDetailJSON(), `"on_behalf_of":"u-dylan",`),
		"without for whom":    with(journalDetailJSON(), `"requested_by":"u-admin",`),
		"a control character": with(journalDetailJSON(), strings.Replace(both, "u-dylan", `u\ndylan`, 1)),
		"a name too long":     with(journalDetailJSON(), strings.Replace(both, "u-admin", strings.Repeat("b", 257), 1)),
	} {
		if rec := getAudit(journalFixture(body).gateway(t), http.MethodGet, "/audit/events/evt_1", "good-token"); rec.Code != 503 {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body)
		}
	}
}

func TestAuditEvents_RefusesABadQuery_BeforeAskingAnyone(t *testing.T) {
	for name, target := range map[string]string{
		"a forged reader":         "/audit/events?reader_id=mallory",
		"a filter off contract":   "/audit/events?result=failure",
		"a repeated filter":       "/audit/events?actor=a&actor=b",
		"an empty filter":         "/audit/events?actor=",
		"a query that is no form": "/audit/events?actor=%zz",
		"a semicolon":             "/audit/events?page=1;pageSize=2",
		"page 0":                  "/audit/events?page=0",
		"a page past the bound":   "/audit/events?page=1000001",
		"not a number":            "/audit/events?page=one",
		"101 events":              "/audit/events?pageSize=101",
		"no event":                "/audit/events?pageSize=0",
		"an actor too long":       "/audit/events?actor=" + strings.Repeat("a", 257),
		"an actor with a newline": "/audit/events?actor=a%0Ab",
		"an actor not in UTF-8":   "/audit/events?actor=%ff",
		"an action wildcard":      "/audit/events?action=session.*",
		"an action too long":      "/audit/events?action=" + strings.Repeat("a", 65),
		"a date without a time":   "/audit/events?dateFrom=2026-11-01",
		"an over-long date":       "/audit/events?dateTo=" + url.QueryEscape("2026-11-01T00:00:00."+strings.Repeat("0", 60)+"Z"),
		"no event identifier":     "/audit/events/",
		"a path under an event":   "/audit/events/evt_1/details",
		"an identifier too long":  "/audit/events/" + strings.Repeat("e", 129),
		"a query on an event":     "/audit/events/evt_1?reader_id=mallory",
	} {
		t.Run(name, func(t *testing.T) {
			f := journalFixture(journalPageJSON(1, 20, 0))
			rec := getAudit(f.gateway(t), http.MethodGet, target, "good-token")
			if rec.Code != http.StatusBadRequest || f.auditCalls != 0 || f.authzBody != nil {
				t.Fatalf("%d, %d Audit call(s), authorization asked %v", rec.Code, f.auditCalls, f.authzBody != nil)
			}
		})
	}
}

func TestAuditEvents_WithoutThePolicy_403_AndTheAuditServiceIsNotAsked(t *testing.T) {
	for _, target := range []string{"/audit/events", "/audit/events/evt_1", "/audit/events/evt_unknown"} {
		f := journalFixture(journalDetailJSON())
		f.authzAllow = false
		rec := getAudit(f.gateway(t), http.MethodGet, target, "good-token")
		if rec.Code != http.StatusForbidden || f.auditCalls != 0 || strings.TrimSpace(rec.Body.String()) != "forbidden" {
			t.Fatalf("%s: %d %q, %d Audit call(s)", target, rec.Code, rec.Body, f.auditCalls)
		}
	}
}

func TestAuditEvents_OnlyGET_AndOnlyWithAToken(t *testing.T) {
	for _, target := range []string{"/audit/events", "/audit/events/evt_1"} {
		f := journalFixture(journalDetailJSON())
		gw := f.gateway(t)
		if rec := getAudit(gw, http.MethodPost, target, "good-token"); rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("POST %s: %d", target, rec.Code)
		}
		if rec := getAudit(gw, http.MethodGet, target, ""); rec.Code != http.StatusUnauthorized {
			t.Errorf("no token, %s: %d", target, rec.Code)
		}
		if f.auditCalls != 0 || f.authzBody != nil {
			t.Errorf("%s: someone was asked", target)
		}
	}
}

func TestAuditEvents_FailsClosed_WithoutTheAuditServicesWords(t *testing.T) {
	const list, one = "/audit/events", "/audit/events/evt_1"
	page := func(event string) string { return journalPageJSON(1, 20, 1, event) }
	replaced := func(old, new string) string { return page(strings.Replace(journalEventJSON, old, new, 1)) }
	const down = "audit journal unavailable"
	for name, tc := range map[string]struct {
		target string
		change func(*reportFixture)
		code   int
		body   string
	}{
		"Authorization unreachable":      {list, func(f *reportFixture) { f.authzDown = true }, 503, "authorization unavailable"},
		"Authorization unreachable, one": {one, func(f *reportFixture) { f.authzDown = true }, 503, "authorization unavailable"},
		"the chain does not verify":      {list, func(f *reportFixture) { f.status, f.body = 503, "chain broken at evt_9" }, 503, down},
		"the chain does not verify, one": {one, func(f *reportFixture) { f.status, f.body = 503, "chain broken at evt_9" }, 503, down},
		"a window refused":               {list, func(f *reportFixture) { f.status, f.body = 400, "invalid_period" }, 400, "the period must be closed, in the past, and at most 31 days long"},
		"a refused event request":        {one, func(f *reportFixture) { f.status, f.body = 400, "invalid_query" }, 503, down},
		"an unknown event":               {one, func(f *reportFixture) { f.status, f.body = 404, "internal words" }, 404, "no such event"},
		"no such route":                  {list, func(f *reportFixture) { f.status, f.body = 404, "404 page not found" }, 503, down},
		"the Gateway itself is refused":  {list, func(f *reportFixture) { f.status = 403 }, 503, down},
		"a page a cache may keep":        {list, func(f *reportFixture) { f.cacheControl = "max-age=60" }, 503, down},
		"not JSON":                       {list, func(f *reportFixture) { f.body = "<html>" }, 503, down},
		"over the bound":                 {list, func(f *reportFixture) { f.body = page(journalEventJSON) + strings.Repeat(" ", 1<<20) }, 503, down},
		"two answers in one":             {list, func(f *reportFixture) { f.body = page(journalEventJSON) + page(journalEventJSON) }, 503, down},
		"another allowlist":              {list, func(f *reportFixture) { f.body = strings.Replace(f.body, `"version":3`, `"version":2`, 1) }, 503, down},
		"another page":                   {list, func(f *reportFixture) { f.body = journalPageJSON(2, 20, 1, journalEventJSON) }, 503, down},
		"another page size":              {list, func(f *reportFixture) { f.body = journalPageJSON(1, 100, 1, journalEventJSON) }, 503, down},
		"more events than counted":       {list, func(f *reportFixture) { f.body = journalPageJSON(1, 20, 0, journalEventJSON) }, 503, down},
		"more events than the page": {list, func(f *reportFixture) {
			f.body = journalPageJSON(1, 20, 21, strings.Split(strings.Repeat(journalEventJSON+"\n", 21), "\n")[:21]...)
		}, 503, down},
		"no list":                      {list, func(f *reportFixture) { f.body = strings.Replace(f.body, "["+journalEventJSON+"]", "null", 1) }, 503, down},
		"a field out of the allowlist": {list, func(f *reportFixture) { f.body = replaced(`"id"`, `"details":{"ticket":"CHG-1"},"id"`) }, 503, down},
		"an event without a result":    {list, func(f *reportFixture) { f.body = replaced(`"success"`, `""`) }, 503, down},
		"an event without an action":   {list, func(f *reportFixture) { f.body = replaced(`"session.create"`, `""`) }, 503, down},
		"a control character":          {list, func(f *reportFixture) { f.body = replaced(`"s1"`, `"s\n1"`) }, 503, down},
		"a withheld name given":        {list, func(f *reportFixture) { f.body = replaced(`"resource_withheld":false`, `"resource_withheld":true`) }, 503, down},
		"a missing resource unsaid":    {list, func(f *reportFixture) { f.body = replaced(`"s1"`, `""`) }, 503, down},
		"another event":                {one, func(f *reportFixture) { f.body = strings.Replace(f.body, "evt_1", "evt_2", 1) }, 503, down},
		"another allowlist, one":       {one, func(f *reportFixture) { f.body = strings.Replace(f.body, `"version":3`, `"version":2`, 1) }, 503, down},
		"no signature":                 {one, func(f *reportFixture) { f.body = strings.Replace(f.body, journalSignature, "", 1) }, 503, down},
	} {
		t.Run(name, func(t *testing.T) {
			f := journalFixture(page(journalEventJSON))
			if tc.target == one {
				f.body = journalDetailJSON()
			}
			tc.change(f)
			rec := getAudit(f.gateway(t), http.MethodGet, tc.target, "good-token")
			if rec.Code != tc.code || strings.TrimSpace(rec.Body.String()) != tc.body || rec.Header().Get("Cache-Control") != "no-store" {
				t.Fatalf("%d %q, want %d %q", rec.Code, rec.Body, tc.code, tc.body)
			}
		})
	}
}

func TestAuditEvents_Busy_RetryAfterIsBounded(t *testing.T) {
	for given, want := range map[string]string{"7": "7", "": "5", "86400": "5", "soon": "5"} {
		f := journalFixture("journal_busy")
		f.status, f.retryAfter = http.StatusTooManyRequests, given
		rec := getAudit(f.gateway(t), http.MethodGet, "/audit/events", "good-token")
		if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") != want || strings.TrimSpace(rec.Body.String()) != "journal_busy" {
			t.Fatalf("Retry-After %q: %d %q %q, want %q", given, rec.Code, rec.Header().Get("Retry-After"), rec.Body, want)
		}
	}
}
