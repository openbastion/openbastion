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
	told []string
	err  error
}

func (p *databaseProxy) EstablishDatabaseSession(_ context.Context, sessionID, holderID, protocol, scopeToken string, _ time.Duration) (string, string, error) {
	p.told = append(p.told, sessionID, holderID, protocol, scopeToken)
	return "database-proxy:8092", "ticket", p.err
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
	if vault.lastProxyID != "database-proxy" {
		t.Fatalf("the scope is for %q", vault.lastProxyID)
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
