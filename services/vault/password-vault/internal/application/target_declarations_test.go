package application_test

// Targets declared in Kubernetes (ADR-0242): a declaration opens nothing, an administrator adopts what
// was read, and the audit has every step first.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/openbastion/openbastion/pkg/kubetarget"
	"github.com/openbastion/openbastion/pkg/kubetarget/kubetest"
	"github.com/openbastion/openbastion/pkg/targetdial"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/application"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/domain"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/infrastructure"
)

type declarationRig struct {
	*application.VaultService
	store *infrastructure.InMemoryStore
	audit *fakeAudit
	authz *fakeAuthz
	disc  application.TargetDiscovery
}

func newDeclarationRig(t *testing.T) *declarationRig {
	t.Helper()
	kms, err := infrastructure.NewLocalKMS()
	if err != nil {
		t.Fatal(err)
	}
	policy, err := targetdial.PolicyFromEnv(func(name string) string {
		return map[string]string{"TARGET_DENIED_CIDRS": "10.96.0.0/12", "TARGET_CLUSTER_SERVICES": "db.billing.svc.cluster.local:5432=10.96.7.9"}[name]
	})
	if err != nil {
		t.Fatal(err)
	}
	cluster, err := application.NormalizeDeclaredCluster(application.DeclaredCluster{Address: "k8s.example.com:6443", Authority: kubetest.New(t, true).PEM, ServerName: "k8s.example.com"})
	if err != nil {
		t.Fatal(err)
	}
	r := &declarationRig{store: infrastructure.NewInMemoryStore(), audit: &fakeAudit{}, authz: &fakeAuthz{allowed: true}}
	r.disc = application.TargetDiscovery{Declarations: r.store, Namespaces: []string{"billing", "shop"}, Refused: policy.Check, Service: policy.ClusterService, OpensHost: policy.OpensHost, Cluster: cluster}
	r.VaultService = application.NewVaultService(r.store, r.store, r.store, kms, r.authz).WithRotation(newFakeTarget(), r.audit).WithTargetDiscovery(r.disc)
	return r
}

const webSpec = `{"protocol":"ssh","address":"SRV-01.example.com:22","username":"root","description":"Serveur de facturation"}`

func (r *declarationRig) report(t *testing.T, namespace string, specs map[string]string) {
	t.Helper()
	if err := r.ReportDeclarations(context.Background(), namespace, declaredSpecs(specs)); err != nil {
		t.Fatal(err)
	}
}

func declaredSpecs(specs map[string]string) []application.DeclaredSpec {
	out := []application.DeclaredSpec{}
	for name, spec := range specs {
		out = append(out, application.DeclaredSpec{Name: name, Spec: json.RawMessage(spec)})
	}
	return out
}

func (r *declarationRig) list(t *testing.T, statuses ...domain.DeclarationStatus) []application.DeclarationView {
	t.Helper()
	found, err := r.ListDeclarations(context.Background(), adminRoles, statuses, 1, 100)
	if err != nil {
		t.Fatal(err)
	}
	return found.Items
}

func (r *declarationRig) only(t *testing.T) application.DeclarationView {
	t.Helper()
	items := r.list(t)
	if len(items) != 1 {
		t.Fatalf("%d declarations, want 1: %+v", len(items), items)
	}
	return items[0]
}

func ref(d application.DeclarationView) application.DeclarationRef {
	return application.DeclarationRef{Namespace: d.Namespace, Name: d.Name, Digest: d.Digest}
}

func sshAccount(id string) application.OnboardInput {
	return application.OnboardInput{ActorID: "ann", ID: id, Name: id, Policy: domain.RotationManual, InitialSecret: []byte("pw"), HostKey: testHostKey}
}

func (r *declarationRig) eventsAre(t *testing.T, want ...string) {
	t.Helper()
	if got := strings.Join(r.audit.events, "\n"); got != strings.Join(want, "\n") {
		t.Fatalf("audit:\n%s\nwant:\n%s", got, strings.Join(want, "\n"))
	}
	r.audit.events = nil
}

func TestDeclaration_OpensNothing_UntilItIsAdopted(t *testing.T) {
	r := newDeclarationRig(t)
	ctx := context.Background()
	r.report(t, "billing", map[string]string{"web": webSpec})
	r.eventsAre(t, "|vault.target_proposed|billing/web|true")
	if d := r.audit.details[0]; d["address"] != "srv-01.example.com:22" || d["protocol"] != "ssh" || d["username"] != "root" || len(d["declaration_sha256"]) != 64 {
		t.Fatalf("details: %v", d)
	}
	d := r.only(t)
	if d.Status() != domain.DeclarationProposed || d.Target.Address != "srv-01.example.com:22" || d.Target.Description != "Serveur de facturation" {
		t.Fatalf("%+v", d.TargetDeclaration)
	}
	// Not an account by any name, nor in any catalogue.
	if accounts, total, err := r.ListAccounts(ctx, adminRoles, 1, 100); err != nil || total != 0 || len(accounts) != 0 {
		t.Fatalf("accounts: %v %d %v", accounts, total, err)
	}
	if all, err := r.store.ActiveSummaries(ctx, 10); err != nil || len(all) != 0 {
		t.Fatalf("catalogue: %v %v", all, err)
	}
	for _, id := range []string{"web", "billing/web", d.Digest} {
		if _, _, err := r.AuthorizeScope(ctx, "s", id, "ssh-proxy", 1e9); err == nil {
			t.Fatalf("a scope on %q", id)
		}
	}

	if err := r.AdoptDeclaration(ctx, adminRoles, ref(d), sshAccount("acc_web")); err != nil {
		t.Fatal(err)
	}
	r.eventsAre(t, "ann|vault.target_adopted|billing/web|true")
	if got := strings.Join(r.audit.accounts, ","); got != "ann|vault.account_created|acc_web|true" {
		t.Fatalf("accounts in the audit: %s", got)
	}
	a, err := r.GetAccount(ctx, "acc_web")
	if err != nil || a.TargetHost != "srv-01.example.com:22" || a.Username != "root" || a.Protocol != "ssh" || a.HostKey != testHostKey {
		t.Fatalf("%+v, %v", a, err)
	}
	if _, _, err := r.AuthorizeScope(ctx, "s", "acc_web", "ssh-proxy", 1e9); err != nil {
		t.Fatalf("the adopted account opens nothing: %v", err)
	}
	if d := r.only(t); d.Status() != domain.DeclarationAdopted || d.AccountID != "acc_web" {
		t.Fatalf("%+v", d.TargetDeclaration)
	}
	if err := r.AdoptDeclaration(ctx, adminRoles, ref(d), sshAccount("acc_again")); !errors.Is(err, domain.ErrDeclarationChanged) {
		t.Fatalf("adopted twice: %v", err)
	}
}

// Rule 12. The address changed between what the administrator read and the click.
func TestAdoption_IsOfWhatWasRead_AndOfNothingElse(t *testing.T) {
	r := newDeclarationRig(t)
	ctx := context.Background()
	r.report(t, "billing", map[string]string{"web": webSpec})
	read := r.only(t)
	r.report(t, "billing", map[string]string{"web": strings.Replace(webSpec, "SRV-01", "evil", 1)})
	r.audit.events = nil
	refused := func(what string, ref application.DeclarationRef, want error) {
		t.Helper()
		if err := r.AdoptDeclaration(ctx, adminRoles, ref, sshAccount("acc_web")); !errors.Is(err, want) {
			t.Fatalf("%s: %v", what, err)
		}
		if err := r.DismissDeclaration(ctx, "ann", adminRoles, ref); !errors.Is(err, want) {
			t.Fatalf("%s, set aside: %v", what, err)
		}
		if _, err := r.store.Get(ctx, "acc_web"); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("%s: an account was created (%v)", what, err)
		}
		r.eventsAre(t)
	}
	refused("the declaration changed", ref(read), domain.ErrDeclarationChanged)
	now := ref(r.only(t))
	refused("no digest", application.DeclarationRef{Namespace: now.Namespace, Name: now.Name}, domain.ErrDeclarationChanged)
	refused("another name", application.DeclarationRef{Namespace: "billing", Name: "nothing", Digest: now.Digest}, domain.ErrDeclarationNotFound)
	refused("the same name elsewhere", application.DeclarationRef{Namespace: "shop", Name: "web", Digest: now.Digest}, domain.ErrDeclarationNotFound)

	// The namespace is no longer watched: what it said is no longer adopted, nor shown.
	disc := r.disc
	disc.Namespaces = []string{"shop"}
	r.WithTargetDiscovery(disc)
	refused("a namespace no longer watched", now, domain.ErrDeclarationNotFound)
	if items := r.list(t); len(items) != 0 {
		t.Fatalf("still shown: %+v", items[0].TargetDeclaration)
	}
	r.WithTargetDiscovery(r.disc)
	if err := r.AdoptDeclaration(ctx, adminRoles, now, sshAccount("acc_web")); err != nil {
		t.Fatalf("what is read now: %v", err)
	}
}

// The configured cluster is part of what an administrator reads of a pod.
func TestAdoption_OfAPod_TakesItsClusterFromTheConfiguration(t *testing.T) {
	r := newDeclarationRig(t)
	ctx := context.Background()
	const spec = `{"username":"shell","pods":{"labels":{"tier":"front","app":"web"},"container":"app","command":["/bin/bash"]}}`
	r.report(t, "shop", map[string]string{"web": spec})
	d := r.only(t)
	if d.Pods == nil || d.Pods.Namespace != "shop" || d.Pods.PodSelector != "app=web,tier=front" || d.Target.Address != "k8s.example.com:6443" || d.Target.Protocol != "kubernetes" {
		t.Fatalf("%+v %+v", d.TargetDeclaration, d.Pods)
	}
	in := application.OnboardInput{ActorID: "ann", ID: "acc_pod", Name: "pod", Policy: domain.RotationManual, InitialSecret: []byte("eyJhbGciOiJSUzI1NiJ9.e30.c2ln")}
	moved := r.disc
	moved.Cluster = &application.DeclaredCluster{Address: r.disc.Cluster.Address, Authority: r.disc.Cluster.Authority, ServerName: "other.example.com"}
	r.WithTargetDiscovery(moved)
	if err := r.AdoptDeclaration(ctx, adminRoles, ref(d), in); !errors.Is(err, domain.ErrDeclarationChanged) {
		t.Fatalf("another cluster than the one read: %v", err)
	}
	r.WithTargetDiscovery(r.disc)
	if err := r.AdoptDeclaration(ctx, adminRoles, ref(d), in); err != nil {
		t.Fatal(err)
	}
	a, err := r.GetAccount(ctx, "acc_pod")
	if err != nil || a.Kubernetes == nil || a.Kubernetes.Namespace != "shop" || a.Kubernetes.ServerName != "k8s.example.com" || a.Kubernetes.NodeAccess || a.Kubernetes.Command[0] != "/bin/bash" {
		t.Fatalf("%+v, %v", a, err)
	}
}

// Rules 3 and 9: the Vault reads each field itself.
func TestDeclaration_IsReadAsAnythingAStrangerWrote(t *testing.T) {
	r := newDeclarationRig(t)
	for name, tc := range map[string]struct{ spec, problem string }{
		"secret":         {`{"protocol":"ssh","address":"a:22","username":"root","password":"x"}`, application.ProblemSpec},
		"host-key":       {`{"protocol":"ssh","address":"a:22","username":"root","hostKey":"ssh-ed25519 AAAA"}`, application.ProblemSpec},
		"certificate":    {`{"protocol":"rdp","address":"a:3389","username":"root","tlsCertificateSha256":"00"}`, application.ProblemSpec},
		"namespace":      {`{"username":"s","pods":{"namespace":"kube-system","labels":{"a":"b"},"container":"c"}}`, application.ProblemSpec},
		"service-port":   {`{"protocol":"ssh","service":{"name":"db"},"username":"root"}`, application.ProblemService},
		"service-name":   {`{"protocol":"ssh","service":{"name":"db.shop","port":5432},"username":"root"}`, application.ProblemService},
		"service-closed": {`{"protocol":"ssh","service":{"name":"db","port":22},"username":"root"}`, application.ProblemServiceClosed},
		"service-space":  {`{"protocol":"ssh","service":{"name":"db","namespace":"shop","port":5432},"username":"root"}`, application.ProblemSpec},
		"service-host":   {`{"protocol":"ssh","service":{"name":"db","port":5432},"address":"a:22","username":"root"}`, application.ProblemSpec},
		"service-pods":   {`{"service":{"name":"db","port":5432},"username":"s","pods":{"labels":{"a":"b"},"container":"c"}}`, application.ProblemSpec},
		"service-by-dns": {`{"protocol":"ssh","address":"DB.billing.svc.cluster.local:5432","username":"root"}`, application.ProblemAddressRefused},
		"two-forms":      {`{"address":"a:22","username":"s","pods":{"labels":{"a":"b"},"container":"c"}}`, application.ProblemSpec},
		"not-an-object":  {`[]`, application.ProblemSpec},
		"nothing":        {``, application.ProblemSpec},
		"protocol":       {`{"protocol":"telnet","address":"a:23","username":"root"}`, application.ProblemProtocol},
		"no-protocol":    {`{"address":"a:23","username":"root"}`, application.ProblemProtocol},
		"no-pod":         {`{"protocol":"kubernetes","address":"a:6443","username":"root"}`, application.ProblemProtocol},
		"no-port":        {`{"protocol":"ssh","address":"a","username":"root"}`, application.ProblemAddress},
		"port-0":         {`{"protocol":"ssh","address":"a:0","username":"root"}`, application.ProblemAddress},
		"a-url":          {`{"protocol":"ssh","address":"ssh://a:22","username":"root"}`, application.ProblemAddress},
		"loopback":       {`{"protocol":"ssh","address":"127.0.0.1:22","username":"root"}`, application.ProblemAddressRefused},
		"mapped":         {`{"protocol":"ssh","address":"[::ffff:127.0.0.1]:22","username":"root"}`, application.ProblemAddressRefused},
		"metadata":       {`{"protocol":"ssh","address":"169.254.169.254:80","username":"root"}`, application.ProblemAddressRefused},
		"cluster-range":  {`{"protocol":"ssh","address":"10.96.0.1:22","username":"root"}`, application.ProblemAddressRefused},
		"no-user":        {`{"protocol":"ssh","address":"a:22"}`, application.ProblemUsername},
		"long-user":      {`{"protocol":"ssh","address":"a:22","username":"` + strings.Repeat("u", 129) + `"}`, application.ProblemUsername},
		"control":        {`{"protocol":"ssh","address":"a:22","username":"root","description":"a\nb"}`, application.ProblemDescription},
		"reordered":      {`{"protocol":"ssh","address":"a:22","username":"root","description":"a\u202eb"}`, application.ProblemDescription},
		"long-text":      {`{"protocol":"ssh","address":"a:22","username":"root","description":"` + strings.Repeat("d", 257) + `"}`, application.ProblemDescription},
		"no-database":    {`{"protocol":"postgresql","address":"a:5432","username":"app"}`, application.ProblemDatabase},
		"database-ssh":   {`{"protocol":"ssh","address":"a:22","username":"app","database":"x"}`, application.ProblemDatabase},
		"no-label":       {`{"username":"s","pods":{"labels":{},"container":"c"}}`, application.ProblemPods},
		"label-in-label": {`{"username":"s","pods":{"labels":{"a=b,c":"d"},"container":"c"}}`, application.ProblemPods},
		"no-container":   {`{"username":"s","pods":{"labels":{"a":"b"}}}`, application.ProblemPods},
	} {
		t.Run(name, func(t *testing.T) {
			r.audit.events = nil
			r.report(t, "billing", map[string]string{"it": tc.spec})
			d := r.only(t)
			if d.Status() != domain.DeclarationRefused || d.Problem != tc.problem || d.Target.Address != "" || d.Target.Username != "" || d.Target.Description != "" {
				t.Fatalf("%s: %q, want %q: %+v", d.Status(), d.Problem, tc.problem, d.Target)
			}
			if err := r.AdoptDeclaration(context.Background(), adminRoles, ref(d), sshAccount("acc")); !errors.Is(err, domain.ErrDeclarationChanged) {
				t.Fatalf("adopted: %v", err)
			}
			if len(r.audit.events) > 1 || (len(r.audit.events) == 1 && !strings.HasSuffix(r.audit.events[0], "|billing/it|false")) {
				t.Fatalf("audit: %v", r.audit.events)
			}
		})
	}
	r.report(t, "billing", map[string]string{"it": `{"protocol":"postgresql","address":"10.20.0.9:5432","username":"app","database":"sales"}`})
	if d := r.only(t); d.Status() != domain.DeclarationProposed || d.Target.DatabaseName != "sales" {
		t.Fatalf("a good one after bad ones: %+v", d.TargetDeclaration)
	}
	// A service the exploitant opened, declared where it is: and by its own namespace only.
	const service = `{"protocol":"postgresql","service":{"name":"db","port":5432},"username":"app","database":"sales"}`
	r.report(t, "billing", map[string]string{"it": service})
	if d := r.only(t); d.Status() != domain.DeclarationProposed || d.Target.Address != "db.billing.svc.cluster.local:5432" {
		t.Fatalf("an opened service: %+v", d.TargetDeclaration)
	}
	r.report(t, "billing", map[string]string{})
	r.report(t, "shop", map[string]string{"it": service})
	if d := r.only(t); d.Problem != application.ProblemServiceClosed {
		t.Fatalf("the service of another namespace: %+v", d.TargetDeclaration)
	}
	r.report(t, "shop", map[string]string{})
	disc := r.disc
	disc.Cluster = nil
	r.WithTargetDiscovery(disc)
	r.report(t, "billing", map[string]string{"it": `{"username":"s","pods":{"labels":{"a":"b"},"container":"c"}}`})
	if d := r.only(t); d.Problem != application.ProblemNoCluster {
		t.Fatalf("no cluster given: %+v", d.TargetDeclaration)
	}
}

// Rule 7: all of a namespace, or nothing of it.
func TestReport_IsWholeOrChangesNothing(t *testing.T) {
	r := newDeclarationRig(t)
	ctx := context.Background()
	r.report(t, "billing", map[string]string{"web": webSpec})
	r.audit.events = nil
	unchanged := func(what, problem string) {
		t.Helper()
		found, err := r.ListDeclarations(ctx, adminRoles, nil, 1, 10)
		if err != nil || len(found.Items) != 1 || found.Items[0].Name != "web" || found.Items[0].Status() != domain.DeclarationProposed {
			t.Fatalf("%s: %+v, %v", what, found.Items, err)
		}
		if n := found.Namespaces[0]; n.Namespace != "billing" || n.Problem != problem || n.ReadAt == nil {
			t.Fatalf("%s: %+v", what, n)
		}
		r.eventsAre(t)
	}
	many := map[string]string{}
	for i := range 201 {
		many[fmt.Sprintf("t%03d", i)] = webSpec
	}
	if err := r.ReportDeclarations(ctx, "billing", declaredSpecs(many)); !errors.Is(err, application.ErrSnapshotRefused) {
		t.Fatalf("201: %v", err)
	}
	unchanged("201 declarations", kubetarget.NamespaceTooMany)
	for _, names := range [][]string{{"a", "a"}, {"A"}, {""}, {strings.Repeat("a", 64)}, {"a/b"}} {
		var specs []application.DeclaredSpec
		for _, name := range names {
			specs = append(specs, application.DeclaredSpec{Name: name, Spec: json.RawMessage(webSpec)})
		}
		if err := r.ReportDeclarations(ctx, "billing", specs); !errors.Is(err, application.ErrSnapshotRefused) {
			t.Fatalf("%q: %v", names, err)
		}
		unchanged(fmt.Sprintf("%q", names), application.NamespaceBadNames)
	}
	if err := r.ReportUnread(ctx, "billing", kubetarget.NamespaceUnreadable); err != nil {
		t.Fatal(err)
	}
	unchanged("an unreadable namespace", kubetarget.NamespaceUnreadable)
	r.report(t, "billing", map[string]string{"web": webSpec})
	unchanged("read again", "")

	for _, namespace := range []string{"kube-system", "", "billing "} {
		if err := r.ReportDeclarations(ctx, namespace, nil); !errors.Is(err, application.ErrNamespaceNotWatched) {
			t.Fatalf("%q reported: %v", namespace, err)
		}
		if err := r.ReportUnread(ctx, namespace, kubetarget.NamespaceUnreadable); !errors.Is(err, application.ErrNamespaceNotWatched) {
			t.Fatalf("%q unread: %v", namespace, err)
		}
	}
	r.report(t, "shop", nil)
	unchanged("another namespace, empty", "")

	delete(many, "t200")
	r.report(t, "billing", many)
	if items := r.list(t); len(items) != 100 {
		t.Fatalf("200 declarations: a page of %d", len(items))
	}
}

func TestDismissal_LastsUntilTheDeclarationChanges(t *testing.T) {
	r := newDeclarationRig(t)
	ctx := context.Background()
	r.report(t, "billing", map[string]string{"web": webSpec})
	r.audit.events = nil
	if err := r.DismissDeclaration(ctx, "ann", adminRoles, ref(r.only(t))); err != nil {
		t.Fatal(err)
	}
	r.eventsAre(t, "ann|vault.target_dismissed|billing/web|true")
	still := func(what string) {
		t.Helper()
		if d := r.only(t); d.Status() != domain.DeclarationDismissed {
			t.Fatalf("%s: %s", what, d.Status())
		}
	}
	r.report(t, "billing", map[string]string{"web": webSpec})
	still("reported again")
	r.eventsAre(t)
	// Withdrawn then declared again the same: no way to insist.
	r.report(t, "billing", nil)
	if items := r.list(t); len(items) != 0 {
		t.Fatalf("gone, and shown: %+v", items[0].TargetDeclaration)
	}
	r.report(t, "billing", map[string]string{"web": webSpec})
	still("declared again")
	r.report(t, "billing", map[string]string{"web": strings.Replace(webSpec, "root", "admin", 1)})
	if d := r.only(t); d.Status() != domain.DeclarationProposed {
		t.Fatalf("changed: %s", d.Status())
	}
	r.eventsAre(t, "|vault.target_withdrawn|billing/web|true", "|vault.target_proposed|billing/web|true", "|vault.target_changed|billing/web|true")
}

// Rule 14: the account does not follow.
func TestAdoptedAccount_DoesNotFollowItsDeclaration(t *testing.T) {
	r := newDeclarationRig(t)
	ctx := context.Background()
	r.report(t, "billing", map[string]string{"web": webSpec})
	if err := r.AdoptDeclaration(ctx, adminRoles, ref(r.only(t)), sshAccount("acc_web")); err != nil {
		t.Fatal(err)
	}
	state := func(want domain.DeclarationStatus) {
		t.Helper()
		a, err := r.GetAccount(ctx, "acc_web")
		if err != nil || a.TargetHost != "srv-01.example.com:22" {
			t.Fatalf("the account moved: %+v, %v", a, err)
		}
		if _, _, err := r.AuthorizeScope(ctx, "s", "acc_web", "ssh-proxy", 1e9); err != nil {
			t.Fatalf("the account stopped: %v", err)
		}
		of, err := r.DeclarationsOf(ctx, []*domain.PrivilegedAccount{a})
		if d := of["acc_web"]; err != nil || d == nil || d.Status() != want {
			t.Fatalf("%+v, want %s, %v", d, want, err)
		}
	}
	state(domain.DeclarationAdopted)
	r.report(t, "billing", map[string]string{"web": strings.Replace(webSpec, "SRV-01", "srv-02", 1)})
	state(domain.DeclarationProposed)
	r.report(t, "billing", nil)
	state(domain.DeclarationWithdrawn)
	r.report(t, "billing", map[string]string{"web": webSpec})
	state(domain.DeclarationAdopted)

	// Withdrawn by an administrator, the account leaves the declaration free to be adopted again.
	if err := r.DisableAccount(ctx, "bob", adminRoles, "acc_web"); err != nil {
		t.Fatal(err)
	}
	d := r.only(t)
	if d.Status() != domain.DeclarationProposed || d.AccountID != "" {
		t.Fatalf("%s %q", d.Status(), d.AccountID)
	}
	in := sshAccount("acc_web2")
	in.Name = "acc_web"
	if err := r.AdoptDeclaration(ctx, adminRoles, ref(d), in); !errors.Is(err, domain.ErrAlreadyExists) {
		t.Fatalf("two accounts of one name on one target: %v", err)
	}
	if d := r.only(t); d.Status() != domain.DeclarationProposed {
		t.Fatalf("an adoption that failed was kept: %s", d.Status())
	}
	in.Name = "another"
	if err := r.AdoptDeclaration(ctx, adminRoles, ref(d), in); err != nil {
		t.Fatal(err)
	}
}

// Rule 15: without the audit, nothing changes, whichever event it does not take.
func TestWithoutTheAudit_NothingChanges(t *testing.T) {
	ctx := context.Background()
	setup := func(t *testing.T) *declarationRig {
		r := newDeclarationRig(t)
		r.report(t, "billing", map[string]string{"web": webSpec})
		if err := onboardTest(r.VaultService, ctx, adminRoles, "acc_old", "old", "root", "old:22", "ssh", domain.RotationManual, []byte("pw")); err != nil {
			t.Fatal(err)
		}
		return r
	}
	for action, do := range map[string]func(*declarationRig) error{
		"vault.target_proposed": func(r *declarationRig) error {
			return r.ReportDeclarations(ctx, "billing", declaredSpecs(map[string]string{"web": webSpec, "new": webSpec}))
		},
		"vault.target_changed": func(r *declarationRig) error {
			return r.ReportDeclarations(ctx, "billing", declaredSpecs(map[string]string{"web": strings.Replace(webSpec, "root", "admin", 1)}))
		},
		"vault.target_withdrawn": func(r *declarationRig) error { return r.ReportDeclarations(ctx, "billing", nil) },
		"vault.target_dismissed": func(r *declarationRig) error {
			return r.DismissDeclaration(ctx, "ann", adminRoles, ref(r.list(t)[0]))
		},
		"vault.target_adopted": func(r *declarationRig) error {
			return r.AdoptDeclaration(ctx, adminRoles, ref(r.list(t)[0]), sshAccount("acc_web"))
		},
		"vault.account_created": func(r *declarationRig) error {
			return r.AdoptDeclaration(ctx, adminRoles, ref(r.list(t)[0]), sshAccount("acc_web"))
		},
		"vault.account_created by hand": func(r *declarationRig) error {
			return onboardTest(r.VaultService, ctx, adminRoles, "acc_web", "w", "root", "w:22", "ssh", domain.RotationManual, []byte("pw"))
		},
		"vault.account_withdrawn": func(r *declarationRig) error { return r.DisableAccount(ctx, "ann", adminRoles, "acc_old") },
	} {
		t.Run(action, func(t *testing.T) {
			r := setup(t)
			before := r.only(t)
			r.audit.refuses = strings.TrimSuffix(action, " by hand")
			if err := do(r); !errors.Is(err, application.ErrAuditUnavailable) {
				t.Fatalf("%v", err)
			}
			if after := r.only(t); after.Digest != before.Digest || after.Status() != domain.DeclarationProposed {
				t.Fatalf("the declaration changed: %+v", after.TargetDeclaration)
			}
			if _, err := r.GetAccount(ctx, "acc_web"); !errors.Is(err, domain.ErrNotFound) {
				t.Fatalf("an account was created: %v", err)
			}
			if _, err := r.GetAccount(ctx, "acc_old"); err != nil {
				t.Fatalf("an account was withdrawn: %v", err)
			}
			// The audit is back: the same request passes.
			r.audit.refuses = ""
			if err := do(r); err != nil {
				t.Fatalf("with the audit: %v", err)
			}
		})
	}
}

func TestAccountCreationAndWithdrawal_AreInTheAudit_UnderWhoAsked(t *testing.T) {
	r := newDeclarationRig(t)
	ctx := context.Background()
	in := sshAccount("acc")
	in.Username, in.TargetHost, in.Protocol = "root", "web:22", "ssh"
	if err := r.OnboardPinned(ctx, adminRoles, in); err != nil {
		t.Fatal(err)
	}
	if err := r.OnboardPinned(ctx, adminRoles, in); !errors.Is(err, domain.ErrAlreadyExists) {
		t.Fatalf("the same id: %v", err)
	}
	// The name is taken on that target: only the write finds out, and the audit is told.
	same := in
	same.ID = "acc_2"
	if err := r.OnboardPinned(ctx, adminRoles, same); !errors.Is(err, domain.ErrAlreadyExists) {
		t.Fatalf("the same name on the target: %v", err)
	}
	for _, bad := range []string{"", "a\nb", strings.Repeat("a", 257)} {
		same.ID = bad
		if err := r.OnboardPinned(ctx, adminRoles, same); !errors.Is(err, application.ErrBadAccountID) {
			t.Fatalf("%q: %v", bad, err)
		}
	}
	if err := r.DisableAccount(ctx, "bob", adminRoles, "acc"); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(r.audit.accounts, "\n"); got != "ann|vault.account_created|acc|true\nann|vault.account_created|acc_2|true\nann|vault.account_created|acc_2|false\nbob|vault.account_withdrawn|acc|true" {
		t.Fatalf("audit:\n%s", got)
	}
}

func TestDeclarations_AreForWhoCreatesAccounts(t *testing.T) {
	r := newDeclarationRig(t)
	ctx := context.Background()
	r.report(t, "billing", map[string]string{"web": webSpec})
	d := r.only(t)
	r.authz.allowed = false
	if _, err := r.ListDeclarations(ctx, adminRoles, nil, 1, 10); !errors.Is(err, application.ErrAccessDenied) {
		t.Fatalf("listed: %v", err)
	}
	if err := r.AdoptDeclaration(ctx, adminRoles, ref(d), sshAccount("acc")); !errors.Is(err, application.ErrAccessDenied) {
		t.Fatalf("adopted: %v", err)
	}
	if err := r.DismissDeclaration(ctx, "ann", adminRoles, ref(d)); !errors.Is(err, application.ErrAccessDenied) {
		t.Fatalf("set aside: %v", err)
	}
	// Whether it exists is not said to who has no right.
	if err := r.AdoptDeclaration(ctx, adminRoles, application.DeclarationRef{Namespace: "billing", Name: "nothing"}, sshAccount("acc")); !errors.Is(err, application.ErrAccessDenied) {
		t.Fatalf("probed: %v", err)
	}
	r.authz.allowed = true
	if _, err := r.ListDeclarations(ctx, adminRoles, []domain.DeclarationStatus{""}, 1, 10); !errors.Is(err, application.ErrBadStatusFilter) {
		t.Fatalf("a state that is shown to nobody: %v", err)
	}
	if items := r.list(t, domain.DeclarationAdopted, domain.DeclarationDismissed); len(items) != 0 {
		t.Fatalf("filtered: %+v", items)
	}
	if items := r.list(t, domain.DeclarationProposed); len(items) != 1 {
		t.Fatalf("filtered: %+v", items)
	}
}

// Off by default: nothing is watched, nothing is shown, nothing is taken.
func TestDeclarations_AreOffByDefault(t *testing.T) {
	r := newDeclarationRig(t)
	r.WithTargetDiscovery(application.TargetDiscovery{})
	ctx := context.Background()
	if err := r.ReportDeclarations(ctx, "billing", nil); !errors.Is(err, application.ErrNamespaceNotWatched) {
		t.Fatalf("%v", err)
	}
	if found, err := r.ListDeclarations(ctx, adminRoles, nil, 1, 10); err != nil || len(found.Namespaces) != 0 || len(found.Items) != 0 {
		t.Fatalf("%+v, %v", found, err)
	}
	if err := r.AdoptDeclaration(ctx, adminRoles, application.DeclarationRef{}, sshAccount("a")); !errors.Is(err, domain.ErrDeclarationNotFound) {
		t.Fatalf("%v", err)
	}
}
