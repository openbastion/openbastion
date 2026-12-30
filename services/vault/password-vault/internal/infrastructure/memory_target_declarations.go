package infrastructure

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/openbastion/openbastion/services/vault/password-vault/internal/domain"
)

// InMemoryStore as domain.TargetDeclarationRepository (ADR-0242).

type declarationKey struct{ namespace, name string }

// readDeclaration gives a copy, without the account when it was withdrawn. The caller holds the lock.
func (s *InMemoryStore) readDeclaration(d *domain.TargetDeclaration) *domain.TargetDeclaration {
	cp := *d
	cp.Target.Command = slices.Clone(d.Target.Command)
	if a := s.accounts[d.AccountID]; a == nil || a.DisabledAt != nil {
		cp.AccountID = ""
	}
	return &cp
}

func (s *InMemoryStore) NamespaceDeclarations(_ context.Context, namespace string) ([]*domain.TargetDeclaration, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []*domain.TargetDeclaration
	for key, d := range s.declared {
		if key.namespace == namespace {
			out = append(out, s.readDeclaration(d))
		}
	}
	return out, nil
}

func (s *InMemoryStore) GetDeclaration(_ context.Context, namespace, name string) (*domain.TargetDeclaration, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.declared[declarationKey{namespace, name}]
	if d == nil || d.Gone {
		return nil, domain.ErrDeclarationNotFound
	}
	return s.readDeclaration(d), nil
}

func (s *InMemoryStore) PutDeclaration(_ context.Context, d *domain.TargetDeclaration) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	cp := domain.TargetDeclaration{Namespace: d.Namespace, Name: d.Name, Digest: d.Digest, Target: d.Target, Problem: d.Problem, ChangedAt: time.Now().UTC()}
	cp.Target.Command = slices.Clone(d.Target.Command)
	key := declarationKey{d.Namespace, d.Name}
	if was := s.declared[key]; was != nil {
		cp.AccountID, cp.AdoptedDigest, cp.DismissedDigest = was.AccountID, was.AdoptedDigest, was.DismissedDigest
	}
	s.declared[key] = &cp
	return nil
}

func (s *InMemoryStore) RemoveDeclaration(_ context.Context, namespace, name string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := declarationKey{namespace, name}
	d := s.declared[key]
	if d == nil {
		return nil
	}
	if d.AccountID == "" && d.DismissedDigest == "" {
		delete(s.declared, key)
		return nil
	}
	d.Gone, d.ChangedAt = true, time.Now().UTC()
	return nil
}

func (s *InMemoryStore) DismissDeclaration(_ context.Context, namespace, name, digest string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.declared[declarationKey{namespace, name}]
	if d == nil || d.Gone || d.Problem != "" || d.Digest != digest {
		return domain.ErrDeclarationChanged
	}
	d.DismissedDigest = digest
	return nil
}

func (s *InMemoryStore) CreateFromDeclaration(_ context.Context, a *domain.PrivilegedAccount, namespace, name, digest string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.declared[declarationKey{namespace, name}]
	if d == nil || d.Gone || d.Problem != "" || d.Digest != digest || s.readDeclaration(d).Status() == domain.DeclarationAdopted {
		return domain.ErrDeclarationChanged
	}
	if err := s.create(a); err != nil {
		return err
	}
	d.AccountID, d.AdoptedDigest = a.ID, digest
	return nil
}

func (s *InMemoryStore) ListDeclarations(_ context.Context, namespaces []string, statuses []domain.DeclarationStatus, page, pageSize int) ([]*domain.TargetDeclaration, int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []*domain.TargetDeclaration{}
	for key, d := range s.declared {
		if read := s.readDeclaration(d); slices.Contains(namespaces, key.namespace) && slices.Contains(statuses, read.Status()) {
			out = append(out, read)
		}
	}
	slices.SortFunc(out, func(a, b *domain.TargetDeclaration) int {
		if c := b.ChangedAt.Compare(a.ChangedAt); c != 0 {
			return c
		}
		return strings.Compare(a.Namespace+"/"+a.Name, b.Namespace+"/"+b.Name)
	})
	total := len(out)
	start := min((page-1)*pageSize, total)
	return out[start:min(start+pageSize, total)], total, nil
}

func (s *InMemoryStore) AccountDeclarations(_ context.Context, accountIDs []string) (map[string]*domain.TargetDeclaration, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]*domain.TargetDeclaration{}
	for _, d := range s.declared {
		if read := s.readDeclaration(d); read.AccountID != "" && slices.Contains(accountIDs, read.AccountID) {
			out[read.AccountID] = read
		}
	}
	return out, nil
}

func (s *InMemoryStore) ReportNamespace(_ context.Context, namespace, problem string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := s.namespaces[namespace]
	n.Namespace, n.Problem = namespace, problem
	if problem == "" {
		now := time.Now().UTC()
		n.ReadAt = &now
	}
	s.namespaces[namespace] = n
	return nil
}

func (s *InMemoryStore) TargetNamespaces(context.Context) ([]domain.TargetNamespace, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []domain.TargetNamespace{}
	for _, n := range s.namespaces {
		out = append(out, n)
	}
	return out, nil
}
