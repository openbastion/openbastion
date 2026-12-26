package application_test

// An operator's catalogue of accounts (ADR-0161): the active accounts the Authorization Service
// says session:create is allowed on, and nothing the Vault decides itself.

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/accesscontext"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/application"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/domain"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/infrastructure"
)

// decidingAuthz allows session:create on the resources it is given, records every batch, and can
// fail or answer short.
type decidingAuthz struct {
	allow   map[string]bool
	err     error
	short   bool
	batches [][]string
	roles   []string
	actions []string

	unmet map[string][]string // resource → kinds (ADR-0236)
	known []*accesscontext.Facts
}

func (a *decidingAuthz) CheckAccess(context.Context, []string, string, string) (bool, string, error) {
	return false, "", errors.New("the catalogue must ask in batches")
}

func (a *decidingAuthz) AllowedExact(_ context.Context, known *accesscontext.Facts, roles []string, action string, resources []string) ([]bool, [][]string, error) {
	a.batches = append(a.batches, resources)
	a.roles, a.actions = roles, append(a.actions, action)
	if a.err != nil {
		return nil, nil, a.err
	}
	out := make([]bool, len(resources))
	for i, r := range resources {
		out[i] = a.allow[r]
	}
	if a.short {
		out = out[:len(out)-1]
	}
	a.known = append(a.known, known)
	if a.unmet == nil {
		return out, nil, nil
	}
	unmet := make([][]string, len(resources))
	for i, r := range resources {
		unmet[i] = a.unmet[r]
	}
	return out, unmet, nil
}

func catalogue(t *testing.T, authz *decidingAuthz, ids ...string) (*application.VaultService, *infrastructure.InMemoryStore) {
	t.Helper()
	kms, err := infrastructure.NewLocalKMS()
	if err != nil {
		t.Fatal(err)
	}
	store := infrastructure.NewInMemoryStore()
	for _, id := range ids {
		if err := store.Create(context.Background(), &domain.PrivilegedAccount{
			ID: id, Name: "name-" + id, Username: "root", TargetHost: "10.0.0.1:22", Protocol: "ssh",
			RotationPolicy: domain.RotationManual, CreatedAt: time.Now(), ApprovalRequired: id == "b",
		}); err != nil {
			t.Fatal(err)
		}
	}
	return application.NewVaultService(store, store, store, kms, authz), store
}

func TestUsableAccounts_AreExactlyTheAuthorizationServicesDecisions(t *testing.T) {
	authz := &decidingAuthz{allow: map[string]bool{"vault:account:b": true, "vault:account:c": true}}
	svc, store := catalogue(t, authz, "c", "a", "b", "d")
	if err := store.Disable(context.Background(), "c"); err != nil {
		t.Fatal(err)
	}
	got, truncated, err := svc.UsableAccounts(context.Background(), nil, []string{"dba", "oncall"})
	if err != nil || truncated {
		t.Fatalf("UsableAccounts: %v, truncated %v", err, truncated)
	}
	// b only: a and d are not allowed, c is allowed but disabled.
	if fmt.Sprint(got) != "[{{b name-b ssh true} []}]" {
		t.Fatalf("catalogue %v, want b alone", got)
	}
	if fmt.Sprint(authz.batches) != "[[vault:account:a vault:account:b vault:account:d]]" || fmt.Sprint(authz.actions) != "[session:create]" {
		t.Fatalf("asked %v for %v, want session:create on each active account", authz.batches, authz.actions)
	}
	if strings.Join(authz.roles, ",") != "dba,oncall" {
		t.Fatalf("roles asked %v, want the caller's", authz.roles)
	}
}

func TestUsableAccounts_AsksInBatches_AndTruncatesWhatItCannotReturn(t *testing.T) {
	ids := make([]string, application.MaxUsableAccounts+50)
	allow := map[string]bool{}
	for i := range ids {
		ids[i] = fmt.Sprintf("acc%04d", i)
		allow["vault:account:"+ids[i]] = true
	}
	authz := &decidingAuthz{allow: allow}
	svc, _ := catalogue(t, authz, ids...)
	got, truncated, err := svc.UsableAccounts(context.Background(), nil, []string{"dba"})
	if err != nil || !truncated || len(got) != application.MaxUsableAccounts {
		t.Fatalf("%d accounts, truncated %v, %v; want %d and truncated", len(got), truncated, err, application.MaxUsableAccounts)
	}
	for _, b := range authz.batches {
		if len(b) > application.UsableBatch {
			t.Fatalf("a batch of %d questions, over %d", len(b), application.UsableBatch)
		}
	}
	if got[0].ID != "acc0000" || got[len(got)-1].ID != fmt.Sprintf("acc%04d", application.MaxUsableAccounts-1) {
		t.Fatalf("not the first accounts in id order: %s … %s", got[0].ID, got[len(got)-1].ID)
	}
}

func TestUsableAccounts_NoPartialList(t *testing.T) {
	ids := make([]string, application.UsableBatch+1)
	allow := map[string]bool{}
	for i := range ids {
		ids[i] = fmt.Sprintf("acc%04d", i)
		allow["vault:account:"+ids[i]] = true
	}
	for name, authz := range map[string]*decidingAuthz{
		"the Authorization Service fails": {allow: allow, err: errors.New("dial tcp: connection refused")},
		"an answer short of one decision": {allow: allow, short: true},
	} {
		t.Run(name, func(t *testing.T) {
			svc, _ := catalogue(t, authz, ids...)
			got, _, err := svc.UsableAccounts(context.Background(), nil, []string{"dba"})
			if !errors.Is(err, application.ErrAuthorizationUnavailable) || got != nil {
				t.Fatalf("%v, %d accounts; want ErrAuthorizationUnavailable and none", err, len(got))
			}
		})
	}
}

func TestUsableAccounts_RefusesMoreAccountsThanItReads(t *testing.T) {
	ids := make([]string, application.MaxUsableScan+1)
	for i := range ids {
		ids[i] = fmt.Sprintf("acc%05d", i)
	}
	authz := &decidingAuthz{}
	svc, _ := catalogue(t, authz, ids...)
	if _, _, err := svc.UsableAccounts(context.Background(), nil, []string{"dba"}); !errors.Is(err, application.ErrTooManyAccounts) {
		t.Fatalf("%v, want ErrTooManyAccounts", err)
	}
	if len(authz.batches) != 0 {
		t.Fatalf("asked %d batches before refusing", len(authz.batches))
	}
}

// ADR-0236 §14: an account closed only by its conditions is shown with what is lacking; to a Gateway
// that says nothing of the request, and could not read it, it is not.
func TestUsableAccounts_WhatOnlyConditionsClose(t *testing.T) {
	authz := &decidingAuthz{allow: map[string]bool{"vault:account:a": true}, unmet: map[string][]string{"vault:account:b": {"time", "network"}}}
	svc, _ := catalogue(t, authz, "a", "b", "c")
	known := accesscontext.Facts{SecondFactor: true}
	got, _, err := svc.UsableAccounts(context.Background(), &known, []string{"dba"})
	if err != nil || fmt.Sprint(got) != "[{{a name-a ssh false} []} {{b name-b ssh true} [time network]}]" {
		t.Fatalf("%v, %v", got, err)
	}
	if len(authz.known) != 1 || authz.known[0] == nil || *authz.known[0] != known {
		t.Fatalf("asked under %v", authz.known)
	}
	got, _, err = svc.UsableAccounts(context.Background(), nil, []string{"dba"})
	if err != nil || fmt.Sprint(got) != "[{{a name-a ssh false} []}]" {
		t.Fatalf("for an earlier Gateway: %v, %v", got, err)
	}
}
