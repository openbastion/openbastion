package integration_test

// The rules a SIEM must have (deploy/siem/rules.sql, ADR-0227), run as they stand by PostgreSQL:
// each finds its own problem, and none speaks when all is well.

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// siemRules are the queries of deploy/siem/rules.sql, by name.
func siemRules(t *testing.T) map[string]string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(repoRoot(t), "deploy/siem/rules.sql"))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, part := range strings.Split(string(raw), "-- rule: ")[1:] {
		name, query, _ := strings.Cut(part, "\n")
		out[name] = query
	}
	if len(out) != 5 {
		t.Fatalf("%d rules", len(out))
	}
	return out
}

type receivedLine struct {
	raw string
	ago string // how long ago the SIEM received it
}

// firing loads the lines in the table the rules read, and says which of them return something.
func firing(t *testing.T, lines []receivedLine) map[string]int {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set — skipping PostgreSQL-backed integration test (see /NOTES_SANDBOX.md)")
	}
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	conn, err := db.Conn(ctx) // a temporary table belongs to one connection
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(ctx, `CREATE TEMPORARY TABLE openbastion_audit (received_at timestamptz NOT NULL DEFAULT now(), line jsonb NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	for _, l := range lines {
		if _, err := conn.ExecContext(ctx, `INSERT INTO openbastion_audit VALUES (now() - $1::interval, $2)`, l.ago, l.raw); err != nil {
			t.Fatalf("%v: %s", err, l.raw)
		}
	}
	out := map[string]int{}
	for name, query := range siemRules(t) {
		rows, err := conn.QueryContext(ctx, query)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		for rows.Next() {
			out[name]++
		}
		if err := rows.Err(); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
	return out
}

func TestPostgres_SIEMRules_EachFindsItsOwnProblem(t *testing.T) {
	event := func(n int, action, hash, previous string) receivedLine {
		return receivedLine{fmt.Sprintf(`{"schemaVersion":1,"kind":"event","export":"siem","sequence":%d,"id":"evt_%d","at":"2026-12-24T09:00:00Z","action":%q,"hash":%q,"previousHash":%q}`, n, n, action, hash, previous), "2 hours"}
	}
	beat := func(n int, hash, ago string) receivedLine {
		return receivedLine{fmt.Sprintf(`{"schemaVersion":1,"kind":"heartbeat","export":"siem","lastSequence":%d,"lastHash":%q,"at":"2026-12-24T09:00:00Z","pending":0}`, n, hash), ago}
	}
	// Numbers past 9: compared as text, they would be out of order.
	var good []receivedLine
	for n := 8; n <= 12; n++ {
		good = append(good, event(n, "session.connect", fmt.Sprintf("h%d", n), fmt.Sprintf("h%d", n-1)))
	}
	good = append(good, beat(10, "h10", "2 hours"), beat(12, "h12", "1 minute"))
	with := func(l ...receivedLine) []receivedLine { return append(slices.Clone(good), l...) }
	replace := func(i int, l receivedLine) []receivedLine { out := slices.Clone(good); out[i] = l; return out }

	// The same chain exported under another name, with numbers of its own.
	var other []receivedLine
	for n := 101; n <= 105; n++ {
		other = append(other, event(n, "session.connect", fmt.Sprintf("h%d", n-93), fmt.Sprintf("h%d", n-94)))
	}
	other = append(other, beat(105, "h12", "1 minute"))
	for i := range other {
		other[i].raw = strings.Replace(other[i].raw, `"siem"`, `"other"`, 1)
	}
	since := func(ago string, l receivedLine) receivedLine { l.ago = ago; return l }

	for name, c := range map[string]struct {
		lines []receivedLine
		want  map[string]int
	}{
		"all is well":            {good, map[string]int{}},
		"every line twice":       {append(slices.Clone(good), good...), map[string]int{}},
		"in another order":       {[]receivedLine{good[6], good[4], good[2], good[0], good[3], good[1], good[5]}, map[string]int{}},
		"nothing at all":         {nil, map[string]int{"heartbeat_missing": 1}},
		"an old heartbeat":       {replace(6, beat(12, "h12", "6 minutes")), map[string]int{"heartbeat_missing": 1}},
		"another series lives":   {append(replace(6, beat(12, "h12", "6 minutes")), receivedLine{strings.Replace(beat(0, "", "1 minute").raw, `"siem"`, `"other"`, 1), "1 minute"}), map[string]int{"heartbeat_missing": 1}},
		"two series":             {append(slices.Clone(good), other...), map[string]int{}},
		"the other one's end":    {append(slices.Clone(good), slices.Delete(slices.Clone(other), 4, 5)...), map[string]int{"end_missing": 1}},
		"events, no heartbeat":   {append(replace(6, beat(12, "h12", "6 minutes")), since("0 minutes", good[4])), map[string]int{"heartbeat_missing": 1}},
		"long ago":               {with(since("2 days", event(7, "audit.export_started", "h7", "h6")), beat(3, "h3", "2 days")), map[string]int{}},
		"a line removed":         {slices.Delete(slices.Clone(good), 1, 2), map[string]int{"line_missing": 1}},
		"a link broken":          {replace(1, event(9, "session.connect", "h9", "hX")), map[string]int{"line_missing": 1}},
		"the end removed":        {slices.Delete(slices.Clone(good), 4, 5), map[string]int{"end_missing": 1}},
		"another end":            {replace(4, event(12, "session.connect", "hX", "h11")), map[string]int{"end_missing": 1}},
		"a line changed":         {with(event(9, "session.other", "h9", "h8")), map[string]int{"number_reused": 1}},
		"the export was stopped": {append(replace(6, beat(13, "h13", "1 minute")), receivedLine{event(13, "audit.export_stopped", "h13", "h12").raw, "2 minutes"}), map[string]int{"export_changed": 1}},
	} {
		if got := firing(t, c.lines); fmt.Sprint(got) != fmt.Sprint(c.want) {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}
}
