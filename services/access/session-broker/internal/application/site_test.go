package application_test

import (
	"context"
	"testing"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/application"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
)

// ADR-0250: the scope, the proxy and the audit all have the site the account is of.
func TestConnect_CarriesTheSiteOfTheAccount(t *testing.T) {
	for _, site := range []string{"", "paris"} {
		vault, proxy, audit := &fakeVaultAuthorizer{}, &fakeProxyClient{}, &fakeAudit{}
		broker := newTestBroker(&fakeAuthz{allowed: true}, vault, audit, &fakeAccountLookup{site: site}, proxy)
		sess, err := broker.CreateSession(context.Background(), "operator", []string{"dba"}, "acc1", "ssh", "justification", "", 60)
		if err != nil {
			t.Fatal(err)
		}
		if _, _, _, err := broker.Connect(context.Background(), sess.ID, sess.RequesterID); err != nil {
			t.Fatal(err)
		}
		if proxy.site != site || vault.last.Site != site {
			t.Errorf("site %q: the proxy was given %q, the scope %q", site, proxy.site, vault.last.Site)
		}
	}
}

// The proxies that have the target from the Vault are told the site alone, and a screen all of it.
func TestConnect_EveryProtocolCarriesTheSite(t *testing.T) {
	ctx := context.Background()
	for protocol, connect := range map[string]func(*application.SessionBrokerService, *domain.Session) error{
		"vnc": func(b *application.SessionBrokerService, s *domain.Session) error {
			_, _, _, err := b.Connect(ctx, s.ID, "operator")
			return err
		},
		"rdp": func(b *application.SessionBrokerService, s *domain.Session) error {
			_, _, _, err := b.Connect(ctx, s.ID, "operator")
			return err
		},
		"postgresql": func(b *application.SessionBrokerService, s *domain.Session) error {
			_, _, _, _, err := b.ConnectWorkbench(ctx, s.ID, "operator")
			return err
		},
		"native": func(b *application.SessionBrokerService, s *domain.Session) error {
			_, err := b.ConnectNativeDatabase(ctx, s.ID, "operator")
			return err
		},
	} {
		vault, proxy := &fakeVaultAuthorizer{}, &databaseProxy{fakeProxyClient: &fakeProxyClient{}}
		account := protocol
		if protocol == "native" {
			account = "postgresql"
		}
		broker := newTestBroker(&fakeAuthz{allowed: true}, vault, &fakeAudit{}, &fakeAccountLookup{site: "paris", protocol: account}, proxy).WithRDP(true)
		sess, err := broker.CreateSession(ctx, "operator", []string{"dba"}, "acc1", account, "justification", "", 60)
		if err != nil {
			t.Fatalf("%s: %v", protocol, err)
		}
		if err := connect(broker, sess); err != nil || proxy.site != "paris" || vault.last.Site != "paris" {
			t.Errorf("%s: %v, the proxy was given %q, the scope %q", protocol, err, proxy.site, vault.last.Site)
		}
		if len(proxy.told) > 0 && proxy.lastTargetHost != "" {
			t.Errorf("%s: the proxy was told %q", protocol, proxy.lastTargetHost)
		}
	}
}

// What says nothing of a site opens nothing in one.
func TestConnect_AProxyThatKnowsNoSiteRefusesOne(t *testing.T) {
	proxy := &fakeProxyClient{}
	broker := newTestBroker(&fakeAuthz{allowed: true}, &fakeVaultAuthorizer{}, &fakeAudit{}, &fakeAccountLookup{site: "paris"}, struct{ application.ProxyClient }{proxy})
	sess, err := broker.CreateSession(context.Background(), "operator", []string{"dba"}, "acc1", "ssh", "justification", "", 60)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := broker.Connect(context.Background(), sess.ID, sess.RequesterID); err == nil || proxy.calls != 0 {
		t.Fatalf("%v, the proxy was asked %d times", err, proxy.calls)
	}
}
