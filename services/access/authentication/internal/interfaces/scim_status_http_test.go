package interfaces

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
)

func (s *switchedSCIM) NoteSCIMTokenUsed(ctx context.Context, id string, every time.Duration) error {
	s.noted++
	if s.down {
		return errors.New("pq: connection refused at 10.1.2.3")
	}
	return s.SCIMRepository.NoteSCIMTokenUsed(ctx, id, every)
}

func (s *switchedSCIM) SCIMStatuses(ctx context.Context, providers []string) (map[string]domain.SCIMStatus, error) {
	all, err := s.SCIMRepository.SCIMStatuses(ctx, providers)
	for id, st := range all {
		if s.silent != "" {
			since := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
			st.SilentReason, st.SilentSince = s.silent, &since
			all[id] = st
		}
	}
	return all, err
}

func (s *switchedSCIM) SCIMAnnounced(ctx context.Context, provider, id string) (domain.SCIMAnnounced, error) {
	if s.down {
		return domain.SCIMAnnounced{}, errors.New("pq: connection refused at 10.1.2.3")
	}
	return s.SCIMRepository.SCIMAnnounced(ctx, provider, id)
}

func (s *scimServer) internal(path string, want int) string {
	s.t.Helper()
	res, err := http.Get(s.ts.URL + "/auth/v1/internal/" + path)
	if err != nil {
		s.t.Fatal(err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode != want || strings.Contains(string(body), "10.1.2.3") || want == 200 && res.Header.Get("Cache-Control") != "no-store" {
		s.t.Fatalf("%s: %d %s", path, res.StatusCode, body)
	}
	return string(body)
}

// ADR-0244 (c): a provider is seen to call by a request with its secret, and by nothing else.
func TestSCIMStatusHTTP_SaysWhoStillCalls(t *testing.T) {
	s := newSCIMServer(t)
	status := func() map[string]scimProviderResponse {
		t.Helper()
		var out scimStatusResponse
		if err := json.Unmarshal([]byte(s.internal("scim-status", 200)), &out); err != nil || len(out.Providers) != 2 {
			t.Fatalf("%+v %v", out, err)
		}
		return map[string]scimProviderResponse{out.Providers[0].ID: out.Providers[0], out.Providers[1].ID: out.Providers[1]}
	}
	s.call("Bearer obscim_wrong", "GET", "Users", "")
	if got := status()["corp"]; got.LastRequestAt != nil || got.SecretExpiresAt == nil || got.Source != "saml" {
		t.Fatalf("%+v", got)
	}
	s.create("a")
	if all := status(); all["corp"].LastRequestAt == nil || all["corp"].ActivePersons != 1 || all["partner"].LastRequestAt != nil || all["partner"].ActivePersons != 0 {
		t.Fatalf("%+v", all)
	}
	// ADR-0252: a silence is said to who asks for it; a Gateway of before does not know the field.
	s.persons.silent = domain.SCIMNoRequest
	if body := s.internal("scim-status", 200); strings.Contains(body, "silent") {
		t.Errorf("said unasked: %s", body)
	}
	if body := s.internal("scim-status?silence=true", 200); strings.Count(body, `"silent_reason":"no_request","silent_since":"2027-01-01T00:00:00Z"`) != 2 {
		t.Errorf("not said: %s", body)
	}
	// Written once a minute at most.
	noted := s.persons.noted
	s.do("GET", "Users", "", 200)
	if s.persons.noted != noted {
		t.Error("written at each request")
	}
}

func TestSCIMStatusHTTP_ADepartureDoesNotFailForIt(t *testing.T) {
	s := newSCIMServer(t)
	s.persons.down = true
	s.create("a")
	if s.persons.noted == 0 {
		t.Fatal("the test proves nothing")
	}
}

func TestSCIMStatusHTTP_OfAnAccount_WhenAskedFor(t *testing.T) {
	s := newSCIMServer(t)
	for _, u := range []domain.User{
		{ID: "u_corp", Username: "corp", IdentitySource: "saml", IdentityProvider: "corp", ExternalSubject: "a"},
		{ID: "u_local", Username: "local", IdentitySource: "local", ExternalSubject: "a"},
		{ID: "u_other", Username: "other", IdentitySource: "saml", IdentityProvider: "elsewhere", ExternalSubject: "a"},
		{ID: "u_oidc", Username: "oidc", IdentitySource: "oidc", IdentityProvider: "corp", ExternalSubject: "a"},
	} {
		if err := s.store.Create(context.Background(), &u); err != nil {
			t.Fatal(err)
		}
	}
	if got := s.internal("accounts/u_corp?scim=true", 200); !strings.Contains(got, `"scim":{"state":"not_announced","changed_at":null}`) {
		t.Fatal(got)
	}
	s.create("a")
	if got := s.internal("accounts/u_corp?scim=true", 200); !strings.Contains(got, `"scim":{"state":"active","changed_at":"2`) {
		t.Fatal(got)
	}
	// Not asked for, or of a provider without SCIM: a Gateway of before does not know the field.
	for _, path := range []string{"accounts/u_corp", "accounts/u_local?scim=true", "accounts/u_other?scim=true", "accounts/u_oidc?scim=true"} {
		if got := s.internal(path, 200); strings.Contains(got, "scim") {
			t.Errorf("%s: %s", path, got)
		}
	}
	s.persons.down = true
	s.internal("accounts/u_corp?scim=true", 503)
	s.internal("accounts/nobody?scim=true", 404)
}
