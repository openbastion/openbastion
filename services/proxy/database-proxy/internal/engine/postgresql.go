package engine

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/openbastion/openbastion/pkg/agentlink"
	"github.com/openbastion/openbastion/pkg/pgclient"
	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/pkg/targetdial"
	"github.com/openbastion/openbastion/pkg/tlspin"
)

// PostgreSQL opens PostgreSQL targets.
type PostgreSQL struct {
	// Roots are the authorities a target's certificate may come from; it must be the pinned one too.
	Roots   *x509.CertPool
	Dial    agentlink.DialFunc
	Sites   agentlink.SiteDialer // the targets of remote sites (ADR-0250); nil: none is opened
	Timeout time.Duration
}

// The codes of an opening that failed.
const (
	CodeConfiguration    = "pin_missing"
	CodePinMismatch      = "pin_mismatch"
	CodeTLSRequired      = "tls_required"
	CodeAuthFailed       = "target_auth_failed"
	CodeAuthMethod       = "target_auth_method"
	CodeUnreachable      = "target_unreachable"
	CodeAddressRefused   = "target_refused"
	CodeSiteUnreachable  = "site_unreachable"
	CodeAccountTooWide   = "account_too_powerful"
	CodeTargetError      = "target_error"
	codeConnectionLost   = "connection_lost"
	codeCopyRefused      = "copy_refused"
	codeStatementNotOK   = "invalid_statement"
	CodeNotSent          = "not_sent" // stopped before it left
	codeNotARead         = "not_a_read"
	codeCommandRefused   = "command_refused"   // what no account may ask through a workbench
	codeConnectionClosed = "connection_closed" // a read that was stopped by leaving
	codeResultTooLarge   = "result_too_large"
	housekeepingTimeout  = 5 * time.Second
)

// mayTooMuch says whether the account can act outside of the database from a read-only transaction:
// a superuser, a member, even indirect, of a role that reads, writes or runs programs on the server,
// or the holder of one of the functions that do. Every name is qualified: the search path is the
// target's.
const mayTooMuch = `SELECT pg_catalog.current_setting('is_superuser') OPERATOR(pg_catalog.=) 'on'
 OR EXISTS (SELECT 1 FROM pg_catalog.pg_roles r
  WHERE (r.rolsuper OR r.rolname OPERATOR(pg_catalog.=) 'pg_read_server_files' OR r.rolname OPERATOR(pg_catalog.=) 'pg_write_server_files' OR r.rolname OPERATOR(pg_catalog.=) 'pg_execute_server_program')
  AND pg_catalog.pg_has_role(r.oid, 'MEMBER'))
 OR EXISTS (SELECT 1 FROM pg_catalog.pg_proc p
  WHERE p.pronamespace OPERATOR(pg_catalog.=) 11::pg_catalog.oid
  AND p.proname OPERATOR(pg_catalog.=) ANY ('{pg_read_file,pg_read_binary_file,pg_ls_dir,pg_stat_file,lo_import,lo_export}'::pg_catalog.name[])
  AND pg_catalog.has_function_privilege(p.oid, 'EXECUTE'))`

func failure(code string, err error) error { return &proxycore.ScreenFailure{Code: code, Err: err} }

func (e *PostgreSQL) Open(ctx context.Context, cred *proxycore.Credential) (Connection, error) {
	c, err := e.open(ctx, cred, pgclient.Config{ApplicationName: "openbastion"})
	if err != nil {
		return nil, err
	}
	return c, nil
}

// open connects as the account of cred; what config says already is what the client may choose.
func (e *PostgreSQL) open(ctx context.Context, cred *proxycore.Credential, config pgclient.Config) (*postgreSQL, error) {
	if e == nil || e.Roots == nil || e.Dial == nil || cred == nil || cred.Type != "password" || cred.TargetHost == "" || cred.TargetUser == "" || cred.TargetDatabase == "" ||
		(cred.DatabaseMode != ReadOnly && cred.DatabaseMode != ReadWrite) {
		return nil, failure(CodeConfiguration, errors.New("the Vault did not deliver a whole database account"))
	}
	tlsConfig, err := tlspin.ServerConfig(cred.TLSCertificateSHA256, e.Roots, cred.TargetDomain)
	if err != nil {
		return nil, failure(CodeConfiguration, err)
	}
	dial, timeout := reach(cred, e.Dial, e.Sites, e.Timeout)
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	config.Address, config.User, config.Database, config.TLS, config.Dial = cred.TargetHost, cred.TargetUser, cred.TargetDatabase, tlsConfig, dial
	conn, err := pgclient.Open(ctx, config, cred.Material())
	if err != nil {
		return nil, failure(openCode(err), err)
	}
	c := &postgreSQL{conn: conn, readOnly: cred.DatabaseMode == ReadOnly}
	if c.readOnly {
		if err := c.checkAccount(ctx); err != nil {
			conn.Close()
			return nil, err
		}
	}
	return c, nil
}

func openCode(err error) string {
	var server *pgclient.ServerError
	switch {
	case errors.Is(err, targetdial.ErrRefused):
		return CodeAddressRefused
	case errors.Is(err, agentlink.ErrSiteUnreachable):
		return CodeSiteUnreachable
	case errors.Is(err, pgclient.ErrTLSRequired):
		return CodeTLSRequired
	case errors.Is(err, pgclient.ErrTLSVerification):
		return CodePinMismatch
	case errors.Is(err, pgclient.ErrAuthFailed):
		return CodeAuthFailed
	case errors.Is(err, pgclient.ErrAuthMethod):
		return CodeAuthMethod
	case errors.Is(err, pgclient.ErrConfiguration):
		return CodeConfiguration
	case errors.As(err, &server), errors.Is(err, pgclient.ErrProtocol):
		return CodeTargetError
	}
	return CodeUnreachable
}

type postgreSQL struct {
	conn     *pgclient.Conn
	readOnly bool
}

func (c *postgreSQL) checkAccount(ctx context.Context) error {
	r, err := c.conn.Execute(ctx, mayTooMuch, pgclient.Limits{Rows: 1, Bytes: 1024, CellBytes: 16})
	if err != nil {
		return failure(CodeTargetError, fmt.Errorf("the rights of the account could not be read: %w", err))
	}
	if len(r.Rows) != 1 || len(r.Rows[0]) != 1 || r.Rows[0][0].Text != "f" {
		return failure(CodeAccountTooWide, errors.New("the account can act on the server itself: it is not opened in read_only"))
	}
	return nil
}

var internalLimits = pgclient.Limits{Rows: 1, Bytes: 1024, CellBytes: 64}

func (c *postgreSQL) Execute(ctx context.Context, statement string, limits Limits) Answer {
	if c.readOnly {
		defer c.undo(ctx)
		if err := c.beginReadOnly(ctx); err != nil {
			if c.conn.Broken() {
				return Answer{State: StateRefused, Code: codeConnectionLost}
			}
			return Answer{State: StateRefused, Code: CodeNotSent}
		}
	}
	started := time.Now()
	r, err := c.conn.Execute(ctx, statement, pgclient.Limits(limits))
	answer := describe(ctx, r, err)
	answer.Took = time.Since(started)
	return answer
}

// undo ends the transaction of a statement. It is not committed: a transaction that only read may
// still have notified, or changed a setting.
func (c *postgreSQL) undo(ctx context.Context) {
	if c.conn.Broken() {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), housekeepingTimeout)
	defer cancel()
	if _, err := c.conn.Execute(ctx, "ROLLBACK", internalLimits); err != nil || c.conn.Transaction() != pgclient.TxIdle {
		c.conn.Close()
	}
}

// beginReadOnly opens the transaction of one statement, and uses it: a transaction that has read can
// no longer be made to write.
func (c *postgreSQL) beginReadOnly(ctx context.Context) error {
	for _, statement := range []string{"BEGIN TRANSACTION READ ONLY", "SELECT 1"} {
		if _, err := c.conn.Execute(ctx, statement, internalLimits); err != nil {
			return err
		}
	}
	if c.conn.Transaction() != pgclient.TxOpen {
		return pgclient.ErrProtocol
	}
	return nil
}

func describe(ctx context.Context, r *pgclient.Result, err error) Answer {
	var server *pgclient.ServerError
	switch {
	case err == nil:
		answer := Answer{State: StateOK, Truncated: r.Truncated, Tag: r.Tag, Affected: r.Affected, Notices: r.Notices}
		for _, column := range r.Columns {
			answer.Columns = append(answer.Columns, Column{Name: column.Name, Type: typeName(column.Type)})
		}
		for _, row := range r.Rows {
			cells := make([]Cell, len(row))
			for i, cell := range row {
				cells[i] = Cell{Null: cell.Null, Cut: cell.Cut, Text: cell.Text}
			}
			answer.Rows = append(answer.Rows, cells)
		}
		return answer
	case errors.As(err, &server):
		answer := Answer{State: StateError, Code: server.Code, Failure: &Failure{Message: server.Message, Detail: server.Detail, Hint: server.Hint, Position: server.Position}}
		if server.Code == "57014" && ctx.Err() != nil {
			answer.State = StateCancelled
		}
		return answer
	case errors.Is(err, pgclient.ErrCopyRefused):
		return Answer{State: StateRefused, Code: codeCopyRefused}
	case errors.Is(err, pgclient.ErrStatement) && ctx.Err() != nil:
		return Answer{State: StateRefused, Code: CodeNotSent}
	case errors.Is(err, pgclient.ErrStatement), errors.Is(err, pgclient.ErrClosed):
		return Answer{State: StateRefused, Code: codeStatementNotOK}
	}
	return Answer{State: StateUnknown, Code: codeConnectionLost}
}

func (c *postgreSQL) Transaction() string {
	switch c.conn.Transaction() {
	case pgclient.TxOpen:
		return TransactionOpen
	case pgclient.TxFailed:
		return TransactionFailed
	}
	return TransactionIdle
}

func (c *postgreSQL) Undo() string    { return "ROLLBACK" }
func (c *postgreSQL) Version() string { return c.conn.ServerVersion() }
func (c *postgreSQL) Lost() bool      { return c.conn.Broken() }
func (c *postgreSQL) Close()          { c.conn.Close() }

// typeName names PostgreSQL's own types; another is its number.
func typeName(oid uint32) string {
	if name, ok := typeNames[oid]; ok {
		return name
	}
	return strconv.FormatUint(uint64(oid), 10)
}

var typeNames = map[uint32]string{16: "boolean", 17: "bytea", 18: "char", 19: "name", 20: "bigint", 21: "smallint", 23: "integer", 25: "text", 26: "oid", 114: "json", 142: "xml",
	600: "point", 650: "cidr", 700: "real", 701: "double precision", 790: "money", 829: "macaddr", 869: "inet", 1000: "boolean[]", 1005: "smallint[]", 1007: "integer[]", 1009: "text[]", 1015: "varchar[]",
	1016: "bigint[]", 1042: "bpchar", 1043: "varchar", 1082: "date", 1083: "time", 1114: "timestamp", 1184: "timestamptz", 1186: "interval", 1231: "numeric[]", 1266: "timetz", 1700: "numeric",
	2205: "regclass", 2206: "regtype", 2249: "record", 2278: "void", 2950: "uuid", 3614: "tsvector", 3802: "jsonb", 3904: "int4range"}
