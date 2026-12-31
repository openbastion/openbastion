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
)

// RecorderClient records the lines of shells with the Command Recorder: RecordBatch returns once they
// are stored, and the tap holds the operator's Enter until then.
type RecorderClient struct {
	BaseURL string
	Client  *http.Client
}

type wireEntry struct {
	SessionID string    `json:"session_id"`
	At        time.Time `json:"ts"`
	Command   string    `json:"command"`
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

// RecordBatch is RecordSequencedBatch, for who has no use of the ranks.
func (c *RecorderClient) RecordBatch(ctx context.Context, entries []proxycore.CommandEntry) error {
	_, err := c.RecordSequencedBatch(ctx, entries)
	return err
}

// RecordSequencedBatch sends entries, and once more, under the same request id so that they are recorded once
// (ADR-0245), when nothing left or the recorder did not confirm them. It returns the rank of the last entry of each
// session, by which the review of a command names it (ADR-0228 § 8).
func (c *RecorderClient) RecordSequencedBatch(ctx context.Context, entries []proxycore.CommandEntry) (map[string]int64, error) {
	wire := make([]wireEntry, 0, len(entries))
	for _, e := range entries {
		wire = append(wire, wireEntry{SessionID: e.SessionID, At: e.Timestamp, Command: e.Command})
	}
	body, err := json.Marshal(recordRequest{Entries: wire, RequestID: proxycore.NewRequestID()})
	if err != nil {
		return nil, err
	}
	for attempt := 1; ; attempt++ {
		last, notStored, err := c.send(ctx, body)
		if err == nil || !notStored || attempt == recordAttempts {
			return last, err
		}
		select {
		case <-time.After(recordBackoff):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// commandEntriesAck gives the rank of the last entry written for each session of the batch.
type commandEntriesAck struct {
	LastSequences map[string]int64 `json:"last_sequences"`
}

func (c *RecorderClient) send(ctx context.Context, body []byte) (last map[string]int64, notStored bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, recordTimeout)
	defer cancel()
	resp, err := post(ctx, c.Client, c.BaseURL+"/recorder/v1/command-entries", body)
	if err != nil {
		// Only a connection that was never made is sent again: an earlier recorder knows no request id.
		var op *net.OpError
		return nil, errors.As(err, &op) && op.Op == "dial", err
	}
	defer resp.Body.Close()
	message, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	if resp.StatusCode == http.StatusAccepted {
		var ranks commandEntriesAck
		_ = json.Unmarshal(message, &ranks) // recorded all the same: a line without a rank is not reviewed
		return ranks.LastSequences, false, nil
	}
	return nil, resp.StatusCode == http.StatusInternalServerError || resp.StatusCode == http.StatusServiceUnavailable,
		fmt.Errorf("command-recorder: status %d: %s", resp.StatusCode, bytes.TrimSpace(message[:min(len(message), 256)]))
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

var _ interface {
	proxycore.BatchRecorder
	proxycore.SequencedRecorder
} = (*RecorderClient)(nil)
