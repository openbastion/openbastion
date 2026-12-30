package infrastructure

import (
	"context"
	"database/sql"
	"errors"

	"github.com/lib/pq"

	"github.com/openbastion/openbastion/services/access/authentication/internal/domain"
)

// SaveSAMLLogin is domain.SAMLLoginRepository.SaveSAMLLogin. It also drops those past their end.
func (s *PostgresStore) SaveSAMLLogin(ctx context.Context, l domain.SAMLLogin) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM saml_logins WHERE expires_at < now() - interval '1 hour'`); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO saml_logins (code_hash, provider, application, browser_challenge, subject, display_name, roles, expires_at) VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		l.CodeHash, l.Provider, l.Application, l.BrowserChallenge, l.Subject, l.DisplayName, pq.Array(l.Roles), l.ExpiresAt)
	return err
}

// TakeSAMLLogin is domain.SAMLLoginRepository.TakeSAMLLogin: one DELETE … RETURNING, so that a code
// serves once whichever replica it reaches.
func (s *PostgresStore) TakeSAMLLogin(ctx context.Context, codeHash []byte) (domain.SAMLLogin, error) {
	var l domain.SAMLLogin
	err := s.db.QueryRowContext(ctx, `DELETE FROM saml_logins WHERE code_hash = $1 RETURNING code_hash, provider, application, browser_challenge, subject, display_name, roles, expires_at`, codeHash).
		Scan(&l.CodeHash, &l.Provider, &l.Application, &l.BrowserChallenge, &l.Subject, &l.DisplayName, pq.Array(&l.Roles), &l.ExpiresAt)
	if errors.Is(err, sql.ErrNoRows) {
		return l, domain.ErrAttemptNotFound
	}
	return l, err
}

// SaveSAMLLogin is domain.SAMLLoginRepository.SaveSAMLLogin.
func (s *InMemoryStore) SaveSAMLLogin(ctx context.Context, l domain.SAMLLogin) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.samlLogins[string(l.CodeHash)] = l
	return nil
}

// TakeSAMLLogin is domain.SAMLLoginRepository.TakeSAMLLogin.
func (s *InMemoryStore) TakeSAMLLogin(ctx context.Context, codeHash []byte) (domain.SAMLLogin, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	l, ok := s.samlLogins[string(codeHash)]
	if !ok {
		return l, domain.ErrAttemptNotFound
	}
	delete(s.samlLogins, string(codeHash))
	return l, nil
}
