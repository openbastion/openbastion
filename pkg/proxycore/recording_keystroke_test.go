package proxycore

import (
	"errors"
	"strings"
	"testing"
)

// Keystroke gives back the line a byte submits, as it was typed: what a command policy judges
// (ADR-0228). What is recorded does not change.
func TestRecordingTap_KeystrokeGivesTheSubmittedLine(t *testing.T) {
	for name, tc := range map[string]struct {
		prompt, keys string
		want         []SubmittedLine
	}{
		"typed":            {"", "  ls -l \r", []SubmittedLine{{Text: "  ls -l "}}},
		"CRLF":             {"", "ls\r\nid\n", []SubmittedLine{{Text: "ls"}, {Text: "id"}}},
		"empty":            {"", "\r", []SubmittedLine{{}}},
		"nothing yet":      {"", "ls", nil},
		"edited":           {"", "lx\x7fs\x17id\r", []SubmittedLine{{Text: "id"}}},
		"key not known":    {"", "l\ts\r", []SubmittedLine{{Text: "ls", Unfollowed: true}}},
		"without Enter":    {"", "ls\x0f", []SubmittedLine{{Text: "ls"}}},
		"secret":           {"Password: ", "hunter2\rls\r", []SubmittedLine{{Text: "hunter2", Secret: true}, {Text: "ls"}}},
		"left by Ctrl-C":   {"", "ls\x03\r", []SubmittedLine{{Unfollowed: true}}},
		"longer than kept": {"", strings.Repeat("a", MaxLineBytes+1) + "\rls\r", []SubmittedLine{{Text: strings.Repeat("a", MaxLineBytes), Truncated: true}, {Text: "ls"}}},
	} {
		tap := NewRequiredRecordingTap(&scriptedBatchRecorder{}, "s1")
		_, _ = tap.Output().Write([]byte(tc.prompt))
		var got []SubmittedLine
		for _, b := range []byte(tc.keys) {
			line, submitted, err := tap.Keystroke(b)
			if err != nil {
				t.Fatal(err)
			}
			if submitted {
				got = append(got, line)
			} else if line != (SubmittedLine{}) {
				t.Errorf("%s: a line that is not submitted: %+v", name, line)
			}
		}
		if len(got) != len(tc.want) {
			t.Errorf("%s: %d lines, want %d", name, len(got), len(tc.want))
			continue
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Errorf("%s: line %d is %.60q %+v", name, i, got[i].Text, got[i])
			}
		}
	}
}

func TestRecordingTap_PendingAndLastWord(t *testing.T) {
	for typed, want := range map[string][2]int{
		"": {0, 0}, "ls": {2, 2}, "ls -l": {5, 2}, "ls -l  ": {7, 4}, "  ": {2, 2}, "cat é b": {8, 1}, "cat éé": {8, 2}, "a\tb": {2, 2},
	} {
		tap := NewRequiredRecordingTap(&scriptedBatchRecorder{}, "s1")
		for _, b := range []byte(typed) {
			if _, _, err := tap.Keystroke(b); err != nil {
				t.Fatal(err)
			}
		}
		if got := [2]int{tap.Pending(), tap.LastWord()}; got != want {
			t.Errorf("%q: %v, want %v", typed, got, want)
		}
	}
}

func TestRecordingTap_KeystrokeFailsWhenTheLineIsNotRecorded(t *testing.T) {
	tap := NewRequiredRecordingTap(&scriptedBatchRecorder{err: errors.New("down")}, "s1")
	if _, _, err := tap.Keystroke('a'); err != nil {
		t.Fatal(err)
	}
	if _, _, err := tap.Keystroke('\r'); !errors.Is(err, ErrRecordingUnavailable) {
		t.Fatalf("a line that is not recorded: %v", err)
	}
}
