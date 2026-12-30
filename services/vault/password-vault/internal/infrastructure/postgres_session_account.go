package infrastructure

import (
	"context"
	"crypto/hmac"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/openbastion/openbastion/pkg/pgclient"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/application"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/domain"
)

// PostgresCreators as application.SessionAccounts. Every step was measured on PostgreSQL 16 as the
// creator the guide describes: CREATEROLE, and ADMIN on the profile alone.

const (
	scramIterations = 4096 // PostgreSQL's own; the password is 256 random bits
	// sessionsEndWithin is how long the connections of a role have to end once they were cut, and
	// sessionsAsked how often the target is asked. A login that began before the role lost it may
	// appear a moment later: none must be seen twice in a row.
	sessionsEndWithin = 10 * time.Second
	sessionsAsked     = 100 * time.Millisecond
	dependentObjects  = "2BP01"
)

// quoted is name as an identifier: a backslash means nothing in one, whatever the target's settings.
func quoted(name string) string { return `"` + strings.ReplaceAll(name, `"`, `""`) + `"` }

// scramVerifier is what PostgreSQL keeps of a password: with it, the target never receives the password.
func scramVerifier(password []byte) (string, error) {
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	salted, err := pbkdf2.Key(sha256.New, string(password), salt, scramIterations, sha256.Size)
	if err != nil {
		return "", err
	}
	mac := func(message string) []byte {
		h := hmac.New(sha256.New, salted)
		h.Write([]byte(message))
		return h.Sum(nil)
	}
	stored := sha256.Sum256(mac("Client Key"))
	b64 := base64.StdEncoding.EncodeToString
	return fmt.Sprintf("SCRAM-SHA-256$%d:%s$%s:%s", scramIterations, b64(salt), b64(stored[:]), b64(mac("Server Key"))), nil
}

// CreateAccount is application.SessionAccounts.CreateAccount.
func (c PostgresCreators) CreateAccount(ctx context.Context, target application.CreatorTarget, secret []byte, account application.NewSessionAccount) error {
	sent, err := c.createAccount(ctx, target, secret, account)
	if err != nil && !sent {
		return fmt.Errorf("%w: %w", application.ErrNotCreated, err)
	}
	return err
}

// createAccount says whether the commit was sent and its answer lost: before it, nothing remains of a
// transaction whose connection ends.
func (c PostgresCreators) createAccount(ctx context.Context, target application.CreatorTarget, secret []byte, account application.NewSessionAccount) (sent bool, err error) {
	if !domain.IsSessionRole(account.Role) {
		return false, errors.New("not the name of a session account")
	}
	verifier, err := scramVerifier(account.Password)
	if err != nil {
		return false, err
	}
	conn, err := c.open(ctx, target, secret)
	if err != nil {
		return false, err
	}
	defer conn.Close()
	if err := c.check(ctx, conn, target.Profile); err != nil {
		return false, err
	}
	epoch, err := one(ctx, conn, `SELECT pg_catalog.floor(pg_catalog.date_part('epoch', pg_catalog.clock_timestamp()))::pg_catalog.int8`)
	if err != nil {
		return false, err
	}
	now, err := strconv.ParseInt(epoch, 10, 64)
	if err != nil || now < 0 || now > 1<<36 {
		return false, errors.New("the clock of the database is not understood")
	}
	until := time.Unix(now, 0).Add(account.ValidFor).UTC().Format("2006-01-02 15:04:05")
	role, profile := quoted(account.Role), quoted(target.Profile)
	// NOINHERIT, and the profile taken at login: what the session makes belongs to the profile.
	if err := run(ctx, conn, `BEGIN`,
		`CREATE ROLE `+role+` LOGIN NOINHERIT NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS CONNECTION LIMIT 1 VALID UNTIL '`+until+`+00' PASSWORD '`+verifier+`'`,
		`GRANT `+profile+` TO `+role+` WITH ADMIN FALSE, INHERIT FALSE, SET TRUE`,
		`ALTER ROLE `+role+` SET role TO `+profile); err != nil {
		return false, err
	}
	err = run(ctx, conn, `COMMIT`)
	var refused *pgclient.ServerError
	return err != nil && !errors.As(err, &refused), err
}

// RemoveAccount is application.SessionAccounts.RemoveAccount. Each step may be done again.
func (c PostgresCreators) RemoveAccount(ctx context.Context, target application.CreatorTarget, secret []byte, name string) error {
	if !domain.IsSessionRole(name) {
		return errors.New("not the name of a session account")
	}
	conn, err := c.open(ctx, target, secret)
	if err != nil {
		return &application.RemovalFailed{Reason: application.RemovalUnreachable, Err: err}
	}
	defer conn.Close()
	err = remove(ctx, conn, name, target.Profile)
	var failed *application.RemovalFailed
	var refused *pgclient.ServerError
	switch {
	case err == nil || errors.As(err, &failed):
		return err
	case errors.As(err, &refused) && refused.Code == dependentObjects:
		return &application.RemovalFailed{Reason: application.RemovalObjectsElsewhere, Err: err}
	case errors.As(err, &refused) && ctx.Err() == nil:
		return &application.RemovalFailed{Reason: application.RemovalRefused, Err: err}
	}
	return &application.RemovalFailed{Reason: application.RemovalUnreachable, Err: err}
}

func remove(ctx context.Context, conn *pgclient.Conn, name, profileName string) error {
	role, profile := quoted(name), quoted(profileName)
	exists := `SELECT pg_catalog.count(*) FROM pg_catalog.pg_roles WHERE rolname OPERATOR(pg_catalog.=) '` + name + `'::pg_catalog.name`
	if n, err := one(ctx, conn, exists); err != nil || n == "0" {
		return err
	}
	// Nobody comes in any more; then its connections can be cut, which takes the rights of the role.
	if err := run(ctx, conn, `ALTER ROLE `+role+` NOLOGIN`, `GRANT `+role+` TO SESSION_USER WITH INHERIT TRUE`); err != nil {
		return err
	}
	if err := cutSessions(ctx, conn, name); err != nil {
		return err
	}
	owned, err := one(ctx, conn, `SELECT pg_catalog.count(*) FROM pg_catalog.pg_shdepend d, pg_catalog.pg_roles r, pg_catalog.pg_database b
		WHERE r.rolname OPERATOR(pg_catalog.=) '`+name+`'::pg_catalog.name AND b.datname OPERATOR(pg_catalog.=) pg_catalog.current_database()
		AND d.refclassid OPERATOR(pg_catalog.=) 1260::pg_catalog.oid AND d.refobjid OPERATOR(pg_catalog.=) r.oid
		AND d.dbid OPERATOR(pg_catalog.=) b.oid AND d.deptype OPERATOR(pg_catalog.=) 'o'::"char"`)
	if err != nil {
		return err
	}
	steps := []string{`BEGIN`}
	if owned != "0" {
		// The creator takes the profile for these two statements only: nobody else ever sees it have it.
		steps = append(steps, `GRANT `+profile+` TO SESSION_USER WITH INHERIT TRUE, SET TRUE`,
			`REASSIGN OWNED BY `+role+` TO `+profile,
			`REVOKE `+profile+` FROM SESSION_USER GRANTED BY SESSION_USER`)
	}
	steps = append(steps, `DROP OWNED BY `+role, `DROP ROLE `+role, `COMMIT`)
	if err := run(ctx, conn, steps...); err != nil {
		return err
	}
	if n, err := one(ctx, conn, exists); err != nil {
		return err
	} else if n != "0" {
		return errors.New("the role is still there")
	}
	return nil
}

func cutSessions(ctx context.Context, conn *pgclient.Conn, name string) error {
	query := `SELECT pg_catalog.count(pg_catalog.pg_terminate_backend(a.pid)) FROM pg_catalog.pg_stat_activity a, pg_catalog.pg_roles r
		WHERE r.rolname OPERATOR(pg_catalog.=) '` + name + `'::pg_catalog.name AND a.usesysid OPERATOR(pg_catalog.=) r.oid`
	deadline := time.Now().Add(sessionsEndWithin)
	for none := 0; ; {
		n, err := one(ctx, conn, query)
		if err != nil {
			return err
		}
		if none++; n != "0" {
			none = 0
		}
		if none == 2 {
			return nil
		}
		if time.Now().After(deadline) {
			return &application.RemovalFailed{Reason: application.RemovalSessionsRemain, Err: errors.New("connections of the role do not end")}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(sessionsAsked):
		}
	}
}

// run sends each statement, and stops at the first that fails.
func run(ctx context.Context, conn *pgclient.Conn, statements ...string) error {
	for _, statement := range statements {
		if _, err := conn.Execute(ctx, statement, pgclient.Limits{Rows: 1, Bytes: 1024, CellBytes: 64}); err != nil {
			verb, _, _ := strings.Cut(statement, `"`)
			return fmt.Errorf("%s: %w", strings.TrimSpace(verb), err)
		}
	}
	return nil
}

// one is the only value a query answers.
func one(ctx context.Context, conn *pgclient.Conn, query string) (string, error) {
	r, err := conn.Execute(ctx, query, pgclient.Limits{Rows: 1, Bytes: 1024, CellBytes: 64})
	if err != nil {
		return "", err
	}
	if len(r.Rows) != 1 || len(r.Rows[0]) != 1 || r.Rows[0][0].Null {
		return "", errors.New("unexpected answer of the database")
	}
	return r.Rows[0][0].Text, nil
}
