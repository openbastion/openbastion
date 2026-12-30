package application_test

// An unknown outcome stays unknown, and the target settles it (ADR-0127 §5).

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/vault/password-vault/internal/application"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/domain"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/infrastructure"
)

// leaseEnds is what time does to a pending version a rotation held.
func leaseEnds(t *testing.T, store *infrastructure.InMemoryStore) {
	t.Helper()
	p, err := store.PendingVersion(context.Background(), "acc")
	if err != nil || p == nil {
		t.Fatalf("no pending version: %v", err)
	}
	if err := store.ReleasePending(context.Background(), "acc", p.Version); err != nil {
		t.Fatal(err)
	}
}

// The connection is lost once the new password was sent, and the target took it: it is verified there
// and then.
func TestRotate_TheAnswerIsLost_TheTargetTookIt(t *testing.T) {
	svc, _, target, _ := rotationService(t, domain.RotationManual)
	target.answerLost = true
	if err := svc.Rotate(context.Background(), adminRoles, "acc", nil); err != nil {
		t.Fatal(err)
	}
	if got := injected(t, svc); got != target.has(host, "app") || got == "old-pw" {
		t.Fatalf("locked out: the Vault injects %q, the target takes %q", got, target.has(host, "app"))
	}
}

// Lost, and the target cannot be asked: nothing is forgotten, nothing is claimed, and the sweep settles
// it — for a manual account too, which no schedule would ever visit — without another change.
func TestRotate_TheAnswerIsLost_AndTheSweepSettlesIt(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		took       bool
		wantEvents string
	}{
		"the target took it": {true, "|vault.rotate|acc|true"},
		"the target did not": {false, "|vault.rotate|acc|false"},
	} {
		t.Run(name, func(t *testing.T) {
			svc, store, target, audit := rotationService(t, domain.RotationManual)
			target.answerLost, target.verifyBad = true, true
			if err := svc.RotateAs(ctx, "ann", adminRoles, "acc", nil); !errors.Is(err, application.ErrRotationUnverified) {
				t.Fatalf("got %v, want an outcome that is not known", err)
			}
			if last := audit.details[len(audit.details)-1]; last["outcome"] != "unknown" {
				t.Fatalf("the audit does not say the outcome is unknown: %v", audit.details)
			}
			target.answerLost, target.verifyBad = false, false

			// The command may still be running: until the lease ends, nobody concludes from the old
			// secret still opening the target.
			if res, err := svc.RotateDue(ctx); err != nil || res != (application.SweepResult{}) {
				t.Fatalf("settled while the version is held: %+v %v", res, err)
			}
			if err := svc.Rotate(ctx, adminRoles, "acc", nil); !errors.Is(err, domain.ErrRotationInProgress) {
				t.Fatalf("a rotation while the version is held: %v", err)
			}
			if a, _ := store.Get(ctx, "acc"); a.RotationUnconfirmedSince != nil {
				t.Fatal("said unconfirmed while a rotation holds it")
			}
			if !tc.took {
				target.passwords[host+"|app"] = "old-pw"
			}
			leaseEnds(t, store)
			if a, _ := store.Get(ctx, "acc"); a.RotationUnconfirmedSince == nil {
				t.Fatal("the account does not say its rotation is unconfirmed")
			}
			if page, _, _ := store.List(ctx, 1, 10); page[0].ID != "acc" || page[0].RotationUnconfirmedSince == nil {
				t.Fatal("the list does not say it")
			}

			sets := target.sets
			res, err := svc.RotateDue(ctx)
			if err != nil || res.Reconciled != 1 || res.Rotated+res.Failed != 0 {
				t.Fatalf("sweep: %+v %v", res, err)
			}
			if target.sets != sets {
				t.Fatal("settling changed the password of a manual account")
			}
			if got := injected(t, svc); got != target.has(host, "app") {
				t.Fatalf("injected %q, the target takes %q", got, target.has(host, "app"))
			}
			if a, _ := store.Get(ctx, "acc"); a.RotationUnconfirmedSince != nil || (a.LastRotatedAt != nil) != tc.took {
				t.Fatalf("after settling: unconfirmed %v, rotated at %v", a.RotationUnconfirmedSince, a.LastRotatedAt)
			}
			if got := audit.events[len(audit.events)-1]; got != tc.wantEvents {
				t.Fatalf("event %q, want %q", got, tc.wantEvents)
			}
			if res, _ := svc.RotateDue(ctx); res != (application.SweepResult{}) {
				t.Fatalf("settled twice: %+v", res)
			}
		})
	}
}

// Neither secret opens the target: it stays unknown, is asked again an hour later, and alerts.
func TestRotateDue_WhatTheTargetCannotSettleStaysUnknownAndAlerts(t *testing.T) {
	ctx := context.Background()
	svc, store, target, audit := rotationService(t, domain.RotationManual)
	now := time.Now()
	svc.WithClock(func() time.Time { return now })
	target.verifyBad = true
	_ = svc.Rotate(ctx, adminRoles, "acc", nil)
	for i := 1; i <= application.DefaultRotationAlertAfter; i++ {
		if res, err := svc.RotateDue(ctx); err != nil || res.Failed != 1 || res.Reconciled != 0 {
			t.Fatalf("sweep %d: %+v %v", i, res, err)
		}
		if res, _ := svc.RotateDue(ctx); res != (application.SweepResult{}) {
			t.Fatalf("asked again at once: %+v", res)
		}
		if a, _ := store.Get(ctx, "acc"); a.RotationUnconfirmedSince == nil {
			t.Fatal("no longer said unconfirmed")
		}
		now = now.Add(application.RotationRetryAfter)
	}
	if n := strings.Count(fmt.Sprint(audit.events), "vault.rotation_overdue"); n != 1 {
		t.Fatalf("%d alerts, want 1: %v", n, audit.events)
	}
	if got := injected(t, svc); got != "old-pw" {
		t.Fatalf("injected %q: an unconfirmed secret", got)
	}
}

// A scheduled account that is due rotates in the same sweep, once settled.
func TestRotateDue_AnOwedRotationIsSettledThenPaid(t *testing.T) {
	ctx := context.Background()
	svc, store, target, _ := rotationService(t, domain.RotationPostUse)
	target.verifyBad = true
	if _, err := svc.RotateAfterUse(ctx, "acc", time.Now()); err != nil {
		t.Fatal(err)
	}
	unconfirmed := target.has(host, "app")
	target.verifyBad = false
	svc.WithClock(func() time.Time { return time.Now().Add(2 * application.RotationRetryAfter) })
	if res, err := svc.RotateDue(ctx); err != nil || res.Rotated != 1 {
		t.Fatalf("%+v %v", res, err)
	}
	if got := injected(t, svc); got != target.has(host, "app") || got == unconfirmed {
		t.Fatal("not rotated after being settled")
	}
	if a, _ := store.Get(ctx, "acc"); a.RotationOwedSince != nil {
		t.Fatal("still owed")
	}
}

// Two administrators rotate the same account at once: the first is done, the second is told one is in
// progress, and what the Vault injects is what the target takes.
func TestRotate_TwoAtOnce_NeverLockTheAccountOut(t *testing.T) {
	ctx := context.Background()
	svc, _, target, _ := rotationService(t, domain.RotationManual)
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	target.beforeSet = func() {
		first := false
		once.Do(func() { first = true })
		if first {
			close(entered)
			<-release
		}
	}
	done := make(chan error, 1)
	go func() { done <- svc.Rotate(ctx, adminRoles, "acc", nil) }()
	<-entered
	second := svc.Rotate(ctx, adminRoles, "acc", nil)
	sweep, sweepErr := svc.RotateDue(ctx)
	close(release)
	first := <-done
	if got := injected(t, svc); got != target.has(host, "app") {
		t.Fatalf("locked out: the Vault injects a secret the target does not take (first %v, second %v)", first, second)
	}
	if first != nil || !errors.Is(second, domain.ErrRotationInProgress) || sweepErr != nil || sweep != (application.SweepResult{}) {
		t.Fatalf("first %v, second %v, sweep %+v %v", first, second, sweep, sweepErr)
	}
}

// Whoever asked for the rotation leaves in the middle of it: it is finished all the same.
func TestRotate_TheCallerLeaves_TheRotationIsFinished(t *testing.T) {
	svc, _, target, _ := rotationService(t, domain.RotationManual)
	ctx, leave := context.WithCancel(context.Background())
	target.beforeSet = leave
	target.obeysContext = true
	if err := svc.Rotate(ctx, adminRoles, "acc", nil); err != nil {
		t.Fatal(err)
	}
	if got := injected(t, svc); got != target.has(host, "app") || got == "old-pw" {
		t.Fatal("not finished")
	}
}

func TestSetOwner(t *testing.T) {
	ctx := context.Background()
	svc, store, _, audit := rotationService(t, domain.RotationManual)
	owner := func() string { a, _ := store.Get(ctx, "acc"); return a.Owner }
	if err := svc.SetOwner(ctx, "ann", adminRoles, "acc", "Équipe bases"); err != nil || owner() != "Équipe bases" {
		t.Fatalf("%v, owner %q", err, owner())
	}
	if fmt.Sprint(audit.events) != "[ann|vault.owner_set|acc|true]" || len(audit.details) != 0 {
		t.Fatalf("events %v, details %v", audit.events, audit.details)
	}
	if err := svc.SetOwner(ctx, "ann", adminRoles, "acc", "a\nb"); !errors.Is(err, domain.ErrBadOwner) {
		t.Fatalf("a line break: %v", err)
	}
	if err := svc.SetOwner(ctx, "ann", adminRoles, "nobody", "x"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("an unknown account: %v", err)
	}
	audit.down = true
	if err := svc.SetOwner(ctx, "ann", adminRoles, "acc", "x"); !errors.Is(err, application.ErrAuditUnavailable) || owner() != "Équipe bases" {
		t.Fatalf("without the audit: %v, owner %q", err, owner())
	}
	audit.down, audit.events = false, nil
	kms, _ := infrastructure.NewLocalKMS()
	denied := application.NewVaultService(store, store, store, kms, &fakeAuthz{}).WithRotation(newFakeTarget(), audit)
	if err := denied.SetOwner(ctx, "bob", []string{"dba"}, "acc", "x"); !errors.Is(err, application.ErrAccessDenied) || owner() != "Équipe bases" ||
		fmt.Sprint(audit.events) != "[bob|vault.owner_set|acc|false]" {
		t.Fatalf("not an administrator: %v, owner %q, %v", err, owner(), audit.events)
	}
	if err := svc.SetOwner(ctx, "ann", adminRoles, "acc", ""); err != nil || owner() != "" {
		t.Fatalf("removing it: %v, %q", err, owner())
	}
}

// Nothing was sent — the reconciliation account cannot log in: nothing is in doubt, and the next attempt
// need not wait.
func TestRotate_NothingWasSent_NothingIsInDoubt(t *testing.T) {
	ctx := context.Background()
	svc, store, target, _ := rotationService(t, domain.RotationManual)
	target.passwords[host+"|root"] = "changed-elsewhere"
	for range 2 {
		if err := svc.Rotate(ctx, adminRoles, "acc", nil); !errors.Is(err, application.ErrRotationRefused) {
			t.Fatalf("got %v", err)
		}
	}
	if p, _ := store.PendingVersion(ctx, "acc"); p != nil || target.sets != 0 || injected(t, svc) != "old-pw" {
		t.Fatalf("pending %v, %d changes", p != nil, target.sets)
	}
}
