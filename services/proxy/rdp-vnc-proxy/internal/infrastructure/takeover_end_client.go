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

type takeoverEndedRequest struct {
	SessionID  string `json:"session_id"`
	RequestID  string `json:"request_id"`
	LeaseID    string `json:"lease_id"`
	ReasonCode string `json:"reason_code"`
}

// TakeoverEndHTTPClient reports proxy-confirmed terminal facts to the Broker over mTLS. It never
// reports client-supplied duration; the Broker derives all timestamps from its own clock.
type TakeoverEndHTTPClient struct {
	BaseURL string
	Client  *http.Client
}

func (c *TakeoverEndHTTPClient) ReportTakeoverEnded(ctx context.Context, sessionID, requestID, leaseID, reasonCode string) error {
	if ctx == nil || c == nil || c.Client == nil || strings.TrimSpace(c.BaseURL) == "" || sessionID == "" || requestID == "" || leaseID == "" || !validTakeoverLeaseID(leaseID) {
		return errors.New("invalid takeover termination report")
	}
	switch reasonCode {
	case "lease_expired", "admin_attach_timeout", "admin_disconnected", "proxy_lost", "audit_unavailable", "recording_unavailable", "policy_revoked", "session_ended", "session_revoked":
	default:
		return errors.New("invalid takeover termination reason")
	}
	payload, err := json.Marshal(takeoverEndedRequest{SessionID: sessionID, RequestID: requestID, LeaseID: leaseID, ReasonCode: reasonCode})
	if err != nil {
		return errors.New("takeover termination report encoding failed")
	}
	var lastErr error
	for attempt := 0; attempt < 4; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(c.BaseURL, "/")+"/internal/v1/takeover-ended", bytes.NewReader(payload))
		if err != nil {
			return errors.New("takeover termination report request failed")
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
				return errors.New("Session Broker rejected takeover termination report")
			}
			lastErr = errors.New("Session Broker did not acknowledge takeover termination report")
		} else {
			lastErr = errors.New("Session Broker unavailable for takeover termination report")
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
