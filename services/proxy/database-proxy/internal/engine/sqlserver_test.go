package engine

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/pkg/targetdial"
	"github.com/openbastion/openbastion/pkg/workbench"
	"github.com/openbastion/openbastion/pkg/workbench/mssqltest"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/tdsclient"
)

var sqlServers []*mssqltest.Server

type withSQLServer struct{ m interface{ Run() int } }

func (w withSQLServer) Run() int { return mssqltest.Main(w.m, &sqlServers) }

func eachSQLServer(t *testing.T, run func(t *testing.T, s *mssqltest.Server)) {
	mssqltest.Each(t, sqlServers, run)
}

func openSQLServer(t testing.TB, s *mssqltest.Server, change func(*proxycore.Fetched)) (Connection, error) {
	t.Helper()
	fetched := proxycore.Fetched{Type: "password", Material: []byte(mssqltest.Secret), TargetHost: s.Addr, TargetUser: "reader", TargetDatabase: mssqltest.Database, DatabaseMode: ReadOnly,
		TLSCertificateSHA256: s.Fingerprint, TargetDomain: mssqltest.ServerName}
	if change != nil {
		change(&fetched)
	}
	cred, err := proxycore.NewCredentialFetcher(vault{fetched}, "database-proxy").Fetch(context.Background(), "scope")
	if err != nil {
		t.Fatal(err)
	}
	return (&SQLServer{Roots: s.Roots, Dial: (&net.Dialer{}).DialContext}).Open(context.Background(), cred)
}

func connectSQLServer(t testing.TB, s *mssqltest.Server, change func(*proxycore.Fetched)) Connection {
	t.Helper()
	c, err := openSQLServer(t, s, change)
	if err != nil {
		t.Fatalf("%v: %v", err, errors.Unwrap(err))
	}
	t.Cleanup(c.Close)
	return c
}

func asWriter(f *proxycore.Fetched) { f.TargetUser, f.DatabaseMode = "app", ReadWrite }

func TestSQLServer_ReadOnlyReads(t *testing.T) {
	eachSQLServer(t, func(t *testing.T, s *mssqltest.Server) {
		s.Shop(t, "CREATE VIEW v AS SELECT a FROM t")
		c := connectSQLServer(t, s, nil)
		for _, statement := range []string{"SELECT a FROM t ORDER BY a", "SELECT a FROM v ORDER BY a", "DECLARE @n int = 1; SELECT a FROM t WHERE a >= @n ORDER BY a", "SELECT a INTO #x FROM t; SELECT a FROM #x ORDER BY a",
			"SELECT a FROM shop.dbo.t ORDER BY a"} {
			if a := c.Execute(context.Background(), statement, limits); a.State != StateOK || len(a.Rows) != 2 || a.Rows[0][0].Text != "1" || a.Columns[0].Type != "int" || a.Affected != 2 {
				t.Errorf("%s: %+v %+v", statement, a, a.Failure)
			}
		}
		// Nothing more is shown: what is left is not waited for.
		began := time.Now()
		if a := c.Execute(context.Background(), "SELECT o.name FROM sys.all_objects AS o; WAITFOR DELAY '00:00:20'", limits); a.State != StateOK || !a.Truncated || time.Since(began) > 10*time.Second {
			t.Fatalf("%+v after %s", a, time.Since(began))
		}
		if a := c.Execute(context.Background(), "EXEC sp_help 't'", limits); a.State != StateOK || !a.Truncated {
			t.Errorf("%+v", a)
		}
		if c.Lost() || c.Transaction() != TransactionIdle || !strings.HasPrefix(c.Version(), "Microsoft SQL Server ") {
			t.Fatalf("lost %t, transaction %s, %s", c.Lost(), c.Transaction(), c.Version())
		}
	})
}

// What the account may do holds the reads; nothing of a batch outlives it.
func TestSQLServer_ReadOnlyWritesNothing(t *testing.T) {
	eachSQLServer(t, func(t *testing.T, s *mssqltest.Server) {
		c := connectSQLServer(t, s, nil)
		for _, statement := range []string{"DELETE FROM t", "INSERT INTO t VALUES (3)", "UPDATE t SET a = 3", "TRUNCATE TABLE t", "DROP TABLE t", "CREATE TABLE u (a int)", "SELECT a INTO u FROM t", "SELECT a INTO tempdb..u FROM t",
			"SELECT 1; DELETE FROM t", "EXEC ('DELETE FROM t')", "EXEC sp_executesql N'DELETE FROM t'", "BEGIN TRY DELETE FROM t END TRY BEGIN CATCH THROW END CATCH", "EXECUTE AS LOGIN = 'sa'; DELETE FROM t", "EXECUTE AS USER = 'dbo'",
			"EXEC xp_cmdshell 'id'", "EXEC sp_configure 'show advanced options', 1; RECONFIGURE", "BACKUP DATABASE shop TO DISK = '/tmp/x'", "ALTER ROLE db_owner ADD MEMBER reader", "GRANT INSERT ON t TO public",
			"USE master; CREATE TABLE u (a int)", "USE msdb; EXEC sp_add_job 'x'", "SELECT * FROM OPENROWSET(BULK '/etc/hosts', SINGLE_CLOB) AS x", "ALTER LOGIN reader WITH PASSWORD = 'other'", "EXEC sp_addlinkedserver 'x'", "SHUTDOWN", "KILL 51"} {
			if a := c.Execute(context.Background(), statement, limits); a.State != StateError || a.Code == "" {
				t.Errorf("%s: %+v", statement, a)
			}
		}
		if got := s.Shop(t, "SELECT CONCAT(COUNT(*), ' ', SUM(a), ' ', (SELECT COUNT(*) FROM sys.tables)) FROM t"); got != "2 3 1" {
			t.Fatal(got)
		}
		// Neither a transaction and its locks, nor a setting, a table nor another database.
		for _, statement := range []string{"BEGIN TRANSACTION; SELECT * FROM t WITH (TABLOCKX, HOLDLOCK)", "SET ROWCOUNT 1", "SET IMPLICIT_TRANSACTIONS ON; SELECT * FROM t", "USE master", "CREATE TABLE ##x (a int)", "SET SHOWPLAN_ALL ON", "SET NOEXEC ON", "SET FMTONLY ON"} {
			if a := c.Execute(context.Background(), statement, limits); a.State != StateOK || c.Transaction() != TransactionIdle {
				t.Errorf("%s: %+v, %s", statement, a, c.Transaction())
			}
			if a := c.Execute(context.Background(), "SELECT a, DB_NAME(), OBJECT_ID('tempdb..##x') FROM t", limits); a.State != StateOK || len(a.Rows) != 2 || a.Rows[0][1].Text != "shop" || !a.Rows[0][2].Null {
				t.Errorf("after %s: %+v %+v", statement, a, a.Failure)
			}
			s.Shop(t, "SET LOCK_TIMEOUT 1000; UPDATE t SET a = a")
		}
	})
}

// Whoever can more than read is not opened in read_only, wherever the right comes from.
func TestSQLServer_AnAccountThatCanMoreIsRefused(t *testing.T) {
	eachSQLServer(t, func(t *testing.T, s *mssqltest.Server) {
		reopen := func() string {
			c, err := openSQLServer(t, s, nil)
			if err == nil {
				c.Close()
				return ""
			}
			var refused *proxycore.ScreenFailure
			if !errors.As(err, &refused) {
				t.Fatal(err)
			}
			return refused.Code
		}
		s.Admin(t, `CREATE DATABASE [ot]]her]
GO
USE [ot]]her]
CREATE USER reader FOR LOGIN reader
CREATE TABLE t (a int)
GO`)
		defer s.Admin(t, "DROP DATABASE [ot]]her]")
		s.Shop(t, `CREATE PROCEDURE p AS DELETE FROM t
GO
CREATE FUNCTION f() RETURNS int AS BEGIN RETURN 1 END
GO
CREATE SCHEMA mine
GO
CREATE TABLE mine.t (a int)
GO
CREATE ROLE writers
CREATE ROLE owners
GO`)
		if got := reopen(); got != "" {
			t.Fatalf("a reader is refused: %s", got)
		}
		for name, c := range map[string][2]string{
			"sysadmin":                    {"ALTER SERVER ROLE sysadmin ADD MEMBER reader", "ALTER SERVER ROLE sysadmin DROP MEMBER reader"},
			"a fixed role of the server":  {"ALTER SERVER ROLE securityadmin ADD MEMBER reader", "ALTER SERVER ROLE securityadmin DROP MEMBER reader"},
			"a right on the server":       {"GRANT ALTER ANY LOGIN TO reader", "REVOKE ALTER ANY LOGIN TO reader"},
			"another login":               {"GRANT IMPERSONATE ON LOGIN::sa TO reader", "REVOKE IMPERSONATE ON LOGIN::sa TO reader"},
			"a role of the server":        {"CREATE SERVER ROLE r AUTHORIZATION reader", "DROP SERVER ROLE r"},
			"a linked server":             {"EXEC sp_addlinkedserver 'far', '', 'MSOLEDBSQL', '127.0.0.1'", "EXEC sp_dropserver 'far', 'droplogins'"},
			"servers named in statements": {"EXEC sp_configure 'show advanced options', 1; RECONFIGURE; EXEC sp_configure 'Ad Hoc Distributed Queries', 1; RECONFIGURE", "EXEC sp_configure 'Ad Hoc Distributed Queries', 0; RECONFIGURE"},
			"commands of the system":      {"GRANT EXECUTE ON xp_cmdshell TO public", "REVOKE EXECUTE ON xp_cmdshell TO public"},
			"a procedure of the server":   {"CREATE USER reader FOR LOGIN reader; GRANT EXECUTE ON sp_who TO reader", "DROP USER reader"},
			"jobs for everyone":           {"USE msdb; GRANT EXECUTE ON sp_add_job TO public", "USE msdb; REVOKE EXECUTE ON sp_add_job TO public"},
			"jobs":                        {"USE msdb; CREATE USER reader FOR LOGIN reader; ALTER ROLE SQLAgentUserRole ADD MEMBER reader", "USE msdb; DROP USER reader"},
			"db_owner":                    {"USE shop; ALTER ROLE db_owner ADD MEMBER reader", "USE shop; ALTER ROLE db_owner DROP MEMBER reader"},
			"db_datawriter":               {"USE shop; ALTER ROLE db_datawriter ADD MEMBER reader", "USE shop; ALTER ROLE db_datawriter DROP MEMBER reader"},
			"db_ddladmin":                 {"USE shop; ALTER ROLE db_ddladmin ADD MEMBER reader", "USE shop; ALTER ROLE db_ddladmin DROP MEMBER reader"},
			"db_backupoperator":           {"USE shop; ALTER ROLE db_backupoperator ADD MEMBER reader", "USE shop; ALTER ROLE db_backupoperator DROP MEMBER reader"},
			"a table":                     {"USE shop; GRANT UPDATE ON t TO reader", "USE shop; REVOKE UPDATE ON t TO reader"},
			"a column":                    {"USE shop; GRANT UPDATE ON t (a) TO reader", "USE shop; REVOKE UPDATE ON t (a) TO reader"},
			"a schema":                    {"USE shop; GRANT DELETE ON SCHEMA::mine TO reader", "USE shop; REVOKE DELETE ON SCHEMA::mine TO reader"},
			"a right given by a role":     {"USE shop; GRANT INSERT ON t TO writers; ALTER ROLE writers ADD MEMBER reader", "USE shop; ALTER ROLE writers DROP MEMBER reader; REVOKE INSERT ON t TO writers"},
			"a right of everyone":         {"USE shop; GRANT INSERT ON t TO public", "USE shop; REVOKE INSERT ON t TO public"},
			"a procedure":                 {"USE shop; GRANT EXECUTE ON p TO reader", "USE shop; REVOKE EXECUTE ON p TO reader"},
			"a procedure of everyone":     {"USE shop; GRANT EXECUTE ON p TO public", "USE shop; REVOKE EXECUTE ON p TO public"},
			"a function":                  {"USE shop; GRANT EXECUTE ON f TO reader", "USE shop; REVOKE EXECUTE ON f TO reader"},
			"a read it may give":          {"USE shop; GRANT SELECT ON t TO reader WITH GRANT OPTION", "USE shop; REVOKE SELECT ON t TO reader CASCADE"},
			"another user":                {"USE shop; GRANT IMPERSONATE ON USER::app TO reader", "USE shop; REVOKE IMPERSONATE ON USER::app TO reader"},
			"a schema it owns":            {"USE shop; ALTER AUTHORIZATION ON SCHEMA::mine TO reader", "USE shop; ALTER AUTHORIZATION ON SCHEMA::mine TO dbo"},
			"an empty schema it owns":     {"USE shop; EXEC ('CREATE SCHEMA hollow AUTHORIZATION reader')", "USE shop; DROP SCHEMA hollow"},
			"a table it owns":             {"USE shop; ALTER AUTHORIZATION ON OBJECT::t TO reader", "USE shop; ALTER AUTHORIZATION ON OBJECT::t TO SCHEMA OWNER"},
			"a table of a fixed role":     {"USE shop; EXEC ('CREATE TABLE db_datareader.x (a int)')", "USE shop; DROP TABLE db_datareader.x"},
			"a role it owns":              {"USE shop; ALTER AUTHORIZATION ON ROLE::writers TO reader", "USE shop; ALTER AUTHORIZATION ON ROLE::writers TO dbo"},
			"a service it owns":           {"USE shop; CREATE QUEUE q; CREATE SERVICE sv AUTHORIZATION reader ON QUEUE q", "USE shop; DROP SERVICE sv; DROP QUEUE q"},
			"a type it owns":              {"USE shop; CREATE TYPE ty FROM int; ALTER AUTHORIZATION ON TYPE::ty TO reader", "USE shop; DROP TYPE ty"},
			"an XML schema it owns":       {"USE shop; CREATE XML SCHEMA COLLECTION x AS '<schema xmlns=\"http://www.w3.org/2001/XMLSchema\"/>'; ALTER AUTHORIZATION ON XML SCHEMA COLLECTION::x TO reader", "USE shop; DROP XML SCHEMA COLLECTION x"},
			"a certificate it owns":       {"USE shop; CREATE CERTIFICATE ce AUTHORIZATION reader ENCRYPTION BY PASSWORD = 'Certificate-1' WITH SUBJECT = 'ce'", "USE shop; DROP CERTIFICATE ce"},
			"a key it owns":               {"USE shop; CREATE SYMMETRIC KEY k AUTHORIZATION reader WITH ALGORITHM = AES_256 ENCRYPTION BY PASSWORD = 'Symmetric-1'", "USE shop; DROP SYMMETRIC KEY k"},
			"a pair of keys it owns":      {"USE shop; CREATE ASYMMETRIC KEY ak AUTHORIZATION reader WITH ALGORITHM = RSA_2048 ENCRYPTION BY PASSWORD = 'Asymmetric-1'", "USE shop; DROP ASYMMETRIC KEY ak"},
			"a kind of message it owns":   {"USE shop; CREATE MESSAGE TYPE mt AUTHORIZATION reader", "USE shop; DROP MESSAGE TYPE mt"},
			"a contract it owns":          {"USE shop; CREATE CONTRACT co AUTHORIZATION reader ([DEFAULT] SENT BY ANY)", "USE shop; DROP CONTRACT co"},
			"a route it owns":             {"USE shop; CREATE ROUTE ro AUTHORIZATION reader WITH ADDRESS = 'LOCAL'", "USE shop; DROP ROUTE ro"},
			"another database":            {"USE [ot]]her]; GRANT INSERT ON t TO reader", "USE [ot]]her]; REVOKE INSERT ON t TO reader"},
			"everyone in tempdb":          {"USE tempdb; GRANT CREATE TABLE TO public", "USE tempdb; REVOKE CREATE TABLE TO public"},
		} {
			s.Admin(t, c[0])
			if got := reopen(); got != CodeAccountTooWide {
				t.Errorf("%s: %q", name, got)
			}
			s.Admin(t, c[1])
		}
		if got := reopen(); got != "" {
			t.Fatalf("a reader is refused: %s", got)
		}
		// These only read.
		s.Admin(t, "GRANT VIEW SERVER STATE, VIEW ANY DEFINITION, CONNECT ANY DATABASE, SELECT ALL USER SECURABLES TO reader; USE shop; GRANT SHOWPLAN, VIEW DEFINITION TO reader; GRANT SELECT ON mine.t TO reader; DENY SELECT ON t TO reader")
		if got := reopen(); got != "" {
			t.Fatalf("a reader is refused: %s", got)
		}
		// Looking at every database leaves it in its own.
		c, err := openSQLServer(t, s, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		if a := c.Execute(context.Background(), "SELECT DB_NAME()", Limits{Rows: 1, Bytes: 1000, CellBytes: 1000}); a.State != StateOK || a.Rows[0][0].Text != "shop" {
			t.Fatalf("%+v", a)
		}
	})
}

func TestSQLServer_ReadWrite(t *testing.T) {
	eachSQLServer(t, func(t *testing.T, s *mssqltest.Server) {
		c := connectSQLServer(t, s, asWriter)
		run := func(statement string) Answer { return c.Execute(context.Background(), statement, limits) }
		if a := run("BEGIN TRANSACTION"); a.State != StateOK || c.Transaction() != TransactionOpen {
			t.Fatalf("%+v %s", a, c.Transaction())
		}
		if a := run("DELETE FROM t"); a.State != StateOK || a.Affected != 2 {
			t.Fatalf("%+v", a)
		}
		if a := run(c.Undo()); a.State != StateOK || c.Transaction() != TransactionIdle || s.Shop(t, "SELECT COUNT(*) FROM t") != "2" {
			t.Fatalf("%+v %s", a, c.Transaction())
		}
		if a := run(c.Undo()); a.State != StateOK {
			t.Fatalf("%+v", a)
		}
		// Where the batch was wrong, in characters.
		a := run("PRINT N'é𝄞'\nSELECT 1\nSELECT * FROM nowhere")
		if a.State != StateError || a.Code != "208" || a.Failure.Message == "" || a.Failure.Position != 22 {
			t.Fatalf("%+v %+v", a, a.Failure)
		}
		run("CREATE PROCEDURE q AS\nSELECT 1/0")
		if a := run("EXEC q"); a.State != StateError || a.Failure.Position != 0 || a.Failure.Detail != "q, 2" {
			t.Fatalf("%+v %+v", a, a.Failure)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		defer cancel()
		if a := c.Execute(ctx, "INSERT INTO t VALUES (7); WAITFOR DELAY '00:00:20'", limits); a.State != StateCancelled || c.Lost() {
			t.Fatalf("%+v", a)
		}
		if a := c.Execute(ctx, "SELECT 1", limits); a.State != StateRefused || a.Code != CodeNotSent {
			t.Fatalf("%+v", a)
		}
	})
}

func TestSQLServer_APlanRunsNothing(t *testing.T) {
	eachSQLServer(t, func(t *testing.T, s *mssqltest.Server) {
		w := connectSQLServer(t, s, asWriter)
		a := w.Execute(context.Background(), explainFirst+"DELETE FROM t", limits)
		if a.State != StateOK || a.Columns[0].Name != "StmtText" || len(a.Rows) < 2 || s.Shop(t, "SELECT COUNT(*) FROM t") != "2" {
			t.Fatalf("%+v %+v", a, a.Failure)
		}
		if a := w.Execute(context.Background(), explainFirst+"SELECT 1\nSELECT FROM", limits); a.State != StateError || a.Failure.Position != len(explainFirst)+10 {
			t.Fatalf("%+v %+v", a, a.Failure)
		}
		if a := w.Execute(context.Background(), "SELECT a FROM t", limits); a.State != StateOK || a.Columns[0].Name != "a" {
			t.Fatalf("the next batch is explained too: %+v", a)
		}
		c := connectSQLServer(t, s, nil)
		if a := c.Execute(context.Background(), explainFirst+"SELECT a FROM t", limits); a.State != StateError || a.Code != "262" {
			t.Fatalf("without SHOWPLAN: %+v", a)
		}
		s.Shop(t, "GRANT SHOWPLAN TO reader")
		if a := c.Execute(context.Background(), explainFirst+"SELECT a FROM t", limits); a.State != StateOK || a.Columns[0].Name != "StmtText" {
			t.Fatalf("%+v %+v", a, a.Failure)
		}
	})
}

func TestSQLServer_Explorer(t *testing.T) {
	eachSQLServer(t, func(t *testing.T, s *mssqltest.Server) {
		s.Shop(t, `CREATE SCHEMA [it's]
GO
CREATE TABLE [it's].[a]]b] ([id] int IDENTITY CONSTRAINT pk PRIMARY KEY, [x]]y, z] nvarchar(20) NOT NULL CONSTRAINT df DEFAULT N'é', c AS id * 2, d decimal(9,3), m varchar(max), w datetime2(3),
	CONSTRAINT u UNIQUE ([x]]y, z], d), CONSTRAINT k CHECK (d > 0))
CREATE TABLE child (a int NOT NULL, b int NOT NULL, parent int CONSTRAINT fk REFERENCES [it's].[a]]b] (id), CONSTRAINT two PRIMARY KEY (b, a))
CREATE INDEX i ON child (parent) INCLUDE (a) WHERE parent IS NOT NULL
EXEC sp_addextendedproperty 'MS_Description', N'its rows', 'SCHEMA', 'it''s', 'TABLE', 'a]b'
EXEC sp_addextendedproperty 'MS_Description', N'its key', 'SCHEMA', 'it''s', 'TABLE', 'a]b', 'COLUMN', 'id'
INSERT INTO [it's].[a]]b] (d) VALUES (1)
GO
CREATE VIEW [it's].v AS SELECT 1 AS one
GO
GRANT VIEW DEFINITION TO reader
GO`)
		c := connectSQLServer(t, s, nil)
		read := func(what, schema, relation string) string {
			t.Helper()
			statement := c.Explore(workbench.Request{What: what, Schema: schema, Relation: relation})
			if !strings.HasPrefix(statement, explorerTag) {
				t.Fatal(statement)
			}
			a := c.Execute(context.Background(), statement, limits)
			if a.State != StateOK || a.Truncated {
				t.Fatalf("%s: %+v %+v", what, a, a.Failure)
			}
			var lines []string
			for _, row := range a.Rows {
				var cells []string
				for i, cell := range row {
					if !cell.Null {
						cells = append(cells, a.Columns[i].Name+"="+cell.Text)
					}
				}
				lines = append(lines, strings.Join(cells, " | "))
			}
			return strings.Join(lines, "\n")
		}
		for name, c := range map[string][2]string{
			"schemas":   {read("schemas", "", ""), "schema=dbo\nschema=it's\nschema=INFORMATION_SCHEMA\nschema=sys"},
			"relations": {read("relations", "it's", ""), "name=a]b | kind=table | estimated_rows=1 | comment=its rows\nname=v | kind=view"},
			"columns": {read("columns", "it's", "a]b"), "name=id | type=int | not_null=yes | extra=identity | comment=its key\nname=x]y, z | type=nvarchar(20) | not_null=yes | default=(N'é')\n" +
				"name=c | type=int | not_null=no | extra=computed ([id]*(2))\nname=d | type=decimal(9,3) | not_null=no\nname=m | type=varchar(max) | not_null=no\nname=w | type=datetime2(3) | not_null=no"},
			"indexes":     {read("indexes", "dbo", "child"), "name=two | primary_key=yes | unique=yes | definition=CLUSTERED ([b], [a])\nname=i | primary_key=no | unique=no | definition=NONCLUSTERED ([parent]) WHERE ([parent] IS NOT NULL)"},
			"constraints": {read("constraints", "it's", "a]b"), "name=pk | definition=PRIMARY KEY ([id]) | rank=0\nname=u | definition=UNIQUE ([x]]y, z], [d]) | rank=1\nname=k | definition=CHECK ([d]>(0)) | rank=3"},
			"keys":        {read("constraints", "dbo", "child"), "name=two | definition=PRIMARY KEY ([b], [a]) | rank=0\nname=fk | definition=FOREIGN KEY ([parent]) REFERENCES [it's].[a]]b] ([id]) | rank=2"},
		} {
			if c[0] != c[1] {
				t.Errorf("%s:\n%s\nwant\n%s", name, c[0], c[1])
			}
		}
		if c.Explore(workbench.Request{What: "keys"}) != "" {
			t.Error("keys are read")
		}
	})
}

func TestSQLServer_WhatDoesNotOpen(t *testing.T) {
	eachSQLServer(t, func(t *testing.T, s *mssqltest.Server) {
		for want, change := range map[string]func(*proxycore.Fetched){
			CodeAuthFailed:    func(f *proxycore.Fetched) { f.Material = []byte("wrong") },
			CodePinMismatch:   func(f *proxycore.Fetched) { f.TLSCertificateSHA256 = strings.Repeat("ab", 32) },
			CodeConfiguration: func(f *proxycore.Fetched) { f.TLSCertificateSHA256 = "" },
			CodeUnreachable:   func(f *proxycore.Fetched) { f.TargetHost = "127.0.0.1:1" },
		} {
			_, err := openSQLServer(t, s, change)
			var refused *proxycore.ScreenFailure
			if !errors.As(err, &refused) || refused.Code != want {
				t.Errorf("%s: %v", want, err)
			}
		}
		if _, err := openSQLServer(t, s, func(f *proxycore.Fetched) { f.Type = "ssh_key" }); err == nil {
			t.Error("opened with a key")
		}
		_, err := (&SQLServer{Roots: s.Roots, Dial: (&targetdial.Dialer{}).DialContext}).Open(context.Background(), nil)
		if err == nil {
			t.Error("opened without a credential")
		}
	})
}

func TestSQLServer_WhatARefusalSays(t *testing.T) {
	for err, code := range map[error]string{targetdial.ErrRefused: CodeAddressRefused, tdsclient.ErrTLSRequired: CodeTLSRequired, tdsclient.ErrTLSVerification: CodePinMismatch, tdsclient.ErrAuthFailed: CodeAuthFailed,
		tdsclient.ErrAuthMethod: CodeAuthMethod, tdsclient.ErrConfiguration: CodeConfiguration, tdsclient.ErrProtocol: CodeTargetError, tdsclient.ErrRedirected: CodeTargetError, tdsclient.ErrUnreachable: CodeUnreachable} {
		if got := sqlServerOpenCode(err); got != code {
			t.Errorf("%v: %s", err, got)
		}
	}
}

// A result that is too large says whether everything had run by then.
func TestNativeSQLServer_ALargeResultSaysWhatRan(t *testing.T) {
	eachSQLServer(t, func(t *testing.T, s *mssqltest.Server) {
		c := &NativeSQLServer{c: connectSQLServer(t, s, asWriter).(*sqlServer)}
		const large = "SELECT REPLICATE(CAST('a' AS varchar(max)), "
		for statement, want := range map[string]string{large + "9000)": StateOK, large + "90000); WAITFOR DELAY '00:00:20'": StateCancelled} {
			a, reply := c.Run(t.Context(), tdsclient.Batch(statement), SQLServerRun{Room: 4096})
			if a.State != want || a.Code != codeResultTooLarge || reply.Tokens != nil || strings.Contains(SQLServerRefusal(a, false).Message, "stopped") != (want == StateCancelled) {
				t.Errorf("%s: %+v %+v", statement, a, reply)
			}
		}
	})
}
