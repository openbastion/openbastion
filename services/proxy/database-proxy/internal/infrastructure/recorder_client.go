package infrastructure

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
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
	Wait    time.Duration // of Record; zero means proxycore.RecordingWait

	requestIDs proxycore.RequestIDSupport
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

// Record goes on for thirty seconds, under the same request id so that entry is recorded once (ADR-0245), if
// the recorder knows request ids. An earlier one is asked twice, and only when nothing left or it did not
// confirm.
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
	retry := proxycore.RecordRetry{Wait: cmp.Or(c.Wait, proxycore.RecordingWait), KnowsIDs: c.knowsRequestIDs}
	_, err = retry.Do(ctx, func(ctx context.Context) (map[string]int64, error) { return nil, c.send(ctx, body) })
	return err
}

// knowsRequestIDs asks the recorder; one that does not answer is taken at its last word.
func (c *RecorderClient) knowsRequestIDs(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	_ = c.Ready(ctx) // not ready is why it is asked: only what it knows matters
	return c.requestIDs.Known()
}

func (c *RecorderClient) send(ctx context.Context, body []byte) error {
	resp, err := post(ctx, c.Client, c.BaseURL+"/recorder/v1/command-entries", body)
	if err != nil {
		return proxycore.RecordNotAnswered(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusAccepted {
		return nil
	}
	message, _ := io.ReadAll(io.LimitReader(resp.Body, 256))
	return proxycore.RecordNotAccepted(resp.StatusCode, bytes.TrimSpace(message))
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
	c.requestIDs.Learn(resp.Header)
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
