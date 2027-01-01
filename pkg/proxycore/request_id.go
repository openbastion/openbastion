package proxycore

import (
	"crypto/rand"
	"encoding/hex"
)

// NewRequestID names one batch sent to the Command Recorder: 128 random bits. Drawn once and kept from
// one attempt to the next, it is what keeps a batch sent again from being recorded twice (ADR-0245).
func NewRequestID() string {
	var id [16]byte
	_, _ = rand.Read(id[:]) // never fails: crypto/rand ends the program instead
	return hex.EncodeToString(id[:])
}
