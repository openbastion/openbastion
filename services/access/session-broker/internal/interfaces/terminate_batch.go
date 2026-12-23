package interfaces

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/application"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
)

// terminateBatchRequest is what the Gateway sends: the sessions and the reason of the client, and
// who is asking with which roles, from the verified token (ADR-0224).
type terminateBatchRequest struct {
	SessionIDs []string `json:"sessionIds"`
	Reason     string   `json:"reason"`
	CallerID   string   `json:"callerId"`
	ActorRoles []string `json:"actorRoles"`
}

type terminateBatchResponse struct {
	BatchID string                 `json:"batchId"`
	Results []terminateBatchResult `json:"results"`
}

// terminateBatchResult says nothing of the session but what became of it: not its account, not its
// requester, not why a dependency failed.
type terminateBatchResult struct {
	SessionID string `json:"sessionId"`
	Outcome   string `json:"outcome"`
}

// handleTerminateBatch is POST /sessions/terminate (ADR-0224): 200 once the batch was worked through,
// whatever became of each session.
func (s *HTTPServer) handleTerminateBatch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req terminateBatchRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil || dec.Decode(new(any)) != io.EOF {
		http.Error(w, "invalid batch of terminations", http.StatusBadRequest)
		return
	}
	batchID, results, err := s.svc.TerminateSessions(r.Context(), req.SessionIDs, req.CallerID, req.ActorRoles, req.Reason)
	switch {
	case err == nil:
	case errors.Is(err, domain.ErrForbidden):
		http.Error(w, err.Error(), http.StatusForbidden)
		return
	default: // ErrInvalidTerminateBatch, the only other one: which bound, never the value.
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	out := terminateBatchResponse{BatchID: batchID, Results: make([]terminateBatchResult, 0, len(results))}
	for _, res := range results {
		if res.Outcome == application.OutcomeUnavailable {
			log.Printf("session-broker: termination of %q not made (batch %s): %v", res.SessionID, batchID, res.Err)
		}
		out.Results = append(out.Results, terminateBatchResult{SessionID: res.SessionID, Outcome: string(res.Outcome)})
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(out)
}
