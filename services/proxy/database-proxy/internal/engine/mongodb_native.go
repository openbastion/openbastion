package engine

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/mongoclient"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/mongowire"
)

// NativeMongoDB is the target of a MongoDB client of a person's own (ADR-0237 i). The commands it lets
// through are those of the console, and those that read on, or close, a cursor it opened itself.
type NativeMongoDB struct {
	c        *mongoDB
	database string
	// cursors are those the client left open, with the collection of each. Another connection of the same
	// account may have some too: they are not this client's.
	cursors map[int64]string
}

const (
	maxNativeCursors = 256
	// nativeEnvelope is what comes with a batch, which the target itself holds to 16 MiB.
	nativeEnvelope = 64 << 10

	codeNoCursor    = "43" // as the target says it
	codeManyCursors = "too_many_cursors"

	codeOtherDatabase = "other_database"
)

// mongoAnywhere is what clients ask of the database admin, and says the same on any other.
var mongoAnywhere = names("ping buildInfo connectionStatus")

// OpenNative is Open, for a native client.
func (e *MongoDB) OpenNative(ctx context.Context, cred *proxycore.Credential) (*NativeMongoDB, error) {
	opened, err := e.Open(ctx, cred)
	if err != nil {
		return nil, err
	}
	return &NativeMongoDB{c: opened.(*mongoDB), database: cred.TargetDatabase, cursors: map[int64]string{}}, nil
}

// Database is the only one a client works on.
func (n *NativeMongoDB) Database() string { return n.database }

// Run sends one command, for a database it names, and gives the target's own answer. Without any, MongoDBRefusal says why.
func (n *NativeMongoDB) Run(ctx context.Context, database string, command bson.D, room int) (Answer, []byte) {
	name := command[0].Key
	onCursor := name == "getMore" || name == "killCursors"
	reads := onCursor || (&mongoDB{readOnly: true}).refusal(command) == ""
	var code string
	if database != n.database && !(database == "admin" && mongoAnywhere[name]) {
		code = codeOtherDatabase
	} else if onCursor {
		code = n.others(command)
	} else if code = n.c.refusal(command); code == "" && slices.ContainsFunc(command, func(e bson.E) bool { return e.Key == "noCursorTimeout" }) {
		code = codeCommandRefused // nobody would close it, were the connection lost
	}
	if code != "" {
		return Answer{State: StateRefused, Code: code}, nil
	}
	if !onCursor { // the time of a cursor is said once, as it opens
		command = timed(ctx, command)
	}
	started := time.Now()
	r, err := n.c.conn.Relay(ctx, command, room+nativeEnvelope)
	var answer Answer
	if errors.Is(err, mongoclient.ErrReplyTooLarge) {
		answer = Answer{State: StateOK, Code: codeResultTooLarge}
	} else {
		var reply *mongoclient.Reply
		if r != nil {
			reply = &r.Reply
		}
		answer = describeMongoDB(name, reads, reply, err, ctx.Err() != nil)
	}
	if answer.State != StateRefused {
		answer.Took = time.Since(started)
	}
	if r == nil {
		return answer, nil
	}
	if !n.follow(command, r, err) {
		return Answer{State: StateOK, Code: codeManyCursors, Affected: answer.Affected, Took: answer.Took}, nil
	}
	return answer, r.Raw
}

// others is why a command on cursors does not leave, or "": each must be one of this client's.
func (n *NativeMongoDB) others(command bson.D) string {
	if ownFields(command) {
		return codeCommandRefused
	}
	mine := func(cursor any, collection string) bool {
		id, ok := cursor.(int64)
		of, known := n.cursors[id]
		return ok && known && of == n.database+"."+collection
	}
	collection, all := "", []any{command[0].Value}
	for _, e := range command {
		switch {
		case e.Key == "collection", e.Key == "killCursors":
			collection, _ = e.Value.(string)
		case e.Key == "cursors":
			all, _ = e.Value.(bson.A)
		}
	}
	if len(all) == 0 || slices.ContainsFunc(all, func(cursor any) bool { return !mine(cursor, collection) }) {
		return codeNoCursor
	}
	return ""
}

// follow keeps which cursors are open. It closes one too many, and says so.
func (n *NativeMongoDB) follow(command bson.D, r *mongoclient.Relayed, err error) bool {
	switch command[0].Key {
	case "getMore":
		if err != nil || r.Cursor == 0 {
			delete(n.cursors, command[0].Value.(int64))
		}
		return true
	case "killCursors":
		for _, e := range command {
			if cursors, ok := e.Value.(bson.A); ok && e.Key == "cursors" && err == nil {
				for _, cursor := range cursors {
					delete(n.cursors, cursor.(int64))
				}
			}
		}
		return true
	}
	if r.Cursor == 0 {
		return true
	}
	if len(n.cursors) >= maxNativeCursors {
		n.c.conn.Leave(map[int64]string{r.Cursor: r.Collection})
		return false
	}
	n.cursors[r.Cursor] = r.Collection
	return true
}

func (n *NativeMongoDB) Lost() bool { return n.c.Lost() }

// Close closes what the client left open: the target would keep it for ten minutes.
func (n *NativeMongoDB) Close() {
	n.c.conn.Leave(n.cursors)
	n.c.Close()
}

// MongoDBRefusal is what a client is told of a command for which the target wrote no answer.
func MongoDBRefusal(a Answer) *mongowire.Error {
	switch a.Code {
	case codeNotARead:
		return &mongowire.Error{Code: 13, Name: "Unauthorized", Message: "this account is read-only in the bastion, and this command does not only read"}
	case codeCommandRefused:
		return &mongowire.Error{Code: 13, Name: "Unauthorized", Message: "the bastion does not serve this command, or one of its options: it has no sessions, no transactions and no other database"}
	case codeOtherDatabase:
		return &mongowire.Error{Code: 13, Name: "Unauthorized", Message: "this session is for the database of its account, and no other"}
	case codeNoCursor:
		return &mongowire.Error{Code: 43, Name: "CursorNotFound", Message: "this cursor is not open on this connection"}
	case codeManyCursors:
		return &mongowire.Error{Code: 1, Name: "InternalError", Message: "too many cursors are open on this connection: the command ran, and its cursor was closed"}
	case codeResultTooLarge:
		return &mongowire.Error{Code: 1, Name: "InternalError", Message: "the command ran, and its answer is larger than what the bastion returns"}
	case CodeNotSent:
		return &mongowire.Error{Code: 1, Name: "InternalError", Message: "the command was not sent"}
	}
	return &mongowire.Error{Code: 1, Name: "InternalError", Message: fmt.Sprintf("the command was given up (%s)", a.Code)}
}
