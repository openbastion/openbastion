package interfaces

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"sync"
	"time"

	gatewayinfra "github.com/openbastion/openbastion/services/access/api-gateway/internal/infrastructure"
)

const (
	// The contract's bounds (openapi.yaml, ADR-0224 §1); the Broker holds them too, and the reason's.
	maxTerminateBatch      = 50
	maxTerminateBatchBytes = 16 << 10
	// terminateBatchPerToken is how many sessions one token of the action budget pays for (§6).
	terminateBatchPerToken = 10
	// terminateBatchTimeout is the Broker's 60 s for a batch, and a margin.
	terminateBatchTimeout = 70 * time.Second
	// webTerminalRevocations is how many web terminals of a batch are revoked at once, and
	// webTerminalBatchTimeout the wait for all of them.
	webTerminalRevocations  = 8
	webTerminalBatchTimeout = 10 * time.Second

	outcomeTerminated        = "terminated"
	outcomeRevocationPending = "revocation_pending"
)

// brokerOutcome: one of the Broker's answers for one session (ADR-0224 §4).
func brokerOutcome(outcome string) bool {
	switch outcome {
	case outcomeTerminated, "forbidden", "not_found", "not_active", "unavailable":
		return true
	}
	return false
}

type terminateBatchResultJSON struct {
	SessionID string `json:"sessionId"`
	Outcome   string `json:"outcome"`
}

type terminateBatchJSON struct {
	BatchID string                     `json:"batchId"`
	Results []terminateBatchResultJSON `json:"results"`
}

// handleTerminateBatch serves POST /sessions/terminate (ADR-0224): up to 50 sessions, one reason, one
// outcome each. Who asks, and with which roles, is the token's: a body that says it is refused.
func (g *GatewayServer) handleTerminateBatch(w http.ResponseWriter, r *http.Request, id identity) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	// One token before anything is read, the others once the size of the batch is known.
	if !g.admitSessionAction(w, id) {
		return
	}
	var req struct {
		SessionIDs []string `json:"sessionIds"`
		Reason     string   `json:"reason"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxTerminateBatchBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil || dec.Decode(new(any)) != io.EOF ||
		len(req.SessionIDs) == 0 || len(req.SessionIDs) > maxTerminateBatch {
		http.Error(w, "sessionIds (1 to 50 sessions) and reason, and nothing else, are required", http.StatusBadRequest)
		return
	}
	// Never more than the bucket holds: a strict setting slows batches down, it does not forbid them.
	cost := min((len(req.SessionIDs)+terminateBatchPerToken-1)/terminateBatchPerToken, g.actionLimiter.Capacity())
	if rest := cost - 1; rest > 0 {
		if d := g.actionLimiter.TakeN(id.UserID, rest); !d.Allowed {
			d.RetryAfter += g.actionLimiter.Refill() // the same batch pays its first token again
			refuseFromBudget(w, id, g.actionLimiter, "session actions", d)
			return
		}
	}

	// The Broker finishes the batch even if the client goes away: so does what is left to do here.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), terminateBatchTimeout)
	defer cancel()
	body, _ := json.Marshal(map[string]any{"sessionIds": req.SessionIDs, "reason": req.Reason, "callerId": id.UserID, "actorRoles": id.Roles})
	upstream, err := http.NewRequestWithContext(ctx, http.MethodPost, g.sessionBrokerURL+"/sessions/terminate", bytes.NewReader(body))
	if err != nil {
		internalError(w, err)
		return
	}
	upstream.Header.Set("Content-Type", "application/json")
	resp, err := g.httpClient.Do(upstream)
	if err != nil {
		http.Error(w, "upstream unavailable", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	if rejectUpstreamError(w, resp) {
		return
	}
	var out terminateBatchJSON
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&out); err != nil || !answersBatch(out, req.SessionIDs) {
		log.Printf("api-gateway: the Broker's answer to a batch of terminations is out of shape")
		http.Error(w, "upstream unavailable", http.StatusBadGateway)
		return
	}
	g.revokeBatchWebTerminals(r.Context(), out.Results)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(out)
}

// answersBatch: one known outcome for each session asked, in the order asked.
func answersBatch(out terminateBatchJSON, ids []string) bool {
	if out.BatchID == "" || len(out.Results) != len(ids) {
		return false
	}
	for i, res := range out.Results {
		if res.SessionID != ids[i] || !brokerOutcome(res.Outcome) {
			return false
		}
	}
	return true
}

// revokeBatchWebTerminals revokes the web terminals of the sessions the Broker ended, and marks
// those it could not: they are never said to be terminated (ADR-0224 §4).
func (g *GatewayServer) revokeBatchWebTerminals(ctx context.Context, results []terminateBatchResultJSON) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), webTerminalBatchTimeout)
	defer cancel()
	slots := make(chan struct{}, webTerminalRevocations)
	var wg sync.WaitGroup
	for i := range results {
		if results[i].Outcome != outcomeTerminated {
			continue
		}
		wg.Add(1)
		go func(res *terminateBatchResultJSON) {
			defer wg.Done()
			slots <- struct{}{}
			defer func() { <-slots }()
			if !g.revokeWebTerminals(ctx, res.SessionID) {
				res.Outcome = outcomeRevocationPending
			}
		}(&results[i])
	}
	wg.Wait()
}

// revokeWebTerminals revokes the web terminals of a session the Broker ended, at every Gateway. If
// the shared store cannot be told, those of this Gateway are closed and the answer is false. The
// cookie and the unspent tickets of its screen or workbench go with them, under the same rule.
func (g *GatewayServer) revokeWebTerminals(ctx context.Context, sessionID string) bool {
	revoked := true
	for _, store := range []gatewayinfra.ScreenAttachStore{g.screenAttaches, g.workbenchAttaches} {
		if err := store.RevokeSession(ctx, sessionID); err != nil {
			log.Printf("api-gateway: Broker terminated a session but the revocation of its screen or workbench attachments failed")
			revoked = false
		}
	}
	if g.sshTerminalSessions == nil {
		if g.sshTerminalRelays != nil {
			g.sshTerminalRelays.RevokeAll(sessionID)
		}
		log.Printf("api-gateway: session termination succeeded at Broker but shared SSH terminal revocation is unavailable")
		return false
	}
	generation, err := g.sshTerminalSessions.RevokeSession(ctx, sessionID)
	if err != nil {
		if g.sshTerminalRelays != nil {
			g.sshTerminalRelays.RevokeAll(sessionID)
		}
		log.Printf("api-gateway: Broker terminated a session but shared SSH terminal revocation failed")
		return false
	}
	if g.sshTerminalRelays != nil {
		g.sshTerminalRelays.RevokeSession(sessionID, generation)
	}
	return revoked
}
