package infrastructure

// The Vault's client of the Authorization Service's exact questions (ADR-0161).

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAllowedExact_AsksExactQuestions_AndRefusesAShortOrFailedAnswer(t *testing.T) {
	var asked capabilitiesRequestBody
	answer, status := `{"allowed":[true,false]}`, http.StatusOK
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/authz/v1/capabilities" {
			t.Errorf("%s %s", r.Method, r.URL.Path)
		}
		_ = json.NewDecoder(r.Body).Decode(&asked)
		w.WriteHeader(status)
		_, _ = w.Write([]byte(answer))
	}))
	defer srv.Close()
	c := &AuthorizationHTTPClient{BaseURL: srv.URL}
	got, err := c.AllowedExact(context.Background(), []string{"dba"}, "session:create", []string{"vault:account:a", "vault:account:b"})
	if err != nil || len(got) != 2 || !got[0] || got[1] {
		t.Fatalf("%v %v", got, err)
	}
	if len(asked.Queries) != 2 || asked.Queries[0].Prefix || asked.Queries[1].Resource != "vault:account:b" || asked.Queries[0].Action != "session:create" || asked.ActorRoles[0] != "dba" {
		t.Fatalf("asked %+v", asked)
	}
	for _, tc := range []struct {
		answer string
		status int
	}{{`{"allowed":[true]}`, http.StatusOK}, {`{"allowed":[true,true,true]}`, http.StatusOK}, {`{"allowed":[true,true]}`, http.StatusServiceUnavailable}, {`not json`, http.StatusOK}} {
		answer, status = tc.answer, tc.status
		if got, err := c.AllowedExact(context.Background(), []string{"dba"}, "session:create", []string{"vault:account:a", "vault:account:b"}); err == nil {
			t.Errorf("%d %s: %v accepted", tc.status, tc.answer, got)
		}
	}
}
