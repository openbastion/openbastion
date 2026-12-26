package interfaces

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/openbastion/openbastion/pkg/screenstream"
	"github.com/openbastion/openbastion/services/proxy/rdp-vnc-proxy/internal/infrastructure"
)

type prepareTakeoverRequest struct {
	SessionID        string    `json:"session_id"`
	RequestID        string    `json:"request_id"`
	AdminUserID      string    `json:"admin_user_id"`
	RequesterUserID  string    `json:"requester_user_id"`
	Protocol         string    `json:"protocol"`
	Mode             string    `json:"mode"`
	LeaseID          string    `json:"lease_id"`
	TicketTTLSeconds int       `json:"ticket_ttl_seconds"`
	Deadline         time.Time `json:"deadline"`
}
type activateTakeoverRequest struct {
	SessionID string `json:"session_id"`
	RequestID string `json:"request_id"`
	LeaseID   string `json:"lease_id"`
}
type revokeTakeoverRequest struct {
	SessionID string `json:"session_id"`
	RequestID string `json:"request_id"`
	LeaseID   string `json:"lease_id"`
}

func decodeTakeoverBody(w http.ResponseWriter, r *http.Request, target any) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		http.Error(w, "invalid takeover request", http.StatusBadRequest)
		return false
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		http.Error(w, "invalid takeover request", http.StatusBadRequest)
		return false
	}
	return true
}

func (s *HTTPServer) prepareTakeover(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.takeoverHub == nil {
		http.Error(w, "takeover unavailable", http.StatusServiceUnavailable)
		return
	}
	var request prepareTakeoverRequest
	if !decodeTakeoverBody(w, r, &request) {
		return
	}
	if request.TicketTTLSeconds < 1 || request.TicketTTLSeconds > 30 {
		http.Error(w, "invalid takeover ticket TTL", http.StatusBadRequest)
		return
	}
	ticket, expires, err := s.takeoverHub.Prepare(request.SessionID, request.RequestID, request.AdminUserID, request.RequesterUserID, request.Protocol, request.Mode, request.LeaseID, time.Duration(request.TicketTTLSeconds)*time.Second, request.Deadline, time.Now().UTC())
	if err != nil {
		http.Error(w, "takeover cannot be prepared for this live screen", http.StatusConflict)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"proxy_ticket": ticket, "ticket_expires_at": expires.Format(time.RFC3339Nano)})
}

func (s *HTTPServer) activateTakeover(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.takeoverHub == nil {
		http.Error(w, "takeover unavailable", http.StatusServiceUnavailable)
		return
	}
	var request activateTakeoverRequest
	if !decodeTakeoverBody(w, r, &request) {
		return
	}
	if err := s.takeoverHub.Activate(request.SessionID, request.RequestID, request.LeaseID, time.Now().UTC()); err != nil {
		http.Error(w, "takeover lease cannot be activated", http.StatusConflict)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *HTTPServer) revokeTakeover(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.takeoverHub == nil {
		http.Error(w, "takeover unavailable", http.StatusServiceUnavailable)
		return
	}
	var request revokeTakeoverRequest
	if !decodeTakeoverBody(w, r, &request) {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	confirmed, err := s.takeoverHub.Revoke(ctx, request.SessionID, request.RequestID, request.LeaseID)
	if err != nil || !confirmed {
		// If release-all cannot be durably acknowledged, terminate the whole screen session. It is
		// safer to cut the target than to leave a stuck admin key or claim requester restoration.
		if until, ok := s.takeoverHub.SessionExpiry(request.SessionID); ok && s.listener != nil && s.listener.Live != nil {
			revocation := s.listener.Live.Revoke(request.SessionID, until)
			if revocation != nil {
				_ = revocation.Wait(5 * time.Second)
			}
		}
		http.Error(w, "takeover restoration not confirmed; screen session revoked", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]bool{"admin_channel_closed": true, "requester_input_restored": true})
}

func (s *HTTPServer) takeoverScreen(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.takeoverHub == nil {
		http.Error(w, "takeover unavailable", http.StatusServiceUnavailable)
		return
	}
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{screenSubprotocol}, OriginPatterns: s.allowedOrigins})
	if err != nil {
		return
	}
	defer conn.Close(websocket.StatusNormalClosure, "takeover ended")
	conn.SetReadLimit(screenstream.InputMessageSize)
	ticket, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || ticket == "" {
		_ = conn.Close(websocket.StatusPolicyViolation, "invalid takeover ticket")
		return
	}
	attachment, err := s.takeoverHub.ConsumeTicket(ticket, time.Now().UTC())
	if err != nil {
		_ = conn.Close(websocket.StatusPolicyViolation, "invalid takeover ticket")
		return
	}
	var writeMu sync.Mutex
	send := func(ctx context.Context, message screenstream.Message) error {
		data, err := screenstream.Encode(message)
		if err != nil {
			return err
		}
		writeMu.Lock()
		defer writeMu.Unlock()
		if _, ok := ctx.Deadline(); !ok {
			var cancel context.CancelFunc
			ctx, cancel = context.WithTimeout(ctx, 500*time.Millisecond)
			defer cancel()
		}
		return conn.Write(ctx, websocket.MessageBinary, data)
	}
	// Not waited for: Close waits for the peer's answer, and an administrator who does not answer
	// would use up the time of the restitution. Their inputs are already refused by then.
	closeFn := func() { go func() { _ = conn.Close(websocket.StatusPolicyViolation, "takeover revoked") }() }
	if err := s.takeoverHub.SetAdminTransport(attachment.SessionID, attachment.RequestID, closeFn, send); err != nil {
		closeFn()
		s.takeoverHub.AdminDisconnected(context.Background(), attachment)
		return
	}
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		s.takeoverHub.AdminDisconnected(ctx, attachment)
	}()
	// A refused input ends the channel, and with it the takeover.
	refused := func(kind, reason string) {
		s.takeoverRefusals.refused(r.Context(), infrastructure.TakeoverInputRefusal{SessionID: attachment.SessionID, RequestID: attachment.RequestID, Mode: attachment.Mode,
			Protocol: attachment.Protocol, ActorKind: "administrator", ActorUserID: attachment.AdminUserID, InputKind: kind, Reason: reason})
	}
	for {
		typ, data, err := conn.Read(r.Context())
		if err != nil {
			if errors.Is(err, websocket.ErrMessageTooBig) {
				refused("unknown", infrastructure.TakeoverRefusedTooLarge)
			}
			return
		}
		if typ != websocket.MessageBinary {
			refused("unknown", infrastructure.TakeoverRefusedNotBinary)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 500*time.Millisecond)
		err = s.takeoverHub.PublishAdminInput(ctx, attachment.SessionID, attachment.RequestID, data)
		cancel()
		if err != nil {
			if reason := infrastructure.TakeoverRefusalReason(err); reason != "" {
				refused(infrastructure.TakeoverInputKind(data), reason)
			}
			return
		}
	}
}
