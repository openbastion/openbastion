package cluster

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/openbastion/openbastion/pkg/terminalstream"
)

// The channels of an exec, each the first byte of a WebSocket message.
const (
	channelStdin  = 0
	channelStdout = 1
	channelStderr = 2
	channelStatus = 3
	channelResize = 4

	maxFrame     = 1 << 20
	maxInput     = 32 << 10
	writeTimeout = 5 * time.Second

	interrupt = 0x03 // Ctrl-C
	endOfFile = 0x04 // Ctrl-D
)

var errFrame = errors.New("kubernetes: the cluster sent a message that is not one of a shell")

// Shell is a shell open in a container. Its reads never carry the context of the session: a cancelled
// read closes the connection, and the shell must first be told to end (Stop).
type Shell struct {
	conn    *websocket.Conn
	rest    []byte
	over    sync.Once
	ended   chan struct{} // closed when nothing more comes from the cluster
	settled atomic.Bool   // the cluster said how the shell ended
}

// OpenShell runs the account's shell in its container, on a terminal.
func (c *Client) OpenShell(ctx context.Context) (*Shell, error) {
	query := url.Values{"command": c.target.Command, "container": {c.target.Container}, "stdin": {"true"}, "stdout": {"true"}, "tty": {"true"}}
	conn, resp, err := websocket.Dial(ctx, c.base+c.podPath()+"/exec?"+query.Encode(), &websocket.DialOptions{
		HTTPClient: c.http, HTTPHeader: c.header(), Subprotocols: []string{"v5.channel.k8s.io", "v4.channel.k8s.io"},
	})
	if err != nil {
		if resp != nil {
			return nil, statusRefusal(resp.StatusCode)
		}
		return nil, transportRefusal(err)
	}
	if !strings.HasSuffix(conn.Subprotocol(), ".channel.k8s.io") {
		_ = conn.CloseNow()
		return nil, &Refusal{Code: CodeAnswer, Detail: "no protocol of exec"}
	}
	conn.SetReadLimit(maxFrame)
	return &Shell{conn: conn, ended: make(chan struct{})}, nil
}

// readFrame gives the output of a message, or says that it is how the shell ended: end when nothing of it
// runs any more, and err when it did not end by itself.
func readFrame(kind websocket.MessageType, data []byte) (output []byte, end bool, err error) {
	if kind != websocket.MessageBinary || len(data) == 0 {
		return nil, false, errFrame
	}
	switch data[0] {
	case channelStdout, channelStderr:
		return data[1:], false, nil
	case channelStatus:
		var status struct{ Status, Reason, Message string }
		switch err := json.Unmarshal(data[1:], &status); {
		case err != nil || status.Status != "Success" && status.Status != "Failure":
			return nil, false, errFrame
		case status.Status == "Success" || status.Reason == "NonZeroExitCode":
			return nil, true, nil
		// The words of runc. Another runtime says it otherwise: the shell is then not known to have ended.
		case strings.Contains(status.Message, "unable to start container process"):
			return nil, true, &Refusal{Code: CodeShell}
		}
		return nil, false, &Refusal{Code: CodeShell, Detail: "the cluster lost the shell"}
	}
	return nil, false, errFrame
}

// Read gives what the shell writes, and io.EOF once the cluster said how it ended. One goroutine reads.
func (s *Shell) Read(p []byte) (int, error) {
	for len(s.rest) == 0 {
		kind, data, err := s.conn.Read(context.Background())
		var end bool
		if err == nil {
			s.rest, end, err = readFrame(kind, data)
		}
		if end {
			s.settled.Store(true)
			if err == nil {
				err = io.EOF
			}
		}
		if err != nil {
			s.over.Do(func() { close(s.ended) })
			return 0, err
		}
	}
	n := copy(p, s.rest)
	s.rest = s.rest[n:]
	return n, nil
}

// Write types p.
func (s *Shell) Write(p []byte) (int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), writeTimeout)
	defer cancel()
	for written := 0; ; {
		n := min(len(p)-written, maxInput)
		if n == 0 {
			return written, nil
		}
		if err := s.send(ctx, channelStdin, p[written:written+n]); err != nil {
			return written, err
		}
		written += n
	}
}

// Resize gives the shell the size of the operator's terminal.
func (s *Shell) Resize(size terminalstream.Resize) error {
	data, err := json.Marshal(struct{ Width, Height int }{size.Cols, size.Rows})
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), writeTimeout)
	defer cancel()
	return s.send(ctx, channelResize, data)
}

func (s *Shell) send(ctx context.Context, channel byte, data []byte) error {
	return s.conn.Write(ctx, websocket.MessageBinary, append([]byte{channel}, data...))
}

// Stop asks the shell to end, and closes the connection within wait. It says whether the cluster
// confirmed the end: if not, a program may still run (ADR-0238 §14). Another goroutine must be in Read
// until it fails.
func (s *Shell) Stop(wait time.Duration) (ended bool) {
	ctx, cancel := context.WithTimeout(context.Background(), wait)
	defer cancel()
	// Again and again: the program that Ctrl-C ends may have read the Ctrl-D meant for its shell.
	again := time.NewTicker(200 * time.Millisecond)
	defer again.Stop()
	for running := true; running; {
		select {
		case <-s.ended:
			running = false
			continue
		default:
		}
		_ = s.send(ctx, channelStdin, []byte{interrupt})
		_ = s.send(ctx, channelStdin, []byte{endOfFile})
		select {
		case <-s.ended:
			running = false
		case <-ctx.Done():
			running = false
		case <-again.C:
		}
	}
	_ = s.conn.CloseNow()
	return s.settled.Load()
}
