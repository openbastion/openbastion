package infrastructure

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/pgclient"
	"github.com/openbastion/openbastion/pkg/targetdial"
	"github.com/openbastion/openbastion/pkg/tlspin"
	"github.com/openbastion/openbastion/services/vault/password-vault/internal/application"
)

// The pair of the guide, on a real server, with a table the profile may write.
const sessionPair = `CREATE ROLE maker LOGIN CREATEROLE PASSWORD 'pw';
CREATE ROLE "App ""rw\" NOLOGIN;
GRANT "App ""rw\" TO maker WITH ADMIN OPTION, INHERIT FALSE, SET FALSE;
CREATE TABLE orders (id int); INSERT INTO orders VALUES (7);
GRANT ALL ON orders TO "App ""rw\"; GRANT CREATE ON SCHEMA public TO PUBLIC;`

type madeRig struct {
	PostgresCreators
	target application.CreatorTarget
	mu     sync.Mutex
	known  []string
}

func sessionRig(t *testing.T) *madeRig {
	t.Helper()
	c, target := creators(t)
	target.Profile = `App "rw\`
	r := &madeRig{PostgresCreators: c, target: target}
	r.Unknown = func(_ context.Context, roles []string) (unknown []string, _ error) {
		r.mu.Lock()
		defer r.mu.Unlock()
		for _, role := range roles {
			if !slices.Contains(r.known, role) {
				unknown = append(unknown, role)
			}
		}
		return unknown, nil
	}
	clean := `DO $$ DECLARE r name; BEGIN
FOR r IN SELECT rolname FROM pg_roles WHERE rolname LIKE 'ob\_%' OR rolname IN ('maker', 'App "rw\') ORDER BY rolname DESC LOOP
EXECUTE format('REASSIGN OWNED BY %I TO postgres; DROP OWNED BY %I', r, r); END LOOP;
FOR r IN SELECT rolname FROM pg_roles WHERE rolname LIKE 'ob\_%' LOOP EXECUTE format('DROP ROLE %I', r); END LOOP; END $$;
DROP ROLE IF EXISTS maker; DROP ROLE IF EXISTS "App ""rw\"; DROP TABLE IF EXISTS orders, kept, own; DROP FUNCTION IF EXISTS made();`
	creatorServer.Psql(t, sessionPair)
	t.Cleanup(func() { creatorServer.Psql(t, clean) })
	return r
}

func (r *madeRig) create(t *testing.T, n int, password string) (string, error) {
	t.Helper()
	role := fmt.Sprintf("ob_%032x", n)
	r.mu.Lock()
	r.known = append(r.known, role)
	r.mu.Unlock()
	return role, r.CreateAccount(context.Background(), r.target, []byte("pw"), application.NewSessionAccount{Role: role, Password: []byte(password), ValidFor: time.Hour})
}

// open connects to database as a person who holds the password would, straight to the server.
func (r *madeRig) connect(t *testing.T, database, user, password string) (*pgclient.Conn, error) {
	t.Helper()
	config, err := tlspin.ServerConfig(r.target.TLSCertificateSHA256, r.Roots, r.target.ServerName)
	if err != nil {
		t.Fatal(err)
	}
	dialer := targetdial.Dialer{Policy: r.Policy, Timeout: 5 * time.Second}
	conn, err := pgclient.Open(context.Background(), pgclient.Config{Address: r.target.Host, User: user, Database: database, ApplicationName: "psql", TLS: config, Dial: dialer.DialContext}, []byte(password))
	if err == nil {
		t.Cleanup(conn.Close)
	}
	return conn, err
}

func ask(conn *pgclient.Conn, statement string) (string, error) {
	r, err := conn.Execute(context.Background(), statement, pgclient.Limits{Rows: 10, Bytes: 4096, CellBytes: 1024})
	if err != nil || len(r.Rows) == 0 {
		return "", err
	}
	return r.Rows[0][0].Text, nil
}

func must(t *testing.T, conn *pgclient.Conn, statements ...string) {
	t.Helper()
	for _, s := range statements {
		if _, err := ask(conn, s); err != nil {
			t.Fatalf("%s: %v", s, err)
		}
	}
}

func (r *madeRig) remove(role string) error {
	return r.RemoveAccount(context.Background(), r.target, []byte("pw"), role)
}

func roles(t *testing.T) string {
	return strings.TrimSpace(creatorServer.Psql(t, `SELECT count(*) FROM pg_roles WHERE rolname LIKE 'ob\_%'`))
}

// ADR-0240 §9 to §12: what is made is the profile and no more, bounded by the target itself; then it is gone.
func TestSessionAccount_IsTheProfileForOneConnection_ThenIsGone(t *testing.T) {
	r := sessionRig(t)
	const password = "canary-password-of-the-session"
	role, err := r.create(t, 1, password)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(creatorServer.Psql(t, `SELECT rolcanlogin, rolinherit, rolsuper, rolcreatedb, rolcreaterole, rolreplication, rolbypassrls, rolconnlimit,
		rolvaliduntil BETWEEN now() + interval '59 minutes' AND now() + interval '61 minutes' FROM pg_roles WHERE rolname = '`+role+`'`)); got != "t|f|f|f|f|f|f|1|t" {
		t.Errorf("the role is %s", got)
	}
	conn, err := r.connect(t, "postgres", role, password)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := ask(conn, `SELECT current_user || ' ' || session_user || ' ' || (SELECT id FROM orders)`); err != nil || got != r.target.Profile+" "+role+" 7" {
		t.Errorf("the session is %q, %v", got, err)
	}
	must(t, conn, `CREATE TABLE kept (id int)`)
	if _, err := r.connect(t, "postgres", role, password); err == nil {
		t.Error("a second connection was let in")
	}
	for _, more := range []string{`ALTER ROLE ` + role + ` CONNECTION LIMIT 5`, `ALTER ROLE ` + role + ` VALID UNTIL 'infinity'`, `GRANT "App ""rw\" TO maker WITH INHERIT TRUE`, `CREATE ROLE other`} {
		if _, err := ask(conn, more); err == nil {
			t.Errorf("the session may do %s", more)
		}
	}
	must(t, conn, `SET ROLE NONE`)
	if _, err := ask(conn, `GRANT "App ""rw\" TO maker`); err == nil {
		t.Error("the session may give the rights of the profile")
	}
	// A password of its own, and what it owns itself: neither outlives it.
	must(t, conn, `ALTER ROLE `+role+` PASSWORD 'another'`, `CREATE TABLE own (id int)`, `CREATE FUNCTION made() RETURNS int LANGUAGE sql AS 'SELECT 1'`)
	if err := r.remove(role); err != nil {
		t.Fatal(err)
	}
	if _, err := ask(conn, `SELECT 1`); err == nil {
		t.Error("the open connection survived the account")
	}
	for _, p := range []string{password, "another"} {
		if _, err := r.connect(t, "postgres", role, p); err == nil {
			t.Error("the account still opens the database")
		}
	}
	if got := roles(t); got != "0" {
		t.Errorf("%s roles are left", got)
	}
	if got := creatorServer.Psql(t, `SELECT string_agg(tablename || '=' || tableowner, ',' ORDER BY tablename) FROM pg_tables WHERE tablename IN ('kept', 'own')`); strings.TrimSpace(got) != `kept=App "rw\,own=App "rw\` {
		t.Errorf("what the session made belongs to %s", got)
	}
	// The creator is left as the administrator made it.
	if got := strings.TrimSpace(creatorServer.Psql(t, `SELECT count(*), bool_and(admin_option), bool_or(inherit_option), bool_or(set_option) FROM pg_auth_members WHERE member = 'maker'::regrole`)); got != "1|t|f|f" {
		t.Errorf("the creator now holds %s", got)
	}
	if err := r.remove(role); err != nil {
		t.Errorf("removed twice: %v", err)
	}
	if creatorServer.Received(t, password) {
		t.Error("the password is in the log of the server")
	}
}

// ADR-0240 §5: the pair is checked each time, and what cannot serve leaves nothing.
func TestSessionAccount_NothingIsMadeByAPairThatIsRefused(t *testing.T) {
	r := sessionRig(t)
	refused := func(name, reason string, wantRoles ...string) {
		t.Helper()
		before := roles(t)
		_, err := r.create(t, 50, "pw-of-the-session")
		var got *application.CreatorRefused
		if !errors.As(err, &got) || got.Reason != reason || !slices.Equal(got.Roles, wantRoles) || !errors.Is(err, application.ErrNotCreated) {
			t.Errorf("%s: %v, want %s %v", name, err, reason, wantRoles)
		}
		if roles(t) != before {
			t.Errorf("%s: a role was made", name)
		}
	}
	creatorServer.Psql(t, `ALTER ROLE maker CREATEDB`)
	refused("a creator that became powerful", "creator_too_powerful")
	creatorServer.Psql(t, `ALTER ROLE maker NOCREATEDB`)

	if _, err := r.create(t, 1, "first"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.create(t, 2, "second"); err != nil {
		t.Fatalf("beside the account of another session: %v", err)
	}
	// One this Vault did not write down is said, and stays.
	r.known = nil
	refused("another installation's", "creator_other_roles", fmt.Sprintf("ob_%032x", 1), fmt.Sprintf("ob_%032x", 2))
	creatorServer.Psql(t, `CREATE ROLE ob_almost; GRANT ob_almost TO maker`)
	refused("a name that is not one of ours", "creator_other_roles")

	if err := r.CreateAccount(context.Background(), r.target, []byte("pw"), application.NewSessionAccount{Role: `x" SUPERUSER`, Password: []byte("p"), ValidFor: time.Hour}); !errors.Is(err, application.ErrNotCreated) {
		t.Errorf("a name that is not a session's: %v", err)
	}
	if err := r.remove("maker"); err == nil {
		t.Error("an account that is not a session's was removed")
	}
	if err := r.CreateAccount(context.Background(), r.target, []byte("wrong"), application.NewSessionAccount{Role: fmt.Sprintf("ob_%032x", 9), Password: []byte("p"), ValidFor: time.Hour}); !errors.Is(err, application.ErrNotCreated) {
		t.Errorf("a creator that cannot log in: %v", err)
	}
}

// Why one cannot be removed is said, its access is closed all the same, and it goes once the cause does.
func TestSessionAccount_ARemovalThatIsStuckSaysWhy(t *testing.T) {
	r := sessionRig(t)
	role, err := r.create(t, 1, "pw-of-the-session")
	if err != nil {
		t.Fatal(err)
	}
	stuck := func(name string, want application.RemovalReason, target application.CreatorTarget, secret string) {
		t.Helper()
		var failed *application.RemovalFailed
		if err := r.RemoveAccount(context.Background(), target, []byte(secret), role); !errors.As(err, &failed) || failed.Reason != want {
			t.Errorf("%s: %v, want %s", name, err, want)
		}
	}
	creatorServer.Psql(t, `CREATE DATABASE elsewhere; GRANT "App ""rw\" TO postgres`)
	t.Cleanup(func() { creatorServer.Psql(t, `DROP DATABASE elsewhere`) })
	conn, err := r.connect(t, "elsewhere", role, "pw-of-the-session")
	if err != nil {
		t.Fatal(err)
	}
	creatorServer.Psql(t, `ALTER DATABASE elsewhere OWNER TO postgres; GRANT CREATE ON DATABASE elsewhere TO PUBLIC`)
	must(t, conn, `SET ROLE NONE`, `CREATE SCHEMA mine`)
	stuck("a silent target", application.RemovalUnreachable, func() application.CreatorTarget { x := r.target; x.Host = "127.0.0.1:1"; return x }(), "pw")
	stuck("a creator that cannot log in", application.RemovalUnreachable, r.target, "wrong")
	if _, err := ask(conn, `SELECT 1`); err != nil {
		t.Fatalf("nothing reached the target, and the session was cut: %v", err)
	}
	stuck("an object in another database", application.RemovalObjectsElsewhere, r.target, "pw")
	if _, err := ask(conn, `SELECT 1`); err == nil {
		t.Error("the session is not cut while the removal is stuck")
	}
	if _, err := r.connect(t, "postgres", role, "pw-of-the-session"); err == nil {
		t.Error("the account opens the database while its removal is stuck")
	}
	creatorServer.Psql(t, `ALTER ROLE maker NOCREATEROLE`)
	stuck("a creator that lost its right", application.RemovalRefused, r.target, "pw")
	creatorServer.Psql(t, `ALTER ROLE maker CREATEROLE`)

	there := r.target
	there.Database = "elsewhere"
	if err := r.RemoveAccount(context.Background(), there, []byte("pw"), role); err != nil {
		t.Fatalf("from the database of the object: %v", err)
	}
	if got := roles(t); got != "0" {
		t.Errorf("%s roles are left", got)
	}
}

// Several sessions of one creator at once, each with something of its own to give back.
func TestSessionAccount_ManyAtOnce(t *testing.T) {
	r := sessionRig(t)
	const n = 8
	var wg sync.WaitGroup
	var worst time.Duration
	var mu sync.Mutex
	for i := 1; i <= n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			began := time.Now()
			role, err := r.create(t, i, "pw-of-the-session")
			took := time.Since(began)
			mu.Lock()
			worst = max(worst, took)
			mu.Unlock()
			if err != nil {
				t.Errorf("creation %d: %v", i, err)
				return
			}
			conn, err := r.connect(t, "postgres", role, "pw-of-the-session")
			if err != nil {
				t.Errorf("session %d: %v", i, err)
				return
			}
			must(t, conn, `SET ROLE NONE`, fmt.Sprintf(`CREATE TABLE own_%d (id int)`, i))
			// Another's removal may be under way: the sweep tries again, so does this.
			for try := 0; ; try++ {
				if err = r.remove(role); err == nil || try == 5 {
					if try > 0 {
						t.Logf("removal %d: %d tries", i, try+1)
					}
					break
				}
			}
			if err != nil {
				t.Errorf("removal %d: %v", i, err)
			}
		}()
	}
	wg.Wait()
	for i := 1; i <= n; i++ {
		creatorServer.Psql(t, fmt.Sprintf(`DROP TABLE own_%d`, i))
	}
	t.Logf("the slowest of %d creations at once took %s", n, worst)
	if got := roles(t); got != "0" {
		t.Errorf("%s roles are left", got)
	}
}
