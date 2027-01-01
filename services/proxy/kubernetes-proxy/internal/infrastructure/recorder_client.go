package infrastructure

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/openbastion/openbastion/pkg/proxycore"
)

// RecorderClient records the lines of shells with the Command Recorder: RecordBatch returns once they
// are stored, and the tap holds the operator's Enter until then.
type RecorderClient struct {
	BaseURL string
	Client  *http.Client
	Wait    time.Duration // of RecordPatiently; zero means proxycore.RecordingWait

	requestIDs proxycore.RequestIDSupport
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

// RecordBatch is RecordSequencedBatch, for who has no use of the ranks.
func (c *RecorderClient) RecordBatch(ctx context.Context, entries []proxycore.CommandEntry) error {
	_, err := c.RecordSequencedBatch(ctx, entries)
	return err
}

// RecordSequencedBatch sends entries, and once more, under the same request id so that they are recorded once
// (ADR-0245), when nothing left or the recorder did not confirm them. It returns the rank of the last entry of each
// session, by which the review of a command names it (ADR-0228 § 8).
func (c *RecorderClient) RecordSequencedBatch(ctx context.Context, entries []proxycore.CommandEntry) (map[string]int64, error) {
	return c.record(ctx, entries, proxycore.RecordRetry{})
}

// RecordPatiently goes on for longer, for a line that its operator can give up (ADR-0245), if the recorder
// knows request ids.
func (c *RecorderClient) RecordPatiently(ctx context.Context, entries []proxycore.CommandEntry) (map[string]int64, error) {
	wait := c.Wait
	if wait <= 0 {
		wait = proxycore.RecordingWait
	}
	return c.record(ctx, entries, proxycore.RecordRetry{Wait: wait, KnowsIDs: c.knowsRequestIDs})
}

// knowsRequestIDs asks the recorder; one that does not answer is taken at its last word.
func (c *RecorderClient) knowsRequestIDs(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	_ = c.Ready(ctx) // not ready is why it is asked: only what it knows matters
	return c.requestIDs.Known()
}

func (c *RecorderClient) record(ctx context.Context, entries []proxycore.CommandEntry, retry proxycore.RecordRetry) (map[string]int64, error) {
	wire := make([]wireEntry, 0, len(entries))
	for _, e := range entries {
		wire = append(wire, wireEntry{SessionID: e.SessionID, At: e.Timestamp, Command: e.Command})
	}
	body, err := json.Marshal(recordRequest{Entries: wire, RequestID: proxycore.NewRequestID()})
	if err != nil {
		return nil, err
	}
	return retry.Do(ctx, func(ctx context.Context) (map[string]int64, error) { return c.send(ctx, body) })
}

// commandEntriesAck gives the rank of the last entry written for each session of the batch.
type commandEntriesAck struct {
	LastSequences map[string]int64 `json:"last_sequences"`
}

func (c *RecorderClient) send(ctx context.Context, body []byte) (map[string]int64, error) {
	resp, err := post(ctx, c.Client, c.BaseURL+"/recorder/v1/command-entries", body)
	if err != nil {
		return nil, proxycore.RecordNotAnswered(err)
	}
	defer resp.Body.Close()
	message, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<10))
	if resp.StatusCode != http.StatusAccepted {
		return nil, proxycore.RecordNotAccepted(resp.StatusCode, bytes.TrimSpace(message[:min(len(message), 256)]))
	}
	var ranks commandEntriesAck
	_ = json.Unmarshal(message, &ranks) // recorded all the same: a line without a rank is not reviewed
	return ranks.LastSequences, nil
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

var _ interface {
	proxycore.BatchRecorder
	proxycore.SequencedRecorder
	proxycore.PatientRecorder
} = (*RecorderClient)(nil)
