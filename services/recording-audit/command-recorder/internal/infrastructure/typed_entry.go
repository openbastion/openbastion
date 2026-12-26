package infrastructure

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"

	"github.com/openbastion/openbastion/services/recording-audit/command-recorder/internal/domain"
)

// typedMark opens the text sealed for an entry that is not a line of a shell (ADR-0237). No recorded
// line can hold a zero byte (application.normalizeCommand), so no operator can type one. The kind is
// inside what is sealed: AES-GCM and the chain of the session cover it as they cover the text.
const typedMark = "\x00"

type typedEntry struct {
	Kind       string `json:"kind"`
	Statement  int64  `json:"statement"`
	Text       string `json:"text,omitempty"`
	State      string `json:"state,omitempty"`
	DurationMS int64  `json:"duration_ms,omitempty"`
	Rows       int64  `json:"rows,omitempty"`
	Code       string `json:"code,omitempty"`
}

func entryText(e domain.CommandEntry) (string, error) {
	if e.Kind == domain.KindCommand {
		return e.Command, nil
	}
	t := typedEntry{Kind: e.Kind, Statement: e.Statement, Text: e.Command}
	if e.Outcome != nil {
		t.State, t.DurationMS, t.Rows, t.Code = e.Outcome.State, e.Outcome.Duration.Milliseconds(), e.Outcome.Rows, e.Outcome.Code
	}
	raw, err := json.Marshal(t)
	return typedMark + string(raw), err
}

// entryFromText fills e with what entryText wrote. What this version does not know is refused: shown
// as a line of a shell, it would be a line nobody typed.
func entryFromText(e domain.CommandEntry, text string) (domain.CommandEntry, error) {
	raw, typed := strings.CutPrefix(text, typedMark)
	if !typed {
		e.Command = text
		return e, nil
	}
	var t typedEntry
	dec := json.NewDecoder(bytes.NewReader([]byte(raw)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&t); err != nil {
		return e, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return e, errors.New("text after a typed entry")
	}
	e.Kind, e.Statement, e.Command = t.Kind, t.Statement, t.Text
	if t.Kind == domain.KindOutcome {
		e.Outcome = &domain.Outcome{State: t.State, Duration: time.Duration(t.DurationMS) * time.Millisecond, Rows: t.Rows, Code: t.Code}
	}
	return e, e.CheckTyped()
}
