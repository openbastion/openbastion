package application_test

// A caller's own sessions (ADR-0161 § 2): the requester's, newest first, each with its effective
// status; nothing of anyone else's; no page with a row left out in silence.

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/application"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/infrastructure"
)

// tamperedStore answers the search as the in-memory store does, then spoils it as told.
type tamperedStore struct {
	*infrastructure.InMemoryStore
	legacy  string // this session is read as never attested
	fail    error  // the search fails with this
	foreign bool   // the store hands back another requester's session too
	// foreignOnBehalfOf is who that session is for, when not its requester (ADR-0207).
	foreignOnBehalfOf string
}

func (s *tamperedStore) SearchSessions(ctx context.Context, q domain.SessionSearch, limit int) ([]*domain.Session, error) {
	if s.fail != nil {
		return nil, s.fail
	}
	out, err := s.InMemoryStore.SearchSessions(ctx, q, limit)
	for _, sess := range out {
		if sess.ID == s.legacy {
			sess.Integrity = domain.IntegrityLegacyUnverified
		}
	}
	if s.foreign {
		out = append(out, &domain.Session{ID: "theirs", RequesterID: "u_bob", OnBehalfOf: s.foreignOnBehalfOf, Integrity: domain.IntegrityAttested, CreatedAt: time.Unix(1, 0)})
	}
	return out, err
}

func mineFixture(t *testing.T) (*searchFixture, *tamperedStore) {
	t.Helper()
	f := newSearchFixture()
	store := &tamperedStore{InMemoryStore: f.store}
	f.broker = application.NewSessionBrokerService(store, f.authz, &fakeVaultAuthorizer{}, f.audit, &fakeAccountLookup{}, &fakeProxyClient{}, everyoneActive{}).
		WithClock(func() time.Time { return f.now })
	f.save(t, domain.Session{ID: "a_old", RequesterID: "u_alice", PrivilegedAccountID: "acct-db", CreatedAt: f.now.Add(-48 * time.Hour)})
	f.save(t, domain.Session{ID: "a_live", RequesterID: "u_alice", PrivilegedAccountID: "acct-db", Status: domain.StatusActive, CreatedAt: f.now.Add(-time.Hour), ExpiresAt: f.now.Add(time.Hour)})
	f.save(t, domain.Session{ID: "a_lapsed", RequesterID: "u_alice", PrivilegedAccountID: "acct-web", Status: domain.StatusActive, CreatedAt: f.now.Add(-3 * time.Hour), ExpiresAt: f.now.Add(-2 * time.Hour)})
	f.save(t, domain.Session{ID: "b_other", RequesterID: "u_bob", DecidedBy: "u_alice", PrivilegedAccountID: "acct-db", CreatedAt: f.now.Add(-2 * time.Hour)})
	return f, store
}

func statuses(r application.SessionSearchResult) string {
	var out []string
	for _, s := range r.Sessions {
		out = append(out, s.ID+":"+string(s.Status))
	}
	return fmt.Sprint(out)
}

func TestMySessions_TheRequestersOwn_NewestFirst_WithTheirEffectiveStatus_AndNoAuditOrPolicy(t *testing.T) {
	f, _ := mineFixture(t)
	r, err := f.broker.MySessions(context.Background(), "u_alice", application.MySessionsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	// b_other was decided by u_alice but requested by u_bob: not hers to list here.
	if got := statuses(r); got != "[a_live:active a_lapsed:expired a_old:terminated]" || r.Next != nil {
		t.Fatalf("sessions %s next %v", got, r.Next)
	}
	if len(f.audit.reads) != 0 || f.authz.asked != 0 {
		t.Fatalf("%d reads written, %d policy questions: one's own sessions need neither", len(f.audit.reads), f.authz.asked)
	}
	if r, _ := f.broker.MySessions(context.Background(), "u_carol", application.MySessionsRequest{}); len(r.Sessions) != 0 {
		t.Fatalf("u_carol sees %s", statuses(r))
	}
}

func TestMySessions_FiltersOnTheEffectiveStatus_AndPagesWithItsCursor(t *testing.T) {
	f, _ := mineFixture(t)
	r, err := f.broker.MySessions(context.Background(), "u_alice", application.MySessionsRequest{Status: domain.StatusExpired})
	if err != nil || statuses(r) != "[a_lapsed:expired]" {
		t.Fatalf("expired: %s %v", statuses(r), err)
	}
	first, err := f.broker.MySessions(context.Background(), "u_alice", application.MySessionsRequest{Limit: 2})
	if err != nil || statuses(first) != "[a_live:active a_lapsed:expired]" || first.Next == nil {
		t.Fatalf("first page: %s next %v %v", statuses(first), first.Next, err)
	}
	second, err := f.broker.MySessions(context.Background(), "u_alice", application.MySessionsRequest{Limit: 2, After: first.Next})
	if err != nil || statuses(second) != "[a_old:terminated]" || second.Next != nil {
		t.Fatalf("second page: %s next %v %v", statuses(second), second.Next, err)
	}
}

func TestMySessions_RefusesWhatItDoesNotKnow(t *testing.T) {
	f, _ := mineFixture(t)
	for _, req := range []application.MySessionsRequest{{Limit: -1}, {Limit: 101}, {Status: "approved"}} {
		if _, err := f.broker.MySessions(context.Background(), "u_alice", req); !errors.Is(err, application.ErrInvalidMySessions) {
			t.Errorf("%+v: %v, want ErrInvalidMySessions", req, err)
		}
	}
	if _, err := f.broker.MySessions(context.Background(), "", application.MySessionsRequest{}); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("no caller: %v", err)
	}
}

func TestMySessions_NoPageWithARowLeftOutInSilence(t *testing.T) {
	for name, spoil := range map[string]func(*tamperedStore){
		"a row never attested":              func(s *tamperedStore) { s.legacy = "a_lapsed" },
		"a row that fails its check":        func(s *tamperedStore) { s.fail = domain.ErrMetadataIntegrity },
		"the store hands another's session": func(s *tamperedStore) { s.foreign = true },
		"the store is down":                 func(s *tamperedStore) { s.fail = errors.New("connection refused") },
	} {
		t.Run(name, func(t *testing.T) {
			f, store := mineFixture(t)
			spoil(store)
			r, err := f.broker.MySessions(context.Background(), "u_alice", application.MySessionsRequest{})
			if err == nil || len(r.Sessions) != 0 {
				t.Fatalf("served %s, %v; want an error and nothing", statuses(r), err)
			}
		})
	}
}
