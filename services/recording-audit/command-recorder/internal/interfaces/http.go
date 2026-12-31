// Package interfaces exposes the Command Recorder over JSON/HTTP.
//
// SANDBOX NOTE: this project's internal transport is specified as gRPC
// (proto/recording/v1/recording.proto). google.golang.org/grpc could not be
// fetched in this build sandbox — see /NOTES_SANDBOX.md. This layer carries
// the same shapes: POST /recorder/v1/command-entries takes a batch of
// SessionRecording.CommandEntry and answers with StreamAck's
// entries_received, field for field, so generated gRPC code can replace it
// without touching internal/application or internal/domain.
package interfaces

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/services/recording-audit/command-recorder/internal/application"
	"github.com/openbastion/openbastion/services/recording-audit/command-recorder/internal/domain"
)

// maxBodyBytes bounds a request body: a full batch of maximum-size commands
// is about 8 MiB, so 16 MiB leaves JSON overhead without being unlimited.
const maxBodyBytes = 16 << 20

type HTTPServer struct {
	svc     *application.RecorderService
	metrics http.Handler
}

// WithMetrics installs the internal PostgreSQL pool metrics handler (ADR-0135).
func (s *HTTPServer) WithMetrics(handler http.Handler) *HTTPServer {
	s.metrics = handler
	return s
}

func NewHTTPServer(svc *application.RecorderService) *HTTPServer {
	return &HTTPServer{svc: svc}
}

func (s *HTTPServer) Routes() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("/recorder/v1/command-entries", s.handleRecord)
	mux.HandleFunc("/recorder/v1/sessions/", s.handleSession)
	mux.HandleFunc("/recorder/v1/search", s.handleSearch)
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusOK) })
	mux.HandleFunc("/readyz", s.handleReady)
	if s.metrics != nil {
		mux.Handle("/metrics", s.metrics)
	} else {
		mux.HandleFunc("/metrics", func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet {
				http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
				return
			}
			http.Error(w, "metrics unavailable", http.StatusServiceUnavailable)
		})
	}
	return mux
}

// -- GET /readyz --------------------------------------------------------------
//
// Liveness (/healthz) says the process runs. Readiness says it could record a
// session now. Proxies required to record ask this before admitting a session
// (ADR-0008), so it must be false whenever a write would fail.
func (s *HTTPServer) handleReady(w http.ResponseWriter, r *http.Request) {
	if s.svc.KnowsRequestIDs() {
		w.Header().Set(requestIDsHeader, "1")
	}
	if err := s.svc.Ready(r.Context()); err != nil {
		// The reason stays in the log: this endpoint is reachable by every
		// proxy, and a database error can carry addresses and schema names.
		log.Printf("command-recorder: not ready: %v", err)
		http.Error(w, "not ready", http.StatusServiceUnavailable)
		return
	}
	w.WriteHeader(http.StatusOK)
}

// -- POST /recorder/v1/command-entries (SessionRecording.StreamCommandEntries) --

type commandEntryRequest struct {
	SessionID string    `json:"session_id"`
	Timestamp time.Time `json:"ts"`
	Command   string    `json:"command"`
	// An entry of a database session (ADR-0237): what it is, the number of its statement and, for an
	// outcome, how it ended.
	Kind      string        `json:"kind,omitempty"`
	Statement int64         `json:"statement,omitempty"`
	Outcome   *entryOutcome `json:"outcome,omitempty"`
}

type entryOutcome struct {
	State      string `json:"state"`
	DurationMS int64  `json:"duration_ms"`
	Rows       int64  `json:"rows"`
	Code       string `json:"code,omitempty"`
}

// maxDurationMS keeps a duration within what time.Duration holds; no statement lasts a day.
const maxDurationMS = int64(24 * time.Hour / time.Millisecond)

func (e commandEntryRequest) entry() domain.CommandEntry {
	out := domain.CommandEntry{SessionID: e.SessionID, Timestamp: e.Timestamp, Command: e.Command, Kind: e.Kind, Statement: e.Statement}
	if e.Outcome != nil {
		out.Outcome = &domain.Outcome{State: e.Outcome.State, Duration: time.Duration(min(e.Outcome.DurationMS, maxDurationMS)) * time.Millisecond, Rows: e.Outcome.Rows, Code: e.Outcome.Code}
	}
	return out
}

// mayRecord says whether caller, the name of its certificate, records entries of this kind: a proxy
// writes what its own sessions are made of, never what another's are (ADR-0237).
func mayRecord(caller, kind string) bool {
	return (caller == mtls.DatabaseProxy) == (kind != domain.KindCommand)
}

// requestIDsHeader is on every answer of /readyz, a refusal included, of a recorder that recognises a
// batch sent again: a proxy may then send one again without writing it twice (ADR-0245).
const requestIDsHeader = "Openbastion-Request-Ids"

type recordRequest struct {
	// RequestID names the batch, the same at each attempt. A sender may leave it out.
	RequestID string                `json:"request_id,omitempty"`
	Entries   []commandEntryRequest `json:"entries"`
}

type recordResponse struct {
	EntriesReceived int `json:"entries_received"`
	// LastSequences is the rank of the last command of each session of the batch (ADR-0228 (c)).
	LastSequences map[string]int64 `json:"last_sequences"`
}

func (s *HTTPServer) handleRecord(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req recordRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes)).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	entries := make([]domain.CommandEntry, 0, len(req.Entries))
	caller, identified := mtls.CallerFrom(r.Context())
	for _, e := range req.Entries {
		if identified && !mayRecord(caller, e.Kind) {
			http.Error(w, "this proxy does not record such an entry", http.StatusForbidden)
			return
		}
		entries = append(entries, e.entry())
	}
	n, sequences, err := s.svc.Record(r.Context(), req.RequestID, entries)
	if err != nil {
		http.Error(w, err.Error(), statusFor(err))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusAccepted)
	_ = json.NewEncoder(w).Encode(recordResponse{EntriesReceived: n, LastSequences: sequences})
}

// -- GET /recorder/v1/sessions/{id}/commands (mirrors GET /sessions/{id}/recording, docs/api/rest/openapi.yaml) --

type recordedCommand struct {
	Timestamp time.Time `json:"timestamp"`
	Command   string    `json:"command"`
	// An entry of a database session (ADR-0237); absent: a line of a shell.
	Kind      string           `json:"kind,omitempty"`
	Statement int64            `json:"statement,omitempty"`
	Outcome   *recordedOutcome `json:"outcome,omitempty"`
}

type recordedOutcome struct {
	State      string `json:"state"`
	DurationMS int64  `json:"durationMs"`
	Rows       int64  `json:"rows"`
	Code       string `json:"code,omitempty"`
}

func toRecordedCommand(e domain.CommandEntry) recordedCommand {
	out := recordedCommand{Timestamp: e.Timestamp, Command: e.Command, Kind: e.Kind, Statement: e.Statement}
	if e.Outcome != nil {
		out.Outcome = &recordedOutcome{State: e.Outcome.State, DurationMS: e.Outcome.Duration.Milliseconds(), Rows: e.Outcome.Rows, Code: e.Outcome.Code}
	}
	return out
}

type recordingResponse struct {
	SessionID    string            `json:"sessionId"`
	Entries      []recordedCommand `json:"entries"`
	Page         int               `json:"page"`
	PageSize     int               `json:"pageSize"`
	TotalEntries int               `json:"totalEntries"`
}

func (s *HTTPServer) handleSession(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/recorder/v1/sessions/")
	if sessionID, ok := strings.CutSuffix(rest, "/reviewed-lines"); ok {
		s.handleReviewedLines(w, r, sessionID)
		return
	}
	sessionID, ok := strings.CutSuffix(rest, "/commands")
	if !ok || sessionID == "" || strings.Contains(sessionID, "/") {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}

	q := r.URL.Query()
	// A missing or unparsable value becomes 0, which ClampPage turns into the default.
	page, _ := strconv.Atoi(q.Get("page"))
	pageSize, _ := strconv.Atoi(q.Get("pageSize"))
	// Who reads, and with which roles, are the Gateway's: only the Gateway may call this
	// route (CallerRules), and it builds both from the verified token (ADR-0022).
	callerID := q.Get("callerId")
	actorRoles := splitCommaList(q.Get("actorRoles"))

	entries, total, err := s.svc.GetRecording(r.Context(), callerID, actorRoles, sessionID, page, pageSize)
	if err != nil {
		status := statusFor(err)
		if status == http.StatusForbidden || status == http.StatusBadRequest {
			http.Error(w, err.Error(), status)
			return
		}
		// A dependency or the store failed: the Gateway relays this body to the client, so it
		// says nothing of the session, of the recording or of the failure — the cause, which
		// can name addresses and tables, stays in this log.
		log.Printf("command-recorder: reading the recording of session %s for user %s not done: %v", sessionID, callerID, err)
		http.Error(w, http.StatusText(status), status)
		return
	}

	page, pageSize = application.ClampPage(page, pageSize)
	out := recordingResponse{SessionID: sessionID, Entries: make([]recordedCommand, 0, len(entries)), Page: page, PageSize: pageSize, TotalEntries: total}
	for _, e := range entries {
		out.Entries = append(out.Entries, toRecordedCommand(e))
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

// handleReviewedLines answers GET /recorder/v1/sessions/{id}/reviewed-lines (ADR-0228 (c)). Who
// reads is the Gateway's to say, as above; so are the account and the ranks.
func (s *HTTPServer) handleReviewedLines(w http.ResponseWriter, r *http.Request, sessionID string) {
	if sessionID == "" || strings.Contains(sessionID, "/") {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	q := r.URL.Query()
	first, _ := strconv.Atoi(q.Get("first"))
	last, _ := strconv.Atoi(q.Get("last"))
	entries, err := s.svc.GetReviewedLines(r.Context(), q.Get("callerId"), splitCommaList(q.Get("actorRoles")), sessionID, q.Get("accountId"), first, last)
	if err != nil {
		status := statusFor(err)
		if status >= http.StatusInternalServerError {
			log.Printf("command-recorder: reading lines %d to %d of session %s for their review not done: %v", first, last, sessionID, err)
		}
		http.Error(w, http.StatusText(status), status)
		return
	}
	out := reviewedLinesResponse{Lines: make([]string, 0, len(entries))}
	for _, e := range entries {
		out.Lines = append(out.Lines, e.Command)
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(out)
}

type reviewedLinesResponse struct {
	Lines []string `json:"lines"`
}

// statusFor maps an application error onto an HTTP status. A dependency that
// did not answer (Authorization, or the audit a read must be written to) is a
// 503; anything else that is neither a refused batch nor a refused read is the
// store failing — a 500. Neither is a 403: calling an outage "forbidden" would
// hide it.
func statusFor(err error) int {
	switch {
	case errors.Is(err, domain.ErrInvalidEntry), errors.Is(err, domain.ErrNotASessionID), errors.Is(err, application.ErrInvalidSearch):
		return http.StatusBadRequest
	case errors.Is(err, domain.ErrRequestReused):
		return http.StatusConflict
	case errors.Is(err, domain.ErrNoSuchLines):
		return http.StatusNotFound
	case errors.Is(err, domain.ErrForbidden):
		return http.StatusForbidden
	case errors.Is(err, domain.ErrUnavailable):
		return http.StatusServiceUnavailable
	default:
		return http.StatusInternalServerError
	}
}

func splitCommaList(s string) []string {
	if s == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

type searchHit struct {
	Timestamp time.Time `json:"timestamp"`
	Command   string    `json:"command"`
}

type searchSession struct {
	SessionID string      `json:"sessionId"`
	Hits      []searchHit `json:"hits"`
}

type searchResponse struct {
	SearchID  string          `json:"searchId"`
	Sessions  []searchSession `json:"sessions"`
	Truncated bool            `json:"truncated"`
}

// handleSearch is GET /recorder/v1/search (ADR-0080): q, from and to (RFC 3339) from the client,
// callerId and actorRoles from the Gateway.
func (s *HTTPServer) handleSearch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	q := r.URL.Query()
	from, errFrom := time.Parse(time.RFC3339, q.Get("from"))
	to, errTo := time.Parse(time.RFC3339, q.Get("to"))
	if errFrom != nil || errTo != nil {
		http.Error(w, "from and to are RFC 3339 times", http.StatusBadRequest)
		return
	}
	callerID := q.Get("callerId")
	result, err := s.svc.Search(r.Context(), callerID, splitCommaList(q.Get("actorRoles")), q.Get("q"), from, to)
	if err != nil {
		switch {
		case errors.Is(err, application.ErrSearchDisabled):
			http.NotFound(w, r)
		case errors.Is(err, application.ErrInvalidSearch), errors.Is(err, domain.ErrForbidden):
			http.Error(w, err.Error(), statusFor(err))
		default:
			// Never the text searched, nor the cause: the Gateway relays this body.
			log.Printf("command-recorder: a search for user %s not done: %v", callerID, err)
			status := statusFor(err)
			http.Error(w, http.StatusText(status), status)
		}
		return
	}
	out := searchResponse{SearchID: result.SearchID, Sessions: make([]searchSession, 0, len(result.Sessions)), Truncated: result.Truncated}
	for _, found := range result.Sessions {
		ss := searchSession{SessionID: found.SessionID, Hits: make([]searchHit, 0, len(found.Hits))}
		for _, h := range found.Hits {
			ss.Hits = append(ss.Hits, searchHit{Timestamp: h.Timestamp, Command: h.Command})
		}
		out.Sessions = append(out.Sessions, ss)
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(out)
}
