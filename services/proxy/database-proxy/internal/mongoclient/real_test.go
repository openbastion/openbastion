package mongoclient

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"github.com/openbastion/openbastion/pkg/tlspin"
	"github.com/openbastion/openbastion/pkg/workbench/mongotest"
	"github.com/openbastion/openbastion/pkg/workbench/pgtest"
)

var servers []*mongotest.Server

func TestMain(m *testing.M) { os.Exit(mongotest.Main(m, &servers)) }

var wide = Limits{Rows: 1000, Bytes: 4 << 20, CellBytes: 64 << 10}

func config(t testing.TB, s *mongotest.Server, user string) Config {
	t.Helper()
	pinned, err := tlspin.ServerConfig(s.Fingerprint, s.Roots, mongotest.ServerName)
	if err != nil {
		t.Fatal(err)
	}
	return Config{Address: s.Addr, User: user, Database: mongotest.Database, TLS: pinned, Dial: (&net.Dialer{}).DialContext}
}

func dial(t testing.TB, cfg Config, password string) (*Conn, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, err := Open(ctx, cfg, []byte(password))
	if err == nil {
		t.Cleanup(c.Close)
	}
	return c, err
}

func open(t testing.TB, s *mongotest.Server) *Conn {
	t.Helper()
	c, err := dial(t, config(t, s, "app"), "app-secret")
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func parse(t testing.TB, text string) bson.D {
	t.Helper()
	command, err := Parse(text)
	if err != nil {
		t.Fatalf("%s: %v", text, err)
	}
	return command
}

func run(t testing.TB, c *Conn, text string) *Reply {
	t.Helper()
	r, err := c.Do(context.Background(), parse(t, text), wide)
	if err != nil {
		t.Fatalf("%s: %v", text, err)
	}
	return r
}

func texts(r *Reply) string {
	var all []string
	for _, v := range r.Values {
		all = append(all, v.Text)
	}
	return strings.Join(all, "\n")
}

func TestReal_ReadsAndWrites(t *testing.T) {
	mongotest.Each(t, servers, func(t *testing.T, s *mongotest.Server) {
		c := open(t, s)
		if !strings.HasPrefix(c.ServerVersion(), "MongoDB "+strings.TrimPrefix(s.Flavour, "mongo")+".") {
			t.Fatal(c.ServerVersion())
		}
		if r := run(t, c, `{"insert":"o","documents":[{"_id":1,"a":"é\"<"},{"_id":2}]}`); r.Changed != 2 || r.Whole.Text != `{"n":2,"ok":1.0}` {
			t.Fatalf("%+v", r)
		}
		if got := texts(run(t, c, `{"find":"o","sort":{"_id":1}}`)); got != "{\"_id\":1,\"a\":\"é\\\"<\"}\n{\"_id\":2}" {
			t.Fatal(got)
		}
		if got := texts(run(t, c, `{"distinct":"o","key":"_id"}`)); got != "1\n2" {
			t.Fatal(got)
		}
		if got := s.Shop(t, `db.o.countDocuments({})`); got != "2" {
			t.Fatal(got)
		}
	})
}

// Every type of value goes out and comes back the same: what is shown can be written again.
func TestReal_AValueComesBackAsItWas(t *testing.T) {
	mongotest.Each(t, servers, func(t *testing.T, s *mongotest.Server) {
		c := open(t, s)
		s.Shop(t, `db.o.insertOne({_id: 1, i: Int32(5), l: Long("9007199254740993"), small: Long(5), d: Double(1), half: 0.1, big: 1e300, nan: NaN, inf: -Infinity, zero: -0.0,
			dec: Decimal128("1.10"), oid: ObjectId("0123456789abcdef01234567"), at: ISODate("2024-02-03T04:05:06.007Z"), old: ISODate("1950-01-01T00:00:00Z"), ts: Timestamp({t: 7, i: 9}),
			bin: BinData(0, "AAH/"), uuid: UUID("00112233-4455-6677-8899-aabbccddeeff"), re: /a"b/i, code: Code("f()"), scoped: Code("f()", {x: Long(1)}), n: null, b: true, min: MinKey(), max: MaxKey(),
			arr: [1, [Long(2)], {}], sub: {"": 1, "a.b": "\u0001\u2028"}})`)
		shown := texts(run(t, c, `{"find":"o"}`))
		for _, want := range []string{`"i":5,`, `"l":{"$numberLong":"9007199254740993"}`, `"small":{"$numberLong":"5"}`, `"d":1.0,`, `"half":0.1,`, `"big":1e+300`, `"zero":-0.0`, `"dec":{"$numberDecimal":"1.10"}`,
			`"at":{"$date":"2024-02-03T04:05:06.007Z"}`, `"old":{"$date":{"$numberLong":"-631152000000"}}`, `"ts":{"$timestamp":{"t":7,"i":9}}`, `"bin":{"$binary":{"base64":"AAH/","subType":"00"}}`} {
			if !strings.Contains(shown, want) {
				t.Errorf("%s is not in %s", want, shown)
			}
		}
		run(t, c, `{"insert":"p","documents":[`+shown+`]}`)
		types := func(name string) string {
			return s.Shop(t, `db.`+name+`.aggregate([{$project: {t: {$map: {input: {$objectToArray: "$$ROOT"}, in: {$type: "$$this.v"}}}, n: {$bsonSize: "$$ROOT"}}}]).toArray()`)
		}
		if got, want := types("p"), types("o"); got != want {
			t.Fatalf("%s\nwas\n%s", got, want)
		}
		if got, want := s.Shop(t, `EJSON.stringify(db.p.findOne(), {relaxed: false})`), s.Shop(t, `EJSON.stringify(db.o.findOne(), {relaxed: false})`); got != want {
			t.Fatalf("%s\nwas\n%s", got, want)
		}
	})
}

// A target keeps strings that are not text. They are shown, and said not to be what the target holds:
// writing them back would change them.
func TestReal_WhatIsNotTextIsSaid(t *testing.T) {
	mongotest.Each(t, servers, func(t *testing.T, s *mongotest.Server) {
		c := open(t, s)
		insert := bson.D{{Key: "insert", Value: "o"}, {Key: "documents", Value: bson.A{bson.D{{Key: "_id", Value: 1}, {Key: "a", Value: "x\xffy"}}, bson.D{{Key: "_id", Value: 2}, {Key: "a", Value: "\uFFFD"}}}}}
		if r, err := c.Do(context.Background(), insert, wide); err != nil || r.Changed != 2 {
			t.Fatalf("%+v %v", r, err)
		}
		r := run(t, c, `{"find":"o","sort":{"_id":1}}`)
		if want := []Text{{Text: `{"_id":1,"a":"x�y"}`, Lossy: true}, {Text: `{"_id":2,"a":"�"}`}}; !slices.Equal(r.Values, want) {
			t.Fatalf("%+v", r.Values)
		}
	})
}

func TestReal_TheAnswerIsBounded(t *testing.T) {
	mongotest.Each(t, servers, func(t *testing.T, s *mongotest.Server) {
		c := open(t, s)
		s.Shop(t, `db.o.insertMany(Array.from({length: 30}, (_, i) => ({_id: i, big: "x".repeat(300000)})))`)
		limits := Limits{Rows: 5, Bytes: 1 << 20, CellBytes: 1000}
		r, err := c.Do(context.Background(), parse(t, `{"find":"o","batchSize":20}`), limits)
		if err != nil || len(r.Values) != 5 || !r.Truncated || r.Count != 20 || !r.Values[4].Cut || len(r.Values[4].Text) != 1000 {
			t.Fatalf("%v %+v", err, r)
		}
		limits = Limits{Rows: 1000, Bytes: 2500, CellBytes: 1000}
		if r, err = c.Do(context.Background(), parse(t, `{"find":"o"}`), limits); err != nil || len(r.Values) != 2 || !r.Truncated {
			t.Fatalf("%v %+v", err, r)
		}
		// The first left a cursor open: the target no longer holds it.
		if got := s.Admin(t, `Number(db.serverStatus().metrics.cursor.open.total)`); got != "0" {
			t.Fatalf("%s cursors stay open", got)
		}
		if got := texts(run(t, c, `{"find":"o","projection":{"_id":1},"limit":2,"sort":{"_id":1}}`)); got != "{\"_id\":0}\n{\"_id\":1}" {
			t.Fatal(got)
		}
	})
}

func TestReal_ARefusalIsSaidAndTheConnectionStays(t *testing.T) {
	mongotest.Each(t, servers, func(t *testing.T, s *mongotest.Server) {
		c := open(t, s)
		var server *ServerError
		for text, code := range map[string]string{`{"nosuch":1}`: "59", `{"find":"o","filter":{"$nosuch":1}}`: "2", `{"dropUser":"reader"}`: "13"} {
			if _, err := c.Do(context.Background(), parse(t, text), wide); !errors.As(err, &server) || server.Code != code || server.Message == "" {
				t.Errorf("%s: %v", text, err)
			}
		}
		r := run(t, c, `{"insert":"o","documents":[{"_id":1},{"_id":1}]}`)
		if r.Failure == nil || r.Failure.Code != "11000" || !strings.Contains(r.Failure.Message, "duplicate key") || r.Changed != 1 {
			t.Fatalf("%+v", r)
		}
	})
}

// The target stops what runs when the connection leaves.
func TestReal_StoppedStopsAtTheTarget(t *testing.T) {
	mongotest.Each(t, servers, func(t *testing.T, s *mongotest.Server) {
		c := open(t, s)
		s.Shop(t, `db.o.insertMany(Array.from({length: 300}, (_, i) => ({_id: i})))`)
		ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		defer cancel()
		if _, err := c.Do(ctx, parse(t, `{"find":"o","filter":{"$where":"sleep(100) || true"}}`), wide); !errors.Is(err, ErrConnectionLost) || !c.Broken() {
			t.Fatal(err)
		}
		running := `db.getSiblingDB("admin").aggregate([{$currentOp: {}}, {$match: {appName: "openbastion", active: true}}]).toArray().length`
		for i := 0; s.Admin(t, running) != "0"; i++ {
			if i == 40 {
				t.Fatal("it still runs")
			}
			time.Sleep(100 * time.Millisecond)
		}
		if _, err := c.Do(context.Background(), parse(t, `{"ping":1}`), wide); !errors.Is(err, ErrClosed) {
			t.Fatal(err)
		}
	})
}

func TestReal_WhoIsRefused(t *testing.T) {
	mongotest.Each(t, servers, func(t *testing.T, s *mongotest.Server) {
		s.Admin(t, `db.getSiblingDB("admin").getUser("old") && db.getSiblingDB("admin").dropUser("old")`)
		s.Admin(t, `db.getSiblingDB("admin").createUser({user: "old", pwd: "app-secret", roles: [], mechanisms: ["SCRAM-SHA-1"]})`)
		other, err := tlspin.ServerConfig(strings.Repeat("a", 64), s.Roots, mongotest.ServerName)
		if err != nil {
			t.Fatal(err)
		}
		pinned := config(t, s, "app")
		pinned.TLS = other
		for name, c := range map[string]struct {
			cfg      Config
			password string
			want     error
		}{
			"a wrong password":    {config(t, s, "app"), "wrong", ErrAuthFailed},
			"nobody":              {config(t, s, "nobody"), "app-secret", ErrAuthFailed},
			"an older mechanism":  {config(t, s, "old"), "app-secret", ErrAuthMethod},
			"another certificate": {pinned, "app-secret", ErrTLSVerification},
		} {
			if _, err := dial(t, c.cfg, c.password); !errors.Is(err, c.want) {
				t.Errorf("%s: %v", name, err)
			}
		}
	})
}

func TestReal_ServersThatWantSomethingElse(t *testing.T) {
	if len(servers) == 0 {
		t.Skip("no MongoDB programs on this machine")
	}
	t.Run("no TLS", func(t *testing.T) {
		_, _, roots, fingerprint, err := pgtest.Certificate()
		if err != nil {
			t.Fatal(err)
		}
		addr := mongotest.Clear(t)
		pinned, err := tlspin.ServerConfig(fingerprint, roots, mongotest.ServerName)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := dial(t, Config{Address: addr, User: "app", Database: "shop", TLS: pinned, Dial: (&net.Dialer{}).DialContext}, "app-secret"); !errors.Is(err, ErrTLSRequired) {
			t.Fatal(err)
		}
	})
	t.Run("a client certificate", func(t *testing.T) {
		if _, err := dial(t, config(t, mongotest.WantsCertificate(t), "app"), "app-secret"); !errors.Is(err, ErrAuthMethod) {
			t.Fatal(err)
		}
	})
}

// Nothing of the environment changes where the client goes, or as whom.
func TestReal_TheEnvironmentChangesNothing(t *testing.T) {
	mongotest.Each(t, servers, func(t *testing.T, s *mongotest.Server) {
		home := t.TempDir()
		if err := os.WriteFile(filepath.Join(home, ".mongorc.js"), []byte("quit()"), 0o600); err != nil {
			t.Fatal(err)
		}
		for name, value := range map[string]string{"HOME": home, "MONGODB_URI": "mongodb://127.0.0.1:1/other", "SSL_CERT_FILE": "/nonexistent", "HTTPS_PROXY": "http://127.0.0.1:1", "ALL_PROXY": "socks5://127.0.0.1:1"} {
			t.Setenv(name, value)
		}
		if got := run(t, open(t, s), `{"connectionStatus":1}`).Whole.Text; !strings.Contains(got, `{"user":"app","db":"admin"}`) {
			t.Fatal(got)
		}
	})
}

func TestReal_AnAnswerIsRelayedAsItIs(t *testing.T) {
	mongotest.Each(t, servers, func(t *testing.T, s *mongotest.Server) {
		s.Shop(t, `db.t.insertMany([...Array(250).keys()].map(i => ({_id: i, a: "a".repeat(100)})))`)
		left := func() string { return s.Admin(t, `Number(db.serverStatus().metrics.cursor.open.total)`) }
		before := left()
		c := open(t, s)
		r, err := c.Relay(t.Context(), parse(t, `{"find":"t","batchSize":2}`), 1<<20)
		if err != nil || r.Cursor == 0 || r.Collection != "shop.t" || !r.Listed || r.Count != 2 || bson.Raw(r.Raw).Validate() != nil || bson.Raw(r.Raw).Lookup("cursor", "id").Int64() != r.Cursor {
			t.Fatalf("%+v %v", r, err)
		}
		next := bson.D{{Key: "getMore", Value: r.Cursor}, {Key: "collection", Value: "t"}, {Key: "batchSize", Value: 3}}
		more, err := c.Relay(t.Context(), next, 1<<20)
		if err != nil || more.Count != 3 || more.Cursor != r.Cursor {
			t.Fatalf("%+v %v", more, err)
		}
		if left() == before {
			t.Error("the cursor is closed before its client reads it all")
		}
		c.Leave(map[int64]string{r.Cursor: r.Collection})
		if got := left(); got != before {
			t.Errorf("%s cursors are open", got)
		}
		if r, err := c.Relay(t.Context(), parse(t, `{"find":"t"}`), 1<<10); !errors.Is(err, ErrReplyTooLarge) || r != nil {
			t.Errorf("a long answer: %+v %v", r, err)
		}
		if got := left(); got != before {
			t.Errorf("the cursor of an answer that is not given stays open: %s", got)
		}
		r, err = c.Relay(t.Context(), parse(t, `{"nothing":1}`), 1<<20)
		var refused *ServerError
		if !errors.As(err, &refused) || refused.Code != "59" || bson.Raw(r.Raw).Lookup("code").AsInt64() != 59 {
			t.Errorf("a refusal: %+v %v", r, err)
		}
		if got := run(t, c, `{"count":"t"}`); !strings.Contains(got.Whole.Text, "250") {
			t.Errorf("it does not go on: %+v", got)
		}
	})
}
