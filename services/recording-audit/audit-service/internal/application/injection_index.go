package application

import (
	"bytes"
	"cmp"
	"encoding/hex"
	"fmt"
	"slices"
	"time"

	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/domain"
)

// injectionIndex says when each injection of the verified chain left evidence, archived months included:
// what must be read to classify it (ADR-0249). Nothing leaves it.
type injectionIndex struct {
	places []injectionPlace
	byID   map[injectionID]int
}

type injectionID [16]byte

type injectionPlace struct {
	id      injectionID
	starts  int
	started int64 // of its last start event, in microseconds, as all times here
	count   int   // of evidence; the first two are in at, the others in more
	at      [2]int64
	more    []int64
}

// injectionOf says which injection the event is evidence of.
func injectionOf(e *domain.Event) (id injectionID, ok bool) {
	if e.ResourceType != "session" || (e.Action != secretInjectionStarted && e.Action != secretInjectionDone && e.Action != secretInjectionFailed) ||
		!validInjectionID(e.Details["injection_id"]) {
		return id, false
	}
	_, err := hex.Decode(id[:], []byte(e.Details["injection_id"]))
	return id, err == nil
}

// add takes an event once, in any order.
func (x *injectionIndex) add(e *domain.Event) {
	id, ok := injectionOf(e)
	if !ok {
		return
	}
	i, known := x.byID[id]
	if !known {
		if x.byID == nil {
			x.byID = map[injectionID]int{}
		}
		i = len(x.places)
		x.byID[id] = i
		x.places = append(x.places, injectionPlace{id: id})
	}
	p, at := &x.places[i], e.Timestamp.UnixMicro()
	if e.Action == secretInjectionStarted {
		p.starts++
		p.started = at
	}
	if p.count < len(p.at) {
		p.at[p.count] = at
	} else {
		p.more = append(p.more, at)
	}
	p.count++
}

func (p *injectionPlace) times() []int64 {
	return append(slices.Clone(p.at[:min(p.count, len(p.at))]), p.more...)
}

func (p *injectionPlace) firstSeen() time.Time { return time.UnixMicro(slices.Min(p.times())) }

// newestFirst is the order in which injections are listed; those without one start event come last.
func newestFirst(a, b injectionPlace) int {
	if one, other := a.starts == 1, b.starts == 1; one != other {
		if one {
			return -1
		}
		return 1
	} else if one && a.started != b.started {
		return cmp.Compare(b.started, a.started)
	}
	return bytes.Compare(b.id[:], a.id[:])
}

// injectionRead gathers the evidence of some injections during a read of the chain.
type injectionRead struct {
	places []injectionPlace
	wanted map[injectionID]int // what is still to be found
	at     []int64
	events []*domain.Event
}

func newInjectionRead(places []injectionPlace) *injectionRead {
	r := &injectionRead{places: places, wanted: make(map[injectionID]int, len(places))}
	for _, p := range places {
		r.wanted[p.id] = p.count
		r.at = append(r.at, p.times()...)
	}
	slices.Sort(r.at)
	return r
}

// touches says whether what goes from first to last may hold evidence.
func (r *injectionRead) touches(first, last time.Time) bool {
	i, _ := slices.BinarySearch(r.at, first.UnixMicro())
	return i < len(r.at) && r.at[i] <= last.UnixMicro()
}

func (r *injectionRead) add(e *domain.Event) {
	id, ok := injectionOf(e)
	if _, wanted := r.wanted[id]; ok && wanted {
		r.wanted[id]--
		r.events = append(r.events, e)
	}
}

// outcomes classifies the injections, in the order they were asked, once all their evidence was read.
func (r *injectionRead) outcomes() ([]SecretInjectionOutcome, error) {
	for id, left := range r.wanted {
		if left != 0 {
			return nil, fmt.Errorf("injection %x: the evidence read is not the evidence verified (%d apart)", id, left)
		}
	}
	byID := classifyInjections(r.events)
	out := make([]SecretInjectionOutcome, 0, len(r.places))
	for _, p := range r.places {
		out = append(out, byID[hex.EncodeToString(p.id[:])])
	}
	return out, nil
}
