// Package application declares the sites and their agents, enrols and revokes them, and opens the tunnels
// (ADR-0250).
package application

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/openbastion/openbastion/pkg/agentlink"
	"github.com/openbastion/openbastion/services/proxy/agent-control/internal/domain"
)

// TokenLifetime is how long an enrolment token is worth something.
const TokenLifetime = 10 * time.Minute

// maxDescription bounds the description of a site, in bytes.
const maxDescription = 256

var (
	ErrAccessDenied     = errors.New("access denied")
	ErrUnavailable      = errors.New("unavailable")
	ErrAuditUnavailable = errors.New("the audit does not answer: nothing was done")
	ErrBadName          = errors.New("a name is 1 to 63 lowercase letters, digits and dashes, and neither begins nor ends with a dash")
	ErrBadDescription   = fmt.Errorf("a description is at most %d bytes on one line", maxDescription)
)

// Authorizer answers whether somebody with these roles may do action on resource.
type Authorizer interface {
	CheckAccess(ctx context.Context, actorRoles []string, resource, action string) (allowed bool, reason string, err error)
}

// Auditor writes an event, and returns once it is kept.
type Auditor interface {
	Emit(ctx context.Context, e domain.Event) error
}

// Actor is who asks, as the Gateway verified it.
type Actor struct {
	ID    string
	Roles []string
}

// The actions on a site, on the resource agent-site:{name}, or agent-site:* for all of them.
const (
	ActionRead   = "agent:site:read"
	ActionManage = "agent:site:manage"
)

// Service administers the sites and their agents.
type Service struct {
	store domain.Store
	authz Authorizer
	audit Auditor
	hub   *Hub
	now   func() time.Time
}

func NewService(store domain.Store, authz Authorizer, audit Auditor, hub *Hub) *Service {
	return &Service{store: store, authz: authz, audit: audit, hub: hub, now: time.Now}
}

func (s *Service) allow(ctx context.Context, by Actor, site, action string) error {
	allowed, reason, err := s.authz.CheckAccess(ctx, by.Roles, "agent-site:"+site, action)
	if err != nil {
		return fmt.Errorf("%w: checking access: %w", ErrUnavailable, err)
	}
	if !allowed {
		return fmt.Errorf("%w: %s", ErrAccessDenied, reason)
	}
	return nil
}

// record writes the event of a change before it is made.
func (s *Service) record(ctx context.Context, e domain.Event) error {
	if err := s.audit.Emit(ctx, e); err != nil {
		return fmt.Errorf("%w: %w", ErrAuditUnavailable, err)
	}
	return nil
}

// undone says that a change whose event was written did not happen after all.
func (s *Service) undone(ctx context.Context, e domain.Event) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), auditTimeout)
	defer cancel()
	e.Success = false
	_ = s.audit.Emit(ctx, e)
}

// CreateSite declares a site.
func (s *Service) CreateSite(ctx context.Context, by Actor, name, description string) (domain.Site, error) {
	if !agentlink.ValidName(name) {
		return domain.Site{}, ErrBadName
	}
	if len(description) > maxDescription || !utf8.ValidString(description) || strings.ContainsFunc(description, unicode.IsControl) {
		return domain.Site{}, ErrBadDescription
	}
	if err := s.allow(ctx, by, name, ActionManage); err != nil {
		return domain.Site{}, err
	}
	switch _, err := s.store.Site(ctx, name); {
	case err == nil:
		return domain.Site{}, domain.ErrAlreadyExists
	case !errors.Is(err, domain.ErrNotFound):
		return domain.Site{}, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	event := domain.Event{ActorID: by.ID, Action: "agent.site_created", ResourceType: "agent_site", ResourceID: name, Success: true}
	if err := s.record(ctx, event); err != nil {
		return domain.Site{}, err
	}
	site := domain.Site{Name: name, Description: description, CreatedBy: by.ID, CreatedAt: s.now().UTC()}
	if err := s.store.CreateSite(ctx, site); err != nil {
		s.undone(ctx, event)
		return domain.Site{}, known(err)
	}
	return site, nil
}

// SiteExists says whether an account may name that site.
func (s *Service) SiteExists(ctx context.Context, name string) (bool, error) {
	_, err := s.store.Site(ctx, name)
	if errors.Is(err, domain.ErrNotFound) {
		return false, nil
	}
	return err == nil, err
}

// AgentState is an agent and where it is connected.
type AgentState struct {
	domain.Agent
	Presence []domain.Presence
}

// SiteState is a site and its agents.
type SiteState struct {
	domain.Site
	DownSince time.Time // zero: an agent is connected, or none ever enrolled
	Agents    []AgentState
}

// Sites are all the sites, with their agents.
func (s *Service) Sites(ctx context.Context, by Actor) ([]SiteState, error) {
	if err := s.allow(ctx, by, "*", ActionRead); err != nil {
		return nil, err
	}
	sites, err := s.store.Sites(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	agents, err := s.store.Agents(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	connected, err := s.store.Connected(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	down, err := s.store.Down(ctx)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	presence := map[string][]domain.Presence{}
	for _, p := range connected {
		presence[p.AgentID] = append(presence[p.AgentID], p)
	}
	bySite := map[string][]AgentState{}
	for _, a := range agents {
		state := AgentState{Agent: a}
		if a.RevokedAt == nil {
			state.Presence = presence[a.ID]
		}
		bySite[a.Site] = append(bySite[a.Site], state)
	}
	out := make([]SiteState, 0, len(sites))
	for _, site := range sites {
		out = append(out, SiteState{Site: site, DownSince: down[site.Name], Agents: bySite[site.Name]})
	}
	return out, nil
}

// Enrollment is what an agent needs to enrol, said once.
type Enrollment struct {
	Agent     domain.Agent
	Token     string
	ExpiresAt time.Time
}

// DeclareAgent adds an agent to a site, and gives the token it will enrol with.
func (s *Service) DeclareAgent(ctx context.Context, by Actor, site, name string) (Enrollment, error) {
	if !agentlink.ValidName(site) || !agentlink.ValidName(name) {
		return Enrollment{}, ErrBadName
	}
	if err := s.allow(ctx, by, site, ActionManage); err != nil {
		return Enrollment{}, err
	}
	if _, err := s.store.Site(ctx, site); err != nil {
		return Enrollment{}, known(err)
	}
	token, hash := newToken()
	agent := domain.Agent{ID: "agt_" + randomHex(12), Site: site, Name: name, TokenSHA256: hash,
		TokenExpiresAt: s.now().Add(TokenLifetime).UTC(), CreatedBy: by.ID, CreatedAt: s.now().UTC()}
	event := agentEvent(by.ID, "agent.declared", agent, map[string]string{"token_expires_at": agent.TokenExpiresAt.Format(time.RFC3339)})
	if err := s.record(ctx, event); err != nil {
		return Enrollment{}, err
	}
	if err := s.store.DeclareAgent(ctx, agent, agentlink.MaxAgents); err != nil {
		s.undone(ctx, event)
		return Enrollment{}, known(err)
	}
	return Enrollment{Agent: agent, Token: token, ExpiresAt: agent.TokenExpiresAt}, nil
}

// NewToken gives an agent that has not enrolled another token.
func (s *Service) NewToken(ctx context.Context, by Actor, site, name string) (Enrollment, error) {
	agent, err := s.managed(ctx, by, site, name)
	if err != nil {
		return Enrollment{}, err
	}
	if agent.KeySHA256 != "" {
		return Enrollment{}, domain.ErrAlreadyIn
	}
	token, hash := newToken()
	expires := s.now().Add(TokenLifetime).UTC()
	event := agentEvent(by.ID, "agent.token_issued", agent, map[string]string{"token_expires_at": expires.Format(time.RFC3339)})
	if err := s.record(ctx, event); err != nil {
		return Enrollment{}, err
	}
	if err := s.store.ReplaceToken(ctx, agent.ID, hash, expires); err != nil {
		s.undone(ctx, event)
		return Enrollment{}, known(err)
	}
	return Enrollment{Agent: agent, Token: token, ExpiresAt: expires}, nil
}

// Revoke takes an agent off the register, and cuts what it holds: here at once, on the other instances
// when they read the register again.
func (s *Service) Revoke(ctx context.Context, by Actor, site, name string) error {
	agent, err := s.managed(ctx, by, site, name)
	if err != nil {
		return err
	}
	event := agentEvent(by.ID, "agent.revoked", agent, nil)
	if err := s.record(ctx, event); err != nil {
		return err
	}
	if err := s.store.Revoke(ctx, agent.ID, by.ID); err != nil {
		s.undone(ctx, event)
		return known(err)
	}
	s.hub.Cut(agent.ID, ReasonRevoked)
	return nil
}

func (s *Service) managed(ctx context.Context, by Actor, site, name string) (domain.Agent, error) {
	if !agentlink.ValidName(site) || !agentlink.ValidName(name) {
		return domain.Agent{}, ErrBadName
	}
	if err := s.allow(ctx, by, site, ActionManage); err != nil {
		return domain.Agent{}, err
	}
	agent, err := s.store.Agent(ctx, site, name)
	return agent, known(err)
}

// Enrol gives an agent its key, for the token it was declared with. The refusal of a token nobody knows
// is not audited: anyone may send one.
func (s *Service) Enrol(ctx context.Context, token, key, version string) (domain.Agent, error) {
	hash := hashToken(token)
	agent, err := s.store.AgentByToken(ctx, hash)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.Agent{}, domain.ErrBadToken
		}
		return domain.Agent{}, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	event := agentEvent("", "agent.enrolled", agent, map[string]string{"key_sha256": key})
	if version != "" {
		event.Details["agent_said_version"] = version
	}
	if !s.now().Before(agent.TokenExpiresAt) {
		s.undone(ctx, event)
		return domain.Agent{}, domain.ErrBadToken
	}
	if err := s.record(ctx, event); err != nil {
		return domain.Agent{}, err
	}
	if err := s.store.Enrol(ctx, agent.ID, hash, key); err != nil {
		s.undone(ctx, event)
		return domain.Agent{}, known(err)
	}
	s.hub.Refresh(ctx) // it connects right after
	return agent, nil
}

// known keeps the errors a person may read, and says of any other that the service is unavailable.
func known(err error) error {
	for _, e := range []error{nil, domain.ErrNotFound, domain.ErrAlreadyExists, domain.ErrTooManyAgents, domain.ErrAlreadyIn, domain.ErrBadToken, domain.ErrKeyTaken} {
		if errors.Is(err, e) {
			return err
		}
	}
	return fmt.Errorf("%w: %w", ErrUnavailable, err)
}

func agentEvent(actor, action string, a domain.Agent, more map[string]string) domain.Event {
	details := map[string]string{"site": a.Site, "agent": a.Name}
	for k, v := range more {
		details[k] = v
	}
	return domain.Event{ActorID: actor, Action: action, ResourceType: "agent", ResourceID: a.ID, Details: details, Success: true}
}

func newToken() (token, hash string) {
	var raw [32]byte
	_, _ = rand.Read(raw[:])
	token = "oba_" + base64.RawURLEncoding.EncodeToString(raw[:])
	return token, hashToken(token)
}

func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func randomHex(n int) string {
	raw := make([]byte, n)
	_, _ = rand.Read(raw)
	return hex.EncodeToString(raw)
}
