package integration_test

// What the tunnel of a session opened for somebody else (ADR-0207) is proved with: OpenSSH at both
// ends, its client forwarding a port and its server as the destination.

import (
	"bytes"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/openbastion/openbastion/pkg/targetdial"
)

// missingHere skips on a workstation and fails in CI, where a proof that does not run is not one.
func missingHere(t *testing.T, what string) {
	t.Helper()
	if os.Getenv("CI") != "" {
		t.Fatalf("%s: the tunnel is not proved", what)
	}
	t.Skip(what)
}

// tunnelDestination starts an OpenSSH server on an address of this machine that a tunnel may reach
// (never the loopback, ADR-0204), and returns its host key.
func tunnelDestination(t *testing.T) (host string, port int, hostKey ssh.PublicKey) {
	t.Helper()
	sshd, err := exec.LookPath("sshd")
	if err != nil {
		if sshd = "/usr/sbin/sshd"; !fileExists(sshd) {
			missingHere(t, "OpenSSH's server is not installed")
		}
	}
	addresses, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatal(err)
	}
	for _, address := range addresses {
		prefix, err := netip.ParsePrefix(address.String())
		if err == nil && prefix.Addr().Is4() && (targetdial.Policy{}).Check(prefix.Addr()) == nil {
			host = prefix.Addr().String()
			break
		}
	}
	if host == "" {
		missingHere(t, "this machine has no address a tunnel may reach")
	}
	listener, err := net.Listen("tcp", net.JoinHostPort(host, "0"))
	if err != nil {
		t.Fatal(err)
	}
	port = listener.Addr().(*net.TCPAddr).Port
	_ = listener.Close()
	dir := t.TempDir()
	key := filepath.Join(dir, "host_key")
	if out, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-f", key).CombinedOutput(); err != nil {
		t.Fatalf("ssh-keygen: %v: %s", err, out)
	}
	public, err := os.ReadFile(key + ".pub")
	if err != nil {
		t.Fatal(err)
	}
	if hostKey, _, _, _, err = ssh.ParseAuthorizedKey(public); err != nil {
		t.Fatal(err)
	}
	if os.Geteuid() == 0 { // its privilege separation directory, that a system service would have made
		if err := os.MkdirAll("/run/sshd", 0o755); err != nil {
			t.Fatal(err)
		}
	}
	out := &syncBuffer{}
	server := exec.Command(sshd, "-D", "-e", "-f", "/dev/null", "-h", key, "-p", fmt.Sprint(port), "-o", "ListenAddress="+host, "-o", "PidFile=none")
	server.Stdout, server.Stderr = out, out
	if err := server.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Process.Kill(); _ = server.Wait() })
	waitUntil(t, 10*time.Second, "the destination to listen", func() bool {
		conn, err := net.DialTimeout("tcp", net.JoinHostPort(host, fmt.Sprint(port)), time.Second)
		if err == nil {
			_ = conn.Close()
		}
		return err == nil
	})
	return host, port, hostKey
}

// sshForward is `ssh -N -L` to the proxy, with a ticket as the password.
type sshForward struct {
	local string
	out   *syncBuffer
	done  chan struct{}
}

func openSSHForward(t *testing.T, endpoint, ticket, host string, port int) *sshForward {
	t.Helper()
	client, err := exec.LookPath("ssh")
	if err != nil {
		missingHere(t, "OpenSSH's client is not installed")
	}
	proxyHost, proxyPort, err := net.SplitHostPort(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f := &sshForward{local: listener.Addr().String(), out: &syncBuffer{}, done: make(chan struct{})}
	_ = listener.Close()
	askpass := filepath.Join(t.TempDir(), "askpass")
	if err := os.WriteFile(askpass, []byte("#!/bin/sh\nprintf '%s\\n' \"$OPENBASTION_TEST_TICKET\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(client, "-N", "-F", "/dev/null", "-L", f.local+":"+host+":"+fmt.Sprint(port), "-p", proxyPort,
		"-o", "StrictHostKeyChecking=no", "-o", "UserKnownHostsFile=/dev/null", "-o", "GlobalKnownHostsFile=/dev/null",
		"-o", "PreferredAuthentications=password", "-o", "PubkeyAuthentication=no", "-o", "NumberOfPasswordPrompts=1",
		"-o", "ExitOnForwardFailure=yes", "operator@"+proxyHost)
	cmd.Env = append(os.Environ(), "SSH_ASKPASS="+askpass, "SSH_ASKPASS_REQUIRE=force", "OPENBASTION_TEST_TICKET="+ticket)
	cmd.Stdout, cmd.Stderr = f.out, f.out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() { _ = cmd.Wait(); close(f.done) }()
	t.Cleanup(func() { _ = cmd.Process.Kill(); <-f.done })
	// It listens once it is authenticated. Connecting to know it would open a channel.
	hexPort := fmt.Sprintf(":%04X ", netip.MustParseAddrPort(f.local).Port())
	waitUntil(t, 15*time.Second, "the forwarded port", func() bool {
		select {
		case <-f.done:
			t.Fatalf("ssh ended: %s", f.out.String())
		default:
		}
		table, err := os.ReadFile("/proc/net/tcp")
		return err == nil && bytes.Contains(table, []byte(hexPort+"00000000:0000 0A"))
	})
	return f
}

// serverKey is the host key of the SSH server at the other end of the tunnel, or why there is none.
func (f *sshForward) serverKey() (key ssh.PublicKey, err error) {
	seen := errors.New("seen")
	_, dialErr := ssh.Dial("tcp", f.local, &ssh.ClientConfig{User: "nobody", Timeout: 10 * time.Second,
		HostKeyCallback: func(_ string, _ net.Addr, k ssh.PublicKey) error { key = k; return seen }})
	if key == nil {
		return nil, dialErr
	}
	return key, nil
}
