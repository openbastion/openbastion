package engine

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/openbastion/openbastion/pkg/agentlink"
	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/pkg/targetdial"
	"github.com/openbastion/openbastion/pkg/tlspin"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/tdsclient"
)

// SQLServer opens SQL Server targets.
type SQLServer struct {
	// Roots are the authorities a target's certificate may come from; it must be the pinned one too.
	Roots   *x509.CertPool
	Dial    agentlink.DialFunc
	Sites   agentlink.SiteDialer // the targets of remote sites (ADR-0250); nil: none is opened
	Timeout time.Duration
}

func (e *SQLServer) Open(ctx context.Context, cred *proxycore.Credential) (Connection, error) {
	c, err := e.open(ctx, cred, "", false)
	if err != nil {
		return nil, err
	}
	return c, nil
}

func (e *SQLServer) open(ctx context.Context, cred *proxycore.Credential, language string, bare bool) (*sqlServer, error) {
	if e == nil || e.Roots == nil || e.Dial == nil || cred == nil || cred.Type != "password" || cred.TargetHost == "" || cred.TargetUser == "" || cred.TargetDatabase == "" ||
		(cred.DatabaseMode != ReadOnly && cred.DatabaseMode != ReadWrite) {
		return nil, failure(CodeConfiguration, errors.New("the Vault did not deliver a whole database account"))
	}
	config, err := tlspin.ServerConfig(cred.TLSCertificateSHA256, e.Roots, cred.TargetDomain)
	if err != nil {
		return nil, failure(CodeConfiguration, err)
	}
	dial, timeout := reach(cred, e.Dial, e.Sites, e.Timeout)
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	conn, err := tdsclient.Open(ctx, tdsclient.Config{Address: cred.TargetHost, User: cred.TargetUser, Database: cred.TargetDatabase, TLS: config, Dial: dial, Language: language, Bare: bare}, cred.Material())
	if err != nil {
		return nil, failure(sqlServerOpenCode(err), err)
	}
	c := &sqlServer{conn: conn, readOnly: cred.DatabaseMode == ReadOnly}
	if c.readOnly {
		if err := c.checkAccount(ctx); err != nil {
			conn.Close()
			return nil, err
		}
	}
	return c, nil
}

func sqlServerOpenCode(err error) string {
	switch {
	case errors.Is(err, targetdial.ErrRefused):
		return CodeAddressRefused
	case errors.Is(err, agentlink.ErrSiteUnreachable):
		return CodeSiteUnreachable
	case errors.Is(err, tdsclient.ErrTLSRequired):
		return CodeTLSRequired
	case errors.Is(err, tdsclient.ErrTLSVerification):
		return CodePinMismatch
	case errors.Is(err, tdsclient.ErrAuthFailed):
		return CodeAuthFailed
	case errors.Is(err, tdsclient.ErrAuthMethod):
		return CodeAuthMethod
	case errors.Is(err, tdsclient.ErrConfiguration):
		return CodeConfiguration
	case errors.Is(err, tdsclient.ErrProtocol), errors.Is(err, tdsclient.ErrRedirected):
		return CodeTargetError
	}
	return CodeUnreachable
}

type sqlServer struct {
	conn     *tdsclient.Conn
	readOnly bool
}

// SQL Server has no read-only transaction: read_only is what the account may do, wherever it may go.
// Each check answers 1 when the account can more than read. What it does not know is more.
const (
	serverReads   = "(permission_name LIKE 'VIEW %' OR permission_name IN ('CONNECT SQL', 'CONNECT ANY DATABASE', 'SELECT ALL USER SECURABLES'))"
	databaseReads = "(permission_name LIKE 'VIEW %' OR permission_name IN ('CONNECT', 'SELECT', 'SHOWPLAN', 'UNMASK'))"

	// A linked server, or one named in the statement, is reached with rights that are not seen here: an
	// account is not even told which it has. The procedures are those that act on the machine, when
	// they were given to everyone.
	checkServer = "SELECT CASE WHEN EXISTS (SELECT 1 FROM sys.fn_my_permissions(NULL, 'SERVER') WHERE NOT " + serverReads + ")\n" +
		"OR EXISTS (SELECT 1 FROM sys.server_permissions WHERE grantee_principal_id IN (SELECT principal_id FROM sys.login_token) AND state IN ('G', 'W')\n" +
		"  AND NOT (state = 'G' AND (class = 100 AND " + serverReads + " OR class = 105 AND permission_name = 'CONNECT')))\n" +
		"OR EXISTS (SELECT 1 FROM sys.server_principals WHERE owning_principal_id IN (SELECT principal_id FROM sys.login_token))\n" +
		"OR EXISTS (SELECT 1 FROM sys.servers WHERE server_id <> 0 AND (is_data_access_enabled = 1 OR is_rpc_out_enabled = 1))\n" +
		"OR NOT EXISTS (SELECT 1 FROM sys.configurations WHERE name = 'Ad Hoc Distributed Queries' AND value_in_use = 0)\n" +
		"OR EXISTS (SELECT 1 FROM (VALUES ('xp_cmdshell'), ('sp_OACreate'), ('sp_OAMethod'), ('xp_regwrite'), ('xp_instance_regwrite'), ('xp_regdeletekey'), ('xp_instance_regdeletekey'),\n" +
		"  ('xp_regdeletevalue'), ('xp_instance_regdeletevalue'), ('xp_regaddmultistring'), ('xp_instance_regaddmultistring'), ('xp_regremovemultistring'), ('xp_instance_regremovemultistring'),\n" +
		"  ('xp_servicecontrol'), ('xp_delete_file'), ('xp_delete_files'), ('xp_copy_file'), ('xp_copy_files'), ('xp_create_subdir'), ('xp_logevent')) AS p (name)\n" +
		"  WHERE HAS_PERMS_BY_NAME('master.sys.' + name, 'OBJECT', 'EXECUTE') = 1)\n" +
		"THEN 1 ELSE 0 END"

	// Everyone may run what comes with the server, which checks its caller; msdb adds its own, that a
	// server gives to everyone or not. The schemas from 16384 are those of the fixed roles: a member
	// owns them, empty.
	checkDatabase = "SELECT CASE WHEN EXISTS (SELECT 1 FROM sys.fn_my_permissions(NULL, 'DATABASE') WHERE NOT " + databaseReads + ")\n" +
		"OR EXISTS (SELECT 1 FROM sys.database_permissions WHERE grantee_principal_id IN (SELECT principal_id FROM sys.user_token) AND state IN ('G', 'W')\n" +
		"  AND NOT (state = 'G' AND (" + databaseReads + " OR permission_name = 'EXECUTE' AND class = 1 AND grantee_principal_id = 0 AND OBJECTPROPERTY(major_id, 'IsMSShipped') = 1\n" +
		"    AND (DB_ID() <> 4 OR OBJECT_NAME(major_id) LIKE 'sp[_]sysdac%' OR OBJECT_NAME(major_id) LIKE 'fn[_]sysdac%' OR OBJECT_NAME(major_id) LIKE 'fn[_]syspolicy%' OR OBJECT_NAME(major_id) LIKE 'sp[_]sysutility%'))))\n" +
		"OR EXISTS (SELECT 1 FROM sys.schemas WHERE principal_id IN (SELECT principal_id FROM sys.user_token) AND schema_id <> 2 AND schema_id NOT BETWEEN 16384 AND 16399)\n" +
		"OR EXISTS (SELECT 1 FROM sys.objects AS o JOIN sys.schemas AS s ON s.schema_id = o.schema_id WHERE COALESCE(o.principal_id, s.principal_id) IN (SELECT principal_id FROM sys.user_token))\n" +
		"OR EXISTS (SELECT 1 FROM sys.database_principals WHERE owning_principal_id IN (SELECT principal_id FROM sys.user_token))\n" +
		"OR EXISTS (SELECT 1 FROM (SELECT principal_id FROM sys.types UNION SELECT principal_id FROM sys.xml_schema_collections UNION SELECT principal_id FROM sys.assemblies\n" +
		"  UNION SELECT principal_id FROM sys.certificates UNION SELECT principal_id FROM sys.symmetric_keys UNION SELECT principal_id FROM sys.asymmetric_keys\n" +
		"  UNION SELECT principal_id FROM sys.services UNION SELECT principal_id FROM sys.service_contracts UNION SELECT principal_id FROM sys.service_message_types\n" +
		"  UNION SELECT principal_id FROM sys.routes UNION SELECT principal_id FROM sys.remote_service_bindings UNION SELECT principal_id FROM sys.fulltext_catalogs) AS o\n" +
		"  WHERE principal_id IN (SELECT principal_id FROM sys.user_token))\n" +
		"THEN 1 ELSE 0 END"

	listDatabases = "SELECT name FROM sys.databases WHERE HAS_DBACCESS(name) = 1"
	maxDatabases  = 1000
)

func (c *sqlServer) checkAccount(ctx context.Context) error {
	unread := func(err error) error {
		return failure(CodeTargetError, fmt.Errorf("the rights of the account could not be read: %w", err))
	}
	tooWide := failure(CodeAccountTooWide, errors.New("the account, or the server for it, can more than read: it is not opened in read_only"))
	only := func(statement string) error {
		r, err := c.conn.Execute(ctx, statement, tdsclient.Limits{Rows: 1, Bytes: 1 << 10, CellBytes: 16})
		if err != nil {
			return unread(err)
		}
		if len(r.Rows) != 1 || len(r.Rows[0]) != 1 || r.Rows[0][0].Text != "0" {
			return tooWide
		}
		return nil
	}
	if err := only(checkServer); err != nil {
		return err
	}
	databases, err := c.conn.Execute(ctx, listDatabases, tdsclient.Limits{Rows: maxDatabases, Bytes: 1 << 20, CellBytes: 1 << 10})
	if err != nil {
		return unread(err)
	}
	if databases.Truncated || len(databases.Rows) == 0 {
		return tooWide
	}
	for _, row := range databases.Rows {
		if _, err := c.conn.Execute(ctx, "USE "+bracketed(row[0].Text), tdsclient.Limits{Rows: 1, Bytes: 1, CellBytes: 1}); err != nil {
			return unread(err)
		}
		if err := only(checkDatabase); err != nil {
			return err
		}
	}
	if err := c.conn.Reset(); err != nil {
		return unread(err)
	}
	return nil
}

func bracketed(name string) string { return "[" + strings.ReplaceAll(name, "]", "]]") + "]" }

// explainFirst asks for the plan of the batch that follows. SQL Server wants the two apart, as its own
// tools write it; the record holds what the person sent.
const (
	explainFirst = explainOn + "\nGO\n"
	explainOn    = "SET SHOWPLAN_ALL ON"
	explainOff   = "SET SHOWPLAN_ALL OFF"
)

// Execute runs a batch. In read_only the connection is then as new: no transaction, lock, temporary
// table nor setting outlives a batch.
func (c *sqlServer) Execute(ctx context.Context, statement string, limits Limits) Answer {
	bounds := tdsclient.Limits{Rows: limits.Rows, Bytes: limits.Bytes, CellBytes: limits.CellBytes, StopWhenFull: c.readOnly}
	batch, explained := strings.CutPrefix(statement, explainFirst)
	if explained && ctx.Err() == nil && batch != "" {
		if err := c.conn.Set(explainOn); err != nil {
			return describeSQLServer(statement, "", nil, err)
		}
	}
	started := time.Now()
	r, err := c.conn.Execute(ctx, batch, bounds)
	answer := describeSQLServer(statement, batch, r, err)
	answer.Took = time.Since(started)
	if !c.conn.Broken() && (explained && c.conn.Set(explainOff) != nil || c.readOnly && c.conn.Reset() != nil) {
		c.conn.Close()
	}
	return answer
}

func describeSQLServer(statement, batch string, r *tdsclient.Result, err error) Answer {
	var server *tdsclient.ServerError
	var answer Answer
	switch {
	case err == nil:
		answer = Answer{State: StateOK, Truncated: r.Truncated, Affected: r.Affected}
		for _, column := range r.Columns {
			answer.Columns = append(answer.Columns, Column{Name: column.Name, Type: column.Type})
		}
		for _, row := range r.Rows {
			cells := make([]Cell, len(row))
			for i, cell := range row {
				cells[i] = Cell{Null: cell.Null, Cut: cell.Cut, Text: cell.Text}
			}
			answer.Rows = append(answer.Rows, cells)
		}
	case errors.As(err, &server):
		answer = Answer{State: StateError, Code: server.Code, Failure: &Failure{Message: server.Message}}
		switch {
		case server.Procedure != "":
			answer.Failure.Detail = fmt.Sprintf("%s, %d", server.Procedure, server.Line)
		case batch != "":
			answer.Failure.Position = utf8.RuneCountInString(statement) - utf8.RuneCountInString(batch) + lineStart(batch, server.Line)
		}
	case errors.Is(err, tdsclient.ErrCancelled):
		answer = Answer{State: StateCancelled}
	case errors.Is(err, tdsclient.ErrStatement) && (errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)):
		return Answer{State: StateRefused, Code: CodeNotSent}
	case errors.Is(err, tdsclient.ErrStatement), errors.Is(err, tdsclient.ErrClosed):
		return Answer{State: StateRefused, Code: codeStatementNotOK}
	default:
		return Answer{State: StateUnknown, Code: codeConnectionLost}
	}
	if r != nil {
		answer.Notices = r.Notices
	}
	return answer
}

// lineStart is where a line of the batch starts, in characters from 1.
func lineStart(batch string, line int) int {
	at := 1
	for ; line > 1; line-- {
		before, after, more := strings.Cut(batch, "\n")
		if !more {
			break
		}
		at += utf8.RuneCountInString(before) + 1
		batch = after
	}
	return at
}

func (c *sqlServer) Transaction() string {
	if c.conn.InTransaction() {
		return TransactionOpen
	}
	return TransactionIdle
}

func (c *sqlServer) Undo() string    { return "IF @@TRANCOUNT > 0 ROLLBACK" }
func (c *sqlServer) Version() string { return c.conn.ServerVersion() }
func (c *sqlServer) Lost() bool      { return c.conn.Broken() }
func (c *sqlServer) Close()          { c.conn.Close() }
