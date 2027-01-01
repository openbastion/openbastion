package application_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/agentlink/hostevents"
	. "github.com/openbastion/openbastion/services/recording-audit/host-telemetry/internal/application"
	"github.com/openbastion/openbastion/services/recording-audit/host-telemetry/internal/domain"
	"github.com/openbastion/openbastion/services/recording-audit/host-telemetry/internal/infrastructure"
)

// trail keeps the events, or does not answer.
type trail struct {
	mu     sync.Mutex
	events []domain.Event
	down   bool
}

func (a *trail) Emit(_ context.Context, e domain.Event) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.down {
		return errors.New("no answer")
	}
	a.events = append(a.events, e)
	return nil
}

func (a *trail) said() (out []string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, e := range a.events {
		out = append(out, fmt.Sprintf("%s %s %s %v", e.ActorID, e.Action, e.ResourceID, e.Success))
	}
	a.events = nil
	return out
}

// rights holds, for each role, what it may: a resource and an action, each ending with * or not.
type rights map[string][2]string

func (r rights) CheckAccess(_ context.Context, roles []string, resource, action string) (bool, string, error) {
	covers := func(pattern, s string) bool {
		prefix, any := strings.CutSuffix(pattern, "*")
		return pattern == s || any && strings.HasPrefix(s, prefix)
	}
	for _, role := range roles {
		if p, ok := r[role]; ok && covers(p[0], resource) && covers(p[1], action) {
			return true, "", nil
		}
	}
	return false, "no policy", nil
}

var (
	admin  = Actor{ID: "adm", Roles: []string{"admin"}}
	reader = Actor{ID: "rdr", Roles: []string{"reader"}}
	one    = Actor{ID: "one", Roles: []string{"one"}}
	policy = rights{"admin": {"host-agent:*", "host:*"}, "reader": {"host-telemetry:*", "host:*"}, "one": {"host-telemetry:web-1", "host:telemetry:read"}}
)

func newService() (*Service, *infrastructure.MemoryStore, *trail) {
	store, audit := infrastructure.NewMemoryStore(), &trail{}
	return NewService(store, policy, audit, nobody, bastion, 30), store, audit
}

// broker answers for each session: "" recognises it, "down" is no answer.
type broker func(domain.Claim) string

func (b broker) Recognise(_ context.Context, c domain.Claim) (bool, string, error) {
	why := b(c)
	if why == "down" {
		return false, "", errors.New("no answer")
	}
	return why == "", why, nil
}

var (
	nobody     = broker(func(domain.Claim) string { return "unknown_session" })
	bastion, _ = ParseBastion("192.0.2.0/24")
)

func TestTheLifeOfAnAgent(t *testing.T) {
	s, _, audit := newService()
	ctx := t.Context()
	e, err := s.Declare(ctx, admin, "web-1", "", []string{"Web-1.Example", "::ffff:10.0.0.1", "10.0.0.1"})
	if err != nil || !slices.Equal(e.Host.Addresses, []string{"web-1.example", "10.0.0.1"}) || len(e.Token) != 47 {
		t.Fatalf("%+v: %v", e, err)
	}
	if strings.Contains(fmt.Sprintf("%+v", e.Host), e.Token) {
		t.Fatal("the register holds the token")
	}
	again, err := s.NewToken(ctx, admin, "web-1")
	if err != nil {
		t.Fatal(err)
	}
	for _, token := range []string{"", "x", e.Token} {
		if _, err := s.Enrol(ctx, token, "k1", "v1"); !errors.Is(err, domain.ErrBadToken) {
			t.Errorf("%q: %v", token, err)
		}
	}
	if s.Known(ctx, "k1") {
		t.Fatal("a key nobody registered is known")
	}
	if h, err := s.Enrol(ctx, again.Token, "k1", "v1"); err != nil || h.Name != "web-1" || !s.Known(ctx, "k1") {
		t.Fatalf("%+v: %v", h, err)
	}
	if _, err := s.Enrol(ctx, again.Token, "k2", "v1"); !errors.Is(err, domain.ErrBadToken) {
		t.Fatalf("a token serves twice: %v", err)
	}
	if _, err := s.NewToken(ctx, admin, "web-1"); !errors.Is(err, domain.ErrAlreadyIn) {
		t.Fatal(err)
	}
	if taken, err := s.Take(ctx, "k1", hostevents.Batch{First: 1}, ""); err != nil || !taken.Kept {
		t.Fatalf("%+v: %v", taken, err)
	}
	if err := s.Revoke(ctx, admin, "web-1"); err != nil || s.Known(ctx, "k1") {
		t.Fatal(err)
	}
	if _, err := s.Take(ctx, "k1", hostevents.Batch{First: 1}, ""); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("a revoked agent is heard: %v", err)
	}
	if got, want := audit.said(), []string{"adm host.declared web-1 true", "adm host.token_issued web-1 true", " host.enrolled web-1 true", "adm host.revoked web-1 true"}; !slices.Equal(got, want) {
		t.Fatalf("%q", got)
	}
}

// Who administers the agents does not read what they say, and the other way round.
func TestTheRightsAreApart(t *testing.T) {
	s, _, audit := newService()
	ctx := t.Context()
	if _, err := s.Declare(ctx, admin, "web-1", "", []string{"a"}); err != nil {
		t.Fatal(err)
	}
	audit.said()
	for name, err := range map[string]error{
		"the administrator reads":     func() error { _, err := s.Read(ctx, admin, Query{}); return err }(),
		"the administrator reads one": func() error { _, err := s.Read(ctx, admin, Query{Host: "web-1"}); return err }(),
		"the reader lists":            func() error { _, err := s.Hosts(ctx, reader); return err }(),
		"the reader declares":         func() error { _, err := s.Declare(ctx, reader, "web-2", "", []string{"b"}); return err }(),
		"the reader asks for a token": func() error { _, err := s.NewToken(ctx, reader, "web-1"); return err }(),
		"the reader revokes":          s.Revoke(ctx, reader, "web-1"),
		"one host's reader, all":      func() error { _, err := s.Read(ctx, one, Query{}); return err }(),
		"one host's reader, another":  func() error { _, err := s.Read(ctx, one, Query{Host: "web-2"}); return err }(),
		"nobody":                      func() error { _, err := s.Read(ctx, Actor{}, Query{}); return err }(),
	} {
		if !errors.Is(err, ErrAccessDenied) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if said := audit.said(); len(said) != 0 {
		t.Errorf("%q", said)
	}
	if _, err := s.Read(ctx, one, Query{Host: "web-1"}); err != nil {
		t.Error(err)
	}
	if _, err := s.Read(ctx, reader, Query{}); err != nil {
		t.Error(err)
	}
	if got, want := audit.said(), []string{"one host.telemetry_read web-1 true", "rdr host.telemetry_read * true"}; !slices.Equal(got, want) {
		t.Errorf("%q", got)
	}
}

// Without the audit trail nothing is changed and nothing is read.
func TestWithoutTheAuditNothingIsDone(t *testing.T) {
	s, store, audit := newService()
	ctx := t.Context()
	e, err := s.Declare(ctx, admin, "web-1", "", []string{"a"})
	if err != nil {
		t.Fatal(err)
	}
	audit.down = true
	_, declared := s.Declare(ctx, admin, "web-2", "", []string{"b"})
	_, token := s.NewToken(ctx, admin, "web-1")
	_, enrolled := s.Enrol(ctx, e.Token, "k1", "")
	page, read := s.Read(ctx, reader, Query{})
	for name, err := range map[string]error{"declare": declared, "token": token, "enrol": enrolled, "revoke": s.Revoke(ctx, admin, "web-1"), "read": read} {
		if !errors.Is(err, ErrAuditUnavailable) {
			t.Errorf("%s: %v", name, err)
		}
	}
	hosts, _ := store.Hosts(ctx)
	if len(hosts) != 1 || hosts[0].RevokedAt != nil || hosts[0].KeySHA256 != "" || len(page.Events) != 0 {
		t.Errorf("%+v %+v", hosts, page)
	}
	audit.down = false
	if _, err := s.Enrol(ctx, e.Token, "k1", ""); err != nil {
		t.Errorf("the token was spoilt: %v", err)
	}
}

func TestDeclare_RefusesWhatCannotBeAnAddress(t *testing.T) {
	s, _, _ := newService()
	for _, in := range [][]string{nil, {""}, {"a b"}, {"a:22"}, {"fe80::1%eth0"}, {"a/b"}, {"-a"}, slices.Repeat([]string{"a"}, 1000)[:0], {strings.Repeat("a", 254)}} {
		if _, err := s.Declare(t.Context(), admin, "web-1", "", in); !errors.Is(err, ErrBadAddresses) {
			t.Errorf("%q: %v", in, err)
		}
	}
	for _, name := range []string{"", "Web", "a b", "*", "a:b"} {
		if _, err := s.Declare(t.Context(), admin, name, "", []string{"a"}); !errors.Is(err, ErrBadName) {
			t.Errorf("%q: %v", name, err)
		}
	}
	if _, err := s.Declare(t.Context(), admin, "web-1", "A site", []string{"a"}); !errors.Is(err, ErrBadName) {
		t.Error(err)
	}
}

func TestRead_PagesAndBounds(t *testing.T) {
	s, _, _ := newService()
	ctx := t.Context()
	e, err := s.Declare(ctx, admin, "web-1", "", []string{"a"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Enrol(ctx, e.Token, "k1", ""); err != nil {
		t.Fatal(err)
	}
	at := time.Now().Add(-time.Hour).UTC().Truncate(time.Second)
	b := hostevents.Batch{First: 1}
	for range 7 { // at the same instant: the order is the one they came in
		b.Events = append(b.Events, hostevents.Event{Kind: hostevents.KindLogin, At: at, Account: "alice", Method: "password", Address: "192.0.2.1", Port: 1})
	}
	if _, err := s.Take(ctx, "k1", b, "s"); err != nil {
		t.Fatal(err)
	}
	var ids []int64
	q := Query{Limit: 3}
	for range 4 {
		page, err := s.Read(ctx, reader, q)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range page.Events {
			ids = append(ids, e.ID)
		}
		if q.Cursor = page.Next; q.Cursor == "" {
			break
		}
	}
	if !slices.Equal(ids, []int64{7, 6, 5, 4, 3, 2, 1}) || q.Cursor != "" {
		t.Fatalf("%v, then %q", ids, q.Cursor)
	}
	now := time.Now()
	for _, q := range []Query{{Limit: -1}, {Limit: MaxLimit + 1}, {From: now, To: now}, {From: now.AddDate(-2, 0, 0)}, {Host: "a b"}, {Host: "*"}, {Kind: "x"}, {Account: "a  b"}, {Origin: "elsewhere"}, {Address: "a"}, {Cursor: "x"}, {Cursor: "1"}, {Cursor: "1.0"}, {Cursor: "1.-4"}} {
		if _, err := s.Read(ctx, reader, q); !errors.Is(err, ErrBadFilter) {
			t.Errorf("%+v: %v", q, err)
		}
	}
}

// What waits to be said is said once the trail answers, and only once.
func TestRun_SaysWhatWaits(t *testing.T) {
	s, _, audit := newService()
	ctx := t.Context()
	e, err := s.Declare(ctx, admin, "web-1", "", []string{"a"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Enrol(ctx, e.Token, "k1", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Take(ctx, "k1", hostevents.Batch{First: 5, Events: []hostevents.Event{{Kind: hostevents.KindStarted, At: time.Now()}}}, "s"); err != nil {
		t.Fatal(err)
	}
	audit.said()
	audit.down = true
	run, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); s.Run(run, time.Millisecond) }()
	time.Sleep(50 * time.Millisecond)
	if said := audit.said(); len(said) != 0 {
		t.Fatalf("%q", said)
	}
	audit.mu.Lock()
	audit.down = false
	audit.mu.Unlock()
	time.Sleep(100 * time.Millisecond)
	stop()
	<-done
	if said := audit.said(); !slices.Equal(said, []string{" host.agent_conflict web-1 false"}) {
		t.Fatalf("%q", said)
	}
}
