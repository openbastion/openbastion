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
	// maxMyActivityBytes bounds what the Gateway reads from the Audit Service: 200 events of six
	// bounded fields (ids and resources of at most 256 bytes).
	maxMyActivityBytes = 512 << 10
	// maxMyActivityEvents is ADR-0163 §3's bound: a page longer than it is not the Audit Service's.
	maxMyActivityEvents = 200
	// maxMyActivityFieldBytes bounds each string of an event, as the chain bounds them (MaxIDBytes).
	maxMyActivityFieldBytes = 256
	// myActivityTimeout bounds the wait: each read verifies the whole history (ADR-0163, increment 2
	// measured 0.48 to 0.79 s for 100 000 events).
	myActivityTimeout = 30 * time.Second
)

// myActivityUpstreamRequest is what the Audit Service is asked (ADR-0163 §3): the period, and the
// user and login name of the verified token. Nothing else from the client is relayed.
type myActivityUpstreamRequest struct {
	ActorID   string `json:"actor_id"`
	LoginName string `json:"login_name"`
	From      string `json:"from"`
	To        string `json:"to"`
}

// myActivityUpstream is the Audit Service's answer, read strictly: a field it does not name, or a
// page out of its bounds, is not an answer the Gateway relays.
type myActivityUpstream struct {
	From      time.Time                 `json:"from"`
	To        time.Time                 `json:"to"`
	AsOf      time.Time                 `json:"as_of"`
	Events    []myActivityUpstreamEvent `json:"events"`
	Truncated *bool                     `json:"truncated"`
}

// myActivityUpstreamEvent is one event of the Audit Service's answer: six fields, nothing else.
type myActivityUpstreamEvent struct {
	ID           string    `json:"id"`
	At           time.Time `json:"at"`
	Action       string    `json:"action"`
	Result       string    `json:"result"`
	ResourceType string    `json:"resource_type"`
	ResourceID   string    `json:"resource_id"`
}

// MyActivityEventJSON is one event of GET /me/activity, in the public API's spelling.
type MyActivityEventJSON struct {
	ID           string    `json:"id"`
	At           time.Time `json:"at"`
	Action       string    `json:"action"`
	Result       string    `json:"result"`
	ResourceType string    `json:"resourceType"`
	ResourceID   string    `json:"resourceId"`
}

// MyActivityJSON is the body of GET /me/activity (ADR-0163 §2).
type MyActivityJSON struct {
	From      time.Time             `json:"from"`
	To        time.Time             `json:"to"`
	AsOf      time.Time             `json:"asOf"`
	Events    []MyActivityEventJSON `json:"events"`
	Truncated bool                  `json:"truncated"`
}

// handleMeActivity serves GET /me/activity?from=…&to=… (ADR-0163): the caller's own activity. The
// user and the login name are the verified token's; the client gives the period, nothing else. No
// permission is asked: one reads what is one's own (§1), as for /me/sessions.
func (g *GatewayServer) handleMeActivity(w http.ResponseWriter, r *http.Request, id identity) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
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
	if g.auditURL == "" {
		http.Error(w, "activity unavailable", http.StatusServiceUnavailable)
		return
	}

	body, _ := json.Marshal(myActivityUpstreamRequest{ActorID: id.UserID, LoginName: id.Username, From: from, To: to})
	ctx, cancel := context.WithTimeout(r.Context(), myActivityTimeout)
	defer cancel()
	upstream, err := http.NewRequestWithContext(ctx, http.MethodPost, g.auditURL+"/audit/v1/me/activity", bytes.NewReader(body))
	if err != nil {
		http.Error(w, "activity unavailable", http.StatusServiceUnavailable)
		return
	}
	upstream.Header.Set("Content-Type", "application/json")
	resp, err := g.httpClient.Do(upstream)
	if err != nil {
		http.Error(w, "activity unavailable", http.StatusServiceUnavailable)
		return
	}
	defer resp.Body.Close()
	// The Audit Service's own words are not relayed: each answer the client may act on has a
	// fixed text here, and anything else is unavailable.
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusBadRequest:
		http.Error(w, "the period must be closed, in the past, and at most 31 days long", http.StatusBadRequest)
		return
	case http.StatusTooManyRequests:
		retry := "5"
		if n, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && n > 0 && n <= 300 {
			retry = strconv.Itoa(n)
		}
		w.Header().Set("Retry-After", retry)
		http.Error(w, "activity_busy", http.StatusTooManyRequests)
		return
	default:
		http.Error(w, "activity unavailable", http.StatusServiceUnavailable)
		return
	}
	if resp.Header.Get("Cache-Control") != "no-store" {
		http.Error(w, "activity unavailable", http.StatusServiceUnavailable)
		return
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxMyActivityBytes+1))
	if err != nil || len(data) > maxMyActivityBytes {
		http.Error(w, "activity unavailable", http.StatusServiceUnavailable)
		return
	}
	out, ok := myActivityOf(data)
	if !ok {
		http.Error(w, "activity unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

// myActivityOf reads the Audit Service's answer and gives it in the public spelling, or nothing:
// a field it does not name, more events than the bound, an event out of shape, all refuse it.
func myActivityOf(data []byte) (*MyActivityJSON, bool) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var in myActivityUpstream
	if err := dec.Decode(&in); err != nil || dec.More() {
		return nil, false
	}
	if in.Events == nil || in.Truncated == nil || len(in.Events) > maxMyActivityEvents || in.From.IsZero() || in.To.IsZero() || in.AsOf.IsZero() {
		return nil, false
	}
	out := &MyActivityJSON{From: in.From.UTC(), To: in.To.UTC(), AsOf: in.AsOf.UTC(), Events: make([]MyActivityEventJSON, 0, len(in.Events)), Truncated: *in.Truncated}
	bounded := func(v string) bool { return v != "" && len(v) <= maxMyActivityFieldBytes }
	for _, e := range in.Events {
		if !bounded(e.ID) || !bounded(e.Action) || !bounded(e.ResourceType) || !bounded(e.ResourceID) || e.At.IsZero() ||
			(e.Result != "success" && e.Result != "failure") {
			return nil, false
		}
		out.Events = append(out.Events, MyActivityEventJSON{ID: e.ID, At: e.At.UTC(), Action: e.Action, Result: e.Result, ResourceType: e.ResourceType, ResourceID: e.ResourceID})
	}
	return out, true
}
