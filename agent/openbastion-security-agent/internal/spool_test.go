package internal

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/agentlink/hostevents"
)

// macLine is a line as log of macOS 15 writes it, with what is read of it.
func macLine(at time.Time, uid int, program, message string, n int) string {
	text, _ := json.Marshal(map[string]any{"eventType": "logEvent", "userID": uid, "threadID": n, "machTimestamp": n, "processImagePath": program,
		"senderImagePath": program, "timestamp": at.Format("2006-01-02 15:04:05.000000-0700"), "eventMessage": message, "messageType": "Info", "subsystem": ""})
	return string(text) + "\n"
}

const macFirst = "Filtering the log data using \"process == \"sudo\"\"\n"

// macLog is the log of a Mac: what it still holds, and what it writes from now on.
type macLog struct {
	held  string
	out   *io.PipeReader
	in    *io.PipeWriter
	asked bool // for what it holds
}

func (m *macLog) run(what string) (io.ReadCloser, error) {
	if what == "stream" {
		go func() { _, _ = io.WriteString(m.in, macFirst) }()
		return m.out, nil
	}
	m.asked = true
	return io.NopCloser(strings.NewReader(macFirst + m.held)), nil
}

func TestSpool_TheLogOfMacOSReachesTheAgent(t *testing.T) {
	dir := t.TempDir()
	const sshd, sudo = "/usr/libexec/sshd-session", "/usr/bin/sudo"
	begin := time.Now().UTC().Add(-10 * time.Second).Truncate(time.Microsecond)
	helper := func(m *macLog) (stop func()) {
		m.out, m.in = io.Pipe()
		ctx, cancel := context.WithCancel(t.Context())
		done := make(chan error, 1)
		go func() { done <- writeSystemLog(ctx, dir, m.run) }()
		until(t, func() bool { _, err := os.Stat(filepath.Join(dir, aliveFile)); return err == nil })
		return func() {
			cancel()
			if err := <-done; !errors.Is(err, context.Canceled) {
				t.Error(err)
			}
			_ = m.in.Close()
		}
	}
	written := func(part string) {
		t.Helper()
		until(t, func() bool {
			all := ""
			files, _ := filepath.Glob(dir + "/*.log")
			for _, f := range files {
				text, _ := os.ReadFile(f)
				all += string(text)
			}
			return strings.Contains(all, part)
		})
	}
	first := &macLog{}
	stop := helper(first)
	w := &world{now: begin}
	a := w.agent(t.TempDir())
	a.journal = merged(func() time.Time { return w.now }, 0, spoolLog(dir))
	a.names = names{byUID: func(string) (string, bool) { return "alice", true }, exists: func(string) bool { return true }}
	_, _ = io.WriteString(first.in, macLine(begin, 0, sshd, "Connection closed by 127.0.0.1 port 1", 1))
	written("port 1\"")
	if err := a.begin(t.Context()); err != nil {
		t.Fatal(err)
	}
	say := func(n int, uid int, program, message string) string {
		return macLine(begin.Add(time.Duration(n)*time.Millisecond), uid, program, message, n)
	}
	// What is not theirs, and what sudo says of its work.
	_, _ = io.WriteString(first.in, `{"eventType":"activityCreateEvent","processImagePath":"/usr/bin/sudo"}`+"\nnonsense\n"+
		strings.Replace(say(2, 0, sshd, "send failed: Invalid argument"), `"senderImagePath":"`+sshd, `"senderImagePath":"/usr/lib/x`, 1)+
		say(3, 0, sudo, "Reading config")+
		say(4, 0, sshd, "Accepted publickey for alice from 192.0.2.7 port 49162 ssh2: ED25519 SHA256:ri6LIYxWw06jZIacwunnfVnlvcoQwJtN0247+wGEmoU")+
		say(5, 501, sshd, "Accepted password for root from 192.0.2.8 port 2 ssh2")+
		say(6, 501, "/Users/alice/sshd", "Accepted password for root from 192.0.2.8 port 2 ssh2")+
		say(7, 0, sudo, "   alice : command not allowed ; TTY=ttys000 ; PWD=/private/tmp ; USER=root ; COMMAND=/bin/ls secret"))
	written("COMMAND")
	stop()

	// It did not run while this came, which it finds, but for what the log no longer holds.
	old := time.Now().Add(-3 * time.Minute)
	if err := os.Chtimes(filepath.Join(dir, aliveFile), old, old); err != nil {
		t.Fatal(err)
	}
	if err := a.journal(t.Context(), a.at.Mark, func(entry) bool { return true }); err == nil {
		t.Error("a helper that stopped is not seen")
	}
	held := say(4, 0, sshd, "Accepted publickey for alice from 192.0.2.7 port 49162 ssh2: ED25519 SHA256:ri6LIYxWw06jZIacwunnfVnlvcoQwJtN0247+wGEmoU") +
		say(8, 0, sshd, "Accepted password for bob from 192.0.2.9 port 3 ssh2")
	second := &macLog{held: held}
	// A line cut by the stop.
	files, _ := filepath.Glob(dir + "/*.log")
	f, _ := os.OpenFile(files[0], os.O_APPEND|os.O_WRONLY, 0)
	_, _ = f.WriteString(`{"at":"2027`)
	_ = f.Close()
	stop = helper(second)
	written("bob")
	if first.asked || !second.asked {
		t.Error("what the log held is asked for at the first start, or not at the next")
	}
	// The stream says again what was found.
	_, _ = io.WriteString(second.in, say(8, 0, sshd, "Accepted password for bob from 192.0.2.9 port 3 ssh2")+say(9, 0, sshd, "Accepted password for carol from 192.0.2.9 port 4 ssh2"))
	written("carol")
	stop()
	w.now = time.Now().Add(time.Hour)
	run(t, a)
	var got []string
	for _, e := range w.events {
		if got = append(got, said(e)); e.Kind == hostevents.KindLost && (!e.At.Equal(old.UTC().Truncate(time.Nanosecond)) || !e.Until.After(e.At)) {
			t.Errorf("lost from %s to %s", e.At, e.Until)
		}
	}
	// Said when its minute ends, which may be anywhere among the others.
	counted := slices.Index(got, "collection.unverified sshd x2")
	if counted < 0 {
		t.Fatalf("%q", got)
	}
	want(t, "events", slices.Delete(got, counted, counted+1), hostevents.KindStarted, "ssh.login alice publickey 192.0.2.7", "sudo.command alice root /bin/ls", "collection.lost reader_stopped",
		"ssh.login bob password 192.0.2.9", "ssh.login carol password 192.0.2.9")
}

func until(t *testing.T, done func() bool) {
	t.Helper()
	for range 500 {
		if done() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("it does not come")
}

// Its directory never holds more than it may, and an agent that is late is told what it lost.
func TestSpool_IsBounded(t *testing.T) {
	dir := t.TempDir()
	s, err := openSpool(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.file.Close() })
	if err := s.beat(); err != nil {
		t.Fatal(err)
	}
	long, n := strings.Repeat("x", 4000), 0
	for ; n < (maxSegments+2)*maxSegment/4000; n++ {
		if err := s.write(spoolLine{At: start.Add(time.Duration(n) * time.Millisecond), Program: "/usr/sbin/sshd", Message: long}); err != nil {
			t.Fatal(err)
		}
	}
	files, _ := filepath.Glob(dir + "/*.log")
	if len(files) != maxSegments {
		t.Errorf("%d files", len(files))
	}
	read, erased, last := 0, false, ""
	j := merged(time.Now, 0, spoolLog(dir))
	if err := j(t.Context(), "log=1", func(e entry) bool {
		erased = erased || read == 0 && e.Cursor != "log=1"
		if !e.Passed {
			read++
		}
		last = e.Cursor
		return true
	}); err != nil || !erased || read < 60*maxSegment/4100 || read >= n {
		t.Errorf("%v: %d of %d read, erased %t", err, read, n, erased)
	}
	again := 0
	if err := j(t.Context(), last, func(e entry) bool { again++; return e.Passed }); err != nil || again != 1 {
		t.Errorf("%v: %d entries after the last", err, again)
	}

	// A user who runs the same program writes as much as they want: it does not push the rest out.
	before := s.first + s.size
	for range 1000 {
		if err := s.write(spoolLine{At: start, UID: 501, Program: "/usr/sbin/sshd", Message: "x"}); err != nil {
			t.Fatal(err)
		}
	}
	if grew := s.first + s.size - before; grew > 100*maxUnproven {
		t.Errorf("%d bytes", grew)
	}
}

func TestReadDirectory(t *testing.T) {
	accounts, groups := readDirectory([]byte(`NFSHomeDirectory: /Users/alice
PrimaryGroupID: 20
RecordName: alice
UniqueID: 502
-
NFSHomeDirectory: /var/empty
PrimaryGroupID: -2
RecordName: nobody
UniqueID: -2
-
NFSHomeDirectory: /var/root /private/var/root
PrimaryGroupID: 0
RecordName:
 root
 BUILTIN\Local System
UniqueID: 0
-
RecordName: no number
`), []byte(`GroupMembership: root alice
PrimaryGroupID: 80
RecordName:
 admin
 BUILTIN\Administrators
-
PrimaryGroupID: 20
RecordName: staff
-
`))
	if got, want := fmt.Sprintf("%q %q", accounts, groups), `[{"alice" "502" "20" "/Users/alice"} {"nobody" "4294967294" "-2" "/var/empty"} {"root" "0" "0" "/var/root"}]`+
		` [{"admin" "80" ["root" "alice"]} {"staff" "20" [""]}]`; got != want {
		t.Errorf("\n got %s\nwant %s", got, want)
	}
}
