package interfaces

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/application"
	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/infrastructure"
)

func askJournal(svc *application.AuditService, method, route, body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	NewHTTPServer(svc).Routes().ServeHTTP(rec, httptest.NewRequest(method, "/audit/v1/journal/"+route, strings.NewReader(body)))
	return rec
}

const journalBody = `{"reader_id":"u-auditor","page":1,"page_size":20}`

func TestJournalRoutes_ServeAPageAndAnEvent_NotToBeCached(t *testing.T) {
	svc := application.NewAuditService(infrastructure.NewInMemoryStore())
	e, err := svc.EmitEventAs(context.Background(), "session-broker", "u", "session.create", "session", "s1", true)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Millisecond)
	rec := askJournal(svc, http.MethodPost, "search", journalBody)
	var page application.JournalPage
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" || json.Unmarshal(rec.Body.Bytes(), &page) != nil || len(page.Events) != 1 || page.Events[0].ID != e.ID {
		t.Fatalf("search: %d %v %s", rec.Code, rec.Header(), rec.Body)
	}
	rec = askJournal(svc, http.MethodPost, "event", `{"reader_id":"u-auditor","event_id":"`+e.ID+`"}`)
	var detail application.JournalEventDetail
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" || json.Unmarshal(rec.Body.Bytes(), &detail) != nil || detail.Event.ID != e.ID || len(detail.Signature) != 32 {
		t.Fatalf("event: %d %s", rec.Code, rec.Body)
	}
}

func TestJournalRoutes_Refusals(t *testing.T) {
	store := infrastructure.NewInMemoryStore()
	svc := application.NewAuditService(store)
	for name, tc := range map[string]struct {
		method, route, body string
		code                int
		text                string
	}{
		"GET a page":          {http.MethodGet, "search", "", 405, "method not allowed"},
		"GET an event":        {http.MethodGet, "event", "", 405, "method not allowed"},
		"an unknown field":    {http.MethodPost, "search", `{"reader_id":"u","page":1,"page_size":20,"result":"failure"}`, 400, "invalid journal request"},
		"over 4 KiB":          {http.MethodPost, "search", `{"reader_id":"` + strings.Repeat("a", 5000) + `"}`, 400, "invalid journal request"},
		"not a time":          {http.MethodPost, "search", `{"reader_id":"u","page":1,"page_size":20,"from":"yesterday"}`, 400, "from and to must be RFC 3339 timestamps"},
		"the zero time":       {http.MethodPost, "search", `{"reader_id":"u","page":1,"page_size":20,"from":"0001-01-01T00:00:00Z"}`, 400, "from and to must be RFC 3339 timestamps"},
		"a period too long":   {http.MethodPost, "search", `{"reader_id":"u","page":1,"page_size":20,"from":"2020-01-01T00:00:00Z"}`, 400, "invalid_period"},
		"no reader":           {http.MethodPost, "search", `{"page":1,"page_size":20}`, 400, "invalid_query"},
		"an unknown event":    {http.MethodPost, "event", `{"reader_id":"u","event_id":"evt_1_1"}`, 404, "no such event"},
		"no event identifier": {http.MethodPost, "event", `{"reader_id":"u"}`, 400, "invalid_query"},
	} {
		rec := askJournal(svc, tc.method, tc.route, tc.body)
		if rec.Code != tc.code || strings.TrimSpace(rec.Body.String()) != tc.text {
			t.Errorf("%s: %d %q, want %d %q", name, rec.Code, rec.Body, tc.code, tc.text)
		}
	}
	if events, _ := store.All(context.Background()); len(events) != 0 {
		t.Fatalf("refused reads wrote %d events", len(events))
	}
}

func TestJournalRoutes_ATamperedChainIs503_WithoutItsReason(t *testing.T) {
	store := infrastructure.NewInMemoryStore()
	svc := application.NewAuditService(store)
	e, err := svc.EmitEventAs(context.Background(), "session-broker", "u", "session.create", "session", "s1", true)
	if err != nil {
		t.Fatal(err)
	}
	events, _ := store.All(context.Background())
	events[0].ResourceID = "changed"
	for route, body := range map[string]string{"search": journalBody, "event": `{"reader_id":"u","event_id":"` + e.ID + `"}`} {
		rec := askJournal(svc, http.MethodPost, route, body)
		if rec.Code != http.StatusServiceUnavailable || strings.TrimSpace(rec.Body.String()) != "the audit journal is unavailable" {
			t.Errorf("%s: %d %q", route, rec.Code, rec.Body)
		}
	}
}

func TestJournalRoutes_OneReadOverTheBoundIs429(t *testing.T) {
	held := heldChain{infrastructure.NewInMemoryStore(), make(chan struct{}), make(chan struct{})}
	svc := application.NewAuditService(held)
	// The first read waits for a full check, which the others would share.
	checked := make(chan error, 1)
	go func() { _, err := svc.CheckWholeChain(context.Background()); checked <- err }()
	<-held.entered
	held.release <- struct{}{}
	if err := <-checked; err != nil {
		t.Fatal(err)
	}
	done := make(chan int, application.MaxConcurrentJournalReads)
	for range application.MaxConcurrentJournalReads {
		go func() { done <- askJournal(svc, http.MethodPost, "search", journalBody).Code }()
		<-held.entered
	}
	// The list and the detail share the bound.
	for route, body := range map[string]string{"search": journalBody, "event": `{"reader_id":"u","event_id":"evt_1"}`} {
		rec := askJournal(svc, http.MethodPost, route, body)
		if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") != "5" || strings.TrimSpace(rec.Body.String()) != "journal_busy" {
			t.Errorf("%s over the bound: %d %v %q", route, rec.Code, rec.Header(), rec.Body)
		}
	}
	close(held.release)
	for range application.MaxConcurrentJournalReads {
		if code := <-done; code != http.StatusOK {
			t.Fatalf("within the bound: %d", code)
		}
	}
}
