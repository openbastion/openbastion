package engine

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/openbastion/openbastion/pkg/agentlink"
	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/pkg/targetdial"
	"github.com/openbastion/openbastion/pkg/tlspin"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/mysqlclient"
)

// MySQL opens MySQL and MariaDB targets.
type MySQL struct {
	// Roots are the authorities a target's certificate may come from; it must be the pinned one too.
	Roots   *x509.CertPool
	Dial    agentlink.DialFunc
	Sites   agentlink.SiteDialer // the targets of remote sites (ADR-0250); nil: none is opened
	Timeout time.Duration
}

func (e *MySQL) Open(ctx context.Context, cred *proxycore.Credential) (Connection, error) {
	c, err := e.open(ctx, cred, false)
	if err != nil {
		return nil, err
	}
	return c, nil
}

func (e *MySQL) open(ctx context.Context, cred *proxycore.Credential, foundRows bool) (*mySQL, error) {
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
	conn, err := mysqlclient.Open(ctx, mysqlclient.Config{Address: cred.TargetHost, User: cred.TargetUser, Database: cred.TargetDatabase, TLS: config, Dial: dial, FoundRows: foundRows}, cred.Material())
	if err != nil {
		return nil, failure(mysqlOpenCode(err), err)
	}
	c := &mySQL{conn: conn, readOnly: cred.DatabaseMode == ReadOnly}
	if c.readOnly {
		if err := c.checkAccount(ctx); err != nil {
			conn.Close()
			return nil, err
		}
	}
	return c, nil
}

func mysqlOpenCode(err error) string {
	var server *mysqlclient.ServerError
	switch {
	case errors.Is(err, targetdial.ErrRefused):
		return CodeAddressRefused
	case errors.Is(err, agentlink.ErrSiteUnreachable):
		return CodeSiteUnreachable
	case errors.Is(err, mysqlclient.ErrTLSRequired):
		return CodeTLSRequired
	case errors.Is(err, mysqlclient.ErrTLSVerification):
		return CodePinMismatch
	case errors.Is(err, mysqlclient.ErrAuthFailed):
		return CodeAuthFailed
	case errors.Is(err, mysqlclient.ErrAuthMethod):
		return CodeAuthMethod
	case errors.Is(err, mysqlclient.ErrConfiguration):
		return CodeConfiguration
	case errors.As(err, &server), errors.Is(err, mysqlclient.ErrProtocol):
		return CodeTargetError
	}
	return CodeUnreachable
}

type mySQL struct {
	conn     *mysqlclient.Conn
	readOnly bool
	// blocks: the target takes a block of statements as one, which may leave the transaction it is in.
	blocks bool
}

// reads are all an account may hold to be opened in read_only. FILE writes a file of the server from a
// read-only transaction, EXECUTE runs what is not known here, SET and its like change the server.
var reads = []string{"USAGE", "SELECT", "SHOW VIEW", "SHOW DATABASES"}

const maxGrants = 1000

func (c *mySQL) checkAccount(ctx context.Context) error {
	r, err := c.conn.Execute(ctx, "SHOW GRANTS", mysqlclient.Limits{Rows: maxGrants, Bytes: 4 << 20, CellBytes: 256 << 10})
	if err != nil {
		return failure(CodeTargetError, fmt.Errorf("the rights of the account could not be read: %w", err))
	}
	tooWide := failure(CodeAccountTooWide, errors.New("the account holds more than reads: it is not opened in read_only"))
	if r.Truncated || len(r.Rows) == 0 {
		return tooWide
	}
	for _, row := range r.Rows {
		if len(row) != 1 || row[0].Cut || !onlyReads(row[0].Text) {
			return tooWide
		}
	}
	if c.blocks, err = c.conn.RunsBlocks(); err == nil {
		err = c.conn.Reset()
	}
	if err != nil {
		return failure(CodeTargetError, fmt.Errorf("the target did not say what it takes as one statement: %w", err))
	}
	return nil
}

// onlyReads says whether a line of SHOW GRANTS gives reads alone. A line it does not follow, a role, a
// proxy or the right to give rights does not.
func onlyReads(grant string) bool {
	rest, ok := strings.CutPrefix(grant, "GRANT ")
	if !ok {
		return false
	}
	bare, ok := unquoted(rest)
	if !ok {
		return false
	}
	privileges, holder, ok := strings.Cut(bare, " ON ")
	if !ok || strings.Contains(holder, "GRANT OPTION") {
		return false
	}
	for depth := 0; ; { // the columns of a privilege: SELECT (``, ``)
		open := strings.IndexByte(privileges, '(')
		if open < 0 {
			break
		}
		end := strings.IndexByte(privileges[open:], ')')
		if depth++; end < 0 || depth > maxGrants {
			return false
		}
		privileges = strings.TrimSuffix(privileges[:open], " ") + privileges[open+end+1:]
	}
	for privilege := range strings.SplitSeq(privileges, ", ") {
		if !slices.Contains(reads, privilege) {
			return false
		}
	}
	return true
}

// unquoted leaves names and texts out of s, so that a word inside them says nothing.
func unquoted(s string) (string, bool) {
	var out strings.Builder
	var quote byte
	for i := 0; i < len(s); i++ {
		switch b := s[i]; {
		case quote == 0 && (b == '`' || b == '"' || b == '\''):
			quote = b
		case quote == 0:
			out.WriteByte(b)
		case b == quote:
			quote = 0 // a doubled one opens again at once
		case b == '\\' && quote == '\'':
			return "", false
		}
	}
	return out.String(), quote == 0
}

var beginReadOnly = []string{"SET SESSION TRANSACTION READ ONLY", "START TRANSACTION READ ONLY"}

var housekeepingLimits = mysqlclient.Limits{Rows: 1, Bytes: 1024, CellBytes: 64}

// Execute runs, in read_only, a statement in a transaction of its own that cannot write; the session is
// then reset. Where a block could end that transaction and write after it, only what the target says
// returns rows runs. The default of the session is for what ends that transaction by itself, as CHECK
// TABLE does.
func (c *mySQL) Execute(ctx context.Context, statement string, limits Limits) Answer {
	run := c.conn.Execute
	if c.readOnly {
		if c.blocks {
			run = c.conn.ExecuteRead
		}
		defer c.undo()
		for _, begin := range beginReadOnly {
			if _, err := c.conn.Execute(ctx, begin, housekeepingLimits); err != nil || c.conn.Broken() {
				if c.conn.Broken() {
					return Answer{State: StateRefused, Code: codeConnectionLost}
				}
				return Answer{State: StateRefused, Code: CodeNotSent}
			}
		}
	}
	started := time.Now()
	r, err := run(ctx, statement, mysqlclient.Limits(limits))
	answer := describeMySQL(ctx, r, err)
	answer.Took = time.Since(started)
	return answer
}

func (c *mySQL) undo() {
	if !c.conn.Broken() && (c.conn.Reset() != nil || c.conn.InTransaction()) {
		c.conn.Close()
	}
}

func describeMySQL(ctx context.Context, r *mysqlclient.Result, err error) Answer {
	var server *mysqlclient.ServerError
	switch {
	case err == nil:
		answer := Answer{State: StateOK, Truncated: r.Truncated, Tag: r.Tag, Affected: r.Affected, Notices: r.Notices}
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
		return answer
	case errors.As(err, &server):
		answer := Answer{State: StateError, Code: server.Code, Failure: &Failure{Message: server.Message}}
		if server.Code == mysqlclient.Interrupted && ctx.Err() != nil {
			answer.State = StateCancelled
		}
		return answer
	case errors.Is(err, mysqlclient.ErrNotARead):
		return Answer{State: StateRefused, Code: codeNotARead}
	case errors.Is(err, mysqlclient.ErrStatement) && ctx.Err() != nil:
		return Answer{State: StateRefused, Code: CodeNotSent}
	case errors.Is(err, mysqlclient.ErrStatement), errors.Is(err, mysqlclient.ErrClosed):
		return Answer{State: StateRefused, Code: codeStatementNotOK}
	}
	return Answer{State: StateUnknown, Code: codeConnectionLost}
}

func (c *mySQL) Transaction() string {
	if c.conn.InTransaction() {
		return TransactionOpen
	}
	return TransactionIdle
}

func (c *mySQL) Undo() string    { return "ROLLBACK" }
func (c *mySQL) Version() string { return c.conn.ServerVersion() }
func (c *mySQL) Lost() bool      { return c.conn.Broken() }
func (c *mySQL) Close()          { c.conn.Close() }
