package interfaces_test

// GET /sessions/mine (ADR-0161 § 2).

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/application"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/infrastructure"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/interfaces"
)

// spoiledStore fails every search with err.
type spoiledStore struct {
	*infrastructure.InMemoryStore
	err error
}

func (s spoiledStore) SearchSessions(context.Context, domain.SessionSearch, int) ([]*domain.Session, error) {
	return nil, s.err
}

func mineServer(t *testing.T, store domain.SessionRepository, mem *infrastructure.InMemoryStore) http.Handler {
	t.Helper()
	now := time.Now().UTC()
	for _, s := range []domain.Session{
		{ID: "s_alice", RequesterID: "u_alice", PrivilegedAccountID: "acct", Protocol: "ssh", Status: domain.StatusActive, CreatedAt: now.Add(-time.Minute), ExpiresAt: now.Add(time.Hour)},
		{ID: "s_bob", RequesterID: "u_bob", PrivilegedAccountID: "acct", Protocol: "ssh", Status: domain.StatusTerminated, CreatedAt: now.Add(-2 * time.Minute), ExpiresAt: now.Add(time.Hour)},
	} {
		s := s
		if err := mem.Save(context.Background(), &s); err != nil {
			t.Fatal(err)
		}
	}
	svc := application.NewSessionBrokerService(store, allowAuthz{}, okVault{}, quietAudit{}, oneAccount{}, failingProxy{}, everyoneActive{})
	return interfaces.NewHTTPServer(svc).Routes()
}

func getMine(h http.Handler, query string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/sessions/mine"+query, nil))
	return rec
}

func TestMineRoute_TheCallersSessions(t *testing.T) {
	mem := infrastructure.NewInMemoryStore()
	h := mineServer(t, mem, mem)
	rec := getMine(h, "?callerId=u_alice&limit=10&status=active")
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("%d %v %s", rec.Code, rec.Header(), rec.Body)
	}
	var page struct {
		Sessions []struct{ ID, RequestedBy string }
		Next     string
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil || len(page.Sessions) != 1 || page.Sessions[0].ID != "s_alice" || page.Next != "" {
		t.Fatalf("page %+v %v", page, err)
	}
}

// The holder of a session opened for them reads who opened it; an ordinary session says nothing of it.
func TestMineRoute_ASessionOpenedForTheCallerCarriesBothNames(t *testing.T) {
	mem := infrastructure.NewInMemoryStore()
	h := mineServer(t, mem, mem)
	now := time.Now().UTC()
	if err := mem.Save(context.Background(), &domain.Session{ID: "s_vendor", RequesterID: "u_admin", OnBehalfOf: "u_vendor", PrivilegedAccountID: "acct",
		Protocol: "ssh", Status: domain.StatusActive, CreatedAt: now.Add(-time.Minute), ExpiresAt: now.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if body := getMine(h, "?callerId=u_vendor&limit=10").Body.String(); !strings.Contains(body, `"requestedBy":"u_admin"`) || !strings.Contains(body, `"onBehalfOf":"u_vendor"`) {
		t.Fatalf("the holder reads %s", body)
	}
	if body := getMine(h, "?callerId=u_alice&limit=10").Body.String(); strings.Contains(body, "onBehalfOf") {
		t.Fatalf("an ordinary session reads %s", body)
	}
}

func TestMineRoute_RefusesWhatItDoesNotTake_AndServesNoPageItCannotVouchFor(t *testing.T) {
	mem := infrastructure.NewInMemoryStore()
	h := mineServer(t, mem, mem)
	for _, q := range []string{"?callerId=u_alice&requestedBy=u_bob", "?callerId=u_alice&callerId=u_bob", "?callerId=u_alice&limit=x",
		"?callerId=u_alice&limit=0x10", "?callerId=u_alice&limit=101", "?callerId=u_alice&status=approved", "?callerId=u_alice&cursor=!!"} {
		if rec := getMine(h, q); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400", q, rec.Code)
		}
	}
	if rec := getMine(h, ""); rec.Code != http.StatusForbidden {
		t.Errorf("no caller: %d, want 403", rec.Code)
	}
	for _, err := range []error{domain.ErrMetadataIntegrity, domain.ErrMetadataUnverified} {
		mem := infrastructure.NewInMemoryStore()
		rec := getMine(mineServer(t, spoiledStore{mem, err}, mem), "?callerId=u_alice")
		if rec.Code != http.StatusServiceUnavailable || strings.Contains(rec.Body.String(), "s_alice") || strings.Contains(rec.Body.String(), "integrity") {
			t.Errorf("%v: %d %s, want 503 and nothing named", err, rec.Code, rec.Body)
		}
	}
}
