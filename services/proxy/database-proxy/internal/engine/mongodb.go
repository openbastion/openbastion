package engine

import (
	"context"
	"crypto/x509"
	"errors"
	"slices"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/openbastion/openbastion/pkg/agentlink"
	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/pkg/targetdial"
	"github.com/openbastion/openbastion/pkg/tlspin"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/mongoclient"
)

// MongoDB opens MongoDB targets, one member each: none of those it announces is ever connected to.
type MongoDB struct {
	// Roots are the authorities a target's certificate may come from; it must be the pinned one too.
	Roots   *x509.CertPool
	Dial    agentlink.DialFunc
	Sites   agentlink.SiteDialer // the targets of remote sites (ADR-0250); nil: none is opened
	Timeout time.Duration
}

func (e *MongoDB) Open(ctx context.Context, cred *proxycore.Credential) (Connection, error) {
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
	conn, err := mongoclient.Open(ctx, mongoclient.Config{Address: cred.TargetHost, User: cred.TargetUser, Database: cred.TargetDatabase, TLS: config, Dial: dial}, cred.Material())
	if err != nil {
		return nil, failure(mongoOpenCode(err), err)
	}
	return &mongoDB{conn: conn, readOnly: cred.DatabaseMode == ReadOnly}, nil
}

func mongoOpenCode(err error) string {
	var server *mongoclient.ServerError
	switch {
	case errors.Is(err, targetdial.ErrRefused):
		return CodeAddressRefused
	case errors.Is(err, agentlink.ErrSiteUnreachable):
		return CodeSiteUnreachable
	case errors.Is(err, mongoclient.ErrTLSRequired):
		return CodeTLSRequired
	case errors.Is(err, mongoclient.ErrTLSVerification):
		return CodePinMismatch
	case errors.Is(err, mongoclient.ErrAuthFailed):
		return CodeAuthFailed
	case errors.Is(err, mongoclient.ErrAuthMethod):
		return CodeAuthMethod
	case errors.Is(err, mongoclient.ErrConfiguration):
		return CodeConfiguration
	case errors.As(err, &server), errors.Is(err, mongoclient.ErrProtocol):
		return CodeTargetError
	}
	return CodeUnreachable
}

type mongoDB struct {
	conn     *mongoclient.Conn
	readOnly bool
}

var (
	// mongoReads are the commands of a read_only account (ADR-0237 §13), as the target spells them. A
	// command that is not here does not leave.
	mongoReads = names("find aggregate count distinct listCollections listIndexes explain collStats dbStats buildInfo connectionStatus ping")
	// mongoExplained are those whose plan it may ask: explain runs what it explains.
	mongoExplained = names("find aggregate count distinct")
	// mongoRefused never leave, whatever the account: they change who the connection speaks for, or a
	// cursor or a transaction the proxy does not follow.
	mongoRefused = names(`hello isMaster ismaster saslStart saslContinue authenticate getnonce logout getMore killCursors
		startSession refreshSessions endSessions commitTransaction abortTransaction prepareTransaction`)
	// mongoSession are the fields that would put a command in a session or a transaction.
	mongoSession = names("lsid txnNumber txnRetryCounter autocommit startTransaction stmtId stmtIds")
	// mongoWrites are the operators that write, or run JavaScript at the target. The internal ones that do
	// are not documented, and any account may use them: all of them are refused, by their prefix.
	mongoWrites = names("$out $merge $where $function $accumulator")
	// mongoBatched are the commands that answer with a cursor.
	mongoBatched = names("aggregate listCollections listIndexes")
)

const mongoInternal = "$_internal"

// ownFields says whether a command names what is the proxy's to say: the database first.
func ownFields(command bson.D) bool {
	for _, e := range command {
		if strings.HasPrefix(e.Key, "$") || mongoSession[e.Key] {
			return true
		}
	}
	return false
}

// onlyReadsOf says whether nothing in v writes or runs JavaScript, however deep it is.
func onlyReadsOf(v any) bool {
	switch v := v.(type) {
	case bson.D:
		for _, e := range v {
			if mongoWrites[e.Key] || strings.HasPrefix(e.Key, mongoInternal) || !onlyReadsOf(e.Value) {
				return false
			}
		}
	case bson.A:
		for _, item := range v {
			if !onlyReadsOf(item) {
				return false
			}
		}
	case bson.CodeWithScope:
		return onlyReadsOf(v.Scope)
	}
	return true
}

// refusal is why a command does not leave, or "".
func (c *mongoDB) refusal(command bson.D) string {
	name := command[0].Key
	explained, _ := command[0].Value.(bson.D)
	if mongoRefused[name] || ownFields(command) || (name == "explain" && ownFields(explained)) {
		return codeCommandRefused
	}
	if c.readOnly && (!mongoReads[name] || !onlyReadsOf(command) || (name == "explain" && (len(explained) == 0 || !mongoExplained[explained[0].Key]))) {
		return codeNotARead
	}
	return ""
}

// bounded adds what keeps an answer and its time within bounds, where the command does not say it: one
// batch, one longer than is shown, and a time after which the target stops by itself, before the
// connection is closed on it.
func bounded(ctx context.Context, command bson.D, rows int) bson.D {
	at := map[string]int{}
	for i, e := range command {
		at[e.Key] = i
	}
	batch := bson.E{Key: "batchSize", Value: int32(rows + 1)}
	switch name := command[0].Key; {
	case name == "find":
		if _, said := at["batchSize"]; !said {
			command = append(command, batch)
		}
	case mongoBatched[name]:
		i, said := at["cursor"]
		if !said {
			command = append(command, bson.E{Key: "cursor", Value: bson.D{batch}})
		} else if cursor, ok := command[i].Value.(bson.D); ok && len(cursor) == 0 {
			command[i].Value = bson.D{batch}
		}
	}
	return timed(ctx, command)
}

// timed gives a command that says no time of its own what is left of ctx.
func timed(ctx context.Context, command bson.D) bson.D {
	deadline, ok := ctx.Deadline()
	if !ok || slices.ContainsFunc(command, func(e bson.E) bool { return e.Key == "maxTimeMS" }) {
		return command
	}
	left := time.Until(deadline)
	return append(command, bson.E{Key: "maxTimeMS", Value: max(1, (left - min(left/2, time.Second)).Milliseconds())})
}

// Execute runs one command, written in Extended JSON, or says why it does not leave.
func (c *mongoDB) Execute(ctx context.Context, statement string, limits Limits) Answer {
	command, err := mongoclient.Parse(statement)
	if err != nil {
		return Answer{State: StateRefused, Code: codeStatementNotOK}
	}
	if code := c.refusal(command); code != "" {
		return Answer{State: StateRefused, Code: code}
	}
	reads := (&mongoDB{readOnly: true}).refusal(command) == ""
	started := time.Now()
	r, err := c.conn.Do(ctx, bounded(ctx, command, limits.Rows), mongoclient.Limits(limits))
	answer := describeMongoDB(command[0].Key, reads, r, err, ctx.Err() != nil)
	if answer.State != StateRefused {
		answer.Took = time.Since(started)
	}
	return answer
}

// The codes the target gives a command that ran out of its time.
const (
	mongoTimeLimit = "50"
	mongoTooLong   = "262"
)

func describeMongoDB(name string, reads bool, r *mongoclient.Reply, err error, stopped bool) Answer {
	var server *mongoclient.ServerError
	switch {
	case err == nil:
	case errors.As(err, &server):
		answer := Answer{State: StateError, Code: server.Code, Failure: &Failure{Message: server.Message}}
		// A write that is stopped keeps what it had done: only a read is said to be cancelled.
		if reads && (server.Code == mongoTimeLimit || server.Code == mongoTooLong) {
			answer.State = StateCancelled
		}
		return answer
	case errors.Is(err, mongoclient.ErrNotSent):
		return Answer{State: StateRefused, Code: CodeNotSent}
	case errors.Is(err, mongoclient.ErrClosed):
		return Answer{State: StateRefused, Code: codeConnectionLost}
	case reads && stopped:
		return Answer{State: StateCancelled, Code: codeConnectionClosed}
	default:
		return Answer{State: StateUnknown, Code: codeConnectionLost}
	}
	answer := Answer{State: StateOK, Truncated: r.Truncated, Affected: 1}
	column, values := "document", r.Values
	switch {
	case r.Listed:
		answer.Affected = r.Count
		if name == "distinct" {
			column = "value"
		}
	default:
		values = []mongoclient.Text{r.Whole}
		if !reads {
			answer.Affected = r.Changed
		}
	}
	answer.Columns = []Column{{Name: column, Type: "bson"}}
	for _, v := range values {
		answer.Rows = append(answer.Rows, []Cell{{Text: v.Text, Cut: v.Cut, Quoted: v.Lossy}})
	}
	if r.Failure != nil { // the rest of the write was made, and the document says how much
		answer.State, answer.Code, answer.Failure = StateError, r.Failure.Code, &Failure{Message: r.Failure.Message}
	}
	return answer
}

// Transaction is always idle: a command that would open one does not leave.
func (c *mongoDB) Transaction() string { return TransactionIdle }
func (c *mongoDB) Undo() string        { return "" }
func (c *mongoDB) Version() string     { return c.conn.ServerVersion() }
func (c *mongoDB) Lost() bool          { return c.conn.Broken() }
func (c *mongoDB) Close()              { c.conn.Close() }
