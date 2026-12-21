package infrastructure

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"time"
)

// deriveIntegrityKey uses HKDF-style domain separation from the per-session
// DEK. The AES-GCM key is never reused directly as an HMAC key.
func deriveIntegrityKey(dek []byte, sessionID string) []byte {
	extract := hmac.New(sha256.New, []byte("openbastion/recorder/integrity-extract/v1"))
	_, _ = extract.Write(dek)
	prk := extract.Sum(nil)
	expand := hmac.New(sha256.New, prk)
	_, _ = expand.Write([]byte("openbastion/recorder/command-chain/v1\x00" + sessionID))
	_, _ = expand.Write([]byte{1})
	out := expand.Sum(nil)
	zero(prk)
	return out
}

func commandEntryMAC(key []byte, sessionID string, id, sequence int64, ts time.Time, previousMAC, sealed []byte) []byte {
	var b bytes.Buffer
	_, _ = b.Write([]byte("openbastion/recorder/command-entry/v1\x00"))
	writeIntegrityBytes(&b, []byte(sessionID))
	_ = binary.Write(&b, binary.BigEndian, id)
	_ = binary.Write(&b, binary.BigEndian, sequence)
	_ = binary.Write(&b, binary.BigEndian, ts.UTC().UnixMicro())
	writeIntegrityBytes(&b, previousMAC)
	writeIntegrityBytes(&b, sealed)
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write(b.Bytes())
	return mac.Sum(nil)
}

func writeIntegrityBytes(b *bytes.Buffer, value []byte) {
	_ = binary.Write(b, binary.BigEndian, uint64(len(value)))
	_, _ = b.Write(value)
}
