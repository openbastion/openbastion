package application_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/access/authentication/internal/application"
	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
)

func pushChallenge(t *testing.T, w *mfaWorld) string {
	t.Helper()
	token, _, err := w.svc.Login(context.Background(), "root", "root-pass")
	var required *application.MFAChallengeRequired
	if token != "" || !errors.As(err, &required) || required.Kind != domain.MFAVerify {
		t.Fatalf("login challenge: token=%q err=%v", token, err)
	}
	found := false
	for _, f := range required.Factors {
		if f == application.FactorPush {
			found = true
		}
	}
	if !found {
		t.Fatalf("push factor absent: %v", required.Factors)
	}
	return required.Challenge
}

func TestLoginApproval_NumberMatchApprovesOnlyFromSameAccountAndIssuesOneToken(t *testing.T) {
	w, a := audited(t)
	w.svc.WithLoginApprovals(w.store, true)
	w.enroll(t)
	challenge := pushChallenge(t, w)
	started, err := w.svc.StartLoginApproval(context.Background(), challenge, "admin", "192.0.2.10")
	if err != nil || len(started.Number) != 2 || started.ExpiresIn != 2*time.Minute {
		t.Fatalf("start %+v %v", started, err)
	}
	pending, ok, err := w.svc.PendingLoginApproval(context.Background(), "wrong-user")
	if err != nil || ok || pending.ID != "" {
		t.Fatalf("foreign pending: %+v %v %v", pending, ok, err)
	}
	pending, ok, err = w.svc.PendingLoginApproval(context.Background(), userIDForTest(t, w))
	if err != nil || !ok || pending.SourceAddress != "192.0.2.10" || pending.Application != "admin" || pending.NumberHash != nil {
		t.Fatalf("pending %+v %v %v", pending, ok, err)
	}
	// Poll no more than once a second; the next poll is at the next deterministic instant.
	out, err := w.svc.PollLoginApproval(context.Background(), challenge)
	if err != nil || out.Token != "" || !out.Pending {
		t.Fatalf("pending poll %+v %v", out, err)
	}
	if _, err := w.svc.PollLoginApproval(context.Background(), challenge); !errors.Is(err, domain.ErrLoginApprovalPoll) {
		t.Fatalf("poll throttle: %v", err)
	}
	*w.now = w.now.Add(time.Second)
	if err := w.svc.DecideLoginApproval(context.Background(), userIDForTest(t, w), pending.ID, "approve", started.Number); err != nil {
		t.Fatal(err)
	}
	out, err = w.svc.PollLoginApproval(context.Background(), challenge)
	if err != nil || out.Token == "" || out.Pending {
		t.Fatalf("approved poll %+v %v", out, err)
	}
	saysSecondFactor(t, w.tokens, out.Token, true)
	if _, _, _, _, _, _, err := w.tokens.Verify(out.Token); err != nil {
		t.Fatalf("issued token: %v", err)
	}
	if _, err := w.svc.PollLoginApproval(context.Background(), challenge); !errors.Is(err, application.ErrMFARejected) {
		t.Fatalf("second token poll: %v", err)
	}
	for _, action := range []string{"auth.push_requested", "auth.push_approved", application.ActionLogin} {
		if !containsAction(a.actions(), action) {
			t.Fatalf("audit lacks %s: %s", action, a.actions())
		}
	}
}

func TestLoginApproval_WrongNumberDeniesAndClosesRequest(t *testing.T) {
	w, _ := audited(t)
	w.svc.WithLoginApprovals(w.store, true)
	w.enroll(t)
	challenge := pushChallenge(t, w)
	started, err := w.svc.StartLoginApproval(context.Background(), challenge, "user", "198.51.100.8")
	if err != nil {
		t.Fatal(err)
	}
	id := userIDForTest(t, w)
	pending, ok, err := w.svc.PendingLoginApproval(context.Background(), id)
	if err != nil || !ok {
		t.Fatalf("pending %v %v", ok, err)
	}
	wrong := "00"
	if wrong == started.Number {
		wrong = "99"
	}
	if err := w.svc.DecideLoginApproval(context.Background(), id, pending.ID, "approve", wrong); err != nil {
		t.Fatal(err)
	}
	if _, err := w.svc.PollLoginApproval(context.Background(), challenge); !errors.Is(err, application.ErrLoginApprovalRejected) {
		t.Fatalf("wrong number poll: %v", err)
	}
}

func TestLoginApproval_ThreeRequestsPerChallengeAndOnePendingPerAccount(t *testing.T) {
	w := mfaService(t)
	w.svc.WithLoginApprovals(w.store, true)
	w.enroll(t)
	first := pushChallenge(t, w)
	for i := 0; i < 3; i++ {
		if _, err := w.svc.StartLoginApproval(context.Background(), first, "admin", "203.0.113.1"); err != nil {
			t.Fatalf("request %d: %v", i+1, err)
		}
	}
	if _, err := w.svc.StartLoginApproval(context.Background(), first, "admin", "203.0.113.1"); !errors.Is(err, domain.ErrLoginApprovalLimit) {
		t.Fatalf("fourth request: %v", err)
	}
	second := pushChallenge(t, w)
	if _, err := w.svc.StartLoginApproval(context.Background(), second, "user", "203.0.113.2"); err != nil {
		t.Fatal(err)
	}
	if _, err := w.svc.PollLoginApproval(context.Background(), first); !errors.Is(err, application.ErrMFARejected) {
		t.Fatalf("superseded challenge still pending: %v", err)
	}
}

func userIDForTest(t *testing.T, w *mfaWorld) string {
	t.Helper()
	u, err := w.store.GetByUsername(context.Background(), "root")
	if err != nil {
		t.Fatal(err)
	}
	return u.ID
}
func containsAction(all, want string) bool {
	for _, part := range strings.Fields(all) {
		if strings.HasPrefix(part, want+":") {
			return true
		}
	}
	return false
}
