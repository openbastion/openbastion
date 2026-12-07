package sshcodec_test

// The target's exit status, in shell mode, goes back to the operator's client, as sshd sends it:
// `ssh host 'false'`, or a shell ended by `exit 7`, ends with that status, not with 255.

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"sync"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/services/proxy/ssh-proxy/internal/sshcodec"
)

// exitingTarget answers a shell with "bye", then ends it with status. With -1 it closes the
// channel without any exit status, as a target that dies would; with -2 it ends its output and
// then neither says how the shell ended nor closes the channel.
func exitingTarget(t *testing.T, status int) string {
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
							if req.WantReply {
								_ = req.Reply(true, nil)
							}
							if req.Type == "shell" {
								go func() {
									fmt.Fprint(ch, "bye\r\n")
									_ = ch.CloseWrite()
									if status == -2 {
										return
									}
									if status >= 0 {
										_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ C uint32 }{uint32(status)}))
									}
									_ = ch.Close()
								}()
							}
						}
					}()
				}
			}()
		}
	}()
	return ln.Addr().String()
}

// channelClient is the operator's channel: it keeps what it is shown and the requests sent to it.
type channelClient struct {
	mu       sync.Mutex
	out      bytes.Buffer
	requests []string
	statuses []uint32
}

func (*channelClient) Read([]byte) (int, error) { select {} } // the operator says nothing, and does not leave
func (c *channelClient) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.out.Write(p)
}
func (*channelClient) Close() error          { return nil }
func (*channelClient) CloseWrite() error     { return nil }
func (*channelClient) Stderr() io.ReadWriter { return io.Discard.(io.ReadWriter) }
func (c *channelClient) SendRequest(name string, _ bool, payload []byte) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.requests = append(c.requests, name)
	if name == "exit-status" {
		var s struct{ C uint32 }
		if err := ssh.Unmarshal(payload, &s); err == nil {
			c.statuses = append(c.statuses, s.C)
		}
	}
	return true, nil
}

func relayShell(t *testing.T, status int) *channelClient {
	t.Helper()
	return relayShellCut(t, status, 0)
}

// relayShellCut relays a shell; cutAfter > 0 cuts the session (revocation, expiry) that long after
// it starts.
func relayShellCut(t *testing.T, status int, cutAfter time.Duration) *channelClient {
	t.Helper()
	cred, err := proxycore.NewCredentialFetcher(&fakeVault{expectedScopeToken: "scope", secret: "pw"}, "ssh-proxy").Fetch(context.Background(), "scope")
	if err != nil {
		t.Fatal(err)
	}
	conn, err := net.Dial("tcp", exitingTarget(t, status))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	client := &channelClient{}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	if cutAfter > 0 {
		time.AfterFunc(cutAfter, cancel)
	}
	done := make(chan error, 1)
	go func() {
		done <- (&sshcodec.Codec{TargetUser: "root", DialTimeout: 3 * time.Second}).Relay(ctx, client, conn, cred)
	}()
	select {
	case err := <-done:
		if err != nil && cutAfter == 0 {
			t.Fatalf("Relay: %v", err)
		}
	case <-time.After(6 * time.Second):
		t.Fatal("the relay did not end when the target ended the shell")
	}
	return client
}

func TestShell_TheTargetsExitStatus_GoesBackToTheClient(t *testing.T) {
	for _, status := range []int{0, 1, 7, 255} {
		client := relayShell(t, status)
		client.mu.Lock()
		got, shown := client.statuses, client.out.String()
		client.mu.Unlock()
		if len(got) != 1 || got[0] != uint32(status) {
			t.Fatalf("target ended with %d: the client was sent exit statuses %v", status, got)
		}
		if shown != "bye\r\n" {
			t.Fatalf("the client was shown %q", shown)
		}
	}
}

func TestShell_ATargetWithoutExitStatus_NoneIsMadeUp(t *testing.T) {
	client := relayShell(t, -1)
	client.mu.Lock()
	defer client.mu.Unlock()
	if len(client.statuses) != 0 {
		t.Fatalf("the target sent no exit status; the client was sent %v", client.statuses)
	}
}

func TestShell_ACutWhileWaitingForTheExitStatus_EndsAtOnce(t *testing.T) {
	start := time.Now()
	client := relayShellCut(t, -2, 200*time.Millisecond)
	if took := time.Since(start); took > time.Second {
		t.Fatalf("the cut session ended after %s: the wait for the exit status delayed the cut", took)
	}
	client.mu.Lock()
	defer client.mu.Unlock()
	if len(client.statuses) != 0 {
		t.Fatalf("a cut session sent exit statuses %v", client.statuses)
	}
}

func TestShell_ATargetThatNeverSaysHowItEnded_TheWaitIsBounded(t *testing.T) {
	start := time.Now()
	client := relayShell(t, -2)
	if took := time.Since(start); took > 4*time.Second {
		t.Fatalf("the relay waited %s for an exit status that never came", took)
	}
	client.mu.Lock()
	defer client.mu.Unlock()
	if len(client.statuses) != 0 {
		t.Fatalf("no exit status from the target; the client was sent %v", client.statuses)
	}
}
