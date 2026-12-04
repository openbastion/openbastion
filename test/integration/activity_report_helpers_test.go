package integration_test

// Reading the privileged-activity report (ADR-0160) in the end-to-end tests.

import (
	"encoding/json"
	"testing"
	"time"
)

// servedActivityReport keeps the report as the bytes served: its digest is computed on them.
type servedActivityReport struct {
	Report         json.RawMessage `json:"report"`
	ReportDigest   string          `json:"report_digest"`
	AsOf           time.Time       `json:"as_of"`
	Coverage       string          `json:"coverage"`
	ScannedEvents  int             `json:"scanned_events"`
	ArchivedEvents int             `json:"archived_events"`
	ServedEventID  string          `json:"served_event_id"`
}

type activitySeverities struct{ Info, Low, Medium, High, Critical, Unknown int }

func (s activitySeverities) total() int {
	return s.Info + s.Low + s.Medium + s.High + s.Critical + s.Unknown
}

type activityReportBody struct {
	From           time.Time `json:"from"`
	To             time.Time `json:"to"`
	EventsInPeriod int       `json:"events_in_period"`
	LastEventID    string    `json:"last_event_id"`
	ByAction       []struct {
		Action    string `json:"action"`
		Succeeded int    `json:"succeeded"`
		Failed    int    `json:"failed"`
	} `json:"by_action"`
	Sessions []struct {
		Protocol   string `json:"protocol"`
		Created    int    `json:"created"`
		Connected  int    `json:"connected"`
		Terminated int    `json:"terminated"`
		Expired    int    `json:"expired"`
	} `json:"sessions"`
	BreakGlass struct{ Requested, Approved, Rejected int } `json:"break_glass"`
	Alerts     struct {
		Detected     activitySeverities `json:"detected"`
		Acknowledged activitySeverities `json:"acknowledged"`
	} `json:"alerts"`
}

// action is how many events of the action succeeded and failed in the period.
func (r activityReportBody) action(name string) [2]int {
	for _, a := range r.ByAction {
		if a.Action == name {
			return [2]int{a.Succeeded, a.Failed}
		}
	}
	return [2]int{}
}

func decodeActivityReport(t *testing.T, raw []byte) servedActivityReport {
	t.Helper()
	var served servedActivityReport
	if err := json.Unmarshal(raw, &served); err != nil || len(served.Report) == 0 || served.ReportDigest == "" {
		t.Fatalf("not a served report: %v %s", err, raw)
	}
	return served
}
