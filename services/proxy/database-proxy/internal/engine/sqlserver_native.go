package engine

import (
	"context"
	"errors"
	"time"

	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/tdsclient"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/tdswire"
)

// NativeSQLServer is a connection that a client of SQL Server drives (ADR-0237 j). What the client
// prepares is kept here, and sent whole each time it runs: the target is never asked to run a number,
// which another text could have taken.
type NativeSQLServer struct {
	c        *sqlServer
	prepared map[int32]nativeSQLServerStatement
	texts    int
	last     int32
}

type nativeSQLServerStatement struct{ text, declared string }

// OpenNative is Open, for a native client, which chooses its language and the settings it starts with.
func (e *SQLServer) OpenNative(ctx context.Context, cred *proxycore.Credential, language string, bare bool) (*NativeSQLServer, error) {
	c, err := e.open(ctx, cred, language, bare)
	if err != nil {
		return nil, err
	}
	return &NativeSQLServer{c: c, prepared: map[int32]nativeSQLServerStatement{}}, nil
}

// Greeting is what the target said as it was opened, and where its last DONE starts.
func (n *NativeSQLServer) Greeting(version uint32) ([]byte, int) {
	g := n.c.conn.Greeting(version)
	return g.Tokens, g.Final()
}

// SQLServerReply is what a client may be given of an answer: all of it, or no more than Changes.
type SQLServerReply struct {
	Tokens  []byte
	Final   int
	Changes []byte
}

// SQLServerRun is how the answer is told to a client whose call was not the target's: Shift is what it
// counts more in its parameters, and First what it is given before the values that the target returns.
type SQLServerRun struct {
	Shift int
	First []byte
	Room  int
}

// Run runs a request. In read_only no transaction outlives it, and the client is never told of one; its
// settings last, without which no driver works.
func (n *NativeSQLServer) Run(ctx context.Context, q tdsclient.Request, as SQLServerRun) (Answer, SQLServerReply) {
	started := time.Now()
	r, err := n.c.conn.Relay(ctx, q, as.Room, tdsclient.Hide(n.c.readOnly))
	answer := Answer{State: StateOK}
	switch {
	case r != nil && r.TooLong && r.Ran:
		answer = Answer{State: StateOK, Code: codeResultTooLarge}
	case r != nil && r.TooLong:
		answer = Answer{State: StateCancelled, Code: codeResultTooLarge}
	case err != nil:
		answer = describeSQLServer("", "", nil, err)
	}
	answer.Took = time.Since(started)
	var reply SQLServerReply
	if r != nil {
		answer.Affected = r.Affected
		reply.Changes = r.Changes
		if !r.TooLong && !errors.Is(err, tdsclient.ErrCancelled) {
			r.Shift(as.Shift)
			r.Return(as.First)
			reply.Tokens, reply.Final = r.Tokens, r.Final()
		}
	}
	if n.c.readOnly {
		n.undo()
	}
	return answer, reply
}

// undo ends the transaction of a read-only statement, whatever the settings of the client are.
func (n *NativeSQLServer) undo() {
	if n.c.conn.Broken() || !n.c.conn.InTransaction() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), undoTime)
	defer cancel()
	if _, err := n.c.conn.Relay(ctx, tdsclient.RollBack(), nativeRoom, false); err != nil || n.c.conn.InTransaction() {
		n.c.conn.Close()
	}
}

const undoTime = 5 * time.Second

// Prepare keeps a text for later. The target hears nothing of it.
func (n *NativeSQLServer) Prepare(text, declared string) (int32, error) {
	size := len(text) + len(declared)
	if len(n.prepared) >= maxNativeStatements || n.texts+size > maxNativeTexts {
		return 0, &tdswire.Error{Number: tdswire.NumberBastion, Message: "too many prepared statements on this connection"}
	}
	n.last++
	n.prepared[n.last] = nativeSQLServerStatement{text, declared}
	n.texts += size
	return n.last, nil
}

// Prepared is what a number runs.
func (n *NativeSQLServer) Prepared(handle int32) (text, declared string, ok bool) {
	s, ok := n.prepared[handle]
	return s.text, s.declared, ok
}

// Forget forgets a text.
func (n *NativeSQLServer) Forget(handle int32) {
	s := n.prepared[handle]
	n.texts -= len(s.text) + len(s.declared)
	delete(n.prepared, handle)
}

// Reset gives the client a connection as it was opened. A transaction that it left is the caller's to end
// first, unless keeping says that it stays.
func (n *NativeSQLServer) Reset(keeping bool) error {
	clear(n.prepared)
	n.texts = 0
	if keeping {
		return n.c.conn.ResetKeeping()
	}
	return n.c.conn.Reset()
}

func (n *NativeSQLServer) ReadOnly() bool      { return n.c.readOnly }
func (n *NativeSQLServer) Transaction() string { return n.c.Transaction() }
func (n *NativeSQLServer) Lost() bool          { return n.c.Lost() }
func (n *NativeSQLServer) Close()              { n.c.Close() }

// SQLServerRefusal is what a client is told of a request for which it is given no answer of the target.
func SQLServerRefusal(a Answer, late bool) *tdswire.Error {
	said := "the statement did not run (" + a.Code + ")"
	switch {
	case a.Code == codeResultTooLarge && a.State == StateOK:
		said = "the statement ran, and its result is larger than what the bastion returns: ask for fewer rows"
	case a.Code == codeResultTooLarge:
		said = "the statement was stopped: its result is larger than what the bastion returns, ask for fewer rows"
	case late:
		said = "the statement was stopped: it ran for longer than the bastion allows"
	case a.State == StateCancelled:
		said = "the statement was stopped"
	}
	return &tdswire.Error{Number: tdswire.NumberBastion, Message: said}
}
