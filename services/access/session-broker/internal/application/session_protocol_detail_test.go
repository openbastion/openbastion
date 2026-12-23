package application_test

// Every session lifecycle event carries the session's protocol (ADR-0160, increment 2 bis): the
// privileged-activity report counts sessions per protocol from that detail, and an event without
// it counts under "unknown".

import (
	"context"
	"fmt"
	"testing"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/application"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/infrastructure"
)

type protocolAudit struct {
	fakeAudit
	written []string // action|success|protocol, in order
}

func (a *protocolAudit) EmitEvent(ctx context.Context, actorID, action, resourceType, resourceID string, success bool) error {
	return a.EmitEventWithDetails(ctx, actorID, action, resourceType, resourceID, nil, success)
}

func (a *protocolAudit) EmitEventWithDetails(ctx context.Context, actorID, action, resourceType, resourceID string, details map[string]string, success bool) error {
	a.written = append(a.written, fmt.Sprintf("%s|%v|%s", action, success, details["protocol"]))
	return nil
}

func TestSessionLifecycleEvents_CarryTheProtocol(t *testing.T) {
	ctx := context.Background()
	for _, protocol := range []string{"ssh", "vnc"} {
		t.Run(protocol, func(t *testing.T) {
			audit := &protocolAudit{}
			accounts := &fakeAccountLookup{protocol: protocol}
			authz := &fakeAuthz{allowed: true}
			broker := newTestBrokerWith(authz, audit, accounts)

			sess, err := broker.CreateSession(ctx, "user1", []string{"dba"}, "acc1", protocol, "justification", "", 60)
			if err != nil {
				t.Fatalf("CreateSession: %v", err)
			}
			if _, _, _, _, err := broker.ConnectDetails(ctx, sess.ID, "user1", domain.ScreenChoice{}); err != nil {
				t.Fatalf("ConnectDetails: %v", err)
			}
			// Somebody else, without a policy to end it: refused, and on the record.
			authz.allowed = false
			if _, err := broker.TerminateSession(ctx, sess.ID, "mallory", nil); err == nil {
				t.Fatal("a stranger ended the session")
			}
			if _, err := broker.TerminateSession(ctx, sess.ID, "user1", nil); err != nil {
				t.Fatalf("TerminateSession: %v", err)
			}
			want := fmt.Sprint([]string{
				"session.create|true|" + protocol,
				"session.connect|true|" + protocol,
				"session.terminate|false|" + protocol,
				"session.terminate|true|" + protocol,
			})
			if got := fmt.Sprint(audit.written); got != want {
				t.Fatalf("events %s, want %s", got, want)
			}
		})
	}
}

func TestSessionCreateRefusals_CarryTheRequestedProtocol(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		allowed         bool
		accountProtocol string
	}{
		"no policy":                   {allowed: false, accountProtocol: "ssh"},
		"the account is another kind": {allowed: true, accountProtocol: "vnc"},
	} {
		t.Run(name, func(t *testing.T) {
			audit := &protocolAudit{}
			broker := newTestBrokerWith(&fakeAuthz{allowed: tc.allowed}, audit, &fakeAccountLookup{protocol: tc.accountProtocol})
			if _, err := broker.CreateSession(ctx, "user1", []string{"dba"}, "acc1", "ssh", "justification", "", 60); err == nil {
				t.Fatal("granted")
			}
			if got, want := fmt.Sprint(audit.written), "[session.create|false|ssh]"; got != want {
				t.Fatalf("events %s, want %s", got, want)
			}
		})
	}
}

func newTestBrokerWith(authz *fakeAuthz, audit application.AuditEmitter, accounts *fakeAccountLookup) *application.SessionBrokerService {
	return application.NewSessionBrokerService(infrastructure.NewInMemoryStore(), authz, &fakeVaultAuthorizer{}, audit, accounts, &fakeProxyClient{}, everyoneActive{})
}
