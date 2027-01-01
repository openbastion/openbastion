package infrastructure

import (
	"errors"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/agentlink/hostevents"
	"github.com/openbastion/openbastion/pkg/dbpool"
	"github.com/openbastion/openbastion/services/recording-audit/host-telemetry/internal/domain"
)

func TestMemoryStore(t *testing.T) {
	exercise(t, NewMemoryStore())
	exerciseOrigins(t, NewMemoryStore())
	exerciseWatched(t, NewMemoryStore())
}

func openTest(t *testing.T) *PostgresStore {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set — skipping the real PostgreSQL test")
	}
	s, err := OpenPostgres(t.Context(), dsn, dbpool.Defaults())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func TestPostgresStore(t *testing.T) {
	openTest(t) // the migrations apply once
	exercise(t, openTest(t))
	exerciseOrigins(t, openTest(t))
	exerciseWatched(t, openTest(t))
}

func check(t *testing.T, what string, got, want error) {
	t.Helper()
	if !errors.Is(got, want) {
		t.Fatalf("%s: %v, want %v", what, got, want)
	}
}

// declared is a host whose agent is enrolled. Names are its own: the database is shared.
func declared(t *testing.T, s domain.Store, name string) domain.Host {
	t.Helper()
	h := domain.Host{ID: "hst_" + name, Name: name, Site: "", Addresses: []string{name + ".test"}, TokenSHA256: "token-" + name,
		TokenExpiresAt: time.Now().Add(time.Minute).UTC().Truncate(time.Microsecond), CreatedBy: "u1", CreatedAt: time.Now().UTC().Truncate(time.Microsecond)}
	check(t, "declare", s.Declare(t.Context(), h), nil)
	check(t, "enrol", s.Enrol(t.Context(), h.ID, h.TokenSHA256, "key-"+name), nil)
	return h
}

func login(at time.Time, account string) hostevents.Event {
	return hostevents.Event{Kind: hostevents.KindLogin, At: at, Account: account, Method: "password", Address: "192.0.2.7", Port: 4022}
}

func bastion(hostevents.Event) string { return domain.OriginBastion }

// alerts tells all that waits, and gives what is said of h.
func alerts(t *testing.T, s domain.Store, h domain.Host) (out []string) {
	t.Helper()
	for {
		told, err := s.Tell(t.Context(), func(a domain.Alert) error {
			if a.HostID == h.ID {
				if a.Host != h.Name {
					t.Errorf("an alert of %q", a.Host)
				}
				out = append(out, strings.TrimSpace(strings.TrimPrefix(a.Action, "host.")+" "+a.Details["reason"]+" "+a.Details["count"]))
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if !told {
			return out
		}
	}
}

// exercise is what every store must do.
func exercise(t *testing.T, s domain.Store) {
	ctx, run, now := t.Context(), fmt.Sprint(time.Now().UnixNano()), time.Now().UTC().Truncate(time.Microsecond)
	check(t, "prepare", s.Prepare(ctx, 30), nil)
	check(t, "prepare again", s.Prepare(ctx, 30), nil)

	a := domain.Host{ID: "hst_a" + run, Name: "a" + run, Site: "s", Addresses: []string{"10.0.0.1", "a" + run}, TokenSHA256: "t1" + run, TokenExpiresAt: now.Add(time.Minute), CreatedBy: "u1", CreatedAt: now}
	a.Addresses[0] = "ip" + run
	check(t, "declare", s.Declare(ctx, a), nil)
	same := a
	same.ID, same.Addresses, same.TokenSHA256 = a.ID+"x", []string{"z" + run}, "t2"+run
	check(t, "the same name", s.Declare(ctx, same), domain.ErrAlreadyExists)
	same.Name, same.Addresses = "b"+run, []string{"y" + run, "a" + run}
	check(t, "an address that another has", s.Declare(ctx, same), domain.ErrAddressTaken)
	same.Site = "other"
	check(t, "the same address elsewhere", s.Declare(ctx, same), nil)

	got, err := s.Host(ctx, a.Name)
	if err != nil || got.ID != a.ID || !slices.Equal(got.Addresses, a.Addresses) || !got.TokenExpiresAt.Equal(a.TokenExpiresAt) || got.EnrolledAt != nil || got.LastSeenAt != nil {
		t.Fatalf("%+v: %v", got, err)
	}
	_, err = s.HostByToken(ctx, "")
	check(t, "no token", err, domain.ErrNotFound)
	_, err = s.HostByKey(ctx, "")
	check(t, "no key", err, domain.ErrNotFound)
	check(t, "another token", s.ReplaceToken(ctx, a.ID, "t3"+run, now.Add(time.Minute)), nil)
	check(t, "the former token", s.Enrol(ctx, a.ID, "t1"+run, "k"+run), domain.ErrBadToken)
	check(t, "an expired token", s.ReplaceToken(ctx, a.ID, "t4"+run, now.Add(-time.Second)), nil)
	check(t, "an expired token", s.Enrol(ctx, a.ID, "t4"+run, "k"+run), domain.ErrBadToken)
	check(t, "another token", s.ReplaceToken(ctx, a.ID, "t3"+run, now.Add(time.Minute)), nil)

	var won atomic.Int32
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			if s.Enrol(ctx, a.ID, "t3"+run, fmt.Sprint("k", i, run)) == nil {
				won.Add(1)
			}
		})
	}
	wg.Wait()
	if won.Load() != 1 {
		t.Fatalf("a token served %d times", won.Load())
	}
	a, err = s.Host(ctx, a.Name)
	check(t, "enrolled", err, nil)
	check(t, "a token after", s.ReplaceToken(ctx, a.ID, "t5"+run, now.Add(time.Minute)), domain.ErrAlreadyIn)
	check(t, "a key twice", s.Enrol(ctx, same.ID, "t2"+run, a.KeySHA256), domain.ErrKeyTaken)
	if byKey, err := s.HostByKey(ctx, a.KeySHA256); err != nil || byKey.ID != a.ID {
		t.Fatalf("%+v: %v", byKey, err)
	}

	// The batches follow one another.
	all := []hostevents.Event{login(now.Add(-time.Minute), "alice"), {Kind: hostevents.KindSudo, At: now.Add(-30 * time.Second), Account: "alice", Target: "root", Program: `/bin/é"\`, Refused: true},
		{Kind: hostevents.KindLoginFailed, At: now.Add(-20 * time.Second), Until: now.Add(-10 * time.Second), Method: "password", Address: "2001:db8::1", Count: 12}}
	take := func(what string, first int64, sha string, kept bool, events ...hostevents.Event) domain.Taken {
		t.Helper()
		taken, err := s.Take(ctx, a.ID, hostevents.Batch{First: first, Version: "v1", Arch: "amd64", Behind: 3, Events: events}, sha, bastion)
		if err != nil || taken.Kept != kept {
			t.Fatalf("%s: %+v, %v", what, taken, err)
		}
		return taken
	}
	take("a new agent asks", 0, "", false)
	take("the first", 1, "s1", true, all[0], all[1])
	if again := take("the same again", 1, "s1", true, all[0], all[1]); again.Last != 2 {
		t.Fatalf("%+v", again)
	}
	if held := take("an agent that starts again asks", 1, "", false); held.Last != 2 || held.SHA256 != "s1" || time.Since(held.LastAt) > time.Minute {
		t.Fatalf("%+v", held)
	}
	take("the next", 3, "s2", true, all[2])
	take("a sign of life", 4, "", true)
	if said := alerts(t, s, a); len(said) != 0 {
		t.Fatalf("nothing is wrong: %v", said)
	}
	search := func(f domain.Filter) []domain.Seen {
		t.Helper()
		f.From, f.To = now.Add(-time.Hour), now.Add(time.Hour)
		if f.Host == "" {
			f.Host = a.Name
		}
		if f.Limit == 0 {
			f.Limit = 100
		}
		seen, err := s.Search(ctx, f)
		if err != nil {
			t.Fatal(err)
		}
		return seen
	}
	seen := search(domain.Filter{})
	if len(seen) != 3 {
		t.Fatalf("%+v", seen)
	}
	for i, e := range seen {
		want := all[2-i]
		e.At, e.Until = e.At.UTC(), e.Until.UTC()
		if e.Event != want || e.Host != a.Name || time.Since(e.ReceivedAt) > time.Minute {
			t.Errorf("%+v, want %+v", e, want)
		}
	}
	for name, c := range map[string]struct {
		f domain.Filter
		n int
	}{"kind": {domain.Filter{Kind: hostevents.KindSudo}, 1}, "account": {domain.Filter{Account: "alice"}, 2}, "whose rights": {domain.Filter{Account: "root"}, 1}, "address": {domain.Filter{Address: "2001:db8::1"}, 1},
		"limit": {domain.Filter{Limit: 2}, 2}, "the next": {domain.Filter{BeforeAt: seen[1].At, BeforeID: seen[1].ID}, 1}, "another host": {domain.Filter{Host: "b" + run}, 0}} {
		if got := search(c.f); len(got) != c.n {
			t.Errorf("%s: %d events", name, len(got))
		}
	}

	// What does not follow is not kept, and said once.
	take("a gap", 9, "s3", false, all[0])
	take("already sent, otherwise", 3, "s4", false, all[0])
	take("the same number, otherwise", 3, "s4", false, all[1])
	if said := alerts(t, s, a); !slices.Equal(said, []string{"agent_conflict gap"}) {
		t.Fatalf("%v", said)
	}
	take("another gap", 9, "s3", false, all[0])
	lost := hostevents.Event{Kind: hostevents.KindLost, At: now.Add(-time.Hour), Until: now, Reason: hostevents.LostJournal}
	take("a loss", 4, "s5", true, lost, lost)
	if said := alerts(t, s, a); !slices.Equal(said, []string{"collection_lost journal_erased"}) {
		t.Fatalf("%v", said)
	}

	// Silence is said once, and so is its end.
	check(t, "silence", s.NoteSilent(ctx, time.Hour, now.Add(-2*time.Hour)), nil)
	check(t, "silence", s.NoteSilent(ctx, -time.Hour, now.Add(2*time.Hour)), nil) // nobody was there to hear it
	if said := alerts(t, s, a); len(said) != 0 {
		t.Fatalf("%v", said)
	}
	for range 2 {
		check(t, "silence", s.NoteSilent(ctx, -time.Second, now.Add(-2*time.Hour)), nil)
	}
	h, err := s.Host(ctx, a.Name)
	if err != nil || !h.Silent || h.Version != "v1" || h.Arch != "amd64" || h.Behind != 3 || h.LastEvent != 5 || time.Since(*h.LastSeenAt) > time.Minute {
		t.Fatalf("%+v: %v", h, err)
	}
	if told, err := s.Tell(ctx, func(domain.Alert) error { return errors.New("the audit does not answer") }); told || err == nil {
		t.Fatalf("told: %v, %v", told, err)
	}
	take("it asks only", 2, "", false)
	take("it is back", 6, "", true)
	take("it is still there", 6, "", true)
	if said := alerts(t, s, a); !slices.Equal(said, []string{"agent_silent", "agent_back"}) {
		t.Fatalf("%v", said)
	}

	// Two instances at once keep one batch once.
	won.Store(0)
	for range 8 {
		wg.Go(func() {
			if taken, err := s.Take(ctx, a.ID, hostevents.Batch{First: 6, Events: all}, "s6", bastion); err == nil && taken.Kept {
				won.Add(1)
			}
		})
	}
	wg.Wait()
	if n := len(search(domain.Filter{})); n != 8 || won.Load() != 8 {
		t.Fatalf("%d events, acknowledged %d times", n, won.Load())
	}

	// It may send so much, and no more.
	flood := make([]hostevents.Event, hostevents.MaxEvents)
	for i := range flood {
		flood[i] = login(now, "alice")
	}
	first, kept := int64(9), 0
	for {
		taken, err := s.Take(ctx, a.ID, hostevents.Batch{First: first, Events: flood}, fmt.Sprint("f", first), bastion)
		if err != nil {
			t.Fatal(err)
		}
		if !taken.Kept {
			if taken.Wait <= 0 || taken.Wait > time.Minute {
				t.Fatalf("%+v", taken)
			}
			break
		}
		first, kept = first+int64(len(flood)), kept+len(flood)
		if kept > 2*domain.BudgetBurst {
			t.Fatal("nothing stops it")
		}
	}
	if kept < domain.BudgetBurst-2*len(flood) {
		t.Fatalf("stopped after %d events", kept)
	}

	check(t, "revoke", s.Revoke(ctx, a.ID, "u2"), nil)
	check(t, "revoke again", s.Revoke(ctx, a.ID, "u2"), domain.ErrNotFound)
	_, err = s.HostByKey(ctx, a.KeySHA256)
	check(t, "its key", err, domain.ErrNotFound)
	_, err = s.Take(ctx, a.ID, hostevents.Batch{First: first}, "", bastion)
	check(t, "its batch", err, domain.ErrNotFound)
	if len(search(domain.Filter{Kind: hostevents.KindSudo})) != 2 {
		t.Fatal("what it said is gone")
	}
	same = a
	same.ID, same.KeySHA256, same.TokenSHA256 = a.ID+"y", "", "t6"+run
	check(t, "its name serves again", s.Declare(ctx, same), nil)
	check(t, "its key does not", s.Enrol(ctx, same.ID, "t6"+run, a.KeySHA256), domain.ErrKeyTaken)
}

// An event past its term leaves with its day, whole; the day before the term stays.
func TestPostgresStore_KeepsTheEventsForTheirTerm(t *testing.T) {
	s := openTest(t)
	ctx := t.Context()
	check(t, "prepare", s.Prepare(ctx, 30), nil)
	h := declared(t, s, fmt.Sprint("term", time.Now().UnixNano()))
	var today time.Time
	if err := s.db.QueryRowContext(ctx, `SELECT now()`).Scan(&today); err != nil {
		t.Fatal(err)
	}
	today = today.UTC().Truncate(24 * time.Hour)
	for _, ago := range []int{30, 31, 32, 400} {
		day := today.AddDate(0, 0, -ago)
		if _, err := s.db.ExecContext(ctx, fmt.Sprintf(`CREATE TABLE IF NOT EXISTS host_events_%s PARTITION OF host_events FOR VALUES FROM ('%s 00:00+00') TO ('%s 00:00+00')`,
			day.Format(dayLayout), day.Format(time.DateOnly), day.AddDate(0, 0, 1).Format(time.DateOnly))); err != nil {
			t.Fatal(err)
		}
		if _, err := s.db.ExecContext(ctx, `INSERT INTO host_events (host_id, number, kind, at, received_at) VALUES ($1, $2, 'collection.started', $3, $3)`, h.ID, ago, day.Add(23*time.Hour+59*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	check(t, "prepare", s.Prepare(ctx, 30), nil)
	var left []string
	rows, err := s.db.QueryContext(ctx, `SELECT number FROM host_events WHERE host_id = $1 ORDER BY number`, h.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			t.Fatal(err)
		}
		left = append(left, n)
	}
	if !slices.Equal(left, []string{"30"}) {
		t.Fatalf("left: %v", left)
	}
}

// Logins that claim a session wait for the Broker, and those from elsewhere are said together.
func exerciseOrigins(t *testing.T, s domain.Store) {
	ctx, run, now := t.Context(), fmt.Sprint(time.Now().UnixNano()), time.Now().UTC().Truncate(time.Microsecond)
	check(t, "prepare", s.Prepare(ctx, 30), nil)
	a, b := declared(t, s, "oa"+run), declared(t, s, "ob"+run)
	claims := func(perHost int) (out []domain.Claim) {
		t.Helper()
		all, err := s.Claims(ctx, perHost)
		check(t, "claims", err, nil)
		for _, c := range all { // the database is shared
			if c.HostID == a.ID || c.HostID == b.ID {
				out = append(out, c)
			}
		}
		return out
	}
	accounts := func(claims []domain.Claim) (out []string) {
		for _, c := range claims {
			out = append(out, c.Account)
		}
		return out
	}
	byAccount := func(e hostevents.Event) string { return strings.SplitN(e.Account, "-", 2)[0] }
	send := func(h domain.Host, first int64, accounts ...string) {
		t.Helper()
		batch := hostevents.Batch{First: first}
		for _, account := range accounts {
			e := login(now, account)
			if strings.HasPrefix(account, "pending") {
				e.Session = "sess_" + account
			}
			batch.Events = append(batch.Events, e)
		}
		for range 2 { // sent again, it counts once
			if taken, err := s.Take(ctx, h.ID, batch, "s"+fmt.Sprint(first), byAccount); err != nil || !taken.Kept {
				t.Fatalf("%+v: %v", taken, err)
			}
		}
	}
	send(a, 1, "pending-1", "pending-2", "pending-3", "outside-1", "bastion-1", "outside-2")
	send(b, 1, "pending-4")
	if got := accounts(claims(2)); !slices.Equal(got, []string{"pending-1", "pending-2", "pending-4"}) {
		t.Fatalf("one host makes the other wait: %v", got)
	}
	all := claims(10)
	if c := all[0]; c.Session != "sess_pending-1" || !slices.Equal(c.Addresses, a.Addresses) || c.Site != a.Site || c.Address != "192.0.2.7" || c.Method != "password" || c.Port != 4022 || !c.At.Equal(now) {
		t.Fatalf("%+v", c)
	}
	check(t, "postpone", s.Postpone(ctx, all[0]), nil)
	if got := accounts(claims(2)); !slices.Equal(got, []string{"pending-2", "pending-3", "pending-4"}) {
		t.Fatalf("one nobody can answer for comes first: %v", got)
	}
	if said := alerts(t, s, a); !slices.Equal(said, []string{"login_outside_bastion  2"}) {
		t.Fatalf("%q", said)
	}
	var wg sync.WaitGroup
	for range 4 { // several instances were told the same
		wg.Go(func() { check(t, "settle", s.Settle(ctx, all[0], domain.OriginOutside, "unknown_session"), nil) })
	}
	wg.Wait()
	check(t, "settle", s.Settle(ctx, all[1], domain.OriginSession, ""), nil)
	check(t, "settle otherwise", s.Settle(ctx, all[1], domain.OriginOutside, "x"), nil)
	for _, c := range claims(10) {
		if c.HostID == b.ID {
			check(t, "settle", s.Settle(ctx, c, domain.OriginOutside, "other_host"), nil)
		}
	}
	send(a, 7, "outside-3", "outside-4")
	if got := accounts(claims(10)); !slices.Equal(got, []string{"pending-3"}) {
		t.Fatalf("%v", got)
	}
	// Ten minutes have not gone by: nothing for the first host, and the other has its own.
	if said := alerts(t, s, a); len(said) != 0 {
		t.Fatalf("%q", said)
	}
	for origin, want := range map[string][]string{"outside": {"outside-4", "outside-3", "outside-2", "outside-1", "pending-1"}, "session": {"pending-2"}, "pending": {"pending-3"}, "bastion": {"bastion-1"}} {
		seen, err := s.Search(ctx, domain.Filter{From: now.Add(-time.Hour), To: now.Add(time.Hour), Host: a.Name, Origin: origin, Limit: 10})
		check(t, "search", err, nil)
		var got []string
		for _, e := range seen {
			got = append(got, e.Account)
			if want := map[string]string{"pending-1": "unknown_session"}[e.Account]; e.Origin != origin || e.OriginReason != want {
				t.Errorf("%+v", e)
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: %v", origin, got)
		}
	}
	// They go by: the three are said together, once.
	switch s := s.(type) {
	case *PostgresStore:
		if _, err := s.db.ExecContext(ctx, `UPDATE host_alerts SET told_at = told_at - interval '599 seconds' WHERE host_id = $1`, a.ID); err != nil {
			t.Fatal(err)
		}
		if said := alerts(t, s, a); len(said) != 0 {
			t.Fatalf("early: %q", said)
		}
		if _, err := s.db.ExecContext(ctx, `UPDATE host_alerts SET told_at = told_at - interval '2 seconds' WHERE host_id = $1`, a.ID); err != nil {
			t.Fatal(err)
		}
	case *MemoryStore:
		for _, alert := range s.alerts {
			alert.toldAt = alert.toldAt.Add(-domain.OutsideAgain)
		}
	}
	if said := alerts(t, s, a); !slices.Equal(said, []string{"login_outside_bastion  3"}) {
		t.Fatalf("%q", said)
	}
	if said := alerts(t, s, a); len(said) != 0 {
		t.Fatalf("%q", said)
	}
}

// What is watched beside the journal comes back as it came.
func exerciseWatched(t *testing.T, s domain.Store) {
	ctx, run, now := t.Context(), fmt.Sprint(time.Now().UnixNano()), time.Now().UTC().Truncate(time.Microsecond)
	check(t, "prepare", s.Prepare(ctx, 30), nil)
	h := declared(t, s, "w"+run)
	sent := []hostevents.Event{
		{Kind: hostevents.KindWatchStarted, At: now, Watch: hostevents.WatchAccounts},
		{Kind: hostevents.KindAccountAdded, At: now, Account: "bob", UID: new(int64(0))},
		{Kind: hostevents.KindGroupJoined, At: now, Account: "bob", Target: "sudo"},
		{Kind: hostevents.KindFileChanged, At: now, File: &hostevents.File{Path: "/etc/sudoers", State: hostevents.FileChanged, Owner: "root", Mode: "0440", Size: 12, Modified: now.Add(-time.Hour)}},
		{Kind: hostevents.KindFileChanged, At: now, File: &hostevents.File{Path: "/etc/sudoers", State: hostevents.FileRemoved}},
	}
	if taken, err := s.Take(ctx, h.ID, hostevents.Batch{First: 1, Events: sent}, "s", func(hostevents.Event) string { return "" }); err != nil || !taken.Kept {
		t.Fatalf("%+v: %v", taken, err)
	}
	got, err := s.Search(ctx, domain.Filter{Host: h.Name, From: now.Add(-time.Minute), To: now.Add(time.Minute), Limit: 10})
	check(t, "search", err, nil)
	slices.Reverse(got)
	for i, e := range got {
		e.At, e.Until = e.At.UTC(), time.Time{}
		if !reflect.DeepEqual(e.Event, sent[i]) {
			t.Errorf("%+v became %+v", sent[i], e.Event)
		}
	}
	if len(got) != len(sent) {
		t.Errorf("%d events of %d", len(got), len(sent))
	}
}
