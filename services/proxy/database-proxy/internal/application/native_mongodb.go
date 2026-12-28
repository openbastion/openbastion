package application

import (
	"context"
	"errors"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/openbastion/openbastion/pkg/workbench"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/engine"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/mongoclient"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/mongowire"
)

// NativeMongoDBTarget is the target of a native client: engine.NativeMongoDB.
type NativeMongoDBTarget interface {
	Run(ctx context.Context, database string, command bson.D, room int) (engine.Answer, []byte)
	Database() string
	Lost() bool
}

// NativeMongoDBStream carries the commands of a MongoDB client, once it is authenticated. Read is not to
// be called concurrently; it ends when its caller closes the connection.
type NativeMongoDBStream interface {
	Read() (*mongowire.Command, error)
	// Hello is what the client is told of the server it speaks to.
	Hello() []byte
	// Answer sends a document as the answer to a command.
	Answer(to *mongowire.Command, document []byte) error
}

type nativeMongoDB struct {
	*Workbench
	stream    NativeMongoDBStream
	target    NativeMongoDBTarget
	sessionID string
	// waiting is the command that is still to be answered.
	waiting *mongowire.Command
}

// ServeNativeMongoDB is ServeNative, for a MongoDB client: each command is recorded, sent, its outcome
// recorded, and only then answered, in the order they came.
func (w *Workbench) ServeNativeMongoDB(ctx context.Context, stream NativeMongoDBStream, target NativeMongoDBTarget, sessionID string) error {
	ctx, leave := context.WithCancelCause(ctx)
	defer leave(nil)
	n := &nativeMongoDB{Workbench: w, stream: stream, target: target, sessionID: sessionID}
	err := n.serve(ctx, incoming(ctx, leave, stream.Read, func(err error) bool { return errors.Is(err, mongowire.ErrProtocol) }))
	if err = ending(ctx, err); err != nil && n.waiting != nil {
		_, message := NativeEnd(err)
		_ = n.refuse(n.waiting, &mongowire.Error{Code: 1, Name: "InternalError", Message: message})
	}
	return err
}

func (n *nativeMongoDB) serve(ctx context.Context, commands <-chan *mongowire.Command) error {
	for {
		select {
		case command := <-commands:
			n.waiting = command
			if err := n.handle(ctx, command); err != nil {
				return err
			}
		case <-ctx.Done():
			return context.Cause(ctx)
		}
	}
}

var (
	// What may hold a ticket, or is about the client's own connection: it is answered here, and is not
	// recorded.
	mongoOfTheConnection = map[string]bool{"saslStart": true, "saslContinue": true, "authenticate": true, "getnonce": true, "logout": true}
	// What the proxy says itself of a command, or does not say.
	mongoOwn = map[string]bool{"$clusterTime": true, "$readPreference": true, "lsid": true}

	errMongoAccount = &mongowire.Error{Code: 13, Name: "Unauthorized", Message: "this connection has its account already: open another one, with a new ticket"}
	errMongoLong    = &mongowire.Error{Code: 10334, Name: "BSONObjectTooLarge", Message: "the command is longer than what the bastion records"}
	errMongoText    = &mongowire.Error{Code: 2, Name: "BadValue", Message: "the command holds a text that is not UTF-8"}
)

// handle runs a command, or answers it here when nothing of it is for the target.
func (n *nativeMongoDB) handle(ctx context.Context, command *mongowire.Command) error {
	switch {
	case mongowire.IsHello(command.Name):
		return n.answer(command, n.stream.Hello())
	case command.Name == "endSessions": // it had none
		return n.answer(command, mongowire.Document(bson.D{{Key: "ok", Value: 1.0}}))
	case mongoOfTheConnection[command.Name]:
		return n.refuse(command, errMongoAccount)
	}
	body := slices.DeleteFunc(command.Body, func(e bson.E) bool { return mongoOwn[e.Key] })
	if len(body) == 0 || body[0].Key != command.Name {
		return errNativeProtocol
	}
	said := body
	if command.Database != n.target.Database() { // the record says so, whether it is allowed or not
		said = append(slices.Clip(body), bson.E{Key: "$db", Value: command.Database})
	}
	document, err := bson.Marshal(said)
	if err != nil {
		return errNativeProtocol
	}
	text, err := mongoclient.Written(document, workbench.MaxStatementBytes)
	switch {
	case err != nil:
		return errNativeProtocol
	case text.Cut:
		return n.refuse(command, errMongoLong)
	case text.Lossy:
		return n.refuse(command, errMongoText)
	}
	answer, reply, late, err := n.through(ctx, n.sessionID, text.Text, func(ctx context.Context) (engine.Answer, []byte) {
		return n.target.Run(ctx, command.Database, body, NativeResultBytes)
	})
	switch {
	case errors.Is(err, errNoMemory), errors.Is(err, errSpent):
		return n.refuse(command, &mongowire.Error{Code: 1, Name: "InternalError", Message: err.Error()})
	case err != nil:
		return err
	case n.target.Lost() && late: // the target closed nothing: say what happened
		_ = n.refuse(command, &mongowire.Error{Code: 50, Name: "MaxTimeMSExpired", Message: "the command lasted longer than the bastion allows: it was given up, and may have run"})
		return errTargetLost
	case n.target.Lost():
		return errTargetLost
	case reply == nil:
		return n.refuse(command, engine.MongoDBRefusal(answer))
	}
	return n.answer(command, reply)
}

func (n *nativeMongoDB) answer(command *mongowire.Command, document []byte) error {
	n.waiting = nil
	return n.stream.Answer(command, document)
}

func (n *nativeMongoDB) refuse(command *mongowire.Command, e *mongowire.Error) error {
	return n.answer(command, e.Document())
}
