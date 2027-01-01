package infrastructure

import (
	"context"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/openbastion/openbastion/pkg/agentlink"
	"github.com/openbastion/openbastion/pkg/pgclient"
	"github.com/openbastion/openbastion/pkg/targetdial"
	"github.com/openbastion/openbastion/pkg/tlspin"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/application"
)

// PostgresCreators is application.SessionAccounts on PostgreSQL targets: TLS to the pinned server,
// through the guarded addresses, SCRAM only.
type PostgresCreators struct {
	// Roots are the authorities a target's certificate may come from; it must be the pinned one too.
	Roots   *x509.CertPool
	Policy  targetdial.Policy
	Sites   agentlink.SiteDialer // the databases of remote sites (ADR-0250); nil: none is reached
	Timeout time.Duration        // to connect, and for the whole of a check; 15 s when zero
	// Unknown are those of the names of session accounts it is given that the Vault did not write down.
	Unknown func(ctx context.Context, roles []string) ([]string, error)
}

// creatorQuery answers 'ok', or the first thing that is wrong. Every name and operator is qualified: the
// search path is the target's. $PROFILE is the name of the profile in hexadecimal: whatever the target
// makes of a backslash or a quote, nothing in it is read as SQL.
//
// What a member of the profile may do is read as ADR-0237 reads it for read_only, for both modes, and
// so are the attributes of each role it can take: SET ROLE gives them.
const creatorQuery = `WITH me AS (SELECT * FROM pg_catalog.pg_roles WHERE rolname OPERATOR(pg_catalog.=) SESSION_USER),
profile AS (SELECT oid, rolcanlogin FROM pg_catalog.pg_roles WHERE rolname OPERATOR(pg_catalog.=)
  pg_catalog.convert_from(pg_catalog.decode('$PROFILE', 'hex'), 'UTF8')::pg_catalog.name),
mine AS (SELECT m.roleid, m.admin_option, r.rolname FROM pg_catalog.pg_auth_members m, me, pg_catalog.pg_roles r
  WHERE m.member OPERATOR(pg_catalog.=) me.oid AND r.oid OPERATOR(pg_catalog.=) m.roleid)
SELECT CASE
WHEN pg_catalog.current_setting('server_version_num')::pg_catalog.int4 OPERATOR(pg_catalog.<) 160000 THEN 'version'
WHEN (SELECT rolsuper OR rolcreatedb OR rolreplication OR rolbypassrls FROM me) THEN 'creator_too_powerful'
WHEN NOT (SELECT rolcreaterole FROM me) THEN 'creator_cannot_create'
WHEN NOT EXISTS (SELECT 1 FROM profile) THEN 'profile_missing'
WHEN (SELECT rolcanlogin FROM profile) THEN 'profile_can_log_in'
WHEN NOT EXISTS (SELECT 1 FROM mine, profile WHERE mine.roleid OPERATOR(pg_catalog.=) profile.oid AND mine.admin_option) THEN 'profile_not_administered'
WHEN EXISTS (SELECT 1 FROM mine, profile WHERE mine.roleid OPERATOR(pg_catalog.<>) profile.oid
  AND mine.rolname OPERATOR(pg_catalog.!~) '^ob_[0-9a-f]{32}$') THEN 'creator_other_roles'
WHEN EXISTS (SELECT 1 FROM pg_catalog.pg_roles r, profile
  WHERE (r.rolsuper OR r.rolcreaterole OR r.rolcreatedb OR r.rolreplication OR r.rolbypassrls
    OR r.rolname OPERATOR(pg_catalog.=) ANY ('{pg_read_server_files,pg_write_server_files,pg_execute_server_program}'::pg_catalog.name[]))
  AND pg_catalog.pg_has_role(profile.oid, r.oid, 'MEMBER')) THEN 'profile_too_powerful'
WHEN EXISTS (SELECT 1 FROM pg_catalog.pg_proc p, profile WHERE p.pronamespace OPERATOR(pg_catalog.=) 11::pg_catalog.oid
  AND p.proname OPERATOR(pg_catalog.=) ANY ('{pg_read_file,pg_read_binary_file,pg_ls_dir,pg_stat_file,lo_import,lo_export}'::pg_catalog.name[])
  AND pg_catalog.has_function_privilege(profile.oid, p.oid, 'EXECUTE')) THEN 'profile_too_powerful'
ELSE 'ok' END`

// madeQuery is the session accounts the creator administers: PostgreSQL makes it a member of each role it
// makes. The Vault says which are its own.
const madeQuery = `SELECT DISTINCT r.rolname FROM pg_catalog.pg_auth_members m, pg_catalog.pg_roles r, pg_catalog.pg_roles me
WHERE me.rolname OPERATOR(pg_catalog.=) SESSION_USER AND m.member OPERATOR(pg_catalog.=) me.oid AND r.oid OPERATOR(pg_catalog.=) m.roleid
AND r.rolname OPERATOR(pg_catalog.~) '^ob_[0-9a-f]{32}$'`

const maxMade = 5000 // far above what a server has connections for

func (c PostgresCreators) timeout() time.Duration {
	if c.Timeout == 0 {
		return 15 * time.Second
	}
	return c.Timeout
}

// open connects as the creator, to the pinned server.
func (c PostgresCreators) open(ctx context.Context, target application.CreatorTarget, secret []byte) (*pgclient.Conn, error) {
	if c.Roots == nil { // tlspin would refuse too: said here, where it is configured
		return nil, errors.New("no authority is configured for the certificates of the databases")
	}
	config, err := tlspin.ServerConfig(target.TLSCertificateSHA256, c.Roots, target.ServerName)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, c.timeout())
	defer cancel()
	dialer := targetdial.Dialer{Policy: c.Policy, Timeout: c.timeout()}
	dial := agentlink.Through(dialer.DialContext, c.Sites, agentlink.TunnelRequest{Site: target.Site, Purpose: agentlink.PurposeDatabaseAccount,
		SessionID: target.SessionID, AccountID: target.AccountID, ActorID: target.ActorID})
	return pgclient.Open(ctx, pgclient.Config{Address: target.Host, User: target.Creator, Database: target.Database,
		ApplicationName: "openbastion", TLS: config, Dial: dial}, secret)
}

// CheckCreator is application.CreatorChecker.
func (c PostgresCreators) CheckCreator(ctx context.Context, target application.CreatorTarget, secret []byte) error {
	ctx, cancel := context.WithTimeout(ctx, c.timeout())
	defer cancel()
	conn, err := c.open(ctx, target, secret)
	if err != nil {
		return err
	}
	defer conn.Close()
	return c.check(ctx, conn, target.Profile)
}

func (c PostgresCreators) check(ctx context.Context, conn *pgclient.Conn, profile string) error {
	reason, err := one(ctx, conn, strings.Replace(creatorQuery, "$PROFILE", hex.EncodeToString([]byte(profile)), 1))
	if err != nil {
		return fmt.Errorf("the rights of the creator could not be read: %w", err)
	}
	if reason != "ok" {
		return &application.CreatorRefused{Reason: reason}
	}
	// Twice: one that was being removed, and is forgotten since, is not unknown.
	var unknown []string
	for range 2 {
		r, err := conn.Execute(ctx, madeQuery, pgclient.Limits{Rows: maxMade, Bytes: 1 << 20, CellBytes: 64})
		if err != nil {
			return fmt.Errorf("the session accounts of the creator could not be read: %w", err)
		}
		roles := make([]string, 0, len(r.Rows))
		for _, row := range r.Rows {
			roles = append(roles, row[0].Text)
		}
		if unknown, err = c.Unknown(ctx, roles); err != nil {
			return fmt.Errorf("the session accounts of this Vault could not be read: %w", err)
		}
		if len(unknown) == 0 {
			return nil
		}
	}
	return &application.CreatorRefused{Reason: "creator_other_roles", Roles: unknown[:min(3, len(unknown))]}
}
