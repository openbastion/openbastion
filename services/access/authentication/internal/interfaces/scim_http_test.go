package interfaces

// ADR-0244: what a provider's SCIM requests get, whole: refused before anything is read without its
// secret, and nothing of them read in two ways.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/authentication/internal/application"
	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
	"github.com/openbastion/openbastion/services/access/authentication/internal/infrastructure"
)

type switchedSCIM struct {
	silent string // the reason given of every provider
	domain.SCIMRepository
	down  bool
	noted int // calls of NoteSCIMTokenUsed
}

func (s *switchedSCIM) SCIMPersons(ctx context.Context, provider string, f domain.SCIMFilter, offset, limit int) ([]domain.SCIMPerson, int, error) {
	if s.down {
		return nil, 0, errors.New("pq: connection refused at 10.1.2.3")
	}
	return s.SCIMRepository.SCIMPersons(ctx, provider, f, offset, limit)
}

// noSAML is a declared provider nobody signs in with here.
type noSAML struct{ application.SAMLProvider }

func (noSAML) Applications() []string { return nil }

type scimServer struct {
	t       *testing.T
	ts      *httptest.Server
	store   *infrastructure.InMemoryStore
	persons *switchedSCIM
	secret  string // of "corp"
}

func newSCIMServer(t *testing.T) *scimServer {
	t.Helper()
	store := infrastructure.NewInMemoryStore()
	persons := &switchedSCIM{SCIMRepository: store}
	key, _ := infrastructure.GenerateSigningKey()
	on := &application.SCIMOptions{}
	svc := application.NewAuthenticationService(store, infrastructure.Argon2Hasher{}, infrastructure.NewTokenIssuer(key), time.Hour).
		WithAudit(&switchedAudit{}, nil).WithUserAdministration(store).
		WithSAML([]application.SAMLEntry{{ID: "corp", Provider: noSAML{}, SCIM: on}, {ID: "partner", Provider: noSAML{}, SCIM: on}}, store, store).WithSCIM(persons)
	s := &scimServer{t: t, store: store, persons: persons, ts: httptest.NewServer(NewHTTPServer(svc).Routes())}
	t.Cleanup(s.ts.Close)
	s.secret = s.newSecret("corp")
	return s
}

func (s *scimServer) newSecret(provider string) string {
	s.t.Helper()
	res, body := post(s.t, s.ts, "/auth/v1/scim-tokens", `{"provider": "`+provider+`", "days": 30}`)
	var out struct{ Secret string }
	if json.Unmarshal([]byte(body), &out) != nil || res.StatusCode != http.StatusOK || out.Secret == "" || res.Header.Get("Cache-Control") != "no-store" {
		s.t.Fatalf("%d %s", res.StatusCode, body)
	}
	return out.Secret
}

func (s *scimServer) call(authorization, method, path, body string) (*http.Response, map[string]any) {
	s.t.Helper()
	req, err := http.NewRequest(method, s.ts.URL+"/auth/v1/scim/v2/"+path, strings.NewReader(body))
	if err != nil {
		s.t.Fatal(err)
	}
	req.Header.Set("Authorization", authorization)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		s.t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	var out map[string]any
	if len(raw) > 0 && json.Unmarshal(raw, &out) != nil {
		s.t.Fatalf("%s %s: %d %q", method, path, res.StatusCode, raw)
	}
	return res, out
}

// do is a request with the secret, whose status must be want.
func (s *scimServer) do(method, path, body string, want int) map[string]any {
	s.t.Helper()
	res, out := s.call("Bearer "+s.secret, method, path, body)
	if res.StatusCode != want {
		s.t.Fatalf("%s %s %s: %d %v, want %d", method, path, body, res.StatusCode, out, want)
	}
	if want != http.StatusNoContent && (res.Header.Get("Content-Type") != "application/scim+json" || res.Header.Get("Cache-Control") != "no-store") {
		s.t.Fatalf("%s %s: headers %v", method, path, res.Header)
	}
	return out
}

func (s *scimServer) create(external string) string {
	s.t.Helper()
	id, _ := s.do("POST", "Users", `{"externalId": "`+external+`", "userName": "`+external+`@corp"}`, 201)["id"].(string)
	if id == "" {
		s.t.Fatal("no id")
	}
	return id
}

func patchOp(ops string) string {
	return `{"schemas": ["urn:ietf:params:scim:api:messages:2.0:PatchOp"], "Operations": [` + ops + `]}`
}

func filterOf(f string) string { return "Users?" + url.Values{"filter": {f}}.Encode() }

func TestSCIMHTTP_WithoutTheSecretNothingAnswers(t *testing.T) {
	s := newSCIMServer(t)
	id := s.create("a")
	for _, authorization := range []string{"", "Bearer ", "Bearer x", "Basic " + s.secret, s.secret} {
		for _, r := range [][2]string{{"GET", "Users"}, {"POST", "Users"}, {"GET", "Users/" + id}, {"PUT", "Users/" + id}, {"PATCH", "Users/" + id}, {"DELETE", "Users/" + id},
			{"GET", "ServiceProviderConfig"}, {"GET", "ResourceTypes"}, {"GET", "Schemas"}} {
			res, out := s.call(authorization, r[0], r[1], `{`)
			if res.StatusCode != 401 || res.Header.Get("WWW-Authenticate") != "Bearer" || out["status"] != "401" {
				t.Errorf("%q %v: %d %v", authorization, r, res.StatusCode, out)
			}
		}
	}
	if res, _ := s.call("bearer "+s.secret, "GET", "Users/"+id, ""); res.StatusCode != 200 { // the scheme has no case
		t.Errorf("%d", res.StatusCode)
	}
	// It opens nothing else, and the other provider's sees nothing of this one.
	if res, body := post(t, s.ts, "/auth/v1/verify", `{"token": "`+s.secret+`"}`); res.StatusCode != 401 {
		t.Errorf("verify: %d %s", res.StatusCode, body)
	}
	partner := "Bearer " + s.newSecret("partner")
	for _, r := range [][3]string{{"GET", "Users/" + id, ""}, {"PATCH", "Users/" + id, patchOp(`{"op": "replace", "path": "active", "value": false}`)}, {"DELETE", "Users/" + id, ""}} {
		if res, _ := s.call(partner, r[0], r[1], r[2]); res.StatusCode != 404 {
			t.Errorf("partner %v: %d", r, res.StatusCode)
		}
	}
	if _, out := s.call(partner, "GET", "Users", ""); out["totalResults"] != 0.0 {
		t.Errorf("partner lists %v", out)
	}
	if out := s.do("GET", "Users/"+id, "", 200); out["active"] != true {
		t.Errorf("%v", out)
	}
}

func TestSCIMHTTP_APersonIsFourAttributes(t *testing.T) {
	s := newSCIMServer(t)
	res, out := s.call("Bearer "+s.secret, "POST", "Users", `{"schemas": ["x"], "externalId": "e1", "USERNAME": "alice@corp", "displayName": "Alice",
		"password": "kept-nowhere", "emails": [{"value": "a@corp"}], "roles": ["platform-admin"], "groups": [{"value": "admins"}]}`)
	id, _ := out["id"].(string)
	if res.StatusCode != 201 || res.Header.Get("Location") != "/scim/v2/Users/"+id || out["active"] != true || out["userName"] != "alice@corp" {
		t.Fatalf("%d %v", res.StatusCode, out)
	}
	if len(out) != 7 { // schemas, id, externalId, userName, displayName, active, meta
		t.Fatalf("more than what is kept: %v", out)
	}
	if m := out["meta"].(map[string]any); m["resourceType"] != "User" || m["location"] != "/scim/v2/Users/"+id || m["created"] == nil || m["lastModified"] == nil {
		t.Fatalf("%v", m)
	}
	if out := s.do("POST", "Users", `{"externalId": "e1", "userName": "other"}`, 409); out["scimType"] != "uniqueness" {
		t.Fatalf("%v", out)
	}
	// A PUT that forgets active makes nobody active.
	if out := s.do("PUT", "Users/"+id, `{"externalId": "e1", "userName": "alice@corp", "active": false}`, 200); out["active"] != false {
		t.Fatalf("%v", out)
	}
	if out := s.do("PUT", "Users/"+id, `{"externalId": "e1", "userName": "alice2@corp"}`, 200); out["active"] != false || out["userName"] != "alice2@corp" {
		t.Fatalf("%v", out)
	}
	s.do("DELETE", "Users/"+id, "", 204)
	for _, m := range []string{"GET", "DELETE"} {
		s.do(m, "Users/"+id, "", 404)
	}
}

func TestSCIMHTTP_Patch(t *testing.T) {
	s := newSCIMServer(t)
	id := s.create("p")
	for _, c := range []struct {
		name, ops string
		want      map[string]any
	}{
		{"a path", `{"op": "replace", "path": "active", "value": false}`, map[string]any{"active": false}},
		{"no path", `{"op": "replace", "value": {"active": true}}`, map[string]any{"active": true}},
		{"Entra's words", `{"op": "Replace", "path": "active", "value": "False"}`, map[string]any{"active": false}},
		{"add", `{"op": "Add", "path": "displayName", "value": "P"}`, map[string]any{"displayName": "P", "active": false}},
		{"the last word", `{"op": "replace", "path": "active", "value": false}, {"op": "replace", "path": "active", "value": true}`, map[string]any{"active": true}},
		{"the whole name of an attribute", `{"op": "replace", "path": "urn:ietf:params:scim:schemas:core:2.0:User:active", "value": false}`, map[string]any{"active": false}},
		{"a name of no case, unknown ones beside", `{"op": "replace", "value": {"ACTIVE": true, "name.familyName": "X", "emails[type eq \"work\"].value": "x"}}`, map[string]any{"active": true}},
		{"what is not kept", `{"op": "remove", "path": "emails[type eq \"work\"]"}, {"op": "replace", "path": "name.givenName", "value": "Y"}`, map[string]any{"active": true}},
		{"remove", `{"op": "remove", "path": "displayName"}`, map[string]any{"displayName": nil}},
		{"another identifier", `{"op": "replace", "path": "externalId", "value": "p2"}`, map[string]any{"externalId": "p2"}},
	} {
		out := s.do("PATCH", "Users/"+id, patchOp(c.ops), 200)
		for k, v := range c.want {
			if out[k] != v {
				t.Errorf("%s: %s is %v, want %v", c.name, k, out[k], v)
			}
		}
	}
	before := s.do("GET", "Users/"+id, "", 200)
	for name, c := range map[string][2]string{
		"no operation":            {patchOp(``), "invalidSyntax"},
		"too many":                {patchOp(strings.TrimSuffix(strings.Repeat(`{"op": "replace", "path": "x", "value": 1},`, 101), ",")), "invalidSyntax"},
		"not JSON":                {`{`, "invalidSyntax"},
		"an unknown op":           {patchOp(`{"op": "move", "path": "active", "value": false}`), "invalidSyntax"},
		"active of no meaning":    {patchOp(`{"op": "replace", "path": "active", "value": "no"}`), "invalidValue"},
		"active null":             {patchOp(`{"op": "replace", "path": "active", "value": null}`), "invalidValue"},
		"active without value":    {patchOp(`{"op": "replace", "path": "active"}`), "invalidValue"},
		"active removed":          {patchOp(`{"op": "remove", "path": "active"}`), "invalidValue"},
		"externalId removed":      {patchOp(`{"op": "remove", "path": "externalId"}`), "invalidValue"},
		"a remove of everything":  {patchOp(`{"op": "remove"}`), "noTarget"},
		"a part of active":        {patchOp(`{"op": "replace", "path": "active.value", "value": false}`), "invalidPath"},
		"a filter on active":      {patchOp(`{"op": "replace", "path": "active[value eq true]", "value": false}`), "invalidPath"},
		"active twice":            {patchOp(`{"op": "replace", "value": {"active": false, "Active": true}}`), "invalidSyntax"},
		"a value that is none":    {patchOp(`{"op": "replace", "value": 3}`), "invalidSyntax"},
		"a userName not a string": {patchOp(`{"op": "replace", "path": "userName", "value": 3}`), "invalidValue"},
		"an empty externalId":     {patchOp(`{"op": "replace", "path": "externalId", "value": ""}`), "invalidValue"},
		// Nothing of a request whose end is refused.
		"a good one, then a bad": {patchOp(`{"op": "replace", "path": "active", "value": false}, {"op": "replace", "path": "userName", "value": null}`), "invalidValue"},
	} {
		if out := s.do("PATCH", "Users/"+id, c[0], 400); out["scimType"] != c[1] || out["status"] != "400" {
			t.Errorf("%s: %v, want %s", name, out, c[1])
		}
	}
	if after := s.do("GET", "Users/"+id, "", 200); after["active"] != before["active"] || after["externalId"] != before["externalId"] {
		t.Fatalf("a refused request changed something: %v, was %v", after, before)
	}
	s.do("PATCH", "Users/"+id, `{"x": "`+strings.Repeat("x", 64<<10)+`"}`, 413)
	s.do("PATCH", "Users/person_none", patchOp(`{"op": "replace", "path": "active", "value": false}`), 404)
}

func TestSCIMHTTP_List(t *testing.T) {
	s := newSCIMServer(t)
	for _, n := range []string{"a", "b", `c`} {
		s.create(n)
	}
	for query, want := range map[string][3]float64{ // totalResults, itemsPerPage, startIndex
		"Users":                             {3, 3, 1},
		"Users?count=2":                     {3, 2, 1},
		"Users?startIndex=3&count=2":        {3, 1, 3},
		"Users?count=0":                     {3, 0, 1},
		"Users?count=-1&startIndex=-4":      {3, 0, 1},
		"Users?count=100000":                {3, 3, 1},
		filterOf(`userName eq "A@corp"`):    {1, 1, 1},
		filterOf(`externalid EQ "b"`):       {1, 1, 1},
		filterOf(`userName eq "nobody"`):    {0, 0, 1},
		filterOf(`externalId eq "\u0061"`):  {1, 1, 1},
		filterOf(`displayName eq "nobody"`): {0, 0, 1},
		filterOf(`urn:ietf:params:scim:schemas:core:2.0:User:userName eq "a@corp"`): {1, 1, 1},
	} {
		out := s.do("GET", query, "", 200)
		list, ok := out["Resources"].([]any)
		if got := [3]float64{out["totalResults"].(float64), out["itemsPerPage"].(float64), out["startIndex"].(float64)}; got != want || !ok || float64(len(list)) != want[1] {
			t.Errorf("%s: %v with %d resources, want %v", query, got, len(list), want)
		}
	}
	for _, f := range []string{`userName`, `userName eq`, `userName eq a`, `userName eq ""`, `userName co "a"`, `userName eq "a" or active eq true`, `userName eq "a" "b"`,
		`active eq "true"`, `password eq "x"`, `(userName eq "a")`, `userName eq "a\"`, `userName eq "\q"`, `userName eq "\u0000"`} {
		if out := s.do("GET", filterOf(f), "", 400); out["scimType"] != "invalidFilter" {
			t.Errorf("%s: %v", f, out)
		}
	}
	s.do("GET", "Users?count=x", "", 400)
	s.persons.down = true
	if out := s.do("GET", "Users", "", 503); strings.Contains(out["detail"].(string), "10.1.2.3") {
		t.Errorf("%v", out)
	}
}

func TestSCIMHTTP_SaysWhatItIs(t *testing.T) {
	s := newSCIMServer(t)
	out := s.do("GET", "ServiceProviderConfig", "", 200)
	for name, want := range map[string]bool{"patch": true, "filter": true, "bulk": false, "sort": false, "etag": false, "changePassword": false} {
		if out[name].(map[string]any)["supported"] != want {
			t.Errorf("%s: %v", name, out[name])
		}
	}
	for _, name := range []string{"ResourceTypes", "Schemas"} {
		list := s.do("GET", name, "", 200)["Resources"].([]any)
		if len(list) != 2 || list[0].(map[string]any)["name"] != "User" || list[1].(map[string]any)["name"] != "Group" {
			t.Errorf("%s: %v", name, list)
		}
	}
}

func TestSCIMHTTP_TheSecrets(t *testing.T) {
	s := newSCIMServer(t)
	step := func(path, body string, want int) string {
		t.Helper()
		res, got := post(t, s.ts, "/auth/v1/scim-tokens"+path, body)
		if res.StatusCode != want {
			t.Fatalf("%s %s: %d %s, want %d", path, body, res.StatusCode, got, want)
		}
		return got
	}
	step("", `{"provider": "nobody", "days": 1}`, 404)
	step("", `{"provider": "corp", "days": 366}`, 400)
	step("", `{"provider": "corp"}`, 400)
	second := s.newSecret("corp")
	step("", `{"provider": "corp", "days": 1}`, 409)
	res, err := http.Get(s.ts.URL + "/auth/v1/scim-tokens")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	var list struct{ Tokens []struct{ ID string } }
	if json.Unmarshal(raw, &list) != nil || len(list.Tokens) != 2 || strings.Contains(string(raw), "secret") || strings.Contains(string(raw), s.secret) || strings.Contains(string(raw), "ash") {
		t.Fatalf("%s", raw)
	}
	for _, tok := range list.Tokens {
		step("/revoke", `{"id": "`+tok.ID+`"}`, 204)
		step("/revoke", `{"id": "`+tok.ID+`"}`, 404)
	}
	for _, secret := range []string{s.secret, second} {
		if r, _ := s.call("Bearer "+secret, "GET", "Users", ""); r.StatusCode != 401 {
			t.Fatalf("revoked: %d", r.StatusCode)
		}
	}
}

func TestSCIMHTTP_WithNoProviderThatDeclaresIt(t *testing.T) {
	store := infrastructure.NewInMemoryStore()
	key, _ := infrastructure.GenerateSigningKey()
	svc := application.NewAuthenticationService(store, infrastructure.Argon2Hasher{}, infrastructure.NewTokenIssuer(key), time.Hour)
	s := &scimServer{t: t, ts: httptest.NewServer(NewHTTPServer(svc).Routes())}
	t.Cleanup(s.ts.Close)
	s.do("GET", "Users", "", 404)
	if res, _ := post(t, s.ts, "/auth/v1/scim-tokens", `{"provider": "corp", "days": 1}`); res.StatusCode != 404 {
		t.Fatalf("%d", res.StatusCode)
	}
	if got := s.internal("scim-status", 200); strings.TrimSpace(got) != `{"providers":[]}` {
		t.Fatal(got)
	}
}
