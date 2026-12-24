package application

// What a SIEM gives back, verified without the chain key (ADR-0227 §13).

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/domain"
)

// heldEvents is the database, as the verifier reads it.
type heldEvents []*domain.Event

func (h heldEvents) ByID(_ context.Context, ids []string) (map[string]*domain.Event, error) {
	out := map[string]*domain.Event{}
	for _, e := range h {
		if slices.Contains(ids, e.ID) {
			out[e.ID] = e
		}
	}
	return out, nil
}

func (h heldEvents) OldestID(context.Context) (string, error) {
	if len(h) == 0 {
		return "", nil
	}
	return h[0].ID, nil
}

func (h heldEvents) CountAfter(_ context.Context, id string) (int64, error) {
	return int64(len(h) - 1 - slices.IndexFunc(h, func(e *domain.Event) bool { return e.ID == id })), nil
}

// exportedToSIEM: `n` events of one series, a heartbeat after the third, and one at the end.
func exportedToSIEM(t *testing.T, n int) (lines []string, held heldEvents) {
	t.Helper()
	b := newExportBench(t)
	b.start(t, "siem", false)
	emitN(t, b.svc, 2)
	b.due(t)
	b.clock.t = b.clock.t.Add(ExportHeartbeat)
	emitN(t, b.svc, n-3)
	b.due(t)
	for _, body := range b.sink.bodies {
		lines = append(lines, strings.Split(strings.TrimSpace(string(body)), "\n")...)
	}
	for _, e := range b.chain(t) {
		c := *e
		held = append(held, &c)
	}
	return lines, held
}

func verifyLines(lines []string, only string, held ExportedEvents) ([]*ExportSeries, error) {
	return VerifyExport(context.Background(), strings.NewReader(strings.Join(lines, "\n")), only, held)
}

// line numbers in the output of exportedToSIEM(t, 8): 1 2 3 beat(3) 4 5 6 7 8 beat(8).
const exportBeatA, exportBeatB = 3, 9

func TestVerifyExport_AcceptsWhatWasSent_InAnyOrder_Twice_WithFieldsOfTheSIEM(t *testing.T) {
	lines, held := exportedToSIEM(t, 8)
	if len(lines) != 10 || !strings.Contains(lines[exportBeatA], "heartbeat") || !strings.Contains(lines[exportBeatB], "heartbeat") {
		t.Fatalf("%q", lines)
	}
	for name, got := range map[string][]string{
		"as sent":     lines,
		"reversed":    func() []string { r := slices.Clone(lines); slices.Reverse(r); return r }(),
		"twice":       append(slices.Clone(lines), lines...),
		"blank lines": append([]string{"", "  "}, lines...),
		"a long line": append([]string{`{"added":"` + strings.Repeat("a", 200<<10) + `",` + lines[0][1:]}, lines[1:]...),
		"more fields": func() []string {
			r := slices.Clone(lines)
			for i := range r {
				r[i] = fmt.Sprintf(`{"host":"collector-%d",`, i) + r[i][1:]
			}
			return r
		}(),
	} {
		for _, db := range []ExportedEvents{nil, held} {
			all, err := verifyLines(got, "", db)
			if err != nil || len(all) != 1 {
				t.Fatalf("%s: %v", name, err)
			}
			s := all[0]
			compared := int64(0)
			if db != nil {
				compared = 8
			}
			if s.Name != "siem" || s.First != 1 || s.Last != 8 || s.LastHeartbeatSequence != 8 || s.LastHeartbeat != at(8).Add(time.Minute).Format(time.RFC3339Nano) ||
				s.Compared != compared || s.Archived != 0 || s.Later != 0 || (s.Repeated == 8) != (name == "twice") {
				t.Fatalf("%s: %+v", name, s)
			}
		}
	}
}

func TestVerifyExport_FindsWhatTheSIEMLostOrChanged(t *testing.T) {
	lines, held := exportedToSIEM(t, 8)
	without := func(drop ...int) []string {
		var out []string
		for i, l := range lines {
			if !slices.Contains(drop, i) {
				out = append(out, l)
			}
		}
		return out
	}
	changed := func(i int, from, to string) []string {
		out := slices.Clone(lines)
		if out[i] = strings.Replace(out[i], from, to, 1); out[i] == lines[i] {
			t.Fatalf("%q is not in %s", from, lines[i])
		}
		return out
	}
	other, _ := exportedToSIEM(t, 8)
	zero := strings.Repeat("0", 64)
	for name, c := range map[string]struct {
		lines  []string
		want   string
		onlyDB bool // no trace among the lines themselves
	}{
		"one removed":           {without(5), "line 5 is missing", false},
		"several removed":       {without(4, 5, 6), "lines 4 to 6 are missing", false},
		"the end removed":       {without(7, 8), "lines 7 to 8 are missing: a heartbeat says they were sent", false},
		"every event removed":   {[]string{lines[exportBeatA]}, "not one event", false},
		"two for one number":    {append(slices.Clone(lines), strings.Replace(lines[5], `"success"`, `"failure"`, 1)), "two different lines have number 5", false},
		"another hash":          {changed(5, `"hash":"`+hexOf(held[4].Hash), `"hash":"`+zero), "line 6 ", false},
		"another previous hash": {changed(5, `"previousHash":"`+hexOf(held[3].Hash), `"previousHash":"`+zero), "does not follow line 4", false},
		"a chain begun again":   {changed(5, `"previousHash":"`+hexOf(held[3].Hash), `"previousHash":"`), "does not follow line 4", false},
		"another heartbeat":     {changed(exportBeatA, hexOf(held[2].Hash), zero), "gives line 3 another hash", false},
		"the start replaced": {append(slices.Clone(without(0, 1, 2, 3)[1:]), strings.Replace(lines[exportBeatA], `"lastSequence":3`, `"lastSequence":4`, 1)),
			"line 5 does not follow what the heartbeat", false},
		"what it says changed":  {changed(5, `"actorId":"`, `"actorId":"someone_else`), "line 5 (event", true},
		"the outcome changed":   {changed(5, `"result":"success"`, `"result":"failure"`), "is not what the database holds", true},
		"another chain, linked": {other, "not one event of these lines is in the database", true},
	} {
		for _, db := range []ExportedEvents{nil, held} {
			if db == nil && c.onlyDB {
				if _, err := verifyLines(c.lines, "", nil); err != nil {
					t.Errorf("%s: meant to be invisible without the database: %v", name, err)
				}
				continue
			}
			if _, err := verifyLines(c.lines, "", db); !errors.Is(err, ErrExportLinesDisagree) || !strings.Contains(err.Error(), c.want) {
				t.Errorf("%s: %v, want %q", name, err, c.want)
			}
		}
	}
}

func TestVerifyExport_FindsAPastRewrittenWithTheRealKey(t *testing.T) {
	lines, held := exportedToSIEM(t, 8)
	// Rewritten in place from the fifth event on: same ids, linked, and signed by who holds the key.
	b := newExportBench(t)
	emitN(t, b.svc, 8)
	rewritten := b.chain(t)
	sameIDs := slices.Clone(held)
	for i := 4; i < 8; i++ {
		e := *rewritten[i]
		e.ID = held[i].ID
		sameIDs[i] = &e
	}
	if _, err := verifyLines(lines, "", sameIDs); err == nil || !strings.Contains(err.Error(), "line 5 (event") || !strings.Contains(err.Error(), "line 8 (event") || strings.Contains(err.Error(), "line 4 (") {
		t.Fatalf("%v", err)
	}
	// With new ids.
	if _, err := verifyLines(lines, "", append(slices.Clone(held[:4]), rewritten[4:]...)); err == nil || !strings.Contains(err.Error(), "the event of line 5") {
		t.Fatalf("%v", err)
	}
	// The beginning, passed off as archived.
	if _, err := verifyLines(lines, "", heldEvents(append(slices.Clone(rewritten[:4]), held[4:]...))); err == nil || !strings.Contains(err.Error(), "they were not archived") {
		t.Fatalf("%v", err)
	}
	// Really archived: the database begins right after.
	all, err := verifyLines(lines, "", held[4:])
	if err != nil || all[0].Archived != 4 || all[0].Compared != 4 {
		t.Fatalf("%+v, %v", all, err)
	}
	// Later events, and lines that begin later than the database.
	all, err = verifyLines(lines[4:7], "", held)
	if err != nil || all[0].First != 4 || all[0].Archived != 0 || all[0].Compared != 3 || all[0].Later != 2 || all[0].Heartbeats != 0 {
		t.Fatalf("%+v, %v", all, err)
	}
}

func TestVerifyExport_ManyLinesAreComparedInBatches(t *testing.T) {
	b := newExportBench(t)
	b.start(t, "siem", false)
	emitN(t, b.svc, 2100)
	b.due(t)
	var lines []string
	for _, body := range b.sink.bodies {
		lines = append(lines, string(body))
	}
	held := heldEvents(b.chain(t))
	all, err := verifyLines(lines, "", held)
	if err != nil || all[0].Compared != 2101 {
		t.Fatalf("%+v, %v", all, err)
	}
	if all, err = verifyLines(lines, "", held[1500:]); err != nil || all[0].Archived != 1500 || all[0].Compared != 601 {
		t.Fatalf("%+v, %v", all, err)
	}
	// Every line is wrong: some are named, the others counted.
	for _, e := range held {
		e.ActorID += "x"
	}
	if _, err = verifyLines(lines, "", held); err == nil || strings.Count(err.Error(), "is not what the database holds") != 20 || !strings.Contains(err.Error(), "and 2081 more") {
		t.Fatalf("%v", err)
	}
}

func TestVerifyExport_EachSeriesIsVerifiedByItself(t *testing.T) {
	lines, held := exportedToSIEM(t, 8)
	broken := []string{}
	for _, l := range append(slices.Clone(lines[:4]), lines[5:]...) {
		broken = append(broken, strings.Replace(l, `"export":"siem"`, `"export":"another"`, 1))
	}
	both := append(slices.Clone(lines), broken...)
	if _, err := verifyLines(both, "", held); err == nil || !strings.Contains(err.Error(), `"another": line 4 is missing`) || strings.Contains(err.Error(), `"siem"`) {
		t.Fatalf("%v", err)
	}
	if all, err := verifyLines(both, "siem", held); err != nil || len(all) != 1 || all[0].Name != "siem" {
		t.Fatalf("%+v, %v", all, err)
	}
	if _, err := verifyLines(both, "none", held); err == nil {
		t.Fatal("nothing was verified, and it was accepted")
	}
	if all, err := verifyLines(append(slices.Clone(lines), strings.ReplaceAll(strings.Join(lines, "\n"), `"export":"siem"`, `"export":"another"`)), "", held); err != nil || len(all) != 2 || all[0].Name != "another" {
		t.Fatalf("%+v, %v", all, err)
	}
}

func TestVerifyExport_RefusesWhatIsNotAnExport_AndRepeatsNoneOfIt(t *testing.T) {
	lines, _ := exportedToSIEM(t, 8)
	for name, bad := range map[string]string{
		"nothing":           "",
		"not JSON":          "\x1b[2Jsecret",
		"another object":    `{"secret":1}`,
		"another version":   strings.Replace(lines[0], `"schemaVersion":1`, `"schemaVersion":2`, 1),
		"no series":         strings.Replace(lines[0], `"export":"siem"`, `"export":""`, 1),
		"another kind":      strings.Replace(lines[0], `"kind":"event"`, `"kind":"secret"`, 1),
		"number 0":          strings.Replace(lines[0], `"sequence":1`, `"sequence":0`, 1),
		"a negative number": strings.Replace(lines[0], `"sequence":1`, `"sequence":-1`, 1),
		"no event":          strings.Replace(lines[0], `"id":"evt_`, `"id":"","secret":"`, 1),
		"a short hash":      strings.Replace(lines[0], `"hash":"`, `"hash":"ab","secret":"`, 1),
		"a long hash":       strings.Replace(lines[0], `"hash":"`, `"hash":"ab`, 1),
		"a bad link":        strings.Replace(lines[1], `"previousHash":"`, `"previousHash":"zz`, 1),
		"a beat, no time":   strings.Replace(lines[exportBeatA], `"at":"`, `"at":"secret`, 1),
		"a bad beat":        strings.Replace(lines[exportBeatA], `"lastSequence":3`, `"lastSequence":"secret"`, 1),
		"too long":          `{"secret":"` + strings.Repeat("a", maxExportLineBytes) + `"}`,
	} {
		all, err := verifyLines([]string{bad}, "", nil)
		if err == nil || strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "\x1b") {
			t.Errorf("%s: %+v, %v", name, all, err)
		}
	}
	// Nor among lines that are.
	for name, bad := range map[string]string{
		"a beat, no time": strings.Replace(lines[exportBeatA], `"at":"`, `"at":"secret`, 1),
		"too long":        `{"secret":"` + strings.Repeat("a", maxExportLineBytes) + `"}`,
	} {
		if _, err := verifyLines(append(slices.Clone(lines), bad), "", nil); err == nil || errors.Is(err, ErrExportLinesDisagree) || strings.Contains(err.Error(), "secret") {
			t.Errorf("%s among the others: %v", name, err)
		}
	}
	// What is quoted cannot drive a terminal.
	forged := strings.Replace(lines[1], `"id":"`, `"id":"\u001b[2J`, 1)
	forged = strings.Replace(forged, `"previousHash":"`, `"previousHash":"`+strings.Repeat("0", 64)+`","x":"`, 1)
	if _, err := verifyLines([]string{lines[0], forged}, "", nil); err == nil || strings.Contains(err.Error(), "\x1b") {
		t.Fatalf("%v", err)
	}
}
