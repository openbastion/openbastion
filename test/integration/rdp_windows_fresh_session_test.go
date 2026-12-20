package integration_test

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// freshWindowsSession logs every session of the Windows target off before a browser test opens its
// screen, so that the test logs on to a new session instead of reconnecting to the one the
// previous test left disconnected.
//
// Why: reconnecting to that session sometimes ends it within a second, before the first frame.
// Windows says why in its LocalSessionManager log (CI of PR #240, fr-FR, 2026-11-20 01:12:49 UTC):
// event 25 (reconnection to session 4), then event 40 with reason 17,
// ERRINFO_CLOSE_STACK_ON_DRIVER_FAILURE — the session's display driver did not report in time.
// The page showed "La session est terminée." (session_ended); the PRs #234, #239 and #240 met it.
//
// The logoff goes through the share, as the logoff test's does (rdp-setup.ps1): the runner writes
// logoff-request, the SYSTEM loop of Windows logs every session off within 30 s and writes
// logoff-done.txt, which the next pass copies back to the share. Notepad, which the clipboard test
// uses, is started again at every logon (HKLM Run). Without RDP_WINDOWS_SHARED (a local run), there
// is nothing to ask and the test goes on as it is.
func freshWindowsSession(t *testing.T) {
	t.Helper()
	shared := os.Getenv("RDP_WINDOWS_SHARED")
	if shared == "" {
		t.Log("RDP_WINDOWS_SHARED not set: the target's sessions are not logged off first")
		return
	}
	done := filepath.Join(shared, "logoff-done.txt")
	failure := filepath.Join(shared, "logoff-error.txt")
	_ = os.Remove(failure)
	before, _ := os.ReadFile(done)
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		t.Fatalf("creating a unique Windows logoff request ID: %v", err)
	}
	requestID := "logoff-" + hex.EncodeToString(nonce[:])
	requestStarted := time.Now()
	if err := os.WriteFile(filepath.Join(shared, "logoff-request"), []byte(requestID+"\n"), 0o644); err != nil {
		t.Fatalf("asking Windows to log its sessions off: %v", err)
	}
	for deadline := time.Now().Add(210 * time.Second); ; {
		if message, err := os.ReadFile(failure); err == nil && len(message) > 0 {
			t.Fatalf("Windows could not finish logging off its interactive sessions: %s", bytes.TrimSpace(message))
		}
		if now, err := os.ReadFile(done); err == nil && isFreshWindowsLogoffAck(now, before, requestID, requestStarted) {
			t.Logf("Windows logged off sessions for request %s: %s", requestID, bytes.TrimSpace(now))
			// The guest acknowledges only after WTS confirms session removal; let Winlogon settle.
			time.Sleep(5 * time.Second)
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("Windows did not confirm a complete session logoff within 210 s (no correlated logoff-done.txt on the share)")
		}
		time.Sleep(2 * time.Second)
	}

}

// isFreshWindowsLogoffAck accepts a correlated acknowledgement from current guests, or
// a timestamped acknowledgement from older prebuilt guests. A stale legacy marker must
// never satisfy a later request, even when the logged-off session count is unchanged.
func isFreshWindowsLogoffAck(now, before []byte, requestID string, requestStarted time.Time) bool {
	if len(now) == 0 {
		return false
	}
	if bytes.Contains(now, []byte(requestID)) {
		return true
	}
	if bytes.Equal(now, before) {
		return false
	}
	line := strings.TrimSpace(string(bytes.TrimPrefix(now, []byte{0xef, 0xbb, 0xbf})))
	fields := strings.Fields(line)
	if len(fields) == 0 {
		return false
	}
	completedAt, err := time.Parse(time.RFC3339Nano, fields[0])
	return err == nil && !completedAt.Before(requestStarted.Add(-5*time.Second))
}

func TestIsFreshWindowsLogoffAck(t *testing.T) {
	started := time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC)
	requestID := "logoff-0123456789abcdef"
	tests := []struct {
		name   string
		now    []byte
		before []byte
		want   bool
	}{
		{name: "correlated acknowledgement", now: []byte("logged off: 4; request: " + requestID), want: true},
		{name: "fresh legacy acknowledgement", now: []byte("2026-12-18T09:00:01Z logged off: 4"), want: true},
		{name: "legacy acknowledgement within clock skew", now: []byte("2026-12-18T08:59:57Z logged off: 4"), want: true},
		{name: "stale legacy acknowledgement", now: []byte("2026-12-18T08:50:00Z logged off: 4"), want: false},
		{name: "unchanged legacy marker", now: []byte("2026-12-18T09:00:01Z logged off: 4"), before: []byte("2026-12-18T09:00:01Z logged off: 4"), want: false},
		{name: "invalid marker", now: []byte("logged off: 4"), want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isFreshWindowsLogoffAck(tt.now, tt.before, requestID, started); got != tt.want {
				t.Fatalf("isFreshWindowsLogoffAck() = %t, want %t", got, tt.want)
			}
		})
	}
}
