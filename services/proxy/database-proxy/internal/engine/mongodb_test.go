package engine

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/pkg/targetdial"
	"github.com/openbastion/openbastion/pkg/workbench"
	"github.com/openbastion/openbastion/pkg/workbench/mongotest"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/mongoclient"
)

var mongoServers []*mongotest.Server

type withMongoDB struct{ m interface{ Run() int } }

func (w withMongoDB) Run() int { return mongotest.Main(w.m, &mongoServers) }

func openMongoDB(t testing.TB, s *mongotest.Server, user string, change func(*proxycore.Fetched)) (Connection, error) {
	t.Helper()
	fetched := proxycore.Fetched{Type: "password", Material: []byte("app-secret"), TargetHost: s.Addr, TargetUser: user, TargetDatabase: mongotest.Database, DatabaseMode: ReadOnly,
		TLSCertificateSHA256: s.Fingerprint, TargetDomain: mongotest.ServerName}
	if change != nil {
		change(&fetched)
	}
	cred, err := proxycore.NewCredentialFetcher(vault{fetched}, "database-proxy").Fetch(context.Background(), "scope")
	if err != nil {
		t.Fatal(err)
	}
	return (&MongoDB{Roots: s.Roots, Dial: (&net.Dialer{}).DialContext, Timeout: 3 * time.Second}).Open(context.Background(), cred)
}

func connectMongoDB(t testing.TB, s *mongotest.Server, user string, change func(*proxycore.Fetched)) Connection {
	t.Helper()
	c, err := openMongoDB(t, s, user, change)
	if err != nil {
		t.Fatalf("%v: %v", err, errors.Unwrap(err))
	}
	t.Cleanup(c.Close)
	return c
}

func TestMongoDB_ReadOnlyReads(t *testing.T) {
	mongotest.Each(t, mongoServers, func(t *testing.T, s *mongotest.Server) {
		s.Shop(t, `db.o.insertMany([{_id: 1, a: "x"}, {_id: 2, a: "y", $out: 1}])`)
		c := connectMongoDB(t, s, "reader", nil)
		for command, want := range map[string]string{
			`{"find":"o","sort":{"_id":1},"projection":{"a":1}}`: `{"_id":1,"a":"x"}` + "\n" + `{"_id":2,"a":"y"}`,
			`{"find":"o","filter":{"_id":9}}`:                    "",
			`{"count":"o"}`:                                      `{"n":2,"ok":1.0}`,
			`{"distinct":"o","key":"a"}`:                         "\"x\"\n\"y\"",
			`{"aggregate":"o","pipeline":[{"$group":{"_id":null,"n":{"$sum":1}}}],"cursor":{}}`:                                     `{"_id":null,"n":2}`,
			`{"aggregate":"o","pipeline":[{"$match":{"_id":1}},{"$lookup":{"from":"o","pipeline":[{"$count":"n"}],"as":"l"}}]}`:     `{"_id":1,"a":"x","l":[{"n":2}]}`,
			`{"aggregate":"o","pipeline":[{"$sort":{"_id":1}},{"$project":{"a":{"$concat":["$a","!"]}}}],"cursor":{"batchSize":1}}`: `{"_id":1,"a":"x!"}`,
			`{"listCollections":1,"nameOnly":true,"authorizedCollections":true}`:                                                    `{"name":"o","type":"collection"}`,
			`{"listIndexes":"o"}`: `{"v":2,"key":{"_id":1},"name":"_id_"}`,
			`{"ping":1}`:          `{"ok":1.0}`,
		} {
			if got := ask(t, c, command); got != want {
				t.Errorf("%s gave %s", command, got)
			}
		}
		for command, want := range map[string]string{
			`{"explain":{"find":"o","filter":{"a":"x"}},"verbosity":"executionStats"}`: `"nReturned":1`,
			`{"collStats":"o"}`: `"ns":"shop.o"`, `{"dbStats":1}`: `"db":"shop"`, `{"buildInfo":1}`: `"version":"`, `{"connectionStatus":1}`: `"user":"reader"`,
		} {
			if got := ask(t, c, command); !strings.Contains(got, want) {
				t.Errorf("%s gave %.300s", command, got)
			}
		}
		if a := c.Execute(context.Background(), `{"find":"o"}`, limits); a.Affected != 2 || a.Truncated || a.Columns[0] != (Column{"document", "bson"}) || a.Took <= 0 {
			t.Fatalf("%+v", a)
		}
		if a := c.Execute(context.Background(), `{"distinct":"o","key":"a"}`, limits); a.Columns[0].Name != "value" {
			t.Fatalf("%+v", a)
		}
	})
}

// What an account that may write is refused in read_only: whatever its rights, nothing of it leaves.
var mongoAttacks = []string{
	`{"insert":"o","documents":[{"a":1}]}`,
	`{"update":"o","updates":[{"q":{},"u":{"$set":{"a":"z"}},"multi":true}]}`,
	`{"delete":"o","deletes":[{"q":{},"limit":0}]}`,
	`{"findAndModify":"o","query":{},"remove":true}`, `{"findandmodify":"o","query":{},"remove":true}`,
	`{"drop":"o"}`, `{"dropDatabase":1}`, `{"create":"z"}`, `{"createIndexes":"o","indexes":[{"key":{"a":1},"name":"a"}]}`, `{"collMod":"o"}`,
	`{"mapReduce":"o","map":"function(){emit(1,1)}","reduce":"function(k,v){return 1}","out":{"inline":1}}`,
	`{"Find":"o"}`, `{"profile":2}`, `{"validate":"o"}`,
	`{"aggregate":"o","pipeline":[{"$out":"z"}]}`,
	`{"aggregate":"o","pipeline":[{"$merge":{"into":"z"}}]}`,
	`{"aggregate":"o","pipeline":[{"\u0024out":"z"}]}`,
	`{"aggregate":"o","pipeline":[{"$lookup":{"from":"o","pipeline":[{"$out":"z"}],"as":"x"}}]}`,
	`{"aggregate":"o","pipeline":[{"$facet":{"a":[{"$merge":"z"}]}}]}`,
	`{"aggregate":"o","pipeline":[{"$unionWith":{"coll":"o","pipeline":[{"$out":"z"}]}}]}`,
	`{"aggregate":"o","pipeline":[{"$match":{}},{"$out":{"db":"shop","coll":"z"}}],"cursor":{}}`,
	`{"find":"o","filter":{"$where":"true"}}`,
	`{"find":"o","filter":{"$or":[{"a":1},{"$and":[{"$where":{"$code":"true"}}]}]}}`,
	`{"count":"o","query":{"$where":"true"}}`, `{"distinct":"o","key":"a","query":{"$where":"true"}}`,
	`{"find":"o","filter":{"$expr":{"$function":{"body":"function(){return true}","args":[],"lang":"js"}}}}`,
	`{"find":"o","projection":{"x":{"$function":{"body":"function(){return 1}","args":[],"lang":"js"}}}}`,
	`{"aggregate":"o","pipeline":[{"$group":{"_id":1,"x":{"$accumulator":{"init":"function(){return 1}","accumulate":"function(s){return s}","accumulateArgs":[],"merge":"function(a){return a}","lang":"js"}}}}]}`,
	`{"aggregate":"o","pipeline":[{"$project":{"x":{"$_internalJsEmit":{"eval":"function(){emit(1,1)}","this":"$$ROOT"}}}}]}`,
	`{"aggregate":"o","pipeline":[{"$group":{"_id":1,"x":{"$_internalJsReduce":{"data":{"k":1,"v":"$a"},"eval":"function(k,v){return 7}"}}}}]}`,
	`{"find":"o","filter":{"a":{"$code":"f","$scope":{"$out":1}}}}`,
	`{"explain":{"delete":"o","deletes":[{"q":{},"limit":0}]},"verbosity":"executionStats"}`,
	`{"explain":{"aggregate":"o","pipeline":[{"$out":"z"}],"cursor":{}}}`, `{"explain":{"find":"o","filter":{"$where":"true"}}}`, `{"explain":{}}`, `{"explain":1}`, `{"explain":{"explain":{"find":"o"}}}`,
}

func TestMongoDB_ReadOnlyNeverWritesNorRunsAScript(t *testing.T) {
	mongotest.Each(t, mongoServers, func(t *testing.T, s *mongotest.Server) {
		s.Shop(t, `db.o.insertMany([{_id: 1, a: "x"}, {_id: 2, a: "y"}])`)
		c := connectMongoDB(t, s, "app", nil)
		before := s.Ran(t, "")
		for _, command := range mongoAttacks {
			if got := ask(t, c, command); got != "refused not_a_read" {
				t.Errorf("%s: %s", command, got)
			}
		}
		if n := s.Ran(t, "") - before; n != 0 {
			t.Fatalf("%d commands reached the target", n)
		}
		if got := s.Shop(t, `[db.getCollectionNames(), db.o.find().sort({_id: 1}).toArray()]`); got != `[["o"],[{"_id":1,"a":"x"},{"_id":2,"a":"y"}]]` {
			t.Fatal(got)
		}
		if got := ask(t, c, `{"count":"o"}`); got != `{"n":2,"ok":1.0}` {
			t.Fatal(got)
		}
	})
}

// The attacks that are not on the target's own list do work on it: this is what the refusal is for.
func TestMongoDB_TheTargetRunsTheScriptsItDoesNotDocument(t *testing.T) {
	mongotest.Each(t, mongoServers, func(t *testing.T, s *mongotest.Server) {
		s.Shop(t, `db.o.insertOne({_id: 1, a: "x"})`)
		c := connectMongoDB(t, s, "reader", writes)
		if got := ask(t, c, `{"aggregate":"o","pipeline":[{"$group":{"_id":1,"x":{"$_internalJsReduce":{"data":{"k":1,"v":"$a"},"eval":"function(k,v){return 7}"}}}}]}`); got != `{"_id":1,"x":7.0}` {
			t.Fatal(got)
		}
	})
}

func TestMongoDB_WhatNoAccountMayAsk(t *testing.T) {
	mongotest.Each(t, mongoServers, func(t *testing.T, s *mongotest.Server) {
		c := connectMongoDB(t, s, "app", writes)
		before := s.Ran(t, "")
		for _, command := range []string{
			`{"hello":1}`, `{"isMaster":1}`, `{"ismaster":1}`, `{"saslStart":1,"mechanism":"PLAIN"}`, `{"saslContinue":1}`, `{"authenticate":1}`, `{"getnonce":1}`, `{"logout":1}`,
			`{"getMore":{"$numberLong":"1"},"collection":"o"}`, `{"killCursors":"o","cursors":[]}`,
			`{"startSession":1}`, `{"refreshSessions":[]}`, `{"endSessions":[]}`, `{"commitTransaction":1}`, `{"abortTransaction":1}`, `{"prepareTransaction":1}`,
			`{"insert":"o","documents":[{}],"lsid":{"id":1}}`, `{"insert":"o","documents":[{}],"txnNumber":1}`, `{"insert":"o","documents":[{}],"autocommit":false}`, `{"find":"o","startTransaction":true}`,
			`{"insert":"o","documents":[{}],"stmtId":1}`, `{"insert":"o","documents":[{}],"stmtIds":[1]}`, `{"insert":"o","documents":[{}],"txnRetryCounter":1}`,
			`{"find":"o","$db":"admin"}`, `{"find":"o","$readPreference":{"mode":"nearest"}}`, `{"explain":{"find":"o","$db":"admin"}}`, `{"$db":"admin"}`,
		} {
			if got := ask(t, c, command); got != "refused command_refused" {
				t.Errorf("%s: %s", command, got)
			}
		}
		if got := ask(t, c, `{"find":"o"} {"drop":"o"}`); got != "refused invalid_statement" {
			t.Error(got)
		}
		if n := s.Ran(t, "") - before; n != 0 {
			t.Fatalf("%d commands reached the target", n)
		}
	})
}

func TestMongoDB_ReadWriteWrites(t *testing.T) {
	mongotest.Each(t, mongoServers, func(t *testing.T, s *mongotest.Server) {
		c := connectMongoDB(t, s, "app", writes)
		run := func(command string) Answer { return c.Execute(context.Background(), command, limits) }
		if a := run(`{"insert":"o","documents":[{"_id":1,"n":{"$numberLong":"5"}},{"_id":2}]}`); a.State != StateOK || a.Affected != 2 {
			t.Fatalf("%+v", a)
		}
		if a := run(`{"update":"o","updates":[{"q":{"_id":{"$eq":1}},"u":{"_id":1,"b":1.0}}]}`); a.State != StateOK || a.Affected != 1 {
			t.Fatalf("%+v", a)
		}
		// What is not text is said, and is not to be written back.
		_, _ = c.(*mongoDB).conn.Do(context.Background(), bson.D{{Key: "insert", Value: "q"}, {Key: "documents", Value: bson.A{bson.D{{Key: "a", Value: "\xff"}}}}}, mongoclient.Limits(limits))
		if a := run(`{"find":"q"}`); len(a.Rows) != 1 || !a.Rows[0][0].Quoted {
			t.Fatalf("%+v", a)
		}
		if a := run(`{"find":"o"}`); a.Rows[0][0].Quoted {
			t.Fatalf("%+v", a)
		}
		// A write made in part: refused, and what was made is said.
		a := run(`{"insert":"o","documents":[{"_id":3},{"_id":3},{"_id":4}]}`)
		if a.State != StateError || a.Code != "11000" || a.Affected != 1 || !strings.Contains(a.Failure.Message, "duplicate key") || !strings.Contains(a.Rows[0][0].Text, `"n":1`) {
			t.Fatalf("%+v", a)
		}
		if got := s.Shop(t, `db.o.find().sort({_id: 1}).toArray()`); got != `[{"_id":1,"b":1},{"_id":2},{"_id":3}]` {
			t.Fatal(got)
		}
		if a := run(`{"aggregate":"o","pipeline":[{"$out":"z"}]}`); a.State != StateOK || s.Shop(t, `db.z.countDocuments({})`) != "3" {
			t.Fatalf("%+v", a)
		}
		// Its rights end at the database of the account.
		if a := run(`{"aggregate":"o","pipeline":[{"$out":{"db":"other","coll":"z"}}]}`); a.State != StateError || a.Code != "13" {
			t.Fatalf("%+v", a)
		}
	})
}

func TestMongoDB_AnAnswerIsOneBatch(t *testing.T) {
	mongotest.Each(t, mongoServers, func(t *testing.T, s *mongotest.Server) {
		s.Shop(t, `db.o.insertMany(Array.from({length: 40}, (_, i) => ({_id: i})))`)
		c := connectMongoDB(t, s, "reader", nil)
		few := Limits{Rows: 10, Bytes: 1 << 20, CellBytes: 1 << 10}
		for _, command := range []string{`{"find":"o"}`, `{"aggregate":"o","pipeline":[]}`, `{"aggregate":"o","pipeline":[],"cursor":{}}`} {
			if a := c.Execute(context.Background(), command, few); a.State != StateOK || len(a.Rows) != 10 || !a.Truncated {
				t.Fatalf("%s: %d rows, %+v", command, len(a.Rows), a.Failure)
			}
		}
		few.Rows = 40
		if a := c.Execute(context.Background(), `{"find":"o"}`, few); len(a.Rows) != 40 || a.Truncated {
			t.Fatalf("%d rows, truncated %v", len(a.Rows), a.Truncated)
		}
		if a := c.Execute(context.Background(), `{"find":"o","batchSize":3}`, few); len(a.Rows) != 3 || !a.Truncated {
			t.Fatalf("%d rows, truncated %v", len(a.Rows), a.Truncated)
		}
		if n := s.Ran(t, `"getMore"`); n != 0 {
			t.Fatalf("%d batches more", n)
		}
	})
}

// The target stops by itself a little before the connection is closed on it: the connection stays, and
// a write that had begun is not said to have done nothing.
func TestMongoDB_TheTimeOfACommandEndsAtTheTarget(t *testing.T) {
	mongotest.Each(t, mongoServers, func(t *testing.T, s *mongotest.Server) {
		s.Shop(t, `db.o.insertMany(Array.from({length: 50}, (_, i) => ({_id: i})))`)
		c := connectMongoDB(t, s, "app", writes)
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		a := c.Execute(ctx, `{"update":"o","updates":[{"q":{"$where":"sleep(100) || true"},"u":{"$set":{"z":1}},"multi":true}]}`, limits)
		if a.State != StateError || a.Code != "50" || c.Lost() {
			t.Fatalf("%+v", a)
		}
		read := connectMongoDB(t, s, "reader", nil)
		ctx, cancel = context.WithTimeout(context.Background(), 300*time.Millisecond)
		defer cancel()
		slow := `{"aggregate":"o","pipeline":[` + strings.Repeat(`{"$lookup":{"from":"o","pipeline":[],"as":"x"}},{"$unwind":"$x"},`, 6) + `{"$count":"n"}]}`
		if a := read.Execute(ctx, slow, limits); a.State != StateCancelled || a.Code != "50" || read.Lost() {
			t.Fatalf("%+v", a)
		}
	})
}

func TestMongoDB_StoppedByThePerson(t *testing.T) {
	mongotest.Each(t, mongoServers, func(t *testing.T, s *mongotest.Server) {
		s.Shop(t, `db.o.insertMany(Array.from({length: 50}, (_, i) => ({_id: i})))`)
		for _, c := range []struct {
			mode, command, state, code string
		}{
			{ReadOnly, `{"aggregate":"o","pipeline":[` + strings.Repeat(`{"$lookup":{"from":"o","pipeline":[],"as":"x"}},{"$unwind":"$x"},`, 6) + `{"$count":"n"}]}`, StateCancelled, codeConnectionClosed},
			{ReadWrite, `{"update":"o","updates":[{"q":{"$where":"sleep(100) || true"},"u":{"$set":{"z":1}},"multi":true}]}`, StateUnknown, codeConnectionLost},
		} {
			conn := connectMongoDB(t, s, "app", func(f *proxycore.Fetched) { f.DatabaseMode = c.mode })
			ctx, cancel := context.WithCancel(context.Background())
			time.AfterFunc(300*time.Millisecond, cancel)
			if a := conn.Execute(ctx, c.command, limits); a.State != c.state || a.Code != c.code || !conn.Lost() {
				t.Errorf("%+v", a)
			}
			if a := conn.Execute(context.Background(), `{"ping":1}`, limits); a.State != StateRefused || a.Code != codeConnectionLost {
				t.Errorf("%+v", a)
			}
			cancel()
		}
		c := connectMongoDB(t, s, "app", nil)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if a := c.Execute(ctx, `{"ping":1}`, limits); a.State != StateRefused || a.Code != codeNotSent || c.Lost() {
			t.Fatalf("%+v", a)
		}
	})
}

func TestMongoDB_TheExplorer(t *testing.T) {
	mongotest.Each(t, mongoServers, func(t *testing.T, s *mongotest.Server) {
		name := `a"}<é`
		s.Shop(t, `db.getCollection('a"}<é').createIndex({x: 1}, {unique: true})`)
		c := connectMongoDB(t, s, "reader", nil)
		if got := ask(t, c, c.Explore(workbench.Request{What: workbench.ExploreCollections})); got != `{"name":"a\"}<é","type":"collection"}` {
			t.Fatal(got)
		}
		if got := ask(t, c, c.Explore(workbench.Request{What: workbench.ExploreCollectionIndexes, Collection: name})); !strings.Contains(got, `{"v":2,"key":{"x":1},"name":"x_1","unique":true}`) {
			t.Fatal(got)
		}
		if got := c.Explore(workbench.Request{What: workbench.ExploreSchemas}); got != "" {
			t.Fatal(got)
		}
		// An account with a right on one collection sees that one.
		s.Shop(t, `db.other.insertOne({}).acknowledged`)
		admin := func(expression string) { s.Admin(t, `((db) => (`+expression+`))(db.getSiblingDB("admin"))`) }
		admin(`db.getUser("one") && db.dropUser("one")`)
		admin(`db.getRole("one") && db.dropRole("one")`)
		admin(`db.createRole({role: "one", roles: [], privileges: [{resource: {db: "shop", collection: "other"}, actions: ["find"]}]})`)
		admin(`db.createUser({user: "one", pwd: "app-secret", roles: ["one"]})`)
		one := connectMongoDB(t, s, "one", nil)
		if got := ask(t, one, one.Explore(workbench.Request{What: workbench.ExploreCollections})); got != `{"name":"other","type":"collection"}` {
			t.Fatal(got)
		}
		if c.Transaction() != TransactionIdle || c.Undo() != "" || !strings.HasPrefix(c.Version(), "MongoDB ") {
			t.Fatal(c.Transaction(), c.Undo(), c.Version())
		}
	})
}

func TestMongoDB_WhyItDoesNotOpen(t *testing.T) {
	mongotest.Each(t, mongoServers, func(t *testing.T, s *mongotest.Server) {
		for name, c := range map[string]struct {
			change func(*proxycore.Fetched)
			code   string
		}{
			"no pin":              {func(f *proxycore.Fetched) { f.TLSCertificateSHA256 = "" }, CodeConfiguration},
			"no database":         {func(f *proxycore.Fetched) { f.TargetDatabase = "" }, CodeConfiguration},
			"no mode":             {func(f *proxycore.Fetched) { f.DatabaseMode = "" }, CodeConfiguration},
			"another certificate": {func(f *proxycore.Fetched) { f.TLSCertificateSHA256 = strings.Repeat("a", 64) }, CodePinMismatch},
			"another name":        {func(f *proxycore.Fetched) { f.TargetDomain = "other.example" }, CodePinMismatch},
			"another secret":      {func(f *proxycore.Fetched) { f.Material = []byte("wrong") }, CodeAuthFailed},
			"nobody there":        {func(f *proxycore.Fetched) { f.TargetHost = "127.0.0.1:1" }, CodeUnreachable},
		} {
			_, err := openMongoDB(t, s, "app", c.change)
			var said *proxycore.ScreenFailure
			if !errors.As(err, &said) || said.Code != c.code {
				t.Errorf("%s: %v", name, err)
			}
		}
	})
	for err, code := range map[error]string{targetdial.ErrRefused: CodeAddressRefused, mongoclient.ErrTLSRequired: CodeTLSRequired, mongoclient.ErrAuthMethod: CodeAuthMethod,
		mongoclient.ErrProtocol: CodeTargetError, &mongoclient.ServerError{Code: "1"}: CodeTargetError, mongoclient.ErrConfiguration: CodeConfiguration, errors.New("other"): CodeUnreachable} {
		if got := mongoOpenCode(err); got != code {
			t.Errorf("%v: %s", err, got)
		}
	}
}

// Read by another reader of JSON, a command that names what writes or runs a script is refused, however
// it is written.
func FuzzMongoDB_ReadOnly(f *testing.F) {
	for _, command := range mongoAttacks {
		f.Add(command)
	}
	c := &mongoDB{readOnly: true}
	f.Fuzz(func(t *testing.T, text string) {
		command, err := mongoclient.Parse(text)
		if err != nil || c.refusal(command) != "" {
			return
		}
		var other any
		if err := json.Unmarshal([]byte(text), &other); err != nil {
			t.Fatalf("%q was read as %v: %v", text, command, err)
		}
		var walk func(v any)
		walk = func(v any) {
			switch v := v.(type) {
			case map[string]any:
				for key, value := range v {
					if slices.Contains([]string{"$out", "$merge", "$where", "$function", "$accumulator"}, key) || strings.HasPrefix(key, "$_internal") {
						t.Fatalf("%q leaves with %s", text, key)
					}
					walk(value)
				}
			case []any:
				for _, value := range v {
					walk(value)
				}
			}
		}
		walk(other)
	})
}
