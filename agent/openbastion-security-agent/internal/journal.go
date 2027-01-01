package internal

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/openbastion/openbastion/pkg/agentlink/hostevents"
)

// journalctl is the only program this agent runs, by this path and with these arguments.
const journalctl = "/usr/bin/journalctl"

// entry is one entry of the journal. What begins with _ is journald's word; the rest is the sender's.
type entry struct {
	Cursor     string
	At         time.Time
	Identifier string // what the sender says it is
	Message    string
	UID        string // _UID
	Program    string // _EXE, empty when the sender was already ending
	Ending     string // its name, _COMM, if that is so and it had the capabilities of root
	Dropped    int    // journald says it dropped that many lines of a service

	// What follows is for the other systems.
	System bool              // Windows says that its own account wrote this line
	Fact   *hostevents.Event // it gave facts, not a line, which come to As
	As     meaning
	Passed bool // nothing to read: only a place to go on from
}

// journal reads the system's journal from an entry, that one included: each entry goes to use until it
// says no. Without a cursor it gives the last entry only.
type journal func(ctx context.Context, cursor string, use func(entry) bool) error

// systemJournal is the journal of this host.
func systemJournal(ctx context.Context, cursor string, use func(entry) bool) error {
	arguments := []string{"--quiet", "--no-pager", "--output=json", "--output-fields=MESSAGE,MESSAGE_ID,N_DROPPED,SYSLOG_IDENTIFIER,_CAP_EFFECTIVE,_COMM,_EXE,_TRANSPORT,_UID"}
	if cursor == "" {
		arguments = append(arguments, "--lines=1")
	} else {
		arguments = append(arguments, "--cursor="+cursor)
	}
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	cmd := exec.CommandContext(ctx, journalctl, arguments...)
	cmd.Env = []string{"LC_ALL=C"} // nothing of this process's own
	var problem bytes.Buffer
	cmd.Stderr = &limited{&problem, 1 << 10}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	enough, err := readEntries(out, use)
	if enough || err != nil {
		stop() // it is waiting to write the rest
		_ = cmd.Wait()
		return err
	}
	if err := cmd.Wait(); err != nil {
		return fmt.Errorf("journalctl: %w: %s", err, bytes.TrimSpace(problem.Bytes()))
	}
	return nil
}

// readEntries gives what journalctl writes, one JSON object per line. enough: use asked for no more.
func readEntries(r io.Reader, use func(entry) bool) (enough bool, err error) {
	lines := bufio.NewScanner(r)
	lines.Buffer(make([]byte, 64<<10), 4<<20) // journalctl leaves out a field over 4 KiB
	for lines.Scan() {
		e, err := parseEntry(lines.Bytes())
		if err != nil {
			return false, err
		}
		if !use(e) {
			return true, nil
		}
	}
	return false, lines.Err()
}

var errEntry = errors.New("journalctl wrote something else than an entry")

func parseEntry(line []byte) (entry, error) {
	var in struct {
		Cursor     string          `json:"__CURSOR"`
		At         string          `json:"__REALTIME_TIMESTAMP"`
		Identifier json.RawMessage `json:"SYSLOG_IDENTIFIER"`
		Message    json.RawMessage `json:"MESSAGE"`
		MessageID  json.RawMessage `json:"MESSAGE_ID"`
		Dropped    json.RawMessage `json:"N_DROPPED"`
		UID        json.RawMessage `json:"_UID"`
		Program    json.RawMessage `json:"_EXE"`
		Command    json.RawMessage `json:"_COMM"`
		Capable    json.RawMessage `json:"_CAP_EFFECTIVE"`
		Transport  json.RawMessage `json:"_TRANSPORT"`
	}
	if err := json.Unmarshal(line, &in); err != nil || in.Cursor == "" {
		return entry{}, errEntry
	}
	at, err := strconv.ParseInt(in.At, 10, 64)
	if err != nil {
		return entry{}, errEntry
	}
	e := entry{Cursor: in.Cursor, At: time.UnixMicro(at).UTC(), Identifier: text(in.Identifier), Message: text(in.Message), UID: text(in.UID), Program: text(in.Program)}
	if e.Program == "" && strings.Trim(text(in.Capable), "0") != "" {
		e.Ending = text(in.Command)
	}
	// Only journald itself writes with that transport: anybody can send its MESSAGE_ID.
	if text(in.Transport) == "driver" && text(in.MessageID) == "a596d6fe7bfa4994828e72309e95d61e" {
		e.Dropped, _ = strconv.Atoi(text(in.Dropped))
	}
	return e, nil
}

// text is a field sent once, as a text. A sender may send one several times, or bytes that are no text:
// the first of them, and "" for the others.
func text(raw json.RawMessage) string {
	var one string
	if json.Unmarshal(raw, &one) == nil {
		return one
	}
	var several []json.RawMessage
	if json.Unmarshal(raw, &several) == nil && len(several) > 0 && json.Unmarshal(several[0], &one) == nil {
		return one
	}
	return ""
}

// limited keeps the beginning of what is written to it.
type limited struct {
	buffer *bytes.Buffer
	left   int
}

func (l *limited) Write(p []byte) (int, error) {
	n := min(len(p), l.left)
	l.buffer.Write(p[:n])
	l.left -= n
	return len(p), nil
}
