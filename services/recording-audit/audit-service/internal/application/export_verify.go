package application

// The offline verifier of what a SIEM received (ADR-0227 §13), without the chain key.

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/domain"
)

// ErrExportLinesDisagree: the lines do not follow one another, or are not what the database holds.
var ErrExportLinesDisagree = errors.New("the exported lines disagree")

const (
	maxExportLineBytes  = 1 << 20
	maxExportProblems   = 20
	exportCompareEvents = 1000
)

// ExportedEvents is the database the lines are compared with, read as of one moment.
type ExportedEvents interface {
	// ByID returns the events there are among ids. Their details are not read.
	ByID(ctx context.Context, ids []string) (map[string]*domain.Event, error)
	OldestID(ctx context.Context) (string, error)
	CountAfter(ctx context.Context, id string) (int64, error)
}

// exportedLine is what is kept of a line: a file may hold millions.
type exportedLine struct {
	sequence   uint64
	id, at     string
	hash, prev [sha256.Size]byte
	first      bool // prev is empty: the first event of the chain
	content    [sha256.Size]byte
}

// ExportSeries is one verified series.
type ExportSeries struct {
	Name                      string
	First, Last               uint64
	FirstAt, LastAt           string
	Repeated                  int
	Heartbeats                int
	LastHeartbeat             string // when the last heartbeat was sent, empty without any
	LastHeartbeatSequence     uint64
	Compared, Archived, Later int64

	lines []exportedLine
	beats []ExportBeat
}

// VerifyExport verifies the lines a SIEM gives back, in any order: for each series, numbers without
// a hole, each hash linked to the one before, and heartbeats that say nothing else. With events,
// each line must also be what the database holds, field by field. Lines of other series than only
// are passed over when it is not empty. What a problem quotes of a line is escaped.
func VerifyExport(ctx context.Context, r io.Reader, only string, events ExportedEvents) ([]*ExportSeries, error) {
	series, err := readExport(r, only)
	if err != nil {
		return nil, err
	}
	var out []*ExportSeries
	var problems problemList
	for _, s := range series {
		if err := s.verify(ctx, events, &problems); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	slices.SortFunc(out, func(a, b *ExportSeries) int { return strings.Compare(a.Name, b.Name) })
	return out, problems.err()
}

type problemList struct {
	n     int
	shown []string
}

func (p *problemList) add(format string, args ...any) {
	if p.n++; len(p.shown) < maxExportProblems {
		p.shown = append(p.shown, fmt.Sprintf(format, args...))
	}
}

func (p *problemList) err() error {
	if p.n == 0 {
		return nil
	}
	if more := p.n - len(p.shown); more > 0 {
		p.shown = append(p.shown, fmt.Sprintf("and %d more", more))
	}
	return fmt.Errorf("%w:\n- %s", ErrExportLinesDisagree, strings.Join(p.shown, "\n- "))
}

func readExport(r io.Reader, only string) (map[string]*ExportSeries, error) {
	out := map[string]*ExportSeries{}
	sc := bufio.NewScanner(r)
	sc.Buffer(nil, maxExportLineBytes)
	for n := 1; sc.Scan(); n++ {
		raw := bytes.TrimSpace(sc.Bytes())
		if len(raw) == 0 {
			continue
		}
		// A SIEM may add fields of its own; they are not looked at.
		var head struct {
			SchemaVersion int    `json:"schemaVersion"`
			Kind          string `json:"kind"`
			Export        string `json:"export"`
		}
		if err := json.Unmarshal(raw, &head); err != nil {
			return nil, fmt.Errorf("line %d is not a JSON object as it was exported", n)
		}
		if head.SchemaVersion != ExportSchemaVersion || head.Export == "" {
			return nil, fmt.Errorf("line %d is not an exported line of version %d", n, ExportSchemaVersion)
		}
		if only != "" && head.Export != only {
			continue
		}
		s := out[head.Export]
		if s == nil {
			s = &ExportSeries{Name: head.Export}
			out[head.Export] = s
		}
		switch head.Kind {
		case "event":
			var l ExportLine
			if err := json.Unmarshal(raw, &l); err != nil {
				return nil, fmt.Errorf("line %d is not an exported event", n)
			}
			kept := exportedLine{sequence: l.Sequence, id: l.ID, at: l.At, first: l.PreviousHash == "", content: lineDigest(l)}
			if l.Sequence == 0 || l.ID == "" || !hexInto(&kept.hash, l.Hash) || !kept.first && !hexInto(&kept.prev, l.PreviousHash) {
				return nil, fmt.Errorf("line %d has no number, no event or no hash", n)
			}
			s.lines = append(s.lines, kept)
		case "heartbeat":
			var b ExportBeat
			if err := json.Unmarshal(raw, &b); err != nil {
				return nil, fmt.Errorf("line %d is not a heartbeat", n)
			}
			if _, err := time.Parse(time.RFC3339Nano, b.At); err != nil {
				return nil, fmt.Errorf("line %d is a heartbeat without a time", n)
			}
			s.beats = append(s.beats, b)
		default:
			return nil, fmt.Errorf("line %d is neither an event nor a heartbeat", n)
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	if len(out) == 0 {
		return nil, errors.New("no exported line to verify")
	}
	return out, nil
}

func hexInto(to *[sha256.Size]byte, s string) bool {
	b, err := hex.DecodeString(s)
	if err != nil || len(b) != len(to) {
		return false
	}
	copy(to[:], b)
	return true
}

func lineDigest(l ExportLine) [sha256.Size]byte {
	b, _ := json.Marshal(l) // strings, numbers and a boolean only: it cannot fail
	return sha256.Sum256(b)
}

func (s *ExportSeries) verify(ctx context.Context, events ExportedEvents, problems *problemList) error {
	if len(s.lines) == 0 {
		problems.add("%q: heartbeats, and not one event", s.Name)
		return nil
	}
	slices.SortStableFunc(s.lines, func(a, b exportedLine) int {
		switch {
		case a.sequence < b.sequence:
			return -1
		case a.sequence > b.sequence:
			return 1
		}
		return 0
	})
	kept := s.lines[:1]
	for _, l := range s.lines[1:] {
		before := kept[len(kept)-1]
		if l.sequence == before.sequence {
			if l.content != before.content {
				problems.add("%q: two different lines have number %d", s.Name, l.sequence)
			}
			s.Repeated++
			continue
		}
		switch {
		case l.sequence == before.sequence+2:
			problems.add("%q: line %d is missing", s.Name, before.sequence+1)
		case l.sequence > before.sequence+2:
			problems.add("%q: lines %d to %d are missing", s.Name, before.sequence+1, l.sequence-1)
		case l.first || l.prev != before.hash:
			problems.add("%q: line %d (event %q) does not follow line %d", s.Name, l.sequence, l.id, before.sequence)
		}
		kept = append(kept, l)
	}
	s.lines = kept
	first, last := kept[0], kept[len(kept)-1]
	s.First, s.FirstAt, s.Last, s.LastAt = first.sequence, first.at, last.sequence, last.at
	s.verifyBeats(problems)
	if events == nil {
		return nil
	}
	return s.compare(ctx, events, problems)
}

// verifyBeats: a heartbeat names the last line sent and its hash. It is what shows that the end of
// the lines is missing.
func (s *ExportSeries) verifyBeats(problems *problemList) {
	s.Heartbeats = len(s.beats)
	var last time.Time
	var furthest uint64
	for _, b := range s.beats {
		at, _ := time.Parse(time.RFC3339Nano, b.At) // checked when read
		if at.After(last) {
			last, s.LastHeartbeat, s.LastHeartbeatSequence = at, b.At, b.LastSequence
		}
		furthest = max(furthest, b.LastSequence)
		i, found := slices.BinarySearchFunc(s.lines, b.LastSequence, func(l exportedLine, n uint64) int {
			switch {
			case l.sequence < n:
				return -1
			case l.sequence > n:
				return 1
			}
			return 0
		})
		switch {
		case found && hex.EncodeToString(s.lines[i].hash[:]) != b.LastHash:
			problems.add("%q: the heartbeat of %q gives line %d another hash", s.Name, b.At, b.LastSequence)
		case i == 0 && !found && b.LastSequence+1 == s.First && b.LastHash != s.lines[0].previousHex():
			problems.add("%q: line %d does not follow what the heartbeat of %q says came before", s.Name, s.First, b.At)
		}
	}
	if furthest > s.Last {
		problems.add("%q: lines %d to %d are missing: a heartbeat says they were sent", s.Name, s.Last+1, furthest)
	}
}

func (l *exportedLine) previousHex() string {
	if l.first {
		return ""
	}
	return hex.EncodeToString(l.prev[:])
}

// compare requires each line to be the event of the database. The oldest may have been archived,
// and only they: whatever was archived came before everything the database still holds.
func (s *ExportSeries) compare(ctx context.Context, events ExportedEvents, problems *problemList) error {
	oldest, err := events.OldestID(ctx)
	if err != nil {
		return err
	}
	for lines := s.lines; len(lines) > 0; {
		batch := lines[:min(exportCompareEvents, len(lines))]
		lines = lines[len(batch):]
		ids := make([]string, len(batch))
		for i, l := range batch {
			ids[i] = l.id
		}
		held, err := events.ByID(ctx, ids)
		if err != nil {
			return err
		}
		for _, l := range batch {
			e := held[l.id]
			switch {
			case e == nil && s.Compared == 0:
				s.Archived++
				continue
			case e == nil:
				problems.add("%q: the event of line %d (%q) is not in the database", s.Name, l.sequence, l.id)
			case s.Compared == 0 && s.Archived > 0 && l.id != oldest:
				problems.add("%q: the events of the first %d lines are not in the database, which holds older ones: they were not archived", s.Name, s.Archived)
			}
			if e != nil {
				if lineDigest(exportLine(s.Name, l.sequence, e)) != l.content {
					problems.add("%q: line %d (event %q) is not what the database holds", s.Name, l.sequence, l.id)
				}
				s.Compared++
			}
		}
	}
	if s.Compared == 0 {
		problems.add("%q: not one event of these lines is in the database", s.Name)
		return nil
	}
	s.Later, err = events.CountAfter(ctx, s.lines[len(s.lines)-1].id)
	return err
}
