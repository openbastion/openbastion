package infrastructure

import (
	"bytes"
	"crypto/hmac"
	"testing"
	"time"
)

func TestCommandEntryMAC_BindsOrderAndEveryStoredField(t *testing.T) {
	key := bytes.Repeat([]byte{0x42}, 32)
	ts := time.Date(2026, 12, 20, 10, 11, 12, 123456000, time.UTC)
	prev := bytes.Repeat([]byte{0x11}, 32)
	sealed := []byte("ciphertext")
	base := commandEntryMAC(key, "session-a", 7, 3, ts, prev, sealed)
	cases := []struct {
		name, session        string
		id, seq              int64
		at                   time.Time
		previous, ciphertext []byte
	}{
		{"session", "session-b", 7, 3, ts, prev, sealed},
		{"id", "session-a", 8, 3, ts, prev, sealed},
		{"sequence", "session-a", 7, 4, ts, prev, sealed},
		{"timestamp", "session-a", 7, 3, ts.Add(time.Microsecond), prev, sealed},
		{"previous", "session-a", 7, 3, ts, bytes.Repeat([]byte{0x12}, 32), sealed},
		{"ciphertext", "session-a", 7, 3, ts, prev, []byte("tampered")},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := commandEntryMAC(key, tc.session, tc.id, tc.seq, tc.at, tc.previous, tc.ciphertext)
			if hmac.Equal(base, got) {
				t.Fatal("MAC did not change after a covered field changed")
			}
		})
	}
}

func TestDeriveIntegrityKey_IsSessionSeparated(t *testing.T) {
	dek := bytes.Repeat([]byte{0x7a}, 32)
	a := deriveIntegrityKey(dek, "session-a")
	b := deriveIntegrityKey(dek, "session-b")
	if bytes.Equal(a, b) {
		t.Fatal("integrity keys must be separated by session")
	}
	if bytes.Equal(a, dek) {
		t.Fatal("integrity key must not reuse the DEK")
	}
	zero(a)
	zero(b)
}
