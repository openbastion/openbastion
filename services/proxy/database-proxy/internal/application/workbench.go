// Package application runs a database workbench (ADR-0237): one connection to the target, and for
// each statement, the recorder first, the target next, the recorder again, and only then the answer.
package application

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/pkg/workbench"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/domain"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/engine"
)

// Entry is what the Command Recorder is given: a statement, then how it ended. Both carry the number
// of the statement.
type Entry struct {
	SessionID string
	At        time.Time
	Number    int64
	Statement string
	Outcome   *Outcome
}

// Outcome holds nothing that comes from the data.
type Outcome struct {
	State string
	Took  time.Duration
	Rows  int64
	Code  string
}

// Recorder returns once the entry is stored, or with an error when it may not be. It bounds how long it waits
// for that (ADR-0245).
type Recorder interface {
	Record(ctx context.Context, entry Entry) error
}

// Stream carries the messages of the browser. A read may outlive its context, until its caller closes
// the stream.
type Stream interface {
	Read(ctx context.Context) ([]byte, error)
	Write(ctx context.Context, data []byte) error
}

// Settings are the bounds of ADR-0237 §19.
type Settings struct {
	Rows            int
	CellBytes       int
	Timeout         time.Duration
	MaxTimeout      time.Duration
	IdleTransaction time.Duration
	// MemoryWait is how long a statement waits for the memory its result may take.
	MemoryWait time.Duration
}

// DefaultSettings are the values of the decision.
func DefaultSettings() Settings {
	return Settings{Rows: 1000, CellBytes: workbench.MaxCellBytes, Timeout: time.Minute, MaxTimeout: workbench.MaxTimeoutSeconds * time.Second, IdleTransaction: 5 * time.Minute, MemoryWait: 10 * time.Second}
}

// Workbench serves the connections of every session.
type Workbench struct {
	Settings Settings
	Recorder Recorder
	Memory   *domain.Memory
	Budgets  *domain.Budgets
}

const (
	// resultMemory is what one statement may hold: the values as read, then as written.
	resultMemory = 2 * workbench.MaxResponseBytes
	writeTimeout = 15 * time.Second

	// How long an entry still has once its connection is over. A statement that waits will not run: a second
	// is for the one that is being recorded, so that what follows it says so. An outcome says what the target
	// did, and is worth more; the end of the session waits for it.
	statementGrace = time.Second
	outcomeGrace   = 8 * time.Second
)

// The codes of what was not sent to the target. None of it is recorded: nothing happened.
const (
	codeBusy          = "busy"
	codeNoMemory      = "proxy_busy"
	codeTooLong       = "statement_too_long"
	codeNotText       = "invalid_statement"
	codeSessionBudget = "session_statement_limit"
)

// The codes of an end.
const (
	EndClosed        = "closed"
	EndRecordingLost = "recording_lost"
	EndTargetLost    = "target_lost"
	EndMalformed     = "malformed_message"
	EndRevoked       = "revoked"
	EndExpired       = "expired"
	EndStopping      = "proxy_stopping"
	EndUnavailable   = "unavailable" // the Vault, or a cause that has no word of its own
)

var (
	errClientGone = errors.New("database workbench: the browser left")
	errTargetLost = errors.New("database workbench: the target closed the connection")
	errMalformed  = errors.New("database workbench: malformed message")
)

type running struct {
	id     string
	cancel context.CancelFunc
}

// done is a statement that ended: the message for the browser, or the error that ends the connection.
type done struct {
	data        []byte
	transaction string
	lost        bool
	release     func() // of the memory data takes
	err         error
}

func (d done) free() {
	if d.release != nil {
		d.release()
	}
}

// Serve runs one connection until the browser leaves (nil), ctx ends, the target is lost or the
// recorder no longer answers. It returns once nothing runs on the target any more; closing conn, which
// undoes an open transaction, is the caller's.
func (w *Workbench) Serve(ctx context.Context, stream Stream, conn engine.Connection, sessionID string) error {
	loopCtx, stop := context.WithCancel(ctx)
	defer stop()
	requests, gone := make(chan workbench.Request), make(chan error, 1)
	go func() {
		for {
			data, err := stream.Read(loopCtx)
			if err != nil {
				gone <- errClientGone
				return
			}
			request, err := workbench.DecodeRequest(data)
			if err != nil {
				gone <- errMalformed
				return
			}
			select {
			case requests <- request:
			case <-loopCtx.Done():
				return
			}
		}
	}()

	var current *running
	transaction, undo := conn.Transaction(), conn.Undo() // conn belongs to the statement that runs
	finished := make(chan done, 1)
	idle := time.NewTimer(time.Hour)
	idle.Stop()
	defer idle.Stop()
	start := func(id, text string, timeout time.Duration) {
		idle.Stop()
		stopped, cancel := context.WithCancel(loopCtx)
		current = &running{id: id, cancel: cancel}
		go func() { finished <- w.statement(loopCtx, stopped, conn, sessionID, id, text, timeout) }()
	}
	// leave stops what runs, and waits for its outcome to be recorded.
	leave := func(err error) error {
		stop() // the connection is over: a statement that waits for its recording does not hold it
		if current != nil {
			current.cancel()
			d := <-finished
			d.free()
			if errors.Is(d.err, proxycore.ErrRecordingUnavailable) {
				return d.err
			}
		}
		return err
	}
	refuse := func(id, code string) error {
		return w.write(loopCtx, stream, &workbench.Result{Type: workbench.TypeResult, ID: id, State: engine.StateRefused, Code: code, Transaction: transaction})
	}

	for {
		select {
		case <-ctx.Done():
			return leave(context.Cause(ctx))
		case err := <-gone:
			if errors.Is(err, errClientGone) {
				err = context.Cause(ctx) // nil when it is the browser that left
			}
			return leave(err)
		case d := <-finished:
			current.cancel()
			current = nil
			if d.err != nil {
				d.free()
				return d.err
			}
			transaction = d.transaction
			err := w.send(loopCtx, stream, d.data)
			d.free()
			if err != nil {
				return context.Cause(ctx)
			}
			if d.lost {
				return errTargetLost
			}
			if transaction != engine.TransactionIdle {
				idle.Reset(w.Settings.IdleTransaction)
			}
		case <-idle.C:
			// A transaction nobody uses holds locks on the target: it is undone, and the record says so.
			if current == nil {
				start("", undo, w.Settings.Timeout)
			}
		case request := <-requests:
			if request.Type == workbench.TypeCancel {
				if current != nil && current.id == request.ID {
					current.cancel()
				}
				continue
			}
			if current != nil {
				if err := refuse(request.ID, codeBusy); err != nil {
					return leave(context.Cause(ctx))
				}
				continue
			}
			text, timeout := request.Text, w.Settings.Timeout
			if request.Type == workbench.TypeExplore {
				text = conn.Explore(request)
			}
			if request.TimeoutSeconds > 0 {
				timeout = min(time.Duration(request.TimeoutSeconds)*time.Second, w.Settings.MaxTimeout)
			}
			start(request.ID, text, timeout)
		}
	}
}

// statement records text, runs it for timeout at most, records how it ended, and only then gives an answer.
// stopped, of ctx, is done once the person gave it up: it is recorded all the same, and does not run.
func (w *Workbench) statement(ctx, stopped context.Context, conn engine.Connection, sessionID, id, text string, timeout time.Duration) done {
	answer := func(r *workbench.Result, release func()) done {
		data, err := encode(r)
		return done{data: data, transaction: conn.Transaction(), lost: conn.Lost(), release: release, err: err}
	}
	refused := func(code string) done {
		return answer(&workbench.Result{Type: workbench.TypeResult, ID: id, State: engine.StateRefused, Code: code, Transaction: conn.Transaction()}, nil)
	}
	if len(text) > workbench.MaxStatementBytes {
		return refused(codeTooLong)
	}
	if !recordable(text) {
		return refused(codeNotText)
	}
	waitCtx, cancel := context.WithTimeout(stopped, w.Settings.MemoryWait)
	release, err := w.Memory.Acquire(waitCtx, resultMemory)
	cancel()
	if err != nil {
		return refused(codeNoMemory)
	}
	if !w.Budgets.Spend(sessionID, len(text)) {
		release()
		return refused(codeSessionBudget)
	}
	number, err := statementNumber()
	if err != nil {
		return done{release: release, err: err}
	}
	if err := w.record(ctx, Entry{SessionID: sessionID, At: time.Now().UTC(), Number: number, Statement: text}); err != nil {
		return done{release: release, err: err}
	}
	runCtx, cancel := context.WithTimeout(stopped, timeout)
	a := conn.Execute(runCtx, text, engine.Limits{Rows: w.Settings.Rows, Bytes: workbench.MaxResultBytes, CellBytes: w.Settings.CellBytes})
	cancel()
	if err := w.record(ctx, Entry{SessionID: sessionID, At: time.Now().UTC(), Number: number, Outcome: &Outcome{State: a.State, Took: a.Took, Rows: a.Affected, Code: a.Code}}); err != nil {
		return done{release: release, err: err}
	}
	return answer(present(id, a, conn.Transaction()), release)
}

// record waits for the recorder, and ctx is the connection: once it is over, an entry has the time of its
// grace. A statement not recorded by then is why nothing ran, not why the connection ends.
func (w *Workbench) record(ctx context.Context, entry Entry) error {
	grace := statementGrace
	if entry.Outcome != nil {
		grace = outcomeGrace
	}
	recordCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	defer cancel()
	defer context.AfterFunc(ctx, func() { time.AfterFunc(grace, cancel) })()
	if err := w.Recorder.Record(recordCtx, entry); err != nil {
		if cause := context.Cause(ctx); cause != nil && entry.Outcome == nil {
			return cause
		}
		return fmt.Errorf("%w: %w", proxycore.ErrRecordingUnavailable, err)
	}
	return nil
}

// recordable is the recorder's own rule: text, and something in it.
func recordable(text string) bool {
	return utf8.ValidString(text) && !strings.ContainsRune(text, 0) && strings.TrimSpace(text) != ""
}

// statementNumber ties an outcome to its statement across the connections of a session, and across
// proxies: it is drawn, not counted. 52 bits are exact in every reader of JSON.
func statementNumber() (int64, error) {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return 0, err
	}
	return int64(binary.BigEndian.Uint64(b[:])>>12) + 1, nil
}

func present(id string, a engine.Answer, transaction string) *workbench.Result {
	r := &workbench.Result{Type: workbench.TypeResult, ID: id, State: a.State, Code: a.Code, DurationMS: a.Took.Milliseconds(), Transaction: transaction,
		Columns: make([]workbench.Column, 0, len(a.Columns)), Rows: make([][]*string, 0, len(a.Rows)), Truncated: a.Truncated, RowCount: a.Affected, Tag: a.Tag, Next: a.Next, Notices: a.Notices}
	for _, column := range a.Columns {
		r.Columns = append(r.Columns, workbench.Column(column))
	}
	for i, row := range a.Rows {
		cells := make([]*string, len(row))
		for j := range row {
			if !row[j].Null {
				cells[j] = &row[j].Text
			}
			if row[j].Cut {
				r.Cut = append(r.Cut, [2]int{i, j})
			}
			if row[j].Quoted {
				r.Quoted = append(r.Quoted, [2]int{i, j})
			}
		}
		r.Rows = append(r.Rows, cells)
	}
	if a.Failure != nil {
		r.Failure = &workbench.Failure{Message: a.Failure.Message, Detail: a.Failure.Detail, Hint: a.Failure.Hint, Position: a.Failure.Position}
	}
	return r
}

// encode writes JSON as it is counted: "<" is one byte, not six.
func encode(message any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	err := enc.Encode(message)
	return bytes.TrimSuffix(b.Bytes(), []byte("\n")), err
}

func (w *Workbench) write(ctx context.Context, stream Stream, message any) error {
	data, err := encode(message)
	if err != nil {
		return err
	}
	return w.send(ctx, stream, data)
}

func (w *Workbench) send(ctx context.Context, stream Stream, data []byte) error {
	ctx, cancel := context.WithTimeout(ctx, writeTimeout)
	defer cancel()
	return stream.Write(ctx, data)
}

// EndCode is what the browser is told of the end of a connection.
func EndCode(err error) string {
	var coded interface{ ScreenEndCode() string }
	switch {
	case err == nil:
		return EndClosed
	case errors.Is(err, proxycore.ErrRecordingUnavailable):
		return EndRecordingLost
	case errors.Is(err, proxycore.ErrSessionRevoked):
		return EndRevoked
	case errors.Is(err, proxycore.ErrSessionExpired):
		return EndExpired
	case errors.Is(err, proxycore.ErrProxyStopping):
		return EndStopping
	case errors.Is(err, errTargetLost):
		return EndTargetLost
	case errors.Is(err, errMalformed):
		return EndMalformed
	case errors.As(err, &coded):
		return coded.ScreenEndCode()
	}
	return EndUnavailable
}
