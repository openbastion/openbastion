package interfaces

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"time"

	"github.com/openbastion/openbastion/pkg/cmdpolicy"
	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/services/proxy/kubernetes-proxy/internal/domain"
)

const (
	DefaultRevokeWait   = 5 * time.Second
	MaxRevocationMemory = 7 * 24 * time.Hour
	MaxSessionTTL       = 12 * time.Hour
	maxControlBodyBytes = 64 << 10 // a command policy of 64 rules fits
)

// SessionAdmitter is the recording gate. The zero value is deliberately not
// permissive: without an admission decision, the proxy cannot issue a ticket.
type SessionAdmitter func(ctx context.Context, sessionID string) error

type HTTPServer struct {
	pending       *domain.TicketStore
	live          *proxycore.LiveSessions
	proxyEndpoint string
	admit         SessionAdmitter
	shells        *Shells
	RevokeWait    time.Duration
}

func NewHTTPServer(pending *domain.TicketStore, live *proxycore.LiveSessions, proxyEndpoint string, admit SessionAdmitter) *HTTPServer {
	return &HTTPServer{pending: pending, live: live, proxyEndpoint: proxyEndpoint, admit: admit}
}

// WithShells gives the server what it serves. Without it, no session is established.
func (s *HTTPServer) WithShells(shells *Shells) *HTTPServer {
	s.shells = shells
	return s
}

func (s *HTTPServer) Routes() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("/internal/v1/establish-session", s.handleEstablishSession)
	mux.HandleFunc("/internal/v1/revoke-session", s.handleRevokeSession)
	mux.HandleFunc("/internal/v1/terminal", s.handleTerminal)
	mux.HandleFunc("/healthz", s.handleHealthz)
	return mux
}

func (s *HTTPServer) handleHealthz(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.WriteHeader(http.StatusOK)
}

// establishSessionRequest says nothing of the target: the Vault does (ADR-0238 §5).
type establishSessionRequest struct {
	SessionID       string `json:"session_id"`
	ActorID         string `json:"actor_id"`
	Protocol        string `json:"protocol"`
	VaultScopeToken string `json:"vault_scope_token"`
	TTLSeconds      int    `json:"ttl_seconds"`
	// AccountID and CommandPolicy of the account (ADR-0228); absent when it changes nothing to a session.
	AccountID     string            `json:"account_id,omitempty"`
	CommandPolicy *cmdpolicy.Policy `json:"command_policy,omitempty"`
	// Site whose agents reach the cluster (ADR-0250); absent: this proxy reaches it itself.
	Site string `json:"site,omitempty"`
}

// Protocol is the protocol of the sessions this proxy serves.
const Protocol = "kubernetes"

// Disabled is what the Broker is told when KUBERNETES_ENABLED does not turn this proxy on.
const Disabled = "kubernetes sessions disabled"

// NoSite is what the Broker is told when this instance has no Agent Control.
const NoSite = "this proxy reaches no remote site (AGENT_CONTROL_URL)"

type establishSessionResponse struct {
	ProxyEndpoint    string `json:"proxy_endpoint"`
	ConnectionTicket string `json:"connection_ticket"`
	// TicketExpiresAt is when a ticket nobody used ends.
	TicketExpiresAt time.Time `json:"ticket_expires_at"`
	// CommandPolicySHA256 is the digest of the command policy this proxy applies to the session: the
	// Broker gives nobody the ticket without it.
	CommandPolicySHA256 string `json:"command_policy_sha256,omitempty"`
	// Site this proxy will go through, said for the same reason.
	Site string `json:"site,omitempty"`
}

func (s *HTTPServer) handleEstablishSession(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	var req establishSessionRequest
	if err := decodeStrictJSON(w, r, &req); err != nil {
		http.Error(w, "invalid establish-session request", http.StatusBadRequest)
		return
	}
	if req.SessionID == "" || req.ActorID == "" || req.Protocol != Protocol || req.VaultScopeToken == "" || req.TTLSeconds < 1 || time.Duration(req.TTLSeconds)*time.Second > MaxSessionTTL {
		http.Error(w, "invalid establish-session request", http.StatusBadRequest)
		return
	}
	if s.shells == nil {
		http.Error(w, Disabled, http.StatusConflict)
		return
	}
	if s.pending == nil || s.live == nil || s.proxyEndpoint == "" || s.admit == nil {
		http.Error(w, "session establishment unavailable", http.StatusServiceUnavailable)
		return
	}
	if req.Site != "" && s.shells.Sites == nil {
		http.Error(w, NoSite, http.StatusServiceUnavailable)
		return
	}
	var commands cmdpolicy.Policy
	var commandsDigest string
	if req.CommandPolicy != nil {
		var err error
		if commands, err = req.CommandPolicy.Normalized(); err == nil {
			commandsDigest, err = commands.Digest()
		}
		if err != nil || req.AccountID == "" {
			http.Error(w, "invalid command policy", http.StatusBadRequest)
			return
		}
		if !s.shells.applies(commands) {
			http.Error(w, "this proxy cannot apply a command policy", http.StatusServiceUnavailable)
			return
		}
	}
	if s.live.Revoked(req.SessionID) {
		http.Error(w, "session revoked", http.StatusConflict)
		return
	}
	if !s.live.Accepts(req.SessionID) {
		http.Error(w, proxycore.ProxyStoppingBody, http.StatusServiceUnavailable)
		return
	}
	if err := s.admit(r.Context(), req.SessionID); err != nil {
		if errors.Is(err, proxycore.ErrRecordingUnavailable) {
			log.Printf("kubernetes-proxy: session %s refused at establish-session: %v", req.SessionID, err)
		}
		http.Error(w, "recording unavailable: the session was not started", http.StatusServiceUnavailable)
		return
	}
	expiresAt := time.Now().UTC().Add(time.Duration(req.TTLSeconds) * time.Second)
	ticket, ends, err := s.pending.Issue(domain.PendingSession{
		SessionID:  req.SessionID,
		ActorID:    req.ActorID,
		ScopeToken: []byte(req.VaultScopeToken),
		ExpiresAt:  expiresAt,
		AccountID:  req.AccountID,
		Commands:   commands,
		Site:       req.Site,
	})
	if err != nil {
		if errors.Is(err, domain.ErrTicketCapacity) {
			http.Error(w, "session establishment capacity reached", http.StatusServiceUnavailable)
			return
		}
		http.Error(w, "session cannot be established", http.StatusConflict)
		return
	}
	// A revocation may have landed between the first check and ticket registration.
	if s.live.Revoked(req.SessionID) {
		s.pending.RevokeSession(req.SessionID, expiresAt)
		http.Error(w, "session revoked", http.StatusConflict)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(establishSessionResponse{ProxyEndpoint: s.proxyEndpoint, ConnectionTicket: ticket, TicketExpiresAt: ends, CommandPolicySHA256: commandsDigest, Site: req.Site})
}

type revokeSessionRequest struct {
	SessionID  string `json:"session_id"`
	TTLSeconds int    `json:"ttl_seconds"`
}

type revokeSessionResponse struct {
	TicketsRevoked int `json:"tickets_revoked"`
	ConnectionsCut int `json:"connections_cut"`
}

func (s *HTTPServer) handleRevokeSession(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req revokeSessionRequest
	if err := decodeStrictJSON(w, r, &req); err != nil || req.SessionID == "" || req.TTLSeconds < 1 {
		http.Error(w, "invalid revoke-session request", http.StatusBadRequest)
		return
	}
	if s.pending == nil || s.live == nil {
		http.Error(w, "revocation unavailable", http.StatusServiceUnavailable)
		return
	}
	memory := MaxRevocationMemory
	if time.Duration(req.TTLSeconds)*time.Second < memory {
		memory = time.Duration(req.TTLSeconds) * time.Second
	}
	until := time.Now().UTC().Add(memory)
	revocation := s.live.Revoke(req.SessionID, until)
	tickets := s.pending.RevokeSession(req.SessionID, until)
	wait := s.RevokeWait
	if wait <= 0 {
		wait = DefaultRevokeWait
	}
	cut := revocation.Cut()
	if stillOpen := revocation.Wait(wait); stillOpen > 0 {
		log.Printf("kubernetes-proxy: revocation of session %s: %d connection(s) remain open after %s", req.SessionID, stillOpen, wait)
		http.Error(w, "the session was signalled to stop but some connections are still closing: try again", http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(revokeSessionResponse{TicketsRevoked: tickets, ConnectionsCut: cut})
}

func decodeStrictJSON(w http.ResponseWriter, r *http.Request, dst any) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxControlBodyBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return errors.New("request contains trailing JSON")
	}
	return nil
}
