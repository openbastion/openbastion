package domain

import (
	"errors"
	"time"
)

// ExportCursor is how far one series of the export to a SIEM has gone (ADR-0227): the number of the
// last line the receiver acknowledged, and the event it carried.
type ExportCursor struct {
	Name     string
	Sequence uint64

	EventID      string // empty before the first event of the chain
	EventHash    []byte
	EventVersion int

	// AnnouncedHost is the receiver audit.export_started was last written for.
	AnnouncedHost string
	Active        bool

	FailingSince   time.Time // zero when the last pass worked
	ReportedReason string    // of the audit.export_failing written in this episode, or empty
}

// ErrExportCursorMoved: the cursor is not where this process left it. Another one exports the same
// series, or the row was written by hand.
var ErrExportCursorMoved = errors.New("the export cursor was moved by someone else")
