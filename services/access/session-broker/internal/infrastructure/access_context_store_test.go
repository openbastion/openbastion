package infrastructure_test

// What both stores keep of a request (ADR-0236 §7, §9), and what the Authorization Service is asked.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/accesscontext"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/application"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/infrastructure"
)

func accessContextContract(t *testing.T, store domain.SessionRepository) *domain.Session {
	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Microsecond)
	s := &domain.Session{ID: uniqueID("conditional"), Status: domain.StatusActive, Protocol: "ssh", RequesterID: "u_alice", PrivilegedAccountID: "acc",
		Justification: "patch", CreatedAt: now, ExpiresAt: now.Add(time.Hour), Access: domain.AccessContext{Taken: true, SourceAddress: "10.0.0.7", SecondFactor: true}}
	if err := store.Save(ctx, s); err != nil {
		t.Fatal(err)
	}
	read := func() *domain.Session {
		t.Helper()
		got, err := store.Get(ctx, s.ID)
		if err != nil || got.RequireAttested() != nil {
			t.Fatalf("%+v, %v", got, err)
		}
		return got
	}
	if got := read(); got.Access != s.Access {
		t.Fatalf("kept %+v", got.Access)
	}
	// A connect: another address, and an end that can only come closer.
	next := *read()
	next.Access, next.ExpiresAt = domain.AccessContext{Taken: true, SourceAddress: "2001:db8::1"}, now.Add(30*time.Minute)
	if ok, err := store.SaveIfStatus(ctx, &next, domain.StatusActive); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if got := read(); got.Access != next.Access || !got.ExpiresAt.Equal(now.Add(30*time.Minute)) {
		t.Fatalf("after a connect: %+v", got)
	}
	next.Access.SecondFactor, next.ExpiresAt = true, now.Add(8*time.Hour)
	if ok, err := store.SaveIfStatus(ctx, &next, domain.StatusActive); !ok || err != nil {
		t.Fatal(ok, err)
	}
	if got := read(); !got.ExpiresAt.Equal(now.Add(30*time.Minute)) || got.Access != next.Access {
		t.Fatalf("an open session was made longer, or its facts were lost: %+v", got)
	}
	next.Access.SecondFactor = false // what the integrity of the row is then tried on
	if ok, err := store.SaveIfStatus(ctx, &next, domain.StatusActive); !ok || err != nil {
		t.Fatal(ok, err)
	}
	return read()
}

func TestInMemoryStore_AccessContext(t *testing.T) {
	accessContextContract(t, infrastructure.NewInMemoryStore())
}

func TestPostgresStore_AccessContext(t *testing.T) {
	db := testDB(t)
	store := infrastructure.NewPostgresStore(db, testMetadataKey)
	for _, set := range []string{`source_address = '10.0.0.7'`, `second_factor = true`, `access_context_taken = false`,
		`access_context_taken = false, source_address = ''`} {
		s := accessContextContract(t, store)
		if _, err := db.ExecContext(context.Background(), `UPDATE sessions SET `+set+` WHERE id = $1`, s.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := store.Get(context.Background(), s.ID); !errors.Is(err, domain.ErrMetadataIntegrity) {
			t.Errorf("%s: %v, want ErrMetadataIntegrity", set, err)
		}
	}
}

func TestAuthorizationClient_AsksUnderWhatIsKnown(t *testing.T) {
	var asked map[string]any
	answer := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = nil
		_ = json.NewDecoder(r.Body).Decode(&asked)
		_, _ = w.Write([]byte(answer))
	}))
	defer srv.Close()
	client := &infrastructure.AuthorizationHTTPClient{BaseURL: srv.URL}
	known := accesscontext.Facts{SourceAddress: netip.MustParseAddr("10.0.0.7"), SecondFactor: true}
	ask := func() (application.AccessDecision, error) {
		return client.CheckAccessUnder(context.Background(), known, []string{"sre"}, "vault:account:acc", "session:create")
	}

	answer = `{"allowed":true,"decision_reason":"ok","conditional":true,"allowed_until":"2026-12-24T18:00:00Z"}`
	got, err := ask()
	want := application.AccessDecision{Allowed: true, Reason: "ok", Conditional: true, Until: time.Date(2026, 12, 24, 18, 0, 0, 0, time.UTC)}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("%+v, %v", got, err)
	}
	if c, _ := asked["context"].(map[string]any); c["source_address"] != "10.0.0.7" || c["second_factor"] != true {
		t.Fatalf("asked %v", asked)
	}
	answer = `{"allowed":false,"unmet":["time","network"]}`
	if got, err := ask(); err != nil || got.Allowed || strings.Join(got.Unmet, " ") != "time network" {
		t.Fatalf("%+v, %v", got, err)
	}
	// An end that cannot be read is not the absence of an end.
	answer = `{"allowed":true,"allowed_until":"this evening"}`
	if got, err := ask(); err == nil || got.Allowed {
		t.Fatalf("%+v, %v", got, err)
	}
	answer = `{"allowed":true}`
	if _, _, err := client.CheckAccess(context.Background(), []string{"sre"}, "r", "a"); err != nil || asked["context"] != nil {
		t.Fatalf("a question without a context asked %v (%v)", asked, err)
	}
}
