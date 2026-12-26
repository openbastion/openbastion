package interfaces_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/application"
	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/infrastructure"
	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/interfaces"
)

func TestHTTP_RecordingCheckpointIsStrictAndIdempotent(t *testing.T) {
	h := interfaces.NewHTTPServer(application.NewAuditService(infrastructure.NewInMemoryStore())).Routes()
	body := `{"version":1,"recording_kind":"command","operation_id":"operation-1","session_id":"session-1","last_sequence":2,"head_mac":"` + strings.Repeat("ab", 32) + `"}`
	post := func(payload string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/audit/v1/recording-checkpoints", strings.NewReader(payload))
		req = req.WithContext(mtls.WithCaller(req.Context(), mtls.CommandRecorder))
		h.ServeHTTP(rec, req)
		return rec
	}
	first := post(body)
	if first.Code != http.StatusOK {
		t.Fatalf("first checkpoint: %d %q", first.Code, first.Body)
	}
	second := post(body)
	if second.Code != http.StatusOK || second.Body.String() != first.Body.String() {
		t.Fatalf("retry: %d %q; first %q", second.Code, second.Body, first.Body)
	}
	if got := post(strings.TrimSuffix(body, "}") + `,"unexpected":true}`); got.Code != http.StatusBadRequest {
		t.Fatalf("unknown field: %d", got.Code)
	}
	if got := post(strings.Replace(body, `"last_sequence":2`, `"last_sequence":3`, 1)); got.Code != http.StatusConflict {
		t.Fatalf("idempotency mismatch: %d %q", got.Code, got.Body)
	}
}

func TestHTTP_VerifyRecordingCheckpointIsFailClosed(t *testing.T) {
	store := infrastructure.NewInMemoryStore()
	svc := application.NewAuditService(store)
	h := interfaces.NewHTTPServer(svc).Routes()
	mac := strings.Repeat("cd", 32)
	checkpoint := `{"version":1,"recording_kind":"command","operation_id":"verify-1","session_id":"verify-session","last_sequence":3,"head_mac":"` + mac + `"}`
	post := func(path, payload string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(payload))
		req = req.WithContext(mtls.WithCaller(req.Context(), mtls.CommandRecorder))
		h.ServeHTTP(rec, req)
		return rec
	}
	if rec := post("/audit/v1/recording-checkpoints", checkpoint); rec.Code != http.StatusOK {
		t.Fatalf("write checkpoint: %d %q", rec.Code, rec.Body)
	}
	verify := `{"recording_kind":"command","session_id":"verify-session","last_sequence":3,"head_mac":"` + mac + `"}`
	if rec := post("/audit/v1/recording-checkpoints/verify", verify); rec.Code != http.StatusOK {
		t.Fatalf("exact head: %d %q", rec.Code, rec.Body)
	}
	truncated := strings.Replace(verify, `"last_sequence":3`, `"last_sequence":2`, 1)
	if rec := post("/audit/v1/recording-checkpoints/verify", truncated); rec.Code != http.StatusConflict {
		t.Fatalf("truncated head: %d %q", rec.Code, rec.Body)
	}
	missing := strings.Replace(verify, "verify-session", "missing-session", 1)
	if rec := post("/audit/v1/recording-checkpoints/verify", missing); rec.Code != http.StatusNotFound {
		t.Fatalf("missing checkpoint: %d %q", rec.Code, rec.Body)
	}
}
