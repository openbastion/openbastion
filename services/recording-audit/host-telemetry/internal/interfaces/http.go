// Package interfaces serves the two ports of Host Telemetry: the internal one, for the Gateway, and the
// public one, for the agents (ADR-0251).
package interfaces

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/openbastion/openbastion/services/recording-audit/host-telemetry/internal/application"
	"github.com/openbastion/openbastion/services/recording-audit/host-telemetry/internal/domain"
)

const maxBody = 16 << 10

// Joining is what an agent needs besides its token to find and recognise this installation.
type Joining struct {
	Server      string // host:port of the public port, as the hosts reach it
	TrustDomain string
	Authority   func() (string, error) // the certificates of the installation's authority, in PEM
}

// HTTPServer is the internal port.
type HTTPServer struct {
	svc  *application.Service
	join Joining
}

func NewHTTPServer(svc *application.Service, join Joining) *HTTPServer {
	return &HTTPServer{svc: svc, join: join}
}

func (s *HTTPServer) Routes() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /host-telemetry/v1/hosts", s.handleHosts)
	mux.HandleFunc("POST /host-telemetry/v1/hosts", s.handleDeclare)
	mux.HandleFunc("POST /host-telemetry/v1/hosts/{host}/enrollment", s.handleNewToken)
	mux.HandleFunc("POST /host-telemetry/v1/hosts/{host}/revocation", s.handleRevoke)
	mux.HandleFunc("POST /host-telemetry/v1/events/search", s.handleSearch)
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	return mux
}

// As docs/api/rest/openapi.yaml has it under /hosts and /host-events.

type actorRequest struct {
	ActorID    string   `json:"actorId"`
	ActorRoles []string `json:"actorRoles"`
}

func (a actorRequest) actor() (application.Actor, bool) {
	return application.Actor{ID: a.ActorID, Roles: a.ActorRoles}, a.ActorID != ""
}

type declareRequest struct {
	actorRequest
	Name      string   `json:"name"`
	Site      string   `json:"site"`
	Addresses []string `json:"addresses"`
}

type searchRequest struct {
	actorRequest
	From    time.Time `json:"from"`
	To      time.Time `json:"to"`
	Host    string    `json:"host"`
	Kind    string    `json:"kind"`
	Account string    `json:"account"`
	Address string    `json:"address"`
	Origin  string    `json:"origin"`
	Limit   int       `json:"limit"`
	Cursor  string    `json:"cursor"`
}

type hostResponse struct {
	ID            string     `json:"id"`
	Name          string     `json:"name"`
	Site          string     `json:"site"`
	Addresses     []string   `json:"addresses"`
	Status        string     `json:"status"` // pending, reporting, silent or revoked
	KeySHA256     string     `json:"keySha256,omitempty"`
	CreatedBy     string     `json:"createdBy"`
	CreatedAt     time.Time  `json:"createdAt"`
	EnrolledAt    *time.Time `json:"enrolledAt,omitempty"`
	RevokedBy     string     `json:"revokedBy,omitempty"`
	RevokedAt     *time.Time `json:"revokedAt,omitempty"`
	LastSeenAt    *time.Time `json:"lastSeenAt,omitempty"`
	AgentVersion  string     `json:"agentVersion,omitempty"`
	AgentArch     string     `json:"agentArch,omitempty"`
	BehindSeconds int        `json:"behindSeconds"`
}

type enrollment struct {
	Server      string    `json:"server"`
	TrustDomain string    `json:"trustDomain"`
	Authority   string    `json:"authority"`
	Token       string    `json:"token"`
	ExpiresAt   time.Time `json:"expiresAt"`
}

type enrollmentResponse struct {
	Host       hostResponse `json:"host"`
	Enrollment enrollment   `json:"enrollment"`
}

type eventResponse struct {
	ID         int64      `json:"id"`
	Host       string     `json:"host"`
	ReceivedAt time.Time  `json:"receivedAt"`
	Kind       string     `json:"kind"`
	At         time.Time  `json:"at"`
	Until      *time.Time `json:"until,omitempty"`
	Account    string     `json:"account,omitempty"`
	Target     string     `json:"target,omitempty"`
	Method     string     `json:"method,omitempty"`
	Address    string     `json:"address,omitempty"`
	Port       int        `json:"port,omitempty"`
	Key        string     `json:"key,omitempty"`
	// Origin of a login: session, bastion, outside or pending; absent, it was kept before anybody looked.
	Origin string `json:"origin,omitempty"`
	// ClaimedSession: the session an ephemeral certificate names. Only Origin session confirms it, and
	// ClaimRefused says why another does not.
	ClaimedSession string        `json:"claimedSession,omitempty"`
	ClaimRefused   string        `json:"claimRefused,omitempty"`
	Program        string        `json:"program,omitempty"`
	Refused        bool          `json:"refused,omitempty"`
	Reason         string        `json:"reason,omitempty"`
	Count          int           `json:"count,omitempty"`
	UID            *int64        `json:"uid,omitempty"`
	File           *fileResponse `json:"file,omitempty"`
	Watch          string        `json:"watch,omitempty"`
}

// fileResponse is what the system of the host says of a watched file.
type fileResponse struct {
	Path     string     `json:"path"`
	State    string     `json:"state"` // created, changed or removed
	Owner    string     `json:"owner,omitempty"`
	Mode     string     `json:"mode,omitempty"`
	Size     int64      `json:"size"`
	Modified *time.Time `json:"modifiedAt,omitempty"`
	SHA256   string     `json:"sha256,omitempty"`
}

func toHost(h domain.Host) hostResponse {
	out := hostResponse{ID: h.ID, Name: h.Name, Site: h.Site, Addresses: h.Addresses, KeySHA256: h.KeySHA256, CreatedBy: h.CreatedBy, CreatedAt: h.CreatedAt,
		EnrolledAt: h.EnrolledAt, RevokedBy: h.RevokedBy, RevokedAt: h.RevokedAt, LastSeenAt: h.LastSeenAt, AgentVersion: h.Version, AgentArch: h.Arch, BehindSeconds: h.Behind}
	switch {
	case h.RevokedAt != nil:
		out.Status = "revoked"
	case h.KeySHA256 == "":
		out.Status = "pending"
	case h.Silent || h.LastSeenAt == nil || time.Since(*h.LastSeenAt) > application.SilentAfter:
		out.Status = "silent"
	default:
		out.Status = "reporting"
	}
	return out
}

func toEvent(e domain.Seen) eventResponse {
	out := eventResponse{ID: e.ID, Host: e.Host, ReceivedAt: e.ReceivedAt.UTC(), Kind: e.Kind, At: e.At.UTC(), Account: e.Account, Target: e.Target, Method: e.Method,
		Address: e.Address, Port: e.Port, Key: e.Key, Origin: e.Origin, ClaimedSession: e.Session, ClaimRefused: e.OriginReason, Program: e.Program, Refused: e.Refused, Reason: e.Reason, Count: e.Count, UID: e.UID, Watch: e.Watch}
	if f := e.File; f != nil {
		out.File = &fileResponse{Path: f.Path, State: f.State, Owner: f.Owner, Mode: f.Mode, Size: f.Size, SHA256: f.SHA256}
		if !f.Modified.IsZero() {
			modified := f.Modified.UTC()
			out.File.Modified = &modified
		}
	}
	if !e.Until.IsZero() {
		until := e.Until.UTC()
		out.Until = &until
	}
	return out
}

func (s *HTTPServer) handleHosts(w http.ResponseWriter, r *http.Request) {
	var roles []string
	if v := r.URL.Query().Get("actorRoles"); v != "" {
		roles = strings.Split(v, ",")
	}
	hosts, err := s.svc.Hosts(r.Context(), application.Actor{Roles: roles})
	if err != nil {
		writeError(w, "reading the hosts", err)
		return
	}
	items := make([]hostResponse, 0, len(hosts))
	for _, h := range hosts {
		items = append(items, toHost(h))
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items})
}

// read reads who asks, and what. False: the answer is written.
func read(w http.ResponseWriter, r *http.Request, in interface {
	actor() (application.Actor, bool)
}) (application.Actor, bool) {
	err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody)).Decode(in)
	by, ok := in.actor()
	if err != nil || !ok {
		http.Error(w, "invalid request", http.StatusBadRequest)
		return by, false
	}
	return by, true
}

func (s *HTTPServer) handleDeclare(w http.ResponseWriter, r *http.Request) {
	var in declareRequest
	if by, ok := read(w, r, &in); ok {
		s.enrollment(w, r, http.StatusCreated, func(ctx context.Context) (application.Enrollment, error) {
			return s.svc.Declare(ctx, by, in.Name, in.Site, in.Addresses)
		})
	}
}

func (s *HTTPServer) handleNewToken(w http.ResponseWriter, r *http.Request) {
	var in actorRequest
	if by, ok := read(w, r, &in); ok {
		s.enrollment(w, r, http.StatusOK, func(ctx context.Context) (application.Enrollment, error) {
			return s.svc.NewToken(ctx, by, r.PathValue("host"))
		})
	}
}

func (s *HTTPServer) enrollment(w http.ResponseWriter, r *http.Request, status int, issue func(context.Context) (application.Enrollment, error)) {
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
	writeJSON(w, status, enrollmentResponse{Host: toHost(e.Host),
		Enrollment: enrollment{Server: s.join.Server, TrustDomain: s.join.TrustDomain, Authority: authority, Token: e.Token, ExpiresAt: e.ExpiresAt}})
}

func (s *HTTPServer) handleRevoke(w http.ResponseWriter, r *http.Request) {
	var in actorRequest
	by, ok := read(w, r, &in)
	if !ok {
		return
	}
	if err := s.svc.Revoke(r.Context(), by, r.PathValue("host")); err != nil {
		writeError(w, "revoking an agent", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *HTTPServer) handleSearch(w http.ResponseWriter, r *http.Request) {
	var in searchRequest
	by, ok := read(w, r, &in)
	if !ok {
		return
	}
	page, err := s.svc.Read(r.Context(), by, application.Query{From: in.From, To: in.To, Host: in.Host, Kind: in.Kind, Account: in.Account, Address: in.Address, Origin: in.Origin, Limit: in.Limit, Cursor: in.Cursor})
	if err != nil {
		writeError(w, "reading the events", err)
		return
	}
	items := make([]eventResponse, 0, len(page.Events))
	for _, e := range page.Events {
		items = append(items, toEvent(e))
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "nextCursor": page.Next})
}

// writeError tells a person what they can do about it, and keeps the rest for the log.
func writeError(w http.ResponseWriter, doing string, err error) {
	status := 0
	switch {
	case errors.Is(err, application.ErrAuditUnavailable):
		log.Printf("host-telemetry: %s: %v", doing, err)
		http.Error(w, application.ErrAuditUnavailable.Error(), http.StatusServiceUnavailable)
		return
	case errors.Is(err, application.ErrAccessDenied):
		status = http.StatusForbidden
	case errors.Is(err, application.ErrBadName), errors.Is(err, application.ErrBadAddresses), errors.Is(err, application.ErrBadFilter):
		status = http.StatusBadRequest
	case errors.Is(err, domain.ErrNotFound):
		status = http.StatusNotFound
	case errors.Is(err, domain.ErrAlreadyExists), errors.Is(err, domain.ErrAddressTaken), errors.Is(err, domain.ErrAlreadyIn):
		status = http.StatusConflict
	default:
		log.Printf("host-telemetry: %s: %v", doing, err)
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
