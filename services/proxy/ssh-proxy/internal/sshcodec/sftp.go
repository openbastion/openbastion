package sshcodec

// SFTP through the proxy (ADR-0038): the protocol (version 3) is read in both directions, and
// every file opened, every change, and every file closed — with its size and SHA-256 — is
// recorded and acknowledged BEFORE the packet that causes it is relayed.

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/openbastion/openbastion/pkg/sftpstream"
)

// MaxBrowserSFTPPathBytes keeps transfer paths within Audit Service detail bounds.
const MaxBrowserSFTPPathBytes = 256

// EventRecorder records one event of a session before it is relayed (proxycore.RecordingTap):
// an error means the event was not acknowledged, and the session must end.
type EventRecorder interface {
	RecordEvent(ctx context.Context, event string) error
}

// BrowserSFTPTransferEvent is the structured, content-free audit record for a
// browser file transfer. The proxy emits intent before forwarding OPEN and a
// result before acknowledging CLOSE (ADR-0202).
type BrowserSFTPTransferEvent struct {
	RequestID   string // names the event for the Audit Service, the same at every attempt (ADR-0247)
	SessionID   string
	OperationID string
	Phase       string // intent or result
	Direction   string // upload or download
	Path        string
	Status      string // complete, failed or incomplete (result only)
	Reason      string // optional bounded failure reason
	Bytes       int64
	SHA256      string
	DurationMS  int64
}

// BrowserSFTPTransferAuditor is optional for protocol unit tests. Production
// browser SFTP attaches a fail-closed implementation backed by Audit Service.
type BrowserSFTPTransferAuditor interface {
	RecordBrowserSFTPTransfer(ctx context.Context, event BrowserSFTPTransferEvent) error
}

// BrowserSFTPInterruptedRecorder keeps the end of an interrupted transfer, to write it once the connection
// to the target is closed (ADR-0247).
type BrowserSFTPInterruptedRecorder interface {
	OweBrowserSFTPTransfer(event BrowserSFTPTransferEvent)
}

func (e BrowserSFTPTransferEvent) String() string {
	if e.Phase == "intent" {
		return fmt.Sprintf("sftp browser transfer intent id=%s direction=%s path=%s", e.OperationID, e.Direction, q(e.Path))
	}
	measured := fmt.Sprintf("%d bytes, sha256 %s", e.Bytes, e.SHA256)
	if e.SHA256 == "" {
		measured = fmt.Sprintf("%d bytes, sha256 not computed", e.Bytes)
	}
	result := fmt.Sprintf("sftp browser transfer result id=%s direction=%s status=%s path=%s %s duration_ms=%d", e.OperationID, e.Direction, e.Status, q(e.Path), measured, e.DurationMS)
	if e.Reason != "" {
		result += " reason=" + q(e.Reason)
	}
	return result
}

// MaxSFTPPacket bounds an SFTP packet: OpenSSH uses at most 256 KiB.
const MaxSFTPPacket = 1 << 20

const (
	fxpInit     = 1
	fxpVersion  = 2
	fxpOpen     = 3
	fxpClose    = 4
	fxpRead     = 5
	fxpWrite    = 6
	fxpLstat    = 7
	fxpFstat    = 8
	fxpSetstat  = 9
	fxpFsetstat = 10
	fxpOpendir  = 11
	fxpReaddir  = 12
	fxpRemove   = 13
	fxpMkdir    = 14
	fxpRmdir    = 15
	fxpRealpath = 16
	fxpStat     = 17
	fxpRename   = 18
	fxpReadlink = 19
	fxpSymlink  = 20
	fxpStatus   = 101
	fxpHandle   = 102
	fxpData     = 103
	fxpName     = 104
	fxpAttrs    = 105
	fxpExtended = 200

	fxfRead      = 0x1
	fxfWrite     = 0x2
	fxfAppend    = 0x4
	fxfCreate    = 0x8
	fxfTruncate  = 0x10
	fxfExclusive = 0x20
)

var errBadPacket = errors.New("sftp: a packet that does not read")

// direction is the bytes of one file in one direction: their SHA-256 while they come in order.
type direction struct {
	used       bool
	next, size int64
	sum        hash.Hash
	sequential bool
}

func newDirection() *direction { return &direction{sum: sha256.New(), sequential: true} }

func (d *direction) add(offset int64, data []byte) {
	d.used = true
	if end := offset + int64(len(data)); end > d.size {
		d.size = end
	}
	if d.sequential && offset == d.next {
		d.sum.Write(data)
		d.next += int64(len(data))
	} else {
		d.sequential = false
	}
}

func (d *direction) summary() string {
	if !d.sequential || d.next != d.size {
		return fmt.Sprintf("%d bytes, sha256 not computed: non-sequential", d.size)
	}
	return fmt.Sprintf("%d bytes, sha256 %s", d.size, hex.EncodeToString(d.sum.Sum(nil)))
}

type sftpFile struct {
	path            string
	reading, writes bool
	up, down        *direction
	operationID     string
	openedAt        time.Time
	completed       bool
	failed          bool
}

type pendingRead struct {
	handle string
	offset int64
}

type pendingWrite struct {
	handle string
	offset int64
	data   []byte
}

// sftpWatch is the state shared by the two directions of one SFTP session.
type sftpWatch struct {
	events          EventRecorder
	browser         bool
	uploadEnabled   bool
	downloadEnabled bool

	mu            sync.Mutex
	opening       map[uint32]*sftpFile // request id -> file being opened
	files         map[string]*sftpFile // handle -> open file
	reads         map[uint32]pendingRead
	pendingWrites map[uint32]pendingWrite
	openingDirs   map[uint32]struct{}
	closing       map[uint32]string
	closingDirs   map[uint32]string
	dirs          map[string]struct{}
	dirReads      map[uint32]string
	dirEntries    map[string]int
	root          string
	internal      map[uint32]chan []byte
	nextInternal  uint32
}

func newSFTPWatch(events EventRecorder) *sftpWatch {
	return &sftpWatch{events: events, opening: map[uint32]*sftpFile{}, files: map[string]*sftpFile{}, reads: map[uint32]pendingRead{}}
}

func newBrowserSFTPWatch(events EventRecorder, uploadEnabled, downloadEnabled bool) *sftpWatch {
	w := newSFTPWatch(events)
	w.browser = true
	w.uploadEnabled = uploadEnabled
	w.downloadEnabled = downloadEnabled
	w.openingDirs = map[uint32]struct{}{}
	w.closing = map[uint32]string{}
	w.closingDirs = map[uint32]string{}
	w.dirs = map[string]struct{}{}
	w.dirReads = map[uint32]string{}
	w.dirEntries = map[string]int{}
	w.pendingWrites = map[uint32]pendingWrite{}
	w.internal = map[uint32]chan []byte{}
	w.nextInternal = 0x80000000
	return w
}

func browserTransferID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw[:]), nil
}

// validateBrowserSFTPPath accepts only canonical relative paths. The SFTP
// subsystem's initial working directory is the browser's virtual root.
func validateBrowserSFTPPath(value string) error {
	if value == "" || len(value) > MaxBrowserSFTPPathBytes || !utf8.ValidString(value) || strings.ContainsAny(value, "\\\x00") || path.IsAbs(value) || path.Clean(value) != value {
		return fmt.Errorf("sftp: browser path is invalid")
	}
	for _, r := range value {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return fmt.Errorf("sftp: browser path contains a control character")
		}
	}
	for _, part := range strings.Split(value, "/") {
		if part == ".." || part == "" {
			return fmt.Errorf("sftp: browser path traversal is refused")
		}
	}
	return nil
}

func (w *sftpWatch) openHandleCountLocked() int {
	return len(w.opening) + len(w.files) + len(w.openingDirs) + len(w.dirs)
}

func (w *sftpWatch) requestIDInUseLocked(id uint32) bool {
	if _, ok := w.opening[id]; ok {
		return true
	}
	if _, ok := w.openingDirs[id]; ok {
		return true
	}
	if _, ok := w.reads[id]; ok {
		return true
	}
	if _, ok := w.pendingWrites[id]; ok {
		return true
	}
	if _, ok := w.dirReads[id]; ok {
		return true
	}
	if _, ok := w.closing[id]; ok {
		return true
	}
	if _, ok := w.closingDirs[id]; ok {
		return true
	}
	return false
}

func (w *sftpWatch) handleClosingLocked(handle string) bool {
	for _, closing := range w.closing {
		if closing == handle {
			return true
		}
	}
	for _, closing := range w.closingDirs {
		if closing == handle {
			return true
		}
	}
	return false
}

func (w *sftpWatch) browserTransferRecord(f *sftpFile, phase, status string) BrowserSFTPTransferEvent {
	direction, measured := "download", f.down
	if f.writes {
		direction, measured = "upload", f.up
	}
	digest := ""
	if phase == "result" && status == "complete" && measured != nil && measured.sequential && measured.next == measured.size {
		digest = hex.EncodeToString(measured.sum.Sum(nil))
	}
	record := BrowserSFTPTransferEvent{
		OperationID: f.operationID, Phase: phase, Direction: direction, Path: f.path,
		Status: status, DurationMS: time.Since(f.openedAt).Milliseconds(),
	}
	if measured != nil {
		record.Bytes = measured.size
	}
	record.SHA256 = digest
	return record
}

func (w *sftpWatch) recordBrowserTransfer(ctx context.Context, f *sftpFile, phase, status string) error {
	return w.recordBrowserTransferRecord(ctx, w.browserTransferRecord(f, phase, status))
}

func (w *sftpWatch) recordBrowserTransferRecord(ctx context.Context, record BrowserSFTPTransferEvent) error {
	if auditor, ok := w.events.(BrowserSFTPTransferAuditor); ok {
		return auditor.RecordBrowserSFTPTransfer(ctx, record)
	}
	return w.events.RecordEvent(ctx, record.String())
}

func (w *sftpWatch) browserTransferEvent(f *sftpFile, status string) string {
	return w.browserTransferRecord(f, "result", status).String()
}

// finishIncomplete closes the audit record for every file interrupted before
// SFTP CLOSE. The recorder of a real session keeps them for later; any other is written to
// now, on a short detached context.
func (w *sftpWatch) finishIncomplete(ctx context.Context) error {
	if !w.browser || w.events == nil {
		return nil
	}
	w.mu.Lock()
	files := make([]*sftpFile, 0, len(w.files))
	for _, f := range w.files {
		if !f.completed {
			f.completed = true
			files = append(files, f)
		}
	}
	for _, f := range w.opening {
		if !f.completed {
			f.completed = true
			files = append(files, f)
		}
	}
	w.mu.Unlock()
	if len(files) == 0 {
		return nil
	}
	recordCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	for _, f := range files {
		status := "incomplete"
		if f.failed {
			status = "failed"
		}
		if later, ok := w.events.(BrowserSFTPInterruptedRecorder); ok {
			later.OweBrowserSFTPTransfer(w.browserTransferRecord(f, "result", status))
			continue
		}
		if err := w.recordBrowserTransfer(recordCtx, f, "result", status); err != nil {
			return fmt.Errorf("sftp: incomplete transfer result was not recorded: %w", err)
		}
	}
	return nil
}

type sftpStatusError struct{ code uint32 }

func (e sftpStatusError) Error() string { return fmt.Sprintf("sftp: target status %d", e.code) }

func makePathRequest(typ byte, id uint32, value string) []byte {
	body := make([]byte, 0, 9+len(value))
	body = append(body, typ)
	body = binary.BigEndian.AppendUint32(body, id)
	body = binary.BigEndian.AppendUint32(body, uint32(len(value)))
	body = append(body, value...)
	packet := binary.BigEndian.AppendUint32(nil, uint32(len(body)))
	return append(packet, body...)
}

func (w *sftpWatch) requestInternal(ctx context.Context, to io.Writer, typ byte, value string) ([]byte, error) {
	w.mu.Lock()
	id := w.nextInternal
	for attempts := 0; attempts < 1<<16; attempts++ {
		if !w.requestIDInUseLocked(id) && w.internal[id] == nil {
			break
		}
		id++
		if id < 0x80000000 {
			id = 0x80000000
		}
	}
	if w.requestIDInUseLocked(id) || w.internal[id] != nil {
		w.mu.Unlock()
		return nil, fmt.Errorf("sftp: no free internal request identifier")
	}
	w.nextInternal = id + 1
	if w.nextInternal < 0x80000000 {
		w.nextInternal = 0x80000000
	}
	response := make(chan []byte, 1)
	w.internal[id] = response
	w.mu.Unlock()
	if _, err := to.Write(makePathRequest(typ, id, value)); err != nil {
		w.mu.Lock()
		delete(w.internal, id)
		w.mu.Unlock()
		return nil, err
	}
	waitCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	select {
	case packet := <-response:
		if len(packet) < 9 {
			return nil, errBadPacket
		}
		reader := &reader{b: packet[5:]}
		_ = reader.uint32()
		if packet[4] == fxpStatus {
			code := reader.uint32()
			if reader.err != nil {
				return nil, reader.err
			}
			return nil, sftpStatusError{code: code}
		}
		return packet, nil
	case <-waitCtx.Done():
		w.mu.Lock()
		delete(w.internal, id)
		w.mu.Unlock()
		return nil, waitCtx.Err()
	}
}

func (w *sftpWatch) routeInternal(packet []byte) bool {
	if len(packet) < 9 {
		return false
	}
	id := binary.BigEndian.Uint32(packet[5:9])
	w.mu.Lock()
	response := w.internal[id]
	if response != nil {
		delete(w.internal, id)
	}
	w.mu.Unlock()
	if response == nil {
		return false
	}
	response <- packet
	return true
}

func (w *sftpWatch) resolveBrowserPath(ctx context.Context, to io.Writer, value string) (string, error) {
	packet, err := w.requestInternal(ctx, to, fxpRealpath, value)
	if err != nil {
		return "", err
	}
	if packet[4] != fxpName {
		return "", errBadPacket
	}
	r := &reader{b: packet[5:]}
	_ = r.uint32()
	if count := r.uint32(); count != 1 {
		return "", errBadPacket
	}
	canonical := r.string()
	_ = r.string() // longname
	_ = r.uint32() // ATTRS flags; the path response must include attributes.
	if r.err != nil || !path.IsAbs(canonical) || path.Clean(canonical) != canonical {
		return "", errBadPacket
	}
	return canonical, nil
}

func (w *sftpWatch) ensureBrowserRoot(ctx context.Context, to io.Writer) error {
	w.mu.Lock()
	root := w.root
	w.mu.Unlock()
	if root != "" {
		return nil
	}
	root, err := w.resolveBrowserPath(ctx, to, ".")
	if err != nil {
		return fmt.Errorf("sftp: cannot establish the target account's SFTP root")
	}
	w.mu.Lock()
	if w.root == "" {
		w.root = root
	}
	root = w.root
	w.mu.Unlock()
	if root == "" {
		return fmt.Errorf("sftp: target SFTP root is unavailable")
	}
	return nil
}

func (w *sftpWatch) browserPathWithinRoot(canonical string) bool {
	w.mu.Lock()
	root := w.root
	w.mu.Unlock()
	if root == "" || !path.IsAbs(canonical) || path.Clean(canonical) != canonical {
		return false
	}
	if root == "/" {
		return strings.HasPrefix(canonical, "/")
	}
	return canonical == root || strings.HasPrefix(canonical, strings.TrimSuffix(root, "/")+"/")
}

func (w *sftpWatch) validateBrowserPathOnTarget(ctx context.Context, to io.Writer, value string, creating bool) error {
	if err := validateBrowserSFTPPath(value); err != nil {
		return err
	}
	if err := w.ensureBrowserRoot(ctx, to); err != nil {
		return err
	}
	canonical, err := w.resolveBrowserPath(ctx, to, value)
	if err == nil {
		if !w.browserPathWithinRoot(canonical) {
			return fmt.Errorf("sftp: path escapes the target account's SFTP root")
		}
		return nil
	}
	var statusErr sftpStatusError
	if !creating || !errors.As(err, &statusErr) || statusErr.code != 2 {
		return fmt.Errorf("sftp: path cannot be resolved inside the target account's SFTP root")
	}
	// REALPATH fails for a dangling symlink too. LSTAT distinguishes a truly
	// absent upload destination from an existing but unresolvable symlink.
	statPacket, statErr := w.requestInternal(ctx, to, fxpLstat, value)
	if statErr == nil && len(statPacket) >= 13 && statPacket[4] == fxpAttrs {
		return fmt.Errorf("sftp: upload destination is an unresolved filesystem entry")
	}
	var lstatStatus sftpStatusError
	if !errors.As(statErr, &lstatStatus) || lstatStatus.code != 2 {
		return fmt.Errorf("sftp: upload destination cannot be safely resolved")
	}
	parent := path.Dir(value)
	canonicalParent, err := w.resolveBrowserPath(ctx, to, parent)
	if err != nil || !w.browserPathWithinRoot(canonicalParent) {
		return fmt.Errorf("sftp: upload parent escapes the target account's SFTP root")
	}
	return nil
}

func (w *sftpWatch) validateBrowserRequestPath(ctx context.Context, packet []byte, to io.Writer) error {
	r := &reader{b: packet[5:]}
	_ = r.uint32()
	value := r.string()
	if r.err != nil {
		return r.err
	}
	creating := false
	if packet[4] == fxpOpen {
		flags := r.uint32()
		attributes := r.uint32()
		if r.err != nil {
			return r.err
		}
		if attributes != 0 {
			return fmt.Errorf("sftp: browser file attributes are not allowed")
		}
		creating = flags&fxfWrite != 0
	}
	return w.validateBrowserPathOnTarget(ctx, to, value, creating)
}

// readPacket reads one length-prefixed packet, whole.
func readPacket(r io.Reader) ([]byte, error) {
	var l [4]byte
	if _, err := io.ReadFull(r, l[:]); err != nil {
		return nil, err
	}
	n := binary.BigEndian.Uint32(l[:])
	if n == 0 || n > MaxSFTPPacket {
		return nil, fmt.Errorf("sftp: a packet of %d bytes (at most %d)", n, MaxSFTPPacket)
	}
	p := make([]byte, 4+n)
	copy(p, l[:])
	if _, err := io.ReadFull(r, p[4:]); err != nil {
		return nil, err
	}
	return p, nil
}

// reader walks the fields of a packet body.
type reader struct {
	b   []byte
	err error
}

func (r *reader) uint32() uint32 {
	if r.err != nil || len(r.b) < 4 {
		r.err = errBadPacket
		return 0
	}
	v := binary.BigEndian.Uint32(r.b)
	r.b = r.b[4:]
	return v
}

func (r *reader) uint64() uint64 {
	if r.err != nil || len(r.b) < 8 {
		r.err = errBadPacket
		return 0
	}
	v := binary.BigEndian.Uint64(r.b)
	r.b = r.b[8:]
	return v
}

func (r *reader) bytes() []byte {
	n := r.uint32()
	if r.err != nil || uint64(len(r.b)) < uint64(n) {
		r.err = errBadPacket
		return nil
	}
	v := r.b[:n]
	r.b = r.b[n:]
	return v
}

func (r *reader) string() string { return string(r.bytes()) }

// q writes a path so that no name can forge a line of the recording.
func q(s string) string { return strconv.Quote(s) }

// clientToTarget relays the client's requests, recording what must be recorded first.
func (w *sftpWatch) clientToTarget(ctx context.Context, from io.Reader, to io.Writer) error {
	for {
		p, err := readPacket(from)
		if err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
		if w.browser && (p[4] == fxpOpen || p[4] == fxpOpendir) {
			if err := w.validateBrowserRequestPath(ctx, p, to); err != nil {
				return err
			}
		}
		if err := w.request(ctx, p); err != nil {
			return err
		}
		if _, err := to.Write(p); err != nil {
			return err
		}
	}
}

func (w *sftpWatch) request(ctx context.Context, p []byte) error {
	typ := p[4]
	if typ == fxpInit {
		if w.browser {
			r := &reader{b: p[5:]}
			version := r.uint32()
			if r.err != nil || version != 3 || len(r.b) != 0 {
				return fmt.Errorf("sftp: browser client must negotiate SFTP v3 without extensions")
			}
		}
		return nil
	}
	if w.browser {
		switch typ {
		case fxpOpen, fxpClose, fxpRead, fxpWrite, fxpOpendir, fxpReaddir:
		default:
			return fmt.Errorf("sftp: browser operation %d is not allowed", typ)
		}
	}
	r := &reader{b: p[5:]}
	id := r.uint32()
	if w.browser {
		w.mu.Lock()
		inUse := w.requestIDInUseLocked(id) || w.internal[id] != nil
		w.mu.Unlock()
		if inUse {
			return fmt.Errorf("sftp: browser request identifier is already in use")
		}
	}
	var event string
	var browserTransferFile *sftpFile
	switch typ {
	case fxpOpen:
		filePath := r.string()
		flags := r.uint32()
		attributes := uint32(0)
		if w.browser {
			attributes = r.uint32()
		}
		if r.err != nil {
			return r.err
		}
		f := &sftpFile{path: filePath, reading: flags&fxfRead != 0, writes: flags&fxfWrite != 0, up: newDirection(), down: newDirection(), openedAt: time.Now()}
		if w.browser {
			browserTransferFile = f
			if attributes != 0 {
				return fmt.Errorf("sftp: browser file attributes are not allowed")
			}
			if err := validateBrowserSFTPPath(filePath); err != nil {
				return err
			}
			if f.reading == f.writes {
				return fmt.Errorf("sftp: browser file open must be read-only or write-only")
			}
			if f.reading && flags != fxfRead || f.writes && flags&^(fxfWrite|fxfCreate|fxfTruncate|fxfExclusive) != 0 || f.writes && flags&fxfCreate == 0 || f.writes && flags&fxfTruncate == 0 {
				return fmt.Errorf("sftp: browser file open flags are not allowed")
			}
			operationID, err := browserTransferID()
			if err != nil {
				return fmt.Errorf("sftp: cannot create transfer identifier")
			}
			f.operationID = operationID
			if f.reading && !w.downloadEnabled || f.writes && !w.uploadEnabled {
				if err := w.recordBrowserTransfer(ctx, f, "intent", ""); err != nil {
					return err
				}
				denied := w.browserTransferRecord(f, "result", "failed")
				denied.Reason = "account_policy_denied"
				if err := w.recordBrowserTransferRecord(ctx, denied); err != nil {
					return err
				}
				return fmt.Errorf("sftp: browser transfer direction is disabled by account policy")
			}
			w.mu.Lock()
			if w.openHandleCountLocked() >= sftpstream.MaxOpenHandles {
				w.mu.Unlock()
				return fmt.Errorf("sftp: browser open-handle limit reached")
			}
			w.opening[id] = f
			w.mu.Unlock()
			direction := "download"
			if f.writes {
				direction = "upload"
			}
			event = fmt.Sprintf("sftp browser transfer intent id=%s direction=%s path=%s", f.operationID, direction, q(filePath))
		} else {
			mode := map[[2]bool]string{{true, false}: "reading", {false, true}: "writing", {true, true}: "reading and writing", {false, false}: "nothing"}[[2]bool{f.reading, f.writes}]
			event = fmt.Sprintf("sftp open %s for %s", q(filePath), mode)
			w.mu.Lock()
			w.opening[id] = f
			w.mu.Unlock()
		}
	case fxpWrite:
		handle := r.string()
		offset := r.uint64()
		data := r.bytes()
		if r.err != nil {
			return r.err
		}
		w.mu.Lock()
		f := w.files[handle]
		if w.browser && (f == nil || f.failed || w.handleClosingLocked(handle) || !f.writes || time.Since(f.openedAt) > sftpstream.MaxTransferDuration || offset > uint64(sftpstream.MaxFileBytes) || uint64(len(data)) > uint64(sftpstream.MaxFileBytes)-offset || int64(offset) != f.up.next) {
			w.mu.Unlock()
			return fmt.Errorf("sftp: browser upload limit, ordering or handle policy exceeded")
		}
		if w.browser {
			for _, pending := range w.pendingWrites {
				if pending.handle == handle {
					w.mu.Unlock()
					return fmt.Errorf("sftp: browser upload acknowledgement is still pending")
				}
			}
			w.pendingWrites[id] = pendingWrite{handle: handle, offset: int64(offset), data: data}
		} else if f != nil {
			f.up.add(int64(offset), data)
		}
		w.mu.Unlock()
		return nil
	case fxpRead:
		handle := r.string()
		offset := r.uint64()
		length := r.uint32()
		if r.err != nil {
			return r.err
		}
		w.mu.Lock()
		f := w.files[handle]
		if w.browser && (f == nil || f.failed || w.handleClosingLocked(handle) || !f.reading || time.Since(f.openedAt) > sftpstream.MaxTransferDuration || offset > uint64(sftpstream.MaxFileBytes) || uint64(length) == 0 || uint64(length) > uint64(sftpstream.MaxFileBytes)-offset || int64(offset) != f.down.next) {
			w.mu.Unlock()
			return fmt.Errorf("sftp: browser download limit or handle policy exceeded")
		}
		if w.browser {
			if len(w.reads) >= sftpstream.MaxPendingReads {
				w.mu.Unlock()
				return fmt.Errorf("sftp: browser pending-read limit exceeded")
			}
			for _, pending := range w.reads {
				if pending.handle == handle {
					w.mu.Unlock()
					return fmt.Errorf("sftp: browser read acknowledgement is still pending")
				}
			}
		}
		w.reads[id] = pendingRead{handle: handle, offset: int64(offset)}
		w.mu.Unlock()
		return nil
	case fxpClose:
		handle := r.string()
		if r.err != nil {
			return r.err
		}
		w.mu.Lock()
		f := w.files[handle]
		if w.browser {
			for _, pending := range w.reads {
				if pending.handle == handle {
					w.mu.Unlock()
					return fmt.Errorf("sftp: browser close has a pending read")
				}
			}
			for _, pending := range w.pendingWrites {
				if pending.handle == handle {
					w.mu.Unlock()
					return fmt.Errorf("sftp: browser close has a pending write")
				}
			}
			if f == nil {
				if _, ok := w.dirs[handle]; !ok {
					w.mu.Unlock()
					return fmt.Errorf("sftp: browser close handle is invalid")
				}
				for _, pending := range w.dirReads {
					if pending == handle {
						w.mu.Unlock()
						return fmt.Errorf("sftp: browser directory close has a pending read")
					}
				}
				w.closingDirs[id] = handle
				w.mu.Unlock()
				return nil
			}
			if f.completed {
				w.mu.Unlock()
				return fmt.Errorf("sftp: browser transfer was already completed")
			}
			w.closing[id] = handle
			w.mu.Unlock()
			return nil
		}
		w.mu.Unlock()
		if f == nil {
			return nil
		}
		w.mu.Lock()
		delete(w.files, handle)
		w.mu.Unlock()
		if f.writes || f.up.used {
			if err := recordFileEnd(ctx, w.events, fmt.Sprintf("sftp upload %s (%s)", q(f.path), f.up.summary())); err != nil {
				return err
			}
		}
		if f.down.used || (f.reading && !f.writes) {
			event = fmt.Sprintf("sftp download %s (%s)", q(f.path), f.down.summary())
		}
	case fxpOpendir:
		directory := r.string()
		if r.err != nil {
			return r.err
		}
		if w.browser {
			if err := validateBrowserSFTPPath(directory); err != nil {
				return err
			}
			w.mu.Lock()
			if w.openHandleCountLocked() >= sftpstream.MaxOpenHandles {
				w.mu.Unlock()
				return fmt.Errorf("sftp: browser open-handle limit reached")
			}
			w.openingDirs[id] = struct{}{}
			w.mu.Unlock()
		}
		return nil
	case fxpReaddir:
		handle := r.string()
		if r.err != nil {
			return r.err
		}
		if w.browser {
			w.mu.Lock()
			_, ok := w.dirs[handle]
			if ok && !w.handleClosingLocked(handle) && len(w.dirReads) < sftpstream.MaxPendingDirectoryReads {
				for _, pending := range w.dirReads {
					if pending == handle {
						ok = false
						break
					}
				}
				if ok {
					w.dirReads[id] = handle
				}
			} else if ok {
				ok = false
			}
			w.mu.Unlock()
			if !ok {
				return fmt.Errorf("sftp: browser directory handle is invalid")
			}
		}
		return nil
	case fxpSetstat:
		event = "sftp setstat " + q(r.string())
	case fxpFsetstat:
		handle := r.string()
		w.mu.Lock()
		path := handle
		if f := w.files[handle]; f != nil {
			path = f.path
		}
		w.mu.Unlock()
		event = "sftp setstat " + q(path)
	case fxpRemove:
		event = "sftp remove " + q(r.string())
	case fxpMkdir:
		event = "sftp mkdir " + q(r.string())
	case fxpRmdir:
		event = "sftp rmdir " + q(r.string())
	case fxpRename:
		from := r.string()
		event = fmt.Sprintf("sftp rename %s -> %s", q(from), q(r.string()))
	case fxpSymlink:
		a := r.string()
		event = fmt.Sprintf("sftp symlink %s %s", q(a), q(r.string()))
	case fxpExtended:
		name := r.string()
		switch name {
		case "posix-rename@openssh.com":
			from := r.string()
			event = fmt.Sprintf("sftp rename %s -> %s", q(from), q(r.string()))
		case "hardlink@openssh.com":
			from := r.string()
			event = fmt.Sprintf("sftp hardlink %s -> %s", q(from), q(r.string()))
		case "statvfs@openssh.com", "fstatvfs@openssh.com", "limits@openssh.com", "expand-path@openssh.com", "home-directory":
			return r.err // reads of metadata
		default:
			event = "sftp extended " + q(name)
		}
	default:
		if w.browser {
			return fmt.Errorf("sftp: browser operation %d is not allowed", typ)
		}
		return r.err // reads of metadata: stat, lstat, fstat, opendir, readdir, realpath, readlink
	}
	if r.err != nil {
		return r.err
	}
	if event == "" {
		return nil
	}
	var recordErr error
	switch {
	case w.browser && typ == fxpOpen:
		recordErr = w.recordBrowserTransfer(ctx, browserTransferFile, "intent", "")
	case typ == fxpClose:
		recordErr = recordFileEnd(ctx, w.events, event)
	default:
		recordErr = recordBefore(ctx, w.events, event)
	}
	if recordErr != nil {
		if w.browser && typ == fxpOpen {
			w.mu.Lock()
			delete(w.opening, id)
			w.mu.Unlock()
		}
		return recordErr
	}
	return nil
}

// targetToClient relays the target's answers, learning the handles of opened files and the
// bytes read from them.
func (w *sftpWatch) targetToClient(ctx context.Context, from io.Reader, to io.Writer) error {
	for {
		p, err := readPacket(from)
		if err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
		if w.routeInternal(p) {
			continue
		}
		if w.browser && p[4] == fxpData {
			if err := w.validateBrowserData(p); err != nil {
				return err
			}
		}
		if w.browser && p[4] == fxpStatus {
			r := &reader{b: p[5:]}
			id := r.uint32()
			statusCode := r.uint32()
			if r.err != nil {
				return r.err
			}
			w.mu.Lock()
			known := w.opening[id] != nil
			if _, ok := w.openingDirs[id]; ok {
				known = true
			}
			if _, ok := w.pendingWrites[id]; ok {
				known = true
			}
			if _, ok := w.reads[id]; ok {
				known = true
			}
			if _, ok := w.dirReads[id]; ok {
				known = true
			}
			if _, ok := w.closing[id]; ok {
				known = true
			}
			if _, ok := w.closingDirs[id]; ok {
				known = true
			}
			f := w.opening[id]
			handle := w.closing[id]
			dirHandle := w.closingDirs[id]
			file := w.files[handle]
			w.mu.Unlock()
			if !known {
				return fmt.Errorf("sftp: unexpected browser status response")
			}
			w.mu.Lock()
			if pending, ok := w.pendingWrites[id]; ok {
				delete(w.pendingWrites, id)
				if pendingFile := w.files[pending.handle]; pendingFile != nil {
					if statusCode == 0 {
						pendingFile.up.add(pending.offset, pending.data)
					} else {
						pendingFile.failed = true
					}
				}
			}
			if pendingRead, ok := w.reads[id]; ok && statusCode != 1 {
				if pendingFile := w.files[pendingRead.handle]; pendingFile != nil {
					pendingFile.failed = true
				}
			}
			// Whatever becomes of it, this is their end: finishIncomplete has nothing to add.
			for _, ended := range []*sftpFile{f, file} {
				if ended != nil {
					ended.completed = true
				}
			}
			w.mu.Unlock()
			if f != nil {
				if err := w.recordBrowserTransfer(ctx, f, "result", "failed"); err != nil {
					return err
				}
			}
			if file != nil {
				status := "complete"
				if statusCode != 0 || file.failed {
					status = "failed"
				}
				if err := w.recordBrowserTransfer(ctx, file, "result", status); err != nil {
					return err
				}
				w.mu.Lock()
				delete(w.files, handle)
				delete(w.closing, id)
				w.mu.Unlock()
			}
			if dirHandle != "" {
				w.mu.Lock()
				delete(w.dirs, dirHandle)
				delete(w.dirEntries, dirHandle)
				delete(w.closingDirs, id)
				w.mu.Unlock()
			}
		}
		// Known here before the client has it: it may ask for the next block at once. A block that then does
		// not arrive is counted all the same, in the end of an interrupted transfer.
		if err := w.answer(p); err != nil {
			return err
		}
		if _, err := to.Write(p); err != nil {
			return err
		}
	}
}

func (w *sftpWatch) validateBrowserData(packet []byte) error {
	r := &reader{b: packet[5:]}
	id := r.uint32()
	data := r.bytes()
	if r.err != nil {
		return r.err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	pr, ok := w.reads[id]
	if !ok {
		return fmt.Errorf("sftp: unexpected browser data response")
	}
	f := w.files[pr.handle]
	if f == nil || f.failed || w.handleClosingLocked(pr.handle) || !f.reading || time.Since(f.openedAt) > sftpstream.MaxTransferDuration || pr.offset != f.down.next || pr.offset > sftpstream.MaxFileBytes || int64(len(data)) > sftpstream.MaxFileBytes-pr.offset {
		return fmt.Errorf("sftp: browser download limit, ordering or handle policy exceeded")
	}
	return nil
}

func (w *sftpWatch) answer(p []byte) error {
	typ := p[4]
	if typ == fxpVersion {
		if w.browser {
			r := &reader{b: p[5:]}
			if version := r.uint32(); r.err != nil || version != 3 {
				return fmt.Errorf("sftp: target did not negotiate SFTP v3")
			}
		}
		return nil
	}
	r := &reader{b: p[5:]}
	id := r.uint32()
	w.mu.Lock()
	defer w.mu.Unlock()
	switch typ {
	case fxpHandle:
		handle := r.string()
		if w.browser && w.opening[id] == nil {
			if _, ok := w.openingDirs[id]; !ok {
				return fmt.Errorf("sftp: unexpected browser handle response")
			}
		}
		if f := w.opening[id]; f != nil {
			w.files[handle] = f
			delete(w.opening, id)
		} else if _, ok := w.openingDirs[id]; ok {
			w.dirs[handle] = struct{}{}
			w.dirEntries[handle] = 0
			delete(w.openingDirs, id)
		}
	case fxpData:
		data := r.bytes()
		if w.browser {
			if _, ok := w.reads[id]; !ok {
				return fmt.Errorf("sftp: unexpected browser data response")
			}
		}
		if pr, ok := w.reads[id]; ok {
			delete(w.reads, id)
			if f := w.files[pr.handle]; f != nil {
				if w.browser && (time.Since(f.openedAt) > sftpstream.MaxTransferDuration || pr.offset != f.down.next || pr.offset > sftpstream.MaxFileBytes || int64(len(data)) > sftpstream.MaxFileBytes-pr.offset) {
					return fmt.Errorf("sftp: browser download limit exceeded")
				}
				f.down.add(pr.offset, data)
			}
		}
	case fxpName:
		count := r.uint32()
		if w.browser {
			if _, ok := w.dirReads[id]; !ok {
				return fmt.Errorf("sftp: unexpected browser directory response")
			}
		}
		if handle, ok := w.dirReads[id]; ok {
			delete(w.dirReads, id)
			if w.browser {
				w.dirEntries[handle] += int(count)
				if w.dirEntries[handle] > sftpstream.MaxDirectoryEntries {
					return fmt.Errorf("sftp: browser directory entry limit exceeded")
				}
			}
		}
	case fxpStatus:
		delete(w.opening, id) // an open that failed
		delete(w.openingDirs, id)
		delete(w.closing, id)
		delete(w.closingDirs, id)
		delete(w.reads, id) // a read at the end of the file
		delete(w.dirReads, id)
	default:
		if w.browser {
			return fmt.Errorf("sftp: unexpected browser response type %d", typ)
		}
	}
	return r.err
}
