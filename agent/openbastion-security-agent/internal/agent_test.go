package internal

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/agentlink/hostevents"
)

var start = time.Date(2027, 1, 1, 10, 0, 0, 0, time.UTC)

// world is a host, its journal, and a centre that holds to the rules of Host Telemetry.
type world struct {
	entries []entry
	shown   int // the journal has these, and no more yet
	erased  int // and these no longer
	now     time.Time

	last   int64
	sha    string
	lastAt time.Time
	events []hostevents.Event
	beats  int
	fail   func() (before, after bool) // the answer is lost, before or after the batch is kept
	status int                         // other than 200, if not 0
}

func (w *world) journal(_ context.Context, cursor string, use func(entry) bool) error {
	from := w.shown - 1
	if cursor != "" {
		_, _ = fmt.Sscanf(cursor, "c%d", &from)
	}
	for i := max(from, w.erased); i < w.shown; i++ {
		if !use(w.entries[i]) {
			return nil
		}
	}
	return nil
}

var errLostAnswer = errors.New("no answer")

func (w *world) post(_ context.Context, body []byte) (reply, hostevents.Ack, error) {
	before, after := false, false
	if w.fail != nil {
		before, after = w.fail()
	}
	if before {
		return reply{}, hostevents.Ack{}, errLostAnswer
	}
	if w.status != 0 {
		return reply{status: w.status}, hostevents.Ack{}, nil
	}
	b, err := hostevents.Decode(body)
	if err != nil {
		return reply{status: 400}, hostevents.Ack{}, nil
	}
	sum := sha256.Sum256(body)
	sha := hex.EncodeToString(sum[:])
	switch {
	case b.First == w.last+1:
		if len(b.Events) > 0 {
			w.last, w.sha, w.lastAt = w.last+int64(len(b.Events)), sha, w.now
			w.events = append(w.events, b.Events...)
		} else {
			w.beats++
		}
	case len(b.Events) > 0 && b.First+int64(len(b.Events))-1 == w.last && sha == w.sha:
	default:
		return reply{status: 409}, hostevents.Ack{Last: w.last, SHA256: w.sha, LastAt: w.lastAt}, nil
	}
	if after {
		return reply{}, hostevents.Ack{}, errLostAnswer
	}
	return reply{status: 200}, hostevents.Ack{Last: w.last}, nil
}

func (w *world) agent(state string) *Agent {
	return &Agent{State: state, journal: w.journal, post: w.post, now: func() time.Time { return w.now }, sleep: func(context.Context, time.Duration) {},
		names: names{byUID: func(uid string) (string, bool) {
			n, ok := map[string]string{"1000": "alice", "1001": "bob"}[uid]
			return n, ok
		},
			exists: func(n string) bool { return n == "alice" || n == "bob" || n == "root" }}}
}

func (w *world) add(at time.Time, identifier, uid, program, message string) {
	w.entries = append(w.entries, entry{Cursor: fmt.Sprintf("c%06d", len(w.entries)), At: at, Identifier: identifier, UID: uid, Program: program, Message: message})
}

func (w *world) ssh(at time.Time, message string) { w.add(at, "sshd", "0", "/usr/sbin/sshd", message) }
func (w *world) show()                            { w.shown = len(w.entries); w.now = w.entries[len(w.entries)-1].At }
func (w *world) kinds() (out []string) {
	for _, e := range w.events {
		out = append(out, e.Kind)
	}
	return
}
func newWorld() *world {
	w := &world{}
	w.add(start, "kernel", "", "", "boot")
	w.show()
	return w
}

// run reads what is shown, and the end of the minute if it is over.
func run(t *testing.T, a *Agent) {
	t.Helper()
	for again := true; again; again = a.late {
		if err := a.round(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
}

func begun(t *testing.T, w *world) *Agent {
	t.Helper()
	a := w.agent(t.TempDir())
	if err := a.begin(t.Context()); err != nil {
		t.Fatal(err)
	}
	return a
}

func TestAgent_SaysWhoEnteredAndGroupsWhoDidNot(t *testing.T) {
	w := newWorld()
	w.ssh(start, "Accepted password for old from 192.0.2.1 port 1 ssh2") // before it was enrolled
	w.show()
	a := begun(t, w)
	at := start.Add(time.Second)
	for i := range 3 {
		w.ssh(at.Add(time.Duration(i)*time.Second), "Failed password for alice from 192.0.2.7 port 4022 ssh2")
	}
	w.ssh(at, "Connection closed by authenticating user alice 192.0.2.7 port 4022 [preauth]")
	w.ssh(at, "Connection closed by authenticating user alice 192.0.2.7 port 4023 [preauth]") // a key that is not hers
	w.ssh(at, "Invalid user Hunter2 from 192.0.2.7 port 4024")
	w.ssh(at, "Failed password for invalid user Hunter2 from 192.0.2.7 port 4024 ssh2")
	w.ssh(at, "Connection closed by invalid user Hunter2 192.0.2.7 port 4024 [preauth]")
	w.ssh(at, "Invalid user Hunter3 from 192.0.2.7 port 4025")
	w.ssh(at, "Connection closed by invalid user Hunter3 192.0.2.7 port 4025 [preauth]")
	w.ssh(at, "Accepted publickey for alice from 192.0.2.7 port 4026 ssh2: ED25519 SHA256:"+print43)
	w.add(at, "sudo", "1000", "/usr/bin/sudo", "   alice : PWD=/ ; USER=root ; COMMAND=/usr/bin/mysql --password=hunter2")
	w.show()
	run(t, a)
	if got := w.kinds(); !reflect.DeepEqual(got, []string{"collection.started", "ssh.login", "sudo.command"}) {
		t.Fatalf("at once: %v", got)
	}
	w.now = start.Add(time.Minute) // the minute is over, and the journal says nothing more
	run(t, a)
	rest := w.events[3:]
	if len(rest) != 2 || rest[0].Count != 4 || rest[0].Account != "alice" || rest[0].Method != "password" || rest[1].Count != 2 || rest[1].Account != "" {
		t.Fatalf("the failures: %+v", rest)
	}
	for _, e := range w.events {
		if err := e.Validate(); err != nil || strings.Contains(fmt.Sprintf("%+v", e), "unter") {
			t.Errorf("%+v: %v", e, err)
		}
	}
}

// A known limitation: what was counted in a minute is forgotten with it, so that the agent can start again
// from any place of the journal. A failure is then said twice, never missed.
func TestAgent_AFailureOnBothSidesOfAMinuteCountsInEach(t *testing.T) {
	w := newWorld()
	w.ssh(start, "Accepted password for old from 192.0.2.1 port 1 ssh2") // before it was enrolled
	w.show()
	a := begun(t, w)
	w.ssh(start.Add(59*time.Second), "Invalid user Hunter2 from 192.0.2.7 port 4024")
	w.ssh(start.Add(61*time.Second), "Failed password for invalid user Hunter2 from 192.0.2.7 port 4024 ssh2")
	w.show()
	w.now = start.Add(2 * time.Minute)
	run(t, a)
	if rest := w.events[1:]; len(rest) != 2 || rest[0].Count != 1 || rest[1].Count != 1 {
		t.Errorf("%+v", rest)
	}
}

// S4 and T1, T2 of the threat model: a line is worth what journald says of who wrote it.
func TestAgent_BelievesSSHDAndSudoOnly(t *testing.T) {
	const login, asBob, asAlice = "Accepted password for root from 192.0.2.7 port 4022 ssh2", "bob : PWD=/ ; USER=root ; COMMAND=/bin/x", "alice : PWD=/ ; USER=root ; COMMAND=/bin/x"
	for name, c := range map[string]struct {
		identifier, uid, program, message string
		believed                          bool
	}{
		"sshd":                                 {"sshd", "0", "/usr/sbin/sshd", login, true},
		"sshd since 9.8":                       {"sshd-session", "0", "/usr/lib/openssh/sshd-session", login, true},
		"logger":                               {"sshd", "1000", "/usr/bin/logger", login, false},
		"logger, already ended":                {"sshd", "1000", "", login, false},
		"root's logger":                        {"sshd", "0", "/usr/bin/logger", login, false},
		"the sshd of a user":                   {"sshd", "1000", "/usr/sbin/sshd", login, false},
		"another program of root called sshd":  {"sshd", "0", "/tmp/sshd", login, false},
		"sudo":                                 {"sudo", "1000", "/usr/bin/sudo", asAlice, true},
		"sudo for a directory account":         {"sudo", "70000", "/usr/bin/sudo", "carol : PWD=/ ; USER=root ; COMMAND=/bin/x", true},
		"a namespace's sudo, as somebody else": {"sudo", "1000", "/usr/bin/sudo", asBob, false},
		"the same, from a directory account":   {"sudo", "70000", "/usr/bin/sudo", asBob, false},
		"another program called sudo":          {"sudo", "1000", "/home/alice/sudo", asAlice, false},
		// Its program is no longer there when journald looks: what begins with "ending:" is the name it found.
		"sudo that refused":                   {"sudo", "1000", "ending:sudo", asAlice, true},
		"the same, as somebody else":          {"sudo", "1000", "ending:sudo", asBob, false},
		"sshd after a failure":                {"sshd", "0", "ending:sshd", login, true},
		"the sshd of a user, after a failure": {"sshd", "1000", "ending:sshd", login, false},
		"root's logger, already ended":        {"sshd", "0", "ending:logger", login, false},
	} {
		w := newWorld()
		a := begun(t, w)
		ending, is := strings.CutPrefix(c.program, "ending:")
		if is {
			c.program = ""
		} else {
			ending = ""
		}
		w.add(start.Add(time.Second), c.identifier, c.uid, c.program, c.message)
		w.entries[len(w.entries)-1].Ending = ending
		w.show()
		w.now = start.Add(2 * time.Minute)
		run(t, a)
		want := "collection.unverified"
		if c.believed {
			want = map[string]string{"sshd": "ssh.login", "sshd-session": "ssh.login", "sudo": "sudo.command"}[c.identifier]
		}
		if got := w.kinds()[1:]; len(got) != 1 || got[0] != want {
			t.Errorf("%s: %v, want %s", name, got, want)
		}
	}
}

// D3: ten thousand failures are a few lines, whatever they type.
func TestAgent_TenThousandFailuresAreAFewEvents(t *testing.T) {
	w := newWorld()
	a := begun(t, w)
	for i := range 10000 {
		w.ssh(start.Add(time.Duration(i)*12*time.Millisecond), fmt.Sprintf("Failed password for invalid user u%d from 192.0.2.7 port %d ssh2", i, 1024+i))
	}
	w.show()
	w.now = w.now.Add(time.Minute)
	run(t, a)
	total := 0
	for _, e := range w.events[1:] {
		total += e.Count
	}
	if len(w.events) != 3 || total != 10000 {
		t.Fatalf("%d events for %d failures", len(w.events), total)
	}
}

// D4: what was erased while the agent was away is said, with its period, and nothing is said when nothing was.
func TestAgent_AnErasedJournalIsSaid(t *testing.T) {
	w := newWorld()
	a := begun(t, w)
	for i := range 50 {
		w.add(start.Add(time.Duration(i)*time.Second), "x", "1000", "", "noise")
	}
	w.show()
	run(t, a)
	w.ssh(start.Add(55*time.Second), "Accepted password for alice from 192.0.2.7 port 1 ssh2") // never read
	w.ssh(start.Add(70*time.Second), "Accepted password for bob from 192.0.2.7 port 2 ssh2")
	w.show()
	w.erased = 52
	run(t, a)
	got := w.events[1:]
	if len(got) != 2 || got[0].Kind != "collection.lost" || got[0].Reason != hostevents.LostJournal || !got[0].At.Equal(start.Add(49*time.Second)) ||
		!got[0].Until.Equal(start.Add(70*time.Second)) || got[1].Account != "bob" {
		t.Fatalf("%+v", got)
	}
	// The agent starts again, then the journal is erased up to where it was, that entry left.
	w.erased = len(w.entries) - 1
	b := w.agent(a.State)
	if err := b.begin(t.Context()); err != nil {
		t.Fatal(err)
	}
	run(t, b)
	if got := w.kinds(); got[len(got)-1] != "collection.started" {
		t.Fatalf("a loss that did not happen: %v", got)
	}
}

func TestAgent_ItsPositionHoldsNothingOfWhatItRead(t *testing.T) {
	w := newWorld()
	a := begun(t, w)
	w.ssh(start.Add(time.Second), "Accepted password for alice from 192.0.2.7 port 4022 ssh2")
	w.ssh(start.Add(time.Second), "Failed password for invalid user Hunter2 from 192.0.2.7 port 4022 ssh2")
	w.show()
	run(t, a)
	entries, _ := os.ReadDir(a.State)
	for _, f := range entries {
		text, err := os.ReadFile(filepath.Join(a.State, f.Name()))
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range []string{"alice", "192.0.2.7", "Hunter2"} {
			if strings.Contains(string(text), s) {
				t.Errorf("%s holds %s: %s", f.Name(), s, text)
			}
		}
	}
}

func TestAgent_AJournalThatShowsNothingIsNoSignOfLife(t *testing.T) {
	w := newWorld()
	a := begun(t, w)
	w.now, w.erased = w.now.Add(10*time.Minute), w.shown
	if err := a.round(t.Context()); !errors.Is(err, errNoJournal) || w.beats != 0 {
		t.Fatalf("%v, and %d signs of life", err, w.beats)
	}
}

func TestAgent_AnIdleHostGivesASignOfLifeAMinute(t *testing.T) {
	w := newWorld()
	a := begun(t, w)
	for range 300 { // ten minutes
		w.now = w.now.Add(pause)
		run(t, a)
	}
	if w.beats < 9 || w.beats > 10 {
		t.Fatalf("%d signs of life in ten minutes", w.beats)
	}
}

// The centre whose database went back is told what it lost; the one that holds what this agent never sent
// is told nothing more.
func TestAgent_ACentreThatDisagrees(t *testing.T) {
	w := newWorld()
	a := begun(t, w)
	w.ssh(start.Add(time.Second), "Accepted password for alice from 192.0.2.7 port 1 ssh2")
	w.show()
	run(t, a)
	w.last, w.sha, w.lastAt, w.events = 1, "other", start, w.events[:1]
	w.ssh(start.Add(3*time.Second), "Accepted password for bob from 192.0.2.7 port 2 ssh2")
	w.show()
	run(t, a)
	if got := w.events[1:]; len(got) != 2 || got[0].Reason != hostevents.LostCentre || !got[0].At.Equal(start) || got[1].Account != "bob" {
		t.Fatalf("%+v", got)
	}

	w.last, w.sha = w.last+3, "another machine"
	w.ssh(start.Add(5*time.Second), "Accepted password for alice from 192.0.2.7 port 3 ssh2")
	w.show()
	ctx, stop := context.WithCancel(t.Context())
	tries := 0
	a.sleep = func(context.Context, time.Duration) {
		if tries++; tries == 5 {
			stop()
		}
	}
	if err := a.round(ctx); !errors.Is(err, context.Canceled) || len(w.events) != 3 {
		t.Fatalf("%v, %d events", err, len(w.events))
	}
}

func TestAgent_APositionThatCannotBeReadIsALoss(t *testing.T) {
	w := newWorld()
	a := begun(t, w)
	w.now = w.now.Add(time.Hour)
	for _, text := range []string{"{", "{}", ""} {
		if err := os.WriteFile(filepath.Join(a.State, positionFile), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		b := w.agent(a.State)
		if err := b.begin(t.Context()); err != nil {
			t.Fatal(err)
		}
		if e := w.events[len(w.events)-2]; e.Reason != hostevents.LostPosition {
			t.Fatalf("%q: %+v", text, w.events)
		}
	}
}

func TestAlone(t *testing.T) {
	dir, err := os.MkdirTemp("", "alone-") // Windows does not remove what this process holds until it ends
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	if err := alone(dir); err != nil {
		t.Fatal(err)
	}
	if err := alone(dir); err == nil {
		t.Fatal("two agents in one directory")
	}
}

// An agent killed at any moment, whose answers are lost at any moment, makes the centre hold the same
// events as one that never stopped, once each and in the same order.
func TestAgent_StoppedAnywhereItLosesAndRepeatsNothing(t *testing.T) {
	stops := 0
	for seed := range uint64(80) {
		r := rand.New(rand.NewPCG(seed, 251))
		w := newWorld()
		at := start
		for range 400 {
			at = at.Add(time.Duration(r.IntN(4000)) * time.Millisecond)
			port := 1024 + r.IntN(4)
			switch r.IntN(8) {
			case 0:
				w.ssh(at, fmt.Sprintf("Accepted password for alice from 192.0.2.%d port %d ssh2", r.IntN(3), port))
			case 1, 2:
				w.ssh(at, fmt.Sprintf("Failed password for alice from 192.0.2.%d port %d ssh2", r.IntN(3), port))
			case 3:
				w.ssh(at, fmt.Sprintf("Invalid user x from 192.0.2.%d port %d", r.IntN(3), port))
			case 4:
				w.add(at, "sudo", "1000", "/usr/bin/sudo", "alice : PWD=/ ; USER=root ; COMMAND=/bin/x")
			case 5:
				w.add(at, "sshd", "1000", "", "Accepted password for root from 192.0.2.1 port 1 ssh2")
			default:
				w.add(at, "x", "1000", "", "noise")
			}
		}
		play := func(fail func() (bool, bool)) []hostevents.Event {
			r := rand.New(rand.NewPCG(seed, 1)) // the journal shows itself in the same steps
			w.shown, w.last, w.sha, w.events, w.fail = 1, 0, "", nil, nil
			w.now = start
			a := begun(t, w)
			w.fail = fail
			for w.shown < len(w.entries) {
				w.shown = min(len(w.entries), w.shown+r.IntN(40))
				w.now = w.entries[w.shown-1].At.Add(time.Duration(r.IntN(70)) * time.Second)
				if w.shown < len(w.entries) && w.now.After(w.entries[w.shown].At) {
					w.now = w.entries[w.shown].At // the journal shows all there is at that time
				}
				for {
					ctx, kill := context.WithCancel(t.Context())
					a.sleep = func(context.Context, time.Duration) { kill() } // an answer is lost: it dies there
					err := a.round(ctx)
					kill()
					if err == nil && !a.late {
						break
					}
					for err != nil {
						stops++
						a = w.agent(a.State)
						ctx, kill := context.WithCancel(t.Context())
						a.sleep = func(context.Context, time.Duration) { kill() }
						err = a.begin(ctx)
						kill()
					}
				}
			}
			w.fail, w.now = nil, w.now.Add(time.Hour)
			run(t, a)
			var out []hostevents.Event
			for _, e := range w.events {
				if e.Kind != hostevents.KindStarted {
					out = append(out, e)
				}
			}
			return out
		}
		want := play(nil)
		got := play(func() (bool, bool) { n := r.IntN(10); return n == 0, n == 1 })
		if !reflect.DeepEqual(got, want) {
			for i := range min(len(got), len(want)) {
				if got[i] != want[i] {
					t.Fatalf("seed %d: event %d is %+v, want %+v (%d events, want %d)", seed, i, got[i], want[i], len(got), len(want))
				}
			}
			t.Fatalf("seed %d: %d events, want %d", seed, len(got), len(want))
		}
	}
	if stops < 300 {
		t.Fatalf("it was stopped %d times only", stops)
	}
}
