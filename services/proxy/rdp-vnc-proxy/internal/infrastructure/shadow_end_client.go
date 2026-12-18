package infrastructure

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
)

type shadowEndedRequest struct {
	SessionID  string `json:"session_id"`
	RequestID  string `json:"request_id"`
	ReasonCode string `json:"reason_code"`
}

// ShadowEndHTTPClient reports only the fact that the observer stream closed. It never
// reports elapsed time; the Broker derives it from its own clock and persists the audit
// obligation in the same PostgreSQL transaction as the state transition.
type ShadowEndHTTPClient struct {
	BaseURL string
	Client  *http.Client
}

func (c *ShadowEndHTTPClient) ReportShadowEnded(ctx context.Context, sessionID, requestID, reasonCode string) error {
	if ctx == nil || c == nil || c.Client == nil || strings.TrimSpace(c.BaseURL) == "" || sessionID == "" || requestID == "" || (reasonCode != "observer_closed" && reasonCode != "lease_expired") {
		return errors.New("invalid Shadow closure report")
	}
	payload, err := json.Marshal(shadowEndedRequest{SessionID: sessionID, RequestID: requestID, ReasonCode: reasonCode})
	if err != nil {
		return errors.New("Shadow closure report encoding failed")
	}
	var lastErr error
	for attempt := 0; attempt < 4; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(c.BaseURL, "/")+"/internal/v1/shadow-ended", bytes.NewReader(payload))
		if err != nil {
			return errors.New("Shadow closure report request failed")
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Cache-Control", "no-store")
		resp, err := c.Client.Do(req)
		if err == nil {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1024))
			_ = resp.Body.Close()
			if resp.StatusCode >= 200 && resp.StatusCode < 300 {
				return nil
			}
			if resp.StatusCode >= 400 && resp.StatusCode < 500 {
				return errors.New("Session Broker rejected Shadow closure report")
			}
			lastErr = errors.New("Session Broker did not acknowledge Shadow closure report")
		} else {
			lastErr = errors.New("Session Broker unavailable for Shadow closure report")
		}
		if attempt < 3 {
			timer := time.NewTimer(time.Duration(100*(1<<attempt)) * time.Millisecond)
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-timer.C:
			}
		}
	}
	return lastErr
}
