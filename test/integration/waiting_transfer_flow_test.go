package integration_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

const transferWaits = "this transfer waits for its recording"

// transferClient is an SSH connection of its own with one channel, whose standard error is kept.
type transferClient struct {
	ssh.Channel
	conn  *ssh.Client
	mu    sync.Mutex
	said  bytes.Buffer
	ended chan int // the exit status; -1 without one
}

func (c *transferClient) stderr() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.said.String()
}

// openTransfer asks for the sftp subsystem, or for a command.
func openTransfer(t *testing.T, endpoint, ticket, command string) *transferClient {
	t.Helper()
	conn, err := ssh.Dial("tcp", endpoint, &ssh.ClientConfig{User: "operator", Auth: []ssh.AuthMethod{ssh.Password(ticket)}, HostKeyCallback: ssh.InsecureIgnoreHostKey(), Timeout: 10 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	channel, requests, err := conn.OpenChannel("session", nil)
	if err != nil {
		t.Fatal(err)
	}
	c := &transferClient{Channel: channel, conn: conn, ended: make(chan int, 1)}
	told := make(chan struct{})
	go func() {
		defer close(told)
		buffer := make([]byte, 1024)
		for {
			n, err := channel.Stderr().Read(buffer)
			c.mu.Lock()
			c.said.Write(buffer[:n])
			c.mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	go func() {
		status := -1
		for r := range requests {
			if r.Type == "exit-status" {
				status = int(binary.BigEndian.Uint32(r.Payload))
			}
		}
		<-told
		c.ended <- status
	}()
	kind, what := "exec", command
	if command == "" {
		kind, what = "subsystem", "sftp"
	}
	if ok, err := channel.SendRequest(kind, true, ssh.Marshal(struct{ Name string }{what})); err != nil || !ok {
		t.Fatalf("%s %s: %v %v", kind, what, ok, err)
	}
	return c
}

func (c *transferClient) sftp(t *testing.T) *sftp.Client {
	t.Helper()
	f, err := sftp.NewClientPipe(c, c)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// ADR-0246 on real processes over mutual TLS and PostgreSQL, with the real clients: a transfer waits for the
// Audit Service and goes on by itself; what waits never reaches the target once the client left, the session
// is over, or 30 seconds went by.
func TestPostgresFlow_ATransferWaitsForTheAuditInsteadOfEndingItsSession(t *testing.T) {
	for _, tool := range []string{"sftp", "scp", "rsync"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not installed", tool)
		}
	}
	const account = "acc_waiting_transfer"
	remote, work := t.TempDir(), t.TempDir()
	rig := startWaitingRig(t, "waiting_transfer", 20990, startTransferTarget(t, "root", waitingTargetSecret), account)

	const files = 150
	tree := filepath.Join(work, "tree")
	name := func(i int) string { return fmt.Sprintf("f%03d", i) }
	content := func(i int) string { return strings.Repeat(name(i), 700) }
	write := func(path, text string) string {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	for i := range files {
		write(filepath.Join(tree, name(i)), content(i))
	}
	intact := func(dir string) (n int) {
		for i := range files {
			if got, _ := os.ReadFile(filepath.Join(dir, name(i))); string(got) == content(i) {
				n++
			}
		}
		return
	}
	exists := func(path string) bool { _, err := os.Lstat(path); return err == nil }

	t.Run("the Audit Service restarts during transfers", func(t *testing.T) {
		options := []string{"-o", "StrictHostKeyChecking=no", "-o", "UserKnownHostsFile=/dev/null", "-o", "PreferredAuthentications=password",
			"-o", "PubkeyAuthentication=no", "-o", "LogLevel=ERROR"}
		const port, to = "20999", "operator@127.0.0.1:"
		dir := func(name string) string {
			d := filepath.Join(remote, name)
			if err := os.MkdirAll(d, 0o700); err != nil {
				t.Fatal(err)
			}
			return d
		}
		var puts strings.Builder
		for i := range files {
			fmt.Fprintf(&puts, "put %s/%s %s/%s\n", tree, name(i), dir("sftp"), name(i))
		}
		back := filepath.Join(work, "back")
		type transfer struct {
			tool, stdin, dir string
			args             []string
			entries          int // an event said twice would add one
		}
		transfers := map[string]transfer{
			"sftp":              {"sftp", puts.String() + "bye\n", dir("sftp"), append(options[:len(options):len(options)], "-P", port, "operator@127.0.0.1"), 2 * files},
			"scp -O, upload":    {"scp", "", dir("up") + "/tree", append(options[:len(options):len(options)], "-O", "-r", "-P", port, tree, to+dir("up")), 2 + 2*files},
			"scp -O, download":  {"scp", "", back, append(options[:len(options):len(options)], "-O", "-r", "-P", port, to+tree, back), 2 + 2*files},
			"rsync, on its end": {"rsync", "", dir("rsync"), []string{"-e", "ssh -p " + port + " " + strings.Join(options, " "), "--bwlimit=150", "-a", tree + "/", to + dir("rsync") + "/"}, 2},
		}
		// A client that sent all it had, and still waits for the answer, did not leave.
		half := write(filepath.Join(remote, "half-closed"), "x")
		_, endpoint, ticket := rig.open(account)
		halfClosed := openTransfer(t, endpoint, ticket, "")
		halfSFTP := halfClosed.sftp(t)

		var running sync.WaitGroup
		for what, tr := range transfers {
			session, _, ticket := rig.open(account)
			running.Go(func() {
				ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
				defer cancel()
				out, err := withTicketContext(ctx, t, ticket, tr.stdin, tr.tool, tr.args...)
				entries, unconfirmed := rig.recorded(session)
				if err != nil || intact(tr.dir) != files || entries != tr.entries || unconfirmed != 0 {
					t.Errorf("%s: %v, %d of %d files, %d entries for %d events, %d unconfirmed\n%.600s", what, err, intact(tr.dir), files, entries, tr.entries, unconfirmed, out)
				}
				if !strings.Contains(out, transferWaits) {
					t.Errorf("%s: the client was not told", what)
				}
			})
		}
		time.Sleep(time.Second)
		stopService(t, rig.audit.runningService)
		go func() { _ = halfSFTP.Remove(half) }()
		time.Sleep(700 * time.Millisecond)
		_ = halfClosed.CloseWrite()
		time.Sleep(3300 * time.Millisecond)
		if !exists(half) {
			t.Error("the file was removed before that was recorded")
		}
		rig.audit = rig.startAudit()
		running.Wait()
		waitUntil(t, 10*time.Second, "the file to be removed", func() bool { return !exists(half) })
	})

	t.Run("the answer is lost after the event was recorded", func(t *testing.T) {
		session, endpoint, ticket := rig.open(account)
		client := openTransfer(t, endpoint, ticket, "").sftp(t)
		rig.toRecorder.loseNextAnswer()
		if err := client.Mkdir(filepath.Join(remote, "once")); err != nil { // twice would fail
			t.Error(err)
		}
		if n, unconfirmed := rig.recorded(session); n != 1 || unconfirmed != 0 || rig.toRecorder.answersLost() != 1 {
			t.Errorf("%d entries, %d unconfirmed, %d answers lost", n, unconfirmed, rig.toRecorder.answersLost())
		}
	})

	t.Run("a client that leaves, a session that is over, and an absence that lasts", func(t *testing.T) {
		victim := func(name string) string { return write(filepath.Join(remote, "victims", name), "precious") }
		kept := map[string]string{}
		type waiting struct {
			session string
			*transferClient
		}
		clients := map[string]waiting{}
		start := func(what, command string) *transferClient {
			session, endpoint, ticket := rig.open(account)
			clients[what] = waiting{session, openTransfer(t, endpoint, ticket, command)}
			return clients[what].transferClient
		}
		requests := map[string]func(){}
		for what, ask := range map[string]func(f *sftp.Client, path string){
			"remove, leaves":        func(f *sftp.Client, path string) { _ = f.Remove(path) },
			"rename, leaves":        func(f *sftp.Client, path string) { _ = f.Rename(path, path+".moved") },
			"open to write, leaves": func(f *sftp.Client, path string) { _, _ = f.Create(path) }, // truncates
			"remove, revoked":       func(f *sftp.Client, path string) { _ = f.Remove(path) },
			"remove, over 30 s":     func(f *sftp.Client, path string) { _ = f.Remove(path) },
			"several ahead, leaves": func(f *sftp.Client, path string) { _ = f.Remove(path) },
		} {
			path := victim(strings.ReplaceAll(what, " ", "-"))
			kept[what] = path
			f := start(what, "").sftp(t)
			requests[what] = func() { go ask(f, path) }
			if what == "several ahead, leaves" {
				for i := range 5 {
					more := victim(fmt.Sprintf("ahead-%d", i))
					kept[fmt.Sprintf("ahead %d", i)] = more
					first := requests[what]
					requests[what] = func() { first(); time.Sleep(20 * time.Millisecond); go func() { _ = f.Remove(more) }() }
				}
			}
		}
		// The old scp, byte by byte: its target is ready before the absence begins.
		ready := func(c *transferClient) {
			t.Helper()
			if _, err := io.ReadFull(c, make([]byte, 1)); err != nil {
				t.Fatal(err)
			}
		}
		upload := filepath.Join(remote, "victims", "uploaded")
		up := start("scp -t, leaves", "scp -t "+upload)
		ready(up)
		requests["scp -t, leaves"] = func() { _, _ = io.WriteString(up, "C0600 5 uploaded\nhello\x00") }
		secret := victim("downloaded")
		down := start("scp -f, over 30 s", "scp -f "+secret)
		requests["scp -f, over 30 s"] = func() { _, _ = down.Write([]byte{0}) }
		time.Sleep(500 * time.Millisecond)

		rig.toAudit.set(true)
		begun := time.Now()
		for _, ask := range requests {
			ask()
		}
		for what, c := range clients {
			for !strings.Contains(c.stderr(), transferWaits) {
				if time.Since(begun) > 8*time.Second {
					t.Fatalf("%s: the client was not told, and reads %q", what, c.stderr())
				}
				time.Sleep(50 * time.Millisecond)
			}
		}
		rig.end(clients["remove, revoked"].session)
		for what, c := range clients {
			if strings.HasSuffix(what, "leaves") {
				_ = c.conn.Close()
			}
		}
		ended := func(what, why string, limit time.Duration) {
			t.Helper()
			c := clients[what]
			select {
			case status := <-c.ended:
				if status == 0 {
					t.Errorf("%s: ended as a success", what)
				}
			case <-time.After(limit):
				t.Fatalf("%s: the session goes on", what)
			}
			if !strings.Contains(c.stderr(), why) {
				t.Errorf("%s: the client reads %q", what, c.stderr())
			}
		}
		ended("remove, revoked", "it was terminated", 5*time.Second)
		if took := time.Since(begun); took > 15*time.Second {
			t.Errorf("a revoked session waited %v", took)
		}
		ended("remove, over 30 s", "recording is unavailable", 40*time.Second)
		if took := time.Since(begun); took < 25*time.Second || took > 36*time.Second {
			t.Errorf("ended after %v", took)
		}
		ended("scp -f, over 30 s", "recording is unavailable", 5*time.Second)
		if rest, _ := io.ReadAll(down); len(rest) != 0 {
			t.Errorf("scp -f gave %q", rest)
		}
		rig.toAudit.set(false)
		// Of one event that did not go: itself, unconfirmed or not, and what says that it was given up.
		for what, want := range map[string]int{"remove, leaves": 2, "several ahead, leaves": 2, "scp -t, leaves": 3} {
			waitUntil(t, 10*time.Second, what+": the recording to say so", func() bool { n, _ := rig.recorded(clients[what].session); return n == want })
		}
		time.Sleep(time.Second)
		for what, path := range kept {
			if got, err := os.ReadFile(path); err != nil || string(got) != "precious" {
				t.Errorf("%s: it reached the target: %q %v", what, got, err)
			}
		}
		if exists(upload) {
			t.Error("scp -t: the file was made")
		}
	})
}
