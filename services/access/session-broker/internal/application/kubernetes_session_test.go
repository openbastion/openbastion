package application_test

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/openbastion/openbastion/pkg/cmdpolicy"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/application"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/infrastructure"
)

func TestConnectKubernetes_TellsTheProxyNothingOfTheTarget(t *testing.T) {
	ctx := context.Background()
	broker, proxy, vault, sess := databaseBroker(t, "kubernetes")
	endpoint, ticket, protocol, _, err := broker.ConnectKubernetes(ctx, sess.ID, "alice")
	if err != nil || endpoint == "" || ticket != "ticket" || protocol != "kubernetes" || vault.lastProxyID != "kubernetes-proxy" || proxy.calls != 0 {
		t.Fatalf("%q %q %q %v, scope for %q", endpoint, ticket, protocol, err, vault.lastProxyID)
	}
	if len(proxy.told) != 4 || proxy.told[0] != sess.ID || proxy.told[1] != "alice" || proxy.told[2] != "kubernetes" {
		t.Fatalf("told %v", proxy.told)
	}
	proxy.told = nil
	if _, _, _, _, err := broker.ConnectKubernetes(ctx, sess.ID, "mallory"); !errors.Is(err, domain.ErrForbidden) {
		t.Errorf("somebody else: %v", err)
	}
	// ADR-0238 §1: the web terminal, and no other way in.
	if _, _, _, _, err := broker.ConnectDetails(ctx, sess.ID, "alice", domain.ScreenChoice{}); !errors.Is(err, domain.ErrConnectTransport) {
		t.Errorf("a native client: %v", err)
	}
	if _, _, _, _, err := broker.ConnectWorkbench(ctx, sess.ID, "alice"); !errors.Is(err, domain.ErrConnectTransport) {
		t.Errorf("the workbench: %v", err)
	}
	if _, err := broker.ConnectNativeDatabase(ctx, sess.ID, "alice"); !errors.Is(err, domain.ErrNotADatabase) {
		t.Errorf("a database client: %v", err)
	}
	if _, _, _, _, _, _, err := broker.ConnectDetailsWithBrowserSFTP(ctx, sess.ID, "alice", domain.ScreenChoice{}); err == nil {
		t.Error("files of a pod")
	}
	if len(proxy.told) != 0 || proxy.calls != 0 {
		t.Fatalf("a refused connection reached the proxy: %v", proxy.told)
	}
	proxy.err = domain.ErrKubernetesDisabled
	if _, _, _, _, err := broker.ConnectKubernetes(ctx, sess.ID, "alice"); !errors.Is(err, domain.ErrKubernetesDisabled) {
		t.Errorf("turned off: %v", err)
	}
	database, databaseProxy, _, other := databaseBroker(t, "postgresql")
	if _, _, _, _, err := database.ConnectKubernetes(ctx, other.ID, "alice"); !errors.Is(err, domain.ErrNotKubernetes) || len(databaseProxy.told) != 0 {
		t.Errorf("a database: %v", err)
	}
	if _, err := broker.TerminateSession(ctx, sess.ID, "alice", nil); err != nil {
		t.Fatal(err)
	}
	if _, _, _, _, err := broker.ConnectKubernetes(ctx, sess.ID, "alice"); !errors.Is(err, domain.ErrConflict) {
		t.Errorf("an ended session: %v", err)
	}
}

// ADR-0238 (c): as for SSH, the policy goes with the ticket, and what cannot be read opens nothing.
func TestConnectKubernetes_TheCommandPolicyGoesWithTheTicketOrNothingOpens(t *testing.T) {
	ctx := context.Background()
	policy := cmdpolicy.Policy{Rules: []cmdpolicy.Rule{{Command: "reboot", Outcome: cmdpolicy.Deny}}, Otherwise: cmdpolicy.Allow}
	digest, _ := policy.Digest()
	accounts, audit, proxy := &fakeAccountLookup{protocol: "kubernetes", commandPolicy: policy}, &fakeAudit{}, &databaseProxy{fakeProxyClient: &fakeProxyClient{}}
	broker := application.NewSessionBrokerService(infrastructure.NewInMemoryStore(), &fakeAuthz{allowed: true}, &fakeVaultAuthorizer{}, audit, accounts, proxy, everyoneActive{})
	sess, err := broker.CreateSession(ctx, "alice", nil, "acc1", "kubernetes", "x", "", 30)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, _, _, err := broker.ConnectKubernetes(ctx, sess.ID, "alice"); err != nil || !reflect.DeepEqual(proxy.commands, domain.AccountCommands{AccountID: "acc1", Policy: policy}) {
		t.Fatalf("%v, the proxy got %+v", err, proxy.commands)
	}
	if got := audit.details["session.connect"]; got["command_policy_sha256"] != digest || got["command_rule_count"] != "1" || got["account_id"] != "acc1" {
		t.Errorf("session.connect says %v", got)
	}
	proxy.told = nil
	accounts.commandPolicyErr = errors.New("down")
	if _, _, _, _, err := broker.ConnectKubernetes(ctx, sess.ID, "alice"); !errors.Is(err, domain.ErrUnavailable) || proxy.told != nil {
		t.Errorf("a policy that cannot be read: %v, told %v", err, proxy.told)
	}
}

func TestCreateBreakGlassSession_NeverInAPod(t *testing.T) {
	audit := &fakeAudit{}
	broker := newTestBroker(&fakeAuthz{allowed: true}, &fakeVaultAuthorizer{}, audit, &fakeAccountLookup{protocol: "kubernetes"}, &fakeProxyClient{}).WithBreakGlass(30)
	if sess, err := broker.CreateBreakGlassSession(context.Background(), "alice", []string{"dba"}, "acc1", "kubernetes", "incident", 15); !errors.Is(err, domain.ErrBreakGlassNotForKubernetes) || sess != nil {
		t.Fatalf("%v, %v", sess, err)
	}
	if len(audit.events) != 1 || audit.events[0] != "session.breakglass_requested" {
		t.Fatalf("audit %v", audit.events)
	}
}
