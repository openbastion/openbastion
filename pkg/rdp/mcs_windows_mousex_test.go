package rdp

import (
	"context"
	"crypto/x509"
	"os"
	"testing"
	"time"
)

// ADR-0150: Windows accepts the slow-path TS_POINTERX_EVENT fallback even when this client
// deliberately does not select Fast-Path Input2. The negotiated MOUSEX capability remains real.
func TestRDPWindowsIsolation_MouseXSlowPath(t *testing.T) {
	if os.Getenv("RDP_WINDOWS") == "" {
		t.Skip("RDP_WINDOWS not set: this test needs a Windows target (test/integration/testdata/rdp/windows)")
	}
	address, user, password := os.Getenv("RDP_WINDOWS_ADDRESS"), os.Getenv("RDP_WINDOWS_USER"), windowsCredentialForTest(t)
	pin, name := os.Getenv("RDP_WINDOWS_PIN"), os.Getenv("RDP_WINDOWS_SERVER_NAME")
	raw, err := os.ReadFile(os.Getenv("RDP_WINDOWS_CA_FILE"))
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(raw) {
		t.Fatal("RDP_WINDOWS_CA_FILE holds no certificate")
	}
	session, done, err := sequenceSession(address, pin, name, roots, user, password)
	if err != nil {
		t.Fatalf("open Windows RDP session: %v", err)
	}
	defer done()
	settings := MCSClientSettings{DesktopWidth: 1280, DesktopHeight: 800, ClientName: "OpenBastion", Timeout: 15 * time.Second}
	for _, step := range sequenceSteps(settings, user, password, "") {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		err := step.run(ctx, session)
		cancel()
		if err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
	}
	// Never leave in the middle of the user's logon: Windows would hold the session (awaitLogon).
	if err := awaitLogon(session, windowsLogonLimit); err != nil {
		t.Fatal(err)
	}
	session.mu.Lock()
	flags := session.serverCapabilities.InputFlags
	if flags&rdpInputFlagMouseX == 0 {
		session.mu.Unlock()
		t.Fatal("Windows did not advertise INPUT_FLAG_MOUSEX")
	}
	// Keep the negotiated MOUSEX bit, but force this client to use the slow-path fallback.
	session.serverCapabilities.InputFlags &^= rdpInputFlagFastPathInput2
	session.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	events := []RDPInputEvent{
		{Type: RDPInputMouseExtended, PointerXFlags: rdpPtrXFlagsButton1 | rdpPtrXFlagsDown, X: 320, Y: 240},
		{Type: RDPInputMouseExtended, PointerXFlags: rdpPtrXFlagsButton1, X: 320, Y: 240},
		{Type: RDPInputMouseExtended, PointerXFlags: rdpPtrXFlagsButton2 | rdpPtrXFlagsDown, X: 320, Y: 240},
		{Type: RDPInputMouseExtended, PointerXFlags: rdpPtrXFlagsButton2, X: 320, Y: 240},
	}
	if err := session.SendInput(ctx, events, 15*time.Second); err != nil {
		t.Fatalf("Windows rejected slow-path MOUSEX input (negotiated flags %#04x): %v", flags, err)
	}
}

// ADR-0151: Windows Server 2019/2022 accepts native MOUSEREL deltas in Fast-Path and slow-path.
func TestRDPWindowsIsolation_MouseRelativeFastAndSlowPath(t *testing.T) {
	if os.Getenv("RDP_WINDOWS") == "" {
		t.Skip("RDP_WINDOWS not set: this test needs a Windows target")
	}
	address, user, password := os.Getenv("RDP_WINDOWS_ADDRESS"), os.Getenv("RDP_WINDOWS_USER"), windowsCredentialForTest(t)
	pin, name := os.Getenv("RDP_WINDOWS_PIN"), os.Getenv("RDP_WINDOWS_SERVER_NAME")
	raw, err := os.ReadFile(os.Getenv("RDP_WINDOWS_CA_FILE"))
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(raw) {
		t.Fatal("RDP_WINDOWS_CA_FILE holds no certificate")
	}
	session, done, err := sequenceSession(address, pin, name, roots, user, password)
	if err != nil {
		t.Fatalf("open Windows RDP session: %v", err)
	}
	defer done()
	settings := MCSClientSettings{DesktopWidth: 1280, DesktopHeight: 800, ClientName: "OpenBastion", Timeout: 15 * time.Second}
	for _, step := range sequenceSteps(settings, user, password, "") {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		err := step.run(ctx, session)
		cancel()
		if err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
	}
	// Never leave in the middle of the user's logon: Windows would hold the session (awaitLogon).
	if err := awaitLogon(session, windowsLogonLimit); err != nil {
		t.Fatal(err)
	}
	session.mu.Lock()
	flags := session.serverCapabilities.InputFlags
	session.mu.Unlock()
	if flags&rdpInputFlagFastPathInput2 == 0 {
		t.Fatal("Windows did not advertise FASTPATH_INPUT2")
	}
	events := []RDPInputEvent{
		{Type: RDPInputMouseRelative, PointerFlags: rdpPtrFlagsMove, XDelta: 9, YDelta: 5},
		{Type: RDPInputMouseRelative, PointerFlags: rdpPtrFlagsMove | rdpPtrFlagsButton1 | rdpPtrFlagsDown, XDelta: -4, YDelta: -2},
		{Type: RDPInputMouseRelative, PointerFlags: rdpPtrFlagsButton1},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := session.SendInput(ctx, events, 15*time.Second); err != nil {
		t.Fatalf("Windows rejected Fast-Path MOUSEREL: %v", err)
	}
	session.mu.Lock()
	session.serverCapabilities.InputFlags &^= rdpInputFlagFastPathInput2
	session.mu.Unlock()
	if err := session.SendInput(ctx, events, 15*time.Second); err != nil {
		t.Fatalf("Windows rejected slow-path MOUSEREL: %v", err)
	}
}
