package interfaces

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/openbastion/openbastion/pkg/screenstream"
	gatewayinfra "github.com/openbastion/openbastion/services/access/api-gateway/internal/infrastructure"
)

type brokerShadowAttachTicket struct {
	ProxyTicket   string    `json:"proxy_ticket"`
	ProxyEndpoint string    `json:"proxy_endpoint"`
	RequestID     string    `json:"request_id"`
	ExpiresAt     time.Time `json:"expires_at"`
}
type shadowAttachTicketRequest struct {
	CallerID   string   `json:"callerId"`
	ActorRoles []string `json:"actorRoles"`
}
type shadowAttachPublicResponse struct {
	Ticket    string    `json:"ticket"`
	ExpiresAt time.Time `json:"expiresAt"`
}
type shadowAttachFirstMessage struct {
	Ticket string `json:"ticket"`
}

func (g *GatewayServer) handleShadowAttachTicket(w http.ResponseWriter, r *http.Request, id identity, sessionID string) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if r.URL.RawQuery != "" {
		http.Error(w, "query parameters are not accepted", http.StatusBadRequest)
		return
	}
	if !g.admitSessionAction(w, id) {
		return
	}
	if g.shadowAttaches == nil || g.shadowDialer == nil {
		http.Error(w, "Shadow attach unavailable", http.StatusServiceUnavailable)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 1))
	if err != nil || len(body) != 0 {
		http.Error(w, "Shadow attach ticket request must be empty", http.StatusBadRequest)
		return
	}
	payload, _ := json.Marshal(shadowAttachTicketRequest{CallerID: id.UserID, ActorRoles: append([]string(nil), id.Roles...)})
	brokerURL := g.sessionBrokerURL + "/sessions/" + url.PathEscape(sessionID) + "/shadow-attach-ticket"
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPost, brokerURL, bytes.NewReader(payload))
	if err != nil {
		internalError(w, err)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Cache-Control", "no-store")
	client := g.httpClient
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		http.Error(w, "session broker unavailable", http.StatusServiceUnavailable)
		return
	}
	defer resp.Body.Close()
	if rejectUpstreamError(w, resp) {
		return
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 8<<10))
	if err != nil {
		http.Error(w, "session broker unavailable", http.StatusServiceUnavailable)
		return
	}
	if resp.StatusCode != http.StatusOK {
		w.WriteHeader(resp.StatusCode)
		_, _ = w.Write(data)
		return
	}
	var ticket brokerShadowAttachTicket
	if err := json.Unmarshal(data, &ticket); err != nil {
		http.Error(w, "invalid Shadow attachment response", http.StatusBadGateway)
		return
	}
	host, _, hostErr := net.SplitHostPort(ticket.ProxyEndpoint)
	now := time.Now().UTC()
	expires := ticket.ExpiresAt
	if ticket.ProxyTicket == "" || ticket.RequestID == "" || hostErr != nil || host == "" || strings.ContainsAny(ticket.ProxyEndpoint, "/?#@") || !expires.After(now) {
		http.Error(w, "invalid Shadow attachment response", http.StatusBadGateway)
		return
	}
	if cap := now.Add(30 * time.Second); expires.After(cap) {
		expires = cap
	}
	cookieToken, appTicket, err := g.shadowAttaches.RegisterContext(r.Context(), gatewayinfra.ShadowAttach{SessionID: sessionID, UserID: id.UserID, RequestID: ticket.RequestID, Endpoint: ticket.ProxyEndpoint, ProxyTicket: ticket.ProxyTicket, ExpiresAt: expires})
	if err != nil {
		// The Broker has already armed the Proxy and committed the observation before
		// the Gateway can persist its one-shot browser capability. Compensate if the
		// shared registry is unavailable so a failed exchange cannot leave an active,
		// unreachable observer consuming the requester's observation budget.
		g.abortShadowAttach(id, sessionID, ticket.RequestID)
		http.Error(w, "Shadow attach unavailable", http.StatusServiceUnavailable)
		return
	}
	attachPath := "/sessions/" + url.PathEscape(sessionID) + "/shadow"
	maxAge := int(time.Until(expires).Seconds())
	if maxAge < 1 {
		_ = g.shadowAttaches.ReleaseSessionContext(context.Background(), sessionID, ticket.RequestID)
		g.abortShadowAttach(id, sessionID, ticket.RequestID)
		http.Error(w, "Shadow attachment expired", http.StatusConflict)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: "ob_shadow_attach", Value: cookieToken, Path: attachPath, Expires: expires, MaxAge: maxAge, HttpOnly: true, Secure: g.screenCookieSecure, SameSite: http.SameSiteStrictMode})
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(shadowAttachPublicResponse{Ticket: appTicket, ExpiresAt: expires})
}

// abortShadowAttach compensates a Broker observation when the Gateway cannot publish
// the one-shot browser capability. The call uses a bounded background context because
// the original request may already have been canceled by the failed Redis operation.
func (g *GatewayServer) abortShadowAttach(id identity, sessionID, requestID string) {
	if g.sessionBrokerURL == "" || sessionID == "" || requestID == "" {
		return
	}
	payload, _ := json.Marshal(map[string]any{"callerId": id.UserID, "actorRoles": append([]string(nil), id.Roles...)})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	endpoint := g.sessionBrokerURL + "/sessions/" + url.PathEscape(sessionID) + "/shadow-requests/" + url.PathEscape(requestID) + "/end"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		log.Printf("api-gateway: could not prepare Shadow attach rollback (session=%s request=%s): %v", sessionID, requestID, err)
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Cache-Control", "no-store")
	client := g.httpClient
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		log.Printf("api-gateway: Shadow attach rollback failed (session=%s request=%s): %v", sessionID, requestID, err)
		return
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
	_ = resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		log.Printf("api-gateway: Shadow attach rollback returned %d (session=%s request=%s)", resp.StatusCode, sessionID, requestID)
	}
}

func (g *GatewayServer) handleShadowAttach(w http.ResponseWriter, r *http.Request, sessionID string) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if r.URL.RawQuery != "" {
		http.Error(w, "query parameters are not accepted", http.StatusBadRequest)
		return
	}
	cookie, err := r.Cookie("ob_shadow_attach")
	if err != nil || cookie.Value == "" {
		http.Error(w, "Shadow attach expired or unavailable", http.StatusUnauthorized)
		return
	}
	if g.shadowAttaches == nil || g.shadowDialer == nil {
		http.Error(w, "Shadow attach unavailable", http.StatusServiceUnavailable)
		return
	}
	client, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{"openbastion.shadow.v1"}, OriginPatterns: g.screenOrigins})
	if err != nil {
		return
	}
	defer client.Close(websocket.StatusNormalClosure, "Shadow observation ended")
	client.SetReadLimit(8 << 10)
	messageType, data, err := client.Read(r.Context())
	if err != nil || messageType != websocket.MessageText {
		writeScreenEnd(client, screenstream.EndCodeTicketInvalid, "ticket_invalid")
		_ = client.Close(websocket.StatusPolicyViolation, "Shadow ticket required")
		return
	}
	var first shadowAttachFirstMessage
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&first); err != nil || first.Ticket == "" {
		writeScreenEnd(client, screenstream.EndCodeTicketInvalid, "ticket_invalid")
		_ = client.Close(websocket.StatusPolicyViolation, "Shadow ticket required")
		return
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		writeScreenEnd(client, screenstream.EndCodeTicketInvalid, "ticket_invalid")
		_ = client.Close(websocket.StatusPolicyViolation, "invalid Shadow ticket message")
		return
	}
	attach, err := g.shadowAttaches.ConsumeContext(r.Context(), cookie.Value, first.Ticket, sessionID, time.Now().UTC())
	if err != nil {
		writeScreenEnd(client, screenstream.EndCodeTicketInvalid, "ticket_invalid")
		_ = client.Close(websocket.StatusPolicyViolation, "invalid Shadow attach")
		return
	}
	defer func() { _ = g.shadowAttaches.ReleaseSessionContext(context.Background(), sessionID, attach.RequestID) }()
	allowed, rateErr := g.shadowAttaches.AllowUpgradeContext(r.Context(), attach.UserID, time.Now().UTC())
	if rateErr != nil || !allowed {
		_ = client.Close(websocket.StatusTryAgainLater, "Shadow upgrade rate limit or store unavailable")
		return
	}
	upstream, err := g.shadowDialer.DialShadow(r.Context(), attach.Endpoint, attach.ProxyTicket)
	if err != nil {
		_ = client.Close(websocket.StatusTryAgainLater, "Shadow proxy unavailable")
		return
	}
	defer upstream.Close(websocket.StatusNormalClosure, "Gateway Shadow relay ended")
	if err := relayShadowWebSockets(r.Context(), client, upstream, sessionID); err != nil && !errors.Is(err, context.Canceled) { /* close is the only public signal; never log tickets or frame content */
	}
}

// relayShadowWebSockets is intentionally one-way. After the initial app-ticket message, any
// browser data frame is a policy violation; the Gateway never writes to the Proxy WebSocket.
func relayShadowWebSockets(ctx context.Context, client, upstream *websocket.Conn, sessionID string) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	client.SetReadLimit(8 << 10)
	upstream.SetReadLimit(screenstream.MaxPNGBytes + screenstream.HeaderSize + screenstream.MaxSessionIDBytes + 1024)
	clientInput := make(chan error, 1)
	go func() { _, _, err := client.Read(ctx); clientInput <- err }()
	upstreamDone := make(chan error, 1)
	go func() {
		var helloSeen bool
		var lastSequence uint64
		for {
			typ, data, err := upstream.Read(ctx)
			if err != nil {
				upstreamDone <- err
				return
			}
			if typ != websocket.MessageBinary {
				upstreamDone <- screenstream.ErrMalformedMessage
				return
			}
			message, err := screenstream.Decode(data)
			if err != nil {
				upstreamDone <- err
				return
			}
			switch message.Type {
			case screenstream.TypeHello:
				if helloSeen || message.SessionID != sessionID || (message.Protocol != screenstream.ProtocolRDP && message.Protocol != screenstream.ProtocolVNC) || len(message.PasteKey) != 0 || message.ClipboardToTarget || message.ClipboardFromTarget || message.Resizable {
					upstreamDone <- screenstream.ErrMalformedMessage
					return
				}
				helloSeen = true
			case screenstream.TypeFrame, screenstream.TypeFrameDelta:
				if !helloSeen || message.Sequence <= lastSequence {
					upstreamDone <- screenstream.ErrMalformedMessage
					return
				}
				lastSequence = message.Sequence
			case screenstream.TypeEnd:
				if !helloSeen || message.Sequence <= lastSequence {
					upstreamDone <- screenstream.ErrMalformedMessage
					return
				}
			default:
				upstreamDone <- screenstream.ErrMalformedMessage
				return
			}
			if err := client.Write(ctx, websocket.MessageBinary, data); err != nil {
				upstreamDone <- err
				return
			}
			if message.Type == screenstream.TypeEnd {
				upstreamDone <- nil
				return
			}
		}
	}()
	select {
	case err := <-clientInput:
		if err == nil {
			_ = client.Close(websocket.StatusPolicyViolation, "Shadow is read-only")
		}
		return err
	case err := <-upstreamDone:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}
