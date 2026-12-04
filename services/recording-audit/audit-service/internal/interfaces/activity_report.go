package interfaces

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"time"

	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/application"
)

// maxActivityReportBodyBytes bounds the request: two timestamps and an actor id.
const maxActivityReportBodyBytes = 4 << 10

// activityReportRetryAfter is what a refused report is told to wait, in seconds: about the
// time a report on a large chain takes (ADR-0160 measures).
const activityReportRetryAfter = "10"

type activityReportRequest struct {
	From    string `json:"from"`
	To      string `json:"to"`
	ActorID string `json:"actor_id,omitempty"`
}

// handlePrivilegedActivityReport serves POST /audit/v1/reports/privileged-activity (ADR-0160).
// POST because serving a report writes who read it to the chain (§6), not because it creates
// anything a client can name. The reader is the certificate's choice, never the body's alone:
// the Gateway must name the user it verified, admin-cli must not name anyone but itself.
func (s *HTTPServer) handlePrivilegedActivityReport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req activityReportRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxActivityReportBodyBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		http.Error(w, "invalid report request", http.StatusBadRequest)
		return
	}
	caller, _ := mtls.CallerFrom(r.Context())
	actor := req.ActorID
	switch caller {
	case mtls.AdminCLI:
		if actor != "" {
			http.Error(w, "actor_id is the certificate's for admin-cli", http.StatusBadRequest)
			return
		}
		actor = mtls.AdminCLI
	default: // the Gateway, or a caller without internal TLS (development)
		if actor == "" {
			http.Error(w, "actor_id is required", http.StatusBadRequest)
			return
		}
	}
	from, errFrom := time.Parse(time.RFC3339Nano, req.From)
	to, errTo := time.Parse(time.RFC3339Nano, req.To)
	if errFrom != nil || errTo != nil {
		http.Error(w, "from and to must be RFC 3339 timestamps", http.StatusBadRequest)
		return
	}
	report, err := s.svc.PrivilegedActivityReport(r.Context(), from, to, actor)
	switch {
	case errors.Is(err, application.ErrInvalidActivityReportPeriod):
		http.Error(w, "the period must be closed, in the past, and at most 92 days long", http.StatusBadRequest)
		return
	case errors.Is(err, application.ErrInvalidActivityReportActor):
		http.Error(w, "invalid actor_id", http.StatusBadRequest)
		return
	case errors.Is(err, application.ErrActivityReportBusy):
		w.Header().Set("Retry-After", activityReportRetryAfter)
		http.Error(w, "report_busy", http.StatusTooManyRequests)
		return
	case errors.Is(err, application.ErrActivityReportTooLarge):
		http.Error(w, "range_too_large", http.StatusUnprocessableEntity)
		return
	case err != nil:
		// Not a verdict on the chain (ADR-0119): the report cannot be vouched for, so none is served.
		log.Printf("audit-service: privileged-activity report unavailable: %v", err)
		http.Error(w, "the activity report is unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(report)
}
