package engine

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/redisclient"
)

// NativeRedis is the target of a Redis or Valkey client of a person's own (ADR-0237 g). The commands it
// lets through are those of the console, and no other.
type NativeRedis struct {
	c        *redis
	database string
}

// OpenNative is Open, for a native client.
func (e *Redis) OpenNative(ctx context.Context, cred *proxycore.Credential) (*NativeRedis, error) {
	opened, err := e.Open(ctx, cred)
	if err != nil {
		return nil, err
	}
	return &NativeRedis{c: opened.(*redis), database: cred.TargetDatabase}, nil
}

// Run sends one command and gives the target's own reply. What has no reply to give is in Refusal.
func (n *NativeRedis) Run(ctx context.Context, args [][]byte, room int) (Answer, []byte) {
	command, reads, refused := n.c.judge(args)
	if refused != nil {
		return *refused, nil
	}
	started := time.Now()
	r, err := n.c.conn.Relay(ctx, args, room)
	text := ""
	if r != nil {
		text = r.Text
	}
	n.c.follow(command[0], text, err)
	var answer Answer
	if errors.Is(err, redisclient.ErrReplyTooLarge) { // it ran: a command cannot be undone
		answer = Answer{State: StateOK, Code: codeResultTooLarge}
	} else if err != nil {
		answer = failed(ctx, reads, err)
	} else {
		answer = Answer{State: StateOK, Affected: 1}
		switch r.Kind {
		case redisclient.Status:
			answer.Tag, answer.Affected = r.Text, 0
		case redisclient.List:
			answer.Affected = r.Count
		}
	}
	answer.Took = time.Since(started)
	if r == nil {
		return answer, nil
	}
	return answer, r.Raw
}

// Stays says whether SELECT of that database changes nothing: a read_only account never leaves its own.
func (n *NativeRedis) Stays(database string) bool { return n.c.readOnly && database == n.database }

// Server and its version, as the target says them.
func (n *NativeRedis) Server() (name, version string) {
	name, version, _ = strings.Cut(n.c.Version(), " ")
	return name, version
}

func (n *NativeRedis) Transaction() string { return n.c.transaction }
func (n *NativeRedis) Lost() bool          { return n.c.Lost() }
func (n *NativeRedis) Close()              { n.c.Close() }

// RedisRefusal says why a command has no reply of the target.
func RedisRefusal(a Answer) string {
	switch a.Code {
	case codeNotARead:
		return "this account is read-only in the bastion, and this command is not among those that read"
	case codeCommandRefused:
		return "this command is refused by the bastion"
	case codeResultTooLarge:
		return "the command ran, and its reply is larger than what the bastion returns: ask for less at a time"
	case codeStatementNotOK:
		return "this is not a command"
	}
	return "the command did not run"
}
