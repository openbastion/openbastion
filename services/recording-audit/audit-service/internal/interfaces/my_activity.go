package interfaces

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"time"

	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/application"
)

// maxMyActivityBodyBytes bounds the request: two timestamps, an actor id and a login name.
const maxMyActivityBodyBytes = 4 << 10

// myActivityRetryAfter is what a refused read is told to wait, in seconds.
const myActivityRetryAfter = "5"

type myActivityRequest struct {
	ActorID   string `json:"actor_id"`
	LoginName string `json:"login_name"`
	From      string `json:"from"`
	To        string `json:"to"`
}

// handleMyActivity serves POST /audit/v1/me/activity (ADR-0163): a user's own activity, read on
// the verified history. The Gateway alone may call it (CallerRules), and names the user it
// verified: the actor and the login name are the token's, never the user's request. POST
// because the body names a person, which a URL would leave in logs; the read writes nothing.
func (s *HTTPServer) handleMyActivity(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req myActivityRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxMyActivityBodyBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		http.Error(w, "invalid activity request", http.StatusBadRequest)
		return
	}
	from, errFrom := time.Parse(time.RFC3339Nano, req.From)
	to, errTo := time.Parse(time.RFC3339Nano, req.To)
	if errFrom != nil || errTo != nil {
		http.Error(w, "from and to must be RFC 3339 timestamps", http.StatusBadRequest)
		return
	}
	activity, err := s.svc.MyActivity(r.Context(), req.ActorID, req.LoginName, from, to)
	switch {
	case errors.Is(err, application.ErrInvalidMyActivityPeriod):
		http.Error(w, "the period must be closed, in the past, and at most 31 days long", http.StatusBadRequest)
		return
	case errors.Is(err, application.ErrInvalidMyActivityReader):
		http.Error(w, "invalid actor_id or login_name", http.StatusBadRequest)
		return
	case errors.Is(err, application.ErrMyActivityBusy):
		w.Header().Set("Retry-After", myActivityRetryAfter)
		http.Error(w, "activity_busy", http.StatusTooManyRequests)
		return
	case err != nil:
		// Not a verdict on the chain (ADR-0119): the history cannot be vouched for, so none is served.
		log.Printf("audit-service: a user's activity is unavailable: %v", err)
		http.Error(w, "the activity is unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(activity)
}
