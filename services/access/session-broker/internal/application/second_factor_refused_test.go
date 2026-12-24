package application_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/session-broker/internal/application"
	"github.com/openbastion/openbastion/services/access/session-broker/internal/domain"
)

// failingMFA answers one step of the action's second factor with an error, and the others normally.
type failingMFA struct {
	fakeMFAActionClient
	step string
	err  error
}

func (f *failingMFA) Start(ctx context.Context, b application.MFAActionBinding) (application.MFAActionStart, error) {
	if f.step == "start" {
		return application.MFAActionStart{}, f.err
	}
	return f.fakeMFAActionClient.Start(ctx, b)
}

func (f *failingMFA) Verify(ctx context.Context, b application.MFAActionBinding, p application.MFAActionProof) (application.MFAActionGrant, error) {
	if f.step == "verify" {
		return application.MFAActionGrant{}, f.err
	}
	return f.fakeMFAActionClient.Verify(ctx, b, p)
}

func (f *failingMFA) Consume(ctx context.Context, b application.MFAActionBinding, grant string) error {
	if f.step == "consume" {
		return f.err
	}
	return f.fakeMFAActionClient.Consume(ctx, b, grant)
}

// ADR-0205, ADR-0206: a refused second factor is a refusal and an unreachable Authentication an
// outage. Either way nothing is requested, and nothing is written as requested.
func TestObservationAndTakeover_ARefusedSecondFactorIsNotAnOutage(t *testing.T) {
	now := time.Now().UTC()
	policy := shadowPolicyStub{policy: domain.ShadowPolicy{Enabled: true, ConsentRequired: true, DefaultDurationMinutes: 5, TakeoverMaxMinutes: 5}}
	proof := application.MFAActionProof{Challenge: "challenge", Factor: "totp", TOTPCode: "123456"}
	outage := errors.New("connection refused")
	for _, step := range []string{"start", "verify", "consume"} {
		for _, cause := range []error{domain.ErrSecondFactorRefused, domain.ErrSecondFactorRequired, outage} {
			want, not := cause, domain.ErrUnavailable
			if cause == outage {
				want, not = domain.ErrUnavailable, domain.ErrForbidden
			}
			mfa := &failingMFA{fakeMFAActionClient{grant: application.MFAActionGrant{Grant: "grant"}}, step, cause}
			audit, takeovers, shadows := &fakeAudit{}, &takeoverRepositoryStub{}, &shadowRepositoryStub{}
			sessions := takeoverSessions(t, now)
			takeover := application.NewTakeoverService(sessions, takeovers, policy, &fakeAuthz{allowed: true}, mfa, audit).WithClock(func() time.Time { return now })
			shadow := application.NewShadowService(sessions, shadows, policy, &fakeAuthz{allowed: true}, mfa, audit).WithClock(func() time.Time { return now })
			var takeoverErr, shadowErr error
			if step == "start" {
				_, _, takeoverErr = takeover.StartStepUp(context.Background(), "admin", []string{"operator"}, "sess-takeover")
				_, shadowErr = shadow.StartStepUp(context.Background(), "admin", []string{"operator"}, "sess-takeover")
			} else {
				_, takeoverErr = takeover.Request(context.Background(), application.TakeoverRequestInput{ActorID: "admin", ActorRoles: []string{"operator"}, SessionID: "sess-takeover",
					Mode: domain.TakeoverModeShared, Justification: "Assist with incident", TicketReference: "INC-42", DurationMinutes: 5, MFAProof: proof})
				_, shadowErr = shadow.Request(context.Background(), application.ShadowRequestInput{ActorID: "admin", ActorRoles: []string{"operator"}, SessionID: "sess-takeover",
					Justification: "Assist with incident", TicketReference: "INC-42", MFAProof: proof})
			}
			for what, err := range map[string]error{"takeover": takeoverErr, "observation": shadowErr} {
				if !errors.Is(err, want) || errors.Is(err, not) {
					t.Errorf("%s, %s answering %q: %v", what, step, cause, err)
				}
			}
			if takeovers.request != nil || shadows.created != nil || len(audit.events) != 0 {
				t.Errorf("%s answering %q: requested anyway: %+v %+v %v", step, cause, takeovers.request, shadows.created, audit.events)
			}
		}
	}
}
