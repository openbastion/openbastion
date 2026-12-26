package interfaces

// The review of SSH command lines (ADR-0228 § 8; docs/architecture/command-review-contracts.md). The
// Session Broker says which lines the caller may decide of, and takes the decision; the Command
// Recorder has the lines. The caller is the user of the verified token, never what a client says,
// and where a line is recorded comes from the Broker, never from the client.

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	neturl "net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const maxCommandReviewAnswer = 1 << 20 // 64 lines of 8 KiB, escaped

var commandReviewIDPattern = regexp.MustCompile(`^[0-9a-f]{32}$`)

// commandReviewJSON is a review as a client reads it.
type commandReviewJSON struct {
	ID          string    `json:"id"`
	SessionID   string    `json:"sessionId"`
	AccountID   string    `json:"accountId"`
	RequesterID string    `json:"requesterId"`
	InitiatorID string    `json:"initiatorId,omitempty"`
	Rule        int       `json:"rule"`
	Program     string    `json:"program"`
	Status      string    `json:"status"`
	CreatedAt   time.Time `json:"createdAt"`
	ExpiresAt   time.Time `json:"expiresAt"`
	Revision    uint64    `json:"revision"`
	// Lines is what waits, as it was typed; only when one review is read.
	Lines []string `json:"lines,omitempty"`
}

// brokerCommandReviewJSON also says where the lines are recorded.
type brokerCommandReviewJSON struct {
	commandReviewJSON
	FirstSequence int64 `json:"firstSequence"`
	LastSequence  int64 `json:"lastSequence"`
}

type commandReviewListJSON struct {
	Items      []commandReviewJSON `json:"items"`
	Page       int                 `json:"page"`
	PageSize   int                 `json:"pageSize"`
	TotalItems int                 `json:"totalItems"`
	Truncated  bool                `json:"truncated"`
}

func (g *GatewayServer) handleCommandReviews(w http.ResponseWriter, r *http.Request, id identity) {
	q := neturl.Values{"callerId": {id.UserID}}
	for _, key := range []string{"page", "pageSize"} {
		if v := r.URL.Query().Get(key); v != "" {
			q.Set(key, v)
		}
	}
	var list commandReviewListJSON
	if g.askCommandReview(w, r, http.MethodGet, g.sessionBrokerURL+"/command-reviews?"+q.Encode(), nil, &list) {
		if list.Items == nil {
			list.Items = []commandReviewJSON{}
		}
		answerCommandReview(w, list)
	}
}

// handleCommandReview gives one review and its lines. Without the lines there is no answer: nobody
// approves what they cannot read.
func (g *GatewayServer) handleCommandReview(w http.ResponseWriter, r *http.Request, id identity) {
	path, ok := commandReviewPath(w, r)
	if !ok {
		return
	}
	var review brokerCommandReviewJSON
	if !g.askCommandReview(w, r, http.MethodGet, g.sessionBrokerURL+path+"?"+neturl.Values{"callerId": {id.UserID}}.Encode(), nil, &review) {
		return
	}
	if review.SessionID == "" || review.AccountID == "" || review.FirstSequence < 1 || review.LastSequence < review.FirstSequence {
		http.Error(w, "upstream unavailable", http.StatusBadGateway)
		return
	}
	q := neturl.Values{"first": {strconv.FormatInt(review.FirstSequence, 10)}, "last": {strconv.FormatInt(review.LastSequence, 10)},
		"accountId": {review.AccountID}, "callerId": {id.UserID}, "actorRoles": {strings.Join(id.Roles, ",")}}
	var recorded struct {
		Lines []string `json:"lines"`
	}
	if !g.askCommandReview(w, r, http.MethodGet, g.commandRecorderURL+"/recorder/v1/sessions/"+neturl.PathEscape(review.SessionID)+"/reviewed-lines?"+q.Encode(), nil, &recorded) {
		return
	}
	if int64(len(recorded.Lines)) != review.LastSequence-review.FirstSequence+1 {
		http.Error(w, "upstream unavailable", http.StatusBadGateway)
		return
	}
	review.Lines = recorded.Lines
	answerCommandReview(w, review.commandReviewJSON)
}

// decideCommandReview takes a decision on the review as the caller read it, at its revision.
func (g *GatewayServer) decideCommandReview(decision string) func(http.ResponseWriter, *http.Request, identity) {
	return func(w http.ResponseWriter, r *http.Request, id identity) {
		path, ok := commandReviewPath(w, r)
		// A refused decision is an audit event: charged first (ADR-0014).
		if !ok || !g.admitSessionAction(w, id) {
			return
		}
		var body struct {
			Revision uint64 `json:"revision"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10))
		dec.DisallowUnknownFields()
		if dec.Decode(&body) != nil || body.Revision == 0 || dec.Decode(new(any)) != io.EOF {
			http.Error(w, "invalid decision", http.StatusBadRequest)
			return
		}
		var review commandReviewJSON
		if g.askCommandReview(w, r, http.MethodPost, g.sessionBrokerURL+path+"/"+decision, map[string]any{"decidedBy": id.UserID, "revision": body.Revision}, &review) {
			answerCommandReview(w, review)
		}
	}
}

func commandReviewPath(w http.ResponseWriter, r *http.Request) (string, bool) {
	id := r.PathValue("reviewId")
	if !commandReviewIDPattern.MatchString(id) {
		http.Error(w, "command review not found", http.StatusNotFound)
		return "", false
	}
	return "/command-reviews/" + id, true
}

// askCommandReview reads one answer of an internal service into out. When it says no, or nothing that
// can be read, the client is answered and the result is false.
func (g *GatewayServer) askCommandReview(w http.ResponseWriter, r *http.Request, method, url string, body, out any) bool {
	var payload io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			internalError(w, err)
			return false
		}
		payload = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(r.Context(), method, url, payload)
	if err != nil {
		internalError(w, err)
		return false
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := g.httpClient.Do(req)
	if err != nil {
		http.Error(w, "upstream unavailable", http.StatusBadGateway)
		return false
	}
	defer resp.Body.Close()
	w.Header().Set("Cache-Control", "no-store")
	if rejectUpstreamError(w, resp) {
		return false
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, maxCommandReviewAnswer)).Decode(out) != nil {
		http.Error(w, "upstream unavailable", http.StatusBadGateway)
		return false
	}
	return true
}

func answerCommandReview(w http.ResponseWriter, body any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(body)
}
