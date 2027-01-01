package application

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"time"

	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/domain"
)

// The privileged-activity report (ADR-0160): aggregates over a closed period, counted on the
// verified audit history, never on the Broker's current state.
const (
	ActivityReportVersion = 1
	// MaxActivityReportPeriod and MaxActivityReportEvents are starting bounds (ADR-0160 §3),
	// not measurements: the measures of this increment are in the ADR.
	MaxActivityReportPeriod = 92 * 24 * time.Hour
	MaxActivityReportEvents = 1_000_000

	// MaxConcurrentActivityReports is how many reports one Audit Service computes at once
	// (ADR-0160, increment 3). Each reads and verifies the whole period: one more is refused
	// (ErrActivityReportBusy) rather than queued. A starting value, reversible.
	MaxConcurrentActivityReports = 2

	ActivityReportServedAction = "audit.activity_report.served"
	activityReportResourceType = "audit_report"
	activityReportResourceID   = "privileged_activity"

	unknownValue = "unknown"
)

var (
	ErrInvalidActivityReportPeriod = errors.New("invalid activity report period")
	ErrActivityReportTooLarge      = errors.New("activity report period holds too many events")
	ErrInvalidActivityReportActor  = errors.New("invalid activity report reader")
	ErrActivityReportBusy          = errors.New("too many activity reports at once")
)

// ActivityReport is the part of a report its digest covers. Every field is a function of the
// events of [From, To) alone: the same period gives the same report and the same digest, later,
// and after its months were archived. No actor, account, target or address is in it (§1).
type ActivityReport struct {
	Version          int                `json:"version"`
	From             time.Time          `json:"from"`
	To               time.Time          `json:"to"`
	EventsInPeriod   int                `json:"events_in_period"`
	FirstEventID     string             `json:"first_event_id,omitempty"`
	LastEventID      string             `json:"last_event_id,omitempty"`
	LastEventHash    string             `json:"last_event_hash,omitempty"`
	ByAction         []ActionCount      `json:"by_action"`
	Sessions         []ProtocolSessions `json:"sessions"`
	Approvals        DecisionCounts     `json:"approvals"`
	BreakGlass       DecisionCounts     `json:"break_glass"`
	SecretInjections InjectionCounts    `json:"secret_injections"`
	Alerts           AlertCounts        `json:"alerts"`
}

// ActionCount is one action of the period, its events split by outcome.
type ActionCount struct {
	Action    string `json:"action"`
	Succeeded int    `json:"succeeded"`
	Failed    int    `json:"failed"`
}

// ProtocolSessions counts the successful session lifecycle events of one protocol. An event
// without a protocol detail counts under "unknown", never under a guessed protocol.
type ProtocolSessions struct {
	Protocol   string `json:"protocol"`
	Created    int    `json:"created"`
	Connected  int    `json:"connected"`
	Terminated int    `json:"terminated"`
	Expired    int    `json:"expired"`
}

// DecisionCounts counts the successful request, approval and rejection events.
type DecisionCounts struct {
	Requested int `json:"requested"`
	Approved  int `json:"approved"`
	Rejected  int `json:"rejected"`
}

// InjectionCounts is ADR-0112's classification, unchanged, of the injections whose earliest
// evidence falls in the period.
type InjectionCounts struct {
	Completed      int `json:"completed"`
	Failed         int `json:"failed"`
	OutcomeUnknown int `json:"outcome_unknown"`
}

// AlertCounts counts session alerts detected and acknowledged, by severity (ADR-0117).
type AlertCounts struct {
	Detected     SeverityCounts `json:"detected"`
	Acknowledged SeverityCounts `json:"acknowledged"`
}

type SeverityCounts struct {
	Info     int `json:"info"`
	Low      int `json:"low"`
	Medium   int `json:"medium"`
	High     int `json:"high"`
	Critical int `json:"critical"`
	Unknown  int `json:"unknown"`
}

// ServedActivityReport is what a reader receives: the report, its digest, and what describes
// this computation rather than the period (and so stays out of the digest).
type ServedActivityReport struct {
	Report         ActivityReport `json:"report"`
	ReportDigest   string         `json:"report_digest"`
	AsOf           time.Time      `json:"as_of"`
	Coverage       string         `json:"coverage"`
	ScannedEvents  int            `json:"scanned_events"`
	ArchivedEvents int            `json:"archived_events"`
	ServedEventID  string         `json:"served_event_id"`
}

// Digest is the hex SHA-256 of the report's JSON encoding, in the fixed field order of its
// version (ADR-0160 §4).
func (r ActivityReport) Digest() (string, error) {
	encoded, err := json.Marshal(r)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:]), nil
}

// PrivilegedActivityReport computes the report of [from, to) on the verified history, writes
// who read it to the chain, and only then returns it (ADR-0160 §6): a report the chain does not
// name its reader for is not served. readerEmitter and actorID name the reader: the Gateway's
// verified user, or the admin-cli certificate itself.
func (s *AuditService) PrivilegedActivityReport(ctx context.Context, from, to time.Time, actorID string) (*ServedActivityReport, error) {
	if actorID == "" {
		return nil, ErrInvalidActivityReportActor
	}
	if err := checkID("actor_id", actorID, true); err != nil {
		return nil, ErrInvalidActivityReportActor
	}
	// The clock is read under the append lock: every event stamped before asOf is then already
	// appended, so a period that ends by asOf cannot gain an event after it is counted.
	// asOf is truncated as event stamps are: an event appended after this read is stamped asOf or
	// later, so a period may end at asOf, not past it — not even within the same microsecond.
	s.mu.Lock()
	asOf := s.now().UTC().Truncate(time.Microsecond)
	s.mu.Unlock()
	from, to = from.UTC(), to.UTC()
	if from.IsZero() || to.IsZero() || !from.Before(to) || to.After(asOf) || to.Sub(from) > MaxActivityReportPeriod {
		return nil, ErrInvalidActivityReportPeriod
	}
	// The cheap refusals come first; a request that passes them takes a slot, or none at all.
	if s.activityReports.Add(1) > MaxConcurrentActivityReports {
		s.activityReports.Add(-1)
		return nil, ErrActivityReportBusy
	}
	defer s.activityReports.Add(-1)

	report, read, err := s.countActivity(ctx, from, to, MaxActivityReportEvents)
	if err != nil {
		return nil, err
	}
	digest, err := report.Digest()
	if err != nil {
		return nil, err
	}
	details := map[string]string{
		"from": from.Format(time.RFC3339Nano), "to": to.Format(time.RFC3339Nano),
		"report_digest": digest, "events_in_period": fmt.Sprint(report.EventsInPeriod),
	}
	if report.LastEventID != "" {
		details["last_event_id"] = report.LastEventID
	}
	served, err := s.EmitEventAsWithDetails(ctx, selfEmitter, actorID, ActivityReportServedAction, activityReportResourceType, activityReportResourceID, details, true)
	if err != nil {
		return nil, fmt.Errorf("recording the read of the activity report: %w", err)
	}
	return &ServedActivityReport{
		Report: *report, ReportDigest: digest, AsOf: asOf, Coverage: read.coverage(),
		ScannedEvents: read.retained + read.archived, ArchivedEvents: read.archived, ServedEventID: served.ID,
	}, nil
}

// countActivity counts the events of [from, to), refusing past maxEvents of them, and the injections
// first seen there, with all their evidence: it may come after the period.
func (s *AuditService) countActivity(ctx context.Context, from, to time.Time, maxEvents int) (*ActivityReport, chainRead, error) {
	blocks, places, err := s.verifiedInjections(ctx)
	if err != nil {
		return nil, chainRead{}, fmt.Errorf("before the activity report: %w", err)
	}
	within := func(t time.Time) bool { return !t.Before(from) && t.Before(to) }
	// One first seen before the period is not of it, even if its result is: only the index says so.
	injections := newInjectionRead(slices.DeleteFunc(places, func(p injectionPlace) bool { return !within(p.firstSeen()) }))
	period := inPeriod(from, to)
	report := &ActivityReport{Version: ActivityReportVersion, From: from, To: to, ByAction: []ActionCount{}, Sessions: []ProtocolSessions{}}
	byAction := map[string]*ActionCount{}
	byProtocol := map[string]*ProtocolSessions{}
	read, err := s.readTouching(ctx, blocks, func(first, last time.Time) bool {
		return period(first, last) || injections.touches(first, last)
	}, func(e *domain.Event) {
		injections.add(e)
		if !within(e.Timestamp) {
			return
		}
		report.EventsInPeriod++
		if report.FirstEventID == "" {
			report.FirstEventID = e.ID
		}
		report.LastEventID, report.LastEventHash = e.ID, hex.EncodeToString(e.Hash)

		count := byAction[e.Action]
		if count == nil {
			count = &ActionCount{Action: e.Action}
			byAction[e.Action] = count
		}
		if e.Success {
			count.Succeeded++
		} else {
			count.Failed++
			return // the categories below count what happened, not what was refused
		}

		switch e.Action {
		case "session.create", "session.connect", "session.terminate", "session.expire":
			protocol := protocolOf(e)
			sessions := byProtocol[protocol]
			if sessions == nil {
				sessions = &ProtocolSessions{Protocol: protocol}
				byProtocol[protocol] = sessions
			}
			switch e.Action {
			case "session.create":
				sessions.Created++
			case "session.connect":
				sessions.Connected++
			case "session.terminate":
				sessions.Terminated++
			case "session.expire":
				sessions.Expired++
			}
		case "session.approval_requested":
			report.Approvals.Requested++
		case "session.approval_approved":
			report.Approvals.Approved++
		case "session.approval_rejected":
			report.Approvals.Rejected++
		case "session.breakglass_requested":
			report.BreakGlass.Requested++
		case "session.breakglass_approved":
			report.BreakGlass.Approved++
		case "session.breakglass_rejected":
			report.BreakGlass.Rejected++
		case "session.alert.detected":
			report.Alerts.Detected.add(e.Details["severity"])
		case "session.alert.acknowledged":
			report.Alerts.Acknowledged.add(e.Details["severity"])
		}
	})
	if err != nil {
		return nil, read, fmt.Errorf("before the activity report: %w", err)
	}
	if report.EventsInPeriod > maxEvents {
		return nil, read, ErrActivityReportTooLarge
	}

	outcomes, err := injections.outcomes()
	if err != nil {
		return nil, read, fmt.Errorf("before the activity report: %w", err)
	}
	for _, outcome := range outcomes {
		switch outcome.Status {
		case "completed":
			report.SecretInjections.Completed++
		case "failed":
			report.SecretInjections.Failed++
		default:
			report.SecretInjections.OutcomeUnknown++
		}
	}

	for _, count := range byAction {
		report.ByAction = append(report.ByAction, *count)
	}
	sort.Slice(report.ByAction, func(i, j int) bool { return report.ByAction[i].Action < report.ByAction[j].Action })
	for _, sessions := range byProtocol {
		report.Sessions = append(report.Sessions, *sessions)
	}
	sort.Slice(report.Sessions, func(i, j int) bool { return report.Sessions[i].Protocol < report.Sessions[j].Protocol })
	return report, read, nil
}

// protocolOf is the event's protocol detail when it is a plausible protocol name — what an
// authenticated emitter wrote, bounded — and "unknown" otherwise.
func protocolOf(e *domain.Event) string {
	p := e.Details["protocol"]
	if p == "" || len(p) > 32 {
		return unknownValue
	}
	for _, c := range p {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9') {
			return unknownValue
		}
	}
	return p
}

func (c *SeverityCounts) add(severity string) {
	switch severity {
	case "info":
		c.Info++
	case "low":
		c.Low++
	case "medium":
		c.Medium++
	case "high":
		c.High++
	case "critical":
		c.Critical++
	default:
		c.Unknown++
	}
}
