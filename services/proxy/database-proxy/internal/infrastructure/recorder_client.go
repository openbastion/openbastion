package infrastructure

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"

	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/application"
)

// RecorderClient records the entries of database sessions with the Command Recorder. Record returns
// once an entry is stored.
type RecorderClient struct {
	BaseURL string
	Client  *http.Client
}

type wireOutcome struct {
	State      string `json:"state"`
	DurationMS int64  `json:"duration_ms"`
	Rows       int64  `json:"rows"`
	Code       string `json:"code,omitempty"`
}

type wireEntry struct {
	SessionID string       `json:"session_id"`
	At        time.Time    `json:"ts"`
	Command   string       `json:"command"`
	Kind      string       `json:"kind"`
	Statement int64        `json:"statement"`
	Outcome   *wireOutcome `json:"outcome,omitempty"`
}

// recordRequest is a batch, and the id it keeps from one attempt to the next (ADR-0245).
type recordRequest struct {
	Entries   []wireEntry `json:"entries"`
	RequestID string      `json:"request_id"`
}

const (
	recordAttempts = 2
	recordBackoff  = 100 * time.Millisecond
	recordTimeout  = 3 * time.Second
)

// Record sends entry, and once more, under the same request id so that it is recorded once (ADR-0245),
// when nothing left or the recorder did not confirm it.
func (c *RecorderClient) Record(ctx context.Context, entry application.Entry) error {
	wire := wireEntry{SessionID: entry.SessionID, At: entry.At, Command: entry.Statement, Kind: "statement", Statement: entry.Number}
	if entry.Outcome != nil {
		wire.Kind = "outcome"
		wire.Outcome = &wireOutcome{State: entry.Outcome.State, DurationMS: entry.Outcome.Took.Milliseconds(), Rows: entry.Outcome.Rows, Code: entry.Outcome.Code}
	}
	body, err := json.Marshal(recordRequest{Entries: []wireEntry{wire}, RequestID: proxycore.NewRequestID()})
	if err != nil {
		return err
	}
	for attempt := 1; ; attempt++ {
		notStored, err := c.send(ctx, body)
		if err == nil || !notStored || attempt == recordAttempts {
			return err
		}
		select {
		case <-time.After(recordBackoff):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func (c *RecorderClient) send(ctx context.Context, body []byte) (notStored bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, recordTimeout)
	defer cancel()
	resp, err := post(ctx, c.Client, c.BaseURL+"/recorder/v1/command-entries", body)
	if err != nil {
		// Only a connection that was never made is sent again: an earlier recorder knows no request id.
		var op *net.OpError
		return errors.As(err, &op) && op.Op == "dial", err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusAccepted {
		return false, nil
	}
	message, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
	return resp.StatusCode == http.StatusInternalServerError || resp.StatusCode == http.StatusServiceUnavailable,
		fmt.Errorf("command-recorder: status %d: %s", resp.StatusCode, bytes.TrimSpace(message))
}

// Ready implements proxycore.RecordingGate.
func (c *RecorderClient) Ready(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.BaseURL+"/readyz", nil)
	if err != nil {
		return err
	}
	client := c.Client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("command-recorder not ready: status %d", resp.StatusCode)
	}
	return nil
}

// RecordBatch exists for proxycore.RecordingConfig, which refuses every session without an
// acknowledging recorder. A database session records typed entries only, through Record.
func (c *RecorderClient) RecordBatch(context.Context, []proxycore.CommandEntry) error {
	return errors.New("a database session records no line of a shell")
}

var _ proxycore.BatchRecorder = (*RecorderClient)(nil)
