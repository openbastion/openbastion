package interfaces

import (
	"context"
	"encoding/hex"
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
	SessionID            string    `json:"session_id"`
	RequestID            string    `json:"request_id"`
	TTLSeconds           int       `json:"ttl_seconds"`
	LeaseID              string    `json:"lease_id"`
	LeaseTTLSeconds      int       `json:"lease_ttl_seconds"`
	ObservationExpiresAt time.Time `json:"observation_expires_at"`
}
type establishShadowResponse struct {
	ProxyTicket string    `json:"proxy_ticket"`
	ExpiresAt   time.Time `json:"expires_at"`
}

func validShadowLeaseID(value string) bool {
	if !strings.HasPrefix(value, "lease_") || len(value) != len("lease_")+64 {
		return false
	}
	_, err := hex.DecodeString(strings.TrimPrefix(value, "lease_"))
	return err == nil
}

type revokeShadowRequest struct {
	SessionID string `json:"session_id"`
	RequestID string `json:"request_id"`
}
type revokeShadowResponse struct {
	RevokedCount int `json:"revoked_count"`
}
type renewShadowRequest struct {
	SessionID            string    `json:"session_id"`
	RequestID            string    `json:"request_id"`
	LeaseID              string    `json:"lease_id"`
	LeaseTTLSeconds      int       `json:"lease_ttl_seconds"`
	ObservationExpiresAt time.Time `json:"observation_expires_at"`
}
type renewShadowResponse struct {
	LeaseExpiresAt time.Time `json:"lease_expires_at"`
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
	if err := dec.Decode(&req); err != nil || req.SessionID == "" || len(req.SessionID) > 256 || req.RequestID == "" || len(req.RequestID) > 128 || req.TTLSeconds < 1 || req.TTLSeconds > 3600 || !validShadowLeaseID(req.LeaseID) || req.LeaseTTLSeconds < 1 || req.LeaseTTLSeconds > 60 || req.ObservationExpiresAt.IsZero() {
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
	if err := s.shadowHub.ArmLease(req.SessionID, req.RequestID, req.LeaseID, time.Duration(req.LeaseTTLSeconds)*time.Second, req.ObservationExpiresAt, func(sessionID, requestID string) { s.reportShadowEnded(sessionID, requestID, "lease_expired") }); err != nil {
		s.shadowPending.Revoke(req.SessionID, req.RequestID)
		http.Error(w, "active screen stream unavailable", http.StatusConflict)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(establishShadowResponse{ProxyTicket: ticket, ExpiresAt: now.Add(ttl)})
}

func (s *HTTPServer) renewShadow(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if s.shadowHub == nil {
		http.Error(w, "Shadow observation unavailable", http.StatusServiceUnavailable)
		return
	}
	var req renewShadowRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil || req.SessionID == "" || len(req.SessionID) > 256 || req.RequestID == "" || len(req.RequestID) > 128 || !validShadowLeaseID(req.LeaseID) || req.LeaseTTLSeconds < 1 || req.LeaseTTLSeconds > 60 || req.ObservationExpiresAt.IsZero() {
		http.Error(w, "invalid Shadow lease renewal", http.StatusBadRequest)
		return
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		http.Error(w, "invalid Shadow lease renewal", http.StatusBadRequest)
		return
	}
	expiresAt, err := s.shadowHub.RenewLease(req.SessionID, req.RequestID, req.LeaseID, time.Duration(req.LeaseTTLSeconds)*time.Second, req.ObservationExpiresAt)
	if err != nil {
		http.Error(w, "Shadow lease is no longer renewable", http.StatusConflict)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(renewShadowResponse{LeaseExpiresAt: expiresAt})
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
	endReason := "observer_closed"
	defer func() { s.reportShadowEnded(pending.SessionID, pending.RequestID, endReason) }()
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
	send := func(message screenstream.Message) bool {
		data, encodeErr := screenstream.Encode(message)
		if encodeErr != nil {
			_ = conn.Close(websocket.StatusInternalError, "invalid screen frame")
			return false
		}
		return conn.Write(r.Context(), websocket.MessageBinary, data) == nil
	}
	readDone := make(chan error, 1)
	go func() { _, _, readErr := conn.Read(r.Context()); readDone <- readErr }()
	if !send(subscription.Hello()) {
		return
	}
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
			if message.Type == screenstream.TypeEnd && message.Text == "shadow_lease_expired" {
				endReason = "lease_expired"
			}
			if !send(message) {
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

func (s *HTTPServer) reportShadowEnded(sessionID, requestID, reasonCode string) {
	if s.shadowEndReporter == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if err := s.shadowEndReporter.ReportShadowEnded(ctx, sessionID, requestID, reasonCode); err != nil {
		log.Printf("rdp-vnc-proxy: Shadow closure acknowledgement unavailable; Broker expiry remains authoritative (session=%s)", sessionID)
	}
}
