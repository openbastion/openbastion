package internal

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"iter"
	"math/rand/v2"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"github.com/openbastion/openbastion/pkg/agentlink/hostevents"
)

// What these files hold was written by Windows Server 2022 and 2025.
func windowsLines(t testing.TB, file string) (out [][]byte) {
	t.Helper()
	text, err := os.ReadFile("testdata/" + file)
	if err != nil {
		t.Fatal(err)
	}
	for line := range bytes.Lines(text) {
		out = append(out, bytes.TrimSpace(line))
	}
	return out
}

var windowsHost = windowsNames{computer: "runnervm4wwbs", account: func(sid string) (string, string) {
	if strings.HasSuffix(sid, "-1003") {
		return "RUNNERVM4WWBS", "alice"
	}
	return "", ""
}}

func said(e hostevents.Event) string {
	s := e.Kind
	for _, v := range []string{e.Account, e.Target, e.Method, e.Address, e.Watch, e.Reason, e.Session, e.Program} {
		if v != "" {
			s += " " + v
		}
	}
	if e.UID != nil {
		s += fmt.Sprintf(" #%d", *e.UID)
	}
	if e.Count > 0 {
		s += fmt.Sprintf(" x%d", e.Count)
	}
	return s
}

func TestWindows_WhatItsSecurityLogSays(t *testing.T) {
	var got []string
	for _, line := range windowsLines(t, "security.xml") {
		i, err := windowsHost.read(securityLog, line)
		if err != nil {
			t.Fatal(err)
		}
		if i.entry.Passed {
			continue
		}
		if i.entry.As == notUnderstood || i.number == 0 || i.entry.At.Year() != 2027 {
			t.Errorf("%+v: %s", i, line)
		}
		got = append(got, said(*i.entry.Fact))
	}
	gone := "S-1-5-21-1415638094-3867127699-1520483032-1004"
	want(t, "the log", got,
		"account.password_reset runneradmin #500",
		"account.enabled alice #1003", "account.password_reset alice #1003",
		"account.enabled bob #1004", "account.password_reset bob #1004",
		"group.joined alice Administrators", "group.joined "+gone+" Remote Desktop Users",
		"remote.login bob rdp 10.1.0.102",
		"remote.login_failed alice network 10.1.0.102", "remote.login_failed network 10.1.0.102", "remote.login alice network 10.1.0.102", "remote.login_failed bob network 10.1.0.102",
		"account.renamed robert bob #1004", "account.disabled robert #1004", "account.enabled robert #1004", "account.password_reset robert #1004",
		"group.left alice Administrators", "group.left "+gone+" Remote Desktop Users", "account.removed robert",
		"watch.stopped logins", "watch.started logins", "collection.lost journal_erased")
}

// Each entry, with one thing changed, is another one or none.
func TestWindows_WhatIsNotAnEntry(t *testing.T) {
	line := func(id, part string) string {
		for _, l := range windowsLines(t, "security.xml") {
			if strings.Contains(string(l), "<EventID>"+id+"<") && strings.Contains(string(l), part) {
				return string(l)
			}
		}
		t.Fatal(id, part)
		return ""
	}
	network, desktop := line("4624", "<Data Name='TargetUserName'>alice<"), line("4624", "'LogonType'>10<")
	failed, unknown, member, policy := line("4625", "TargetUserName'>bob<"), line("4625", "nobody-here"), line("4732", "-1003<"), line("4719", "%%8448")
	put := func(l, name, value string) string {
		i := strings.Index(l, "<Data Name='"+name+"'>")
		if i < 0 {
			t.Fatal(name)
		}
		i += len("<Data Name='" + name + "'>")
		return l[:i] + value + l[i+strings.Index(l[i:], "<"):]
	}
	for _, c := range []struct{ name, line, want string }{
		{"a login by the network of who is no administrator", put(network, "ElevatedToken", "%%1843"), ""},
		{"of a computer", put(network, "TargetUserName", "HOST$"), ""},
		{"from this host", put(network, "IpAddress", "127.0.0.1"), ""},
		{"from nowhere, as sshd's own", put(network, "IpAddress", "-"), ""},
		{"from an address of IPv4 in IPv6", put(network, "IpAddress", "::ffff:192.0.2.9"), "remote.login alice network 192.0.2.9"},
		{"of another domain", put(network, "TargetDomainName", "CORP"), `remote.login CORP\alice network 10.1.0.102`},
		{"the lesser half of an administrator's desktop", put(desktop, "TargetLinkedLogonId", "0x1234"), ""},
		{"its other half", put(put(desktop, "TargetLinkedLogonId", "0x1234"), "ElevatedToken", "%%1842"), "remote.login bob rdp 10.1.0.102"},
		{"a desktop taken up again", put(desktop, "LogonType", "7"), "remote.login bob rdp 10.1.0.102"},
		{"a screen unlocked", put(put(desktop, "LogonType", "7"), "IpAddress", "127.0.0.1"), ""},
		{"a name with spaces", put(desktop, "TargetUserName", "Jean de la Tour"), "remote.login Jean de la Tour rdp 10.1.0.102"},
		{"a desktop refused", put(failed, "LogonType", "10"), "remote.login_failed bob rdp 10.1.0.102"},
		{"a reason this agent does not know", put(failed, "SubStatus", "0xc0000999"), "remote.login_failed network 10.1.0.102"},
		{"a locked account", put(put(failed, "Status", "0xC0000234"), "SubStatus", "0x0"), "remote.login_failed bob network 10.1.0.102"},
		{"a password typed as a name", put(unknown, "TargetUserName", "hunter2"), "remote.login_failed network 10.1.0.102"},
		{"a member of a domain", put(member, "MemberSid", "S-1-5-21-9-9-9-512"), "group.joined S-1-5-21-9-9-9-512 Administrators"},
		{"the group of every account", put(put(member, "TargetSid", "S-1-5-21-1-2-3-513"), "TargetUserName", "None"), ""},
		{"another policy", put(policy, "SubcategoryGuid", "{0cce9216-69ae-11d9-bed3-505054503030}"), ""},
		{"that of the accounts", put(policy, "SubcategoryGuid", "{0CCE9235-69AE-11D9-BED3-505054503030}"), "watch.stopped accounts"},
		{"failures no longer recorded", put(policy, "AuditPolicyChanges", "%%8450"), "watch.stopped logins"},
		{"a name no event holds", put(desktop, "TargetUserName", "a&#10;b"), "? Security"},
		{"what XML does not allow", put(unknown, "TargetUserName", "\x01&&<"), "? Security"},
	} {
		i, err := windowsHost.read(securityLog, []byte(c.line))
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		got := ""
		if !i.entry.Passed {
			if got = said(*i.entry.Fact); i.entry.As == notUnderstood {
				got = "? " + i.entry.Fact.Program
			}
		}
		if got != c.want || i.number == 0 {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
		if strings.Contains(got, "hunter2") {
			t.Errorf("%s: what was typed leaves the host", c.name)
		}
	}
	if _, err := windowsHost.read(securityLog, []byte("<Event>")); err == nil {
		t.Error("an entry without a number has none to go on from")
	}
}

func FuzzWindowsEvent(f *testing.F) {
	for _, l := range windowsLines(f, "security.xml") {
		f.Add(l)
	}
	for _, l := range windowsLines(f, "openssh.xml") {
		f.Add(l)
	}
	f.Fuzz(func(t *testing.T, line []byte) {
		for _, log := range []string{securityLog, sshLog} {
			i, err := windowsHost.read(log, line)
			if err != nil || i.entry.Fact == nil || i.entry.As == notUnderstood {
				continue
			}
			if e := *i.entry.Fact; !understood(e, start) {
				t.Fatalf("%+v is no event", e)
			}
		}
	})
}

func TestEventQuery(t *testing.T) {
	if got := eventQuery(sshLog, 7); got != `<QueryList><Query Id="0"><Select Path="OpenSSH/Operational">*[System[EventRecordID&gt;7]]</Select></Query></QueryList>` {
		t.Error(got)
	}
	if got := eventQuery(securityLog, 7); strings.Count(got, "EventRecordID&gt;7 and (") != 2 || !strings.Contains(got, "EventID=1102") || !strings.Contains(got, `(EventID=4624 or EventID=4625)] and EventData[(Data[@Name='LogonType']=3`) {
		t.Error(got)
	}
}

// fakeLog is a log of which a part was erased, and which shows its entries late.
type fakeLog struct {
	items  []item
	shown  int
	from   int64
	absent bool
}

func (l *fakeLog) numbered(name string) numbered {
	return numbered{name: name,
		bounds: func(context.Context) (bounds, error) {
			if l.absent {
				return bounds{}, nil
			}
			if l.shown == 0 {
				return bounds{state: empty}, nil
			}
			return bounds{from: l.from, last: l.items[l.shown-1].number, state: holds}, nil
		},
		after: func(_ context.Context, number int64) iter.Seq2[item, error] {
			return func(yield func(item, error) bool) {
				for _, i := range l.items[:l.shown] {
					if i.number > number && i.number > l.from && !yield(i, nil) {
						return
					}
				}
			}
		}}
}

func windowsAgent(t *testing.T, w *world, security, ssh *fakeLog, settle time.Duration) *Agent {
	a := w.agent(t.TempDir())
	a.journal, a.settle = merged(func() time.Time { return w.now }, settle, security.numbered("security"), ssh.numbered("ssh")), settle
	return a
}

func TestWindows_BothLogsAreOneJournal(t *testing.T) {
	w := &world{}
	line := func(file, part string, number int64, at time.Time) item {
		log := map[string]string{"security.xml": securityLog, "openssh.xml": sshLog}[file]
		for _, l := range windowsLines(t, file) {
			if strings.Contains(string(l), part) {
				i, err := windowsHost.read(log, l)
				if err != nil {
					t.Fatal(err)
				}
				i.number, i.entry.At = number, at
				return i
			}
		}
		t.Fatal(part)
		return item{}
	}
	s := func(n int) time.Time { return start.Add(time.Duration(n) * time.Second) }
	byNetwork, byDesktop := line("security.xml", "TargetUserName'>alice</Data><Data Name='TargetDomainName'>runnervm4wwbs</Data><Data Name='TargetLogonId'>", 12, s(10)), line("security.xml", "'LogonType'>10<", 14, s(11))
	desktop := *byDesktop.entry.Fact
	desktop.Account = "alice"
	byDesktop.entry.Fact = &desktop
	forged := line("openssh.xml", "ID openbastion", 8, s(21))
	forged.entry.System = false
	security := &fakeLog{shown: 1, items: []item{
		{10, entry{At: s(0), Passed: true}},
		{11, entry{At: s(5), Passed: true}},
		byNetwork, // the same login, before its desktop opens
		byDesktop,
		line("security.xml", "nobody-here", 15, s(30)),
		line("security.xml", "nobody-here", 16, s(31)),
		{17, entry{At: s(200), Passed: true}},
	}}
	ssh := &fakeLog{items: []item{line("openssh.xml", "Accepted publickey for alice from 127.0.0.1 port 64555", 7, s(20)), forged}}
	w.now = s(3)
	a := windowsAgent(t, w, security, ssh, 3*time.Second)
	if err := a.begin(t.Context()); err != nil {
		t.Fatal(err)
	}
	if a.at.Mark != "security=10" {
		t.Errorf("it begins after %q", a.at.Mark)
	}
	security.shown, ssh.shown, w.now = len(security.items), len(ssh.items), s(22)
	run(t, a)
	w.now = s(300)
	run(t, a)
	var got []string
	for _, e := range w.events {
		got = append(got, said(e))
	}
	want(t, "both", got, hostevents.KindStarted, "remote.login alice rdp 10.1.0.102", "ssh.login alice publickey 127.0.0.1",
		"collection.unverified sshd x1", "remote.login_failed network 10.1.0.102 x2")
	if a.at.Mark != "security=17 ssh=8" {
		t.Errorf("it is at %q", a.at.Mark)
	}

	// Cleared while it did not look: its numbers go on, and what they were is gone.
	security.items = append(security.items, line("security.xml", "<EventID>1102<", 40, s(310)))
	security.from, security.shown, w.now, w.events = 39, len(security.items), s(400), nil
	run(t, a)
	got = nil
	for _, e := range w.events {
		got = append(got, said(e))
	}
	want(t, "erased", got, "collection.lost journal_erased", "collection.lost journal_erased")

	// Made again, its numbers begin again.
	ssh.items, ssh.shown, ssh.from, w.now, w.events = []item{line("openssh.xml", "Invalid user", 1, s(500))}, 1, 0, s(600), nil
	run(t, a)
	got = nil
	for _, e := range w.events {
		got = append(got, said(e))
	}
	want(t, "made again", got, "collection.lost journal_erased", "ssh.login_failed 127.0.0.1 x1")
}

// The attack of a stop at any time, on two logs that show their entries late and not together.
func TestMerged_StoppedAnywhereItLosesAndRepeatsNothing(t *testing.T) {
	stops := 0
	const settle = 3 * time.Second
	for seed := range uint64(60) {
		r := rand.New(rand.NewPCG(seed, 252))
		logs := [2]*fakeLog{{}, {}}
		seen := [2][]time.Time{} // when each entry can be read
		at := start
		for n := range 300 {
			at = at.Add(time.Duration(r.IntN(4000)) * time.Millisecond)
			which := r.IntN(2)
			e := entry{At: at, Passed: r.IntN(3) == 0}
			if !e.Passed {
				e.Fact = &hostevents.Event{Kind: hostevents.KindRemote, Account: "alice", Method: "network", Address: fmt.Sprintf("192.0.2.%d", r.IntN(3))}
				if e.As = oneFailure; r.IntN(3) == 0 {
					e.Fact.Method, e.As = "rdp", oneEvent
				}
			}
			logs[which].items = append(logs[which].items, item{int64(n + 1), e})
			late := at.Add(time.Duration(r.IntN(int(settle))))
			if k := len(seen[which]); k > 0 && seen[which][k-1].After(late) {
				late = seen[which][k-1]
			}
			seen[which] = append(seen[which], late)
		}
		play := func(fail func() (bool, bool)) []hostevents.Event {
			w := &world{now: start}
			show := func() {
				for i, l := range logs {
					l.shown = 0
					for l.shown < len(seen[i]) && !seen[i][l.shown].After(w.now) {
						l.shown++
					}
				}
			}
			show()
			for logs[0].shown == 0 || logs[1].shown == 0 {
				w.now = w.now.Add(time.Second)
				show()
			}
			begin := func(state string) *Agent {
				a := windowsAgent(t, w, logs[0], logs[1], settle)
				if state != "" {
					a.State = state
				}
				return a
			}
			a := begin("")
			if err := a.begin(t.Context()); err != nil {
				t.Fatal(err)
			}
			w.fail = fail
			steps := rand.New(rand.NewPCG(seed, 1))
			for w.now.Before(at.Add(5 * time.Minute)) {
				w.now = w.now.Add(time.Duration(steps.IntN([]int{1500, 1500, 1500, 30000}[steps.IntN(4)])) * time.Millisecond)
				show()
				for {
					ctx, kill := context.WithCancel(t.Context())
					a.sleep = func(context.Context, time.Duration) { kill() }
					err := a.round(ctx)
					kill()
					if err == nil && !a.late {
						break
					}
					for err != nil {
						stops++
						a = begin(a.State)
						ctx, kill := context.WithCancel(t.Context())
						a.sleep = func(context.Context, time.Duration) { kill() }
						err = a.begin(ctx)
						kill()
					}
				}
			}
			w.fail = nil
			run(t, a)
			return slices.DeleteFunc(w.events, func(e hostevents.Event) bool { return e.Kind == hostevents.KindStarted })
		}
		want := play(nil)
		got := play(func() (bool, bool) { n := r.IntN(10); return n == 0, n == 1 })
		if len(want) < 50 || !reflect.DeepEqual(got, want) {
			for i := range min(len(got), len(want)) {
				if got[i] != want[i] {
					t.Fatalf("seed %d: event %d is %+v, want %+v (%d events, want %d)", seed, i, got[i], want[i], len(got), len(want))
				}
			}
			t.Fatalf("seed %d: %d events, want %d", seed, len(got), len(want))
		}
	}
	if stops < 200 {
		t.Fatalf("it was stopped %d times only", stops)
	}
}

// What Windows says of a directory, made here as its documentation describes it.
func TestDirectoryEntry(t *testing.T) {
	entry := func(name string, changed time.Time, last bool) []byte {
		units := utf16.Encode([]rune(name))
		out := make([]byte, (104+2*len(units)+7)/8*8)
		if !last {
			binary.LittleEndian.PutUint32(out, uint32(len(out)))
		}
		binary.LittleEndian.PutUint64(out[32:], uint64(changed.UnixNano()/100+116444736000000000))
		binary.LittleEndian.PutUint32(out[60:], uint32(2*len(units)))
		for i, u := range units {
			binary.LittleEndian.PutUint16(out[104+2*i:], u)
		}
		return out
	}
	text := slices.Concat(entry(".", start, false), entry("sshd_config", start.Add(time.Hour), false), entry("administrators_authorized_keys", start.Add(2*time.Hour), true))
	for name, want := range map[string]time.Time{"administrators_authorized_keys": start.Add(2 * time.Hour), "SSHD_Config": start.Add(time.Hour), "administrators": {}, "": {}} {
		if got, found := directoryEntry(text, name); !got.Equal(want) || found != !want.IsZero() {
			t.Errorf("%q: %s, %t", name, got, found)
		}
	}
	for n := range text { // cut anywhere, it is not read past its end
		_, _ = directoryEntry(text[:n], "nobody")
	}
	binary.LittleEndian.PutUint32(text[60:], 1<<31)
	if _, found := directoryEntry(text, "sshd_config"); found {
		t.Error("a name longer than what there is")
	}
}
