package infrastructure

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"time"

	"github.com/openbastion/openbastion/services/recording-audit/command-recorder/internal/domain"
)

// deriveIntegrityKey uses HKDF-style domain separation from the per-session
// DEK. The AES-GCM key is never reused directly as an HMAC key.
func deriveIntegrityKey(dek []byte, sessionID string) []byte {
	return deriveKey(dek, "openbastion/recorder/command-chain/v1", sessionID)
}

// deriveRequestKey is the key of the digests of requestDigest.
func deriveRequestKey(dek []byte, sessionID string) []byte {
	return deriveKey(dek, "openbastion/recorder/request-digest/v1", sessionID)
}

func deriveKey(dek []byte, purpose, sessionID string) []byte {
	extract := hmac.New(sha256.New, []byte("openbastion/recorder/integrity-extract/v1"))
	_, _ = extract.Write(dek)
	prk := extract.Sum(nil)
	expand := hmac.New(sha256.New, prk)
	_, _ = expand.Write([]byte(purpose + "\x00" + sessionID))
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

// requestDigest is what a request id stands for: the entries of one session, in the order they are
// written. A batch sent again has the same one (ADR-0245).
func requestDigest(dek []byte, sessionID string, entries []domain.CommandEntry) ([]byte, error) {
	var b bytes.Buffer
	for _, e := range entries {
		text, err := entryText(e)
		if err != nil {
			return nil, err
		}
		_ = binary.Write(&b, binary.BigEndian, e.Timestamp.UTC().UnixMicro())
		writeIntegrityBytes(&b, []byte(text))
	}
	key := deriveRequestKey(dek, sessionID)
	defer zero(key)
	mac := hmac.New(sha256.New, key)
	_, _ = mac.Write(b.Bytes())
	return mac.Sum(nil), nil
}

func writeIntegrityBytes(b *bytes.Buffer, value []byte) {
	_ = binary.Write(b, binary.BigEndian, uint64(len(value)))
	_, _ = b.Write(value)
}
