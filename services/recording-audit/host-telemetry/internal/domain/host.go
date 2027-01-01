// Package domain holds the hosts a Security Agent watches, what it saw there, and what storing both must
// offer (ADR-0251).
package domain

import (
	"context"
	"errors"
	"time"

	"github.com/openbastion/openbastion/pkg/agentlink/hostevents"
)

var (
	ErrNotFound      = errors.New("not found")
	ErrAlreadyExists = errors.New("already exists")
	ErrAddressTaken  = errors.New("another host of this site has one of these addresses")
	ErrAlreadyIn     = errors.New("this agent is already enrolled: revoke it and declare the host again")
	ErrBadToken      = errors.New("the enrolment token is unknown, used or expired")
	ErrKeyTaken      = errors.New("this key belongs to another agent")
)

// Host is a declared host, and its agent: it has one. KeySHA256 is empty until it enrols.
type Host struct {
	ID             string
	Name           string
	Site           string   // of the accounts that target it; empty: reached directly
	Addresses      []string // as those accounts name them
	KeySHA256      string
	TokenSHA256    string
	TokenExpiresAt time.Time
	CreatedBy      string
	CreatedAt      time.Time
	EnrolledAt     *time.Time
	RevokedBy      string
	RevokedAt      *time.Time

	LastEvent  int64
	LastSeenAt *time.Time
	Silent     bool
	Version    string // as the agent says, like the two below
	Arch       string
	Behind     int // how late it reads its journal, in seconds
}

// What an agent may send: that many events at once, then so many a second. An empty batch counts for one.
const (
	BudgetBurst     = 20000
	BudgetPerSecond = 10
)

// Taken is what became of a batch. Wait: nothing was, the agent sent too much. Otherwise Kept, or what the
// store holds instead of what the batch expected.
type Taken struct {
	Kept   bool
	Wait   time.Duration
	Last   int64
	SHA256 string
	LastAt time.Time
}

// Seen is an event as it was kept. What it says is the agent's, its host and ReceivedAt are not.
type Seen struct {
	ID         int64
	Host       string
	ReceivedAt time.Time
	hostevents.Event
	Origin       string // of a login
	OriginReason string // why the session it claims was not recognised
}

// Where a login came from (ADR-0251 §18): never more than is known.
const (
	OriginSession = "session" // the Session Broker recognises the session its certificate names
	OriginBastion = "bastion" // from an address declared as OpenBastion's: which session, nobody knows
	OriginOutside = "outside" // everything else
	OriginPending = "pending" // its certificate names a session, and the Broker has not answered yet
)

// Claim is a login whose certificate names a session, as the Broker must be asked about it.
type Claim struct {
	EventID    int64
	ReceivedAt time.Time
	HostID     string
	Site       string
	Addresses  []string
	hostevents.Event
}

// Filter says which events are read: the latest first, of a period of the hosts' own clocks.
type Filter struct {
	From, To                     time.Time
	Host, Kind, Account, Address string
	Origin                       string
	Limit                        int
	// The last one already read, if any.
	BeforeAt time.Time
	BeforeID int64
}

// The alerts of a host.
const (
	AlertSilent   = "host.agent_silent"
	AlertBack     = "host.agent_back"
	AlertConflict = "host.agent_conflict"
	AlertLost     = "host.collection_lost"
	AlertOutside  = "host.login_outside_bastion"

	// AlertAgain is how long AlertConflict and AlertLost are not repeated.
	AlertAgain = time.Hour
	// OutsideAgain is how long AlertOutside is not: the next one then says how many there were.
	OutsideAgain = 10 * time.Minute
)

// Alert waits to be said on the audit trail.
type Alert struct {
	HostID, Host, Action string
	Details              map[string]string
}

// Store keeps the hosts and the events.
type Store interface {
	// Declare adds h, unless a host that is not revoked has its name, or one of its addresses on its site.
	Declare(ctx context.Context, h Host) error
	// Host is the host of that name that is not revoked.
	Host(ctx context.Context, name string) (Host, error)
	// Hosts are all of them, the revoked ones included.
	Hosts(ctx context.Context) ([]Host, error)
	// ReplaceToken gives a host whose agent has not enrolled another token: the former is worth nothing.
	ReplaceToken(ctx context.Context, id, tokenSHA256 string, expiresAt time.Time) error
	// HostByToken is the host waiting for that token, expired or not.
	HostByToken(ctx context.Context, tokenSHA256 string) (Host, error)
	// Enrol gives the agent its key and uses the token up, in one step: ErrBadToken if somebody did
	// before, or if it expired; ErrKeyTaken if any host, revoked ones included, has that key.
	Enrol(ctx context.Context, id, tokenSHA256, keySHA256 string) error
	Revoke(ctx context.Context, id, by string) error
	// HostByKey is the host of that key, unless it is revoked.
	HostByKey(ctx context.Context, keySHA256 string) (Host, error)

	// Take keeps a batch of the host id, whole or not at all, if it is what comes next or what was kept
	// last. It raises the alerts that the batch calls for. ErrNotFound: the host is revoked.
	// origin says where a login came from.
	Take(ctx context.Context, id string, b hostevents.Batch, sha256 string, origin func(hostevents.Event) string) (Taken, error)
	// Claims are logins that wait for the Broker, at most perHost of one host: no host makes the others
	// wait. Those nobody was asked about come first.
	Claims(ctx context.Context, perHost int) ([]Claim, error)
	// Settle keeps the answer, and raises the alert it calls for; once over all the instances.
	Settle(ctx context.Context, c Claim, origin, reason string) error
	// Postpone puts a claim nobody could answer for behind the others.
	Postpone(ctx context.Context, c Claim) error
	Search(ctx context.Context, f Filter) ([]Seen, error)

	// NoteSilent raises an alert for each host not heard for after, nor since heard.
	NoteSilent(ctx context.Context, after time.Duration, heard time.Time) error
	// Tell gives one waiting alert to tell, once over all the instances, and keeps it if tell fails.
	Tell(ctx context.Context, tell func(Alert) error) (told bool, err error)
	// Prepare makes room for the days to come, and removes the events that came over days days ago.
	Prepare(ctx context.Context, days int) error
}

// Event is an event for the audit.
type Event struct {
	ActorID      string
	Action       string
	ResourceType string
	ResourceID   string
	Details      map[string]string
	Success      bool
}
