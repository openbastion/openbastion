// Package interfaces serves the two ports of Agent Control: the internal one, for the services, and the
// public one, for the agents (ADR-0250). They share nothing but the hub.
package interfaces

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/openbastion/openbastion/pkg/agentlink"
	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/services/proxy/agent-control/internal/application"
	"github.com/openbastion/openbastion/services/proxy/agent-control/internal/domain"
)

const maxBody = 16 << 10

// Joining is what an agent needs besides its token to find and recognise this installation.
type Joining struct {
	Server      string // host:port of the public port, as the sites reach it
	TrustDomain string
	Authority   func() (string, error) // the certificates of the installation's authority, in PEM
}

// HTTPServer is the internal port.
type HTTPServer struct {
	svc  *application.Service
	hub  *application.Hub
	join Joining
}

func NewHTTPServer(svc *application.Service, hub *application.Hub, join Joining) *HTTPServer {
	return &HTTPServer{svc: svc, hub: hub, join: join}
}

func (s *HTTPServer) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /agents/v1/sites", s.handleSites)
	mux.HandleFunc("POST /agents/v1/sites", s.handleCreateSite)
	mux.HandleFunc("GET /agents/v1/sites/{site}", s.handleSiteExists)
	mux.HandleFunc("POST /agents/v1/sites/{site}/agents", s.handleDeclareAgent)
	mux.HandleFunc("POST /agents/v1/sites/{site}/agents/{agent}/enrollment", s.handleNewToken)
	mux.HandleFunc("POST /agents/v1/sites/{site}/agents/{agent}/revocation", s.handleRevoke)
	mux.HandleFunc("POST "+agentlink.TunnelPath, s.handleTunnel)
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	return mux
}

// The administration, as docs/api/rest/openapi.yaml has it under /sites. Whoever asks comes from the Gateway.

type administrationRequest struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	ActorID     string   `json:"actorId"`
	ActorRoles  []string `json:"actorRoles"`
}

type presenceResponse struct {
	Instance     string    `json:"instance"`
	WaitingLinks int       `json:"waitingLinks"`
	Tunnels      int       `json:"tunnels"`
	Version      string    `json:"version"`
	Arch         string    `json:"arch"`
	Since        time.Time `json:"since"`
}

type agentResponse struct {
	ID        string             `json:"id"`
	Site      string             `json:"site"`
	Name      string             `json:"name"`
	Status    string             `json:"status"` // pending, connected, disconnected or revoked
	KeySHA256 string             `json:"keySha256,omitempty"`
	CreatedBy string             `json:"createdBy"`
	CreatedAt time.Time          `json:"createdAt"`
	Enrolled  *time.Time         `json:"enrolledAt,omitempty"`
	RevokedBy string             `json:"revokedBy,omitempty"`
	RevokedAt *time.Time         `json:"revokedAt,omitempty"`
	Presence  []presenceResponse `json:"presence"`
}

type siteResponse struct {
	Name        string    `json:"name"`
	Description string    `json:"description"`
	CreatedBy   string    `json:"createdBy"`
	CreatedAt   time.Time `json:"createdAt"`
	// UnreachableSince: none of its enrolled agents has been connected since. Absent: one is, or none enrolled.
	UnreachableSince *time.Time      `json:"unreachableSince,omitempty"`
	Agents           []agentResponse `json:"agents"`
}

type enrollmentResponse struct {
	Agent      agentResponse `json:"agent"`
	Enrollment enrollment    `json:"enrollment"`
}

// enrollment is the file `openbastion-agent enroll` reads.
type enrollment struct {
	Server      string    `json:"server"`
	TrustDomain string    `json:"trustDomain"`
	Authority   string    `json:"authority"`
	Token       string    `json:"token"`
	ExpiresAt   time.Time `json:"expiresAt"`
}

func toAgent(a application.AgentState) agentResponse {
	out := agentResponse{ID: a.ID, Site: a.Site, Name: a.Name, KeySHA256: a.KeySHA256, CreatedBy: a.CreatedBy, CreatedAt: a.CreatedAt,
		Enrolled: a.EnrolledAt, RevokedBy: a.RevokedBy, RevokedAt: a.RevokedAt, Presence: []presenceResponse{}}
	for _, p := range a.Presence {
		out.Presence = append(out.Presence, presenceResponse{Instance: p.Instance, WaitingLinks: p.Waiting, Tunnels: p.Tunnels, Version: p.Version, Arch: p.Arch, Since: p.Since})
	}
	switch {
	case a.RevokedAt != nil:
		out.Status = "revoked"
	case a.KeySHA256 == "":
		out.Status = "pending"
	case len(a.Presence) > 0:
		out.Status = "connected"
	default:
		out.Status = "disconnected"
	}
	return out
}

func toSite(in application.SiteState) siteResponse {
	out := siteResponse{Name: in.Name, Description: in.Description, CreatedBy: in.CreatedBy, CreatedAt: in.CreatedAt, Agents: []agentResponse{}}
	if !in.DownSince.IsZero() {
		out.UnreachableSince = &in.DownSince
	}
	for _, a := range in.Agents {
		out.Agents = append(out.Agents, toAgent(a))
	}
	return out
}

func (s *HTTPServer) handleSites(w http.ResponseWriter, r *http.Request) {
	var roles []string
	if v := r.URL.Query().Get("actorRoles"); v != "" {
		roles = strings.Split(v, ",")
	}
	sites, err := s.svc.Sites(r.Context(), application.Actor{Roles: roles})
	if err != nil {
		writeError(w, "reading the sites", err)
		return
	}
	items := make([]siteResponse, 0, len(sites))
	for _, site := range sites {
		items = append(items, toSite(site))
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// administration reads who asks, and what. False: the answer is written.
func administration(w http.ResponseWriter, r *http.Request) (administrationRequest, application.Actor, bool) {
	var in administrationRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody)).Decode(&in); err != nil || in.ActorID == "" {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return in, application.Actor{}, false
	}
	return in, application.Actor{ID: in.ActorID, Roles: in.ActorRoles}, true
}

func (s *HTTPServer) handleCreateSite(w http.ResponseWriter, r *http.Request) {
	in, by, ok := administration(w, r)
	if !ok {
		return
	}
	site, err := s.svc.CreateSite(r.Context(), by, in.Name, in.Description)
	if err != nil {
		writeError(w, "creating a site", err)
		return
	}
	writeJSON(w, http.StatusCreated, toSite(application.SiteState{Site: site}))
}

func (s *HTTPServer) handleSiteExists(w http.ResponseWriter, r *http.Request) {
	exists, err := s.svc.SiteExists(r.Context(), r.PathValue("site"))
	switch {
	case err != nil:
		writeError(w, "looking for a site", err)
	case !exists:
		http.Error(w, "no such site", http.StatusNotFound)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}

func (s *HTTPServer) handleDeclareAgent(w http.ResponseWriter, r *http.Request) {
	in, by, ok := administration(w, r)
	if !ok {
		return
	}
	s.enrollment(w, http.StatusCreated, func(ctx context.Context) (application.Enrollment, error) {
		return s.svc.DeclareAgent(ctx, by, r.PathValue("site"), in.Name)
	}, r)
}

func (s *HTTPServer) handleNewToken(w http.ResponseWriter, r *http.Request) {
	_, by, ok := administration(w, r)
	if !ok {
		return
	}
	s.enrollment(w, http.StatusOK, func(ctx context.Context) (application.Enrollment, error) {
		return s.svc.NewToken(ctx, by, r.PathValue("site"), r.PathValue("agent"))
	}, r)
}

func (s *HTTPServer) enrollment(w http.ResponseWriter, status int, issue func(context.Context) (application.Enrollment, error), r *http.Request) {
	authority, err := s.join.Authority() // before a token is made for nothing
	if err != nil {
		writeError(w, "reading the authority", err)
		return
	}
	e, err := issue(r.Context())
	if err != nil {
		writeError(w, "issuing an enrolment token", err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, status, enrollmentResponse{Agent: toAgent(application.AgentState{Agent: e.Agent}),
		Enrollment: enrollment{Server: s.join.Server, TrustDomain: s.join.TrustDomain, Authority: authority, Token: e.Token, ExpiresAt: e.ExpiresAt}})
}

func (s *HTTPServer) handleRevoke(w http.ResponseWriter, r *http.Request) {
	_, by, ok := administration(w, r)
	if !ok {
		return
	}
	if err := s.svc.Revoke(r.Context(), by, r.PathValue("site"), r.PathValue("agent")); err != nil {
		writeError(w, "revoking an agent", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleTunnel opens a tunnel, then turns its own connection into it.
func (s *HTTPServer) handleTunnel(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Upgrade") != agentlink.UpgradeProtocol {
		w.Header().Set("Upgrade", agentlink.UpgradeProtocol)
		http.Error(w, "this route opens a tunnel", http.StatusUpgradeRequired)
		return
	}
	var in agentlink.TunnelRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, agentlink.MaxMessage)).Decode(&in); err != nil {
		writeJSON(w, http.StatusBadRequest, agentlink.TunnelError{Code: agentlink.CodeInvalid})
		return
	}
	// A rotation is the Vault's to ask for, and a proxy always connects for a session.
	if caller, known := mtls.CallerFrom(r.Context()); known && (caller == mtls.PasswordVault) != (in.Purpose != "") {
		writeJSON(w, http.StatusBadRequest, agentlink.TunnelError{Code: agentlink.CodeInvalid})
		return
	}
	tunnel, err := s.hub.Open(r.Context(), in)
	if err != nil {
		refused := &agentlink.TunnelError{Code: agentlink.CodeUnavailable}
		_ = errors.As(err, &refused)
		writeJSON(w, tunnelStatus(refused.Code), refused)
		return
	}
	conn, buffered, err := http.NewResponseController(w).Hijack()
	if err != nil || buffered.Reader.Buffered() > 0 { // the proxy waits for the answer before it sends
		log.Printf("agent-control: %s: its connection could not become a tunnel: %v", in.For(), err)
		_ = tunnel.Conn.Close()
		if conn != nil {
			_ = conn.Close()
		}
		tunnel.Done(0, 0)
		return
	}
	if _, err := conn.Write([]byte("HTTP/1.1 101 Switching Protocols\r\nConnection: Upgrade\r\nUpgrade: " + agentlink.UpgradeProtocol + "\r\n\r\n")); err != nil {
		_ = conn.Close()
		_ = tunnel.Conn.Close()
		tunnel.Done(0, 0)
		return
	}
	tunnel.Done(agentlink.Relay(conn, tunnel.Conn))
}

func tunnelStatus(code string) int {
	switch code {
	case agentlink.CodeInvalid:
		return http.StatusBadRequest
	case agentlink.CodeUnknownSite:
		return http.StatusNotFound
	case agentlink.CodeTargetRefused:
		return http.StatusForbidden
	case agentlink.CodeTargetUnreachable:
		return http.StatusBadGateway
	}
	return http.StatusServiceUnavailable
}

// writeError tells a person what they can do about it, and keeps the rest for the log.
func writeError(w http.ResponseWriter, doing string, err error) {
	status := 0
	switch {
	case errors.Is(err, application.ErrAuditUnavailable):
		log.Printf("agent-control: %s: %v", doing, err)
		http.Error(w, application.ErrAuditUnavailable.Error(), http.StatusServiceUnavailable)
		return
	case errors.Is(err, application.ErrAccessDenied):
		status = http.StatusForbidden
	case errors.Is(err, application.ErrBadName), errors.Is(err, application.ErrBadDescription):
		status = http.StatusBadRequest
	case errors.Is(err, domain.ErrNotFound):
		status = http.StatusNotFound
	case errors.Is(err, domain.ErrAlreadyExists), errors.Is(err, domain.ErrTooManyAgents), errors.Is(err, domain.ErrAlreadyIn):
		status = http.StatusConflict
	default:
		log.Printf("agent-control: %s: %v", doing, err)
		http.Error(w, "unavailable: try again shortly", http.StatusServiceUnavailable)
		return
	}
	http.Error(w, err.Error(), status)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
