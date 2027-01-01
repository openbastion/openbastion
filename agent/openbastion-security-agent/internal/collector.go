package internal

import (
	"os/user"
	"slices"
	"time"

	"github.com/openbastion/openbastion/pkg/agentlink/hostevents"
)

// maxGroups bounds what is kept in memory of one minute of failures: past it, the minute is sent in two.
const maxGroups = 5000

// sshd is believed from one of these programs, and under the account 0: a user may run the same program,
// and it writes the same lines under their own account.
var sshdPrograms = map[string]bool{
	"/usr/sbin/sshd": true,
	// Since OpenSSH 9.8 a second program serves the connection.
	"/usr/lib/openssh/sshd-session": true, "/usr/libexec/openssh/sshd-session": true, "/usr/libexec/sshd-session": true, "/usr/lib/ssh/sshd-session": true,
}

var sudoPrograms = map[string]bool{"/usr/bin/sudo": true}

// wrote says whether e comes from one of these programs, of that name. sudo ends as soon as it has refused,
// and sshd after some failures: journald then finds its name and its capabilities, no longer its path.
// Later still, on a busy host, it finds nothing, and the line is counted without being believed.
// Without root, only a namespace of one's own gives those to a program one chose, and the path with them.
func wrote(e entry, name string, programs map[string]bool) bool {
	return programs[e.Program] || e.Program == "" && e.Ending == name
}

// names tells the accounts of this host.
type names struct {
	byUID  func(uid string) (name string, known bool)
	exists func(name string) bool
}

var hostNames = names{
	byUID: func(uid string) (string, bool) {
		u, err := user.LookupId(uid)
		if err != nil {
			return "", false
		}
		return u.Username, true
	},
	exists: func(name string) bool { _, err := user.Lookup(name); return err == nil },
}

// vouches says whether the account uid may have sudo write name. A user can put a program of their own at
// /usr/bin/sudo, in a namespace of theirs, where journald reads that path: they may so lie about
// themselves, and about nobody else. An account from a directory that this program cannot read is believed
// as long as it takes no local name.
func (n names) vouches(uid, name string) bool {
	if uid == "0" {
		return true
	}
	if own, known := n.byUID(uid); known {
		return own == name
	}
	return uid != "" && !n.exists(name)
}

// collector turns the entries of the journal into events. The same entries always give the same events in
// the same order: that is what lets an agent that stopped read a minute again, and leave out what was
// already kept.
type collector struct {
	names names

	minute     time.Time // of the groups below
	groups     map[groupKey]*group
	order      []groupKey
	previous   string // the cursor of the last entry read
	previousAt time.Time

	emitted int64 // events made since the mark
	skip    int64 // the first ones, already kept by the centre
	queue   []hostevents.Event
	// The places a stopped agent may begin again from: nothing read before them is still to be sent.
	places []place
}

// place: the entry read last, and how many events had been made by then.
type place struct {
	cursor string
	at     time.Time
	made   int64
}

type groupKey struct{ kind, account, address, program string }

type group struct {
	event hostevents.Event
	ports map[int]int // the failures counted for each connection
}

func newCollector(n names, skip int64) *collector {
	return &collector{names: n, groups: map[groupKey]*group{}, skip: skip}
}

// emit queues an event, unless the centre already holds it.
func (c *collector) emit(e hostevents.Event) {
	if c.emitted++; c.emitted > c.skip {
		c.queue = append(c.queue, e)
	}
}

// read takes the next entry.
func (c *collector) read(e entry) {
	if !e.Passed {
		if minute := e.At.Truncate(time.Minute); !minute.Equal(c.minute) {
			c.flush()
			c.minute = minute
		}
		c.take(e)
	}
	c.previous, c.previousAt = e.Cursor, e.At
	if len(c.groups) == 0 {
		c.mark()
	}
}

func (c *collector) take(e entry) {
	if e.Dropped > 0 {
		c.emit(hostevents.Event{Kind: hostevents.KindLost, At: e.At, Until: e.At, Reason: hostevents.LostSuppress, Count: e.Dropped})
		return
	}
	if e.Fact != nil {
		c.fact(e)
		return
	}
	var program string
	var proven bool
	read := readSSH
	switch e.Identifier {
	case "sshd", "sshd-session":
		program, proven = "sshd", e.System || e.UID == "0" && wrote(e, e.Identifier, sshdPrograms)
	case "sudo":
		program, proven, read = "sudo", wrote(e, "sudo", sudoPrograms), readSudo
	default:
		return
	}
	event, means := read(e.Message)
	if means == ofNoInterest {
		return
	}
	if proven && program == "sudo" && means == oneEvent {
		proven = c.names.vouches(e.UID, event.Account)
	}
	switch {
	case !proven:
		c.count(groupKey{kind: hostevents.KindUnverified, program: program}, e, hostevents.Event{Program: program}, 0, false)
	case means == notUnderstood:
		c.count(groupKey{kind: hostevents.KindUnparsed, program: program}, e, hostevents.Event{Program: program}, 0, false)
	case means == oneEvent:
		event.At = e.At
		c.emit(event)
	default:
		port := event.Port
		event.Port = 0
		c.count(groupKey{kind: event.Kind, account: event.Account, address: event.Address}, e, event, port, means == endedEarly)
	}
}

// fact takes what Windows says of itself: only its own security service writes there.
func (c *collector) fact(e entry) {
	event := *e.Fact
	if event.At.IsZero() {
		event.At = e.At
	}
	switch {
	case e.As == notUnderstood:
		c.count(groupKey{kind: hostevents.KindUnparsed, program: event.Program}, e, event, 0, false)
	case e.As == oneFailure:
		c.count(groupKey{kind: event.Kind, account: event.Account, address: event.Address}, e, event, 0, false)
	default:
		if event.Kind == hostevents.KindRemote { // a desktop opens after a login by the network, which is the same one
			c.forget(groupKey{kind: event.Kind, account: event.Account, address: event.Address})
		}
		if event.Kind == hostevents.KindLost {
			event.Until = e.At
		}
		c.emit(event)
	}
}

func (c *collector) forget(key groupKey) {
	if c.groups[key] != nil {
		delete(c.groups, key)
		c.order = slices.DeleteFunc(c.order, func(k groupKey) bool { return k == key })
	}
}

// count adds to the group of key. onlyIfNew: the connection of that port counts once, and only if none of
// its failures did.
func (c *collector) count(key groupKey, e entry, event hostevents.Event, port int, onlyIfNew bool) {
	g := c.groups[key]
	if g == nil {
		if len(c.groups) >= maxGroups {
			c.flush()
		}
		event.Kind, event.At = key.kind, e.At
		g = &group{event: event, ports: map[int]int{}}
		c.groups[key] = g
		c.order = append(c.order, key)
	}
	g.event.Until = e.At
	if event.Method != "" {
		if g.event.Method == "" {
			g.event.Method = event.Method
		} else if g.event.Method != event.Method {
			g.event.Method = "several"
		}
	}
	const onlyEnded = -1 // counted once, for a connection none of whose failures was seen yet
	switch {
	case onlyIfNew && g.ports[port] != 0:
		return
	case onlyIfNew:
		g.ports[port] = onlyEnded
	case g.ports[port] == onlyEnded: // "Invalid user" came first: this failure counts instead of it
		g.ports[port] = 1
		return
	default:
		g.ports[port]++
	}
	g.event.Count++
}

// flush queues the groups of the minute.
func (c *collector) flush() {
	if len(c.groups) == 0 {
		return
	}
	for _, key := range c.order {
		c.emit(c.groups[key].event)
	}
	clear(c.groups)
	c.order = c.order[:0]
	c.mark()
}

// mark notes that nothing read so far is still to be made an event.
func (c *collector) mark() {
	if c.previous == "" {
		return
	}
	p := place{c.previous, c.previousAt, c.emitted}
	// Nothing was made since the last one: this one is as good, and later.
	if n := len(c.places); n > 0 && c.places[n-1].made == p.made {
		c.places[n-1] = p
		return
	}
	c.places = append(c.places, p)
}

// quiet is called when the journal had nothing more, at now: a minute that is over is sent.
func (c *collector) quiet(now time.Time) {
	if !c.minute.IsZero() && now.Sub(c.minute) >= time.Minute {
		c.flush()
	}
}

// erased says that what followed the last entry read is no longer in the journal, whose first entry is now
// of until.
func (c *collector) erased(since, until time.Time) {
	c.flush()
	if until.Before(since) {
		until = since // the clock was moved
	}
	c.emit(hostevents.Event{Kind: hostevents.KindLost, At: since, Until: until, Reason: hostevents.LostJournal})
}

// best gives the last place from which only the first n events made are not needed again: where a stopped
// agent begins, and how many events it leaves out. It forgets the ones before.
func (c *collector) best(n int64) (from place, skip int64, found bool) {
	last := -1
	for i, p := range c.places {
		if p.made <= n {
			last = i
		}
	}
	if last < 0 {
		return place{}, 0, false
	}
	from = c.places[last]
	c.places = append(c.places[:0], c.places[last:]...)
	return from, n - from.made, true
}
