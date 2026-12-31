package interfaces

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/application"
	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/domain"
	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/infrastructure"
)

func postReport(t *testing.T, svc *application.AuditService, caller, body string) *httptest.ResponseRecorder {
	t.Helper()
	srv := NewHTTPServer(svc)
	req := httptest.NewRequest(http.MethodPost, "/audit/v1/reports/privileged-activity", strings.NewReader(body))
	if caller != "" {
		req = req.WithContext(mtls.WithCaller(req.Context(), caller))
	}
	rec := httptest.NewRecorder()
	srv.Routes().ServeHTTP(rec, req)
	return rec
}

func period(from, to time.Time) string {
	return `"from":"` + from.Format(time.RFC3339) + `","to":"` + to.Format(time.RFC3339) + `"`
}

func TestActivityReportRoute_TheReaderIsTheGatewaysUserOrAdminCLIItself(t *testing.T) {
	now := time.Now().UTC()
	p := period(now.Add(-48*time.Hour), now.Add(-time.Hour))
	store := infrastructure.NewInMemoryStore()
	svc := application.NewAuditService(store)

	rec := postReport(t, svc, mtls.APIGateway, `{`+p+`,"actor_id":"auditor"}`)
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("gateway: %d %s", rec.Code, rec.Body)
	}
	var served application.ServedActivityReport
	if err := json.Unmarshal(rec.Body.Bytes(), &served); err != nil || len(served.ReportDigest) != 64 || served.ServedEventID == "" {
		t.Fatalf("body %s: %v", rec.Body, err)
	}
	if rec := postReport(t, svc, mtls.APIGateway, `{`+p+`}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("gateway without actor_id: %d", rec.Code)
	}
	if rec := postReport(t, svc, mtls.AdminCLI, `{`+p+`,"actor_id":"someone-else"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("admin-cli naming another reader: %d", rec.Code)
	}
	if rec := postReport(t, svc, mtls.AdminCLI, `{`+p+`}`); rec.Code != http.StatusOK {
		t.Fatalf("admin-cli: %d %s", rec.Code, rec.Body)
	}
	events, _ := store.All(context.Background())
	if len(events) != 2 || events[0].ActorID != "auditor" || events[1].ActorID != mtls.AdminCLI {
		t.Fatalf("reads written: %+v", events)
	}
}

func TestActivityReportRoute_RefusesWhatIsNotAClosedPastPeriod(t *testing.T) {
	now := time.Now().UTC()
	store := infrastructure.NewInMemoryStore()
	svc := application.NewAuditService(store)
	for name, body := range map[string]string{
		"future":        `{` + period(now.Add(-time.Hour), now.Add(time.Hour)) + `,"actor_id":"a"}`,
		"inverted":      `{` + period(now.Add(-time.Hour), now.Add(-2*time.Hour)) + `,"actor_id":"a"}`,
		"not a time":    `{"from":"yesterday","to":"today","actor_id":"a"}`,
		"unknown field": `{` + period(now.Add(-2*time.Hour), now.Add(-time.Hour)) + `,"actor_id":"a","user":"x"}`,
		"not JSON":      `from=1`,
		"too long":      `{` + period(now.Add(-100*24*time.Hour), now.Add(-time.Hour)) + `,"actor_id":"a"}`,
	} {
		if rec := postReport(t, svc, mtls.APIGateway, body); rec.Code != http.StatusBadRequest {
			t.Fatalf("%s: %d", name, rec.Code)
		}
	}
	req := httptest.NewRequest(http.MethodGet, "/audit/v1/reports/privileged-activity", nil)
	rec := httptest.NewRecorder()
	NewHTTPServer(application.NewAuditService(store)).Routes().ServeHTTP(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET: %d", rec.Code)
	}
	if events, _ := store.All(context.Background()); len(events) != 0 {
		t.Fatalf("refused requests wrote %d events", len(events))
	}
}

func TestActivityReportRoute_ATamperedChainIs503WithoutABody(t *testing.T) {
	store := infrastructure.NewInMemoryStore()
	svc := application.NewAuditService(store)
	if _, err := svc.EmitEventAs(context.Background(), "session-broker", "u", "session.create", "session", "s1", true); err != nil {
		t.Fatal(err)
	}
	events, _ := store.All(context.Background())
	events[0].ResourceID = "s2"
	now := time.Now().UTC()
	req := httptest.NewRequest(http.MethodPost, "/audit/v1/reports/privileged-activity",
		strings.NewReader(`{`+period(now.Add(-time.Hour), now)+`,"actor_id":"a"}`))
	req = req.WithContext(mtls.WithCaller(req.Context(), mtls.APIGateway))
	rec := httptest.NewRecorder()
	NewHTTPServer(svc).Routes().ServeHTTP(rec, req)
	if rec.Code != http.StatusServiceUnavailable || strings.Contains(rec.Body.String(), "report_digest") {
		t.Fatalf("tampered chain: %d %s", rec.Code, rec.Body)
	}
}

// heldChain holds every read of the chain until released.
type heldChain struct {
	*infrastructure.InMemoryStore
	entered, release chan struct{}
}

func (h heldChain) Snapshot(ctx context.Context, read func(domain.ChainReader) error) error {
	h.entered <- struct{}{}
	<-h.release
	return h.InMemoryStore.Snapshot(ctx, read)
}

// heldService has verified the whole chain once: the first read waits for that check, which the others
// would share.
func heldService(t *testing.T) (heldChain, *application.AuditService) {
	t.Helper()
	held := heldChain{infrastructure.NewInMemoryStore(), make(chan struct{}), make(chan struct{})}
	svc := application.NewAuditService(held)
	checked := make(chan error, 1)
	go func() { _, err := svc.CheckWholeChain(context.Background()); checked <- err }()
	<-held.entered
	held.release <- struct{}{}
	if err := <-checked; err != nil {
		t.Fatal(err)
	}
	return held, svc
}

func TestActivityReportRoute_OneReportOverTheBoundIs429WithRetryAfter(t *testing.T) {
	held, svc := heldService(t)
	now := time.Now().UTC()
	body := `{` + period(now.Add(-time.Hour), now) + `,"actor_id":"a"}`
	done := make(chan int, application.MaxConcurrentActivityReports)
	for range application.MaxConcurrentActivityReports {
		go func() { done <- postReport(t, svc, mtls.APIGateway, body).Code }()
		<-held.entered
	}
	rec := postReport(t, svc, mtls.APIGateway, body)
	if rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") == "" || strings.TrimSpace(rec.Body.String()) != "report_busy" {
		t.Fatalf("over the bound: %d %v %q", rec.Code, rec.Header(), rec.Body)
	}
	close(held.release)
	for range application.MaxConcurrentActivityReports {
		if code := <-done; code != http.StatusOK {
			t.Fatalf("within the bound: %d", code)
		}
	}
}
