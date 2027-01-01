package engine

import (
	"context"
	"crypto/x509"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/openbastion/openbastion/pkg/agentlink"
	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/pkg/targetdial"
	"github.com/openbastion/openbastion/pkg/tlspin"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/redisclient"
)

// Redis opens Redis and Valkey targets, one node each: no redirection is followed.
type Redis struct {
	// Roots are the authorities a target's certificate may come from; it must be the pinned one too.
	Roots   *x509.CertPool
	Dial    agentlink.DialFunc
	Sites   agentlink.SiteDialer // the targets of remote sites (ADR-0250); nil: none is opened
	Timeout time.Duration
}

func (e *Redis) Open(ctx context.Context, cred *proxycore.Credential) (Connection, error) {
	if e == nil || e.Roots == nil || e.Dial == nil || cred == nil || cred.Type != "password" || cred.TargetHost == "" || cred.TargetUser == "" ||
		(cred.DatabaseMode != ReadOnly && cred.DatabaseMode != ReadWrite) {
		return nil, failure(CodeConfiguration, errors.New("the Vault did not deliver a whole database account"))
	}
	database, err := strconv.ParseUint(cred.TargetDatabase, 10, 31)
	if err != nil {
		return nil, failure(CodeConfiguration, errors.New("the database of the account is not a number"))
	}
	config, err := tlspin.ServerConfig(cred.TLSCertificateSHA256, e.Roots, cred.TargetDomain)
	if err != nil {
		return nil, failure(CodeConfiguration, err)
	}
	dial, timeout := reach(cred, e.Dial, e.Sites, e.Timeout)
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	conn, err := redisclient.Open(ctx, redisclient.Config{Address: cred.TargetHost, User: cred.TargetUser, Database: int(database), TLS: config, Dial: dial}, cred.Material())
	if err != nil {
		return nil, failure(redisOpenCode(err), err)
	}
	return &redis{conn: conn, readOnly: cred.DatabaseMode == ReadOnly, transaction: TransactionIdle}, nil
}

func redisOpenCode(err error) string {
	var server *redisclient.ServerError
	switch {
	case errors.Is(err, targetdial.ErrRefused):
		return CodeAddressRefused
	case errors.Is(err, agentlink.ErrSiteUnreachable):
		return CodeSiteUnreachable
	case errors.Is(err, redisclient.ErrTLSRequired):
		return CodeTLSRequired
	case errors.Is(err, redisclient.ErrTLSVerification):
		return CodePinMismatch
	case errors.Is(err, redisclient.ErrAuthFailed):
		return CodeAuthFailed
	case errors.Is(err, redisclient.ErrAuthMethod):
		return CodeAuthMethod
	case errors.Is(err, redisclient.ErrConfiguration):
		return CodeConfiguration
	case errors.As(err, &server), errors.Is(err, redisclient.ErrProtocol):
		return CodeTargetError
	}
	return CodeUnreachable
}

type redis struct {
	conn        *redisclient.Conn
	readOnly    bool
	transaction string
}

// redisReads are the commands of a read_only account (ADR-0237 §13). None writes, runs a script, waits
// or walks every key in one go; a command with subcommands is named with the one that reads. A command
// that is not here does not leave.
var redisReads = names(`
	GET MGET GETRANGE SUBSTR STRLEN GETBIT BITCOUNT BITPOS BITFIELD_RO LCS
	HGET HMGET HGETALL HKEYS HVALS HLEN HEXISTS HSTRLEN HRANDFIELD HSCAN HTTL HPTTL HEXPIRETIME HPEXPIRETIME
	LINDEX LLEN LRANGE LPOS
	SMEMBERS SISMEMBER SMISMEMBER SCARD SRANDMEMBER SSCAN SINTER SINTERCARD SUNION SDIFF
	ZRANGE ZRANGEBYSCORE ZRANGEBYLEX ZREVRANGE ZREVRANGEBYSCORE ZREVRANGEBYLEX ZRANK ZREVRANK ZSCORE ZMSCORE
	ZCARD ZCOUNT ZLEXCOUNT ZRANDMEMBER ZSCAN ZINTER ZINTERCARD ZUNION ZDIFF
	XRANGE XREVRANGE XLEN XREAD XPENDING XINFO|STREAM XINFO|GROUPS XINFO|CONSUMERS
	GEODIST GEOHASH GEOPOS GEOSEARCH GEORADIUS_RO GEORADIUSBYMEMBER_RO
	SCAN TYPE TTL PTTL EXPIRETIME PEXPIRETIME EXISTS DUMP SORT_RO RANDOMKEY DBSIZE
	MEMORY|USAGE OBJECT|ENCODING OBJECT|FREQ OBJECT|IDLETIME OBJECT|REFCOUNT
	INFO PING TIME`)

// redisRefused never leave, whatever the account: they take the connection away from one command, one
// reply, or change who it speaks for.
var redisRefused = names(`
	MONITOR SUBSCRIBE PSUBSCRIBE SSUBSCRIBE UNSUBSCRIBE PUNSUBSCRIBE SUNSUBSCRIBE SYNC PSYNC REPLCONF
	BLPOP BRPOP BRPOPLPUSH BLMOVE BLMPOP BZPOPMIN BZPOPMAX BZMPOP WAIT WAITAOF
	AUTH HELLO RESET QUIT CLIENT|REPLY`)

func names(list string) map[string]bool {
	all := map[string]bool{}
	for name := range strings.FieldsSeq(list) {
		all[name] = true
	}
	return all
}

// listed says whether set names the command, alone or with its subcommand.
func listed(set map[string]bool, args []string) bool {
	if strings.Contains(args[0], "|") {
		return false
	}
	return set[args[0]] || (len(args) > 1 && set[args[0]+"|"+args[1]])
}

// waits says whether XREAD or XREADGROUP is asked to wait for an entry.
func waits(args []string) bool {
	if args[0] != "XREAD" && args[0] != "XREADGROUP" {
		return false
	}
	for i := 1; i < len(args); i++ {
		switch args[i] {
		case "BLOCK":
			return true
		case "STREAMS":
			return false
		case "GROUP":
			i += 2 // two names, which may be any word
		}
	}
	return false
}

// judge says whether a command may leave, and whether it only reads.
func (c *redis) judge(args [][]byte) (command []string, reads bool, refused *Answer) {
	if len(args) == 0 {
		return nil, false, &Answer{State: StateRefused, Code: codeStatementNotOK}
	}
	command = make([]string, len(args))
	for i, arg := range args {
		command[i] = strings.ToUpper(string(arg))
	}
	reads = listed(redisReads, command)
	if listed(redisRefused, command) || waits(command) {
		return nil, false, &Answer{State: StateRefused, Code: codeCommandRefused}
	}
	if c.readOnly && !reads {
		return nil, false, &Answer{State: StateRefused, Code: codeNotARead}
	}
	return command, reads, nil
}

// failed is how a command ended that has no reply. The target cannot be asked to stop one: the
// connection is closed, and only a read is then known to have changed nothing.
func failed(ctx context.Context, reads bool, err error) Answer {
	var server *redisclient.ServerError
	switch {
	case errors.As(err, &server):
		return Answer{State: StateError, Code: server.Code, Failure: &Failure{Message: server.Message}}
	case errors.Is(err, redisclient.ErrNotSent):
		return Answer{State: StateRefused, Code: CodeNotSent}
	case errors.Is(err, redisclient.ErrClosed):
		return Answer{State: StateRefused, Code: codeConnectionLost}
	case reads && ctx.Err() != nil:
		return Answer{State: StateCancelled, Code: codeConnectionClosed}
	}
	return Answer{State: StateUnknown, Code: codeConnectionLost}
}

// Execute runs one command, or says why it does not leave.
func (c *redis) Execute(ctx context.Context, statement string, limits Limits) Answer {
	args, err := redisclient.Split(statement)
	if err != nil {
		return Answer{State: StateRefused, Code: codeStatementNotOK}
	}
	command, reads, refused := c.judge(args)
	if refused != nil {
		return *refused
	}
	started := time.Now()
	r, err := c.conn.Do(ctx, args, redisclient.Limits{Values: 4*limits.Rows + 8, Bytes: limits.Bytes, CellBytes: limits.CellBytes})
	text := ""
	if r != nil {
		text = r.Text
	}
	c.follow(command[0], text, err)
	var answer Answer
	if err == nil {
		answer = describeRedis(command, r, limits)
	} else {
		answer = failed(ctx, reads, err)
	}
	answer.Took = time.Since(started)
	return answer
}

// follow keeps the state of the transaction. A command refused while it is queued dooms it; the target
// measured, a second MULTI or a WATCH does not.
func (c *redis) follow(command, reply string, err error) {
	var server *redisclient.ServerError
	refused := errors.As(err, &server)
	switch {
	case c.conn.Broken():
		c.transaction = TransactionIdle
	case command == "MULTI" && err == nil && reply == "OK":
		c.transaction = TransactionOpen
	case command == "EXEC", command == "DISCARD" && (err == nil || !slices.Contains([]string{"NOPERM", "LOADING"}, server.Code)):
		c.transaction = TransactionIdle
	case c.transaction == TransactionOpen && refused && command != "MULTI" && command != "WATCH":
		c.transaction = TransactionFailed
	}
}

func (c *redis) Transaction() string { return c.transaction }
func (c *redis) Undo() string        { return "DISCARD" }
func (c *redis) Version() string     { return c.conn.ServerVersion() }
func (c *redis) Lost() bool          { return c.conn.Broken() }
func (c *redis) Close()              { c.conn.Close() }
