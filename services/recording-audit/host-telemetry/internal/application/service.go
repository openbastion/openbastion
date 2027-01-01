// Package application declares the hosts, enrols and revokes their agents, takes what they send and lets it
// be read (ADR-0251).
package application

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/openbastion/openbastion/pkg/agentlink"
	"github.com/openbastion/openbastion/pkg/agentlink/hostevents"
	"github.com/openbastion/openbastion/services/recording-audit/host-telemetry/internal/domain"
)

const (
	// TokenLifetime is how long an enrolment token is worth something.
	TokenLifetime = 10 * time.Minute
	// SilentAfter is how long an agent, that gives a sign of life a minute, may say nothing.
	SilentAfter = 5 * time.Minute

	maxAddresses = 16
	maxPeriod    = 366 * 24 * time.Hour
	// DefaultLimit and MaxLimit bound the events of one answer.
	DefaultLimit = 100
	MaxLimit     = 500

	auditTimeout = 5 * time.Second
)

var (
	ErrAccessDenied     = errors.New("access denied")
	ErrUnavailable      = errors.New("unavailable")
	ErrAuditUnavailable = errors.New("the audit does not answer: nothing was done")
	ErrBadName          = errors.New("a name is 1 to 63 lowercase letters, digits and dashes, and neither begins nor ends with a dash")
	ErrBadAddresses     = fmt.Errorf("a host has 1 to %d addresses: names or IP addresses, as its accounts have them, without a port", maxAddresses)
	ErrBadFilter        = errors.New("the period, the filter or the cursor cannot be used")
)

// Authorizer answers whether somebody with these roles may do action on resource.
type Authorizer interface {
	CheckAccess(ctx context.Context, actorRoles []string, resource, action string) (allowed bool, reason string, err error)
}

// Auditor writes an event, and returns once it is kept.
type Auditor interface {
	Emit(ctx context.Context, e domain.Event) error
}

// Broker knows the sessions. Recognise says whether a login is the session its certificate names, and if
// not, why in a word; an error is no answer.
type Broker interface {
	Recognise(ctx context.Context, c domain.Claim) (recognised bool, why string, err error)
}

// Actor is who asks, as the Gateway verified it.
type Actor struct {
	ID    string
	Roles []string
}

// The actions. Who may administer the agents, on host-agent:{name}, cannot for that read what they say, on
// host-telemetry:{name}: two resources, so that no pattern for the one gives the other.
const (
	ActionRead      = "host:agent:read"
	ActionManage    = "host:agent:manage"
	ActionTelemetry = "host:telemetry:read"
)

// Service is Host Telemetry.
type Service struct {
	store domain.Store
	authz Authorizer
	audit Auditor
	// broker and bastion relate a login to OpenBastion.
	broker  Broker
	bastion Bastion
	days    int // of retention
	now     func() time.Time
}

func NewService(store domain.Store, authz Authorizer, audit Auditor, broker Broker, bastion Bastion, days int) *Service {
	return &Service{store: store, authz: authz, audit: audit, broker: broker, bastion: bastion, days: days, now: time.Now}
}

func (s *Service) allow(ctx context.Context, by Actor, resource, action string) error {
	allowed, reason, err := s.authz.CheckAccess(ctx, by.Roles, resource, action)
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

// Hosts are all the hosts.
func (s *Service) Hosts(ctx context.Context, by Actor) ([]domain.Host, error) {
	if err := s.allow(ctx, by, "host-agent:*", ActionRead); err != nil {
		return nil, err
	}
	hosts, err := s.store.Hosts(ctx)
	return hosts, known(err)
}

// Enrollment is what an agent needs to enrol, said once.
type Enrollment struct {
	Host      domain.Host
	Token     string
	ExpiresAt time.Time
}

var hostName = regexp.MustCompile(`^[a-z0-9_]([a-z0-9_.-]{0,251}[a-z0-9_])?$`)

// addresses are those of a host, written one way.
func addresses(in []string) ([]string, error) {
	var out []string
	for _, a := range in {
		a = strings.ToLower(a)
		if ip, err := netip.ParseAddr(a); err == nil && ip.Zone() == "" {
			a = ip.Unmap().String()
		} else if !hostName.MatchString(a) {
			return nil, ErrBadAddresses
		}
		if !slices.Contains(out, a) {
			out = append(out, a)
		}
	}
	if len(out) == 0 || len(out) > maxAddresses {
		return nil, ErrBadAddresses
	}
	return out, nil
}

// Declare adds a host, and gives the token its agent will enrol with.
func (s *Service) Declare(ctx context.Context, by Actor, name, site string, at []string) (Enrollment, error) {
	if !agentlink.ValidName(name) || site != "" && !agentlink.ValidName(site) {
		return Enrollment{}, ErrBadName
	}
	at, err := addresses(at)
	if err != nil {
		return Enrollment{}, err
	}
	if err := s.allow(ctx, by, "host-agent:"+name, ActionManage); err != nil {
		return Enrollment{}, err
	}
	token, hash := newToken()
	h := domain.Host{ID: "hst_" + randomHex(12), Name: name, Site: site, Addresses: at, TokenSHA256: hash,
		TokenExpiresAt: s.now().Add(TokenLifetime).UTC(), CreatedBy: by.ID, CreatedAt: s.now().UTC()}
	event := hostEvent(by.ID, "host.declared", h, map[string]string{"site": site, "addresses": bounded(strings.Join(at, " ")), "token_expires_at": h.TokenExpiresAt.Format(time.RFC3339)})
	if err := s.record(ctx, event); err != nil {
		return Enrollment{}, err
	}
	if err := s.store.Declare(ctx, h); err != nil {
		s.undone(ctx, event)
		return Enrollment{}, known(err)
	}
	return Enrollment{Host: h, Token: token, ExpiresAt: h.TokenExpiresAt}, nil
}

// bounded keeps a detail within what the Audit Service takes.
func bounded(s string) string {
	if len(s) > 256 {
		return s[:253] + "..."
	}
	return s
}

// NewToken gives a host whose agent has not enrolled another token.
func (s *Service) NewToken(ctx context.Context, by Actor, name string) (Enrollment, error) {
	h, err := s.managed(ctx, by, name)
	if err != nil {
		return Enrollment{}, err
	}
	if h.KeySHA256 != "" {
		return Enrollment{}, domain.ErrAlreadyIn
	}
	token, hash := newToken()
	expires := s.now().Add(TokenLifetime).UTC()
	event := hostEvent(by.ID, "host.token_issued", h, map[string]string{"token_expires_at": expires.Format(time.RFC3339)})
	if err := s.record(ctx, event); err != nil {
		return Enrollment{}, err
	}
	if err := s.store.ReplaceToken(ctx, h.ID, hash, expires); err != nil {
		s.undone(ctx, event)
		return Enrollment{}, known(err)
	}
	return Enrollment{Host: h, Token: token, ExpiresAt: expires}, nil
}

// Revoke takes a host and its agent off the register: its next batch is refused. What it said stays until
// its term.
func (s *Service) Revoke(ctx context.Context, by Actor, name string) error {
	h, err := s.managed(ctx, by, name)
	if err != nil {
		return err
	}
	event := hostEvent(by.ID, "host.revoked", h, nil)
	if err := s.record(ctx, event); err != nil {
		return err
	}
	if err := s.store.Revoke(ctx, h.ID, by.ID); err != nil {
		s.undone(ctx, event)
		return known(err)
	}
	return nil
}

func (s *Service) managed(ctx context.Context, by Actor, name string) (domain.Host, error) {
	if !agentlink.ValidName(name) {
		return domain.Host{}, ErrBadName
	}
	if err := s.allow(ctx, by, "host-agent:"+name, ActionManage); err != nil {
		return domain.Host{}, err
	}
	h, err := s.store.Host(ctx, name)
	return h, known(err)
}

// Enrol gives an agent its key, for the token its host was declared with. The refusal of a token nobody
// knows is not audited: anyone may send one.
func (s *Service) Enrol(ctx context.Context, token, key, version string) (domain.Host, error) {
	hash := hashToken(token)
	h, err := s.store.HostByToken(ctx, hash)
	if err != nil {
		if errors.Is(err, domain.ErrNotFound) {
			return domain.Host{}, domain.ErrBadToken
		}
		return domain.Host{}, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	event := hostEvent("", "host.enrolled", h, map[string]string{"key_sha256": key})
	if version != "" {
		event.Details["agent_said_version"] = version
	}
	if !s.now().Before(h.TokenExpiresAt) {
		s.undone(ctx, event)
		return domain.Host{}, domain.ErrBadToken
	}
	if err := s.record(ctx, event); err != nil {
		return domain.Host{}, err
	}
	if err := s.store.Enrol(ctx, h.ID, hash, key); err != nil {
		s.undone(ctx, event)
		return domain.Host{}, known(err)
	}
	return h, nil
}

// Known says whether that key may send: asked at every connection.
func (s *Service) Known(ctx context.Context, key string) bool {
	_, err := s.store.HostByKey(ctx, key)
	if err != nil && !errors.Is(err, domain.ErrNotFound) {
		log.Printf("host-telemetry: the register does not answer: %v", err)
	}
	return err == nil
}

// Take keeps a batch under the name of the host that key belongs to: an agent speaks of no other.
func (s *Service) Take(ctx context.Context, key string, b hostevents.Batch, sha256 string) (domain.Taken, error) {
	h, err := s.store.HostByKey(ctx, key)
	if err != nil {
		return domain.Taken{}, known(err)
	}
	taken, err := s.store.Take(ctx, h.ID, b, sha256, func(e hostevents.Event) string { return s.origin(h.Site, e) })
	return taken, known(err)
}

// Query is what somebody wants to read. Empty texts filter nothing; without a period, the last day.
type Query struct {
	From, To                     time.Time
	Host, Kind, Account, Address string
	Origin                       string
	Limit                        int
	Cursor                       string
}

// Page is a part of the answer. Next, empty at the end, is the cursor of the following one.
type Page struct {
	Events []domain.Seen
	Next   string
}

// Read gives events, once that it was read is on the audit trail.
func (s *Service) Read(ctx context.Context, by Actor, q Query) (Page, error) {
	f, err := s.filter(q)
	if err != nil {
		return Page{}, err
	}
	on := "*"
	if f.Host != "" {
		on = f.Host
	}
	if err := s.allow(ctx, by, "host-telemetry:"+on, ActionTelemetry); err != nil {
		return Page{}, err
	}
	details := map[string]string{"from": f.From.Format(time.RFC3339), "to": f.To.Format(time.RFC3339), "limit": strconv.Itoa(f.Limit)}
	for name, value := range map[string]string{"kind": f.Kind, "account": f.Account, "address": f.Address, "origin": f.Origin, "cursor": q.Cursor} {
		if value != "" {
			details[name] = value
		}
	}
	if err := s.record(ctx, domain.Event{ActorID: by.ID, Action: "host.telemetry_read", ResourceType: "host_telemetry", ResourceID: on, Details: details, Success: true}); err != nil {
		return Page{}, err
	}
	want := f.Limit
	f.Limit++ // one more says whether there is more
	events, err := s.store.Search(ctx, f)
	if err != nil {
		return Page{}, known(err)
	}
	page := Page{Events: events}
	if len(events) > want {
		page.Events = events[:want]
		last := page.Events[want-1]
		page.Next = strconv.FormatInt(last.At.UnixMicro(), 10) + "." + strconv.FormatInt(last.ID, 10)
	}
	return page, nil
}

func (s *Service) filter(q Query) (domain.Filter, error) {
	f := domain.Filter{From: q.From.UTC(), To: q.To.UTC(), Host: q.Host, Kind: q.Kind, Account: q.Account, Origin: q.Origin, Limit: q.Limit}
	if q.To.IsZero() {
		f.To = s.now().UTC()
	}
	if q.From.IsZero() {
		f.From = f.To.Add(-24 * time.Hour)
	}
	if q.Address != "" {
		if f.Address = hostevents.Address(q.Address); f.Address == "" {
			return f, ErrBadFilter
		}
	}
	if f.Limit == 0 {
		f.Limit = DefaultLimit
	}
	if f.Limit < 1 || f.Limit > MaxLimit || !f.From.Before(f.To) || f.To.Sub(f.From) > maxPeriod ||
		f.Host != "" && !agentlink.ValidName(f.Host) || f.Account != "" && !hostevents.ValidAccount(f.Account) || f.Kind != "" && !hostevents.ValidKind(f.Kind) ||
		f.Origin != "" && !slices.Contains([]string{domain.OriginSession, domain.OriginBastion, domain.OriginOutside, domain.OriginPending}, f.Origin) {
		return f, ErrBadFilter
	}
	if q.Cursor != "" {
		at, id, _ := strings.Cut(q.Cursor, ".")
		micros, err1 := strconv.ParseInt(at, 10, 64)
		n, err2 := strconv.ParseInt(id, 10, 64)
		if err1 != nil || err2 != nil || n < 1 {
			return f, ErrBadFilter
		}
		f.BeforeAt, f.BeforeID = time.UnixMicro(micros).UTC(), n
	}
	return f, nil
}

// Run makes room for the days to come, removes what is past its term, and says on the audit trail what is
// to be said, until ctx ends.
func (s *Service) Run(ctx context.Context, every time.Duration) {
	// An agent is silent if this service was there to hear it: neither it nor its database just came back.
	heard, prepared := s.now(), time.Time{}
	failed := false
	for ctx.Err() == nil {
		now := s.now()
		err := func() error {
			if now.Sub(prepared) >= time.Hour {
				if err := s.store.Prepare(ctx, s.days); err != nil {
					return fmt.Errorf("the days of the events: %w", err)
				}
				prepared = now
			}
			return s.store.NoteSilent(ctx, SilentAfter, heard)
		}()
		if err != nil {
			heard = now.Add(every) // at the earliest
		}
		if err == nil {
			// What the Broker cannot answer now waits, and the alerts do not wait for it.
			relating := s.relate(ctx)
			if err = s.tell(ctx); err == nil {
				err = relating
			}
		}
		if err != nil && !failed && ctx.Err() == nil {
			log.Printf("host-telemetry: %v", err)
		}
		failed = err != nil
		select {
		case <-ctx.Done():
		case <-time.After(every):
		}
	}
}

func (s *Service) tell(ctx context.Context) error {
	for {
		told, err := s.store.Tell(ctx, func(a domain.Alert) error {
			details := map[string]string{"host": a.Host}
			for k, v := range a.Details {
				details[k] = v
			}
			return s.audit.Emit(ctx, domain.Event{Action: a.Action, ResourceType: "host", ResourceID: a.Host, Details: details, Success: a.Action == domain.AlertBack})
		})
		if err != nil {
			return fmt.Errorf("an alert waits: %w", err)
		}
		if !told {
			return nil
		}
	}
}

// known keeps the errors a person may read, and says of any other that the service is unavailable.
func known(err error) error {
	for _, e := range []error{nil, domain.ErrNotFound, domain.ErrAlreadyExists, domain.ErrAddressTaken, domain.ErrAlreadyIn, domain.ErrBadToken, domain.ErrKeyTaken} {
		if errors.Is(err, e) {
			return err
		}
	}
	return fmt.Errorf("%w: %w", ErrUnavailable, err)
}

func hostEvent(actor, action string, h domain.Host, more map[string]string) domain.Event {
	details := map[string]string{"host_id": h.ID}
	for k, v := range more {
		if v != "" {
			details[k] = v
		}
	}
	return domain.Event{ActorID: actor, Action: action, ResourceType: "host", ResourceID: h.Name, Details: details, Success: true}
}

func newToken() (token, hash string) {
	var raw [32]byte
	_, _ = rand.Read(raw[:])
	token = "obh_" + base64.RawURLEncoding.EncodeToString(raw[:])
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
