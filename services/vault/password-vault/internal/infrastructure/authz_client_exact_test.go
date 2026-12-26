package infrastructure

// The Vault's client of the Authorization Service's exact questions (ADR-0161).

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"

	"github.com/openbastion/openbastion/pkg/accesscontext"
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
	got, unmet, err := c.AllowedExact(context.Background(), nil, []string{"dba"}, "session:create", []string{"vault:account:a", "vault:account:b"})
	if err != nil || len(got) != 2 || unmet != nil || asked.Context != nil || !got[0] || got[1] {
		t.Fatalf("%v %v", got, err)
	}
	if len(asked.Queries) != 2 || asked.Queries[0].Prefix || asked.Queries[1].Resource != "vault:account:b" || asked.Queries[0].Action != "session:create" || asked.ActorRoles[0] != "dba" {
		t.Fatalf("asked %+v", asked)
	}
	for _, tc := range []struct {
		answer string
		status int
	}{{`{"allowed":[true]}`, http.StatusOK}, {`{"allowed":[true,true,true]}`, http.StatusOK}, {`{"allowed":[true,true]}`, http.StatusServiceUnavailable}, {`not json`, http.StatusOK}, {`{"allowed":[true,false],"unmet":[["time"]]}`, http.StatusOK}} {
		answer, status = tc.answer, tc.status
		if got, _, err := c.AllowedExact(context.Background(), nil, []string{"dba"}, "session:create", []string{"vault:account:a", "vault:account:b"}); err == nil {
			t.Errorf("%d %s: %v accepted", tc.status, tc.answer, got)
		}
	}
}

// ADR-0236: what is known of the request goes with the questions, and what is lacking comes back.
func TestAllowedExact_UnderWhatIsKnown(t *testing.T) {
	var asked capabilitiesRequestBody
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&asked)
		_, _ = w.Write([]byte(`{"allowed":[true,false],"unmet":[null,["network"]]}`))
	}))
	defer srv.Close()
	known := accesscontext.Facts{SourceAddress: netip.MustParseAddr("10.0.0.7"), SecondFactor: true}
	got, unmet, err := (&AuthorizationHTTPClient{BaseURL: srv.URL}).AllowedExact(context.Background(), &known, []string{"dba"}, "session:create", []string{"a", "b"})
	if err != nil || !got[0] || got[1] || len(unmet) != 2 || len(unmet[0]) != 0 || len(unmet[1]) != 1 || unmet[1][0] != "network" {
		t.Fatalf("%v %v %v", got, unmet, err)
	}
	if asked.Context == nil || asked.Context.SourceAddress != "10.0.0.7" || !asked.Context.SecondFactor {
		t.Fatalf("asked %+v", asked.Context)
	}
}
