package infrastructure_test

import (
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/cmdpolicy"
	"github.com/openbastion/openbastion/pkg/sshtunnel"

	"github.com/openbastion/openbastion/services/proxy/ssh-proxy/internal/infrastructure"
)

func TestPendingSessions_ConsumeRejectsUnknownTicket(t *testing.T) {
	p := infrastructure.NewPendingSessions()
	if _, err := p.Consume("never-registered"); err == nil {
		t.Fatal("expected Consume to reject an unregistered ticket")
	}
}

func TestPendingSessions_ConsumeIsSingleUse(t *testing.T) {
	p := infrastructure.NewPendingSessions()
	ticket := p.Register(&infrastructure.PendingSession{
		SessionID: "s1", TargetHost: "10.0.0.1:22", TargetUser: "root",
		ScopeToken: "scope1", ExpiresAt: time.Now().UTC().Add(time.Minute),
	})

	if _, err := p.Consume(ticket); err != nil {
		t.Fatalf("first Consume should succeed: %v", err)
	}
	if _, err := p.Consume(ticket); err == nil {
		t.Fatal("expected a reused ticket to be rejected — connection tickets are single-use")
	}
}

func TestPendingSessions_ConsumeRejectsExpiredTicket(t *testing.T) {
	p := infrastructure.NewPendingSessions()
	ticket := p.Register(&infrastructure.PendingSession{
		SessionID: "s1", TargetHost: "10.0.0.1:22", TargetUser: "root",
		ScopeToken: "scope1", ExpiresAt: time.Now().UTC().Add(-time.Second), // already expired
	})

	if _, err := p.Consume(ticket); err == nil {
		t.Fatal("expected an expired ticket to be rejected")
	}
}

func TestPendingSessions_TunnelPolicyIsSnapshottedWithTheTicket(t *testing.T) {
	p := infrastructure.NewPendingSessions()
	policy := sshtunnel.Policy{Destinations: []sshtunnel.Destination{{Host: "db.internal", Port: 5432}}}
	commands := cmdpolicy.Policy{Rules: []cmdpolicy.Rule{{Command: "reboot", Outcome: cmdpolicy.Deny}}, Otherwise: cmdpolicy.Allow}
	ticket := p.Register(&infrastructure.PendingSession{
		SessionID: "s1", ExpiresAt: time.Now().UTC().Add(time.Minute), ActorID: "operator-1", AccountID: "account-1",
		TunnelAllowed: true, TunnelPolicy: policy, CommandPolicy: commands,
	})
	policy.Destinations[0].Host = "attacker.example"
	commands.Rules[0].Outcome = cmdpolicy.Allow
	got, err := p.Consume(ticket)
	if err != nil {
		t.Fatal(err)
	}
	if !got.TunnelAllowed || got.ActorID != "operator-1" || got.AccountID != "account-1" || got.TunnelPolicy.Destinations[0].Host != "db.internal" || got.CommandPolicy.Rules[0].Outcome != cmdpolicy.Deny {
		t.Fatalf("pending session did not retain the ticket snapshot: %+v", got)
	}
}
