package proxycore

import (
	"context"
	"errors"
	"strings"
	"testing"
	"unicode/utf8"
)

// Every way of submitting a line leaves an entry, whether or not the tap knows its text.
func TestRecordingTap_NoSubmittedLineIsSilent(t *testing.T) {
	const mark = UnfollowedInput
	for name, tc := range map[string]struct {
		keys string
		want []string
	}{
		"history":                              {"\x1b[A\r", []string{mark}},
		"history, application cursor keys":     {"\x1bOA\r", []string{mark}},
		"another line than the one typed":      {"ls\x1b[A\r", []string{"ls " + mark}},
		"completion":                           {"tou\t A\r", []string{"tou A " + mark}},
		"yank":                                 {"rm x\x15\x19\r", []string{mark}},
		"reverse search":                       {"\x12rm\r", []string{"rm " + mark}},
		"last argument":                        {"cat \x1b.\r", []string{"cat " + mark}},
		"Ctrl-O":                               {"rm x\x0f", []string{"rm x"}},
		"Ctrl-O brings up the next line":       {"rm x\x0f\r", []string{"rm x", mark}},
		"Ctrl-O twice":                         {"\x1b[A\x0f\x0f", []string{mark, mark}},
		"Ctrl-O on an untouched line":          {"\x0f", nil},
		"editor":                               {"rm x\x18\x05", []string{"rm x " + mark}},
		"Ctrl-X then another key, then Ctrl-E": {"\x18a\x05", nil},
		"Ctrl-E alone":                         {"ls\x05\r", []string{"ls"}},
		"vi mode, ESC then Enter":              {"rm x\x1b\r", []string{"rm x " + mark}},
		"unfinished sequence then Enter":       {"rm x\x1b[\r", []string{"rm x " + mark}},
		"ESC then Ctrl-O":                      {"rm x\x1b\x0f", []string{"rm x " + mark}},
		"zsh accept-and-hold":                  {"rm x\x1ba", []string{"rm x " + mark}},
		"Ctrl-C ignored by the shell":          {"rm x\x03\r", []string{mark}},
		"Ctrl-C twice, ignored by the shell":   {"rm x\x03\x03\r", []string{mark}},
		"Ctrl-C on a recalled line":            {"\x1b[A\x03\r", []string{mark}},
		"Ctrl-U does not forget the keys":      {"rm x\x01\x15\r", []string{mark}},

		"a line after Ctrl-C":      {"rm x\x03ls\r", []string{"ls"}},
		"Ctrl-C forgets the keys":  {"\x1b[A\x03ls\r", []string{"ls"}},
		"Ctrl-C is for one line":   {"rm x\x03ls\r\r", []string{"ls"}},
		"Ctrl-C on an empty line":  {"\x03\r", nil},
		"the mark is for one line": {"\x1b[A\rls\r\r", []string{mark, "ls"}},
		"Ctrl-L":                   {"\x0cls\r", []string{"ls"}},
		"paste markers":            {"\x1b[200~ls\x1b[201~\r", []string{"ls"}},
		"terminal answers":         {"\x1b[I\x1b[O\x1b[12;40R\x1b[?1;2cls\r", []string{"ls"}},
		"Delete key":               {"\x1b[3~ls\r", []string{"ls " + mark}},
	} {
		t.Run(name, func(t *testing.T) {
			whole := &captureRecorder{}
			_, _ = NewRecordingTap(whole, "s").Write([]byte(tc.keys))
			assertCommands(t, whole, tc.want...)

			split := &captureRecorder{}
			tap := NewRecordingTap(split, "s")
			for i := range tc.keys {
				_, _ = tap.Write([]byte{tc.keys[i]})
			}
			assertCommands(t, split, tc.want...)
		})
	}
}

// A key that runs the line without Enter must not reach the target before the acknowledgement.
func TestRequiredTap_AKeyThatRunsTheLineWaitsForTheRecorder(t *testing.T) {
	for name, key := range map[string]string{"Ctrl-O": "\x0f", "editor": "\x18\x05", "ESC Enter": "\x1b\r", "zsh": "\x1ba"} {
		t.Run(name, func(t *testing.T) {
			tap := NewRequiredRecordingTap(refusingRecorder{}, "s")
			if _, err := tap.Write([]byte("rm x")); err != nil {
				t.Fatal(err)
			}
			if n, err := tap.Write([]byte(key)); n != 0 || !errors.Is(err, ErrRecordingUnavailable) {
				t.Fatalf("n=%d err=%v, want nothing forwarded and ErrRecordingUnavailable", n, err)
			}
		})
	}
}

type refusingRecorder struct{}

func (refusingRecorder) RecordBatch(context.Context, []CommandEntry) error { return errors.New("down") }
func (refusingRecorder) Ready(context.Context) error                       { return nil }

// Ctrl-O at a real password prompt submits nothing: the password typed next stays redacted.
func TestRecordingTap_CtrlOAtASecretPromptDoesNotRevealTheSecret(t *testing.T) {
	rec := &captureRecorder{}
	tap := NewRecordingTap(rec, "s")
	_, _ = tap.Output().Write([]byte("[sudo] password for op: "))
	_, _ = tap.Write([]byte("\x0fhunter2\r"))
	assertCommands(t, rec, RedactedSecretInput, RedactedSecretInput)
}

// The recorder keeps 8 KiB of an entry (MaxCommandBytes): the mark of a very long line stays in.
func TestRecordingTap_TheMarkOfAnOverlongLineIsKept(t *testing.T) {
	rec := &captureRecorder{}
	_, _ = NewRecordingTap(rec, "s").Write([]byte(strings.Repeat("é", MaxLineBytes) + "\t\r"))
	if len(rec.entries) != 1 {
		t.Fatalf("%d entries, want 1", len(rec.entries))
	}
	got := rec.entries[0].Command
	if len(got) > MaxLineBytes || len(got) < MaxLineBytes-2 || !strings.HasSuffix(got, "é "+UnfollowedInput) || !utf8.ValidString(got) {
		t.Fatalf("%d bytes ending with %q", len(got), got[len(got)-90:])
	}
}
