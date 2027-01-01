package agentlink

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"

	"github.com/openbastion/openbastion/pkg/mtls"
)

func isEOF(err error) bool { return errors.Is(err, io.EOF) }

// TunnelPath and UpgradeProtocol are how a proxy asks Agent Control for a tunnel: an HTTP request whose
// connection, once accepted, is the tunnel.
const (
	TunnelPath      = "/agents/v1/tunnels"
	UpgradeProtocol = "openbastion-tunnel"
)

// TunnelRequest is the body of that request. All but the site and the address is for the audit: the agent
// is told none of it.
type TunnelRequest struct {
	Site    string `json:"site"`
	Address string `json:"address"` // host:port, as the account names it; the agent resolves it
	// SessionID is empty only for what the Vault does to an account outside of any session.
	SessionID string `json:"session_id,omitempty"`
	ActorID   string `json:"actor_id,omitempty"`
	AccountID string `json:"account_id,omitempty"`
	// Purpose is the Vault's, and only the Vault's; a proxy connects for its session.
	Purpose string `json:"purpose,omitempty"`
}

// What the Vault connects to a target for.
const (
	PurposeRotation        = "rotation"         // ADR-0037
	PurposeDatabaseAccount = "database_account" // ADR-0240
)

// ValidPurpose: a tunnel is for a session, or for an account when the Vault says what it does to it.
func (r TunnelRequest) ValidPurpose() bool {
	switch r.Purpose {
	case "":
		return r.SessionID != ""
	case PurposeRotation, PurposeDatabaseAccount:
		return r.AccountID != ""
	}
	return false
}

// For is what the tunnel is for, in a log.
func (r TunnelRequest) For() string {
	if r.SessionID == "" {
		return r.Purpose + " of account " + r.AccountID
	}
	return "session " + r.SessionID
}

// The codes of a tunnel that was not opened.
const (
	CodeInvalid           = "invalid_request"
	CodeUnknownSite       = "unknown_site"
	CodeSiteUnreachable   = "site_unreachable"
	CodeTargetRefused     = "target_refused"
	CodeTargetUnreachable = "target_unreachable"
	CodeUnavailable       = "unavailable" // the register or the audit does not answer: nothing was opened
)

// TunnelError is why a tunnel was not opened. Category is the agent's word on a refusal.
type TunnelError struct {
	Code     string `json:"code"`
	Category string `json:"category,omitempty"`
}

func (e *TunnelError) Error() string {
	if e.Category != "" {
		return "agentlink: " + e.Code + " (" + e.Category + ")"
	}
	return "agentlink: " + e.Code
}

// Dialer asks Agent Control for connections to the targets of a site.
type Dialer struct {
	Runtime *mtls.Runtime
	Address string // of Agent Control, internal
	Timeout time.Duration
}

// Dial is a connection to a target of a site, or why there is none: a *TunnelError when Agent Control
// said it. It never connects by another way.
func (d *Dialer) Dial(ctx context.Context, in TunnelRequest) (net.Conn, error) {
	timeout := d.Timeout
	if timeout <= 0 {
		timeout = ConnectTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	conn, err := d.Runtime.Dial(ctx, mtls.Peer{URL: d.Address, Service: mtls.AgentControl})
	if err != nil {
		return nil, fmt.Errorf("agentlink: Agent Control: %w", err)
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	tunnel, err := upgrade(conn, in)
	if err != nil {
		stop()
		_ = conn.Close()
		return nil, err
	}
	if !stop() {
		return nil, context.Cause(ctx)
	}
	return tunnel, nil
}

func upgrade(conn net.Conn, in TunnelRequest) (net.Conn, error) {
	body, err := json.Marshal(in)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequest(http.MethodPost, "https://"+mtls.AgentControl+TunnelPath, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", UpgradeProtocol)
	if err := req.Write(conn); err != nil {
		return nil, err
	}
	reader := bufio.NewReader(conn)
	resp, err := http.ReadResponse(reader, req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusSwitchingProtocols {
		defer resp.Body.Close()
		var refused TunnelError
		if json.NewDecoder(io.LimitReader(resp.Body, MaxMessage)).Decode(&refused) == nil && refused.Code != "" {
			return nil, &refused
		}
		return nil, fmt.Errorf("agentlink: Agent Control answered status %d", resp.StatusCode)
	}
	if resp.Header.Get("Upgrade") != UpgradeProtocol {
		return nil, errors.New("agentlink: Agent Control opened something else than a tunnel")
	}
	// A target that speaks first may already have been heard.
	return &tunnel{Conn: conn, reader: reader}, nil
}

type tunnel struct {
	net.Conn
	reader *bufio.Reader
}

func (t *tunnel) Read(p []byte) (int, error) { return t.reader.Read(p) }

// CloseWrite ends what is sent, and leaves what is received.
func (t *tunnel) CloseWrite() error {
	if c, ok := t.Conn.(interface{ CloseWrite() error }); ok {
		return c.CloseWrite()
	}
	return errors.New("agentlink: the connection cannot be closed one way")
}
