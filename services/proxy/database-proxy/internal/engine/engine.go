// Package engine opens the databases the proxy serves (ADR-0237) and runs what it is given on them.
// What may be asked, and the recording of it, are its caller's.
package engine

import (
	"context"
	"time"

	"github.com/openbastion/openbastion/pkg/agentlink"
	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/pkg/targetdial"
	"github.com/openbastion/openbastion/pkg/workbench"
)

// The modes of an account, as the Vault names them.
const (
	ReadOnly  = "read_only"
	ReadWrite = "read_write"
)

// How a statement ended: the words of the Command Recorder.
const (
	StateOK        = "ok"
	StateError     = "error"
	StateCancelled = "cancelled"
	StateRefused   = "refused"
	StateUnknown   = "unknown"
)

// The state of a transaction.
const (
	TransactionIdle   = "idle"
	TransactionOpen   = "open"
	TransactionFailed = "failed"
)

// Limits bound what is kept of a result.
type Limits struct {
	Rows      int
	Bytes     int
	CellBytes int
}

// Column, Cell and Failure are what the operator is shown.
type Column struct {
	Name string
	Type string
}

type Cell struct {
	Null bool
	Cut  bool
	Text string
	// Quoted says that Text is what is not text, written as an argument of a command.
	Quoted bool
}

// Failure is what the database said of a statement it refused. It may quote data: only the code is
// recorded.
type Failure struct {
	Message  string
	Detail   string
	Hint     string
	Position int
}

// Answer is how one statement ended.
type Answer struct {
	State     string
	Code      string
	Failure   *Failure
	Columns   []Column
	Rows      [][]Cell
	Truncated bool
	Tag       string
	Affected  int64
	Notices   []string
	// Next is where a scan goes on, or "" when it is over.
	Next string
	Took time.Duration
}

// Connection runs one statement at a time.
type Connection interface {
	// Execute always answers. When ctx ends, the statement is asked to stop.
	Execute(ctx context.Context, statement string, limits Limits) Answer
	Transaction() string
	// Undo is the statement that undoes an open transaction.
	Undo() string
	// Explore is the statement that reads what the explorer asks, or "" for what the target does not have.
	Explore(request workbench.Request) string
	Version() string
	// Lost says that nothing more can be run.
	Lost() bool
	Close()
}

// Engine opens a connection to the target of a credential. Its errors are *proxycore.ScreenFailure,
// whose code the operator may be told. It does not keep the secret.
type Engine interface {
	Open(ctx context.Context, cred *proxycore.Credential) (Connection, error)
}

// reach is how the target of cred is connected to, and how long its opening may take.
func reach(cred *proxycore.Credential, direct agentlink.DialFunc, sites agentlink.SiteDialer, timeout time.Duration) (agentlink.DialFunc, time.Duration) {
	if timeout <= 0 {
		timeout = targetdial.DefaultTimeout
	}
	if cred.Site != "" {
		timeout = max(timeout, agentlink.ConnectTimeout)
	}
	return agentlink.Through(direct, sites, agentlink.TunnelRequest{Site: cred.Site, SessionID: cred.SessionID, ActorID: cred.ActorID, AccountID: cred.AccountID}), timeout
}
