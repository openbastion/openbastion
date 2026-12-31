package interfaces

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	auditJournalAction   = "audit:journal:read"
	auditJournalResource = "audit:journal:all"

	// The contract's bounds (openapi.yaml, ADR-0212 §1); the Audit Service holds them too.
	defaultAuditEventsPageSize = 20
	maxAuditEventsPageSize     = 100
	maxAuditEventsPage         = 1_000_000
	// maxAuditEventsFieldBytes bounds each string of an event, as the chain bounds them.
	maxAuditEventsFieldBytes = 256
	// auditEventSignatureBytes is the length of the chain's HMAC-SHA256.
	auditEventSignatureBytes = 32
	// maxAuditEventsBytes bounds what the Gateway reads: 100 events of six strings of at most
	// 256 bytes, each byte escaped in up to six.
	maxAuditEventsBytes = 1 << 20
	// auditEventsTimeout bounds the wait: each read verifies its period, and the first one after a
	// restart waits for the whole chain (ADR-0249).
	auditEventsTimeout = 30 * time.Second
	// auditJournalVersion is the allowlist of fields this Gateway knows (ADR-0212).
	auditJournalVersion = 3
)

var (
	auditActionPattern  = regexp.MustCompile(`^[a-z0-9_.]{1,64}$`)
	auditEventIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,128}$`)
)

// auditJournalSearchRequest is what the Audit Service is asked for a page: the reader the Gateway
// verified, and the client's filters once checked.
type auditJournalSearchRequest struct {
	ReaderID string `json:"reader_id"`
	Actor    string `json:"actor,omitempty"`
	Action   string `json:"action,omitempty"`
	From     string `json:"from,omitempty"`
	To       string `json:"to,omitempty"`
	Page     int    `json:"page"`
	PageSize int    `json:"page_size"`
}

type auditJournalEventRequest struct {
	ReaderID string `json:"reader_id"`
	EventID  string `json:"event_id"`
}

// auditJournalEventUpstream is one event of the Audit Service's answer, read strictly: a field it
// does not name is not relayed, it refuses the answer.
type auditJournalEventUpstream struct {
	ID               string    `json:"id"`
	At               time.Time `json:"at"`
	ActorID          string    `json:"actor_id"`
	Action           string    `json:"action"`
	Result           string    `json:"result"`
	ResourceType     string    `json:"resource_type"`
	ResourceID       string    `json:"resource_id"`
	ResourceWithheld bool      `json:"resource_withheld"`
	Emitter          string    `json:"emitter"`
}

type auditJournalPageUpstream struct {
	Version  int                         `json:"version"`
	From     time.Time                   `json:"from"`
	To       time.Time                   `json:"to"`
	AsOf     time.Time                   `json:"as_of"`
	Page     int                         `json:"page"`
	PageSize int                         `json:"page_size"`
	Total    int                         `json:"total"`
	Events   []auditJournalEventUpstream `json:"events"`
}

type auditJournalDetailUpstream struct {
	Version   int                       `json:"version"`
	Event     auditJournalEventUpstream `json:"event"`
	Signature []byte                    `json:"signature"`
	// The reason and the batch of a grouped termination (ADR-0224 §8), empty for any other event.
	TerminationReason  string `json:"termination_reason"`
	TerminationBatchID string `json:"termination_batch_id"`
	// Who opened a session for somebody else, and for whom (ADR-0207 §11), empty for any other event.
	RequestedBy string `json:"requested_by"`
	OnBehalfOf  string `json:"on_behalf_of"`
}

// AuditEventJSON is one event of GET /audit/events, in the public API's spelling.
type AuditEventJSON struct {
	ID               string    `json:"id"`
	Timestamp        time.Time `json:"timestamp"`
	Actor            string    `json:"actor"`
	Action           string    `json:"action"`
	ResourceType     string    `json:"resourceType"`
	ResourceID       string    `json:"resourceId"`
	ResourceWithheld bool      `json:"resourceWithheld"`
	Result           string    `json:"result"`
	Emitter          string    `json:"emitter"`
	// Signature is given by GET /audit/events/{eventId} alone.
	Signature string `json:"signature,omitempty"`
	// TerminationReason and TerminationBatchID too, for a session ended with others (ADR-0224).
	TerminationReason  string `json:"terminationReason,omitempty"`
	TerminationBatchID string `json:"terminationBatchId,omitempty"`
	// RequestedBy and OnBehalfOf too, for a session opened for somebody else (ADR-0207).
	RequestedBy string `json:"requestedBy,omitempty"`
	OnBehalfOf  string `json:"onBehalfOf,omitempty"`
}

// AuditEventsPageJSON is the body of GET /audit/events. DateFrom and DateTo are the window read:
// the next page is asked with them, and reads the same events.
type AuditEventsPageJSON struct {
	Page       int              `json:"page"`
	PageSize   int              `json:"pageSize"`
	TotalItems int              `json:"totalItems"`
	DateFrom   time.Time        `json:"dateFrom"`
	DateTo     time.Time        `json:"dateTo"`
	AsOf       time.Time        `json:"asOf"`
	Items      []AuditEventJSON `json:"items"`
}

// handleAuditEvents serves GET /audit/events (ADR-0212): a page of the verified audit chain.
func (g *GatewayServer) handleAuditEvents(w http.ResponseWriter, r *http.Request, id identity) {
	if !readOnlyNoStore(w, r) {
		return
	}
	search, ok := auditEventsSearch(r.URL.RawQuery)
	if !ok {
		http.Error(w, "only page, pageSize, actor, action, dateFrom and dateTo are accepted, each at most once and within its bounds", http.StatusBadRequest)
		return
	}
	if !g.mayReadAuditJournal(w, r, id) {
		return
	}
	search.ReaderID = id.UserID
	var in auditJournalPageUpstream
	if !g.askAuditJournal(w, r, "search", search, &in) {
		return
	}
	if in.Version != auditJournalVersion || in.Page != search.Page || in.PageSize != search.PageSize || in.Events == nil ||
		len(in.Events) > in.PageSize || in.Total < len(in.Events) || in.From.IsZero() || in.To.IsZero() || in.AsOf.IsZero() {
		auditJournalUnavailable(w)
		return
	}
	out := AuditEventsPageJSON{Page: in.Page, PageSize: in.PageSize, TotalItems: in.Total, DateFrom: in.From.UTC(), DateTo: in.To.UTC(), AsOf: in.AsOf.UTC(), Items: make([]AuditEventJSON, 0, len(in.Events))}
	for _, e := range in.Events {
		event, ok := auditEventOf(e)
		if !ok {
			auditJournalUnavailable(w)
			return
		}
		out.Items = append(out.Items, event)
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

// handleAuditEvent serves GET /audit/events/{eventId} (ADR-0212): one event, with its signature,
// under the same permission as the list.
func (g *GatewayServer) handleAuditEvent(w http.ResponseWriter, r *http.Request, id identity) {
	if !readOnlyNoStore(w, r) {
		return
	}
	eventID := strings.TrimPrefix(r.URL.Path, "/audit/events/")
	if !auditEventIDPattern.MatchString(eventID) || r.URL.RawQuery != "" {
		http.Error(w, "an event identifier, and nothing else, is required", http.StatusBadRequest)
		return
	}
	if !g.mayReadAuditJournal(w, r, id) {
		return
	}
	var in auditJournalDetailUpstream
	if !g.askAuditJournal(w, r, "event", auditJournalEventRequest{ReaderID: id.UserID, EventID: eventID}, &in) {
		return
	}
	out, ok := auditEventOf(in.Event)
	if !ok || in.Version != auditJournalVersion || in.Event.ID != eventID || len(in.Signature) != auditEventSignatureBytes ||
		!boundedAuditText(in.TerminationReason) || !boundedAuditText(in.TerminationBatchID) ||
		(in.TerminationReason == "") != (in.TerminationBatchID == "") || in.TerminationReason != "" && out.Action != "session.terminate" ||
		!boundedAuditText(in.RequestedBy) || !boundedAuditText(in.OnBehalfOf) || (in.RequestedBy == "") != (in.OnBehalfOf == "") ||
		in.OnBehalfOf != "" && !strings.HasPrefix(out.Action, "session.") && !strings.HasPrefix(out.Action, "workflow.") {
		auditJournalUnavailable(w)
		return
	}
	out.TerminationReason, out.TerminationBatchID = in.TerminationReason, in.TerminationBatchID
	out.RequestedBy, out.OnBehalfOf = in.RequestedBy, in.OnBehalfOf
	out.Signature = base64.StdEncoding.EncodeToString(in.Signature)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

func readOnlyNoStore(w http.ResponseWriter, r *http.Request) bool {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return false
	}
	return true
}

func auditJournalUnavailable(w http.ResponseWriter) {
	http.Error(w, "audit journal unavailable", http.StatusServiceUnavailable)
}

// mayReadAuditJournal asks the journal's own permission for the token's roles, and answers the
// client when it is not given. An event that does not exist is refused as one that does.
func (g *GatewayServer) mayReadAuditJournal(w http.ResponseWriter, r *http.Request, id identity) bool {
	if g.auditURL == "" || g.authorizationURL == "" {
		auditJournalUnavailable(w)
		return false
	}
	if id.UserID == "" {
		http.Error(w, "forbidden", http.StatusForbidden)
		return false
	}
	allowed, err := g.askCapabilities(r.Context(), id.Roles, []capabilityQueryJSON{{Resource: auditJournalResource, Action: auditJournalAction}})
	if err != nil {
		http.Error(w, "authorization unavailable", http.StatusServiceUnavailable)
		return false
	}
	if !allowed[0] {
		http.Error(w, "forbidden", http.StatusForbidden)
		return false
	}
	return true
}

// askAuditJournal posts body to the Audit Service and reads its answer strictly into into. The
// Audit Service's own words are not relayed: each answer the client may act on has a fixed text.
func (g *GatewayServer) askAuditJournal(w http.ResponseWriter, r *http.Request, route string, body, into any) bool {
	raw, _ := json.Marshal(body)
	ctx, cancel := context.WithTimeout(r.Context(), auditEventsTimeout)
	defer cancel()
	upstream, err := http.NewRequestWithContext(ctx, http.MethodPost, g.auditURL+"/audit/v1/journal/"+route, bytes.NewReader(raw))
	if err != nil {
		auditJournalUnavailable(w)
		return false
	}
	upstream.Header.Set("Content-Type", "application/json")
	resp, err := g.httpClient.Do(upstream)
	if err != nil {
		auditJournalUnavailable(w)
		return false
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode == http.StatusOK && resp.Header.Get("Cache-Control") == "no-store":
	case resp.StatusCode == http.StatusBadRequest && route == "search":
		http.Error(w, "the period must be closed, in the past, and at most 31 days long", http.StatusBadRequest)
		return false
	case resp.StatusCode == http.StatusNotFound && route == "event":
		http.Error(w, "no such event", http.StatusNotFound)
		return false
	case resp.StatusCode == http.StatusTooManyRequests:
		retry := "5"
		if n, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && n > 0 && n <= 300 {
			retry = strconv.Itoa(n)
		}
		w.Header().Set("Retry-After", retry)
		http.Error(w, "journal_busy", http.StatusTooManyRequests)
		return false
	default:
		auditJournalUnavailable(w)
		return false
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxAuditEventsBytes+1))
	if err != nil || len(data) > maxAuditEventsBytes {
		auditJournalUnavailable(w)
		return false
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(into); err != nil || dec.More() {
		auditJournalUnavailable(w)
		return false
	}
	return true
}

// auditEventsSearch reads the client's query. A parameter that is unknown, repeated, empty or out
// of its bounds refuses the request. Whether the window is closed, past and short enough is the
// Audit Service's to say, against its own clock.
func auditEventsSearch(rawQuery string) (auditJournalSearchRequest, bool) {
	out := auditJournalSearchRequest{Page: 1, PageSize: defaultAuditEventsPageSize}
	query, err := url.ParseQuery(rawQuery)
	if err != nil {
		return out, false
	}
	number := func(raw string, max int) (int, bool) {
		n, err := strconv.Atoi(raw)
		return n, err == nil && n >= 1 && n <= max
	}
	moment := func(raw string) (string, bool) {
		t, err := time.Parse(time.RFC3339Nano, raw)
		return t.UTC().Format(time.RFC3339Nano), err == nil && len(raw) <= maxActivityReportParamBytes
	}
	for name, values := range query {
		if len(values) != 1 || values[0] == "" {
			return out, false
		}
		value, ok := values[0], false
		switch name {
		case "page":
			out.Page, ok = number(value, maxAuditEventsPage)
		case "pageSize":
			out.PageSize, ok = number(value, maxAuditEventsPageSize)
		case "actor":
			out.Actor, ok = value, boundedAuditText(value)
		case "action":
			out.Action, ok = value, auditActionPattern.MatchString(value)
		case "dateFrom":
			out.From, ok = moment(value)
		case "dateTo":
			out.To, ok = moment(value)
		}
		if !ok {
			return out, false
		}
	}
	return out, true
}

// boundedAuditText admits what the chain admits as an identifier.
func boundedAuditText(v string) bool {
	return len(v) <= maxAuditEventsFieldBytes && utf8.ValidString(v) && strings.IndexFunc(v, unicode.IsControl) < 0
}

// auditEventOf gives an event in the public spelling, or refuses one out of shape.
func auditEventOf(e auditJournalEventUpstream) (AuditEventJSON, bool) {
	for _, v := range []string{e.ID, e.ActorID, e.Action, e.ResourceType, e.ResourceID, e.Emitter} {
		if !boundedAuditText(v) {
			return AuditEventJSON{}, false
		}
	}
	if e.ID == "" || e.Action == "" || e.ResourceType == "" || (e.ResourceID == "") != e.ResourceWithheld || e.At.IsZero() ||
		(e.Result != "success" && e.Result != "failure") {
		return AuditEventJSON{}, false
	}
	return AuditEventJSON{ID: e.ID, Timestamp: e.At.UTC(), Actor: e.ActorID, Action: e.Action, ResourceType: e.ResourceType,
		ResourceID: e.ResourceID, ResourceWithheld: e.ResourceWithheld, Result: e.Result, Emitter: e.Emitter}, true
}
