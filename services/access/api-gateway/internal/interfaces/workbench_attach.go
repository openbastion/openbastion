package interfaces

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	neturl "net/url"
	"slices"
	"time"

	"github.com/coder/websocket"
	"github.com/openbastion/openbastion/pkg/workbench"
	gatewayinfra "github.com/openbastion/openbastion/services/access/api-gateway/internal/infrastructure"
)

// The database workbench (ADR-0237). The Gateway relays messages between the browser and the Database
// Proxy: it reads each request as strictly as the proxy does, and keeps neither statements nor results.

const (
	workbenchChannel      = "workbench"
	workbenchPing         = 30 * time.Second
	workbenchPingTimeout  = 10 * time.Second
	workbenchWriteTimeout = 15 * time.Second
)

// WithWorkbench wires the channel to the Database Proxy.
func (g *GatewayServer) WithWorkbench(d interface {
	Dial(context.Context, string, string) (*websocket.Conn, error)
}) *GatewayServer {
	g.workbenchDialer = d
	return g
}

// attachWorkbench keeps the ticket of the proxy, and gives the browser the cookie of the session and
// the name of the connection: neither opens anything without the other, nor without its own ticket.
func (g *GatewayServer) attachWorkbench(w http.ResponseWriter, r *http.Request, sessionID, callerID string, ticket brokerConnectionTicket) {
	if !slices.Contains(databaseProtocols, ticket.Protocol) || ticket.Ticket == "" || ticket.ProxyEndpoint == "" || !ticket.ExpiresAt.After(time.Now()) {
		http.Error(w, "database workbench unavailable", http.StatusServiceUnavailable)
		return
	}
	expires := time.Now().Add(30 * time.Second)
	if ticket.ExpiresAt.Before(expires) {
		expires = ticket.ExpiresAt
	}
	attachID, err := g.workbenchAttaches.Register(r.Context(), gatewayinfra.ScreenAttach{SessionID: sessionID, UserID: callerID, Protocol: ticket.Protocol, Endpoint: ticket.ProxyEndpoint, Ticket: ticket.Ticket, ExpiresAt: expires})
	if errors.Is(err, gatewayinfra.ErrAttachStoreUnavailable) {
		http.Error(w, "database workbench unavailable", http.StatusServiceUnavailable)
		return
	}
	if err != nil {
		http.Error(w, "this session has as many connections as it may have", http.StatusConflict)
		return
	}
	cookie, cookieExpires, err := g.workbenchAttaches.EnsureSessionCookie(r.Context(), sessionID, callerID, ticket.ExpiresAt)
	if err != nil {
		http.Error(w, "database workbench unavailable", http.StatusServiceUnavailable)
		return
	}
	path := "/sessions/" + neturl.PathEscape(sessionID)
	http.SetCookie(w, &http.Cookie{Name: "ob_session_attach", Value: cookie, Path: path, Expires: cookieExpires, MaxAge: max(1, int(time.Until(cookieExpires).Seconds())), HttpOnly: true, Secure: g.screenCookieSecure, SameSite: http.SameSiteStrictMode})
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(terminalAttachResponse{Protocol: ticket.Protocol, Channel: workbenchChannel, Attach: path + "/" + workbenchChannel, AttachID: attachID, ExpiresAt: expires})
}

func (g *GatewayServer) handleWorkbenchAttach(w http.ResponseWriter, r *http.Request, sessionID string) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if r.URL.RawQuery != "" {
		http.Error(w, "query parameters are not accepted", http.StatusBadRequest)
		return
	}
	if g.workbenchDialer == nil {
		http.Error(w, "database workbench unavailable", http.StatusServiceUnavailable)
		return
	}
	cookie, err := r.Cookie("ob_session_attach")
	if err != nil {
		http.Error(w, "workbench attach expired or unavailable", http.StatusUnauthorized)
		return
	}
	if !g.admitAttachCookie(w, r, g.workbenchAttaches, cookie.Value, sessionID, "workbench attach expired or unavailable") {
		return
	}
	client, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{workbench.BrowserSubprotocol}, OriginPatterns: g.screenOrigins})
	if err != nil {
		return
	}
	defer client.Close(websocket.StatusNormalClosure, "workbench ended")
	refuse := func(code string) {
		writeWorkbenchEnd(client, code)
		_ = client.Close(websocket.StatusPolicyViolation, code)
	}
	if client.Subprotocol() != workbench.BrowserSubprotocol {
		refuse("unsupported")
		return
	}
	// The first message is the one-use ticket (ADR-0201): until it is spent, nothing is dialled and
	// nothing larger is read.
	client.SetReadLimit(workbench.MaxControlBytes)
	var attach gatewayinfra.ScreenAttach
	ticket, err := readAttachTicket(r.Context(), client)
	if err == nil {
		attach, err = g.workbenchAttaches.Consume(r.Context(), cookie.Value, ticket, sessionID, time.Now())
	}
	if errors.Is(err, gatewayinfra.ErrAttachStoreUnavailable) {
		refuse("proxy_unavailable")
		return
	}
	if err != nil {
		refuse("ticket_invalid")
		return
	}
	ctx, giveBack := holdPlace(r.Context(), g.workbenchAttaches, sessionID, attach.AttachID)
	defer giveBack()
	if allowed, err := g.workbenchAttaches.AllowUpgrade(ctx, attach.UserID, time.Now()); err != nil || !allowed {
		refuse("rate_limited")
		return
	}
	upstream, err := g.workbenchDialer.Dial(ctx, attach.Endpoint, attach.Ticket)
	if err != nil {
		refuse("proxy_unavailable")
		return
	}
	defer upstream.Close(websocket.StatusNormalClosure, "gateway relay ended")
	client.SetReadLimit(workbench.MaxRequestBytes)
	upstream.SetReadLimit(workbench.MaxResponseBytes)
	if err := relayWorkbench(ctx, client, upstream); errors.Is(err, workbench.ErrMalformed) {
		log.Printf("api-gateway: workbench of session %s closed on a malformed message", sessionID)
	}
}

func writeWorkbenchEnd(conn *websocket.Conn, code string) {
	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	data, _ := json.Marshal(workbench.End{Type: workbench.TypeEnd, Code: code})
	_ = conn.Write(ctx, websocket.MessageText, data)
}

// relayWorkbench passes whole messages both ways until either side ends. The pings keep an idle
// workbench through the proxies on the way, and find a browser that left without a word.
func relayWorkbench(ctx context.Context, client, upstream *websocket.Conn) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	ended := make(chan error, 3)
	relay := func(from, to *websocket.Conn, check func([]byte) error) {
		for {
			kind, data, err := from.Read(ctx)
			if err == nil && kind != websocket.MessageText {
				err = workbench.ErrMalformed
			}
			if err == nil {
				err = check(data)
			}
			if err == nil {
				writeCtx, done := context.WithTimeout(ctx, workbenchWriteTimeout)
				err = to.Write(writeCtx, websocket.MessageText, data)
				done()
			}
			if err != nil {
				ended <- err
				return
			}
		}
	}
	go relay(client, upstream, func(data []byte) error { _, err := workbench.DecodeRequest(data); return err })
	go relay(upstream, client, func(data []byte) error {
		if !json.Valid(data) {
			return workbench.ErrMalformed
		}
		return nil
	})
	go func() {
		tick := time.NewTicker(workbenchPing)
		defer tick.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-tick.C:
			}
			pingCtx, done := context.WithTimeout(ctx, workbenchPingTimeout)
			err := client.Ping(pingCtx)
			done()
			if err != nil {
				ended <- err
				return
			}
		}
	}()
	err := <-ended
	if errors.Is(err, workbench.ErrMalformed) {
		writeWorkbenchEnd(client, "malformed_message") // before the cancel, which closes client
	}
	return err
}
