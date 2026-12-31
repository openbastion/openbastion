package application

// The export of the chain to a SIEM (ADR-0227): in order, at least once, each line carrying its
// number and the chain's own hashes, so that what is missing shows at the receiver.

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/openbastion/openbastion/services/recording-audit/audit-service/internal/domain"
)

const (
	ExportSchemaVersion  = 1
	MaxExportBatchEvents = 500
	MaxExportBatchBytes  = 1 << 20
	ExportHeartbeat      = 60 * time.Second
	ExportAlertAfter     = 15 * time.Minute

	ActionExportStarted   = "audit.export_started"
	ActionExportStopped   = "audit.export_stopped"
	ActionExportFailing   = "audit.export_failing"
	ActionExportRecovered = "audit.export_recovered"

	exportResourceType = "audit_export"

	exportUnreachable   = "unreachable"
	exportRefused       = "refused"
	exportChainMismatch = "chain_mismatch"
	exportCursorMoved   = "cursor_moved"
)

// ExportSink is the receiver.
type ExportSink interface {
	// Send posts lines once. The error, when there is no answer, never carries the URL.
	Send(ctx context.Context, lines []byte) (status int, err error)
	// Where is the only part of the address that may be written down: scheme and host.
	Where() string
}

// ExportStore keeps the cursors, next to the chain they read.
type ExportStore interface {
	ExportCursors(ctx context.Context) ([]domain.ExportCursor, error)
	OpenExport(ctx context.Context, c domain.ExportCursor) error
	// SaveExport replaces the cursor if it still is at line `from`; domain.ErrExportCursorMoved otherwise.
	SaveExport(ctx context.Context, c domain.ExportCursor, from uint64) error
	// EventsAfter returns the events that follow event id, in order; from the first one the chain
	// still holds when id is not in it (archived, or nothing exported yet).
	EventsAfter(ctx context.Context, id string, limit int) ([]*domain.Event, error)
	CountAfter(ctx context.Context, id string) (int64, error)
}

// ExportLine is one event as the receiver gets it: the allowlist of the journal (ADR-0212, version
// 1), its number in the series and its place in the chain. No detail is ever exported.
type ExportLine struct {
	SchemaVersion    int    `json:"schemaVersion"`
	Kind             string `json:"kind"` // "event"
	Export           string `json:"export"`
	Sequence         uint64 `json:"sequence"`
	ID               string `json:"id"`
	At               string `json:"at"`
	ActorID          string `json:"actorId"`
	Action           string `json:"action"`
	Result           string `json:"result"`
	ResourceType     string `json:"resourceType"`
	ResourceID       string `json:"resourceId"`
	ResourceWithheld bool   `json:"resourceWithheld"`
	Emitter          string `json:"emitter"`
	Hash             string `json:"hash"`
	PreviousHash     string `json:"previousHash"`
}

// ExportBeat says that the export is alive: without it, a cut tail looks like a quiet night.
type ExportBeat struct {
	SchemaVersion int    `json:"schemaVersion"`
	Kind          string `json:"kind"` // "heartbeat"
	Export        string `json:"export"`
	LastSequence  uint64 `json:"lastSequence"`
	LastHash      string `json:"lastHash"`
	At            string `json:"at"`
	Pending       int64  `json:"pending"`
}

// ExportStatus is what the metrics say.
type ExportStatus struct {
	Pending       int64
	OldestPending time.Time // zero when nothing waits
	Failing       bool
}

type exporting struct {
	store ExportStore
	sink  ExportSink
	name  string

	mu       sync.Mutex // one pass at a time; guards what follows
	cursor   domain.ExportCursor
	batch    int
	lastBeat time.Time
	halted   error // an event that does not verify: nothing leaves after it until a restart
	beatErr  error // a heartbeat the receiver did not take in this pass: events still leave
	moved    bool  // audit.export_failing was written for a cursor moved by someone else

	statusMu sync.Mutex
	status   ExportStatus
}

// exportFailure is a failure of the export, as opposed to one of this service's own database.
type exportFailure struct {
	reason string
	err    error
}

func (f *exportFailure) Error() string { return f.err.Error() }
func (f *exportFailure) Unwrap() error { return f.err }

func (s *AuditService) exportStore() (ExportStore, error) {
	store, ok := s.store.(ExportStore)
	if !ok {
		return nil, errors.New("this store cannot keep an export cursor")
	}
	return store, nil
}

// StartExport opens the series `name`, or resumes it, and writes to the chain that it goes to
// sink's host. A new series starts after the last event, or at the oldest one still in the
// database. Any other series that was going is ended.
func (s *AuditService) StartExport(ctx context.Context, sink ExportSink, name string, fromOldest bool) error {
	store, err := s.exportStore()
	if err != nil {
		return err
	}
	if err := s.endExports(ctx, store, name); err != nil {
		return err
	}
	cursors, err := store.ExportCursors(ctx)
	if err != nil {
		return err
	}
	var cursor *domain.ExportCursor
	for i := range cursors {
		if cursors[i].Name == name {
			cursor = &cursors[i]
		}
	}
	if cursor == nil {
		if cursor, err = s.newExportCursor(ctx, store, name, fromOldest); err != nil {
			return err
		}
	}
	// Active before it is announced: from here on, archiving waits for this series.
	announce := !cursor.Active || cursor.AnnouncedHost != sink.Where()
	if !cursor.Active {
		cursor.Active, cursor.AnnouncedHost = true, ""
		if err := store.SaveExport(ctx, *cursor, cursor.Sequence); err != nil {
			return err
		}
	}
	if announce {
		if err := s.emitExport(ctx, ActionExportStarted, name, map[string]string{"host": sink.Where()}, true); err != nil {
			return err
		}
		cursor.AnnouncedHost = sink.Where()
		if err := store.SaveExport(ctx, *cursor, cursor.Sequence); err != nil {
			return err
		}
	}
	s.export = &exporting{store: store, sink: sink, name: name, cursor: *cursor, batch: MaxExportBatchEvents}
	return nil
}

func (s *AuditService) newExportCursor(ctx context.Context, store ExportStore, name string, fromOldest bool) (*domain.ExportCursor, error) {
	c := domain.ExportCursor{Name: name, Active: true}
	// Not while an event is being appended: the series starts at one place.
	s.mu.Lock()
	defer s.mu.Unlock()
	if fromOldest {
		first, err := store.EventsAfter(ctx, "", 1)
		if err != nil {
			return nil, err
		}
		if len(first) == 1 {
			c.EventHash = first[0].PrevHash
		}
	} else {
		last, err := s.store.Last(ctx)
		if err != nil {
			return nil, err
		}
		if last != nil {
			c.EventID, c.EventHash, c.EventVersion = last.ID, last.Hash, last.HashVersion
		}
	}
	return &c, store.OpenExport(ctx, c)
}

// EndExports writes to the chain that the series still going has stopped: the service starts
// without an export (ADR-0227 §12).
func (s *AuditService) EndExports(ctx context.Context) error {
	store, err := s.exportStore()
	if err != nil {
		return nil // nothing was ever exported from here
	}
	return s.endExports(ctx, store, "")
}

func (s *AuditService) endExports(ctx context.Context, store ExportStore, except string) error {
	cursors, err := store.ExportCursors(ctx)
	if err != nil {
		return err
	}
	for _, c := range cursors {
		if !c.Active || c.Name == except {
			continue
		}
		if err := s.emitExport(ctx, ActionExportStopped, c.Name, map[string]string{"host": c.AnnouncedHost}, true); err != nil {
			return err
		}
		c.Active, c.FailingSince, c.ReportedReason = false, time.Time{}, ""
		if err := store.SaveExport(ctx, c, c.Sequence); err != nil {
			return err
		}
	}
	return nil
}

func (s *AuditService) emitExport(ctx context.Context, action, name string, details map[string]string, success bool) error {
	for k, v := range details {
		if v == "" {
			delete(details, k)
		}
	}
	_, err := s.EmitEventAsWithDetails(ctx, selfEmitter, "", action, exportResourceType, name, details, success)
	return err
}

// ExportDue sends everything that waits, and the heartbeat when it is due. It returns the first
// failure: nothing after it was sent, and the next call starts again from there.
func (s *AuditService) ExportDue(ctx context.Context) error {
	x := s.export
	if x == nil {
		return nil
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	x.beatErr = nil
	err := s.exportPending(ctx, x)
	if beatErr := s.beat(ctx, x); err == nil {
		err = beatErr
	}
	if err == nil {
		err = x.beatErr
	}
	x.statusMu.Lock()
	x.status.Failing = err != nil
	x.statusMu.Unlock()
	if errors.Is(err, domain.ErrExportCursorMoved) && !x.moved {
		// Once per process: the cursor is not this one's to write any more.
		if emitErr := s.emitExport(ctx, ActionExportFailing, x.name, map[string]string{"reason": exportCursorMoved}, false); emitErr != nil {
			return emitErr
		}
		x.moved = true
	}
	var failure *exportFailure
	if err != nil && !errors.As(err, &failure) {
		return err // this service's own database, not the receiver
	}
	if settleErr := s.settleExport(ctx, x, failure); settleErr != nil {
		return settleErr
	}
	return err
}

func (s *AuditService) exportPending(ctx context.Context, x *exporting) error {
	for {
		events, err := x.store.EventsAfter(ctx, x.cursor.EventID, x.batch)
		if err != nil {
			return err
		}
		if len(events) == 0 {
			x.setPending(0, time.Time{})
			return nil
		}
		fail := func(reason string, cause error) error {
			pending, err := x.store.CountAfter(ctx, x.cursor.EventID)
			if err != nil {
				return err
			}
			x.setPending(pending, events[0].Timestamp)
			return &exportFailure{reason: reason, err: cause}
		}
		if x.halted != nil {
			return fail(exportChainMismatch, x.halted)
		}
		body, last, n, mismatch := s.exportLines(x, events)
		if n == 0 {
			x.halted = fmt.Errorf("%w — nothing leaves after it; if the end of the chain was archived while the export was stopped, open a new series", mismatch)
			return fail(exportChainMismatch, x.halted)
		}
		status, err := x.sink.Send(ctx, body)
		switch {
		case err != nil:
			return fail(exportUnreachable, err)
		case status == http.StatusRequestEntityTooLarge && n > 1:
			x.batch = n / 2
			continue
		case status < 200 || status > 299:
			return fail(exportRefused, fmt.Errorf("the receiver answered %d", status))
		}
		next := x.cursor
		next.Sequence += uint64(n)
		next.EventID, next.EventHash, next.EventVersion = last.ID, last.Hash, last.HashVersion
		if err := x.save(ctx, next); err != nil {
			return err
		}
		x.batch = min(MaxExportBatchEvents, x.batch*2)
		if err := s.beat(ctx, x); err != nil {
			return err
		}
	}
}

// exportLines encodes the events that verify, up to the first that does not, or to the size of a
// batch. mismatch is why it stopped, when an event did not verify.
func (s *AuditService) exportLines(x *exporting, events []*domain.Event) (body []byte, last *domain.Event, n int, mismatch error) {
	hash, version := x.cursor.EventHash, x.cursor.EventVersion
	var out bytes.Buffer
	for _, e := range events {
		if err := s.verifyEvents([]*domain.Event{e}, hash, version); err != nil {
			return out.Bytes(), last, n, err
		}
		line, err := json.Marshal(exportLine(x.name, x.cursor.Sequence+uint64(n)+1, e))
		if err != nil { // strings, a number and a boolean only
			return out.Bytes(), last, n, err
		}
		if n > 0 && out.Len()+len(line)+1 > MaxExportBatchBytes {
			break
		}
		out.Write(line)
		out.WriteByte('\n')
		hash, version, last = e.Hash, e.HashVersion, e
		n++
	}
	return out.Bytes(), last, n, nil
}

func exportLine(name string, sequence uint64, e *domain.Event) ExportLine {
	j := journalEvent(e)
	return ExportLine{
		SchemaVersion: ExportSchemaVersion, Kind: "event", Export: name, Sequence: sequence,
		ID: j.ID, At: j.At.Format(time.RFC3339Nano), ActorID: j.ActorID, Action: j.Action, Result: j.Result,
		ResourceType: j.ResourceType, ResourceID: j.ResourceID, ResourceWithheld: j.ResourceWithheld, Emitter: j.Emitter,
		Hash: hex.EncodeToString(e.Hash), PreviousHash: hex.EncodeToString(e.PrevHash),
	}
}

// beat sends the heartbeat if it is due. A receiver that does not take it is kept in x.beatErr, and
// not asked again in this pass; the error is this service's own.
func (s *AuditService) beat(ctx context.Context, x *exporting) error {
	now := s.now()
	if x.beatErr != nil || !x.lastBeat.IsZero() && now.Sub(x.lastBeat) < ExportHeartbeat {
		return nil
	}
	pending, err := x.store.CountAfter(ctx, x.cursor.EventID)
	if err != nil {
		return err
	}
	line, err := json.Marshal(ExportBeat{SchemaVersion: ExportSchemaVersion, Kind: "heartbeat", Export: x.name,
		LastSequence: x.cursor.Sequence, LastHash: hex.EncodeToString(x.cursor.EventHash), At: now.UTC().Format(time.RFC3339Nano), Pending: pending})
	if err != nil {
		return err
	}
	status, err := x.sink.Send(ctx, append(line, '\n'))
	if err != nil {
		x.beatErr = &exportFailure{reason: exportUnreachable, err: err}
		return nil
	}
	if status < 200 || status > 299 {
		x.beatErr = &exportFailure{reason: exportRefused, err: fmt.Errorf("the receiver answered %d to a heartbeat", status)}
		return nil
	}
	x.lastBeat = now
	return nil
}

// settleExport writes to the chain that the export has been failing for ExportAlertAfter — at once
// for an event that does not verify — and that it works again: once per episode each.
func (s *AuditService) settleExport(ctx context.Context, x *exporting, failure *exportFailure) error {
	c := x.cursor
	if failure == nil {
		if c.FailingSince.IsZero() {
			return nil
		}
		if c.ReportedReason != "" {
			if err := s.emitExport(ctx, ActionExportRecovered, x.name, nil, true); err != nil {
				return err
			}
		}
		c.FailingSince, c.ReportedReason = time.Time{}, ""
		return x.save(ctx, c)
	}
	now := s.now()
	if c.FailingSince.IsZero() {
		c.FailingSince = now.UTC().Truncate(time.Microsecond)
	}
	mismatch := failure.reason == exportChainMismatch
	due := c.ReportedReason == "" && now.Sub(c.FailingSince) >= ExportAlertAfter
	if due || mismatch && c.ReportedReason != exportChainMismatch {
		if err := s.emitExport(ctx, ActionExportFailing, x.name, map[string]string{"reason": failure.reason}, false); err != nil {
			return err
		}
		c.ReportedReason = failure.reason
	}
	if c.FailingSince.Equal(x.cursor.FailingSince) && c.ReportedReason == x.cursor.ReportedReason {
		return nil
	}
	return x.save(ctx, c)
}

func (x *exporting) save(ctx context.Context, next domain.ExportCursor) error {
	if err := x.store.SaveExport(ctx, next, x.cursor.Sequence); err != nil {
		return err
	}
	x.cursor = next
	return nil
}

func (x *exporting) setPending(n int64, oldest time.Time) {
	x.statusMu.Lock()
	x.status.Pending, x.status.OldestPending = n, oldest
	x.statusMu.Unlock()
}

// ExportStatus is the state after the last pass.
func (s *AuditService) ExportStatus() ExportStatus {
	x := s.export
	if x == nil {
		return ExportStatus{}
	}
	x.statusMu.Lock()
	defer x.statusMu.Unlock()
	return x.status
}

// exportedThrough refuses to let segment, the oldest events, leave the database before they are delivered
// (ADR-0227 §8): the export reads them there, and nowhere else.
func (s *AuditService) exportedThrough(ctx context.Context, segment []*domain.Event) error {
	if s.export == nil {
		return nil
	}
	cursors, err := s.export.store.ExportCursors(ctx)
	if err != nil {
		return err
	}
	for _, c := range cursors {
		if !c.Active {
			continue
		}
		at := indexOf(segment, c.EventID)
		if at < 0 { // past the segment, if it is still in the chain
			hash, err := s.store.HashOf(ctx, c.EventID)
			if err != nil {
				return err
			}
			if hash != nil {
				continue
			}
		}
		if at < len(segment)-1 {
			return refused("event %s is not yet delivered to the export %q", segment[len(segment)-1].ID, c.Name)
		}
	}
	return nil
}
