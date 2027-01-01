package internal

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"iter"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/openbastion/openbastion/pkg/agentlink/hostevents"
)

// macOS shows its log to administrators only. A helper that runs as root has it read by log, the program of
// the system, and gives what that writes, unread, to a writer with the account of the agent, which puts the
// lines of sshd and sudo here. So no text of the log is ever read by root (ADR-0251).
//
// A file is named by the place of its first byte among all that was ever written: that place is the number
// of an entry. The oldest files go.
const (
	maxSegment  = 1 << 20
	maxSegments = 64
	// beat is how often the helper says that it lives; a stop longer than gap is said to be a loss.
	beat = 10 * time.Second
	gap  = time.Minute
	// maxUnproven bounds, by the minute, the lines of a program that a user ran: only their number counts.
	maxUnproven = 60

	aliveFile = "alive"
)

// spoolLine is one line of the log, or a time of which there is none.
type spoolLine struct {
	At      time.Time `json:"at"`
	UID     int64     `json:"uid"`
	Program string    `json:"program,omitempty"`
	Message string    `json:"message,omitempty"`
	Dropped int       `json:"dropped,omitempty"` // the system says it dropped that many
	Since   time.Time `json:"since,omitzero"`    // nothing was read from then to At
}

// segments gives the places the files of dir begin at, in their order.
func segments(dir string) ([]int64, error) {
	files, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []int64
	for _, f := range files {
		if name, is := strings.CutSuffix(f.Name(), ".log"); is {
			if n, err := strconv.ParseInt(name, 10, 64); err == nil {
				out = append(out, n)
			}
		}
	}
	slices.Sort(out)
	return out, nil
}

func segment(dir string, at int64) string { return filepath.Join(dir, fmt.Sprintf("%016d.log", at)) }

// spoolLog is what the helper wrote, as a log of numbered entries.
func spoolLog(dir string) numbered {
	return numbered{name: "log",
		bounds: func(context.Context) (bounds, error) {
			at, err := segments(dir)
			if err != nil || len(at) == 0 {
				return bounds{}, errors.Join(err, errors.New("the helper that reads the log of this host wrote nothing"))
			}
			if info, err := os.Stat(filepath.Join(dir, aliveFile)); err != nil || time.Since(info.ModTime()) > gap {
				return bounds{}, errors.Join(err, errors.New("the helper that reads the log of this host does not work any more"))
			}
			last := at[len(at)-1]
			text, err := os.ReadFile(segment(dir, last))
			if err != nil {
				return bounds{}, err
			}
			return bounds{from: at[0], last: last + int64(bytes.LastIndexByte(text, '\n')+1), state: holds}, nil
		},
		after: func(ctx context.Context, number int64) iter.Seq2[item, error] {
			return func(yield func(item, error) bool) {
				at, err := segments(dir)
				if err != nil {
					yield(item{}, err)
					return
				}
				for i, first := range at {
					if i+1 < len(at) && at[i+1] <= number {
						continue
					}
					text, err := os.ReadFile(segment(dir, first))
					if errors.Is(err, os.ErrNotExist) { // gone since: the next look says so
						return
					}
					if err != nil {
						yield(item{}, err)
						return
					}
					place := first
					for line := range bytes.Lines(text) {
						if line[len(line)-1] != '\n' { // still being written
							break
						}
						if place += int64(len(line)); place <= number {
							continue
						}
						if !yield(item{place, readSpool(line)}, nil) {
							return
						}
					}
				}
			}
		}}
}

func readSpool(line []byte) entry {
	var l spoolLine
	if json.Unmarshal(line, &l) != nil {
		return entry{At: time.Now().UTC(), Fact: &hostevents.Event{Program: "log"}}
	}
	if !l.Since.IsZero() {
		return entry{At: l.At, As: oneEvent, Fact: &hostevents.Event{Kind: hostevents.KindLost, Reason: hostevents.LostReader, At: l.Since}}
	}
	return entry{At: l.At, Dropped: l.Dropped, Identifier: path.Base(l.Program), Program: l.Program, UID: strconv.FormatInt(l.UID, 10), Message: l.Message}
}

// spool writes the files.
type spool struct {
	dir   string
	first int64 // where the file being written begins
	size  int64
	file  *os.File
	last  time.Time // the date of its last line
	alive time.Time // when the helper last lived, before

	minute   time.Time
	unproven int
}

func openSpool(dir string) (*spool, error) {
	s := &spool{dir: dir}
	at, err := segments(dir)
	if err != nil {
		return nil, err
	}
	if info, err := os.Stat(filepath.Join(dir, aliveFile)); err == nil {
		s.alive = info.ModTime()
	}
	if len(at) > 0 {
		s.first = at[len(at)-1]
		text, err := os.ReadFile(segment(dir, s.first))
		if err != nil {
			return nil, err
		}
		for line := range bytes.Lines(text) {
			var l spoolLine
			if json.Unmarshal(line, &l) == nil && l.At.After(s.last) {
				s.last = l.At
			}
		}
		if s.size = int64(len(text)); s.size > 0 && text[s.size-1] != '\n' { // it was stopped as it wrote
			if err := os.Truncate(segment(dir, s.first), int64(bytes.LastIndexByte(text, '\n')+1)); err != nil {
				return nil, err
			}
			s.size = int64(bytes.LastIndexByte(text, '\n') + 1)
		}
	}
	return s, s.open()
}

func (s *spool) open() (err error) {
	s.file, err = os.OpenFile(segment(s.dir, s.first), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o640)
	return err
}

func (s *spool) write(l spoolLine) error {
	if l.Program != "" && l.UID != 0 {
		if minute := l.At.Truncate(time.Minute); !minute.Equal(s.minute) {
			s.minute, s.unproven = minute, 0
		}
		if s.unproven++; s.unproven > maxUnproven {
			return nil
		}
	}
	text, err := json.Marshal(l)
	if err != nil {
		return err
	}
	if s.size >= maxSegment {
		if err := s.file.Close(); err != nil {
			return err
		}
		s.first, s.size = s.first+s.size, 0
		if err := s.open(); err != nil {
			return err
		}
		at, err := segments(s.dir)
		if err != nil {
			return err
		}
		for _, old := range at[:max(0, len(at)-maxSegments)] {
			if err := os.Remove(segment(s.dir, old)); err != nil {
				return err
			}
		}
	}
	n, err := s.file.Write(append(text, '\n'))
	s.size += int64(n)
	if l.At.After(s.last) {
		s.last = l.At
	}
	return err
}

func (s *spool) beat() error {
	path := filepath.Join(s.dir, aliveFile)
	now := time.Now()
	if err := os.Chtimes(path, now, now); !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return os.WriteFile(path, nil, 0o640)
}

// LogProgram is the only program the helper runs, by this path and with fixed arguments.
const LogProgram = "/usr/bin/log"

// What is asked of it: the lines these two write themselves, not those of the libraries they call.
const logPredicate = `(process BEGINSWITH "sshd" AND sender BEGINSWITH "sshd") OR (process == "sudo" AND sender == "sudo")`

// PassSystemLog is the privileged helper: it starts log, and writer as the owner of dir, and ties them. It
// works until ctx ends, or one of them does.
func PassSystemLog(ctx context.Context, program, dir string, writer func(context.Context) *exec.Cmd, said io.Writer) error {
	ctx, stop := context.WithCancel(ctx)
	var all sync.WaitGroup
	var files [6]*os.File
	defer func() {
		stop() // first: a writer that saw its files end would believe it has read all
		all.Wait()
		for _, f := range files {
			_ = f.Close()
		}
	}()
	logs := func(out *os.File, arguments ...string) *exec.Cmd {
		cmd := exec.CommandContext(ctx, program, append(arguments, "--style", "ndjson", "--predicate", logPredicate)...)
		cmd.Env, cmd.Stdout, cmd.Stderr = []string{"LC_ALL=C", "TZ=UTC"}, out, said
		return cmd
	}
	for i := 0; i < len(files); i += 2 {
		var err error
		if files[i], files[i+1], err = os.Pipe(); err != nil {
			return err
		}
	}
	follows, following, held, holding, asked, ask := files[0], files[1], files[2], files[3], files[4], files[5]
	alive, err := os.Stat(filepath.Join(dir, aliveFile))
	first := errors.Is(err, os.ErrNotExist)
	if err != nil && !first {
		return err
	}

	w := writer(ctx)
	w.Stdin, w.ExtraFiles, w.Stdout, w.Stderr = follows, []*os.File{held, ask}, said, said
	if err := asOwner(w, dir); err != nil {
		return err
	}
	stream := logs(following, "stream", "--level", "info")
	ended := make(chan error, 3)
	for _, cmd := range []*exec.Cmd{stream, w} {
		if err := cmd.Start(); err != nil {
			return err
		}
		all.Go(func() { ended <- fmt.Errorf("%s ended: %w", filepath.Base(cmd.Path), cmp.Or(cmd.Wait(), io.EOF)) })
	}
	for _, theirs := range []*os.File{follows, following, held, ask} {
		_ = theirs.Close()
	}
	all.Go(func() {
		if n, _ := asked.Read(make([]byte, 1)); n == 0 || first {
			return
		}
		from := strconv.FormatInt(alive.ModTime().Add(-beat).Unix(), 10)
		if err := logs(holding, "show", "--start", "@"+from, "--info").Run(); err != nil {
			ended <- fmt.Errorf("what the log holds cannot be read: %w", err)
			return
		}
		_ = holding.Close() // only now is it known to be whole
	})
	err = <-ended
	return cmp.Or(ctx.Err(), err)
}

// WriteSpool is the writer that PassSystemLog starts: it reads the log as it is written, then asks for what it
// held before, and reads it.
func WriteSpool(ctx context.Context, dir string) error {
	return writeSystemLog(ctx, dir, func(what string) (io.ReadCloser, error) {
		if what == "stream" {
			return os.Stdin, nil
		}
		ask := os.NewFile(4, "ask")
		_, err := ask.Write([]byte{1})
		return os.NewFile(3, "held"), errors.Join(err, ask.Close())
	})
}

// writeSystemLog follows the log as it is written. Before, it looks in it for what was written since the
// helper last lived: macOS keeps the lines of sshd in memory only, and a part may be gone.
func writeSystemLog(ctx context.Context, dir string, run func(what string) (io.ReadCloser, error)) error {
	s, err := openSpool(dir)
	if err != nil {
		return err
	}
	defer s.file.Close()
	stream, err := run("stream")
	if err != nil {
		return err
	}
	lines, failed := make(chan logLine, 10000), make(chan error, 1)
	began := make(chan struct{})
	go func() { failed <- readLog(stream, began, func(l logLine) { lines <- l }) }()
	select { // what it says first: from there on, nothing is missed
	case <-began:
	case err := <-failed:
		return errors.Join(errors.New("the log cannot be followed"), err)
	case <-ctx.Done():
		return ctx.Err()
	}

	now := time.Now().UTC()
	already := map[string]bool{}
	if !s.alive.IsZero() {
		before := s.last // before the line that follows, which has the date of now
		if now.Sub(s.alive) > gap {
			if err := s.write(spoolLine{Since: s.alive.UTC(), At: now}); err != nil {
				return err
			}
		}
		show, err := run("show")
		if err != nil {
			return err
		}
		err = readLog(show, nil, func(l logLine) {
			already[l.same] = true
			if err == nil && l.At.After(before) {
				err = s.write(l.spoolLine)
			}
		})
		if err = errors.Join(err, show.Close()); err != nil {
			return err
		}
	}
	if err := s.beat(); err != nil {
		return err
	}
	tick := time.NewTicker(beat)
	defer tick.Stop()
	for {
		select {
		case l := <-lines:
			if already[l.same] {
				continue
			}
			if err := s.write(l.spoolLine); err != nil {
				return err
			}
		case <-tick.C:
			if err := s.beat(); err != nil {
				return err
			}
		case err := <-failed:
			return errors.Join(errors.New("the log of this host ended"), err)
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

type logLine struct {
	spoolLine
	same string // tells it among all
}

// readLog reads what log writes, one JSON object per line after a first one that says what it looks for.
func readLog(r io.Reader, began chan<- struct{}, use func(logLine)) error {
	lines := bufio.NewScanner(r)
	lines.Buffer(make([]byte, 64<<10), 4<<20)
	for lines.Scan() {
		if began != nil {
			close(began)
			began = nil
		}
		var in struct {
			Type      string `json:"eventType"`
			Timestamp string `json:"timestamp"`
			Mach      int64  `json:"machTimestamp"`
			Thread    int64  `json:"threadID"`
			UID       int64  `json:"userID"`
			Program   string `json:"processImagePath"`
			Sender    string `json:"senderImagePath"`
			Message   string `json:"eventMessage"`
			Loss      struct {
				Count int `json:"count"`
			} `json:"lossCount"`
		}
		if json.Unmarshal(lines.Bytes(), &in) != nil {
			continue
		}
		at, err := time.Parse("2006-01-02 15:04:05.000000-0700", in.Timestamp)
		if err != nil {
			at = time.Now()
		}
		l := logLine{spoolLine{At: at.UTC()}, fmt.Sprintf("%d %d %s", in.Mach, in.Thread, in.Message)}
		switch {
		case in.Type == "lossEvent":
			l.Dropped = max(1, in.Loss.Count)
		case in.Type == "logEvent" && in.Program == in.Sender && (path.Base(in.Program) != "sudo" || strings.Contains(in.Message, " : ")): // it also says that it reads its file
			l.UID, l.Program, l.Message = in.UID, in.Program, in.Message
		default:
			continue
		}
		use(l)
	}
	return lines.Err()
}
