package application_test

import (
	"context"
	"errors"
	"fmt"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/application"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/domain"
	"sync"
)

// fakeTarget is the targets: for each host and user, the password it takes.
type fakeTarget struct {
	mu        sync.Mutex
	passwords map[string]string // host|user -> password
	setFails  bool              // the target refuses the change
	verifyBad bool              // the change is made, the new password does not open the target
	sets      int
	refuses   error // the address of the target is refused: it is not connected to
	// answerLost: the change is made, and the connection is lost before the target says so.
	answerLost bool
	last       application.RotationTarget
	beforeSet  func() // called before a change, without the lock
	// obeysContext: a change whose context ended is cut, as a connection is.
	obeysContext bool
}

func newFakeTarget() *fakeTarget { return &fakeTarget{passwords: map[string]string{}} }

func (f *fakeTarget) SetPassword(ctx context.Context, target application.RotationTarget, admin string, adminSecret []byte, user string, newSecret []byte) error {
	if f.beforeSet != nil {
		f.beforeSet()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.refuses != nil {
		return f.refuses
	}
	if target.HostKey != testHostKey {
		return fmt.Errorf("%w: the target is not the one pinned", domain.ErrTargetUnreached)
	}
	if f.setFails {
		return fmt.Errorf("%w: chpasswd: permission denied", domain.ErrTargetCommandFailed)
	}
	if p, ok := f.passwords[target.Site+target.Host+"|"+admin]; ok && p != string(adminSecret) {
		return fmt.Errorf("%w: the reconciliation account cannot log in", domain.ErrTargetUnreached)
	}
	if f.obeysContext && ctx.Err() != nil {
		return ctx.Err()
	}
	f.sets++
	f.last = target
	f.passwords[target.Site+target.Host+"|"+user] = string(newSecret)
	if f.answerLost {
		return errors.New("wait: remote command exited without exit status or exit signal")
	}
	return nil
}

func (f *fakeTarget) Verify(_ context.Context, target application.RotationTarget, user string, secret []byte) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.refuses != nil {
		return f.refuses
	}
	if target.HostKey != testHostKey {
		return errors.New("the target is not the one pinned")
	}
	if f.verifyBad {
		return errors.New("permission denied")
	}
	if p, ok := f.passwords[target.Site+target.Host+"|"+user]; !ok || p != string(secret) {
		return errors.New("permission denied")
	}
	return nil
}

func (f *fakeTarget) has(host, user string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.passwords[host+"|"+user]
}

// fakeAudit records the events; down refuses them.
type fakeAudit struct {
	mu      sync.Mutex
	events  []string
	details []map[string]string
	// accounts are the creations and withdrawals of accounts, apart: they set the stage of every test.
	accounts []string
	down     bool
	// refuses says which actions the audit does not take, when down is not enough.
	refuses string
}

func (a *fakeAudit) EmitEvent(_ context.Context, actorID, action, resourceType, resourceID string, success bool) error {
	return a.EmitEventWithDetails(context.Background(), actorID, action, resourceType, resourceID, nil, success)
}

func (a *fakeAudit) EmitEventWithDetails(_ context.Context, actorID, action, resourceType, resourceID string, details map[string]string, success bool) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.down || (a.refuses != "" && a.refuses == action) {
		return errors.New("audit unreachable")
	}
	event := fmt.Sprintf("%s|%s|%s|%v", actorID, action, resourceID, success)
	if action == "vault.account_created" || action == "vault.account_withdrawn" {
		a.accounts = append(a.accounts, event)
		return nil
	}
	a.events = append(a.events, event)
	if details == nil {
		return nil
	}
	copyDetails := make(map[string]string, len(details))
	for key, value := range details {
		copyDetails[key] = value
	}
	a.details = append(a.details, copyDetails)
	return nil
}

// testHostKey is the pinned host key of every test target (ADR-0039).
const testHostKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIC4DoGHWLAW6lDc2nUPEk0OinOIhont/UMnJzJUQCiKK"

// onboardTest onboards an account with its target's host key pinned (ADR-0039).
func onboardTest(svc *application.VaultService, ctx context.Context, roles []string, id, name, user, host, proto string, policy domain.RotationPolicy, secret []byte) error {
	return svc.OnboardPinned(ctx, roles, application.OnboardInput{ID: id, Name: name, Username: user, TargetHost: host, Protocol: proto,
		Policy: policy, InitialSecret: secret, HostKey: testHostKey})
}

// fetchMaterial is the secret FetchCredential delivers.
func fetchMaterial(svc *application.VaultService, ctx context.Context, token, proxy string) ([]byte, error) {
	d, err := svc.FetchCredential(ctx, token, proxy, "")
	return d.Material, err
}
