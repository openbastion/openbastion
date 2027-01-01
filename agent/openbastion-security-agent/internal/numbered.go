package internal

import (
	"context"
	"fmt"
	"iter"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
)

// numbered is a log whose entries have numbers that only grow: a channel of Windows, or what the helper of
// macOS writes.
type numbered struct {
	name string
	// bounds says from which number the log still holds everything that follows, and its last one.
	bounds func(ctx context.Context) (bounds, error)
	// after gives the entries that matter here, after that number and in their order.
	after func(ctx context.Context, number int64) iter.Seq2[item, error]
}

type bounds struct {
	from, last int64
	state      logState
}

type logState int

const (
	absent logState = iota // this host has no such log, yet
	empty                  // it says nothing of its numbers
	holds
)

type item struct {
	number int64
	entry  entry
}

// places is the cursor of several logs: the number of the last entry read in each, "security=12 ssh=7".
type places map[string]int64

func readPlaces(cursor string) places {
	p := places{}
	for _, one := range strings.Fields(cursor) {
		name, number, _ := strings.Cut(one, "=")
		if n, err := strconv.ParseInt(number, 10, 64); err == nil {
			p[name] = n
		}
	}
	return p
}

func (p places) String() string {
	var out []string
	for _, name := range slices.Sorted(maps.Keys(p)) {
		out = append(out, fmt.Sprintf("%s=%d", name, p[name]))
	}
	return strings.Join(out, " ")
}

// merged reads several logs as one journal, in the order of their dates. Nothing later than settle ago is
// read: an entry of one log could still come before it in another, and the order would not be the same twice.
func merged(now func() time.Time, settle time.Duration, logs ...numbered) journal {
	return func(ctx context.Context, cursor string, use func(entry) bool) error {
		type head struct {
			log  numbered
			last int64
			next func() (item, error, bool)
			item item
			more bool
		}
		at, until, erased := readPlaces(cursor), now().Add(-settle).UTC(), time.Time{}
		pass := func(when time.Time) bool {
			return use(entry{Cursor: at.String(), At: when, Passed: true})
		}
		var heads []*head
		for _, log := range logs {
			b, err := log.bounds(ctx)
			if err != nil {
				return fmt.Errorf("the log %s: %w", log.name, err)
			}
			if b.state == absent {
				continue
			}
			if b.state == empty { // where it will go on from is not known: what it says next will all be read
				continue
			}
			if cursor == "" {
				at[log.name] = b.last
				continue
			}
			number, known := at[log.name]
			gone := known && (b.from > number || b.last < number)
			if gone || !known {
				number = b.from
			}
			next, stop := iter.Pull2(log.after(ctx, number))
			defer stop()
			h := &head{log: log, last: b.last, next: next}
			if h.item, err, h.more = next(); err != nil {
				return fmt.Errorf("the log %s: %w", log.name, err)
			}
			if gone {
				at[log.name] = number
				if erased = until; h.more && h.item.entry.At.Before(until) {
					erased = h.item.entry.At
				}
			}
			heads = append(heads, h)
		}
		if cursor == "" {
			if len(at) > 0 {
				pass(until)
			}
			return nil
		}
		// The first entry is the one of the cursor, or else says that the journal no longer holds it.
		if erased.IsZero() {
			if !use(entry{Cursor: cursor, At: until, Passed: true}) {
				return nil
			}
		} else if !pass(erased) {
			return nil
		}
		for {
			var first *head
			for _, h := range heads {
				if h.more && (first == nil || h.item.entry.At.Before(first.item.entry.At)) {
					first = h
				}
			}
			if first == nil || first.item.entry.At.After(until) {
				break
			}
			at[first.log.name] = first.item.number
			first.item.entry.Cursor = at.String()
			if !use(first.item.entry) {
				return nil
			}
			var err error
			if first.item, err, first.more = first.next(); err != nil {
				return fmt.Errorf("the log %s: %w", first.log.name, err)
			}
		}
		// What a log holds after its last entry that matters is not to be looked through again.
		for _, h := range heads {
			if !h.more {
				at[h.log.name] = max(at[h.log.name], h.last)
			}
		}
		if at.String() != cursor {
			pass(until)
		}
		return nil
	}
}
