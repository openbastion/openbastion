package infrastructure

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	"github.com/openbastion/openbastion/services/proxy/ssh-proxy/internal/sshcodec"
)

// CommandReviewHTTPClient asks the Session Broker for the review of a command line (ADR-0228 (c);
// proto/access/v1/session_orchestration.proto, CommandReviews). It never sends the line.
type CommandReviewHTTPClient struct {
	BaseURL string
	Client  *http.Client // nil means http.DefaultClient
}

var _ sshcodec.CommandReviewer = (*CommandReviewHTTPClient)(nil)

type commandReviewRequest struct {
	ReviewID      string `json:"review_id"`
	SessionID     string `json:"session_id"`
	Rule          int    `json:"rule"`
	Program       string `json:"program"`
	PolicySHA256  string `json:"policy_sha256"`
	FirstSequence int64  `json:"first_sequence"`
	LastSequence  int64  `json:"last_sequence"`
}

type commandReviewStatus struct {
	Status string `json:"status"`
}

type commandReviewClaim struct {
	SessionID string `json:"session_id"`
}

type commandReviewCancel struct {
	SessionID  string `json:"session_id"`
	ReasonCode string `json:"reason_code"`
}

func (c *CommandReviewHTTPClient) RequestCommandReview(ctx context.Context, r sshcodec.CommandReview) error {
	var answer commandReviewStatus
	if err := c.post(ctx, "", http.StatusAccepted, commandReviewRequest{ReviewID: r.ID, SessionID: r.SessionID, Rule: r.Rule, Program: r.Program,
		PolicySHA256: r.PolicySHA256, FirstSequence: r.FirstSequence, LastSequence: r.LastSequence}, &answer); err != nil {
		return err
	}
	if answer.Status != sshcodec.ReviewPending {
		return fmt.Errorf("session-broker: a new command review is %q", answer.Status)
	}
	return nil
}

func (c *CommandReviewHTTPClient) ClaimCommandReview(ctx context.Context, reviewID, sessionID string) (string, error) {
	var answer commandReviewStatus
	err := c.post(ctx, "/"+reviewID+"/claim", http.StatusOK, commandReviewClaim{SessionID: sessionID}, &answer)
	return answer.Status, err
}

func (c *CommandReviewHTTPClient) CancelCommandReview(ctx context.Context, reviewID, sessionID, reason string) error {
	return c.post(ctx, "/"+reviewID+"/cancel", http.StatusNoContent, commandReviewCancel{SessionID: sessionID, ReasonCode: reason}, nil)
}

func (c *CommandReviewHTTPClient) post(ctx context.Context, path string, want int, body, answer any) error {
	payload, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/internal/v1/command-reviews"+path, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := orDefault(c.Client).Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != want {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
		err := fmt.Errorf("session-broker: status %d: %s", resp.StatusCode, bytes.TrimSpace(msg))
		if resp.StatusCode >= 400 && resp.StatusCode < 500 && resp.StatusCode != http.StatusRequestTimeout && resp.StatusCode != http.StatusTooManyRequests {
			return fmt.Errorf("%w: %w", sshcodec.ErrReviewRefused, err)
		}
		return err
	}
	if answer == nil {
		return nil
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 4<<10)).Decode(answer)
}
