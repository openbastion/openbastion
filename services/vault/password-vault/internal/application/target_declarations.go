package application

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"net"
	"net/netip"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/openbastion/openbastion/pkg/kubetarget"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/domain"
)

// Targets declared in Kubernetes (ADR-0242). target-discovery reports what each watched namespace
// says; the Vault keeps it as proposals, which open nothing, and an administrator adopts one or not.

const (
	maxDeclaredUsername    = 128
	maxDeclaredDescription = 256
)

// NamespaceBadNames is why a namespace shows an old state, beside the two that target-discovery says too.
const NamespaceBadNames = "bad_names"

// Why one declaration cannot be adopted.
const (
	ProblemSpec           = "spec"
	ProblemProtocol       = "protocol"
	ProblemAddress        = "address"
	ProblemAddressRefused = "address_refused"
	ProblemUsername       = "username"
	ProblemDatabase       = "database"
	ProblemPods           = "pods"
	ProblemNoCluster      = "no_cluster"
	ProblemDescription    = "description"
	// ProblemService: not the name and port of a service. ProblemServiceClosed: the exploitant did not open it.
	ProblemService       = "service"
	ProblemServiceClosed = "service_closed"
)

var (
	// ErrNamespaceNotWatched: the exploitant did not list it, or nothing is watched.
	ErrNamespaceNotWatched = errors.New("this namespace is not one whose declarations are read")
	// ErrSnapshotRefused: the state of a namespace was refused whole, and what was known of it is kept.
	ErrSnapshotRefused = errors.New("the state of the namespace was refused, and what was known of it is kept")
	// ErrBadStatusFilter: a state no declaration has.
	ErrBadStatusFilter = errors.New("status is one or more of proposed, refused, dismissed, adopted, withdrawn")
)

// DeclaredCluster is the cluster of the declared pods, as the exploitant gives it.
type DeclaredCluster struct {
	Address, Authority, ServerName string
}

// NormalizeDeclaredCluster checks it as the target of a Kubernetes account is.
func NormalizeDeclaredCluster(c DeclaredCluster) (*DeclaredCluster, error) {
	if err := checkClusterAddress(c.Address); err != nil {
		return nil, err
	}
	t, err := kubetarget.Target{Authority: c.Authority, ServerName: c.ServerName, Namespace: "n", Pod: "p", Container: "c"}.Normalized()
	if err != nil {
		return nil, err
	}
	return &DeclaredCluster{Address: c.Address, Authority: t.Authority, ServerName: t.ServerName}, nil
}

// TargetDiscovery is what the exploitant permits.
type TargetDiscovery struct {
	Declarations domain.TargetDeclarationRepository
	Namespaces   []string
	// Refused is the guard of the targets' addresses (ADR-0222). It judges an address; a name is
	// judged where it is resolved, at each connection.
	Refused func(netip.Addr) error
	// Service is the address of a service of the cluster the exploitant opened, and OpensHost whether a name
	// is one of theirs.
	Service   func(namespace, name string, port int) (hostPort string, opened bool)
	OpensHost func(host string) bool
	// Cluster is nil when no pod can be declared.
	Cluster *DeclaredCluster
}

// WithTargetDiscovery lets the listed namespaces declare targets.
func (s *VaultService) WithTargetDiscovery(d TargetDiscovery) *VaultService {
	s.discovery = d
	return s
}

func (s *VaultService) watches(namespace string) bool {
	return slices.Contains(s.discovery.Namespaces, namespace)
}

// DeclaredSpec is one declaration as it was read: Spec is not trusted.
type DeclaredSpec struct {
	Name string
	Spec json.RawMessage
}

// ReportUnread writes that a namespace could not be read whole; nothing of it changes.
func (s *VaultService) ReportUnread(ctx context.Context, namespace, problem string) error {
	if !s.watches(namespace) {
		return ErrNamespaceNotWatched
	}
	if problem != kubetarget.NamespaceUnreadable && problem != kubetarget.NamespaceTooMany {
		return fmt.Errorf("%w: unknown problem", ErrSnapshotRefused)
	}
	return s.discovery.Declarations.ReportNamespace(ctx, namespace, problem)
}

// ReportDeclarations takes the whole state of one namespace. Each difference is in the audit before it
// is kept; what did not change writes nothing.
func (s *VaultService) ReportDeclarations(ctx context.Context, namespace string, declared []DeclaredSpec) error {
	if !s.watches(namespace) {
		return ErrNamespaceNotWatched
	}
	refuse := func(problem string) error {
		if err := s.discovery.Declarations.ReportNamespace(ctx, namespace, problem); err != nil {
			return err
		}
		return fmt.Errorf("%w: %s", ErrSnapshotRefused, problem)
	}
	// A list cut short would pass for targets that disappeared: it is all, or nothing.
	if len(declared) > kubetarget.MaxDeclarations {
		return refuse(kubetarget.NamespaceTooMany)
	}
	now := make(map[string]*domain.TargetDeclaration, len(declared))
	for _, d := range declared {
		if now[d.Name] != nil || !kubetarget.IsNamespace(d.Name) {
			return refuse(NamespaceBadNames)
		}
		now[d.Name] = s.readDeclaration(namespace, d)
	}
	if s.audit == nil {
		return ErrAuditUnavailable
	}
	known, err := s.discovery.Declarations.NamespaceDeclarations(ctx, namespace)
	if err != nil {
		return err
	}
	before := make(map[string]*domain.TargetDeclaration, len(known))
	for _, d := range known {
		before[d.Name] = d
	}
	for _, name := range slices.Sorted(maps.Keys(now)) {
		d, was := now[name], before[name]
		action := "vault.target_proposed"
		if was != nil && !was.Gone {
			if was.Digest == d.Digest {
				continue
			}
			action = "vault.target_changed"
		}
		if err := s.auditDeclaration(ctx, "", action, d, d.Problem == ""); err != nil {
			return err
		}
		if err := s.discovery.Declarations.PutDeclaration(ctx, d); err != nil {
			return err
		}
	}
	for _, name := range slices.Sorted(maps.Keys(before)) {
		if was := before[name]; now[name] == nil && !was.Gone {
			if err := s.auditDeclaration(ctx, "", "vault.target_withdrawn", was, true); err != nil {
				return err
			}
			if err := s.discovery.Declarations.RemoveDeclaration(ctx, namespace, name); err != nil {
				return err
			}
		}
	}
	return s.discovery.Declarations.ReportNamespace(ctx, namespace, "")
}

func (s *VaultService) auditDeclaration(ctx context.Context, actorID, action string, d *domain.TargetDeclaration, success bool) error {
	details := map[string]string{"declaration_sha256": d.Digest}
	if d.Problem != "" {
		details["problem"] = d.Problem
	} else {
		details["protocol"], details["address"], details["username"] = d.Target.Protocol, d.Target.Address, d.Target.Username
	}
	if err := s.audit.EmitEventWithDetails(ctx, actorID, action, "target_declaration", d.Namespace+"/"+d.Name, details, success); err != nil {
		return fmt.Errorf("%w (%s of %s/%s): %w", ErrAuditUnavailable, action, d.Namespace, d.Name, err)
	}
	return nil
}

// readDeclaration reads what a namespace says as an administrator's input would be, and keeps nothing
// of one that is refused but why.
func (s *VaultService) readDeclaration(namespace string, raw DeclaredSpec) *domain.TargetDeclaration {
	d := &domain.TargetDeclaration{Namespace: namespace, Name: raw.Name}
	if d.Target, d.Problem = s.readSpec(namespace, raw.Spec); d.Problem != "" {
		d.Target = domain.DeclaredTarget{}
	}
	d.Digest = s.declarationDigest(d)
	return d
}

// declarationDigest covers all an administrator reads before adopting, the cluster of a pod included.
func (s *VaultService) declarationDigest(d *domain.TargetDeclaration) string {
	said := struct {
		Namespace, Name, Problem, Authority, ServerName string
		Target                                          domain.DeclaredTarget
	}{Namespace: d.Namespace, Name: d.Name, Problem: d.Problem, Target: d.Target}
	if d.Target.Protocol == domain.ProtocolKubernetes && s.discovery.Cluster != nil {
		said.Authority, said.ServerName = s.discovery.Cluster.Authority, s.discovery.Cluster.ServerName
	}
	raw, _ := json.Marshal(said) // strings alone: it cannot fail
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func (s *VaultService) readSpec(namespace string, raw json.RawMessage) (t domain.DeclaredTarget, problem string) {
	var spec struct {
		Protocol    string `json:"protocol"`
		Address     string `json:"address"`
		Username    string `json:"username"`
		Database    string `json:"database"`
		Description string `json:"description"`
		Service     *struct {
			Name string `json:"name"`
			Port int    `json:"port"`
		} `json:"service"`
		Pods *struct {
			Labels    map[string]string `json:"labels"`
			Container string            `json:"container"`
			Command   []string          `json:"command"`
		} `json:"pods"`
	}
	// A field that is not one of these is refused, and first of all a secret, a host key or a
	// certificate: whoever declares a target does not choose who receives its secret.
	in := json.NewDecoder(bytes.NewReader(raw))
	in.DisallowUnknownFields()
	if in.Decode(&spec) != nil {
		return t, ProblemSpec
	}
	if !domain.IsLine(spec.Username, maxDeclaredUsername) || spec.Username == "" {
		return t, ProblemUsername
	}
	if !domain.IsLine(spec.Description, maxDeclaredDescription) {
		return t, ProblemDescription
	}
	t = domain.DeclaredTarget{Protocol: spec.Protocol, Username: spec.Username, DatabaseName: spec.Database, Description: spec.Description}
	if spec.Service != nil && (spec.Address != "" || spec.Pods != nil) {
		return t, ProblemSpec
	}
	if spec.Pods != nil {
		if spec.Address != "" || spec.Database != "" || (spec.Protocol != "" && spec.Protocol != domain.ProtocolKubernetes) {
			return t, ProblemSpec
		}
		if s.discovery.Cluster == nil {
			return t, ProblemNoCluster
		}
		var selector []string
		for _, key := range slices.Sorted(maps.Keys(spec.Pods.Labels)) {
			if strings.ContainsAny(key+spec.Pods.Labels[key], ",=") {
				return t, ProblemPods
			}
			selector = append(selector, key+"="+spec.Pods.Labels[key])
		}
		t.Protocol, t.Address, t.PodSelector = domain.ProtocolKubernetes, s.discovery.Cluster.Address, strings.Join(selector, ",")
		t.Container, t.Command = spec.Pods.Container, spec.Pods.Command
		pods, err := s.podsOf(namespace, t).Normalized()
		if err != nil {
			return t, ProblemPods
		}
		t.PodSelector, t.Command = pods.PodSelector, pods.Command
		return t, ""
	}
	switch {
	case domain.IsDatabase(t.Protocol):
		if domain.CheckDatabaseName(t.Protocol, t.DatabaseName) != nil {
			return t, ProblemDatabase
		}
	case t.Protocol != "ssh" && t.Protocol != "vnc" && t.Protocol != "rdp":
		return t, ProblemProtocol
	case t.DatabaseName != "":
		return t, ProblemDatabase
	}
	if spec.Service != nil {
		t.Address, problem = s.readService(namespace, spec.Service.Name, spec.Service.Port)
	} else {
		t.Address, problem = s.readAddress(spec.Address)
	}
	return t, problem
}

func (s *VaultService) readAddress(address string) (canonical, problem string) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return "", ProblemAddress
	}
	if host, err = NormalizeTargetDomain(host); err != nil {
		return "", ProblemAddress
	}
	n, err := strconv.Atoi(port)
	if err != nil || n < 1 || n > 65535 {
		return "", ProblemAddress
	}
	if ip, err := netip.ParseAddr(host); err == nil && s.discovery.Refused(ip) != nil {
		return "", ProblemAddressRefused
	}
	// Another namespace could name it so: a service is declared as one, in its own.
	if s.discovery.OpensHost(host) {
		return "", ProblemAddressRefused
	}
	return net.JoinHostPort(host, strconv.Itoa(n)), ""
}

// readService is a service of the namespace that declares it, and of no other, that the exploitant opened.
func (s *VaultService) readService(namespace, name string, port int) (address, problem string) {
	if !kubetarget.IsNamespace(name) || port < 1 || port > 65535 {
		return "", ProblemService
	}
	address, opened := s.discovery.Service(namespace, name, port)
	if !opened {
		return "", ProblemServiceClosed
	}
	return address, ""
}

// podsOf is the target of a declared pod: its namespace is where it was declared, and nowhere else.
func (s *VaultService) podsOf(namespace string, t domain.DeclaredTarget) *kubetarget.Target {
	return &kubetarget.Target{Authority: s.discovery.Cluster.Authority, ServerName: s.discovery.Cluster.ServerName,
		Namespace: namespace, PodSelector: t.PodSelector, Container: t.Container, Command: t.Command}
}

// DeclarationView is a declaration as an administrator reads it.
type DeclarationView struct {
	*domain.TargetDeclaration
	Pods *kubetarget.Target
}

// Declarations is a page of what is declared, and of each watched namespace when it was last read.
type Declarations struct {
	Namespaces []domain.TargetNamespace
	Items      []DeclarationView
	TotalItems int
}

var shownStatuses = []domain.DeclarationStatus{domain.DeclarationProposed, domain.DeclarationRefused, domain.DeclarationDismissed, domain.DeclarationAdopted, domain.DeclarationWithdrawn}

// ListDeclarations is for who may list the accounts. No status: every one.
func (s *VaultService) ListDeclarations(ctx context.Context, actorRoles []string, statuses []domain.DeclarationStatus, page, pageSize int) (Declarations, error) {
	out := Declarations{Namespaces: []domain.TargetNamespace{}, Items: []DeclarationView{}}
	if err := s.requireAdminAccess(ctx, actorRoles, "*", "vault:account:list"); err != nil {
		return out, err
	}
	for _, status := range statuses {
		if !slices.Contains(shownStatuses, status) {
			return out, ErrBadStatusFilter
		}
	}
	if len(statuses) == 0 {
		statuses = shownStatuses
	}
	if len(s.discovery.Namespaces) == 0 {
		return out, nil
	}
	read, err := s.discovery.Declarations.TargetNamespaces(ctx)
	if err != nil {
		return out, err
	}
	for _, name := range s.discovery.Namespaces {
		n := domain.TargetNamespace{Namespace: name}
		if i := slices.IndexFunc(read, func(r domain.TargetNamespace) bool { return r.Namespace == name }); i >= 0 {
			n = read[i]
		}
		out.Namespaces = append(out.Namespaces, n)
	}
	page, pageSize = ClampPage(page, pageSize)
	items, total, err := s.discovery.Declarations.ListDeclarations(ctx, s.discovery.Namespaces, statuses, page, pageSize)
	if err != nil {
		return out, err
	}
	out.TotalItems = total
	for _, d := range items {
		view := DeclarationView{TargetDeclaration: d}
		if d.Target.Protocol == domain.ProtocolKubernetes && s.discovery.Cluster != nil {
			view.Pods = s.podsOf(d.Namespace, d.Target)
		}
		out.Items = append(out.Items, view)
	}
	return out, nil
}

// DeclarationsOf is the declaration each of these accounts was adopted from, by account. An account of
// a namespace that is no longer watched has none: nothing is known of it any more.
func (s *VaultService) DeclarationsOf(ctx context.Context, accounts []*domain.PrivilegedAccount) (map[string]*domain.TargetDeclaration, error) {
	if len(s.discovery.Namespaces) == 0 || len(accounts) == 0 {
		return nil, nil
	}
	ids := make([]string, len(accounts))
	for i, a := range accounts {
		ids[i] = a.ID
	}
	found, err := s.discovery.Declarations.AccountDeclarations(ctx, ids)
	maps.DeleteFunc(found, func(_ string, d *domain.TargetDeclaration) bool { return !s.watches(d.Namespace) })
	return found, err
}

// DeclarationRef names a declaration, as the administrator read it.
type DeclarationRef struct {
	Namespace, Name, Digest string
}

// readAgain returns the declaration ref names, if it still says what the administrator read.
func (s *VaultService) readAgain(ctx context.Context, ref DeclarationRef) (*domain.TargetDeclaration, error) {
	if !s.watches(ref.Namespace) {
		return nil, domain.ErrDeclarationNotFound
	}
	d, err := s.discovery.Declarations.GetDeclaration(ctx, ref.Namespace, ref.Name)
	if err != nil {
		return nil, err
	}
	// Computed again: the cluster may have changed in the configuration since the namespace was read.
	if d.Problem != "" || s.declarationDigest(d) != ref.Digest {
		return nil, domain.ErrDeclarationChanged
	}
	return d, nil
}

// AdoptDeclaration creates the account in describes from a declaration, under the right that creates any
// account. Where it leads, by which protocol and as whom come from the declaration; the rest from in.
func (s *VaultService) AdoptDeclaration(ctx context.Context, actorRoles []string, ref DeclarationRef, in OnboardInput) error {
	if err := s.requireAdminAccess(ctx, actorRoles, in.ID, "vault:account:onboard"); err != nil {
		return err
	}
	d, err := s.readAgain(ctx, ref)
	if err != nil {
		return err
	}
	if d.Status() == domain.DeclarationAdopted {
		return domain.ErrDeclarationChanged
	}
	in.Protocol, in.TargetHost, in.Username, in.DatabaseName, in.Kubernetes = d.Target.Protocol, d.Target.Address, d.Target.Username, d.Target.DatabaseName, nil
	if in.Protocol == domain.ProtocolKubernetes {
		in.Kubernetes = s.podsOf(d.Namespace, d.Target)
	}
	account, err := s.accountToOnboard(ctx, in)
	if err != nil {
		return err
	}
	if err := s.createAccount(ctx, in.ActorID, account, in.InitialSecret, d); err != nil {
		return err
	}
	log.Printf("password-vault: declaration %s/%s adopted as account %s by %s", d.Namespace, d.Name, in.ID, in.ActorID)
	return nil
}

// DismissDeclaration sets a declaration aside: it comes back if what it says changes, and only then.
func (s *VaultService) DismissDeclaration(ctx context.Context, actorID string, actorRoles []string, ref DeclarationRef) error {
	if err := s.requireAdminAccess(ctx, actorRoles, "*", "vault:account:onboard"); err != nil {
		return err
	}
	d, err := s.readAgain(ctx, ref)
	if err != nil {
		return err
	}
	if s.audit == nil {
		return ErrAuditUnavailable
	}
	if err := s.auditDeclaration(ctx, actorID, "vault.target_dismissed", d, true); err != nil {
		return err
	}
	return s.discovery.Declarations.DismissDeclaration(ctx, ref.Namespace, ref.Name, ref.Digest)
}

// createAccount writes the account — every field of it in one write — then its first secret. The audit
// has it first; if it then cannot be written, the audit is told so. from is nil but for an adoption.
func (s *VaultService) createAccount(ctx context.Context, actorID string, account *domain.PrivilegedAccount, initialSecret []byte, from *domain.TargetDeclaration) error {
	if err := checkAccountID(account.ID); err != nil {
		return err
	}
	if _, err := s.accounts.Get(ctx, account.ID); err == nil {
		return domain.ErrAlreadyExists
	} else if !errors.Is(err, domain.ErrNotFound) {
		return err
	}
	if s.audit == nil {
		return ErrAuditUnavailable
	}
	const action = "vault.account_created"
	details := map[string]string{"protocol": account.Protocol}
	if account.Site != "" {
		details["site"] = account.Site
	}
	if from != nil {
		if err := s.auditDeclaration(ctx, actorID, "vault.target_adopted", from, true); err != nil {
			return err
		}
		details["declaration"], details["declaration_sha256"] = from.Namespace+"/"+from.Name, from.Digest
	}
	if err := s.audit.EmitEventWithDetails(ctx, actorID, action, "account", account.ID, details, true); err != nil {
		return fmt.Errorf("%w (the account was not created): %w", ErrAuditUnavailable, err)
	}
	err := s.writeAccount(ctx, account, initialSecret, from)
	if err != nil {
		after, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer cancel()
		if auditErr := s.audit.EmitEventWithDetails(after, actorID, action, "account", account.ID, details, false); auditErr != nil {
			log.Printf("password-vault: ALERT the audit says account %s was created, and could not be told that it failed: %v", account.ID, auditErr)
		}
	}
	return err
}

func (s *VaultService) writeAccount(ctx context.Context, account *domain.PrivilegedAccount, initialSecret []byte, from *domain.TargetDeclaration) error {
	var err error
	if from != nil {
		err = s.discovery.Declarations.CreateFromDeclaration(ctx, account, from.Namespace, from.Name, from.Digest)
	} else {
		err = s.accounts.Create(ctx, account)
	}
	if err != nil || account.SSHAuthentication == domain.SSHCertificate { // no secret to store (ADR-0226)
		return err
	}
	return s.storeVersion(ctx, account.ID, initialSecret, 1)
}
