package interfaces

// ADR-0244 (b): the requests of a provider on its groups, in the forms Entra ID and Okta give them.

import (
	"context"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
)

func (s *scimServer) createGroup(body string) string {
	s.t.Helper()
	id, _ := s.do("POST", "Groups", body, 201)["id"].(string)
	if id == "" {
		s.t.Fatal("no id")
	}
	return id
}

// members is who the group id has, sorted.
func (s *scimServer) members(id string) []string {
	s.t.Helper()
	list, ok := s.do("GET", "Groups/"+id, "", 200)["members"].([]any)
	if !ok {
		s.t.Fatal("no members")
	}
	out := []string{}
	for _, m := range list {
		out = append(out, m.(map[string]any)["value"].(string))
	}
	slices.Sort(out)
	return out
}

func TestSCIMGroupsHTTP_WithoutTheSecretNothingAnswers(t *testing.T) {
	s := newSCIMServer(t)
	a := s.create("a")
	id := s.createGroup(`{"displayName": "G", "members": [{"value": "` + a + `"}]}`)
	requests := [][3]string{{"GET", "Groups/" + id, ""}, {"PUT", "Groups/" + id, `{"displayName": "H"}`}, {"PATCH", "Groups/" + id, patchOp(`{"op": "remove", "path": "members"}`)}, {"DELETE", "Groups/" + id, ""}}
	for _, r := range append(requests, [3]string{"GET", "Groups", ""}, [3]string{"POST", "Groups", `{"displayName": "I"}`}) {
		if res, _ := s.call("Bearer x", r[0], r[1], r[2]); res.StatusCode != 401 {
			t.Errorf("%v: %d", r, res.StatusCode)
		}
	}
	partner := "Bearer " + s.newSecret("partner")
	for _, r := range requests {
		if res, _ := s.call(partner, r[0], r[1], r[2]); res.StatusCode != 404 {
			t.Errorf("partner %v: %d", r, res.StatusCode)
		}
	}
	if _, out := s.call(partner, "GET", "Groups", ""); out["totalResults"] != 0.0 {
		t.Errorf("partner lists %v", out)
	}
	// Its own group takes nobody of another provider.
	if _, out := s.call(partner, "POST", "Groups", `{"displayName": "G", "members": [{"value": "`+a+`"}]}`); len(out["members"].([]any)) != 0 {
		t.Errorf("%v", out)
	}
	if got := s.members(id); !slices.Equal(got, []string{a}) {
		t.Errorf("%v", got)
	}
}

func TestSCIMGroupsHTTP_AGroup(t *testing.T) {
	s := newSCIMServer(t)
	a, b := s.create("a"), s.create("b")
	res, out := s.call("Bearer "+s.secret, "POST", "Groups", `{"schemas": ["x"], "externalId": "8aa1", "DISPLAYNAME": "Admins", "members": [{"value": "`+a+`", "display": "A"}, {"value": "person_nobody"}], "x": 1}`)
	id, _ := out["id"].(string)
	if res.StatusCode != 201 || res.Header.Get("Location") != "/scim/v2/Groups/"+id || out["externalId"] != "8aa1" || out["displayName"] != "Admins" || len(out["members"].([]any)) != 1 || len(out) != 6 {
		t.Fatalf("%d %v", res.StatusCode, out)
	}
	if m := out["meta"].(map[string]any); m["resourceType"] != "Group" || m["location"] != "/scim/v2/Groups/"+id {
		t.Fatalf("%v", m)
	}
	if out := s.do("POST", "Groups", `{"externalId": "8aa1", "displayName": "Other"}`, 409); out["scimType"] != "uniqueness" {
		t.Fatalf("%v", out)
	}
	// Entra ID reads a group without its members; one with none says so.
	for _, q := range []string{"members", "x, Members", "urn:ietf:params:scim:schemas:core:2.0:Group:members"} {
		if out := s.do("GET", "Groups/"+id+"?excludedAttributes="+strings.ReplaceAll(q, " ", "+"), "", 200); out["members"] != nil {
			t.Errorf("%s: %v", q, out)
		}
	}
	// A PUT that forgets the members empties nothing; one that says none does.
	if out := s.do("PUT", "Groups/"+id, `{"displayName": "Admins 2"}`, 200); out["displayName"] != "Admins 2" || out["externalId"] != "8aa1" || len(out["members"].([]any)) != 1 {
		t.Fatalf("%v", out)
	}
	if out := s.do("PUT", "Groups/"+id, `{"displayName": "Admins 2", "members": [{"value": "`+b+`"}]}`, 200); out["members"].([]any)[0].(map[string]any)["value"] != b || len(out["members"].([]any)) != 1 {
		t.Fatalf("%v", out)
	}
	if out := s.do("PUT", "Groups/"+id, `{"displayName": "Admins 2", "members": []}`, 200); len(out["members"].([]any)) != 0 {
		t.Fatalf("%v", out)
	}
	s.createGroup(`{"displayName": "Net"}`)
	for query, want := range map[string]int{"Groups": 2, `Groups?filter=displayName+eq+%22net%22`: 1, `Groups?filter=externalId+eq+%228aa1%22&excludedAttributes=members`: 1, `Groups?count=1&startIndex=2`: 1,
		`Groups?filter=urn:ietf:params:scim:schemas:core:2.0:Group:displayName+eq+%22net%22`: 1} {
		list := s.do("GET", query, "", 200)["Resources"].([]any)
		if len(list) != want || list[0].(map[string]any)["members"] != nil {
			t.Errorf("%s: %v", query, list)
		}
	}
	for _, f := range []string{"userName+eq+%22a%22", "members+eq+%22a%22", "urn:ietf:params:scim:schemas:core:2.0:User:displayName+eq+%22a%22"} {
		if out := s.do("GET", "Groups?filter="+f, "", 400); out["scimType"] != "invalidFilter" {
			t.Errorf("%s: %v", f, out)
		}
	}
	s.do("DELETE", "Groups/"+id, "", 204)
	for _, m := range []string{"GET", "DELETE"} {
		if out := s.do(m, "Groups/"+id, "", 404); out["detail"] != "no such group" {
			t.Errorf("%v", out)
		}
	}
}

func TestSCIMGroupsHTTP_Patch(t *testing.T) {
	s := newSCIMServer(t)
	a, b, c := s.create("a"), s.create("b"), s.create("c")
	id := s.createGroup(`{"displayName": "G"}`)
	all := func(ids ...string) []string { slices.Sort(ids); return append([]string{}, ids...) }
	list := func(ids ...string) string {
		var out []string
		for _, id := range ids {
			out = append(out, `{"$ref": null, "value": "`+id+`"}`)
		}
		return "[" + strings.Join(out, ",") + "]"
	}
	for _, step := range []struct {
		name, ops string
		want      []string
	}{
		{"Entra ID adds", `{"op": "Add", "path": "members", "value": ` + list(a, b) + `}`, all(a, b)},
		{"Entra ID removes", `{"op": "Remove", "path": "members", "value": ` + list(a) + `}`, all(b)},
		{"Okta adds", `{"op": "add", "path": "members", "value": [{"value": "` + c + `", "display": "c@corp"}]}`, all(b, c)},
		{"Okta removes", `{"op": "remove", "path": "members[value eq \"` + b + `\"]"}`, all(c)},
		{"Okta replaces", `{"op": "replace", "path": "members", "value": ` + list(a, b) + `}`, all(a, b)},
		{"no path", `{"op": "add", "value": {"members": ` + list(c) + `}}`, all(a, b, c)},
		{"the whole name", `{"op": "remove", "path": "urn:ietf:params:scim:schemas:core:2.0:Group:members[value eq \"` + a + `\"]"}`, all(b, c)},
		{"one alone", `{"op": "remove", "path": "members", "value": {"value": "` + b + `"}}`, all(c)},
		{"out and in", `{"op": "remove", "path": "members", "value": ` + list(c) + `}, {"op": "add", "path": "members", "value": ` + list(c, a) + `}`, all(a, c)},
		{"in and out", `{"op": "add", "path": "members", "value": ` + list(b) + `}, {"op": "remove", "path": "members", "value": ` + list(b, a) + `}`, all(c)},
		{"replaced, then more", `{"op": "replace", "path": "members", "value": ` + list(a) + `}, {"op": "add", "path": "members", "value": ` + list(b) + `}`, all(a, b)},
		{"more, then replaced", `{"op": "add", "path": "members", "value": ` + list(c) + `}, {"op": "replace", "path": "members", "value": ` + list(a, b) + `}`, all(a, b)},
		{"somebody unknown beside", `{"op": "remove", "path": "members", "value": [{"value": "group_1"}, {"value": "` + a + `"}]}`, all(b)},
		{"every one", `{"op": "remove", "path": "members"}`, all()},
		{"every one, then one", `{"op": "remove", "path": "members", "value": null}, {"op": "add", "path": "members", "value": ` + list(b) + `}`, all(b)},
		{"nobody", `{"op": "remove", "path": "members", "value": []}`, all(b)},
		{"what is not kept", `{"op": "replace", "path": "description", "value": "x"}`, all(b)},
	} {
		s.do("PATCH", "Groups/"+id, patchOp(step.ops), 204)
		if got := s.members(id); !slices.Equal(got, step.want) {
			t.Fatalf("%s: %v, want %v", step.name, got, step.want)
		}
	}
	// Okta names the group in a value without a path.
	s.do("PATCH", "Groups/"+id, patchOp(`{"op": "replace", "value": {"id": "`+id+`", "displayName": "H"}}, {"op": "Add", "path": "externalId", "value": "8aa1"}`), 204)
	if out := s.do("GET", "Groups/"+id, "", 200); out["displayName"] != "H" || out["externalId"] != "8aa1" {
		t.Fatalf("%v", out)
	}
	s.do("PATCH", "Groups/"+id, patchOp(`{"op": "remove", "path": "externalId"}`), 204)
	for name, c := range map[string][2]string{
		"no operation":           {patchOp(``), "invalidSyntax"},
		"an unknown op":          {patchOp(`{"op": "copy", "path": "members"}`), "invalidSyntax"},
		"a remove of everything": {patchOp(`{"op": "remove"}`), "noTarget"},
		"no name":                {patchOp(`{"op": "remove", "path": "displayName"}`), "invalidValue"},
		"a null name":            {patchOp(`{"op": "replace", "path": "displayName", "value": null}`), "invalidValue"},
		"a member of no value":   {patchOp(`{"op": "remove", "path": "members", "value": [{"display": "x"}]}`), "invalidValue"},
		"a member that is null":  {patchOp(`{"op": "add", "path": "members", "value": [null]}`), "invalidValue"},
		"members not a list":     {patchOp(`{"op": "replace", "path": "members", "value": "x"}`), "invalidValue"},
		"a NUL":                  {patchOp(`{"op": "add", "path": "members", "value": [{"value": "a\u0000"}]}`), "invalidValue"},
		"another filter":         {patchOp(`{"op": "remove", "path": "members[display eq \"b\"]"}`), "invalidPath"},
		"two in a filter":        {patchOp(`{"op": "remove", "path": "members[value eq \"b\" or value eq \"c\"]"}`), "invalidPath"},
		"a part of a member":     {patchOp(`{"op": "remove", "path": "members.value"}`), "invalidPath"},
		"an add by a filter":     {patchOp(`{"op": "add", "path": "members[value eq \"` + a + `\"]"}`), "invalidPath"},
		"members twice":          {patchOp(`{"op": "replace", "value": {"members": [], "Members": [{"value": "` + a + `"}]}}`), "invalidSyntax"},
		"a good one, then a bad": {patchOp(`{"op": "remove", "path": "members"}, {"op": "add", "path": "members", "value": 1}`), "invalidValue"},
	} {
		if out := s.do("PATCH", "Groups/"+id, c[0], 400); out["scimType"] != c[1] {
			t.Errorf("%s: %v, want %s", name, out, c[1])
		}
	}
	if got := s.members(id); !slices.Equal(got, all(b)) {
		t.Fatalf("a refused request changed something: %v", got)
	}
	s.do("PATCH", "Groups/group_none", patchOp(`{"op": "remove", "path": "members"}`), 404)
}

func TestSCIMGroupsHTTP_ACutOfTooManyIsToBeTriedAgain_OnceConfirmed(t *testing.T) {
	s := newSCIMServer(t)
	var persons []string
	for i := range 11 {
		id := fmt.Sprintf("e%d", i)
		if err := s.store.Create(context.Background(), &domain.User{ID: id, Username: id, Roles: []string{"dba"}, IdentitySource: domain.SourceSAML, IdentityProvider: "corp", ExternalSubject: id}); err != nil {
			t.Fatal(err)
		}
		persons = append(persons, s.create(id))
	}
	for i, id := range persons[:10] {
		res, out := s.call("Bearer "+s.secret, "DELETE", "Users/"+id, "")
		if res.StatusCode != 204 {
			t.Fatalf("%d: %d %v", i, res.StatusCode, out)
		}
	}
	off := patchOp(`{"op": "replace", "path": "active", "value": false}`)
	res, out := s.call("Bearer "+s.secret, "PATCH", "Users/"+persons[10], off)
	if res.StatusCode != 503 || res.Header.Get("Retry-After") != "600" || !strings.Contains(out["detail"].(string), "administrator") {
		t.Fatalf("%d %v %v", res.StatusCode, res.Header, out)
	}
	for body, want := range map[string]int{`{"provider": "corp"}`: 400, `{"provider": "corp", "hours": 25}`: 400, `{"provider": "nobody", "hours": 1}`: 404} {
		if res, got := post(t, s.ts, "/auth/v1/scim-departures/confirm", body); res.StatusCode != want {
			t.Errorf("%s: %d %s", body, res.StatusCode, got)
		}
	}
	s.do("PATCH", "Users/"+persons[10], off, 503)
	if res, got := post(t, s.ts, "/auth/v1/scim-departures/confirm", `{"provider": "corp", "hours": 1}`); res.StatusCode != http.StatusOK || !strings.Contains(got, `"until"`) {
		t.Fatalf("%d %s", res.StatusCode, got)
	}
	s.do("PATCH", "Users/"+persons[10], off, 200)
}
