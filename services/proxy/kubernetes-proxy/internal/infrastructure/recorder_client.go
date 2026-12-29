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

const (
	recordAttempts = 2
	recordBackoff  = 100 * time.Millisecond
	recordTimeout  = 3 * time.Second
)

// RecordBatch sends entries, and once more when the recorder provably did not store them: it appends, so
// what is sent twice would be recorded twice.
func (c *RecorderClient) RecordBatch(ctx context.Context, entries []proxycore.CommandEntry) error {
	wire := make([]wireEntry, 0, len(entries))
	for _, e := range entries {
		wire = append(wire, wireEntry{SessionID: e.SessionID, At: e.Timestamp, Command: e.Command})
	}
	body, err := json.Marshal(map[string]any{"entries": wire})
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
		// Only a connection that was never made says that nothing left.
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

var _ proxycore.BatchRecorder = (*RecorderClient)(nil)
