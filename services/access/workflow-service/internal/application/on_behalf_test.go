package application_test

// A request an administrator opened for somebody else (ADR-0207 §9, §11): neither of them decides it,
// here as at the Broker, and each of its events names both.

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/workflow-service/internal/application"
	"github.com/openbastion/openbastion/services/access/workflow-service/internal/domain"
	"github.com/openbastion/openbastion/services/access/workflow-service/internal/infrastructure"
)

type partiesEvent struct {
	actor, action string
	details       map[string]string
	success       bool
}

type partiesAudit struct{ events []partiesEvent }

func (f *partiesAudit) EmitEvent(_ context.Context, actor, action, _, _ string, details map[string]string, success bool) error {
	f.events = append(f.events, partiesEvent{actor, action, details, success})
	return nil
}

type onBehalfFixture struct {
	store   *infrastructure.MemoryStore
	audit   *partiesAudit
	service *application.ApprovalService
	now     time.Time
}

func newOnBehalf(t *testing.T, manager string) *onBehalfFixture {
	t.Helper()
	f := &onBehalfFixture{store: infrastructure.NewMemoryStore(), audit: &partiesAudit{}, now: time.Now().UTC()}
	if manager != "" {
		if _, _, err := f.store.SetManager(context.Background(), "user_holder", manager, 0, f.now, domain.AuditOutboxEvent{ID: "hierarchy", ActorID: "user_admin"}); err != nil {
			t.Fatal(err)
		}
	}
	f.service = application.NewApprovalService(f.store, f.store, activeUsers("user_holder", "user_launcher", "user_manager"), authzFake{allow: true}, f.audit).
		WithClock(func() time.Time { return f.now })
	return f
}

func (f *onBehalfFixture) input(id, initiator string) domain.CreateApprovalInput {
	return domain.CreateApprovalInput{RequestID: id, ResourceType: "session", ResourceID: id, RequesterUserID: "user_holder", InitiatorUserID: initiator,
		AccountID: "acct", TicketReference: "CHG-1", DecisionExpiresAt: f.now.Add(5 * time.Minute), IdempotencyKey: id}
}

// everyEventNamesBoth reads what was sent and what waits in the outbox.
func (f *onBehalfFixture) everyEventNamesBoth(t *testing.T, want bool, actions ...string) {
	t.Helper()
	events := slices.Clone(f.audit.events)
	queued, err := f.store.ClaimAuditEvents(context.Background(), f.now.Add(time.Hour), time.Minute, 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range queued {
		if e.ID != "hierarchy" {
			events = append(events, partiesEvent{e.ActorID, e.Action, e.Details, e.Success})
		}
	}
	for _, action := range actions {
		if !slices.ContainsFunc(events, func(e partiesEvent) bool { return e.action == action }) {
			t.Errorf("no %s among %+v", action, events)
		}
	}
	for _, e := range events {
		by, forWhom := e.details["requested_by"], e.details["on_behalf_of"]
		if want && (by != "user_launcher" || forWhom != "user_holder") || !want && (by != "" || forWhom != "") {
			t.Errorf("%s names %q and %q", e.action, by, forWhom)
		}
	}
}

func TestOnBehalf_TheHoldersManagerDecidesAndEveryEventNamesBoth(t *testing.T) {
	ctx := context.Background()
	f := newOnBehalf(t, "user_manager")
	created, err := f.service.CreateApprovalRequest(ctx, f.input("session_1", "user_launcher"))
	if err != nil || created.ApproverUserID != "user_manager" || created.InitiatorUserID != "user_launcher" || created.RequesterUserID != "user_holder" {
		t.Fatalf("%+v, %v", created, err)
	}
	for _, e := range f.audit.events {
		if e.actor != "user_launcher" {
			t.Errorf("%s is written as made by %q", e.action, e.actor)
		}
	}
	for _, who := range []string{"user_launcher", "user_holder"} {
		for _, decision := range []domain.ApprovalStatus{domain.ApprovalApproved, domain.ApprovalRejected} {
			if _, err := f.service.DecideApprovalRequest(ctx, "session_1", who, nil, 1, decision, ""); !errors.Is(err, domain.ErrForbidden) {
				t.Fatalf("%s by %s: %v", decision, who, err)
			}
		}
	}
	if decided, err := f.service.DecideApprovalRequest(ctx, "session_1", "user_manager", nil, 1, domain.ApprovalApproved, ""); err != nil || decided.Status != domain.ApprovalApproved {
		t.Fatalf("the holder's manager: %+v, %v", decided, err)
	}
	if _, err := f.service.CreateApprovalRequest(ctx, f.input("session_2", "user_launcher")); err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.CancelApprovalRequest(ctx, "session_2", 1, "session_terminal"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.CreateApprovalRequest(ctx, f.input("session_3", "user_launcher")); err != nil {
		t.Fatal(err)
	}
	f.now = f.now.Add(6 * time.Minute)
	if n, err := f.service.ExpirePending(ctx); err != nil || n != 1 {
		t.Fatalf("expired %d, %v", n, err)
	}
	f.everyEventNamesBoth(t, true, "workflow.approver_resolved", "workflow.approval_request_authorized", "workflow.approval_requested",
		"workflow.approval_decision_denied", "workflow.approval_decision_authorized", "workflow.approval_decided",
		"workflow.approval_request_cancel_authorized", "workflow.approval_request_cancelled", "workflow.approval_request_expired")
}

func TestOnBehalf_AManagerWhoIsTheInitiatorIsRefused(t *testing.T) {
	ctx := context.Background()
	f := newOnBehalf(t, "user_launcher")
	if _, err := f.service.CreateApprovalRequest(ctx, f.input("session_1", "user_launcher")); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("%v", err)
	}
	if last := f.audit.events[len(f.audit.events)-1]; last.action != "workflow.approval_request_denied" || last.details["reason_code"] != "manager_is_initiator" || last.success {
		t.Fatalf("%+v", last)
	}
	f.everyEventNamesBoth(t, true)
	// Stored past that refusal, it is still not theirs to decide.
	if _, _, err := f.store.CreateApprovalRequest(ctx, f.input("session_1", "user_launcher"), "user_launcher", 1, [32]byte{1}, f.now, domain.AuditOutboxEvent{ID: "forced"}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.DecideApprovalRequest(ctx, "session_1", "user_launcher", nil, 1, domain.ApprovalApproved, ""); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("the initiator, assigned: %v", err)
	}
	// The same person approves what the holder asks for themself.
	if _, err := f.service.CreateApprovalRequest(ctx, f.input("session_2", "")); err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.DecideApprovalRequest(ctx, "session_2", "user_launcher", nil, 1, domain.ApprovalApproved, ""); err != nil {
		t.Fatalf("an ordinary request of their report: %v", err)
	}
}

func TestOnBehalf_AnOrdinaryRequestNamesNobodyElse(t *testing.T) {
	f := newOnBehalf(t, "user_manager")
	if _, err := f.service.CreateApprovalRequest(context.Background(), f.input("session_1", "")); err != nil {
		t.Fatal(err)
	}
	if f.audit.events[0].actor != "user_holder" {
		t.Fatalf("%+v", f.audit.events[0])
	}
	f.everyEventNamesBoth(t, false, "workflow.approval_requested")
}

func TestOnBehalf_TheInitiatorIsPartOfWhatIsAsked(t *testing.T) {
	ctx := context.Background()
	f := newOnBehalf(t, "user_manager")
	for _, bad := range []string{"user_holder", "user launcher\n", " "} {
		if _, err := f.service.CreateApprovalRequest(ctx, f.input("session_1", bad)); !errors.Is(err, domain.ErrInvalid) {
			t.Errorf("initiator %q: %v", bad, err)
		}
	}
	if _, err := f.service.CreateApprovalRequest(ctx, f.input("session_1", "user_launcher")); err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.CreateApprovalRequest(ctx, f.input("session_1", "user_launcher")); err != nil {
		t.Fatalf("asked again: %v", err)
	}
	if _, err := f.service.CreateApprovalRequest(ctx, f.input("session_1", "")); !errors.Is(err, domain.ErrIdempotencyConflict) {
		t.Fatalf("the same session without its initiator: %v", err)
	}
}

func TestApproverOf(t *testing.T) {
	ctx := context.Background()
	f := newOnBehalf(t, "user_manager")
	if relation, revision, err := f.service.ApproverOf(ctx, "user_holder"); err != nil || relation.ManagerUserID != "user_manager" || revision != 1 {
		t.Fatalf("%+v, %d, %v", relation, revision, err)
	}
	if _, _, err := f.service.ApproverOf(ctx, "user_launcher"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("nobody above them: %v", err)
	}
	if _, _, err := f.service.ApproverOf(ctx, "a b"); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("not an identifier: %v", err)
	}
}

// A request stored before ADR-0207 is found again when it is sent again: the hash it was stored with is
// the one of the same request now.
func TestOnBehalf_AnOrdinaryRequestKeepsItsHash(t *testing.T) {
	ctx := context.Background()
	f := newOnBehalf(t, "user_manager")
	in := f.input("session_1", "")
	h := sha256.New()
	for _, v := range []string{in.ResourceType, in.ResourceID, in.RequesterUserID, in.AccountID, in.TicketReference, in.DecisionExpiresAt.UTC().Format(time.RFC3339Nano)} {
		_ = binary.Write(h, binary.BigEndian, uint64(len(v)))
		h.Write([]byte(v))
	}
	ordinary, err := f.service.CreateApprovalRequest(ctx, in)
	if err != nil || !bytes.Equal(ordinary.RequestHash[:], h.Sum(nil)) {
		t.Fatalf("hash %x, want %x (%v)", ordinary.RequestHash, h.Sum(nil), err)
	}
	// The same request, opened by somebody this time, is another one.
	if _, err := f.service.CreateApprovalRequest(ctx, f.input("session_1", "user_launcher")); err == nil {
		t.Fatal("taken for the ordinary one")
	}
}
