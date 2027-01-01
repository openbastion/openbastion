package application_test

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/openbastion/openbastion/pkg/mtls"
	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/application"
	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/domain"
	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/infrastructure"
)

// alertRecorder is an AlertNotifier that keeps what it was given.
type alertRecorder struct {
	mu     sync.Mutex
	events []domain.Event
}

func (r *alertRecorder) Notify(_ context.Context, e domain.Event) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.events = append(r.events, e)
}

func (r *alertRecorder) got() []domain.Event {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]domain.Event(nil), r.events...)
}

// failingStore refuses every append.
type failingStore struct{ *infrastructure.InMemoryStore }

func (failingStore) Append(context.Context, *domain.Event) error { return errors.New("disk full") }

func TestAlerts_AnAlertWrittenByItsEmitterIsPushed_AsItWasWritten(t *testing.T) {
	ctx := context.Background()
	rec := &alertRecorder{}
	svc := application.NewAuditService(infrastructure.NewInMemoryStore()).WithAlertNotifier(rec, false)

	e, err := svc.EmitEventAs(ctx, mtls.PasswordVault, "", "vault.rotation_overdue", "account", "acc_1", false)
	if err != nil {
		t.Fatal(err)
	}
	got := rec.got()
	if len(got) != 1 {
		t.Fatalf("%d alerts pushed, want 1", len(got))
	}
	if got[0].ID != e.ID || got[0].Action != "vault.rotation_overdue" || got[0].ResourceID != "acc_1" || got[0].Emitter != mtls.PasswordVault || len(got[0].Hash) == 0 {
		t.Fatalf("the pushed alert is not the event written: %+v", got[0])
	}
}

func TestAlerts_AnotherServiceCannotRaiseTheVaultsAlert(t *testing.T) {
	// The attack: a compromised Broker, Proxy or Recorder — each may write to the trail —
	// writes vault.rotation_overdue to page the on-call, or to drown a real alert. The event is
	// in the chain, as every write is; it is not pushed.
	ctx := context.Background()
	rec := &alertRecorder{}
	svc := application.NewAuditService(infrastructure.NewInMemoryStore()).WithAlertNotifier(rec, false)
	for _, emitter := range []string{mtls.SessionBroker, mtls.SSHProxy, mtls.CommandRecorder, ""} {
		if _, err := svc.EmitEventAs(ctx, emitter, "", "vault.rotation_overdue", "account", "acc_1", false); err != nil {
			t.Fatalf("%q: %v", emitter, err)
		}
	}
	if got := rec.got(); len(got) != 0 {
		t.Fatalf("%d alerts pushed for emitters that may not raise it: %+v", len(got), got)
	}
	if err := svc.VerifyChain(ctx); err != nil {
		t.Fatalf("the writes must still be in the chain: %v", err)
	}
}

// ADR-0223: open sessions that nobody can answer for page the on-call, on the Broker's word only.
func TestAlerts_TheBrokersOutageIsPushed_AndNobodyElses(t *testing.T) {
	ctx := context.Background()
	rec := &alertRecorder{}
	svc := application.NewAuditService(infrastructure.NewInMemoryStore()).WithAlertNotifier(rec, false)
	for _, emitter := range []string{mtls.SSHProxy, mtls.PasswordVault, "", mtls.SessionBroker} {
		if _, err := svc.EmitEventAs(ctx, emitter, "", "session.reevaluation_unavailable", "session", "s_1", false); err != nil {
			t.Fatal(err)
		}
	}
	if got := rec.got(); len(got) != 1 || got[0].Emitter != mtls.SessionBroker {
		t.Fatalf("pushed: %+v, want the Broker's alone", got)
	}
}

// ADR-0229: a directory that is no longer read again pages the on-call, on Authentication's word only.
func TestAlerts_AStaleDirectoryIsPushed_OnAuthenticationsWordOnly(t *testing.T) {
	ctx := context.Background()
	rec := &alertRecorder{}
	svc := application.NewAuditService(infrastructure.NewInMemoryStore()).WithAlertNotifier(rec, false)
	for _, emitter := range []string{mtls.SessionBroker, mtls.APIGateway, "", mtls.Authentication} {
		if _, err := svc.EmitEventAs(ctx, emitter, "", "auth.directory_resync_failed", "directory", "corp", false); err != nil {
			t.Fatal(err)
		}
	}
	if got := rec.got(); len(got) != 1 || got[0].Emitter != mtls.Authentication {
		t.Fatalf("pushed: %+v, want Authentication's alone", got)
	}
}

// ADR-0244: a SCIM secret about to end, and departures that wait, page the on-call, on Authentication's
// word only.
func TestAlerts_WhatStopsSCIMIsPushed_OnAuthenticationsWordOnly(t *testing.T) {
	for _, action := range []string{"auth.scim_token_expiring", "auth.scim_departures_held", "auth.scim_provider_silent", "auth.scim_provider_heard"} {
		t.Run(action, func(t *testing.T) { pushedOnAuthenticationsWordOnly(t, action) })
	}
}

func pushedOnAuthenticationsWordOnly(t *testing.T, action string) {
	ctx := context.Background()
	rec := &alertRecorder{}
	svc := application.NewAuditService(infrastructure.NewInMemoryStore()).WithAlertNotifier(rec, false)
	for _, emitter := range []string{mtls.APIGateway, "", mtls.Authentication} {
		if _, err := svc.EmitEventAs(ctx, emitter, "", action, "identity_provider", "corp", true); err != nil {
			t.Fatal(err)
		}
	}
	if got := rec.got(); len(got) != 1 || got[0].Emitter != mtls.Authentication {
		t.Fatalf("pushed: %+v, want Authentication's alone", got)
	}
}

// ADR-0250: a site nobody can reach, and its return, on Agent Control's word only.
func TestAlerts_ASiteDownOrBackIsPushed_OnAgentControlsWordOnly(t *testing.T) {
	for _, action := range []string{"agent.site_down", "agent.site_up"} {
		rec := &alertRecorder{}
		svc := application.NewAuditService(infrastructure.NewInMemoryStore()).WithAlertNotifier(rec, false)
		for _, emitter := range []string{mtls.SSHProxy, "", mtls.AgentControl} {
			if _, err := svc.EmitEventAs(t.Context(), emitter, "", action, "agent_site", "paris", false); err != nil {
				t.Fatal(err)
			}
		}
		if got := rec.got(); len(got) != 1 || got[0].Emitter != mtls.AgentControl {
			t.Fatalf("%s: pushed: %+v, want Agent Control's alone", action, got)
		}
	}
}

// ADR-0251: what becomes of the agent of a host, on Host Telemetry's word only.
func TestAlerts_AHostNoLongerSeenIsPushed_OnHostTelemetrysWordOnly(t *testing.T) {
	for _, action := range []string{"host.agent_silent", "host.agent_back", "host.agent_conflict", "host.collection_lost", "host.login_outside_bastion"} {
		rec := &alertRecorder{}
		svc := application.NewAuditService(infrastructure.NewInMemoryStore()).WithAlertNotifier(rec, false)
		for _, emitter := range []string{mtls.AgentControl, "", mtls.HostTelemetry} {
			if _, err := svc.EmitEventAs(t.Context(), emitter, "", action, "host", "web-1", false); err != nil {
				t.Fatal(err)
			}
		}
		if got := rec.got(); len(got) != 1 || got[0].Emitter != mtls.HostTelemetry {
			t.Fatalf("%s: pushed: %+v, want Host Telemetry's alone", action, got)
		}
	}
}

func TestAlerts_WithoutInternalTLSNoEmitterIsNamed_AndTheAlertIsPushedOnlyIfAllowed(t *testing.T) {
	ctx := context.Background()
	rec := &alertRecorder{}
	svc := application.NewAuditService(infrastructure.NewInMemoryStore()).WithAlertNotifier(rec, true)
	if _, err := svc.EmitEvent(ctx, "", "vault.rotation_overdue", "account", "acc_1", false); err != nil {
		t.Fatal(err)
	}
	if len(rec.got()) != 1 {
		t.Fatalf("with no emitter named and the service told so, the alert is pushed")
	}
	// Allowed to be unnamed does not let a named stranger through.
	if _, err := svc.EmitEventAs(ctx, mtls.SessionBroker, "", "vault.rotation_overdue", "account", "acc_1", false); err != nil {
		t.Fatal(err)
	}
	if len(rec.got()) != 1 {
		t.Fatalf("a named emitter other than the Vault was pushed")
	}
}

func TestAlerts_WhatIsNotAnAlertIsNotPushed(t *testing.T) {
	ctx := context.Background()
	rec := &alertRecorder{}
	svc := application.NewAuditService(infrastructure.NewInMemoryStore()).WithAlertNotifier(rec, true)
	for _, action := range []string{"vault.rotate", "vault.rotation_overdue_x", "session.expire", "vault.rotation"} {
		if _, err := svc.EmitEventAs(ctx, mtls.PasswordVault, "", action, "account", "acc_1", false); err != nil {
			t.Fatal(err)
		}
	}
	if got := rec.got(); len(got) != 0 {
		t.Fatalf("%d events pushed that are not alerts: %+v", len(got), got)
	}
}

func TestAlerts_AnAlertTheChainRefusedIsNeverPushed(t *testing.T) {
	ctx := context.Background()
	rec := &alertRecorder{}
	svc := application.NewAuditService(failingStore{infrastructure.NewInMemoryStore()}).WithAlertNotifier(rec, false)
	if _, err := svc.EmitEventAs(ctx, mtls.PasswordVault, "", "vault.rotation_overdue", "account", "acc_1", false); err == nil {
		t.Fatal("the append was expected to fail")
	}
	// And one the bounds refuse (ADR-0025) is not either.
	if _, err := svc.EmitEventAs(ctx, mtls.PasswordVault, "", "vault.rotation_overdue", "account", "", false); err == nil {
		t.Fatal("an event without a resource id was expected to be refused")
	}
	if got := rec.got(); len(got) != 0 {
		t.Fatalf("%d alerts pushed that are not in the chain", len(got))
	}
}

func TestAlerts_WithoutANotifierNothingChanges(t *testing.T) {
	svc := application.NewAuditService(infrastructure.NewInMemoryStore())
	if _, err := svc.EmitEventAs(context.Background(), mtls.PasswordVault, "", "vault.rotation_overdue", "account", "acc_1", false); err != nil {
		t.Fatal(err)
	}
}

func TestAlerts_EachAlertIsRaisedByAServiceThatExists(t *testing.T) {
	got := application.AlertActions()
	if got["vault.rotation_overdue"] != mtls.PasswordVault {
		t.Fatalf("vault.rotation_overdue is raised by %q, want %q", got["vault.rotation_overdue"], mtls.PasswordVault)
	}
	if got["vault.database_account_stuck"] != mtls.PasswordVault { // ADR-0240
		t.Fatalf("vault.database_account_stuck is raised by %q", got["vault.database_account_stuck"])
	}
	for action, emitter := range got {
		if !mtls.ValidServiceName(emitter) {
			t.Fatalf("%s names %q, which is not a service name", action, emitter)
		}
	}
}
