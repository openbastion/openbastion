package infrastructure

import (
	"errors"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/dbpool"
	"github.com/openbastion/openbastion/services/proxy/agent-control/internal/domain"
)

func TestMemoryStore(t *testing.T) { exercise(t, NewMemoryStore()) }

func TestPostgresStore(t *testing.T) {
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set — skipping the real PostgreSQL test")
	}
	first, err := OpenPostgres(t.Context(), dsn, dbpool.Defaults())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = first.Close() })
	again, err := OpenPostgres(t.Context(), dsn, dbpool.Defaults()) // the migrations apply once
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = again.Close() })
	exercise(t, first)

	// An instance that says nothing for fifteen seconds no longer runs, nor do its links.
	run := fmt.Sprint(time.Now().UnixNano())
	if _, err := first.Beat(t.Context(), "silent-"+run, nil); err != nil {
		t.Fatal(err)
	}
	before, err := first.Beat(t.Context(), "other-"+run, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := first.db.ExecContext(t.Context(), `UPDATE agent_control_instances SET seen_at = now() - interval '16 seconds' WHERE name = $1`, "silent-"+run); err != nil {
		t.Fatal(err)
	}
	if after, err := first.Beat(t.Context(), "other-"+run, nil); err != nil || after != before-1 {
		t.Fatalf("%d instances, then %d: %v", before, after, err)
	}
	for _, name := range []string{"silent-", "other-"} {
		if err := first.Leave(t.Context(), name+run); err != nil {
			t.Fatal(err)
		}
	}
}

// exercise is what every store must do. Names are its own: the database is shared.
func exercise(t *testing.T, s domain.Store) {
	ctx, run, now := t.Context(), fmt.Sprint(time.Now().UnixNano()), time.Now().UTC().Truncate(time.Microsecond)
	is := func(what string, err, want error) {
		t.Helper()
		if !errors.Is(err, want) {
			t.Fatalf("%s: %v, want %v", what, err, want)
		}
	}
	site := "paris-" + run
	is("a site", s.CreateSite(ctx, domain.Site{Name: site, Description: "here", CreatedBy: "u", CreatedAt: now}), nil)
	is("the same site", s.CreateSite(ctx, domain.Site{Name: site, CreatedBy: "u", CreatedAt: now}), domain.ErrAlreadyExists)
	if got, err := s.Site(ctx, site); err != nil || got.Description != "here" || !got.CreatedAt.Equal(now) {
		t.Fatalf("the site: %+v %v", got, err)
	}
	_, err := s.Site(ctx, "rome-"+run)
	is("an unknown site", err, domain.ErrNotFound)

	agent := func(name string) domain.Agent {
		return domain.Agent{ID: name + run, Site: site, Name: name, TokenSHA256: "token-" + name + run, TokenExpiresAt: now.Add(10 * time.Minute), CreatedBy: "u", CreatedAt: now}
	}
	elsewhere := agent("a0")
	elsewhere.Site = "rome-" + run
	is("an agent of an unknown site", s.DeclareAgent(ctx, elsewhere, 2), domain.ErrNotFound)

	// Declared all at once, they are as many as the site may have.
	var in atomic.Int32
	var all sync.WaitGroup
	for i := range 6 {
		all.Go(func() {
			switch err := s.DeclareAgent(ctx, agent(fmt.Sprintf("a%d", i)), 2); {
			case err == nil:
				in.Add(1)
			case !errors.Is(err, domain.ErrTooManyAgents):
				t.Errorf("declaring: %v", err)
			}
		})
	}
	all.Wait()
	if in.Load() != 2 {
		t.Fatalf("%d agents in a site of two", in.Load())
	}
	var declared []domain.Agent
	agents, err := s.Agents(ctx)
	is("the agents", err, nil)
	for _, a := range agents {
		if a.Site == site {
			declared = append(declared, a)
		}
	}
	if len(declared) != 2 {
		t.Fatalf("%d agents are listed", len(declared))
	}
	one, two := declared[0], declared[1]
	twin := agent("twin")
	twin.Name = one.Name
	is("two agents of one name", s.DeclareAgent(ctx, twin, 8), domain.ErrAlreadyExists)

	// A token replaced is worth nothing, one expired neither, and one serves once.
	key := func(name string) string { return "key-" + name + run }
	is("another token", s.ReplaceToken(ctx, one.ID, "second-"+run, now.Add(-time.Second)), nil)
	is("the former token", s.Enrol(ctx, one.ID, one.TokenSHA256, key("one")), domain.ErrBadToken)
	is("an expired token", s.Enrol(ctx, one.ID, "second-"+run, key("one")), domain.ErrBadToken)
	is("a third token", s.ReplaceToken(ctx, one.ID, "third-"+run, now.Add(time.Minute)), nil)
	if a, err := s.AgentByToken(ctx, "third-"+run); err != nil || a.ID != one.ID {
		t.Fatalf("the agent of a token: %+v %v", a, err)
	}
	_, err = s.AgentByToken(ctx, "") // every enrolled agent has an empty one
	is("no token", err, domain.ErrNotFound)
	var enrolled atomic.Int32
	for i := range 8 {
		all.Go(func() {
			if err := s.Enrol(ctx, one.ID, "third-"+run, key(fmt.Sprint(i))); err == nil {
				enrolled.Add(1)
			} else if !errors.Is(err, domain.ErrBadToken) {
				t.Errorf("enrolling: %v", err)
			}
		})
	}
	all.Wait()
	if enrolled.Load() != 1 {
		t.Fatalf("one token enrolled %d agents", enrolled.Load())
	}
	is("a token for an enrolled agent", s.ReplaceToken(ctx, one.ID, "fourth-"+run, now.Add(time.Minute)), domain.ErrAlreadyIn)
	a, err := s.Agent(ctx, site, one.Name)
	if err != nil || a.KeySHA256 == "" || a.TokenSHA256 != "" || a.EnrolledAt == nil {
		t.Fatalf("the enrolled agent: %+v %v", a, err)
	}
	is("the key of another agent", s.Enrol(ctx, two.ID, two.TokenSHA256, a.KeySHA256), domain.ErrKeyTaken)

	may := func(id string, want bool) {
		t.Helper()
		got, err := s.MayConnect(ctx, id)
		list, lerr := s.Enrolled(ctx)
		listed := false
		for _, a := range list {
			listed = listed || a.ID == id
		}
		if err != nil || lerr != nil || got != want || listed != want {
			t.Fatalf("%s may connect: %t, listed: %t, want %t (%v, %v)", id, got, listed, want, err, lerr)
		}
	}
	may(one.ID, true)
	may(two.ID, false) // declared, not enrolled

	instance := "one-" + run
	presence := []domain.Presence{{AgentID: one.ID, Instance: instance, Waiting: 4, Tunnels: 1, Version: "v", Arch: "amd64", Since: now}}
	if n, err := s.Beat(ctx, instance, presence); err != nil || n < 1 {
		t.Fatalf("a beat: %d %v", n, err)
	}
	present := func() (out []domain.Presence) {
		all, err := s.Connected(ctx)
		is("who is connected", err, nil)
		for _, p := range all {
			if p.Instance == instance {
				out = append(out, p)
			}
		}
		return out
	}
	if got := present(); len(got) != 1 || got[0].Waiting != 4 || got[0].Tunnels != 1 || !got[0].Since.Equal(now) {
		t.Fatalf("connected: %+v", got)
	}
	if _, err := s.Beat(ctx, instance, nil); err != nil || len(present()) != 0 {
		t.Fatalf("an agent that left is still there: %v %v", present(), err)
	}
	// Without its agent the site is down, and back with it: each is told once, and again if it is refused.
	told := func(after time.Duration, answer error) (out []domain.Outage) {
		t.Helper()
		err := s.WatchSites(ctx, after, func(o domain.Outage) error {
			if o.Site != site {
				return nil // the database is shared
			}
			out = append(out, o)
			return answer
		})
		is("watching the sites", err, answer)
		return out
	}
	down := func() bool {
		all, err := s.Down(ctx)
		is("the sites that are down", err, nil)
		since, ok := all[site]
		return ok && time.Since(since) < time.Minute
	}
	if got := told(time.Hour, nil); len(got) != 0 || !down() {
		t.Fatalf("told before its time: %+v, down: %t", got, down())
	}
	if got := told(0, nil); len(got) != 0 {
		t.Fatalf("told although no alert may be: %+v", got)
	}
	time.Sleep(2 * time.Millisecond)
	refused := errors.New("no audit")
	if got := told(time.Millisecond, refused); len(got) != 1 || got[0].Over {
		t.Fatalf("down: %+v", got)
	}
	var said atomic.Int32
	for range 4 { // as many instances
		all.Go(func() {
			if err := s.WatchSites(ctx, time.Millisecond, func(o domain.Outage) error {
				if o.Site == site {
					said.Add(1)
					time.Sleep(20 * time.Millisecond)
				}
				return nil
			}); err != nil {
				t.Errorf("watching: %v", err)
			}
		})
	}
	all.Wait()
	if said.Load() != 1 {
		t.Fatalf("one site down was told %d times", said.Load())
	}
	_, _ = s.Beat(ctx, instance, presence)
	if down() {
		t.Fatal("down with an agent connected")
	}
	if got := told(0, refused); len(got) != 1 || !got[0].Over {
		t.Fatalf("back: %+v", got)
	}
	if got := told(0, nil); len(got) != 1 || !got[0].Over || got[0].Since.IsZero() {
		t.Fatalf("back, told again: %+v", got)
	}
	// Back before its time, nothing is said.
	_, _ = s.Beat(ctx, instance, nil)
	_ = told(time.Hour, nil)
	_, _ = s.Beat(ctx, instance, presence)
	if got := told(time.Millisecond, nil); len(got) != 0 {
		t.Fatalf("a site that came back at once: %+v", got)
	}
	// Down again, it is down from now and not from the first time.
	time.Sleep(300 * time.Millisecond)
	_, _ = s.Beat(ctx, instance, nil)
	if got := told(300*time.Millisecond, nil); len(got) != 0 {
		t.Fatalf("down since an outage that is over: %+v", got)
	}
	_, _ = s.Beat(ctx, instance, presence)
	_ = told(time.Hour, nil)
	_, _ = s.Beat(ctx, instance, nil)
	_ = told(time.Hour, nil)
	_, _ = s.Beat(ctx, instance, presence)
	if err := s.Leave(ctx, instance); err != nil || len(present()) != 0 {
		t.Fatalf("an instance that stopped is still there: %v %v", present(), err)
	}

	// A site whose agents are all revoked is not down: nobody expects it to answer.
	if !down() {
		t.Fatal("an instance that stopped left the site up")
	}
	// Revoked: its name may serve again, its key and its token never.
	is("a revocation", s.Revoke(ctx, one.ID, "root"), nil)
	is("the same again", s.Revoke(ctx, one.ID, "root"), domain.ErrNotFound)
	may(one.ID, false)
	time.Sleep(2 * time.Millisecond)
	if got := told(time.Millisecond, nil); len(got) != 0 || down() {
		t.Fatalf("no agent is left, and the site is told down: %+v", got)
	}
	is("the other's revocation", s.Revoke(ctx, two.ID, "root"), nil)
	is("the token of a revoked agent", s.Enrol(ctx, two.ID, two.TokenSHA256, key("two")), domain.ErrBadToken)
	heir := agent("heir")
	heir.Name = one.Name
	is("the name of a revoked agent", s.DeclareAgent(ctx, heir, 2), nil)
	is("the key of a revoked agent", s.Enrol(ctx, heir.ID, heir.TokenSHA256, a.KeySHA256), domain.ErrKeyTaken)
	if got, err := s.Agent(ctx, site, one.Name); err != nil || got.ID != heir.ID {
		t.Fatalf("the agent of that name: %+v %v", got, err)
	}
}
