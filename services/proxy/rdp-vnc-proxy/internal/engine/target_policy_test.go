package engine

import (
	"context"
	"crypto/x509"
	"errors"
	"net"
	"testing"
	"time"

	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/pkg/targetdial"
)

// A KDC is an address of the account as the target is: refused, it ends the session, though the
// next KDC of the list is allowed (ADR-0222 §2, §10).
func TestRDPCodec_ARefusedKDCAddressIsNotContactedAndEndsTheSession(t *testing.T) {
	refused, err := net.Listen("tcp", "127.0.0.2:0")
	if err != nil {
		t.Skipf("no listener on 127.0.0.2: %v", err)
	}
	defer refused.Close()
	allowed, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer allowed.Close()
	reached := make(chan string, 8)
	for name, ln := range map[string]net.Listener{"refused": refused, "allowed": allowed} {
		go func() {
			for {
				c, err := ln.Accept()
				if err != nil {
					return
				}
				reached <- name
				_ = c.Close()
			}
		}()
	}
	policy, err := targetdial.ParsePolicy("127.0.0.1/32", "")
	if err != nil {
		t.Fatal(err)
	}
	address, pin, roots, received := fakeHybridTarget(t)
	cred := rdpTestCredentialWith(t, proxycore.Fetched{TargetHost: address, TLSCertificateSHA256: pin, TargetDomain: "rdp.test",
		KerberosRealm: "CORP.EXAMPLE.COM", KerberosKDCs: []string{refused.Addr().String()}})
	dialer := &targetdial.Dialer{Policy: policy}
	_, err = (&RDPCodec{Dial: dialer.DialContext, TLSRoots: roots, DialTimeout: 2 * time.Second}).Open(context.Background(), cred)
	var cause *targetdial.RefusedError
	if !errors.As(err, &cause) || cause.Address != "127.0.0.2" {
		t.Fatalf("err=%v, want the refusal of 127.0.0.2", err)
	}
	var failure *proxycore.ScreenFailure
	if !errors.As(err, &failure) || failure.ScreenEndCode() != "kerberos_failed" {
		t.Fatalf("the operator's code: %v", err)
	}
	if got := <-received; len(got) != 0 {
		t.Fatalf("%d byte(s) of CredSSP reached the target", len(got))
	}

	// The library tries the KDCs in its own order: whichever comes after the refused one is not
	// tried, so this holds of the dialer itself.
	dial := kdcDial(dialer.DialContext)
	if _, err := dial(context.Background(), "tcp", refused.Addr().String()); !errors.Is(err, targetdial.ErrRefused) {
		t.Fatalf("refused KDC: %v", err)
	}
	if _, err := dial(context.Background(), "tcp", allowed.Addr().String()); !errors.Is(err, targetdial.ErrRefused) {
		t.Fatalf("the KDC after a refused one: %v", err)
	}
	time.Sleep(20 * time.Millisecond)
	select {
	case name := <-reached:
		t.Fatalf("the %s KDC was contacted", name)
	default:
	}
}

func TestCodecsWithoutADialerOpenNothing(t *testing.T) {
	fetched := proxycore.Fetched{Type: "password", Material: []byte("password"), TargetHost: "127.0.0.1:5900", TargetUser: "operator",
		TLSCertificateSHA256: "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef", TargetDomain: "target.example"}
	if _, err := (&VNCCodec{TLSRoots: x509.NewCertPool()}).Open(context.Background(), fetchTestCredential(t, fetched)); err == nil {
		t.Error("VNC opened without a dialer")
	}
	if _, err := (&RDPCodec{TLSRoots: x509.NewCertPool()}).Open(context.Background(), fetchTestCredential(t, fetched)); err == nil {
		t.Error("RDP opened without a dialer")
	}
}
