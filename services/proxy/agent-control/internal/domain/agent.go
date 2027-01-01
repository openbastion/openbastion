// Package domain holds the sites, their agents, and what storing them must offer (ADR-0250).
package domain

import (
	"context"
	"errors"
	"time"
)

var (
	ErrNotFound      = errors.New("not found")
	ErrAlreadyExists = errors.New("already exists")
	ErrTooManyAgents = errors.New("this site has as many agents as it may")
	ErrAlreadyIn     = errors.New("this agent is already enrolled: revoke it and declare another")
	ErrBadToken      = errors.New("the enrolment token is unknown, used or expired")
	ErrKeyTaken      = errors.New("this key belongs to another agent")
)

// Site is a remote network whose targets are reached through its agents.
type Site struct {
	Name        string
	Description string
	CreatedBy   string
	CreatedAt   time.Time
}

// Agent is a declared agent. KeySHA256 is empty until it enrols.
type Agent struct {
	ID             string
	Site           string
	Name           string
	KeySHA256      string
	TokenSHA256    string
	TokenExpiresAt time.Time
	CreatedBy      string
	CreatedAt      time.Time
	EnrolledAt     *time.Time
	RevokedBy      string
	RevokedAt      *time.Time
}

// Presence is one agent connected to one instance of Agent Control.
type Presence struct {
	AgentID  string
	Instance string
	Waiting  int
	Tunnels  int
	Version  string // as the agent says
	Arch     string // as the agent says
	Since    time.Time
}

// Store keeps the sites and the agents.
type Store interface {
	CreateSite(ctx context.Context, s Site) error
	Site(ctx context.Context, name string) (Site, error)
	Sites(ctx context.Context) ([]Site, error)

	// DeclareAgent adds a, unless its site holds limit agents that are not revoked.
	DeclareAgent(ctx context.Context, a Agent, limit int) error
	// Agent is the agent of that name that is not revoked.
	Agent(ctx context.Context, site, name string) (Agent, error)
	// Agents are all those of every site, the revoked ones included.
	Agents(ctx context.Context) ([]Agent, error)
	// ReplaceToken gives an agent that has not enrolled another token: the former is worth nothing.
	ReplaceToken(ctx context.Context, id, tokenSHA256 string, expiresAt time.Time) error
	// AgentByToken is the agent waiting for that token, expired or not.
	AgentByToken(ctx context.Context, tokenSHA256 string) (Agent, error)
	// Enrol gives the agent its key and uses the token up, in one step: ErrBadToken if somebody did
	// before, or if it expired; ErrKeyTaken if any agent, revoked ones included, has that key.
	Enrol(ctx context.Context, id, tokenSHA256, keySHA256 string) error
	Revoke(ctx context.Context, id, by string) error

	// Enrolled are the agents that may connect: with a key, not revoked.
	Enrolled(ctx context.Context) ([]Agent, error)
	// MayConnect says whether that agent still may.
	MayConnect(ctx context.Context, id string) (bool, error)

	// Beat says that instance runs, with the agents connected to it, and counts the instances that run.
	Beat(ctx context.Context, instance string, connected []Presence) (instances int, err error)
	// Leave says that instance stops.
	Leave(ctx context.Context, instance string) error
	// Connected are the agents connected to the instances that run.
	Connected(ctx context.Context) ([]Presence, error)

	// WatchSites notes the sites none of whose enrolled agents is connected, and calls tell, once over all
	// the instances, for each that has been so for after (0: for none), then again when one of its agents
	// is back. What tell refuses is told again the next time.
	WatchSites(ctx context.Context, after time.Duration, tell func(Outage) error) error
	// Down are the sites noted by WatchSites, and since when.
	Down(ctx context.Context) (map[string]time.Time, error)
}

// Outage is a site nobody can reach, or could not until now.
type Outage struct {
	Site  string
	Since time.Time
	Over  bool
}

// Event is an event for the audit. Its text says nothing an agent could have written unmarked.
type Event struct {
	ActorID      string
	Action       string
	ResourceType string
	ResourceID   string
	Details      map[string]string
	Success      bool
}
