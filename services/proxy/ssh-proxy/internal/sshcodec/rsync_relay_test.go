package sshcodec_test

// rsync through the codec (ADR-0082): the transfer is recorded before the target is asked to
// start it, and a refused record means the target never starts; the end is recorded with the
// target's real exit status and the bytes of the stream each way.

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/services/proxy/ssh-proxy/internal/sshcodec"
)

// timeline is one ordered log for both the recorder and the target.
type timeline struct {
	mu     sync.Mutex
	lines  []string
	refuse string // a recorded line containing this is refused
}

func (l *timeline) add(s string) { l.mu.Lock(); l.lines = append(l.lines, s); l.mu.Unlock() }
func (l *timeline) all() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.lines...)
}
func (l *timeline) RecordEvent(_ context.Context, e string) error {
	if l.refuse != "" && strings.Contains(e, l.refuse) {
		return errors.New("recorder down")
	}
	l.add("event: " + e)
	return nil
}

// execTarget answers an exec by logging the command it was given, reading its input to the end,
// writing it back upper-cased and twice (the two counts differ), and exiting with status 3.
func execTarget(t *testing.T, log *timeline) string {
	t.Helper()
	cfg := &ssh.ServerConfig{PasswordCallback: func(ssh.ConnMetadata, []byte) (*ssh.Permissions, error) { return nil, nil }}
	cfg.AddHostKey(targetHostSigner)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				sc, chans, reqs, err := ssh.NewServerConn(c, cfg)
				if err != nil {
					return
				}
				defer sc.Close()
				go ssh.DiscardRequests(reqs)
				for nc := range chans {
					ch, requests, _ := nc.Accept()
					go func() {
						for req := range requests {
							if req.Type != "exec" {
								_ = req.Reply(false, nil)
								continue
							}
							var p struct{ Command string }
							_ = ssh.Unmarshal(req.Payload, &p)
							log.add("target exec: " + p.Command)
							_ = req.Reply(true, nil)
							go func() {
								in, _ := io.ReadAll(ch)
								_, _ = ch.Write(bytes.Repeat(bytes.ToUpper(in), 2))
								_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ C uint32 }{3}))
								_ = ch.Close()
							}()
						}
					}()
				}
			}()
		}
	}()
	return ln.Addr().String()
}

type rsyncClient struct {
	in  io.Reader
	mu  sync.Mutex
	out bytes.Buffer
}

func (c *rsyncClient) Read(p []byte) (int, error) { return c.in.Read(p) }
func (c *rsyncClient) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.out.Write(p)
}

func relayRsync(t *testing.T, log *timeline, cmd string) (*rsyncClient, error) {
	t.Helper()
	rc, ok := sshcodec.ParseRsyncCommand(cmd)
	if !ok {
		t.Fatalf("%q refused", cmd)
	}
	addr := execTarget(t, log)
	cred, err := proxycore.NewCredentialFetcher(&fakeVault{expectedScopeToken: "scope", secret: "pw"}, "ssh-proxy").Fetch(context.Background(), "scope")
	if err != nil {
		t.Fatal(err)
	}
	conn, err := net.Dial("tcp", addr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	client := &rsyncClient{in: strings.NewReader("stream from the client")}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	codec := &sshcodec.Codec{TargetUser: "root", DialTimeout: 3 * time.Second, Mode: sshcodec.ModeRsync, Rsync: rc, Events: log}
	return client, codec.Relay(ctx, client, conn, cred)
}

func TestRsync_RecordedBeforeTheTargetStarts_AndItsEndWithTheRealExitStatus(t *testing.T) {
	log := &timeline{}
	client, err := relayRsync(t, log, `rsync --server --sender -logDtpre.iLsfxCIvu . /src\ dir/`)
	if err != nil {
		t.Fatalf("Relay: %v", err)
	}
	got := log.all()
	if len(got) != 3 {
		t.Fatalf("timeline %q", got)
	}
	if got[0] != `event: rsync download from "/src dir/" (options "-logDtpre.iLsfxCIvu")` {
		t.Fatalf("first, the record: %q", got)
	}
	if got[1] != `target exec: 'rsync' '--server' '--sender' '-logDtpre.iLsfxCIvu' '.' '/src dir/'` {
		t.Fatalf("then the canonical line, and only then: %q", got)
	}
	// 22 bytes went up, 44 came down; the target said 3.
	if !strings.HasPrefix(got[2], `event: rsync download from "/src dir/" ended: exit 3, `) ||
		!strings.HasSuffix(got[2], "stream 22 bytes client to target, 44 bytes target to client") {
		t.Fatalf("the end: %q", got[2])
	}
	if client.out.String() != "STREAM FROM THE CLIENTSTREAM FROM THE CLIENT" {
		t.Fatalf("the client was given %q", client.out.String())
	}
}

func TestRsync_ARefusedRecord_TheTargetNeverStarts(t *testing.T) {
	log := &timeline{refuse: "upload to"}
	client, err := relayRsync(t, log, `rsync --server -logDtpre.iLsfxCIvu . /dst/`)
	if err == nil {
		t.Fatal("a transfer that could not be recorded was relayed")
	}
	if got := log.all(); len(got) != 0 {
		t.Fatalf("the target was asked to start: %q", got)
	}
	if client.out.Len() != 0 {
		t.Fatalf("the client was given %q", client.out.String())
	}
}

func TestRsync_AnEndThatCannotBeRecorded_IsAnError(t *testing.T) {
	log := &timeline{refuse: "ended"}
	_, err := relayRsync(t, log, `rsync --server -logDtpre.iLsfxCIvu . /dst/`)
	if err == nil || !strings.Contains(err.Error(), "end of the transfer was not recorded") {
		t.Fatalf("Relay: %v", err)
	}
}
