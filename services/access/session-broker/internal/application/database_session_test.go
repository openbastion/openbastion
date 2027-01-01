package application_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/application"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/infrastructure"
)

// databaseProxy is a proxy client that opens databases; what it is told is what it keeps.
type databaseProxy struct {
	*fakeProxyClient
	told     []string
	commands domain.AccountCommands
	err      error
}

func (p *databaseProxy) EstablishVaultTargetSession(_ context.Context, sessionID, holderID, protocol, site, scopeToken string, _ time.Duration, commands domain.AccountCommands) (string, string, error) {
	p.site, p.told, p.commands = site, append(p.told, sessionID, holderID, protocol, scopeToken), commands
	return "database-proxy:8092", "ticket", p.err
}

func (p *databaseProxy) EstablishNativeDatabaseSession(_ context.Context, sessionID, holderID, protocol, site, scopeToken string, _ time.Duration) (string, string, time.Time, error) {
	p.site = site
	p.told = append(p.told, "native", sessionID, holderID, protocol, scopeToken)
	return "bastion.example.org:5433", "native-ticket", time.Unix(1700000300, 0), p.err
}

func TestConnectNativeDatabase_IsForItsHolderAndForADatabase(t *testing.T) {
	broker, proxy, vault, sess := databaseBroker(t, "postgresql")
	access, err := broker.ConnectNativeDatabase(context.Background(), sess.ID, "alice")
	if err != nil || access != (application.NativeDatabaseAccess{Endpoint: "bastion.example.org:5433", Ticket: "native-ticket", Protocol: "postgresql", ExpiresAt: time.Unix(1700000300, 0), Role: "app", Database: "shop"}) {
		t.Fatalf("%+v %v", access, err)
	}
	if len(proxy.told) != 5 || proxy.told[1] != sess.ID || proxy.told[2] != "alice" || proxy.calls != 0 || vault.lastProxyID != "database-proxy" {
		t.Fatalf("told %v", proxy.told)
	}
	proxy.told = nil
	if _, err := broker.ConnectNativeDatabase(context.Background(), sess.ID, "mallory"); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("somebody else: %v", err)
	}
	// Which engines have native clients is the proxy's to say.
	for _, protocol := range []string{"mysql", "redis", "mongodb", "sqlserver"} {
		other, otherProxy, _, s := databaseBroker(t, protocol)
		if access, err := other.ConnectNativeDatabase(context.Background(), s.ID, "alice"); err != nil || access.Protocol != protocol || otherProxy.told[3] != protocol {
			t.Errorf("%s: %+v %v", protocol, access, err)
		}
		otherProxy.err = domain.ErrNativeClientsDisabled
		if _, err := other.ConnectNativeDatabase(context.Background(), s.ID, "alice"); !errors.Is(err, domain.ErrNativeClientsDisabled) {
			t.Errorf("%s, not served: %v", protocol, err)
		}
	}
	ssh := newDefaultTestBroker(&fakeAuthz{allowed: true}, &fakeVaultAuthorizer{}, &fakeAudit{})
	s, err := ssh.CreateSession(context.Background(), "alice", nil, "acc1", "ssh", "x", "", 30)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ssh.ConnectNativeDatabase(context.Background(), s.ID, "alice"); !errors.Is(err, domain.ErrNotADatabase) {
		t.Fatalf("SSH: %v", err)
	}
	if _, err := broker.TerminateSession(context.Background(), sess.ID, "alice", nil); err != nil {
		t.Fatal(err)
	}
	if _, err := broker.ConnectNativeDatabase(context.Background(), sess.ID, "alice"); !errors.Is(err, domain.ErrConflict) || len(proxy.told) != 0 {
		t.Fatalf("an ended session: %v", err)
	}
}

func databaseBroker(t *testing.T, protocol string) (*application.SessionBrokerService, *databaseProxy, *fakeVaultAuthorizer, *domain.Session) {
	t.Helper()
	proxy, vault := &databaseProxy{fakeProxyClient: &fakeProxyClient{}}, &fakeVaultAuthorizer{}
	broker := application.NewSessionBrokerService(infrastructure.NewInMemoryStore(), &fakeAuthz{allowed: true}, vault, &fakeAudit{},
		&fakeAccountLookup{protocol: protocol}, proxy, everyoneActive{})
	sess, err := broker.CreateSession(context.Background(), "alice", []string{"dba"}, "acc1", protocol, "incident", "", 30)
	if err != nil {
		t.Fatal(err)
	}
	return broker, proxy, vault, sess
}

func TestConnectWorkbench_TellsTheProxyNothingOfTheTarget(t *testing.T) {
	for _, protocol := range []string{"postgresql", "mysql", "redis", "mongodb", "sqlserver"} {
		t.Run(protocol, func(t *testing.T) { connectWorkbench(t, protocol) })
	}
}

func connectWorkbench(t *testing.T, database string) {
	broker, proxy, vault, sess := databaseBroker(t, database)
	for range 2 { // a second tab
		endpoint, ticket, protocol, _, err := broker.ConnectWorkbench(context.Background(), sess.ID, "alice")
		if err != nil || endpoint != "database-proxy:8092" || ticket != "ticket" || protocol != database {
			t.Fatalf("%q %q %q %v", endpoint, ticket, protocol, err)
		}
	}
	if len(proxy.told) != 8 || proxy.told[0] != sess.ID || proxy.told[1] != "alice" || proxy.told[2] != database || proxy.calls != 0 {
		t.Fatalf("told %v, %d other calls", proxy.told, proxy.calls)
	}
	// The Vault is told whose session it is, and when it ends: it may make an account for it (ADR-0240).
	if vault.last.OperatorID != "alice" || !vault.last.SessionEndsAt.Equal(sess.ExpiresAt) || vault.last.SessionID != sess.ID || vault.last.AccountID != "acc1" || vault.last.ProxyServiceID != "database-proxy" {
		t.Fatalf("the scope is asked with %+v", vault.last)
	}
}

func TestConnectWorkbench_RefusesOthersAndOtherTransports(t *testing.T) {
	broker, proxy, _, sess := databaseBroker(t, "postgresql")
	if _, _, _, _, err := broker.ConnectWorkbench(context.Background(), sess.ID, "mallory"); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("somebody else: %v", err)
	}
	if _, _, _, _, err := broker.ConnectDetails(context.Background(), sess.ID, "alice", domain.ScreenChoice{}); !errors.Is(err, domain.ErrConnectTransport) {
		t.Fatalf("a database by a native client: %v", err)
	}
	if len(proxy.told) != 0 || proxy.calls != 0 {
		t.Fatal("a refused connection reached the proxy")
	}
	ssh := newDefaultTestBroker(&fakeAuthz{allowed: true}, &fakeVaultAuthorizer{}, &fakeAudit{})
	s, err := ssh.CreateSession(context.Background(), "alice", nil, "acc1", "ssh", "x", "", 30)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, _, err := ssh.ConnectWorkbench(context.Background(), s.ID, "alice"); !errors.Is(err, domain.ErrConnectTransport) {
		t.Fatalf("SSH in the workbench: %v", err)
	}
}

func TestCreateBreakGlassSession_NeverOnADatabase(t *testing.T) {
	audit := &fakeAudit{}
	broker := newTestBroker(&fakeAuthz{allowed: true}, &fakeVaultAuthorizer{}, audit, &fakeAccountLookup{protocol: "postgresql"}, &fakeProxyClient{}).WithBreakGlass(30)
	if sess, err := broker.CreateBreakGlassSession(context.Background(), "alice", []string{"dba"}, "acc1", "postgresql", "incident", 15); !errors.Is(err, domain.ErrBreakGlassNotForDatabases) || sess != nil {
		t.Fatalf("%v, %v", sess, err)
	}
	if len(audit.events) != 1 || audit.events[0] != "session.breakglass_requested" {
		t.Fatalf("audit %v", audit.events)
	}
}
