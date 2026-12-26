package interfaces

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"time"

	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/application"
)

// maxJournalBodyBytes bounds the request: a reader, two filters, two timestamps, two numbers.
const maxJournalBodyBytes = 4 << 10

// journalRetryAfter is what a refused read is told to wait, in seconds.
const journalRetryAfter = "5"

type journalSearchRequest struct {
	ReaderID string `json:"reader_id"`
	Actor    string `json:"actor,omitempty"`
	Action   string `json:"action,omitempty"`
	From     string `json:"from,omitempty"`
	To       string `json:"to,omitempty"`
	Page     int    `json:"page"`
	PageSize int    `json:"page_size"`
}

type journalEventRequest struct {
	ReaderID string `json:"reader_id"`
	EventID  string `json:"event_id"`
}

// handleJournalSearch serves POST /audit/v1/journal/search (ADR-0212): one page of the verified
// history. The Gateway alone may call it (CallerRules); reader_id is the user it verified. POST
// because serving a page writes who read it to the chain.
func (s *HTTPServer) handleJournalSearch(w http.ResponseWriter, r *http.Request) {
	var req journalSearchRequest
	if !decodeJournalRequest(w, r, &req) {
		return
	}
	from, okFrom := journalTime(req.From)
	to, okTo := journalTime(req.To)
	if !okFrom || !okTo {
		http.Error(w, "from and to must be RFC 3339 timestamps", http.StatusBadRequest)
		return
	}
	page, err := s.svc.Journal(r.Context(), application.JournalQuery{
		ReaderID: req.ReaderID, Actor: req.Actor, Action: req.Action, From: from, To: to, Page: req.Page, PageSize: req.PageSize,
	})
	answerJournal(w, page, err)
}

// handleJournalEvent serves POST /audit/v1/journal/event (ADR-0212): one event and its signature.
func (s *HTTPServer) handleJournalEvent(w http.ResponseWriter, r *http.Request) {
	var req journalEventRequest
	if !decodeJournalRequest(w, r, &req) {
		return
	}
	event, err := s.svc.JournalEventByID(r.Context(), req.ReaderID, req.EventID)
	answerJournal(w, event, err)
}

func decodeJournalRequest(w http.ResponseWriter, r *http.Request, into any) bool {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return false
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxJournalBodyBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(into); err != nil {
		http.Error(w, "invalid journal request", http.StatusBadRequest)
		return false
	}
	return true
}

// journalTime reads an optional time: absent is the zero time, which the service fills in.
func journalTime(raw string) (time.Time, bool) {
	if raw == "" {
		return time.Time{}, true
	}
	t, err := time.Parse(time.RFC3339Nano, raw)
	return t, err == nil && !t.IsZero()
}

func answerJournal(w http.ResponseWriter, body any, err error) {
	switch {
	case errors.Is(err, application.ErrInvalidJournalPeriod):
		http.Error(w, "invalid_period", http.StatusBadRequest)
		return
	case errors.Is(err, application.ErrInvalidJournalQuery):
		http.Error(w, "invalid_query", http.StatusBadRequest)
		return
	case errors.Is(err, application.ErrJournalEventNotFound):
		http.Error(w, "no such event", http.StatusNotFound)
		return
	case errors.Is(err, application.ErrJournalBusy):
		w.Header().Set("Retry-After", journalRetryAfter)
		http.Error(w, "journal_busy", http.StatusTooManyRequests)
		return
	case err != nil:
		// Not a verdict on the chain (ADR-0119): the history cannot be vouched for, so none is served.
		log.Printf("audit-service: the audit journal is unavailable: %v", err)
		http.Error(w, "the audit journal is unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(body)
}
