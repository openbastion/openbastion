package interfaces

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strconv"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/application"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
)

// handleMine is GET /sessions/mine (ADR-0161 § 2): a page of the sessions callerId requested.
// callerId is the Gateway's, from the verified token; limit, status and cursor the client's.
// Nothing else is accepted.
func (s *HTTPServer) handleMine(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	q := r.URL.Query()
	for key, values := range q {
		if len(values) != 1 || (key != "callerId" && key != "limit" && key != "status" && key != "cursor") {
			http.Error(w, "only callerId, limit, status and cursor are accepted, once each", http.StatusBadRequest)
			return
		}
	}
	req := application.MySessionsRequest{Status: domain.SessionStatus(q.Get("status"))}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			http.Error(w, "limit is a number", http.StatusBadRequest)
			return
		}
		req.Limit = n
	}
	if v := q.Get("cursor"); v != "" {
		after, err := decodeCursor(v)
		if err != nil {
			http.Error(w, "cursor is the one a page gave", http.StatusBadRequest)
			return
		}
		req.After = after
	}
	callerID := q.Get("callerId")
	result, err := s.svc.MySessions(r.Context(), callerID, req)
	switch {
	case err == nil:
	case errors.Is(err, application.ErrInvalidMySessions):
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	case errors.Is(err, domain.ErrForbidden):
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	default:
		// A row not attested, or the store: the page is not served, and the client is not told
		// which session (ADR-0116 § 8). The log says it.
		log.Printf("session-broker: the sessions of user %s not served: %v", callerID, err)
		http.Error(w, http.StatusText(http.StatusServiceUnavailable), http.StatusServiceUnavailable)
		return
	}
	out := sessionSearchResponse{Sessions: make([]sessionResponse, 0, len(result.Sessions)), Next: encodeCursor(result.Next)}
	for _, sess := range result.Sessions {
		out.Sessions = append(out.Sessions, toSessionResponse(sess))
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(out)
}
