package interfaces

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/binary"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/pkg/workbench/mongotest"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/domain"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/engine"
)

var mongoServers []*mongotest.Server

// newMongoRig is a proxy for native clients of a real server, whose account may write in its database
// whatever the mode: in read_only, the proxy alone keeps it from it.
func newMongoRig(t *testing.T, s *mongotest.Server, mode string, change ...func(*NativeServer)) *nativeRig {
	t.Helper()
	s.Shop(t, `db.t.insertMany([{_id: 1, name: "canary-of-the-data"}, {_id: 2, name: "café"}])`)
	p := &nativePlatform{platform: &platform{}, user: "app", mode: mode, other: &proxycore.Fetched{Type: "password", Material: []byte("app-secret"), TargetHost: s.Addr,
		TargetUser: "app", TargetDatabase: mongotest.Database, TLSCertificateSHA256: s.Fingerprint, TargetDomain: mongotest.ServerName}}
	return startNativeRig(t, "mongodb", &engine.MongoDB{Roots: s.Roots, Dial: (&net.Dialer{}).DialContext}, p, change...)
}

func eachMongo(t *testing.T, run func(t *testing.T, s *mongotest.Server)) {
	mongotest.Each(t, mongoServers, run)
}

// mongosh runs the official shell, as a person does.
func (r *nativeRig) mongosh(s *mongotest.Server, user, ticket, script string, options ...string) string {
	r.t.Helper()
	cmd := s.Client(append([]string{"mongodb://" + r.addr + "/shop?tls=true&authMechanism=PLAIN&maxPoolSize=1&serverSelectionTimeoutMS=5000", "--username", user, "--password=" + ticket, "--tlsCAFile", r.authority}, options...)...)
	cmd.Stdin = strings.NewReader(script)
	timer := time.AfterFunc(time.Minute, func() { _ = cmd.Process.Kill() })
	defer timer.Stop()
	out, _ := cmd.CombinedOutput()
	return string(out)
}

const anyName = "--tlsAllowInvalidHostnames" // the certificate is not for 127.0.0.1

// mo is a client that says exactly what a test wants it to.
type mo struct {
	t    *testing.T
	conn net.Conn
	in   *bufio.Reader
	id   int32
}

func (r *nativeRig) moConnect() *mo {
	r.t.Helper()
	conn, err := tls.Dial("tcp", r.addr, &tls.Config{InsecureSkipVerify: true})
	if err != nil {
		r.t.Fatal(err)
	}
	r.t.Cleanup(func() { _ = conn.Close() })
	_ = conn.SetDeadline(time.Now().Add(40 * time.Second))
	return &mo{t: r.t, conn: conn, in: bufio.NewReader(conn)}
}

func moDocument(command any) []byte {
	var b []byte
	var err error
	if text, ok := command.(string); ok {
		var d bson.D
		if err = bson.UnmarshalExtJSON([]byte(text), false, &d); err == nil {
			b, err = bson.Marshal(d)
		}
	} else {
		b, err = bson.Marshal(command)
	}
	if err != nil {
		panic(fmt.Sprint(command, err))
	}
	return b
}

func (c *mo) frame(op int32, body []byte) []byte {
	c.id += 7
	var out []byte
	for _, n := range []int32{int32(16 + len(body)), c.id, 0, op} {
		out = binary.LittleEndian.AppendUint32(out, uint32(n))
	}
	return append(out, body...)
}

func (c *mo) write(data []byte) {
	c.t.Helper()
	if _, err := c.conn.Write(data); err != nil {
		c.t.Fatal(err)
	}
}

func (c *mo) say(flags uint32, command any) {
	c.t.Helper()
	c.write(c.frame(2013, append(append(binary.LittleEndian.AppendUint32(nil, flags), 0), moDocument(command)...)))
}

// answer reads the answer to the last command, in Extended JSON, or gives EOF.
func (c *mo) answer() string {
	c.t.Helper()
	header := make([]byte, 16)
	if _, err := io.ReadFull(c.in, header); err != nil {
		return "EOF"
	}
	number := func(at int) int32 { return int32(binary.LittleEndian.Uint32(header[at:])) }
	body := make([]byte, number(0)-16)
	if _, err := io.ReadFull(c.in, body); err != nil {
		return "EOF"
	}
	if number(8) != c.id {
		c.t.Errorf("an answer to %d, and %d was asked", number(8), c.id)
	}
	body = body[map[int32]int{2013: 5, 1: 20}[number(12)]:]
	out, err := bson.MarshalExtJSON(bson.Raw(body), false, false)
	if err != nil {
		c.t.Errorf("not a document: %v", err)
	}
	return string(out)
}

func (c *mo) ask(command any) string { c.t.Helper(); c.say(0, command); return c.answer() }

// in is ask, on the database of the account.
func (c *mo) shop(command string) string {
	c.t.Helper()
	return c.ask(command[:len(command)-1] + `,"$db":"shop"}`)
}

func moLogin(user, ticket string) bson.D {
	return bson.D{{Key: "saslStart", Value: 1}, {Key: "mechanism", Value: "PLAIN"}, {Key: "payload", Value: []byte("\x00" + user + "\x00" + ticket)}, {Key: "$db", Value: "$external"}}
}

func (r *nativeRig) moOpen(session string) *mo {
	r.t.Helper()
	c := r.moConnect()
	if got := c.ask(moLogin("app", r.ticket(session))); !strings.Contains(got, `"done":true`) || !strings.Contains(got, `"ok":1.0`) {
		r.t.Fatalf("not open: %s", got)
	}
	return c
}

func TestNativeMongoDB_TheClientReadsAndNothingItRunsIsUnrecorded(t *testing.T) {
	eachMongo(t, func(t *testing.T, s *mongotest.Server) {
		r := newMongoRig(t, s, "read_only")
		s.Shop(t, `db.many.insertMany([...Array(250).keys()].map(i => ({_id: i})))`)
		ticket := r.ticket("s1")
		out := r.mongosh(s, "app", ticket, "db.t.find({_id: {$lte: 2}})\ndb.many.find().toArray().length\nshow collections\ndb.t.insertOne({_id: 9})\ndb.getSiblingDB('admin').getCollection('system.users').find()\ndb.t.countDocuments()\n", anyName)
		contains(t, "the client", out, "canary-of-the-data", "café", "250", "many", "read-only in the bastion", "for the database of its account", "shop> 2\n")
		contains(t, "recorded", r.entries(), `{"find":"t","filter":{"_id":{"$lte":2}}} | outcome ok`, `{"find":"many","filter":{}} | outcome ok | {"getMore":{"$numberLong":`, `"documents":[{"_id":9}],"ordered":true} | outcome refused`, `{"find":"system.users","filter":{},"$db":"admin"} | outcome refused`)
		if entries := r.entries(); strings.Contains(entries, ticket) || strings.Contains(entries, "canary") {
			t.Errorf("recorded: %s", entries)
		}
		contains(t, "audited", r.audited(), "opened")
		if strings.Contains(r.audited(), "canary") || strings.Contains(r.audited(), ticket) {
			t.Errorf("audited: %s", r.audited())
		}
		if got := s.Shop(t, `db.t.countDocuments()`); got != "2" {
			t.Errorf("a read-only session wrote: %s", got)
		}
		for name, c := range map[string]struct{ user, ticket, option, want string }{
			"a ticket that was used": {"app", ticket, anyName, "already used"},
			"the target's secret":    {"app", "app-secret", anyName, "already used"},
			"another user":           {"root", r.ticket("s2"), anyName, "for another user"},
			"another name":           {"app", r.ticket("s3"), "--quiet", "does not match certificate"}, // it checks by itself
		} {
			if out := r.mongosh(s, c.user, c.ticket, "db.t.find()\n", c.option); !strings.Contains(out, c.want) || strings.Contains(out, "canary") {
				t.Errorf("%s: %s", name, out)
			}
		}
		contains(t, "audited", r.audited(), "identity")
	})
}

func TestNativeMongoDB_ReadOnlyWritesNothing(t *testing.T) {
	eachMongo(t, func(t *testing.T, s *mongotest.Server) {
		r := newMongoRig(t, s, "read_only")
		c := r.moOpen("s1")
		before := s.Ran(t, `"t"`)
		for _, command := range []string{
			`{"insert":"t","documents":[{"_id":9}]}`, `{"update":"t","updates":[{"q":{},"u":{"$set":{"a":1}},"multi":true}]}`, `{"delete":"t","deletes":[{"q":{},"limit":0}]}`,
			`{"findAndModify":"t","query":{},"remove":true}`, `{"drop":"t"}`, `{"create":"u"}`, `{"dropDatabase":1}`, `{"createIndexes":"t","indexes":[]}`,
			`{"aggregate":"t","pipeline":[{"$out":"u"}],"cursor":{}}`, `{"aggregate":"t","pipeline":[{"$lookup":{"from":"t","pipeline":[{"$merge":"u"}],"as":"a"}}],"cursor":{}}`,
			`{"find":"t","filter":{"$where":"sleep(1)"}}`, `{"aggregate":"t","pipeline":[{"$project":{"a":{"$function":{"body":"function(){}","args":[],"lang":"js"}}}}],"cursor":{}}`,
			`{"explain":{"delete":"t","deletes":[{"q":{},"limit":0}]}}`, `{"mapReduce":"t","map":"","reduce":"","out":"u"}`, `{"getParameter":"*"}`, `{"usersInfo":1}`, `{"Insert":"t","documents":[{"_id":9}]}`,
			`{"bulkWrite":1,"ops":[{"insert":0,"document":{"_id":9}}],"nsInfo":[{"ns":"shop.t"}]}`,
		} {
			if got := c.shop(command); !strings.Contains(got, `"ok":0.0`) || !strings.Contains(got, "read-only in the bastion") {
				t.Errorf("%s: %s", command, got)
			}
		}
		// The same, where the documents come apart from the command.
		c.write(c.frame(2013, moParts(`{"insert":"t","$db":"shop"}`, "documents", `{"_id":9}`)))
		contains(t, "documents apart", c.answer(), "read-only in the bastion")
		c.write(c.frame(2013, moParts(`{"aggregate":"t","cursor":{},"$db":"shop"}`, "pipeline", `{"$out":"u"}`)))
		contains(t, "a pipeline apart", c.answer(), "read-only in the bastion")
		if got := s.Ran(t, `"t"`); got != before {
			t.Errorf("%d commands reached the target", got-before)
		}
		if got := s.Shop(t, `[db.t.countDocuments(), db.getCollectionNames()]`); got != `[2,["t"]]` {
			t.Errorf("it wrote: %s", got)
		}
		contains(t, "it still reads", c.shop(`{"count":"t"}`), `"n":2`)
	})
}

func moParts(command, name string, documents ...string) []byte {
	var list []byte
	for _, d := range documents {
		list = append(list, moDocument(d)...)
	}
	body := append([]byte{0, 0, 0, 0, 0}, moDocument(command)...)
	body = binary.LittleEndian.AppendUint32(append(body, 1), uint32(4+len(name)+1+len(list)))
	return append(append(append(body, name...), 0), list...)
}

func TestNativeMongoDB_WhatAClientMayDoWithAnAccountThatWrites(t *testing.T) {
	eachMongo(t, func(t *testing.T, s *mongotest.Server) {
		r := newMongoRig(t, s, "read_write")
		out := r.mongosh(s, "app", r.ticket("s1"), "db.t.insertMany([{_id: 3, n: NumberLong(5), d: 1.5}, {_id: 4}])\ndb.t.updateOne({_id: 4}, {$set: {a: 'changed'}})\ndb.t.deleteOne({_id: 2})\ndb.t.find({_id: 4})\ndb.t.insertOne({_id: 3})\n", anyName)
		contains(t, "the client", out, "insertedIds", "modifiedCount: 1", "deletedCount: 1", "a: 'changed'", "E11000")
		contains(t, "recorded", r.entries(), `{"insert":"t","documents":[{"_id":3,"n":{"$numberLong":"5"},"d":1.5},{"_id":4}],"ordered":true} | outcome ok`, `"documents":[{"_id":3}],"ordered":true} | outcome error`)
		if got := s.Shop(t, `db.t.find({}, {_id: 1}).sort({_id: 1}).toArray().map(d => d._id)`); got != "[1,3,4]" {
			t.Fatalf("%s", got)
		}
		c := r.moOpen("s1")
		c.write(c.frame(2013, moParts(`{"insert":"t","ordered":true,"$db":"shop"}`, "documents", `{"_id":5}`, `{"_id":6}`)))
		contains(t, "documents apart", c.answer(), `"n":2`)
		contains(t, "recorded", r.entries(), `{"insert":"t","ordered":true,"documents":[{"_id":5},{"_id":6}]} | outcome ok`)

		// One that is not answered: the next answer is the next command's.
		c.say(1<<1, `{"insert":"t","documents":[{"_id":7}],"writeConcern":{"w":0},"$db":"shop"}`)
		c.say(1<<1, `{"insert":"t","documents":[{"_id":8}],"writeConcern":{"w":0},"$db":"admin"}`) // refused, and not said
		contains(t, "after one without an answer", c.shop(`{"count":"t"}`), `"n":6`)
		contains(t, "recorded", r.entries(), `{"insert":"t","documents":[{"_id":7}],"writeConcern":{"w":0}} | outcome ok`)

		// What is the proxy's to say is not the client's.
		contains(t, "a session and a preference", c.shop(`{"find":"t","filter":{"_id":1},"lsid":{"id":{"$binary":{"base64":"AAAAAAAAAAAAAAAAAAAAAA==","subType":"04"}}},"$readPreference":{"mode":"secondary"}}`), "canary-of-the-data")
		if strings.Contains(r.entries(), "lsid") || s.Ran(t, `"base64":"AAAAAAAAAAAAAAAAAAAAAA=="`) != 0 {
			t.Error("a session of the client's went on")
		}
		for _, command := range []string{
			`{"insert":"t","documents":[{"_id":20}],"txnNumber":{"$numberLong":"1"},"startTransaction":true,"autocommit":false}`, `{"insert":"t","documents":[{"_id":20}],"txnNumber":{"$numberLong":"1"}}`,
			`{"commitTransaction":1}`, `{"abortTransaction":1}`, `{"startSession":1}`, `{"find":"t","$queryOptions":{}}`, `{"find":"t","noCursorTimeout":true}`, `{"explain":{"find":"t","$db":"admin"}}`,
		} {
			contains(t, command, c.shop(command), "does not serve this command")
		}
		for _, command := range []string{`{"insert":"t","documents":[{"_id":21}],"$db":"other"}`, `{"find":"system.users","$db":"admin"}`, `{"listDatabases":1,"$db":"admin"}`, `{"shutdown":1,"$db":"admin"}`} {
			contains(t, command, c.ask(command), "for the database of its account")
			contains(t, "recorded", r.entries(), command+" | outcome refused")
		}
		before := r.entries()
		for _, command := range []any{moLogin("app", "a-second-ticket"), `{"saslContinue":1,"payload":"a-second-ticket","$db":"admin"}`, `{"authenticate":1,"$db":"admin"}`, `{"logout":1,"$db":"shop"}`} {
			contains(t, "another account", c.ask(command), "has its account already")
		}
		contains(t, "hello", c.ask(`{"hello":1,"$db":"shop"}`), `"isWritablePrimary":true`)
		contains(t, "endSessions", c.ask(`{"endSessions":[],"$db":"admin"}`), `{"ok":1.0}`)
		if r.entries() != before {
			t.Errorf("what is not for the target was recorded: %s", strings.TrimPrefix(r.entries(), before))
		}
		contains(t, "a ping", c.ask(`{"ping":1,"$db":"admin"}`), `"ok":1.0`)
		contains(t, "a ping of another", c.ask(`{"ping":1,"$db":"other"}`), "for the database of its account")
		contains(t, "an error of the target", c.shop(`{"aggregate":"t","pipeline":[{"$nothing":1}],"cursor":{}}`), `"ok":0.0`, `"code":40324`)
		if got := s.Shop(t, `db.t.countDocuments({_id: {$gte: 8}})`); got != "0" {
			t.Errorf("a refused command ran: %s", got)
		}
	})
}

func TestNativeMongoDB_ACursorIsItsClientsAlone(t *testing.T) {
	eachMongo(t, func(t *testing.T, s *mongotest.Server) {
		r := newMongoRig(t, s, "read_only")
		s.Shop(t, `db.many.insertMany([...Array(250).keys()].map(i => ({_id: i})))`)
		opened := func() string { return s.Admin(t, `Number(db.serverStatus().metrics.cursor.open.total)`) }
		at := opened()
		open := func(c *mo) string {
			got := c.shop(`{"find":"many","batchSize":2}`)
			var out struct{ Cursor struct{ ID int64 } }
			if err := bson.UnmarshalExtJSON([]byte(got), false, &out); err != nil || out.Cursor.ID == 0 {
				t.Fatalf("%s: %v", got, err)
			}
			return fmt.Sprintf(`{"$numberLong":"%d"}`, out.Cursor.ID)
		}
		c, other := r.moOpen("s1"), r.moOpen("s2")
		id := open(c)
		for name, command := range map[string]string{
			"another client's": `{"getMore":` + id + `,"collection":"many"}`, "a kill of another client's": `{"killCursors":"many","cursors":[` + id + `]}`, "no cursor": `{"killCursors":"many","cursors":[]}`,
		} {
			contains(t, name, other.shop(command), "CursorNotFound")
		}
		contains(t, "of another collection", c.shop(`{"getMore":`+id+`,"collection":"t"}`), "CursorNotFound")
		contains(t, "with a session", c.shop(`{"getMore":`+id+`,"collection":"many","txnNumber":1}`), "does not serve")
		contains(t, "one of the two is not its own", c.shop(`{"killCursors":"many","cursors":[`+id+`,{"$numberLong":"5"}]}`), "CursorNotFound")
		contains(t, "the next", c.shop(`{"getMore":`+id+`,"collection":"many","batchSize":1}`), `[{"_id":2}]`)
		contains(t, "the rest", c.shop(`{"getMore":`+id+`,"collection":"many"}`), `{"_id":249}`, `"id":0`)
		contains(t, "after its end", c.shop(`{"getMore":`+id+`,"collection":"many"}`), "CursorNotFound")
		id = open(c)
		contains(t, "killed", c.shop(`{"killCursors":"many","cursors":[`+id+`]}`), `"cursorsKilled"`)
		contains(t, "after its end", c.shop(`{"getMore":`+id+`,"collection":"many"}`), "CursorNotFound")
		for range 256 {
			open(c)
		}
		contains(t, "one too many", c.shop(`{"find":"many","batchSize":2}`), "too many cursors")
		_ = c.conn.Close()
		waitFor(t, "the cursors to close with their client", func() bool { return opened() == at })
	})
}

func TestNativeMongoDB_NothingButATicketInTLSOpens(t *testing.T) {
	eachMongo(t, func(t *testing.T, s *mongotest.Server) {
		r := newMongoRig(t, s, "read_only")
		clear, err := net.Dial("tcp", r.addr)
		if err != nil {
			t.Fatal(err)
		}
		defer clear.Close()
		in := &mo{t: t, conn: clear, in: bufio.NewReader(clear)}
		in.say(0, `{"hello":1,"$db":"admin"}`)
		if header, _ := io.ReadAll(clear); strings.Contains(string(header), "ismaster") {
			t.Errorf("answered in clear: %q", header)
		}
		c := r.moConnect()
		first := append([]byte("\x00\x00\x00\x00admin.$cmd\x00\x00\x00\x00\x00\xff\xff\xff\xff"), moDocument(`{"ismaster":1,"helloOk":true,"loadBalanced":true}`)...)
		c.write(c.frame(2004, first))
		contains(t, "the first exchange", c.answer(), `"helloOk":true`, `"maxWireVersion":21`)
		contains(t, "before the ticket", c.ask(`{"find":"t","$db":"shop"}`), "needs a ticket first")
		talks := r.moConnect()
		for range maxMongoGreetings {
			talks.ask(`{"hello":1,"$db":"admin"}`)
		}
		if got := talks.askAnyway(`{"hello":1,"$db":"admin"}`); got != "EOF" {
			t.Errorf("it is answered for ever: %s", got)
		}
		contains(t, "another mechanism", c.ask(`{"saslStart":1,"mechanism":"SCRAM-SHA-256","payload":{"$binary":{"base64":"AA==","subType":"00"}},"$db":"admin"}`), "add authMechanism=PLAIN")
		if got := c.answer(); got != "EOF" {
			t.Errorf("it goes on: %s", got)
		}
		for name, command := range map[string]bson.D{"for another": {{Key: "saslStart", Value: 1}, {Key: "mechanism", Value: "PLAIN"}, {Key: "payload", Value: []byte("root\x00app\x00" + r.ticket("s1"))}, {Key: "$db", Value: "admin"}},
			"no user": moLogin("", r.ticket("s1")), "no payload": {{Key: "saslStart", Value: 1}, {Key: "mechanism", Value: "PLAIN"}, {Key: "$db", Value: "admin"}}} {
			contains(t, name, r.moConnect().ask(command), `"ok":0.0`)
		}
		for name, raw := range map[string][]byte{
			"a length that lies": {0xff, 0xff, 0xff, 0x7f, 1, 0, 0, 0, 0, 0, 0, 0, 0xdd, 7, 0, 0}, "a short one": {3, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0, 0, 0xdd, 7, 0, 0},
			"compressed": c.frame(2012, make([]byte, 20)), "a long greeting": c.frame(2013, append([]byte{0, 0, 0, 0, 0}, moDocument(bson.D{{Key: "hello", Value: strings.Repeat("a", 20<<10)}, {Key: "$db", Value: "admin"}})...)),
			"an old query": c.frame(2004, append([]byte("\x00\x00\x00\x00shop.t\x00\x00\x00\x00\x00\xff\xff\xff\xff"), moDocument(`{"hello":1}`)...)), "an old command": c.frame(2004, append([]byte("\x00\x00\x00\x00shop.$cmd\x00\x00\x00\x00\x00\xff\xff\xff\xff"), moDocument(`{"count":"t"}`)...)),
			"no database": c.frame(2013, append([]byte{0, 0, 0, 0, 0}, moDocument(`{"hello":1}`)...)),
		} {
			c := r.moConnect()
			_, _ = c.conn.Write(raw) // it may be closed on before its end
			if got := c.answer(); got != "EOF" {
				t.Errorf("%s: %s", name, got)
			}
		}
		token, err := r.pending.Register(domain.PendingSession{SessionID: "s2", ActorID: "alice", Protocol: "redis", Native: true, ScopeToken: []byte("scope"), ExpiresAt: time.Now().Add(time.Minute)})
		if err != nil {
			t.Fatal(err)
		}
		contains(t, "another engine's ticket", r.moConnect().ask(moLogin("app", token)), "already used", `"code":18`)
		r.p.other.TLSCertificateSHA256 = strings.Repeat("ab", 32)
		contains(t, "another certificate", r.moConnect().ask(moLogin("app", r.ticket("s3"))), "pin_mismatch")
	})
}

func TestNativeMongoDB_WithoutARecorderNothingRunsAndNothingIsShown(t *testing.T) {
	eachMongo(t, func(t *testing.T, s *mongotest.Server) {
		r := newMongoRig(t, s, "read_write")
		c, other := r.moOpen("s1"), r.moOpen("s1")
		r.p.set(true)
		contains(t, "without a recorder", c.shop(`{"insert":"t","documents":[{"_id":"must-not-reach"}]}`), "can no longer be recorded")
		if got := other.answer(); got != "EOF" {
			t.Errorf("the other connection of the session: %s", got)
		}
		if s.Ran(t, "must-not-reach") != 0 {
			t.Fatal("a command nobody recorded reached the target")
		}
		r.p.set(false)
		c = r.moOpen("s2")
		c.say(0, `{"find":"t","filter":{"$where":"sleep(700) || true"},"$db":"shop"}`)
		waitFor(t, "the command to be recorded", func() bool { return strings.HasSuffix(r.entries(), `true"}}`) })
		r.p.set(true)
		if got := c.answer(); strings.Contains(got, "canary") || !strings.Contains(got, "can no longer be recorded") {
			t.Fatalf("%s", got)
		}
	})
}

func TestNativeMongoDB_TheEndOfTheSessionOrOfTheClientStopsWhatRuns(t *testing.T) {
	eachMongo(t, func(t *testing.T, s *mongotest.Server) {
		r := newMongoRig(t, s, "read_write")
		running := func() bool {
			return s.Admin(t, `db.getSiblingDB("admin").aggregate([{$currentOp: {allUsers: true}}, {$match: {"command.comment": "slow"}}]).toArray().length`) != "0"
		}
		slow := `{"find":"t","filter":{"$where":"sleep(20000) || true"},"comment":"slow","$db":"shop"}`
		c := r.moOpen("s1")
		c.say(0, slow)
		waitFor(t, "the command to run", running)
		started, rec := time.Now(), httptest.NewRecorder()
		r.control.Routes().ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/internal/v1/revoke-session", strings.NewReader(`{"session_id":"s1","ttl_seconds":300}`)))
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"connections_cut":1`) || time.Since(started) > 2*time.Second {
			t.Fatalf("%d %s after %s", rec.Code, rec.Body, time.Since(started))
		}
		contains(t, "the client", c.answer(), "the session was ended")
		waitFor(t, "it to stop", func() bool { return !running() })
		broken := r.moOpen("s4")
		broken.say(0, slow)
		waitFor(t, "the command to run", running)
		broken.write(broken.frame(2013, []byte{0, 0, 0, 0}))
		broken.id -= 7 // the answer is to the command
		contains(t, "one that breaks the protocol meanwhile", broken.answer(), `"ok":0.0`, "malformed")
		waitFor(t, "it to stop", func() bool { return !running() })
		left := r.moOpen("s2")
		left.say(0, slow)
		waitFor(t, "the command to run", running)
		_ = left.conn.Close()
		waitFor(t, "it to stop", func() bool { return !running() })
	})
}

func TestNativeMongoDB_ItsBounds(t *testing.T) {
	eachMongo(t, func(t *testing.T, s *mongotest.Server) {
		r := newMongoRig(t, s, "read_only")
		s.Shop(t, `db.large.insertMany([...Array(20).keys()].map(i => ({_id: i, a: "a".repeat(1 << 20)})))`)
		s.Shop(t, `db.largest.insertOne({_id: 1, a: "a".repeat(16 * 1024 * 1024 - 100)})`)
		c := r.moOpen("s1")
		// The batches of the target are of 16 MiB, and so is a document: both go through.
		c.say(0, `{"find":"large","$db":"shop"}`)
		if got := c.answer(); len(got) < 15<<20 || !strings.Contains(got, `"ok":1.0`) {
			t.Errorf("a whole batch: %d bytes, %.300s", len(got), got)
		}
		if got := c.shop(`{"find":"largest"}`); len(got) < 16<<20-100 {
			t.Errorf("a document as large as they are: %d bytes, %.300s", len(got), got)
		}
		contains(t, "a larger answer", c.shop(`{"aggregate":"large","pipeline":[{"$group":{"_id":null,"all":{"$push":"$a"}}},{"$limit":1}],"cursor":{}}`), `"ok":0.0`)
		contains(t, "a read out of its time", c.shop(`{"aggregate":"large","pipeline":[{"$project":{"b":{"$sum":{"$map":{"input":{"$range":[0,500000]},"in":{"$multiply":["$$this",2]}}}}}}],"cursor":{},"maxTimeMS":20}`), `"code":50`)
		contains(t, "recorded", r.entries(), `"maxTimeMS":20} | outcome cancelled`)
		contains(t, "it goes on", c.shop(`{"count":"t"}`), `"n":2`)
		before := r.entries()
		contains(t, "a long command", c.shop(`{"find":"t","filter":{"a":"`+strings.Repeat("a", 256<<10)+`","too-long":1}}`), "longer than what the bastion records")
		contains(t, "one that is not text", c.ask(bson.D{{Key: "find", Value: "t"}, {Key: "comment", Value: "not-text-\xff"}, {Key: "$db", Value: "shop"}}), "not UTF-8")
		if r.entries() != before || s.Ran(t, "too-long") != 0 || s.Ran(t, "not-text-") != 0 {
			t.Error("a command that cannot be recorded was sent")
		}
		r.settings.MemoryWait = 50 * time.Millisecond
		release, err := r.memory.Acquire(context.Background(), 60<<20)
		if err != nil {
			t.Fatal(err)
		}
		contains(t, "no memory", c.shop(`{"count":"t"}`), "no memory left")
		release()
		deep := bson.D{{Key: "a", Value: 1}}
		for range 250 {
			deep = bson.D{{Key: "a", Value: deep}}
		}
		twice := bson.D{{Key: "find", Value: "t"}, {Key: "filter", Value: bson.D{}}, {Key: "filter", Value: bson.D{}}, {Key: "$db", Value: "shop"}}
		for name, raw := range map[string][]byte{
			"too deep": append([]byte{0, 0, 0, 0, 0}, moDocument(bson.D{{Key: "find", Value: "t"}, {Key: "filter", Value: deep}, {Key: "$db", Value: "shop"}})...), "a field twice": append([]byte{0, 0, 0, 0, 0}, moDocument(twice)...),
			"a list twice": append(moParts(`{"insert":"t","$db":"shop"}`, "documents", `{"_id":9}`), moParts(`{"a":1}`, "documents", `{"_id":9}`)[4+1+len(moDocument(`{"a":1}`)):]...), "a list that is there already": moParts(`{"insert":"t","documents":[],"$db":"shop"}`, "documents", `{"_id":9}`),
			"two commands": append(append([]byte{0, 0, 0, 0, 0}, moDocument(`{"count":"t","$db":"shop"}`)...), append([]byte{0}, moDocument(`{"drop":"t"}`)...)...), "a checksum": append([]byte{1, 0, 0, 0, 0}, moDocument(`{"count":"t","$db":"shop"}`)...),
			"one of the proxy's fields first": append([]byte{0, 0, 0, 0, 0}, moDocument(`{"lsid":1,"drop":"t","$db":"shop"}`)...), "the database first": append([]byte{0, 0, 0, 0, 0}, moDocument(`{"$db":"shop","drop":"t"}`)...),
			"nothing": {0, 0, 0, 0}, "a list cut": moParts(`{"insert":"t","$db":"shop"}`, "documents", `{"_id":9}`)[:60],
		} {
			c := r.moOpen("s4")
			c.write(c.frame(2013, raw))
			if got := c.answer(); got != "EOF" && !strings.Contains(got, "malformed") {
				t.Errorf("%s: %s", name, got)
			}
		}
		for range domain.MaxSessionStatements {
			r.budgets.Spend("s1", 0)
		}
		contains(t, "too many", c.shop(`{"count":"t"}`), "as many commands as it may")

		r = newMongoRigAgain(t, s, "read_write")
		r.settings.MaxTimeout = 600 * time.Millisecond
		slow := r.moOpen("s3")
		contains(t, "a command that lasts", slow.shop(`{"find":"t","filter":{"$where":"sleep(5000) || true"}}`), `"ok":0.0`, `"code":50`)
		contains(t, "it goes on", slow.shop(`{"count":"t"}`), `"n":2`)
		contains(t, "one that says it may last", slow.shop(`{"find":"t","filter":{"$where":"sleep(5000) || true"},"maxTimeMS":60000}`), "longer than the bastion allows")
		if got := slow.answer(); got != "EOF" {
			t.Errorf("it goes on, and the target does not answer: %s", got)
		}
	})
}

func newMongoRigAgain(t *testing.T, s *mongotest.Server, mode string, change ...func(*NativeServer)) *nativeRig {
	s.Shop(t, `db.t.drop()`)
	return newMongoRig(t, s, mode, change...)
}

// A driver has a connection of its own to watch the server, and shows no ticket there.
func TestNativeMongoDB_AConnectionWithoutATicketOnlyWatches(t *testing.T) {
	eachMongo(t, func(t *testing.T, s *mongotest.Server) {
		var native *NativeServer
		counted := func() (entries, watches int) {
			native.mu.Lock()
			defer native.mu.Unlock()
			for _, n := range native.mongoWatches {
				watches += n
			}
			return native.total, watches
		}
		r := newMongoRig(t, s, "read_only", func(n *NativeServer) { n.EntryTime, native = 400*time.Millisecond, n })
		hello := `{"hello":1,"$db":"admin"}`
		alone := r.moConnect()
		contains(t, "at first", alone.ask(hello), "isWritablePrimary")
		for range maxMongoGreetings/2 - 1 { // a driver that watches as often as it may
			alone.ask(hello)
		}
		started := time.Now()
		if got := alone.answer(); got != "EOF" || time.Since(started) > 5*time.Second {
			t.Errorf("a connection that shows nothing goes on: %s", got)
		}
		var watching []*mo
		for range maxMongoWatches + 2 {
			watching = append(watching, r.moConnect())
		}
		c := r.moOpen("s1")
		time.Sleep(1500 * time.Millisecond) // more than twice what a silence may last elsewhere
		still := 0
		for _, w := range watching {
			if strings.Contains(w.askAnyway(hello), "isWritablePrimary") {
				still++
			}
		}
		if still != maxMongoWatches {
			t.Errorf("%d watch beside one that showed its ticket", still)
		}
		if entries, watches := counted(); entries != 0 || watches != maxMongoWatches {
			t.Errorf("%d still have to show a ticket, %d watch", entries, watches)
		}
		contains(t, "the client itself", c.shop(`{"count":"t"}`), `"n":2`)
		var one *mo
		for _, w := range watching {
			if strings.Contains(w.askAnyway(hello), "isWritablePrimary") {
				one = w
			}
		}
		one.say(0, moLogin("app", r.ticket("s2")))
		if got := one.answer(); got != "EOF" {
			t.Errorf("one that watches does more: %s", got)
		}
		next := r.moConnect() // it has the place of the one that left
		time.Sleep(700 * time.Millisecond)
		contains(t, "another watches", next.askAnyway(hello), "isWritablePrimary")
		_ = c.conn.Close()
		waitFor(t, "those that watch to end with it", func() bool {
			for _, w := range watching {
				if w.askAnyway(hello) != "EOF" {
					return false
				}
			}
			return true
		})

		c, silent := r.moOpen("s3"), r.moConnect()
		waitFor(t, "it to watch", func() bool { _, watches := counted(); return watches == 1 })
		_ = c.conn.Close()
		waitFor(t, "one that says nothing to end too", func() bool { _, watches := counted(); return watches == 0 })
		if got := silent.answer(); got != "EOF" {
			t.Errorf("%s", got)
		}
	})
}

func (c *mo) askAnyway(command string) string {
	if _, err := c.conn.Write(c.frame(2013, append([]byte{0, 0, 0, 0, 0}, moDocument(command)...))); err != nil {
		return "EOF"
	}
	return c.answer()
}
