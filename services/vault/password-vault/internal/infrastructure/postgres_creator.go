package infrastructure

import (
	"context"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/openbastion/openbastion/pkg/pgclient"
	"github.com/openbastion/openbastion/pkg/targetdial"
	"github.com/openbastion/openbastion/pkg/tlspin"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/application"
)

// PostgresCreators is application.CreatorChecker on PostgreSQL targets: TLS to the pinned server,
// through the guarded addresses, SCRAM only.
type PostgresCreators struct {
	// Roots are the authorities a target's certificate may come from; it must be the pinned one too.
	Roots   *x509.CertPool
	Policy  targetdial.Policy
	Timeout time.Duration // for the whole exchange; 15 s when zero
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
mine AS (SELECT m.roleid, m.admin_option FROM pg_catalog.pg_auth_members m, me WHERE m.member OPERATOR(pg_catalog.=) me.oid)
SELECT CASE
WHEN pg_catalog.current_setting('server_version_num')::pg_catalog.int4 OPERATOR(pg_catalog.<) 160000 THEN 'version'
WHEN (SELECT rolsuper OR rolcreatedb OR rolreplication OR rolbypassrls FROM me) THEN 'creator_too_powerful'
WHEN NOT (SELECT rolcreaterole FROM me) THEN 'creator_cannot_create'
WHEN NOT EXISTS (SELECT 1 FROM profile) THEN 'profile_missing'
WHEN (SELECT rolcanlogin FROM profile) THEN 'profile_can_log_in'
WHEN NOT EXISTS (SELECT 1 FROM mine, profile WHERE mine.roleid OPERATOR(pg_catalog.=) profile.oid AND mine.admin_option) THEN 'profile_not_administered'
WHEN EXISTS (SELECT 1 FROM mine, profile WHERE mine.roleid OPERATOR(pg_catalog.<>) profile.oid) THEN 'creator_other_roles'
WHEN EXISTS (SELECT 1 FROM pg_catalog.pg_roles r, profile
  WHERE (r.rolsuper OR r.rolcreaterole OR r.rolcreatedb OR r.rolreplication OR r.rolbypassrls
    OR r.rolname OPERATOR(pg_catalog.=) ANY ('{pg_read_server_files,pg_write_server_files,pg_execute_server_program}'::pg_catalog.name[]))
  AND pg_catalog.pg_has_role(profile.oid, r.oid, 'MEMBER')) THEN 'profile_too_powerful'
WHEN EXISTS (SELECT 1 FROM pg_catalog.pg_proc p, profile WHERE p.pronamespace OPERATOR(pg_catalog.=) 11::pg_catalog.oid
  AND p.proname OPERATOR(pg_catalog.=) ANY ('{pg_read_file,pg_read_binary_file,pg_ls_dir,pg_stat_file,lo_import,lo_export}'::pg_catalog.name[])
  AND pg_catalog.has_function_privilege(profile.oid, p.oid, 'EXECUTE')) THEN 'profile_too_powerful'
ELSE 'ok' END`

// CheckCreator is application.CreatorChecker.
func (c PostgresCreators) CheckCreator(ctx context.Context, target application.CreatorTarget, secret []byte) error {
	if c.Roots == nil { // tlspin would refuse too: said here, where it is configured
		return errors.New("no authority is configured for the certificates of the databases")
	}
	config, err := tlspin.ServerConfig(target.TLSCertificateSHA256, c.Roots, target.ServerName)
	if err != nil {
		return err
	}
	timeout := c.Timeout
	if timeout == 0 {
		timeout = 15 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	dialer := targetdial.Dialer{Policy: c.Policy, Timeout: timeout}
	conn, err := pgclient.Open(ctx, pgclient.Config{Address: target.Host, User: target.Creator, Database: target.Database,
		ApplicationName: "openbastion", TLS: config, Dial: dialer.DialContext}, secret)
	if err != nil {
		return err
	}
	defer conn.Close()
	query := strings.Replace(creatorQuery, "$PROFILE", hex.EncodeToString([]byte(target.Profile)), 1)
	r, err := conn.Execute(ctx, query, pgclient.Limits{Rows: 1, Bytes: 1024, CellBytes: 64})
	if err != nil {
		return fmt.Errorf("the rights of the creator could not be read: %w", err)
	}
	if len(r.Rows) != 1 || len(r.Rows[0]) != 1 || r.Rows[0][0].Null {
		return errors.New("the rights of the creator could not be read: unexpected answer")
	}
	if reason := r.Rows[0][0].Text; reason != "ok" {
		return &application.CreatorRefused{Reason: reason}
	}
	return nil
}
