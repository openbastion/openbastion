package interfaces

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"
	"unicode/utf8"

	"github.com/coder/websocket"
	"github.com/openbastion/openbastion/pkg/sftpstream"
	"github.com/openbastion/openbastion/pkg/terminalstream"
	"github.com/openbastion/openbastion/services/access/api-gateway/internal/infrastructure"
)

type terminalAttachTicketRequest struct {
	AttachID string `json:"attachId"`
}
type terminalAttachTicketResponse struct {
	Ticket    string    `json:"ticket"`
	AttachID  string    `json:"attachId"`
	Protocol  string    `json:"protocol"`
	Channel   string    `json:"channel"`
	ExpiresAt time.Time `json:"expiresAt"`
}
type terminalAttachMessage struct {
	Type   string `json:"type"`
	Ticket string `json:"ticket"`
}
type terminalProxyReady struct {
	Type     string `json:"type"`
	Protocol string `json:"protocol"`
	Channel  string `json:"channel"`
}
type terminalAttachAck struct {
	Type     string `json:"type"`
	Protocol string `json:"protocol"`
	Channel  string `json:"channel"`
	AttachID string `json:"attachId"`
}

func (g *GatewayServer) handleSSHTerminalAttachTicket(w http.ResponseWriter, r *http.Request, id identity, sessionID, channel string) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if g.sshTerminalSessions == nil || g.sshTerminalDialer == nil || (channel == "sftp" && !g.sshSFTPEnabled) {
		http.Error(w, "SSH browser channel unavailable", http.StatusServiceUnavailable)
		return
	}
	cookie, err := r.Cookie("ob_session_attach")
	if err != nil || cookie.Value == "" {
		http.Error(w, "attach cookie unavailable", http.StatusUnauthorized)
		return
	}
	body, ok := readAttachTicketRequest(w, r)
	if !ok {
		return
	}
	protocol := "ssh"
	ticket, expires, err := g.sshTerminalSessions.IssueAttachTicketForChannel(r.Context(), cookie.Value, sessionID, id.UserID, body.AttachID, channel, time.Now())
	if err != nil && channel == infrastructure.SSHTerminalAttachChannel {
		// The route is the terminal's: which proxy opens it was settled when the connection was
		// registered, and a refused channel spends nothing.
		protocol = kubernetesProtocol
		ticket, expires, err = g.sshTerminalSessions.IssueAttachTicketForChannel(r.Context(), cookie.Value, sessionID, id.UserID, body.AttachID, infrastructure.KubernetesAttachChannel, time.Now())
	}
	if err != nil {
		http.Error(w, "attach ticket unavailable", http.StatusConflict)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(terminalAttachTicketResponse{Ticket: ticket, AttachID: body.AttachID, Protocol: protocol, Channel: channel, ExpiresAt: expires})
}

// handleScreenAttachTicket delivers the one-use ticket of a screen or workbench connection the caller
// has just opened (ADR-0201). The caller is the verified token's; the cookie is the session's.
func (g *GatewayServer) handleScreenAttachTicket(w http.ResponseWriter, r *http.Request, attaches infrastructure.ScreenAttachStore, channel string, id identity, sessionID, cookie string) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	body, ok := readAttachTicketRequest(w, r)
	if !ok {
		return
	}
	ticket, attach, err := attaches.IssueAttachTicket(r.Context(), cookie, sessionID, id.UserID, body.AttachID, time.Now())
	if errors.Is(err, infrastructure.ErrAttachStoreUnavailable) {
		http.Error(w, "attach ticket unavailable", http.StatusServiceUnavailable)
		return
	}
	if err != nil {
		http.Error(w, "attach ticket unavailable", http.StatusConflict)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(terminalAttachTicketResponse{Ticket: ticket, AttachID: attach.AttachID, Protocol: attach.Protocol, Channel: channel, ExpiresAt: attach.ExpiresAt})
}

// readAttachTicketRequest reads the strict body of POST /sessions/{id}/attach-ticket, or answers 400.
func readAttachTicketRequest(w http.ResponseWriter, r *http.Request) (terminalAttachTicketRequest, bool) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1024))
	var body terminalAttachTicketRequest
	if err != nil || decodeTerminalJSON(data, &body) != nil || len(body.AttachID) < 32 || len(body.AttachID) > 64 {
		http.Error(w, "invalid attach ticket request", http.StatusBadRequest)
		return terminalAttachTicketRequest{}, false
	}
	return body, true
}

// readAttachTicket waits, a bounded time, for the first message of a browser stream: the text
// {"type":"attach","ticket":"…"}, nothing else.
func readAttachTicket(ctx context.Context, client *websocket.Conn) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, terminalstream.HandshakeTimeoutSeconds*time.Second)
	defer cancel()
	typ, data, err := client.Read(ctx)
	if err != nil {
		return "", err
	}
	var msg terminalAttachMessage
	if typ != websocket.MessageText || decodeTerminalJSON(data, &msg) != nil || msg.Type != "attach" || len(msg.Ticket) < 43 || len(msg.Ticket) > 128 {
		return "", terminalstream.ErrMalformedControl
	}
	return msg.Ticket, nil
}

func (g *GatewayServer) handleSSHTerminalAttach(w http.ResponseWriter, r *http.Request, sessionID, channel string) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if r.URL.RawQuery != "" {
		http.Error(w, "query parameters are not accepted", http.StatusBadRequest)
		return
	}
	if g.sshTerminalSessions == nil || g.sshTerminalDialer == nil || (channel == "sftp" && !g.sshSFTPEnabled) {
		http.Error(w, "SSH browser channel unavailable", http.StatusServiceUnavailable)
		return
	}
	cookie, err := r.Cookie("ob_session_attach")
	if err != nil || cookie.Value == "" {
		http.Error(w, "attach cookie unavailable", http.StatusUnauthorized)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	browserSubprotocol := terminalstream.BrowserSubprotocol
	if channel == "sftp" {
		browserSubprotocol = sftpstream.BrowserSubprotocol
	} else if channel != "terminal" {
		http.Error(w, "unsupported SSH channel", http.StatusNotFound)
		return
	}
	client, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{browserSubprotocol}, OriginPatterns: g.screenOrigins})
	if err != nil {
		return
	}
	defer client.Close(websocket.StatusNormalClosure, "terminal session ended")
	client.SetReadLimit(terminalstream.MaxControlBytes)
	ticket, err := readAttachTicket(r.Context(), client)
	if err != nil {
		_ = client.Close(websocket.StatusPolicyViolation, "invalid attach message")
		return
	}
	attach, err := g.sshTerminalSessions.Consume(r.Context(), cookie.Value, ticket, sessionID, time.Now())
	kubernetes := err == nil && channel == infrastructure.SSHTerminalAttachChannel && attach.Channel == infrastructure.KubernetesAttachChannel
	if err != nil || (attach.Channel != channel && !kubernetes) {
		if err == nil {
			_ = g.sshTerminalSessions.Release(r.Context(), sessionID, attach.AttachID)
		}
		_ = client.Close(websocket.StatusPolicyViolation, "invalid attach ticket")
		return
	}
	if g.sshTerminalRelays != nil {
		g.sshTerminalRelays.ObserveSession(sessionID)
	}
	if err := g.sshTerminalSessions.ConfirmActive(r.Context(), sessionID, attach.AttachID, attach.Generation, g.sshTerminalOwner, g.sshTerminalActiveLease); err != nil {
		_ = g.sshTerminalSessions.Release(r.Context(), sessionID, attach.AttachID)
		_ = client.Close(websocket.StatusPolicyViolation, "session no longer active")
		return
	}
	sessionCtx, sessionCancel := context.WithDeadline(r.Context(), attach.ExpiresAt)
	defer sessionCancel()
	if g.sshTerminalRelays == nil || !g.sshTerminalRelays.BindActive(sessionID, attach.AttachID, attach.Generation, sessionCancel) {
		_ = g.sshTerminalSessions.Release(r.Context(), sessionID, attach.AttachID)
		_ = client.Close(websocket.StatusPolicyViolation, "session no longer active")
		return
	}
	defer func() {
		// The WebSocket request context is cancelled on peer disconnect. Slot
		// cleanup must still get a short, bounded chance to reach the shared store.
		releaseCtx, releaseCancel := context.WithTimeout(context.WithoutCancel(r.Context()), 2*time.Second)
		defer releaseCancel()
		_ = g.sshTerminalSessions.Release(releaseCtx, sessionID, attach.AttachID)
	}()
	defer g.sshTerminalRelays.Release(sessionID, attach.AttachID)
	dialCtx, dialCancel := context.WithTimeout(sessionCtx, terminalstream.HandshakeTimeoutSeconds*time.Second)
	var upstream *websocket.Conn
	protocol, readyTimeout := "ssh", terminalstream.ProxyReadyTimeoutSeconds*time.Second
	if kubernetes {
		protocol, readyTimeout = kubernetesProtocol, terminalstream.KubernetesReadyTimeoutSeconds*time.Second
	}
	if channel == "sftp" || kubernetes {
		dialer, ok := g.sshTerminalDialer.(interface {
			DialChannel(context.Context, string, string, string) (*websocket.Conn, error)
		})
		if !ok {
			dialCancel()
			_ = client.Close(websocket.StatusTryAgainLater, "proxy unavailable")
			return
		}
		upstream, err = dialer.DialChannel(dialCtx, attach.Endpoint, attach.Ticket, attach.Channel)
	} else {
		upstream, err = g.sshTerminalDialer.Dial(dialCtx, attach.Endpoint, attach.Ticket)
	}
	dialCancel()
	if err != nil {
		_ = client.Close(websocket.StatusTryAgainLater, "SSH proxy unavailable")
		return
	}
	defer upstream.Close(websocket.StatusNormalClosure, "gateway relay ended")
	upstream.SetReadLimit(terminalstream.MaxControlBytes)
	if kubernetes {
		upstream.SetReadLimit(terminalstream.MaxPodOfferBytes)
	}
	readyCtx, readyCancel := context.WithTimeout(sessionCtx, readyTimeout)
	defer readyCancel()
	readyType, readyData, err := upstream.Read(readyCtx)
	if kubernetes && err == nil && readyType == websocket.MessageText {
		if offer, offerErr := terminalstream.DecodePodOffer(readyData); offerErr == nil {
			choiceCtx, stop := untilTheProxySaysWhy(sessionCtx, client)
			// Until the browser was told why: to cancel a read of its connection cuts it.
			defer stop()
			readyType, readyData, err = relayPodChoice(choiceCtx, sessionCtx, client, upstream, offer)
			if err == nil {
				stop()
			}
		}
	}
	if kubernetes && closeWithKubernetesEnd(client, err) {
		return
	}
	if err != nil || readyType != websocket.MessageText {
		_ = client.Close(websocket.StatusTryAgainLater, "SSH proxy not ready")
		return
	}
	var ready terminalProxyReady
	if decodeTerminalJSON(readyData, &ready) != nil || ready.Type != "ready" || ready.Protocol != protocol || ready.Channel != channel {
		_ = client.Close(websocket.StatusTryAgainLater, "SSH proxy not ready")
		return
	}
	ack, _ := json.Marshal(terminalAttachAck{Type: "attached", Protocol: protocol, Channel: channel, AttachID: attach.AttachID})
	relayCtx := sessionCtx
	if kubernetes {
		// From the acknowledgement on: a write whose context ends cuts the browser before it is told why.
		var stop func()
		relayCtx, stop = untilTheProxySaysWhy(sessionCtx, client)
		defer stop()
	}
	if err := client.Write(relayCtx, websocket.MessageText, ack); err != nil {
		return
	}
	if channel == "sftp" {
		client.SetReadLimit(sftpstream.MaxFrameBytes)
		upstream.SetReadLimit(sftpstream.MaxFrameBytes)
	} else {
		client.SetReadLimit(terminalstream.MaxFrameBytes)
		upstream.SetReadLimit(terminalstream.MaxFrameBytes)
	}
	if kubernetes {
		relayKubernetesTerminal(relayCtx, sessionCtx, client, upstream)
	} else if channel == "sftp" {
		_ = relaySSHSFTPWebSockets(sessionCtx, client, upstream) // SFTP payloads are opaque binary protocol data.
	} else {
		_ = relaySSHTerminalWebSockets(sessionCtx, client, upstream) // never log tickets or terminal payloads.
	}
}

// decodeTerminalJSON rejects duplicate object keys, unknown fields and trailing JSON.
func decodeTerminalJSON(data []byte, target any) error {
	if len(data) == 0 || len(data) > terminalstream.MaxControlBytes {
		return terminalstream.ErrMalformedControl
	}
	keys := json.NewDecoder(bytes.NewReader(data))
	tok, err := keys.Token()
	if err != nil || tok != json.Delim('{') {
		return terminalstream.ErrMalformedControl
	}
	seen := map[string]struct{}{}
	for keys.More() {
		tok, err = keys.Token()
		key, ok := tok.(string)
		if err != nil || !ok {
			return terminalstream.ErrMalformedControl
		}
		if _, exists := seen[key]; exists {
			return terminalstream.ErrMalformedControl
		}
		seen[key] = struct{}{}
		var value json.RawMessage
		if err := keys.Decode(&value); err != nil {
			return terminalstream.ErrMalformedControl
		}
	}
	if _, err := keys.Token(); err != nil {
		return terminalstream.ErrMalformedControl
	}
	var extra any
	if err := keys.Decode(&extra); err != io.EOF {
		return terminalstream.ErrMalformedControl
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(target); err != nil {
		return terminalstream.ErrMalformedControl
	}
	if err := dec.Decode(&extra); err != io.EOF {
		return terminalstream.ErrMalformedControl
	}
	return nil
}

// relaySSHSFTPWebSockets carries only opaque binary SFTP frames. Unlike the
// terminal channel, SFTP payloads are not UTF-8 and have no resize messages.
func relaySSHSFTPWebSockets(ctx context.Context, client, upstream *websocket.Conn) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	errs := make(chan error, 2)
	go func() {
		for {
			typ, data, err := client.Read(ctx)
			if err != nil {
				errs <- err
				return
			}
			if typ != websocket.MessageBinary || sftpstream.ValidateBinaryFrame(data) != nil {
				errs <- sftpstream.ErrUnsupportedFrame
				return
			}
			if err := upstream.Write(ctx, websocket.MessageBinary, data); err != nil {
				errs <- err
				return
			}
		}
	}()
	go func() {
		for {
			typ, data, err := upstream.Read(ctx)
			if err != nil {
				errs <- err
				return
			}
			if typ != websocket.MessageBinary || sftpstream.ValidateBinaryFrame(data) != nil {
				errs <- sftpstream.ErrUnsupportedFrame
				return
			}
			if err := client.Write(ctx, websocket.MessageBinary, data); err != nil {
				errs <- err
				return
			}
		}
	}()
	err := <-errs
	cancel()
	<-errs // join the opposite direction before releasing the attach slot.
	return err
}

const kubernetesProtocol = "kubernetes"

// closeWithKubernetesEnd tells the browser why the Kubernetes Proxy ended the terminal, when err is its
// closing with a reason of the closed list; anything else is left to the caller.
func closeWithKubernetesEnd(client *websocket.Conn, err error) bool {
	var closed websocket.CloseError
	if !errors.As(err, &closed) || !terminalstream.KnownKubernetesEnd(closed.Reason) {
		return false
	}
	_ = client.Close(websocket.StatusPolicyViolation, closed.Reason)
	return true
}

func relaySSHTerminalWebSockets(ctx context.Context, client, upstream *websocket.Conn) error {
	return relayTerminalWebSockets(ctx, ctx, client, upstream, func(error) {})
}

// kubernetesEndWait is how long the proxy has, once the Gateway cut a terminal, to say why it ended.
const kubernetesEndWait = time.Second

// relayKubernetesTerminal carries the terminal of a pod until either side or the session ends. A session
// ended through this Gateway is cut here while the proxy still writes its reason: nothing typed nor shown
// crosses any more, and the browser is told that reason, not only that its connection is lost. ctx is
// session's untilTheProxySaysWhy.
func relayKubernetesTerminal(ctx, session context.Context, client, upstream *websocket.Conn) {
	_ = relayTerminalWebSockets(ctx, session, client, upstream, func(err error) { closeWithKubernetesEnd(client, err) })
}

// untilTheProxySaysWhy is a context that outlives session by the time the proxy has to give its reason;
// the browser is then told one in its place. stop ends it.
func untilTheProxySaysWhy(session context.Context, client *websocket.Conn) (context.Context, func()) {
	ctx, stop := context.WithCancel(context.WithoutCancel(session))
	disarm := context.AfterFunc(session, func() {
		select {
		case <-ctx.Done():
			return
		case <-time.After(kubernetesEndWait):
		}
		reason := "session_unavailable"
		if errors.Is(session.Err(), context.DeadlineExceeded) {
			reason = "session_expired"
		}
		_ = client.Close(websocket.StatusPolicyViolation, reason)
		stop()
	})
	return ctx, func() { disarm(); stop() }
}

// relayPodChoice shows the browser the pods the proxy offers, gives the proxy the one that is chosen, and
// returns what the proxy sends next. Only these two messages cross, each written again from what was
// read; whether the pod was offered is the proxy's to check (ADR-0238 §8). After an error a read of client may
// be left, which ends with ctx.
func relayPodChoice(ctx, session context.Context, client, upstream *websocket.Conn, offer terminalstream.PodOffer) (websocket.MessageType, []byte, error) {
	type message struct {
		kind websocket.MessageType
		data []byte
		err  error
	}
	read := func(conn *websocket.Conn) <-chan message {
		out := make(chan message, 1)
		go func() {
			kind, data, err := conn.Read(ctx)
			out <- message{kind, data, err}
		}()
		return out
	}
	text, err := json.Marshal(offer)
	if err != nil {
		return 0, nil, err
	}
	client.SetReadLimit(terminalstream.MaxPodChoiceBytes)
	if err := client.Write(ctx, websocket.MessageText, text); err != nil {
		return 0, nil, err
	}
	next := read(upstream)
	select {
	case m := <-next: // the proxy ends it: nothing else is due before the choice
		if m.err == nil {
			m.err = terminalstream.ErrUnsupportedFrame
		}
		return 0, nil, m.err
	case m := <-read(client):
		if m.err != nil {
			return 0, nil, m.err
		}
		choice, err := terminalstream.DecodePodChoice(m.data)
		if err != nil || m.kind != websocket.MessageText {
			return 0, nil, terminalstream.ErrMalformedControl
		}
		if session.Err() == nil {
			if text, err = json.Marshal(choice); err != nil {
				return 0, nil, err
			}
			if err := upstream.Write(ctx, websocket.MessageText, text); err != nil {
				return 0, nil, err
			}
		}
	}
	select {
	case m := <-next:
		return m.kind, m.data, m.err
	case <-time.After(terminalstream.KubernetesReadyTimeoutSeconds * time.Second):
		return 0, nil, context.DeadlineExceeded
	}
}

// relayTerminalWebSockets carries a terminal until either side ends, and nothing once session is over. ended is called with what ended the
// proxy's side while the browser's is still open.
func relayTerminalWebSockets(ctx, session context.Context, client, upstream *websocket.Conn, ended func(error)) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	errs := make(chan error, 2)
	go func() {
		lastResize := time.Time{}
		for {
			typ, data, err := client.Read(ctx)
			if err != nil {
				errs <- err
				return
			}
			switch typ {
			case websocket.MessageBinary:
				if terminalstream.ValidateBinaryFrame(data) != nil || !utf8.Valid(data) {
					errs <- terminalstream.ErrUnsupportedFrame
					return
				}
			case websocket.MessageText:
				if _, err := terminalstream.DecodeResize(data); err != nil {
					errs <- err
					return
				}
				now := time.Now()
				if !lastResize.IsZero() && now.Sub(lastResize) < time.Second {
					errs <- terminalstream.ErrUnsupportedFrame
					return
				}
				lastResize = now
			default:
				errs <- terminalstream.ErrUnsupportedFrame
				return
			}
			if session.Err() != nil {
				continue
			}
			if err := upstream.Write(ctx, typ, data); err != nil {
				errs <- err
				return
			}
		}
	}()
	go func() {
		for {
			typ, data, err := upstream.Read(ctx)
			if err != nil {
				ended(err)
				errs <- err
				return
			}
			if typ != websocket.MessageBinary || terminalstream.ValidateBinaryFrame(data) != nil {
				errs <- terminalstream.ErrUnsupportedFrame
				return
			}
			if session.Err() != nil {
				continue
			}
			if err := client.Write(ctx, websocket.MessageBinary, data); err != nil {
				errs <- err
				return
			}
		}
	}()
	err := <-errs
	cancel()
	<-errs // join the opposite direction after cancellation before releasing the slot
	return err
}
