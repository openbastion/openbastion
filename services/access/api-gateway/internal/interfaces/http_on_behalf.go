package interfaces

import (
	"encoding/json"
	"io"
	"net/http"
)

// maxOnBehalfBytes bounds the body: six short fields, each bounded again by the Broker.
const maxOnBehalfBytes = 8 << 10

// onBehalfRequest is the whole body of POST /sessions/on-behalf (ADR-0207 §4).
type onBehalfRequest struct {
	TargetAccountID string `json:"targetAccountId"`
	Protocol        string `json:"protocol"`
	OnBehalfOf      string `json:"onBehalfOf"`
	Justification   string `json:"justification"`
	Ticket          string `json:"ticket"`
	DurationMinutes *int   `json:"durationMinutes,omitempty"` // absent: the contract's default
}

// handleOnBehalf serves POST /sessions/on-behalf (ADR-0207): an administrator opens a session for
// somebody else, who alone will use it. Who asks, and with which roles, is the token's: a body that
// says it, or anything else, is refused rather than overwritten. It is charged as POST /sessions is.
func (g *GatewayServer) handleOnBehalf(w http.ResponseWriter, r *http.Request, id identity) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !g.admitSessionRequest(w, id) {
		return
	}
	var req onBehalfRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxOnBehalfBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil || dec.Decode(new(any)) != io.EOF {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"code":"invalid_request","message":"targetAccountId, protocol, onBehalfOf, justification, ticket and durationMinutes, and nothing else, are accepted"}`)
		return
	}
	g.forwardJSON(w, r.Context(), http.MethodPost, g.sessionBrokerURL+"/sessions/on-behalf", struct {
		onBehalfRequest
		RequestedBy string   `json:"requestedBy"`
		ActorRoles  []string `json:"actorRoles"`
	}{req, id.UserID, id.Roles})
}
