package internal

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"net/http"
	"runtime"
	"time"

	"github.com/openbastion/openbastion/pkg/agentlink"
	"github.com/openbastion/openbastion/pkg/agentlink/hostevents"
	"github.com/openbastion/openbastion/pkg/buildinfo"
)

const (
	// pause is how long a journal that had nothing more is left alone.
	pause = 2 * time.Second
	// maxEntries bounds one reading of the journal: its first entry is then compared again.
	maxEntries = 20000
	maxRetry   = time.Minute
)

// Agent reads the journal of this host and tells Host Telemetry what it understands.
type Agent struct {
	State string // its directory for what it writes

	journal journal
	names   names
	post    func(ctx context.Context, body []byte) (reply, hostevents.Ack, error)
	now     func() time.Time
	sleep   func(ctx context.Context, d time.Duration)
	// settle is how long an entry may take to be seen in the journal after its date.
	settle time.Duration

	at      position
	collect *collector
	watch   *watcher
	acked   int64  // of the events the collector made
	cursor  string // the last entry read
	readAt  time.Time
	late    bool // the journal had more
	ackedAt time.Time
	said    string // the last problem logged, so that it is logged once
}

// New is the agent of an enrolled host.
func New(c Config, identity tls.Certificate, state string) (*Agent, error) {
	l, err := newLink(c, identity, agentlink.Telemetry.Link)
	if err != nil {
		return nil, err
	}
	return &Agent{State: state, journal: hostJournal(state), settle: hostSettle, names: hostNames, now: time.Now, watch: newWatcher(hostNames),
		sleep: func(ctx context.Context, d time.Duration) {
			select {
			case <-ctx.Done():
			case <-time.After(d):
			}
		},
		post: func(ctx context.Context, body []byte) (reply, hostevents.Ack, error) {
			var ack hostevents.Ack
			r, err := l.post(ctx, hostevents.BatchPath, body, &ack)
			return r, ack, err
		}}, nil
}

// Run works until ctx ends.
func (a *Agent) Run(ctx context.Context) error {
	if err := alone(a.State); err != nil {
		return err
	}
	if err := a.begin(ctx); err != nil {
		return err
	}
	for ctx.Err() == nil {
		err := a.round(ctx)
		if err == nil {
			err = a.look(ctx)
		}
		switch {
		case ctx.Err() != nil:
		case err != nil: // no sign of life either: an agent that cannot read must be seen as silent
			a.problem(fmt.Sprintf("the journal cannot be read: %v", err))
			a.sleep(ctx, 10*time.Second)
		case !a.late:
			a.sleep(ctx, pause)
		}
	}
	return nil
}

// problem logs something once, until it is over or something else is wrong.
func (a *Agent) problem(what string) {
	if what != a.said {
		log.Printf("openbastion-security-agent: %s", what)
	}
	a.said = what
}

func (a *Agent) well() {
	if a.said != "" {
		log.Printf("openbastion-security-agent: it works again")
	}
	a.said = ""
}

// begin finds where the agent was, and says that it starts.
func (a *Agent) begin(ctx context.Context) error {
	at, known, err := loadPosition(a.State)
	if err != nil {
		return err
	}
	a.at = at
	first := []hostevents.Event{{Kind: hostevents.KindStarted, At: a.now().UTC()}}
	if known {
		// Empty, it only asks: the last batch may have been kept without its acknowledgement being read.
		if _, err := a.deliver(ctx, nil, a.same); err != nil {
			return err
		}
	} else {
		question, _, err := hostevents.Batch{Version: buildinfo.Version, Arch: runtime.GOARCH}.Encode()
		if err != nil {
			return err
		}
		ack, err := a.send(ctx, question) // number 0 is never the next one: the answer says which is
		if err != nil {
			return err
		}
		if ack == nil {
			return errors.New("Host Telemetry does not say where this agent was")
		}
		for a.at.Mark == "" {
			err := a.journal(ctx, "", func(e entry) bool { a.at.Mark, a.at.MarkAt = e.Cursor, e.At; return true })
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if a.at.Mark == "" {
				a.problem(fmt.Sprintf("%v: %v", errNoJournal, err))
				a.sleep(ctx, 10*time.Second)
			}
		}
		a.at.Last = ack.Last
		if ack.Last > 0 {
			first = append([]hostevents.Event{a.lost(hostevents.LostPosition, ack.LastAt)}, first...)
		}
	}
	if a.watch != nil {
		a.watch.kept = loadSeen(a.State, a.at.Last) // before anything more is numbered
	}
	if _, err := a.deliver(ctx, first, a.same); err != nil {
		return err
	}
	a.collect, a.acked = newCollector(a.names, a.at.Skip), a.at.Skip
	a.cursor, a.readAt = a.at.Mark, a.at.MarkAt
	return nil
}

var errNoJournal = errors.New("the journal shows no entry: " + hostNoJournal)

// same: what is sent does not come from the journal, and moves no mark.
func (a *Agent) same(int) position {
	return position{Mark: a.at.Mark, MarkAt: a.at.MarkAt, Skip: a.at.Skip}
}

func (a *Agent) lost(reason string, since time.Time) hostevents.Event {
	until := a.now().UTC()
	if since.IsZero() || since.After(until) {
		since = until
	}
	return hostevents.Event{Kind: hostevents.KindLost, At: since.UTC(), Until: until, Reason: reason}
}

// round reads what the journal has since the last time, and sends it.
func (a *Agent) round(ctx context.Context) error {
	before, first, read := a.now(), true, 0
	a.late = false
	err := a.journal(ctx, a.cursor, func(e entry) bool {
		if first {
			first = false
			if e.Cursor == a.cursor {
				return true
			}
			// journalctl goes on from the next entry it has, and says nothing.
			a.collect.erased(a.readAt, e.At)
		}
		a.collect.read(e)
		a.cursor, a.readAt = e.Cursor, e.At
		read++
		a.late = len(a.collect.queue) >= hostevents.MaxEvents || read >= maxEntries
		return !a.late
	})
	if err == nil && first {
		err = errNoJournal
	}
	if err == nil && !a.late {
		a.collect.quiet(before.Add(-a.settle))
	}
	for len(a.collect.queue) > 0 && ctx.Err() == nil {
		n, derr := a.deliver(ctx, a.collect.queue, a.after)
		if derr != nil {
			return derr
		}
		a.collect.queue = a.collect.queue[n:]
		a.acked += int64(n)
	}
	if err != nil {
		return err
	}
	if a.now().Sub(a.ackedAt) >= hostevents.Heartbeat {
		_, err = a.deliver(ctx, nil, a.after)
	}
	return err
}

// after is where the agent is once n more of the collector's events are kept.
func (a *Agent) after(n int) position {
	from, skip, found := a.collect.best(a.acked + int64(n))
	if !found {
		return position{Mark: a.at.Mark, MarkAt: a.at.MarkAt, Skip: a.acked + int64(n)}
	}
	return position{Mark: from.cursor, MarkAt: from.at, Skip: skip}
}

// deliver sends the first of events, as many as a batch holds, or a sign of life, until they are
// acknowledged, and says how many they are. then says where the agent is once they are.
func (a *Agent) deliver(ctx context.Context, events []hostevents.Event, then func(n int) position) (int, error) {
	for {
		b := hostevents.Batch{First: a.at.Last + 1, Version: buildinfo.Version, Arch: runtime.GOARCH, Events: events}
		if a.late {
			b.Behind = max(0, int(a.now().Sub(a.readAt).Seconds()))
		}
		body, n, err := b.Encode()
		if err != nil {
			return 0, err
		}
		next := then(n)
		next.Last = a.at.Last + int64(n)
		if len(events) > 0 {
			sum := sha256.Sum256(body)
			a.at.Sending = &sending{SHA256: hex.EncodeToString(sum[:]), Last: next.Last, Mark: next.Mark, MarkAt: next.MarkAt, Skip: next.Skip}
			a.keep()
		}
		ack, err := a.send(ctx, body)
		if err != nil {
			return 0, err
		}
		switch s := a.at.Sending; {
		case ack == nil:
			a.at, a.ackedAt = next, a.now()
			a.keep()
			a.well()
			return n, nil
		case s != nil && ack.Last == s.Last && ack.SHA256 == s.SHA256:
			// The last batch was kept, and its acknowledgement never read.
			a.at = position{Last: s.Last, Mark: s.Mark, MarkAt: s.MarkAt, Skip: s.Skip}
			a.keep()
			if n > 0 {
				return n, nil
			}
		case ack.Last < a.at.Last:
			// Its database was put back to an earlier state. What it lost is said first, apart.
			a.at.Last, a.at.Sending = ack.Last, nil
			if _, err := a.deliver(ctx, []hostevents.Event{a.lost(hostevents.LostCentre, ack.LastAt)}, a.same); err != nil {
				return 0, err
			}
		default:
			a.problem("Host Telemetry holds events of this host that this agent did not send: another machine has its key, or this one was put back to an earlier state. Revoke it in OpenBastion, and enrol it again")
			a.sleep(ctx, maxRetry)
			if ctx.Err() != nil {
				return 0, ctx.Err()
			}
		}
	}
}

// send posts body until the centre says something of it: nil, it is kept; otherwise what it holds.
func (a *Agent) send(ctx context.Context, body []byte) (*hostevents.Ack, error) {
	for wait := time.Second; ; wait = min(2*wait, maxRetry) {
		r, ack, err := a.post(ctx, body)
		switch {
		case ctx.Err() != nil:
			return nil, ctx.Err()
		case err == nil && r.status == http.StatusOK:
			return nil, nil
		case err == nil && r.status == http.StatusConflict:
			return &ack, nil
		case err != nil:
			a.problem(fmt.Sprintf("Host Telemetry cannot be reached, or refuses the key of this agent: %v", err))
		case r.status == http.StatusTooManyRequests:
			a.problem("Host Telemetry asks this agent to slow down")
		default:
			a.problem(fmt.Sprintf("Host Telemetry answers %d", r.status))
		}
		a.sleep(ctx, max(wait, r.wait))
	}
}

// keep writes where the agent is. A disk that is full does not silence it: should it stop then, the centre
// will find its numbers contradictory, and say so.
func (a *Agent) keep() {
	if err := a.at.save(a.State); err != nil {
		log.Printf("openbastion-security-agent: its position cannot be written: %v", err)
	}
}
