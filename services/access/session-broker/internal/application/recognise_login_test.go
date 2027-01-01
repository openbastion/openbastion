package application_test

// What a certificate claims on a host is only a claim (ADR-0251 (b)): the number of a session that does not
// exist, of another host, of another account or of a session that is over proves nothing.

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/application"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/infrastructure"
)

func TestRecogniseLogin(t *testing.T) {
	// fakeAccountLookup: root on 10.0.0.9:22, reached directly.
	for name, c := range map[string]struct {
		change func(*terminateFixture, *domain.Session, *application.HostLogin)
		why    string
	}{
		"its own login": {func(*terminateFixture, *domain.Session, *application.HostLogin) {}, ""},
		"the last address": {func(_ *terminateFixture, _ *domain.Session, l *application.HostLogin) {
			l.Addresses = []string{"db1", "10.0.0.9"}
		}, ""},
		"a clock a little behind": {func(_ *terminateFixture, _ *domain.Session, l *application.HostLogin) { l.At = l.At.Add(-time.Minute) }, ""},
		"a number nobody gave":    {func(_ *terminateFixture, _ *domain.Session, l *application.HostLogin) { l.SessionID = "sess_forged" }, "unknown_session"},
		"another host": {func(_ *terminateFixture, _ *domain.Session, l *application.HostLogin) {
			l.Addresses = []string{"10.0.0.90"}
		}, "other_host"},
		"the same address in another site": {func(_ *terminateFixture, _ *domain.Session, l *application.HostLogin) { l.Site = "lyon" }, "other_host"},
		"another account":                  {func(_ *terminateFixture, _ *domain.Session, l *application.HostLogin) { l.Account = "deploy" }, "other_account"},
		"before it was asked for": {func(_ *terminateFixture, _ *domain.Session, l *application.HostLogin) {
			l.At = l.At.Add(-3 * time.Minute)
		}, "not_open"},
		"after its last minute": {func(_ *terminateFixture, _ *domain.Session, l *application.HostLogin) {
			l.At = l.At.Add(33 * time.Minute)
		}, "not_open"},
		"after somebody ended it": {func(f *terminateFixture, s *domain.Session, l *application.HostLogin) {
			f.clock.advance(5 * time.Minute)
			if _, err := f.end(s.ID, requester, "sre"); err != nil {
				t.Fatal(err)
			}
			l.At = l.At.Add(8 * time.Minute)
		}, "not_open"},
		"during it, told after it ended": {func(f *terminateFixture, s *domain.Session, l *application.HostLogin) {
			f.clock.advance(5 * time.Minute)
			if _, err := f.end(s.ID, requester, "sre"); err != nil {
				t.Fatal(err)
			}
			l.At = l.At.Add(4 * time.Minute)
		}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			f := newTerminateFixture()
			sess := f.open(t)
			login := application.HostLogin{SessionID: sess.ID, Addresses: []string{"10.0.0.9"}, Account: "root", At: f.clock.Now()}
			c.change(f, sess, &login)
			if why, err := f.broker.RecogniseLogin(context.Background(), login); err != nil || why != c.why {
				t.Fatalf("%q, %v, want %q", why, err, c.why)
			}
		})
	}
}

func TestRecogniseLogin_ASessionNobodyApprovedOpensNothing(t *testing.T) {
	f := newTerminateFixture()
	at := f.clock.Now()
	for status, want := range map[domain.SessionStatus]string{domain.StatusPendingApproval: "not_open", domain.StatusDenied: "not_open", domain.StatusExpired: "", domain.StatusActive: ""} {
		sess := &domain.Session{ID: "sess_" + string(status), Status: status, Protocol: "ssh", RequesterID: requester, PrivilegedAccountID: acct, CreatedAt: at, ExpiresAt: at.Add(time.Hour)}
		if err := f.store.Save(context.Background(), sess); err != nil {
			t.Fatal(err)
		}
		if why, err := f.broker.RecogniseLogin(context.Background(), application.HostLogin{SessionID: sess.ID, Addresses: []string{"10.0.0.9"}, Account: "root", At: at}); err != nil || why != want {
			t.Errorf("%s: %q, %v, want %q", status, why, err, want)
		}
	}
	decided := at.Add(20 * time.Minute)
	sess := &domain.Session{ID: "sess_decided", Status: domain.StatusActive, Protocol: "ssh", RequesterID: requester, PrivilegedAccountID: acct, CreatedAt: at, DecidedAt: &decided, ExpiresAt: at.Add(time.Hour)}
	rdp := &domain.Session{ID: "sess_rdp", Status: domain.StatusActive, Protocol: "rdp", RequesterID: requester, PrivilegedAccountID: acct, CreatedAt: at, ExpiresAt: at.Add(time.Hour)}
	for _, s := range []*domain.Session{sess, rdp} {
		if err := f.store.Save(context.Background(), s); err != nil {
			t.Fatal(err)
		}
	}
	for id, want := range map[string]string{"sess_decided": "not_open", "sess_rdp": "unknown_session"} {
		if why, err := f.broker.RecogniseLogin(context.Background(), application.HostLogin{SessionID: id, Addresses: []string{"10.0.0.9"}, Account: "root", At: at.Add(5 * time.Minute)}); err != nil || why != want {
			t.Errorf("%s: %q, %v, want %q", id, why, err, want)
		}
	}
}

// A Vault that does not answer is not "no": the one who asks must ask again. An account that is gone is.
func TestRecogniseLogin_NobodyKnows(t *testing.T) {
	for _, c := range []struct {
		vault error
		why   string
		err   error
	}{{errors.New("the Vault is down"), "", domain.ErrUnavailable}, {domain.ErrAccountNotFound, "account_gone", nil}} {
		store, clock := infrastructure.NewInMemoryStore(), &fakeClock{t: time.Date(2026, 10, 26, 9, 0, 0, 0, time.UTC)}
		broker := application.NewSessionBrokerService(store, &fakeAuthz{allowed: true}, &fakeVaultAuthorizer{}, &fakeAudit{}, &fakeAccountLookup{err: c.vault}, &fakeProxyClient{}, everyoneActive{}).WithClock(clock.Now)
		if err := store.Save(context.Background(), &domain.Session{ID: "sess_a", Status: domain.StatusActive, Protocol: "ssh", RequesterID: requester, PrivilegedAccountID: acct, CreatedAt: clock.Now(), ExpiresAt: clock.Now().Add(time.Hour)}); err != nil {
			t.Fatal(err)
		}
		why, err := broker.RecogniseLogin(context.Background(), application.HostLogin{SessionID: "sess_a", Addresses: []string{"10.0.0.9"}, Account: "root", At: clock.Now()})
		if why != c.why || !errors.Is(err, c.err) {
			t.Errorf("%v: %q, %v", c.vault, why, err)
		}
	}
}
