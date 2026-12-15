package application_test

import (
	"context"
	"errors"
	"testing"

	"github.com/openbastion/openbastion/services/vault/password-vault/internal/application"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/domain"
)

func TestSetBrowserSFTPPolicyIsPerDirectionAuditedAndSSHOnly(t *testing.T) {
	svc, store, authz, audit := pinnedService(t)
	ctx := context.Background()
	if err := onboardTest(svc, ctx, adminRoles, "shell", "s", "root", host, "ssh", domain.RotationManual, []byte("pw")); err != nil {
		t.Fatal(err)
	}
	if err := svc.OnboardPinned(ctx, adminRoles, application.OnboardInput{ID: "desk", Name: "d", Username: "operator", TargetHost: "10.0.0.5:3389", Protocol: "rdp", Policy: domain.RotationManual, InitialSecret: []byte("pw")}); err != nil {
		t.Fatal(err)
	}
	policy := func() domain.BrowserSFTPPolicy { a, _ := store.Get(ctx, "shell"); return a.BrowserSFTPPolicy }
	if policy() != (domain.BrowserSFTPPolicy{}) {
		t.Fatal("browser SFTP must be disabled by default")
	}
	want := domain.BrowserSFTPPolicy{UploadEnabled: true, DownloadEnabled: false}
	authz.allowed, audit.down = false, true
	if err := svc.SetBrowserSFTPPolicy(ctx, "operator", []string{"dba"}, "shell", want); !errors.Is(err, application.ErrAuditUnavailable) || policy() != (domain.BrowserSFTPPolicy{}) {
		t.Fatalf("unaudited refusal changed policy: %v %+v", err, policy())
	}
	audit.down = false
	if err := svc.SetBrowserSFTPPolicy(ctx, "operator", []string{"dba"}, "shell", want); !errors.Is(err, application.ErrAccessDenied) || policy() != (domain.BrowserSFTPPolicy{}) {
		t.Fatalf("unauthorized caller changed policy: %v %+v", err, policy())
	}
	if authz.lastResource != "vault:account-admin:shell" || authz.lastAction != "vault:account:browser-sftp-policy" {
		t.Fatalf("authorization checked %s %s", authz.lastResource, authz.lastAction)
	}
	authz.allowed = true
	audit.down = true
	if err := svc.SetBrowserSFTPPolicy(ctx, "operator", adminRoles, "shell", want); !errors.Is(err, application.ErrAuditUnavailable) || policy() != (domain.BrowserSFTPPolicy{}) {
		t.Fatalf("policy changed without audit: %v %+v", err, policy())
	}
	audit.down = false
	if err := svc.SetBrowserSFTPPolicy(ctx, "operator", adminRoles, "shell", want); err != nil || policy() != want {
		t.Fatalf("set upload-only policy: %v %+v", err, policy())
	}
	want = domain.BrowserSFTPPolicy{UploadEnabled: true, DownloadEnabled: true}
	if err := svc.SetBrowserSFTPPolicy(ctx, "operator", adminRoles, "shell", want); err != nil || policy() != want {
		t.Fatalf("enable both directions: %v %+v", err, policy())
	}
	if err := svc.SetBrowserSFTPPolicy(ctx, "operator", adminRoles, "desk", want); !errors.Is(err, application.ErrNotSSH) {
		t.Fatalf("RDP account accepted browser SFTP policy: %v", err)
	}
	wantEvents := []string{
		"operator|vault.browser_sftp_policy_set|shell|false",
		"operator|vault.browser_sftp_policy_set|shell|true",
		"operator|vault.browser_sftp_policy_set|shell|true",
	}
	if len(audit.events) != len(wantEvents) {
		t.Fatalf("audit events=%v", audit.events)
	}
	for i := range wantEvents {
		if audit.events[i] != wantEvents[i] {
			t.Fatalf("audit events=%v", audit.events)
		}
	}
}
