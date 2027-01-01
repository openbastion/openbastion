package interfaces_test

import (
	"strings"
	"testing"
)

const scimStatusAnswer = `{"providers":[{"id":"corp","label":"Corp","source":"saml","require_provisioned":true,"last_request_at":"2026-12-30T10:00:00Z","active_persons":3,"inactive_persons":1,"groups":2,"secret_expires_at":null,"held_since":"2026-12-30T09:00:00Z","confirmed_until":null}]}`

// ADR-0244 (c): where SCIM stands is for who may read the users, and nothing is made up of an answer
// that cannot be.
func TestSCIMStatus_IsForWhoReadsTheUsers(t *testing.T) {
	w := users(t, 100)
	w.others = map[string]string{"/auth/v1/internal/scim-status": scimStatusAnswer}
	w.want(t, w.do("GET", "/directory/scim", ""), 403, "forbidden")
	if len(w.read) != 0 {
		t.Fatalf("asked without the right: %v", w.read)
	}
	w.allow("directory:user:read directory:user-admin")
	rec := w.do("GET", "/directory/scim", "")
	want := `{"providers":[{"id":"corp","label":"Corp","source":"saml","requireProvisioned":true,"lastRequestAt":"2026-12-30T10:00:00Z","activePersons":3,"inactivePersons":1,"groups":2,"heldSince":"2026-12-30T09:00:00Z"}]}`
	if rec.Code != 200 || strings.TrimSpace(rec.Body.String()) != want || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	w.want(t, w.do("GET", "/directory/scim?provider=corp", ""), 400, "unsupported query parameter")
	if rec := w.do("POST", "/directory/scim", "{}"); rec.Code != 405 {
		t.Errorf("POST: %d", rec.Code)
	}
	if last := w.read[len(w.read)-1]; last != "/auth/v1/internal/scim-status?silence=true" {
		t.Errorf("asked %s", last)
	}
	silent := strings.Replace(scimStatusAnswer, `"confirmed_until":null`, `"confirmed_until":null,"silent_reason":"no_secret","silent_since":"2026-12-30T10:00:00Z"`, 1)
	w.others = map[string]string{"/auth/v1/internal/scim-status": silent} // ADR-0252
	if rec := w.do("GET", "/directory/scim", ""); !strings.Contains(rec.Body.String(), `"silentReason":"no_secret","silentSince":"2026-12-30T10:00:00Z"`) {
		t.Errorf("silent: %s", rec.Body)
	}
	w.others = map[string]string{"/auth/v1/internal/scim-status": `{"providers":[]}`}
	if rec := w.do("GET", "/directory/scim", ""); strings.TrimSpace(rec.Body.String()) != `{"providers":[]}` {
		t.Errorf("none: %s", rec.Body)
	}
	for _, bad := range []string{
		strings.Replace(scimStatusAnswer, `"saml"`, `"ldap"`, 1), strings.Replace(scimStatusAnswer, `"corp"`, `""`, 1),
		strings.Replace(scimStatusAnswer, `"groups":2`, `"groups":-1`, 1), strings.Replace(scimStatusAnswer, `"label"`, `"secret":"x","label"`, 1),
		strings.Replace(silent, `"no_secret"`, `"gone"`, 1),
	} {
		w.others = map[string]string{"/auth/v1/internal/scim-status": bad}
		w.want(t, w.do("GET", "/directory/scim", ""), 503, "users unavailable")
	}
}

func TestSCIMStatus_OfAnAccount_IsOfItsReadingAlone(t *testing.T) {
	w := users(t, 100)
	w.allow("directory:user:read directory:user-admin", "directory:user:disable directory:user-admin")
	with := func(scim string) string {
		return strings.Replace(bobAccount, `"revision"`, `"scim":`+scim+`,"revision"`, 1)
	}
	w.answers["GET /user_bob"] = with(`{"state":"inactive","changed_at":"2026-12-30T10:00:00Z"}`)
	if rec := w.do("GET", "/directory/users/user_bob", ""); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"scim":{"state":"inactive","changedAt":"2026-12-30T10:00:00Z"}`) {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	if got := strings.Join(w.read, " "); got != "/auth/v1/internal/accounts/user_bob?scim=true" {
		t.Fatalf("asked: %s", got)
	}
	// An Authentication Service of before does not say it.
	w.answers["GET /user_bob"] = bobAccount
	if rec := w.do("GET", "/directory/users/user_bob", ""); rec.Code != 200 || strings.Contains(rec.Body.String(), "scim") {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	w.answers["GET /user_bob"] = with(`{"state":"root","changed_at":null}`)
	w.want(t, w.do("GET", "/directory/users/user_bob", ""), 503, "users unavailable")
	// A gesture has no use for it.
	w.answers["GET /user_bob"], w.read = bobAccount, nil
	if rec := w.do("POST", "/directory/users/user_bob/disable", `{"revision":"r1","reason":"left the company"}`); rec.Code != 200 || strings.Contains(strings.Join(w.read, " "), "scim") {
		t.Fatalf("%d %v", rec.Code, w.read)
	}
}
