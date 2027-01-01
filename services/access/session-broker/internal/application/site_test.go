package application_test

import (
	"context"
	"errors"
	"testing"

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

// Only the SSH Proxy goes through a site: another protocol gets neither a scope nor a proxy.
func TestConnect_AnotherProtocolRefusesASite(t *testing.T) {
	vault, proxy := &fakeVaultAuthorizer{}, &fakeProxyClient{}
	broker := newTestBroker(&fakeAuthz{allowed: true}, vault, &fakeAudit{}, &fakeAccountLookup{site: "paris", protocol: "vnc"}, proxy)
	sess, err := broker.CreateSession(context.Background(), "operator", []string{"dba"}, "acc1", "vnc", "justification", "", 60)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := broker.Connect(context.Background(), sess.ID, sess.RequesterID); !errors.Is(err, domain.ErrUnsupportedProtocol) || vault.last.AccountID != "" {
		t.Fatalf("a screen in a remote site: %v, scope %+v", err, vault.last)
	}
}
