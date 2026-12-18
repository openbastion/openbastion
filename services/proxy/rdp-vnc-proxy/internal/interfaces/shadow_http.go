package interfaces

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/pkg/screenstream"
	"github.com/openbastion/openbastion/services/proxy/rdp-vnc-proxy/internal/infrastructure"
)

type establishShadowRequest struct {
	SessionID  string `json:"session_id"`
	RequestID  string `json:"request_id"`
	TTLSeconds int    `json:"ttl_seconds"`
}
type establishShadowResponse struct {
	ProxyTicket string    `json:"proxy_ticket"`
	ExpiresAt   time.Time `json:"expires_at"`
}
type revokeShadowRequest struct {
	SessionID string `json:"session_id"`
	RequestID string `json:"request_id"`
}
type revokeShadowResponse struct {
	RevokedCount int `json:"revoked_count"`
}

func (s *HTTPServer) establishShadow(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.shadowPending == nil || s.shadowHub == nil {
		http.Error(w, "Shadow observation unavailable", http.StatusServiceUnavailable)
		return
	}
	var req establishShadowRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil || req.SessionID == "" || len(req.SessionID) > 256 || req.RequestID == "" || len(req.RequestID) > 128 || req.TTLSeconds < 1 || req.TTLSeconds > 3600 {
		http.Error(w, "invalid Shadow attachment request", http.StatusBadRequest)
		return
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		http.Error(w, "invalid Shadow attachment request", http.StatusBadRequest)
		return
	}
	now := time.Now().UTC()
	ttl := time.Duration(req.TTLSeconds) * time.Second
	ticket, err := s.shadowPending.Register(req.SessionID, req.RequestID, ttl, now)
	if err != nil {
		if errors.Is(err, infrastructure.ErrShadowObserverDuplicate) {
			http.Error(w, "Shadow attachment already exists", http.StatusConflict)
		} else {
			http.Error(w, "Shadow attachment unavailable", http.StatusServiceUnavailable)
		}
		return
	}
	if err := s.shadowHub.Arm(req.SessionID, req.RequestID); err != nil {
		s.shadowPending.Revoke(req.SessionID, req.RequestID)
		http.Error(w, "active screen stream unavailable", http.StatusConflict)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(establishShadowResponse{ProxyTicket: ticket, ExpiresAt: now.Add(ttl)})
}

func (s *HTTPServer) revokeShadow(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.shadowPending == nil || s.shadowHub == nil {
		http.Error(w, "Shadow observation unavailable", http.StatusServiceUnavailable)
		return
	}
	var req revokeShadowRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil || req.SessionID == "" || len(req.SessionID) > 256 || req.RequestID == "" || len(req.RequestID) > 128 {
		http.Error(w, "invalid Shadow revocation", http.StatusBadRequest)
		return
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		http.Error(w, "invalid Shadow revocation", http.StatusBadRequest)
		return
	}
	n := s.shadowPending.Revoke(req.SessionID, req.RequestID) + s.shadowHub.Revoke(req.SessionID, req.RequestID)
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(revokeShadowResponse{RevokedCount: n})
}

func (s *HTTPServer) shadowScreen(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.shadowPending == nil || s.shadowHub == nil {
		http.Error(w, "Shadow observation unavailable", http.StatusServiceUnavailable)
		return
	}
	authorization := r.Header.Get("Authorization")
	ticket, ok := strings.CutPrefix(authorization, "Bearer ")
	if !ok || ticket == "" {
		http.Error(w, "invalid Shadow ticket", http.StatusUnauthorized)
		return
	}
	pending, err := s.shadowPending.Consume(ticket, time.Now().UTC())
	if err != nil {
		http.Error(w, "invalid Shadow ticket", http.StatusUnauthorized)
		return
	}
	defer s.reportShadowEnded(pending.SessionID, pending.RequestID)
	subscription, err := s.shadowHub.Subscribe(pending.SessionID, pending.RequestID)
	if err != nil {
		http.Error(w, "Shadow stream unavailable", http.StatusConflict)
		return
	}
	// Closing an observer ends this observation (the Broker callback below records that
	// fact). Disarm the session-scoped hub as well, otherwise a later approved request
	// for the same still-active owner session would be rejected as already armed.
	defer s.shadowHub.Disarm(pending.SessionID, pending.RequestID)
	defer subscription.Close()
	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{shadowSubprotocol}, OriginPatterns: s.allowedOrigins})
	if err != nil {
		return
	}
	defer conn.Close(websocket.StatusNormalClosure, "Shadow observation ended")
	conn.SetReadLimit(screenstream.MaxInputBytes)
	readDone := make(chan error, 1)
	go func() { _, _, readErr := conn.Read(r.Context()); readDone <- readErr }()
	for {
		select {
		case <-r.Context().Done():
			return
		case readErr := <-readDone:
			if readErr == nil || websocket.CloseStatus(readErr) == websocket.StatusMessageTooBig {
				_ = conn.Close(websocket.StatusPolicyViolation, "Shadow is read-only")
			}
			return
		case message, open := <-subscription.Frames():
			if !open {
				return
			}
			data, encodeErr := screenstream.Encode(message)
			if encodeErr != nil {
				_ = conn.Close(websocket.StatusInternalError, "invalid screen frame")
				return
			}
			if writeErr := conn.Write(r.Context(), websocket.MessageBinary, data); writeErr != nil {
				return
			}
		}
	}
}

// shadowFanoutScreenSink receives messages only after proxycore has received the durable Video
// Recorder acknowledgement. The observer hub is non-blocking and bounded; its queue can never
// backpressure the requester or the target relay.
type shadowFanoutScreenSink struct {
	primary interface {
		proxycore.ScreenSink
		proxycore.ScreenInputSource
	}
	hub       *infrastructure.ShadowObserverHub
	sessionID string
}

func (s *shadowFanoutScreenSink) Send(ctx context.Context, message screenstream.Message) error {
	err := s.primary.Send(ctx, message)
	// The terminal marker must reach observers even if the primary browser disconnected.
	if err == nil || message.Type == screenstream.TypeEnd {
		s.hub.Publish(s.sessionID, message)
	}
	return err
}
func (s *shadowFanoutScreenSink) ReceiveInput(ctx context.Context) ([]byte, error) {
	return s.primary.ReceiveInput(ctx)
}
func (s *shadowFanoutScreenSink) SetKeyFrameRequester(request func()) {
	s.hub.SetKeyFrameRequester(s.sessionID, request)
}

var _ proxycore.ScreenSink = (*shadowFanoutScreenSink)(nil)
var _ proxycore.ScreenInputSource = (*shadowFanoutScreenSink)(nil)

func (s *HTTPServer) reportShadowEnded(sessionID, requestID string) {
	if s.shadowEndReporter == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if err := s.shadowEndReporter.ReportShadowEnded(ctx, sessionID, requestID, "observer_closed"); err != nil {
		log.Printf("rdp-vnc-proxy: Shadow closure acknowledgement unavailable; Broker expiry remains authoritative (session=%s)", sessionID)
	}
}
