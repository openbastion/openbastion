package application_test

import (
	"context"
	"errors"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/application"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/infrastructure"
	"testing"
	"time"
)

func TestShadowService_NotificationOnlyRequiresRequesterAcknowledgementAndAuditsBeforeApproval(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)
	sessions := infrastructure.NewInMemoryStore()
	if err := sessions.Save(ctx, &domain.Session{ID: "sess-notify", Status: domain.StatusActive, Protocol: "rdp", RequesterID: "requester", PrivilegedAccountID: "account-1", CreatedAt: now.Add(-time.Minute), ExpiresAt: now.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	repo := &shadowRepositoryStub{current: &domain.ShadowRequest{ID: "shd_0123456789abcdef0123456789abcdef", SessionID: "sess-notify", ObserverUserID: "observer", RequesterUserID: "requester", AccountID: "account-1", Protocol: "rdp", Status: domain.ShadowNotificationRequired, ConsentMode: domain.ShadowConsentNotificationOnly, Justification: "Investigate INC-50", TicketReference: "INC-50", DurationMinutes: 30, RequestedAt: now.Add(-time.Minute), ExpiresAt: now.Add(time.Hour), Revision: 1}}
	audit := &fakeAudit{}
	svc := application.NewShadowService(sessions, repo, shadowPolicyStub{policy: domain.ShadowPolicy{Enabled: true, ConsentRequired: false, DefaultDurationMinutes: 30}}, &fakeAuthz{allowed: true}, &fakeMFAActionClient{}, audit).WithClock(func() time.Time { return now })
	if _, err := svc.AcknowledgeNotification(ctx, "observer", "sess-notify", repo.current.ID); !errors.Is(err, domain.ErrForbidden) {
		t.Fatalf("observer acknowledged requester banner: %v", err)
	}
	if len(audit.events) != 0 {
		t.Fatalf("unauthorized acknowledgement audited: %v", audit.events)
	}
	changed, err := svc.AcknowledgeNotification(ctx, "requester", "sess-notify", repo.current.ID)
	if err != nil || !changed {
		t.Fatalf("requester ack changed=%v err=%v", changed, err)
	}
	if repo.current.Status != domain.ShadowApproved || repo.current.DecidedAt == nil || len(audit.events) != 0 || len(repo.owed) != 1 || repo.owed[0].ActorID != "requester" {
		t.Fatalf("notification not durably approved: request=%+v owed=%+v", repo.current, repo.owed)
	}
	changed, err = svc.AcknowledgeNotification(ctx, "requester", "sess-notify", repo.current.ID)
	if err != nil || changed {
		t.Fatalf("duplicate ack changed=%v err=%v", changed, err)
	}
	proxy := &shadowProxyStub{ticket: "notification-proxy-ticket", endpoint: "rdp-vnc-proxy:8090", expires: now.Add(application.ShadowProxyTicketTTL)}
	svc.WithProxy(proxy)
	capability, err := svc.StartObservation(ctx, "observer", []string{"auditor"}, "sess-notify")
	if err != nil || capability.ProxyTicket != "notification-proxy-ticket" || proxy.establishCalls != 1 {
		t.Fatalf("notification-only start before/after banner ack failed: capability=%+v proxy=%+v err=%v", capability, proxy, err)
	}
	if len(audit.events) != 2 || audit.events[0] != "session.shadow_notification_acknowledged" || audit.events[1] != "session.shadow_started" {
		t.Fatalf("audited %v, want the banner before the start", audit.events)
	}
}

func TestShadowService_NotificationOnlyAcknowledgementFailsWhenPolicyChanges(t *testing.T) {
	ctx := context.Background()
	now := time.Now().UTC()
	sessions := infrastructure.NewInMemoryStore()
	_ = sessions.Save(ctx, &domain.Session{ID: "sess-notify-policy", Status: domain.StatusActive, Protocol: "vnc", RequesterID: "requester", PrivilegedAccountID: "account-1", CreatedAt: now.Add(-time.Minute), ExpiresAt: now.Add(time.Hour)})
	repo := &shadowRepositoryStub{current: &domain.ShadowRequest{ID: "shd_1123456789abcdef0123456789abcdef", SessionID: "sess-notify-policy", ObserverUserID: "observer", RequesterUserID: "requester", AccountID: "account-1", Protocol: "vnc", Status: domain.ShadowNotificationRequired, ConsentMode: domain.ShadowConsentNotificationOnly, Justification: "Investigate INC-51", TicketReference: "INC-51", DurationMinutes: 30, RequestedAt: now.Add(-time.Minute), ExpiresAt: now.Add(time.Hour), Revision: 1}}
	audit := &fakeAudit{}
	svc := application.NewShadowService(sessions, repo, shadowPolicyStub{policy: domain.ShadowPolicy{Enabled: true, ConsentRequired: true, DefaultDurationMinutes: 30}}, &fakeAuthz{allowed: true}, &fakeMFAActionClient{}, audit)
	if _, err := svc.AcknowledgeNotification(ctx, "requester", "sess-notify-policy", repo.current.ID); !errors.Is(err, domain.ErrShadowDisabled) {
		t.Fatalf("policy change did not block notification-only: %v", err)
	}
	if len(audit.events) != 0 {
		t.Fatalf("policy refusal audited as success: %v", audit.events)
	}
}
