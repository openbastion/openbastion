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

type brokerTakeoverAttach struct {
	ProxyTicket   string    `json:"proxyTicket"`
	ProxyEndpoint string    `json:"proxyEndpoint"`
	RequestID     string    `json:"requestId"`
	ExpiresAt     time.Time `json:"expiresAt"`
}
type takeoverAttachPublicResponse struct {
	Attach    string    `json:"attach"`
	Ticket    string    `json:"ticket"`
	ExpiresAt time.Time `json:"expiresAt"`
}
type takeoverAttachFirstMessage struct {
	Ticket string `json:"ticket"`
}

func (g *GatewayServer) handleTakeoverAttachTicket(w http.ResponseWriter, r *http.Request, id identity, sessionID, requestID string) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if r.URL.RawQuery != "" {
		http.Error(w, "query parameters are not accepted", http.StatusBadRequest)
		return
	}
	if g.takeoverAttaches == nil || g.takeoverDialer == nil {
		http.Error(w, "takeover attach unavailable", http.StatusServiceUnavailable)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 1))
	if err != nil || len(body) != 0 {
		http.Error(w, "takeover attach request body must be empty", http.StatusBadRequest)
		return
	}
	payload, _ := json.Marshal(map[string]any{"callerId": id.UserID, "actorRoles": append([]string(nil), id.Roles...)})
	brokerURL := g.sessionBrokerURL + "/sessions/" + url.PathEscape(sessionID) + "/takeover-requests/" + url.PathEscape(requestID) + "/start"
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
	var capability brokerTakeoverAttach
	if err := json.Unmarshal(data, &capability); err != nil {
		http.Error(w, "invalid takeover attach response", http.StatusBadGateway)
		return
	}
	host, _, hostErr := net.SplitHostPort(capability.ProxyEndpoint)
	now := time.Now().UTC()
	expires := capability.ExpiresAt
	if capability.ProxyTicket == "" || capability.RequestID != requestID || hostErr != nil || host == "" || strings.ContainsAny(capability.ProxyEndpoint, "/?#@") || !expires.After(now) {
		g.abortTakeoverAttach(id, sessionID, requestID)
		http.Error(w, "invalid takeover attach response", http.StatusBadGateway)
		return
	}
	if cap := now.Add(30 * time.Second); expires.After(cap) {
		expires = cap
	}
	cookieToken, appTicket, err := g.takeoverAttaches.RegisterContext(r.Context(), gatewayinfra.ShadowAttach{SessionID: sessionID, UserID: id.UserID, RequestID: requestID, Endpoint: capability.ProxyEndpoint, ProxyTicket: capability.ProxyTicket, ExpiresAt: expires})
	if err != nil {
		g.abortTakeoverAttach(id, sessionID, requestID)
		http.Error(w, "takeover attach unavailable", http.StatusServiceUnavailable)
		return
	}
	attachPath := "/sessions/" + url.PathEscape(sessionID) + "/takeover"
	maxAge := int(time.Until(expires).Seconds())
	if maxAge < 1 {
		_ = g.takeoverAttaches.ReleaseSessionContext(context.Background(), sessionID, requestID)
		g.abortTakeoverAttach(id, sessionID, requestID)
		http.Error(w, "takeover attach expired", http.StatusConflict)
		return
	}
	http.SetCookie(w, &http.Cookie{Name: "ob_takeover_attach", Value: cookieToken, Path: attachPath, Expires: expires, MaxAge: maxAge, HttpOnly: true, Secure: g.screenCookieSecure, SameSite: http.SameSiteStrictMode})
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(takeoverAttachPublicResponse{Attach: attachPath, Ticket: appTicket, ExpiresAt: expires})
}

func (g *GatewayServer) abortTakeoverAttach(id identity, sessionID, requestID string) {
	if g.sessionBrokerURL == "" || sessionID == "" || requestID == "" {
		return
	}
	payload, _ := json.Marshal(map[string]any{"callerId": id.UserID, "actorRoles": append([]string(nil), id.Roles...)})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	endpoint := g.sessionBrokerURL + "/sessions/" + url.PathEscape(sessionID) + "/takeover-requests/" + url.PathEscape(requestID) + "/restore"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		log.Printf("api-gateway: could not prepare takeover attach rollback (session=%s request=%s): %v", sessionID, requestID, err)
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
		log.Printf("api-gateway: takeover attach rollback failed (session=%s request=%s)", sessionID, requestID)
		return
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1024))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		log.Printf("api-gateway: takeover attach rollback returned %d (session=%s request=%s)", resp.StatusCode, sessionID, requestID)
	}
}

func (g *GatewayServer) handleTakeoverAttach(w http.ResponseWriter, r *http.Request, sessionID string) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if r.URL.RawQuery != "" {
		http.Error(w, "query parameters are not accepted", http.StatusBadRequest)
		return
	}
	cookie, err := r.Cookie("ob_takeover_attach")
	if err != nil || cookie.Value == "" {
		http.Error(w, "takeover attach expired or unavailable", http.StatusUnauthorized)
		return
	}
	if g.takeoverAttaches == nil || g.takeoverDialer == nil {
		http.Error(w, "takeover attach unavailable", http.StatusServiceUnavailable)
		return
	}
	client, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{"openbastion.screen.v1"}, OriginPatterns: g.screenOrigins})
	if err != nil {
		return
	}
	defer client.Close(websocket.StatusNormalClosure, "takeover ended")
	client.SetReadLimit(8 << 10)
	typ, first, err := client.Read(r.Context())
	if err != nil || typ != websocket.MessageText {
		_ = client.Close(websocket.StatusPolicyViolation, "takeover ticket required")
		return
	}
	var message takeoverAttachFirstMessage
	dec := json.NewDecoder(bytes.NewReader(first))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&message); err != nil || message.Ticket == "" {
		_ = client.Close(websocket.StatusPolicyViolation, "invalid takeover ticket")
		return
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		_ = client.Close(websocket.StatusPolicyViolation, "invalid takeover ticket")
		return
	}
	attach, err := g.takeoverAttaches.ConsumeContext(r.Context(), cookie.Value, message.Ticket, sessionID, time.Now().UTC())
	if err != nil {
		writeScreenEnd(client, screenstream.EndCodeTicketInvalid, "ticket_invalid")
		_ = client.Close(websocket.StatusPolicyViolation, "invalid takeover attach")
		return
	}
	defer func() {
		_ = g.takeoverAttaches.ReleaseSessionContext(context.Background(), sessionID, attach.RequestID)
	}()
	allowed, rateErr := g.takeoverAttaches.AllowUpgradeContext(r.Context(), attach.UserID, time.Now().UTC())
	if rateErr != nil || !allowed {
		_ = client.Close(websocket.StatusTryAgainLater, "takeover upgrade rate limit or store unavailable")
		return
	}
	upstream, err := g.takeoverDialer.DialTakeover(r.Context(), attach.Endpoint, attach.ProxyTicket)
	if err != nil {
		_ = client.Close(websocket.StatusTryAgainLater, "takeover proxy unavailable")
		return
	}
	defer upstream.Close(websocket.StatusNormalClosure, "gateway takeover relay ended")
	client.SetReadLimit(screenstream.InputMessageSize)
	upstream.SetReadLimit(screenstream.MaxPNGBytes + screenstream.HeaderSize + screenstream.MaxSessionIDBytes + 1024)
	if err := relayTakeoverWebSockets(r.Context(), client, upstream, sessionID, func(protocol screenstream.Protocol, reason string) {
		g.auditTakeoverInputRefused(r.Context(), attach, protocol, reason)
	}); err != nil && !errors.Is(err, context.Canceled) {
		log.Printf("api-gateway: takeover relay ended for session %s", sessionID)
	}
}

func validTakeoverScreenInput(data []byte) error {
	if len(data) != screenstream.InputMessageSize {
		return screenstream.ErrMalformedMessage
	}
	event, err := screenstream.DecodeInput(data, screenstream.MaxPixels, screenstream.MaxPixels)
	if err != nil {
		return err
	}
	switch event.Type {
	case screenstream.InputKey, screenstream.InputPointer, screenstream.InputPointerRelative, screenstream.InputReleaseAll:
		return nil
	default:
		return screenstream.ErrUnsupported
	}
}

// auditTakeoverInputRefused writes session.takeover_input_refused (ADR-0206) for an input the Gateway
// refused before the proxy saw it. The actor is the one the attachment was issued to. Nothing of the
// input is written: a refused paste may be a password. The refusal closes the channel, so an
// attachment writes one event at most, and the takeover ends whether or not it could be written.
func (g *GatewayServer) auditTakeoverInputRefused(ctx context.Context, attach gatewayinfra.ShadowAttach, protocol screenstream.Protocol, reason string) {
	name := "vnc"
	if protocol == screenstream.ProtocolRDP {
		name = "rdp"
	}
	if err := g.emitAuditEvent(context.WithoutCancel(ctx), gatewayAuditEventRequest{ActorID: attach.UserID, Action: "session.takeover_input_refused", ResourceType: "session", ResourceID: attach.SessionID,
		Details: map[string]string{"protocol": name, "actor_kind": "administrator", "takeover_request_id": attach.RequestID, "reason": reason}}); err != nil {
		log.Printf("api-gateway: refused takeover input of session %s not audited: %v", attach.SessionID, err)
	}
}

// relayTakeoverWebSockets relays the screen to the administrator and their inputs to the proxy.
// refused is told why an input ended the relay, after the relay was told to end: it may be slow.
func relayTakeoverWebSockets(ctx context.Context, client, upstream *websocket.Conn, sessionID string, refused func(screenstream.Protocol, string)) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	errs := make(chan error, 2)
	helloReady := make(chan struct{})
	var protocol screenstream.Protocol // written before helloReady closes, read after
	go func() {
		var hello bool
		var last uint64
		for {
			typ, data, err := upstream.Read(ctx)
			if err != nil {
				errs <- err
				return
			}
			if typ != websocket.MessageBinary {
				errs <- screenstream.ErrUnsupported
				return
			}
			msg, err := screenstream.Decode(data)
			if err != nil {
				errs <- err
				return
			}
			switch msg.Type {
			case screenstream.TypeHello:
				// Only the HELLO names the session: a frame and the END carry no identifier.
				if hello || msg.SessionID != sessionID || (msg.Protocol != screenstream.ProtocolRDP && msg.Protocol != screenstream.ProtocolVNC) || len(msg.PasteKey) != 0 || msg.ClipboardToTarget || msg.ClipboardFromTarget || msg.Resizable {
					errs <- screenstream.ErrUnsupported
					return
				}
				hello, protocol = true, msg.Protocol
				close(helloReady)
			case screenstream.TypeFrame, screenstream.TypeFrameDelta:
				if !hello || msg.Sequence <= last {
					errs <- screenstream.ErrMalformedMessage
					return
				}
				last = msg.Sequence
			case screenstream.TypeEnd:
				if !hello {
					errs <- screenstream.ErrMalformedMessage
					return
				}
			default:
				errs <- screenstream.ErrUnsupported
				return
			}
			if err := client.Write(ctx, websocket.MessageBinary, data); err != nil {
				errs <- err
				return
			}
			if msg.Type == screenstream.TypeEnd {
				errs <- io.EOF
				return
			}
		}
	}()
	go func() {
		select {
		case <-helloReady:
		case <-ctx.Done():
			errs <- ctx.Err()
			return
		}
		for {
			typ, data, err := client.Read(ctx)
			if err != nil {
				errs <- err
				if errors.Is(err, websocket.ErrMessageTooBig) {
					refused(protocol, "message_too_large")
				}
				return
			}
			if typ != websocket.MessageBinary {
				errs <- screenstream.ErrUnsupported
				refused(protocol, "not_binary")
				return
			}
			if err := validTakeoverScreenInput(data); err != nil {
				errs <- err
				if errors.Is(err, screenstream.ErrUnsupported) {
					refused(protocol, "forbidden_type")
				} else {
					refused(protocol, "malformed")
				}
				return
			}
			if err := upstream.Write(ctx, websocket.MessageBinary, data); err != nil {
				errs <- err
				return
			}
		}
	}()
	err := <-errs
	cancel()
	return err
}
