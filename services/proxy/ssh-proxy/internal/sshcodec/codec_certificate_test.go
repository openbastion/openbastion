package sshcodec_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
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

// authTarget is a target that takes the certificates of ca for one name, and says what it was offered.
type authTarget struct {
	mu        sync.Mutex
	keyID     string
	passwords int
	keys      int
}

func (a *authTarget) serve(t *testing.T, ca ssh.PublicKey, principal string, hostKey ssh.Signer) net.Conn {
	t.Helper()
	checker := ssh.CertChecker{IsUserAuthority: func(k ssh.PublicKey) bool { return bytes.Equal(k.Marshal(), ca.Marshal()) }}
	config := &ssh.ServerConfig{
		PasswordCallback: func(ssh.ConnMetadata, []byte) (*ssh.Permissions, error) {
			a.mu.Lock()
			defer a.mu.Unlock()
			a.passwords++
			return nil, errors.New("no")
		},
		PublicKeyCallback: func(_ ssh.ConnMetadata, k ssh.PublicKey) (*ssh.Permissions, error) {
			a.mu.Lock()
			defer a.mu.Unlock()
			a.keys++
			cert, ok := k.(*ssh.Certificate)
			if !ok || !checker.IsUserAuthority(cert.SignatureKey) {
				return nil, errors.New("not a certificate of the authority")
			}
			if err := checker.CheckCert(principal, cert); err != nil {
				return nil, err
			}
			a.keyID = cert.KeyId
			return nil, nil
		},
	}
	config.AddHostKey(hostKey)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		sc, chans, reqs, err := ssh.NewServerConn(conn, config)
		if err != nil {
			return
		}
		go ssh.DiscardRequests(reqs)
		for n := range chans {
			ch, requests, err := n.Accept()
			if err != nil {
				return
			}
			go func() {
				for r := range requests {
					_ = r.Reply(true, nil)
					if r.Type == "shell" {
						_, _ = io.WriteString(ch, "ready\r\n")
						_ = ch.Close()
						_ = sc.Close()
					}
				}
			}()
		}
	}()
	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

type certificateVault struct{ fetched proxycore.Fetched }

func (v certificateVault) FetchCredential(context.Context, string, string) (proxycore.Fetched, error) {
	return v.fetched, nil
}

type terminal struct {
	io.Reader
	out bytes.Buffer
}

func (c *terminal) Write(p []byte) (int, error) { return c.out.Write(p) }

// ADR-0226: the target is opened by the certificate of the session's account and the key made for it;
// anything else sends the target nothing at all.
func TestCodec_OpensTheTargetWithTheCertificateOfTheSession(t *testing.T) {
	newSigner := func() (ssh.Signer, ed25519.PrivateKey) {
		_, private, _ := ed25519.GenerateKey(rand.Reader)
		s, _ := ssh.NewSignerFromKey(private)
		return s, private
	}
	ca, _ := newSigner()
	for name, c := range map[string]struct {
		change  func(*proxycore.Fetched, *ssh.Certificate)
		account string
		hostKey ssh.Signer
		opens   bool
		offered bool // the target saw an attempt
	}{
		"the certificate of the account":     {account: "acc_1", opens: true, offered: true},
		"the certificate of another account": {account: "acc_2"},
		"a session without an account":       {account: ""},
		"a second name": {account: "acc_1", change: func(_ *proxycore.Fetched, c *ssh.Certificate) {
			c.ValidPrincipals = append(c.ValidPrincipals, "root")
		}},
		"another key": {account: "acc_1", change: func(f *proxycore.Fetched, _ *ssh.Certificate) {
			_, f.PrivateKey = newSigner()
		}},
		"no key":          {account: "acc_1", change: func(f *proxycore.Fetched, _ *ssh.Certificate) { f.PrivateKey = nil }},
		"an unknown type": {account: "acc_1", change: func(f *proxycore.Fetched, _ *ssh.Certificate) { f.Type = "ssh_private_key" }},
		"another target": {account: "acc_1", hostKey: func() ssh.Signer {
			s, _ := newSigner()
			return s
		}()},
		"an expired certificate": {account: "acc_1", offered: true, change: func(_ *proxycore.Fetched, c *ssh.Certificate) {
			c.ValidBefore = uint64(time.Now().Add(-time.Second).Unix())
		}},
	} {
		t.Run(name, func(t *testing.T) {
			signer, private := newSigner()
			fetched := proxycore.Fetched{Type: "ssh-certificate", PrivateKey: private, HostKey: targetHostKey}
			cert := &ssh.Certificate{Key: signer.PublicKey(), CertType: ssh.UserCert, KeyId: "sess_1", ValidPrincipals: []string{"openbastion-acc_1"},
				ValidBefore: uint64(time.Now().Add(time.Minute).Unix())}
			if c.change != nil {
				c.change(&fetched, cert)
			}
			if err := cert.SignCert(rand.Reader, ca); err != nil {
				t.Fatal(err)
			}
			fetched.Material = ssh.MarshalAuthorizedKey(cert)
			credential, err := proxycore.NewCredentialFetcher(certificateVault{fetched}, "ssh-proxy").Fetch(context.Background(), "scope")
			if err != nil {
				t.Fatal(err)
			}
			hostKey := c.hostKey
			if hostKey == nil {
				hostKey = targetHostSigner
			}
			target := &authTarget{}
			conn := target.serve(t, ca.PublicKey(), "openbastion-acc_1", hostKey)
			ready := false
			in, _ := io.Pipe()
			client := &terminal{Reader: in}
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			codec := &sshcodec.Codec{TargetUser: "root", AccountID: c.account, SessionID: "sess_1", DialTimeout: 5 * time.Second, Recorder: io.Discard, OnReady: func() { ready = true }}
			err = codec.Relay(ctx, client, conn, credential)
			if ready != c.opens || (!c.opens && err == nil) {
				t.Fatalf("opened: %v, want %v (%v)", ready, c.opens, err)
			}
			target.mu.Lock()
			defer target.mu.Unlock()
			if target.passwords != 0 || (target.keys > 0) != c.offered {
				t.Fatalf("the target was offered %d password(s), %d key(s)", target.passwords, target.keys)
			}
			if c.opens && (target.keyID != "sess_1" || !strings.Contains(client.out.String(), "ready")) {
				t.Fatalf("key ID %q, output %q", target.keyID, client.out.String())
			}
			if !credential.Purged() || !bytes.Equal(fetched.PrivateKey, make([]byte, len(fetched.PrivateKey))) {
				t.Fatal("the private key survived the session")
			}
		})
	}
}
