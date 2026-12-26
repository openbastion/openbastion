package domain

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"
)

// What an entry of a recording is (ADR-0237 §9). A database session records what was asked, then how
// it ended; never what the database answered.
const (
	KindCommand   = "" // a line of a shell
	KindStatement = "statement"
	KindOutcome   = "outcome"
)

// How a statement ended.
const (
	OutcomeOK        = "ok"
	OutcomeError     = "error"     // the engine refused it: Code says why, never its message
	OutcomeCancelled = "cancelled" // stopped by the operator, or by the time it may take
	OutcomeRefused   = "refused"   // the proxy did not send it
	OutcomeUnknown   = "unknown"   // the connection was lost once it was sent: it may have run
)

const (
	// MaxStatementBytes bounds a statement. One that is longer is refused, never cut: what is
	// recorded is what is run.
	MaxStatementBytes   = 256 << 10
	maxOutcomeCodeBytes = 64
)

// Outcome is how a statement ended. It holds nothing that comes from the data: Rows is a count.
type Outcome struct {
	State    string
	Duration time.Duration
	Rows     int64
	Code     string
}

// CheckTyped refuses an entry of a database session that is not one, whole: nothing of it is repaired.
func (e CommandEntry) CheckTyped() error {
	if e.Statement < 1 {
		return fmt.Errorf("%w: a statement has a number", ErrInvalidEntry)
	}
	switch e.Kind {
	case KindStatement:
		if e.Outcome != nil {
			return fmt.Errorf("%w: a statement has no outcome yet", ErrInvalidEntry)
		}
		if strings.TrimSpace(e.Command) == "" || len(e.Command) > MaxStatementBytes {
			return fmt.Errorf("%w: a statement is 1 to %d bytes", ErrInvalidEntry, MaxStatementBytes)
		}
		if !utf8.ValidString(e.Command) || strings.ContainsRune(e.Command, 0) {
			return fmt.Errorf("%w: a statement is UTF-8 text", ErrInvalidEntry)
		}
	case KindOutcome:
		if e.Command != "" || e.Outcome == nil {
			return fmt.Errorf("%w: an outcome has a state, and no text", ErrInvalidEntry)
		}
		switch e.Outcome.State {
		case OutcomeOK, OutcomeError, OutcomeCancelled, OutcomeRefused, OutcomeUnknown:
		default:
			return fmt.Errorf("%w: unknown state of an outcome", ErrInvalidEntry)
		}
		if e.Outcome.Duration < 0 || e.Outcome.Rows < 0 || len(e.Outcome.Code) > maxOutcomeCodeBytes {
			return fmt.Errorf("%w: an outcome out of its bounds", ErrInvalidEntry)
		}
		for _, r := range e.Outcome.Code {
			if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-' || r == '.') {
				return fmt.Errorf("%w: the code of an outcome is a word", ErrInvalidEntry)
			}
		}
	default:
		return fmt.Errorf("%w: unknown kind of entry", ErrInvalidEntry)
	}
	return nil
}
