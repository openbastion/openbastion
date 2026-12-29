package infrastructure

import (
	"context"
	"fmt"
	"net/http"

	"github.com/coder/websocket"
	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/pkg/sftpstream"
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
	return d.DialChannel(ctx, endpoint, ticket, "terminal")
}

// DialChannel selects a distinct private endpoint and subprotocol for each
// browser channel, and the only service that may answer at it. A terminal ticket cannot be used to
// attach SFTP, nor be sent to the proxy of another protocol.
func (d *SSHTerminalWebSocketDialer) DialChannel(ctx context.Context, endpoint, ticket, channel string) (*websocket.Conn, error) {
	if d == nil || d.Runtime == nil || ticket == "" {
		return nil, ErrSSHTerminalDialInvalid
	}
	service, path, subprotocol, readLimit := mtls.SSHProxy, "", "", int64(0)
	switch channel {
	case "terminal":
		path, subprotocol, readLimit = "/internal/v1/terminal", terminalstream.ProxySubprotocol, terminalstream.MaxFrameBytes
	case KubernetesAttachChannel:
		service, path, subprotocol, readLimit = mtls.KubernetesProxy, "/internal/v1/terminal", terminalstream.KubernetesProxySubprotocol, terminalstream.MaxFrameBytes
	case "sftp":
		path, subprotocol, readLimit = "/internal/v1/sftp", sftpstream.ProxySubprotocol, sftpstream.MaxFrameBytes
	default:
		return nil, ErrSSHTerminalDialInvalid
	}
	proxy, err := d.Runtime.UpstreamAt(service, endpoint)
	if err != nil {
		return nil, ErrSSHTerminalDialInvalid
	}
	headers := make(http.Header)
	headers.Set("Authorization", "Bearer "+ticket)
	conn, _, err := websocket.Dial(ctx, proxy.BaseURL+path, &websocket.DialOptions{
		HTTPClient: proxy.Client, HTTPHeader: headers, Subprotocols: []string{subprotocol},
	})
	if err != nil {
		return nil, ErrSSHTerminalDialInvalid
	}
	conn.SetReadLimit(readLimit)
	return conn, nil
}
