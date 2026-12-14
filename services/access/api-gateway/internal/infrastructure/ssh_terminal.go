package infrastructure

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"strings"

	"github.com/coder/websocket"
	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/pkg/terminalstream"
)

// ErrSSHTerminalDialInvalid is deliberately generic: callers must not log or
// return the proxy ticket or endpoint while reporting a failed attachment.
var ErrSSHTerminalDialInvalid = fmt.Errorf("SSH terminal proxy attach is unavailable")

// SSHTerminalWebSocketDialer opens the private Gateway-to-SSH-Proxy channel.
// It is intentionally separate from ScreenWebSocketDialer: the peer identity,
// path and WebSocket subprotocol are different security boundaries (ADR-0201).
type SSHTerminalWebSocketDialer struct{ Runtime *mtls.Runtime }

func (d *SSHTerminalWebSocketDialer) Dial(ctx context.Context, endpoint, ticket string) (*websocket.Conn, error) {
	if d == nil || d.Runtime == nil || ticket == "" {
		return nil, ErrSSHTerminalDialInvalid
	}
	host, _, err := net.SplitHostPort(endpoint)
	if err != nil || host == "" || strings.ContainsAny(endpoint, "/?#@") {
		return nil, ErrSSHTerminalDialInvalid
	}
	scheme := "https"
	if !d.Runtime.Enabled() {
		scheme = "http"
	}
	base := scheme + "://" + endpoint
	u, err := url.Parse(base)
	if err != nil || u.Host != endpoint || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, ErrSSHTerminalDialInvalid
	}
	client, err := d.Runtime.Client(mtls.Peer{URL: base, Service: mtls.SSHProxy})
	if err != nil {
		return nil, ErrSSHTerminalDialInvalid
	}
	headers := make(http.Header)
	headers.Set("Authorization", "Bearer "+ticket)
	conn, _, err := websocket.Dial(ctx, base+"/internal/v1/terminal", &websocket.DialOptions{
		HTTPClient:   client,
		HTTPHeader:   headers,
		Subprotocols: []string{terminalstream.ProxySubprotocol},
	})
	if err != nil {
		return nil, ErrSSHTerminalDialInvalid
	}
	conn.SetReadLimit(terminalstream.MaxFrameBytes)
	return conn, nil
}
