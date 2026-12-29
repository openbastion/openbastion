package application_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/cmdpolicy"
	"github.com/openbastion/openbastion/pkg/kubetarget"
	"github.com/openbastion/openbastion/pkg/kubetarget/kubetest"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/application"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/domain"
)

const clusterToken = "eyJhbGciOi.eyJpc3Mi.c2lnbmF0dXJl"

func kubernetesInput(t *testing.T) application.OnboardInput {
	return application.OnboardInput{ID: "pod", Name: "web shell", Username: "bastion", TargetHost: "10.0.0.9:6443", Protocol: domain.ProtocolKubernetes,
		Policy: domain.RotationManual, InitialSecret: []byte(clusterToken),
		Kubernetes: &kubetarget.Target{Authority: kubetest.New(t, true).PEM, ServerName: "k8s.internal", Namespace: "shop", Pod: "web-0", Container: "app"}}
}

// ADR-0238 §5, §6: the account names its cluster, its authority and one container, and holds a token.
func TestOnboardKubernetes_NamesOneContainer_OfAPinnedCluster(t *testing.T) {
	svc, store, _, _ := pinnedService(t)
	ctx := context.Background()
	refused := func(name string, want error, change func(*application.OnboardInput)) {
		t.Helper()
		in := kubernetesInput(t)
		change(&in)
		if err := svc.OnboardPinned(ctx, adminRoles, in); !errors.Is(err, want) {
			t.Errorf("%s: %v, want %v", name, err, want)
		}
		if _, err := store.Get(ctx, in.ID); !errors.Is(err, domain.ErrNotFound) {
			t.Errorf("%s: the refused account exists", name)
		}
	}
	refused("no settings", kubetarget.ErrInvalid, func(in *application.OnboardInput) { in.Kubernetes = nil })
	refused("no authority", kubetarget.ErrInvalid, func(in *application.OnboardInput) { in.Kubernetes.Authority = "" })
	refused("neither a pod nor labels", kubetarget.ErrInvalid, func(in *application.OnboardInput) { in.Kubernetes.Pod = "" })
	refused("a pod and labels", kubetarget.ErrInvalid, func(in *application.OnboardInput) { in.Kubernetes.PodSelector = "app=web" })
	refused("no container", kubetarget.ErrInvalid, func(in *application.OnboardInput) { in.Kubernetes.Container = "" })
	refused("access to the node from the start", kubetarget.ErrInvalid, func(in *application.OnboardInput) { in.Kubernetes.NodeAccess = true })
	refused("a kubeconfig", kubetarget.ErrInvalidToken, func(in *application.OnboardInput) {
		in.InitialSecret = []byte("apiVersion: v1\nkind: Config\nusers: []")
	})
	refused("no token", kubetarget.ErrInvalidToken, func(in *application.OnboardInput) { in.InitialSecret = nil })
	refused("a host key", application.ErrBadHostKey, func(in *application.OnboardInput) { in.HostKey = testHostKey })
	refused("a rotation", application.ErrUnsupportedProtocol, func(in *application.OnboardInput) { in.Policy = domain.RotationPostUse })
	refused("a pod on SSH", application.ErrNotKubernetes, func(in *application.OnboardInput) { in.Protocol, in.HostKey = "ssh", testHostKey })
	refused("a database name", application.ErrNotDatabase, func(in *application.OnboardInput) { in.DatabaseName = "sales" })
	for _, address := range []string{"", "k8s", "https://k8s:6443", "k8s:6443/api", "k8s:0", "k8s:http", "k8s:65536", ":6443", "k8s_1:6443"} {
		refused("the address "+address, application.ErrBadClusterAddress, func(in *application.OnboardInput) { in.TargetHost = address })
	}

	in := kubernetesInput(t)
	if err := svc.OnboardPinned(ctx, adminRoles, in); err != nil {
		t.Fatal(err)
	}
	a, err := store.Get(ctx, "pod")
	if err != nil || a.Kubernetes == nil || !reflect.DeepEqual(a.Kubernetes.Command, []string{"/bin/sh"}) || a.Kubernetes.Pod != "web-0" || a.Kubernetes.NodeAccess {
		t.Fatalf("stored: %+v, %v", a, err)
	}
	a.Kubernetes.Command[0] = "/bin/evil" // a caller's copy is its own
	if again, _ := store.Get(ctx, "pod"); again.Kubernetes.Command[0] != "/bin/sh" {
		t.Error("the store handed out its own record")
	}
}

// ADR-0238 §8: the labels are stored in one form, and a change of authority leaves them.
func TestKubernetesAccount_BySelection(t *testing.T) {
	svc, store, _, _ := pinnedService(t)
	ctx := context.Background()
	in := kubernetesInput(t)
	in.Kubernetes.Pod, in.Kubernetes.PodSelector = "", "tier=front, app=web"
	authority := in.Kubernetes.Authority
	if err := svc.OnboardPinned(ctx, adminRoles, in); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SetKubernetesAuthority(ctx, "ann", adminRoles, "pod", authority, "other.internal"); err != nil {
		t.Fatal(err)
	}
	if a, err := store.Get(ctx, "pod"); err != nil || a.Kubernetes.PodSelector != "app=web,tier=front" || a.Kubernetes.Pod != "" || a.Kubernetes.ServerName != "other.internal" {
		t.Fatalf("%+v %v", a.Kubernetes, err)
	}
}

// The settings of the other protocols do not apply; a command policy does (ADR-0238 § 15, increment (c)).
func TestKubernetesAccount_RefusesTheSettingsOfOtherProtocols(t *testing.T) {
	svc, _, _, _ := pinnedService(t)
	ctx := context.Background()
	if err := svc.OnboardPinned(ctx, adminRoles, kubernetesInput(t)); err != nil {
		t.Fatal(err)
	}
	policy := cmdpolicy.Policy{Rules: []cmdpolicy.Rule{{Command: "reboot", Outcome: cmdpolicy.Deny}}, Otherwise: cmdpolicy.Allow}
	if got, err := svc.SetCommandPolicy(ctx, "ann", adminRoles, "pod", policy); err != nil || len(got.Rules) != 1 {
		t.Errorf("a command policy: %+v %v", got, err)
	}
	if got, err := svc.TryCommandPolicy(ctx, adminRoles, "pod", policy, []string{"reboot"}); err != nil || len(got) != 1 {
		t.Errorf("the trial of a command policy: %+v %v", got, err)
	}
	if _, _, err := svc.SetTLSPin(ctx, "ann", adminRoles, "pod", strings.Repeat("ab", 32), "k8s.internal"); !errors.Is(err, application.ErrUnsupportedProtocol) {
		t.Errorf("a leaf pin: %v", err)
	}
	if _, err := svc.SetHostKey(ctx, "ann", adminRoles, "pod", testHostKey); !errors.Is(err, application.ErrUnsupportedProtocol) {
		t.Errorf("a host key: %v", err)
	}
	if err := svc.SetDatabaseMode(ctx, "ann", adminRoles, "pod", domain.DatabaseReadWrite); !errors.Is(err, application.ErrNotDatabase) {
		t.Errorf("a database mode: %v", err)
	}
}

// ADR-0238 §3: the token of a cluster goes to the Kubernetes Proxy, and to no other.
func TestKubernetesScope_OnlyForItsProxy(t *testing.T) {
	svc, _, _, _ := pinnedService(t)
	ctx := context.Background()
	if err := svc.OnboardPinned(ctx, adminRoles, kubernetesInput(t)); err != nil {
		t.Fatal(err)
	}
	for _, proxy := range []string{"ssh-proxy", "rdp-vnc-proxy", "database-proxy", ""} {
		if _, _, err := svc.AuthorizeScope(ctx, "s1", "pod", proxy, time.Minute); !errors.Is(err, application.ErrProxyProtocolMismatch) {
			t.Errorf("a scope for %q: %v", proxy, err)
		}
	}
	token, _, err := svc.AuthorizeScope(ctx, "s1", "pod", "kubernetes-proxy", time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.FetchCredential(ctx, token, "ssh-proxy", ""); err == nil {
		t.Fatal("another proxy redeemed the scope")
	}
	if token, _, err = svc.AuthorizeScope(ctx, "s1", "pod", "kubernetes-proxy", time.Minute); err != nil {
		t.Fatal(err)
	}
	got, err := svc.FetchCredential(ctx, token, "kubernetes-proxy", "")
	if err != nil {
		t.Fatal(err)
	}
	if got.Type != "kubernetes-token" || string(got.Material) != clusterToken || got.TargetHost != "10.0.0.9:6443" || got.Kubernetes == nil || got.Kubernetes.Container != "app" {
		t.Fatalf("delivered: %+v", got)
	}
}

func TestSetKubernetes_IsAuthorizedAuditedFirst_AndForKubernetesOnly(t *testing.T) {
	svc, store, authz, audit := pinnedService(t)
	ctx := context.Background()
	if err := svc.OnboardPinned(ctx, adminRoles, kubernetesInput(t)); err != nil {
		t.Fatal(err)
	}
	if err := onboardTest(svc, ctx, adminRoles, "shell", "s", "root", host, "ssh", domain.RotationManual, []byte("pw")); err != nil {
		t.Fatal(err)
	}
	other := kubetest.New(t, true).PEM
	before, _ := store.Get(ctx, "pod")
	unchanged := func(name string, want error, account string) {
		t.Helper()
		if _, err := svc.SetKubernetesNodeAccess(ctx, "ann", adminRoles, account, true); !errors.Is(err, want) {
			t.Errorf("%s: node access: %v, want %v", name, err, want)
		}
		if _, err := svc.SetKubernetesAuthority(ctx, "ann", adminRoles, account, other, "other.internal"); !errors.Is(err, want) {
			t.Errorf("%s: authority: %v, want %v", name, err, want)
		}
		if a, _ := store.Get(ctx, "pod"); !reflect.DeepEqual(a.Kubernetes, before.Kubernetes) {
			t.Errorf("%s: the account changed: %+v", name, a.Kubernetes)
		}
	}
	authz.allowed = false
	unchanged("without the right", application.ErrAccessDenied, "pod")
	audit.down = true
	unchanged("a refusal nobody can write", application.ErrAuditUnavailable, "pod")
	authz.allowed = true
	unchanged("a change nobody can write", application.ErrAuditUnavailable, "pod")
	audit.down = false
	unchanged("an SSH account", application.ErrNotKubernetes, "shell")
	if _, err := svc.SetKubernetesAuthority(ctx, "ann", adminRoles, "pod", "nonsense", "k8s.internal"); !errors.Is(err, kubetarget.ErrInvalid) {
		t.Errorf("not an authority: %v", err)
	}

	audit.events, audit.details = nil, nil
	if _, err := svc.SetKubernetesAuthority(ctx, "ann", adminRoles, "pod", other, "Other.internal"); err != nil {
		t.Fatal(err)
	}
	if authz.lastResource != "vault:account-admin:pod" || authz.lastAction != "vault:account:pin" {
		t.Errorf("the authority asked %s %s", authz.lastResource, authz.lastAction)
	}
	if _, err := svc.SetKubernetesNodeAccess(ctx, "ann", adminRoles, "pod", true); err != nil {
		t.Fatal(err)
	}
	if authz.lastAction != "vault:account:kubernetes-node-access" {
		t.Errorf("the node access asked %s", authz.lastAction)
	}
	if a, _ := store.Get(ctx, "pod"); a.Kubernetes.Authority != other || a.Kubernetes.ServerName != "other.internal" || !a.Kubernetes.NodeAccess || a.Kubernetes.Pod != "web-0" {
		t.Errorf("stored: %+v", a.Kubernetes)
	}
	if got := strings.Join(audit.events, " "); got != "ann|vault.kubernetes_authority_set|pod|true ann|vault.kubernetes_node_access_set|pod|true" {
		t.Errorf("audit: %s", got)
	}
	if len(audit.details) != 2 || audit.details[0]["server_name"] != "other.internal" || len(audit.details[0]["authority_sha256"]) != 64 || audit.details[1]["allowed"] != "true" {
		t.Errorf("details: %v", audit.details)
	}
	if err := store.Disable(ctx, "pod"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.SetKubernetesNodeAccess(ctx, "ann", adminRoles, "pod", false); !errors.Is(err, domain.ErrNotFound) {
		t.Errorf("a disabled account: %v", err)
	}
}
