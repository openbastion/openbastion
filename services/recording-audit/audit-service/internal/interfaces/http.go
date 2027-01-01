// Package interfaces exposes AuditIngestion (proto/audit/v1/audit.proto)
// over JSON/HTTP. See password-vault/internal/interfaces/http.go for the
// sandbox network note this mirrors.
package interfaces

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/application"
	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/domain"
)

// maxEventBodyBytes bounds an emit-event body (ADR-0025): the largest event the bounds allow
// is well under 2 KiB of JSON, escapes included; 16 KiB leaves room without being unlimited.
const maxEventBodyBytes = 16 << 10

type HTTPServer struct {
	svc     *application.AuditService
	metrics http.Handler
}

// WithMetrics installs the internal PostgreSQL pool metrics handler (ADR-0135).
func (s *HTTPServer) WithMetrics(handler http.Handler) *HTTPServer {
	s.metrics = handler
	return s
}

func NewHTTPServer(svc *application.AuditService) *HTTPServer {
	return &HTTPServer{svc: svc}
}

func (s *HTTPServer) Routes() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("/audit/v1/emit-event", s.handleEmitEvent)
	mux.HandleFunc("/audit/v1/recording-checkpoints", s.handleRecordingCheckpoint)
	mux.HandleFunc("/audit/v1/recording-checkpoints/verify", s.handleVerifyRecordingCheckpoint)
	mux.HandleFunc("/audit/v1/verify-chain", s.handleVerifyChain)
	mux.HandleFunc("/audit/v1/secret-injections", s.handleSecretInjectionReconciliation)
	mux.HandleFunc("/audit/v1/reports/privileged-activity", s.handlePrivilegedActivityReport)
	mux.HandleFunc("/audit/v1/me/activity", s.handleMyActivity)       // ADR-0163
	mux.HandleFunc("/audit/v1/journal/search", s.handleJournalSearch) // ADR-0212
	mux.HandleFunc("/audit/v1/journal/event", s.handleJournalEvent)   // ADR-0212
	mux.HandleFunc("/audit/v1/session-metadata/attestations", s.handleAttestSessionMetadata)
	mux.HandleFunc("/audit/v1/session-metadata/head", s.handleSessionMetadataHead)
	mux.HandleFunc("/audit/v1/session-alerts/summary", s.handleSessionAlertSummary)
	mux.HandleFunc("/audit/v1/session-alerts/", s.handleSessionAlertDetail)
	mux.HandleFunc("/audit/v1/session-alerts", s.handleSessionAlertList)
	mux.HandleFunc("/healthz", s.handleHealthz)
	mux.HandleFunc("/readyz", s.handleReadyz)
	if s.metrics != nil {
		mux.Handle("/metrics", s.metrics)
	} else {
		mux.HandleFunc("/metrics", func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodGet {
				http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
				return
			}
			http.Error(w, "metrics unavailable", http.StatusServiceUnavailable)
		})
	}
	return mux
}

func (s *HTTPServer) handleHealthz(w http.ResponseWriter, r *http.Request) {
	w.Header().Set(requestIDsHeader, "1")
	w.WriteHeader(http.StatusOK)
}

func (s *HTTPServer) handleReadyz(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := s.svc.Ready(ctx); err != nil {
		http.Error(w, "audit persistence is not ready", http.StatusServiceUnavailable)
		return
	}
	w.WriteHeader(http.StatusOK)
}

// requestIDsHeader is on the answers of /healthz of an Audit Service that recognises an event sent
// again (ADR-0247). The Command Recorder's is on /readyz (ADR-0245), which here most emitters may not
// read; every service may read /healthz.
const requestIDsHeader = "Openbastion-Request-Ids"

type emitEventRequest struct {
	// RequestID names the event for its emitter, the same at each attempt. An emitter may leave it out.
	RequestID    string            `json:"request_id,omitempty"`
	ActorID      string            `json:"actor_id"`
	Action       string            `json:"action"`
	ResourceType string            `json:"resource_type"`
	ResourceID   string            `json:"resource_id"`
	Details      map[string]string `json:"details,omitempty"`
	Success      bool              `json:"success"`
}

type emitEventResponse struct {
	EventID string `json:"event_id"`
}

func (s *HTTPServer) handleEmitEvent(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req emitEventRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxEventBodyBytes)).Decode(&req); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			http.Error(w, "event too large", http.StatusRequestEntityTooLarge)
			return
		}
		// The decoder's message can quote what was sent: it is not repeated.
		http.Error(w, "invalid event: not a JSON event", http.StatusBadRequest)
		return
	}
	// Who wrote it is the certificate's, never the body's (ADR-0027): empty without internal TLS.
	emitter, _ := mtls.CallerFrom(r.Context())
	// What Host Telemetry says comes from hosts that an intruder may hold (ADR-0251): it speaks of them, and
	// writes nothing that reads like another service's.
	if emitter == mtls.HostTelemetry && !strings.HasPrefix(req.Action, "host.") {
		http.Error(w, "this service writes host events only", http.StatusForbidden)
		return
	}
	var event *domain.Event
	var err error
	if req.RequestID != "" {
		event, err = s.svc.EmitEventOnce(r.Context(), req.RequestID, emitter, req.ActorID, req.Action, req.ResourceType, req.ResourceID, req.Details, req.Success)
	} else {
		event, err = s.svc.EmitEventAsWithDetails(r.Context(), emitter, req.ActorID, req.Action, req.ResourceType, req.ResourceID, req.Details, req.Success)
	}
	if err != nil {
		if errors.Is(err, domain.ErrInvalidEvent) {
			// Names the field and the rule, never the value.
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		if errors.Is(err, domain.ErrEventRequestConflict) {
			// Wherever it comes from, a row of the unsigned table or an emitter, somebody should look.
			log.Printf("audit-service: %s sent again a request that is refused: %v", emitter, err)
			http.Error(w, "this request_id does not lead to this event", http.StatusConflict)
			return
		}
		if errors.Is(err, domain.ErrSessionAlertOutboxFull) || errors.Is(err, application.ErrSessionAlertDetectionUnavailable) {
			log.Printf("audit-service: session alert detection is unavailable: %v", err)
			http.Error(w, "the event could not be durably scheduled for detection", http.StatusServiceUnavailable)
			return
		}
		// The store's error can name addresses and tables: it stays in this log.
		log.Printf("audit-service: an event could not be appended: %v", err)
		http.Error(w, "the event could not be appended", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(emitEventResponse{EventID: event.ID})
}

func (s *HTTPServer) handleSecretInjectionReconciliation(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	limit := 0
	if raw := r.URL.Query().Get("limit"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 || parsed > application.MaxSecretInjectionReconciliationLimit {
			http.Error(w, "limit must be between 1 and 500", http.StatusBadRequest)
			return
		}
		limit = parsed
	}
	before := r.URL.Query().Get("before")
	if before != "" && len(before) != 32 {
		http.Error(w, "invalid reconciliation cursor", http.StatusBadRequest)
		return
	}
	result, err := s.svc.ReconcileSecretInjections(r.Context(), limit, before)
	if errors.Is(err, application.ErrInvalidReconciliationCursor) {
		http.Error(w, "invalid reconciliation cursor", http.StatusBadRequest)
		return
	}
	if errors.Is(err, application.ErrReconciliationCursorNotFound) {
		http.Error(w, "reconciliation cursor is no longer available; restart pagination", http.StatusConflict)
		return
	}
	if err != nil {
		log.Printf("audit-service: secret-injection reconciliation unavailable: %v", err)
		http.Error(w, "secret-injection reconciliation is unavailable", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(result)
}

func (s *HTTPServer) handleVerifyChain(w http.ResponseWriter, r *http.Request) {
	if err := s.svc.VerifyChain(r.Context()); err != nil {
		if errors.Is(err, domain.ErrAnchorsUnavailable) {
			// Not a verdict of tampering: the chain cannot be vouched for (ADR-0028). The cause
			// (a path) stays in this log.
			log.Printf("audit-service: verifying the chain: %v", err)
			http.Error(w, "the anchors of the chain cannot be read: the chain cannot be vouched for", http.StatusServiceUnavailable)
			return
		}
		if errors.Is(err, domain.ErrRemotePointsUnavailable) {
			log.Printf("audit-service: verifying the chain: %v", err)
			http.Error(w, "the remote checkpoints of the chain cannot be read: the chain cannot be vouched for", http.StatusServiceUnavailable)
			return
		}
		if errors.Is(err, domain.ErrAuditStoreUnavailable) {
			log.Printf("audit-service: verifying the chain: %v", err)
			http.Error(w, "the chain cannot be read: it cannot be vouched for", http.StatusServiceUnavailable)
			return
		}
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	w.WriteHeader(http.StatusOK)
}
