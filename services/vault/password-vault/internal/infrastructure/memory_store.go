package infrastructure

import (
	"context"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/openbastion/openbastion/pkg/cmdpolicy"
	"github.com/openbastion/openbastion/pkg/kubetarget"
	"github.com/openbastion/openbastion/pkg/sshtunnel"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/domain"
)

// InMemoryStore backs all three repository ports for local development and
// tests. A PostgreSQL-backed implementation following the same interfaces
// and the DDL in docs/architecture/data-architecture.md §3 is the natural next
// increment (github.com/lib/pq is reachable from this build environment) —
// nothing in internal/application depends on this file directly.
type InMemoryStore struct {
	mu       sync.Mutex
	accounts map[string]*domain.PrivilegedAccount
	secrets  map[string][]*domain.SecretVersion // accountID -> versions, append-only order
	scopes   map[string]*domain.ScopeGrant
	made     map[string]*sessionAccount // by role

	declared   map[declarationKey]*domain.TargetDeclaration
	namespaces map[string]domain.TargetNamespace
}

func NewInMemoryStore() *InMemoryStore {
	return &InMemoryStore{
		accounts: map[string]*domain.PrivilegedAccount{},
		secrets:  map[string][]*domain.SecretVersion{},
		scopes:   map[string]*domain.ScopeGrant{},
		made:     map[string]*sessionAccount{},

		declared:   map[declarationKey]*domain.TargetDeclaration{},
		namespaces: map[string]domain.TargetNamespace{},
	}
}

func (s *InMemoryStore) Get(ctx context.Context, id string) (*domain.PrivilegedAccount, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.accounts[id]
	if !ok {
		return nil, domain.ErrNotFound
	}
	return s.read(a), nil
}

// read is copyAccount, with what the versions of the secret say of the last rotation. The caller holds
// the lock.
func (s *InMemoryStore) read(a *domain.PrivilegedAccount) *domain.PrivilegedAccount {
	cp := copyAccount(a)
	cp.RotationUnconfirmedSince = s.unconfirmedSince(a.ID)
	return cp
}

// copyAccount is what a caller gets: its own copy, as from a database, never the store's
// record — which another goroutine (the rotation sweep, ADR-0040) may change meanwhile.
func copyAccount(a *domain.PrivilegedAccount) *domain.PrivilegedAccount {
	cp := *a
	if a.SSHTunnelPolicy.Destinations == nil {
		cp.SSHTunnelPolicy.Destinations = []sshtunnel.Destination{}
	} else {
		cp.SSHTunnelPolicy.Destinations = append([]sshtunnel.Destination{}, a.SSHTunnelPolicy.Destinations...)
	}
	cp.CommandPolicy = a.CommandPolicy.Clone()
	if cp.CommandPolicy.Otherwise == "" {
		cp.CommandPolicy.Otherwise = cmdpolicy.Allow // the default of the column
	}
	if cp.DatabaseMode == "" {
		cp.DatabaseMode = domain.DatabaseReadOnly // the default of the column
	}
	if cp.DatabaseIdentity == "" {
		cp.DatabaseIdentity = domain.DatabaseShared
	}
	cp.Kubernetes = a.Kubernetes.Clone()
	return &cp
}

func (s *InMemoryStore) Create(ctx context.Context, a *domain.PrivilegedAccount) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.create(a)
}

// create is Create for a caller that holds the lock.
func (s *InMemoryStore) create(a *domain.PrivilegedAccount) error {
	// The same uniqueness as the database (ADR-0043): this store used to overwrite.
	for _, other := range s.accounts {
		if other.ID == a.ID || (other.Site == a.Site && other.TargetHost == a.TargetHost && other.Name == a.Name) {
			return domain.ErrAlreadyExists
		}
	}
	a.CreatedAt = time.Now().UTC()
	if a.ShadowPolicy.DefaultDurationMinutes == 0 {
		a.ShadowPolicy = domain.DefaultShadowPolicy()
	}
	s.accounts[a.ID] = copyAccount(a)
	return nil
}

// List, like PostgresStore.List, orders by id — the only order a map can
// offer deterministically without an extra field, and good enough for
// the MVP scope this mirrors (docs/api/rest/openapi.yaml names no sort order).
func (s *InMemoryStore) List(ctx context.Context, page, pageSize int) ([]*domain.PrivilegedAccount, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	active := make([]*domain.PrivilegedAccount, 0, len(s.accounts))
	for _, a := range s.accounts {
		if a.DisabledAt == nil {
			active = append(active, s.read(a))
		}
	}
	sort.Slice(active, func(i, j int) bool { return active[i].ID < active[j].ID })

	totalItems := len(active)
	start := (page - 1) * pageSize
	if start >= totalItems || start < 0 {
		return []*domain.PrivilegedAccount{}, totalItems, nil
	}
	end := start + pageSize
	if end > totalItems {
		end = totalItems
	}
	return active[start:end], totalItems, nil
}

func (s *InMemoryStore) ActiveSummaries(ctx context.Context, limit int) ([]domain.AccountSummary, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []domain.AccountSummary{}
	for _, a := range s.accounts {
		if a.DisabledAt == nil {
			out = append(out, domain.AccountSummary{ID: a.ID, Name: a.Name, Protocol: string(a.Protocol), ApprovalRequired: a.ApprovalRequired})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

func (s *InMemoryStore) Disable(ctx context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.accounts[id]
	if !ok {
		return domain.ErrNotFound
	}
	now := time.Now().UTC()
	a.DisabledAt = &now
	return nil
}

// SetApprovalRequired is domain.AccountRepository.SetApprovalRequired.
func (s *InMemoryStore) SetApprovalRequired(ctx context.Context, id string, required bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.accounts[id]
	if !ok {
		return domain.ErrNotFound
	}
	a.ApprovalRequired = required
	return nil
}

// SetScreenProfile is domain.AccountRepository.SetScreenProfile.
func (s *InMemoryStore) SetScreenProfile(ctx context.Context, id string, profile *domain.ScreenProfile) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.accounts[id]
	if !ok {
		return domain.ErrNotFound
	}
	if profile == nil {
		a.ScreenProfile = nil
		return nil
	}
	copied := *profile
	copied.Channels = append([]string(nil), profile.Channels...)
	copied.ColorDepths = append([]int(nil), profile.ColorDepths...)
	a.ScreenProfile = &copied
	return nil
}

// SetBrowserSFTPPolicy is domain.AccountRepository.SetBrowserSFTPPolicy.
func (s *InMemoryStore) SetBrowserSFTPPolicy(ctx context.Context, id string, policy domain.BrowserSFTPPolicy) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.accounts[id]
	if !ok {
		return domain.ErrNotFound
	}
	a.BrowserSFTPPolicy = policy
	return nil
}

// SetSSHTunnelPolicy is domain.AccountRepository.SetSSHTunnelPolicy.
func (s *InMemoryStore) SetSSHTunnelPolicy(ctx context.Context, id string, policy sshtunnel.Policy) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.accounts[id]
	if !ok {
		return domain.ErrNotFound
	}
	a.SSHTunnelPolicy = sshtunnel.Policy{Destinations: append([]sshtunnel.Destination(nil), policy.Destinations...)}
	return nil
}

// SetCommandPolicy is domain.AccountRepository.SetCommandPolicy.
func (s *InMemoryStore) SetCommandPolicy(ctx context.Context, id string, policy cmdpolicy.Policy) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.accounts[id]
	if !ok {
		return domain.ErrNotFound
	}
	a.CommandPolicy = policy.Clone()
	return nil
}

// SetDatabaseMode is domain.AccountRepository.SetDatabaseMode.
func (s *InMemoryStore) SetDatabaseMode(ctx context.Context, id, mode string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.accounts[id]
	if !ok {
		return domain.ErrNotFound
	}
	a.DatabaseMode = mode
	return nil
}

// SetDatabasePerSession is domain.AccountRepository.SetDatabasePerSession.
func (s *InMemoryStore) SetDatabasePerSession(ctx context.Context, id, profile string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.accounts[id]
	if !ok || a.DisabledAt != nil || a.Protocol != domain.ProtocolPostgreSQL {
		return domain.ErrNotFound
	}
	a.DatabaseIdentity, a.DatabaseProfile = domain.DatabasePerSession, profile
	return nil
}

// IsDatabaseCreator is domain.AccountRepository.IsDatabaseCreator.
func (s *InMemoryStore) IsDatabaseCreator(ctx context.Context, a *domain.PrivilegedAccount) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, other := range s.accounts {
		if other.DatabaseIdentity == domain.DatabasePerSession && other.Username == a.Username &&
			((other.Site == a.Site && strings.EqualFold(other.TargetHost, a.TargetHost)) || (a.TLSCertificateSHA256 != "" && other.TLSCertificateSHA256 == a.TLSCertificateSHA256)) {
			return true, nil
		}
	}
	return false, nil
}

// SetKubernetesAuthority is domain.AccountRepository.SetKubernetesAuthority.
func (s *InMemoryStore) SetKubernetesAuthority(ctx context.Context, id, authority, serverName string) error {
	return s.changeKubernetes(id, func(t *kubetarget.Target) { t.Authority, t.ServerName = authority, serverName })
}

// SetKubernetesNodeAccess is domain.AccountRepository.SetKubernetesNodeAccess.
func (s *InMemoryStore) SetKubernetesNodeAccess(ctx context.Context, id string, allowed bool) error {
	return s.changeKubernetes(id, func(t *kubetarget.Target) { t.NodeAccess = allowed })
}

func (s *InMemoryStore) changeKubernetes(id string, change func(*kubetarget.Target)) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.accounts[id]
	if !ok || a.Kubernetes == nil {
		return domain.ErrNotFound
	}
	change(a.Kubernetes)
	return nil
}

// GetShadowPolicy is the runtime-only policy read used by Session Broker (ADR-0205).
func (s *InMemoryStore) GetShadowPolicy(ctx context.Context, id string) (domain.ShadowPolicy, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.accounts[id]
	if !ok || a.DisabledAt != nil || (a.Protocol != "rdp" && a.Protocol != "vnc") {
		return domain.ShadowPolicy{}, domain.ErrNotFound
	}
	if err := a.ShadowPolicy.Validate(); err != nil {
		return domain.ShadowPolicy{}, err
	}
	return a.ShadowPolicy, nil
}

// SetShadowPolicy persists an already validated account-scoped policy.
func (s *InMemoryStore) SetShadowPolicy(ctx context.Context, id string, policy domain.ShadowPolicy) (domain.ShadowPolicy, error) {
	if err := policy.ValidateChange(); err != nil {
		return domain.ShadowPolicy{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.accounts[id]
	if !ok || a.DisabledAt != nil || (a.Protocol != "rdp" && a.Protocol != "vnc") {
		return domain.ShadowPolicy{}, domain.ErrNotFound
	}
	if policy.TakeoverMaxMinutes == 0 {
		policy.TakeoverMaxMinutes = a.ShadowPolicy.TakeoverMaxMinutes
	}
	a.ShadowPolicy = policy
	return policy, nil
}

// SetKerberos is domain.AccountRepository.SetKerberos.
func (s *InMemoryStore) SetKerberos(ctx context.Context, id string, settings *domain.KerberosSettings) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.accounts[id]
	if !ok {
		return domain.ErrNotFound
	}
	if settings == nil {
		a.Kerberos = nil
		return nil
	}
	copied := *settings
	copied.KDCs = append([]string(nil), settings.KDCs...)
	a.Kerberos = &copied
	return nil
}

// ConvertToSSHCertificate is domain.AccountRepository.ConvertToSSHCertificate, under the store's lock.
func (s *InMemoryStore) ConvertToSSHCertificate(ctx context.Context, id string, recorded func() error) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.accounts[id]
	if !ok || a.DisabledAt != nil {
		return false, domain.ErrNotFound
	}
	if a.SSHAuthentication == domain.SSHCertificate {
		return false, nil
	}
	for _, v := range s.secrets[id] {
		if v.Pending {
			return false, domain.ErrRotationInProgress
		}
	}
	for _, other := range s.accounts {
		if other.ReconciliationAccountID == id && other.DisabledAt == nil {
			return false, domain.ErrReconcilesOthers
		}
	}
	if err := recorded(); err != nil {
		return false, err
	}
	a.SSHAuthentication, a.RotationPolicy, a.RotationIntervalDays, a.ReconciliationAccountID = domain.SSHCertificate, domain.RotationManual, 0, ""
	a.RotationOwedSince, a.RotationAttemptedAt, a.RotationFailures = nil, nil, 0
	delete(s.secrets, id)
	return true, nil
}

// noSecretFor says whether id may hold no secret (ADR-0226); the caller holds the lock.
func (s *InMemoryStore) noSecretFor(id string) bool {
	a, ok := s.accounts[id]
	return ok && a.SSHAuthentication == domain.SSHCertificate
}

// SetHostKey is domain.AccountRepository.SetHostKey.
func (s *InMemoryStore) SetHostKey(ctx context.Context, id, hostKey string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.accounts[id]
	if !ok {
		return domain.ErrNotFound
	}
	a.HostKey = hostKey
	return nil
}

// SetReconciliation is domain.AccountRepository.SetReconciliation.
func (s *InMemoryStore) SetTLSPin(ctx context.Context, id, fingerprint, targetDomain string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.accounts[id]
	if !ok {
		return domain.ErrNotFound
	}
	a.TLSCertificateSHA256, a.TargetDomain = fingerprint, targetDomain
	return nil
}

func (s *InMemoryStore) SetReconciliation(ctx context.Context, id, reconciliationID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.accounts[id]
	if !ok {
		return domain.ErrNotFound
	}
	a.ReconciliationAccountID = reconciliationID
	return nil
}

func (s *InMemoryStore) MarkRotated(ctx context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.accounts[id]
	if !ok {
		return domain.ErrNotFound
	}
	now := time.Now().UTC()
	a.LastRotatedAt = &now
	a.RotationFailures = 0
	a.RotationOwedSince = nil
	return nil
}

// RecordRotationFailure is domain.AccountRepository.RecordRotationFailure.
func (s *InMemoryStore) RecordRotationFailure(ctx context.Context, id string) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.accounts[id]
	if !ok {
		return 0, domain.ErrNotFound
	}
	a.RotationFailures++
	return a.RotationFailures, nil
}

func (s *InMemoryStore) CurrentVersion(ctx context.Context, accountID string) (*domain.SecretVersion, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	versions := s.secrets[accountID]
	for i := len(versions) - 1; i >= 0; i-- {
		if versions[i].SupersededAt == nil && !versions[i].Pending {
			return versions[i], nil
		}
	}
	return nil, domain.ErrNotFound
}

// AddPending is domain.SecretRepository.AddPending.
func (s *InMemoryStore) AddPending(ctx context.Context, sv *domain.SecretVersion) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.noSecretFor(sv.PrivilegedAccountID) {
		return domain.ErrNoStoredSecret
	}
	for _, v := range s.secrets[sv.PrivilegedAccountID] {
		if v.Pending {
			return domain.ErrRotationInProgress
		}
	}
	cp := *sv
	now := time.Now().UTC()
	held := now.Add(domain.RotationLease)
	cp.Pending, cp.CreatedAt, cp.HeldUntil = true, now, &held
	s.secrets[sv.PrivilegedAccountID] = append(s.secrets[sv.PrivilegedAccountID], &cp)
	return nil
}

// PendingVersion is domain.SecretRepository.PendingVersion.
func (s *InMemoryStore) PendingVersion(ctx context.Context, accountID string) (*domain.SecretVersion, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, v := range s.secrets[accountID] {
		if v.Pending {
			cp := *v
			return &cp, nil
		}
	}
	return nil, nil
}

// TakePending is domain.SecretRepository.TakePending.
func (s *InMemoryStore) TakePending(ctx context.Context, accountID string) (*domain.SecretVersion, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC()
	for _, v := range s.secrets[accountID] {
		if !v.Pending {
			continue
		}
		if v.HeldUntil != nil && v.HeldUntil.After(now) {
			return nil, domain.ErrRotationInProgress
		}
		held := now.Add(domain.RotationLease)
		v.HeldUntil = &held
		cp := *v
		return &cp, nil
	}
	return nil, nil
}

// ReleasePending is domain.SecretRepository.ReleasePending.
func (s *InMemoryStore) ReleasePending(ctx context.Context, accountID string, version int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, v := range s.secrets[accountID] {
		if v.Pending && v.Version == version {
			v.HeldUntil = nil
		}
	}
	return nil
}

// unconfirmedSince is when the pending version of id nobody holds was written, or nil. The caller
// holds the lock.
func (s *InMemoryStore) unconfirmedSince(id string) *time.Time {
	for _, v := range s.secrets[id] {
		if v.Pending && (v.HeldUntil == nil || !v.HeldUntil.After(time.Now())) {
			at := v.CreatedAt
			return &at
		}
	}
	return nil
}

// SetOwner is domain.AccountRepository.SetOwner.
func (s *InMemoryStore) SetOwner(ctx context.Context, id, owner string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.accounts[id]
	if !ok {
		return domain.ErrNotFound
	}
	a.Owner = owner
	return nil
}

// PromotePending is domain.SecretRepository.PromotePending, under the store's lock.
func (s *InMemoryStore) PromotePending(ctx context.Context, accountID string, version int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var pending *domain.SecretVersion
	for _, v := range s.secrets[accountID] {
		if v.Pending && v.Version == version {
			pending = v
		}
	}
	if pending == nil {
		return domain.ErrNotFound
	}
	now := time.Now().UTC()
	for _, v := range s.secrets[accountID] {
		if !v.Pending && v.SupersededAt == nil {
			v.SupersededAt = &now
		}
	}
	pending.Pending = false
	return nil
}

// DiscardPending is domain.SecretRepository.DiscardPending.
func (s *InMemoryStore) DiscardPending(ctx context.Context, accountID string, version int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	kept := s.secrets[accountID][:0]
	for _, v := range s.secrets[accountID] {
		if !(v.Pending && v.Version == version) {
			kept = append(kept, v)
		}
	}
	s.secrets[accountID] = kept
	return nil
}

func (s *InMemoryStore) AddVersion(ctx context.Context, sv *domain.SecretVersion) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.noSecretFor(sv.PrivilegedAccountID) {
		return domain.ErrNoStoredSecret
	}
	sv.CreatedAt = time.Now().UTC()
	s.secrets[sv.PrivilegedAccountID] = append(s.secrets[sv.PrivilegedAccountID], sv)
	return nil
}

func (s *InMemoryStore) SupersedeCurrent(ctx context.Context, accountID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().UTC()
	for _, v := range s.secrets[accountID] {
		if v.SupersededAt == nil && !v.Pending {
			v.SupersededAt = &now
		}
	}
	return nil
}

func (s *InMemoryStore) Save(ctx context.Context, g *domain.ScopeGrant) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.scopes[g.Token] = g
	return nil
}

func (s *InMemoryStore) ConsumeIfValid(ctx context.Context, token, callingProxyID string) (*domain.ScopeGrant, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	g, ok := s.scopes[token]
	if !ok {
		return nil, errors.New("scope token unknown")
	}
	if g.Consumed {
		return nil, errors.New("scope token already consumed")
	}
	if time.Now().UTC().After(g.ExpiresAt) {
		return nil, errors.New("scope token expired")
	}
	if g.ProxyServiceID != callingProxyID {
		return nil, errors.New("scope token not authorized for calling proxy")
	}
	g.Consumed = true
	return g, nil
}

// due is PostgresStore's condition (ADR-0040, ADR-0044, ADR-0127), on a record of this store.
func (s *InMemoryStore) due(a *domain.PrivilegedAccount, now time.Time, retryAfter time.Duration, scheduled bool) (bool, time.Time) {
	due, at := a.RotationDue(now, scheduled)
	if since := s.unconfirmedSince(a.ID); !due && since != nil && a.DisabledAt == nil {
		due, at = true, *since
	}
	if !due {
		return false, at
	}
	return a.RotationAttemptedAt == nil || !a.RotationAttemptedAt.After(now.Add(-retryAfter)), at
}

// ListDueForRotation is domain.AccountRepository.ListDueForRotation.
func (s *InMemoryStore) ListDueForRotation(ctx context.Context, now time.Time, retryAfter time.Duration, limit int, scheduled bool) ([]*domain.PrivilegedAccount, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	type waiting struct {
		a  *domain.PrivilegedAccount
		at time.Time
	}
	var due []waiting
	for _, a := range s.accounts {
		if ok, at := s.due(a, now, retryAfter, scheduled); ok {
			due = append(due, waiting{s.read(a), at})
		}
	}
	sort.Slice(due, func(i, j int) bool {
		if !due[i].at.Equal(due[j].at) {
			return due[i].at.Before(due[j].at)
		}
		return due[i].a.ID < due[j].a.ID
	})
	if len(due) > limit {
		due = due[:limit]
	}
	out := make([]*domain.PrivilegedAccount, len(due))
	for i, d := range due {
		out[i] = d.a
	}
	return out, nil
}

// MarkRotationOwed is domain.AccountRepository.MarkRotationOwed.
func (s *InMemoryStore) MarkRotationOwed(ctx context.Context, id string, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.accounts[id]
	if !ok || a.SSHAuthentication == domain.SSHCertificate {
		return domain.ErrNotFound
	}
	if a.RotationOwedSince == nil {
		// A new debt is a reason to try now: the delay after an attempt is for failures.
		a.RotationAttemptedAt = nil
	}
	if a.RotationOwedSince == nil || at.Before(*a.RotationOwedSince) {
		since := at
		a.RotationOwedSince = &since
	}
	return nil
}

// ClaimRotation is domain.AccountRepository.ClaimRotation.
func (s *InMemoryStore) ClaimRotation(ctx context.Context, id string, now time.Time, retryAfter time.Duration) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.accounts[id]
	if due, _ := s.due(a, now, retryAfter, true); !ok || !due {
		return false, nil
	}
	at := now
	a.RotationAttemptedAt = &at
	return true, nil
}

// SealedUnder is domain.SecretRepository.SealedUnder.
func (s *InMemoryStore) SealedUnder(ctx context.Context, keyIDs []string, afterID string, limit int) ([]*domain.SecretVersion, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	want := map[string]bool{}
	for _, k := range keyIDs {
		want[k] = true
	}
	var out []*domain.SecretVersion
	for _, versions := range s.secrets {
		for _, v := range versions {
			if want[v.EncryptionKeyID] && v.ID > afterID {
				c := *v
				out = append(out, &c)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	if len(out) > limit {
		out = out[:limit]
	}
	return out, nil
}

// ResealIf is domain.SecretRepository.ResealIf.
func (s *InMemoryStore) ResealIf(ctx context.Context, versionID, oldKeyID string, material []byte, newKeyID string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, versions := range s.secrets {
		for _, v := range versions {
			if v.ID == versionID {
				if v.EncryptionKeyID != oldKeyID {
					return false, nil
				}
				v.EncryptedMaterial, v.EncryptionKeyID = append([]byte(nil), material...), newKeyID
				return true, nil
			}
		}
	}
	return false, nil
}
