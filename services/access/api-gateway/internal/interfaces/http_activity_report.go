package interfaces

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"time"
)

const (
	activityReportAction   = "audit:activity-report:read"
	activityReportResource = "audit:activity-report:all"

	// maxActivityReportBytes bounds what the Gateway relays: a report holds counters and the
	// names of the actions of its period, never a list of events.
	maxActivityReportBytes = 1 << 20
	// maxActivityReportParamBytes bounds each of from and to: an RFC 3339 time with
	// nanoseconds and an offset is 35 bytes.
	maxActivityReportParamBytes = 64
	// activityReportTimeout bounds the wait for the Audit Service, which reads and verifies the
	// whole history for each report (ADR-0160 measures: 1.42 s for 100 000 events).
	activityReportTimeout = 60 * time.Second
)

// activityReportUpstreamRequest is what the Audit Service is asked (ADR-0160 §5): the period,
// and the reader the Gateway verified. Nothing else from the client is relayed.
type activityReportUpstreamRequest struct {
	From    string `json:"from"`
	To      string `json:"to"`
	ActorID string `json:"actor_id"`
}

// handlePrivilegedActivityReport serves GET /reports/privileged-activity?from=…&to=… (ADR-0160).
// The roles that are checked and the reader the Audit Service writes to the chain come only from
// the verified token; the client gives the period, and nothing else is accepted.
func (g *GatewayServer) handlePrivilegedActivityReport(w http.ResponseWriter, r *http.Request, id identity) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if g.auditURL == "" || g.authorizationURL == "" {
		http.Error(w, "activity report unavailable", http.StatusServiceUnavailable)
		return
	}
	from, to, ok := activityReportPeriod(r)
	if !ok {
		http.Error(w, "from and to, and nothing else, are required: RFC 3339 times", http.StatusBadRequest)
		return
	}
	if id.UserID == "" {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	allowed, err := g.askCapabilities(r.Context(), id.Roles, []capabilityQueryJSON{{Resource: activityReportResource, Action: activityReportAction}})
	if err != nil {
		http.Error(w, "authorization unavailable", http.StatusServiceUnavailable)
		return
	}
	if !allowed[0] {
		// Not written to the audit in this increment (ADR-0160 §6, increment 3): the Gateway has
		// no audit emitter, as for the other read facades (ADR-0113).
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}

	body, _ := json.Marshal(activityReportUpstreamRequest{From: from, To: to, ActorID: id.UserID})
	ctx, cancel := context.WithTimeout(r.Context(), activityReportTimeout)
	defer cancel()
	upstream, err := http.NewRequestWithContext(ctx, http.MethodPost, g.auditURL+"/audit/v1/reports/privileged-activity", bytes.NewReader(body))
	if err != nil {
		http.Error(w, "activity report unavailable", http.StatusServiceUnavailable)
		return
	}
	upstream.Header.Set("Content-Type", "application/json")
	resp, err := g.httpClient.Do(upstream)
	if err != nil {
		http.Error(w, "activity report unavailable", http.StatusServiceUnavailable)
		return
	}
	defer resp.Body.Close()
	// The Audit Service's own words are not relayed: each answer the client may act on has a
	// fixed text here, and anything else is unavailable.
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusBadRequest:
		http.Error(w, "the period must be closed, in the past, and at most 92 days long", http.StatusBadRequest)
		return
	case http.StatusUnprocessableEntity:
		http.Error(w, "range_too_large", http.StatusUnprocessableEntity)
		return
	case http.StatusTooManyRequests:
		retry := "10"
		if n, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && n > 0 && n <= 300 {
			retry = strconv.Itoa(n)
		}
		w.Header().Set("Retry-After", retry)
		http.Error(w, "report_busy", http.StatusTooManyRequests)
		return
	default:
		http.Error(w, "activity report unavailable", http.StatusServiceUnavailable)
		return
	}
	// A report the Audit Service would let a cache keep is not one it vouched for as a read.
	if resp.Header.Get("Cache-Control") != "no-store" {
		http.Error(w, "activity report unavailable", http.StatusServiceUnavailable)
		return
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxActivityReportBytes+1))
	if err != nil || len(data) > maxActivityReportBytes || !json.Valid(data) {
		http.Error(w, "activity report unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

// activityReportPeriod is the query's from and to, each given exactly once, each an RFC 3339
// time, normalised to UTC; any other parameter refuses the request (ADR-0160 §7). Whether the
// period is closed, past and short enough is the Audit Service's to say, against its own clock.
func activityReportPeriod(r *http.Request) (from, to string, ok bool) {
	q := r.URL.Query()
	if len(q) != 2 || len(q["from"]) != 1 || len(q["to"]) != 1 {
		return "", "", false
	}
	parse := func(raw string) (string, bool) {
		if raw == "" || len(raw) > maxActivityReportParamBytes {
			return "", false
		}
		t, err := time.Parse(time.RFC3339Nano, raw)
		if err != nil {
			return "", false
		}
		return t.UTC().Format(time.RFC3339Nano), true
	}
	from, okFrom := parse(q["from"][0])
	to, okTo := parse(q["to"][0])
	return from, to, okFrom && okTo
}
