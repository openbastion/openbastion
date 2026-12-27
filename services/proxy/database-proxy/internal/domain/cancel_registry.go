package domain

import (
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"net/netip"
	"sync"
)

var (
	ErrInvalidCancelRequest   = errors.New("postgresql cancel request is unknown or not authorized")
	ErrCancelRegistryCapacity = errors.New("database proxy cancel registry capacity reached")
)

// CancelKey is what a native client is given in BackendKeyData. It is drawn here, and says nothing of
// the target's own.
type CancelKey struct {
	ProcessID uint32
	SecretKey uint32
}

type cancelEntry struct {
	client netip.Addr
	cancel func()
}

// CancelRegistry ties the keys given to native clients to the connections they may stop. A key works
// from the address of its connection only, and as long as that connection lasts (ADR-0139).
type CancelRegistry struct {
	mu    sync.Mutex
	byKey map[CancelKey]cancelEntry
}

func NewCancelRegistry() *CancelRegistry {
	return &CancelRegistry{byKey: map[CancelKey]cancelEntry{}}
}

// Register draws a key for a connection from client. cancel stops what the connection runs, if it runs
// anything; it must not block. remove forgets the key.
func (r *CancelRegistry) Register(client netip.Addr, cancel func()) (key CancelKey, remove func(), err error) {
	if !client.IsValid() || cancel == nil {
		return CancelKey{}, nil, ErrInvalidCancelRequest
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.byKey) >= MaxConnectionsHardLimit {
		return CancelKey{}, nil, ErrCancelRegistryCapacity
	}
	for {
		var raw [8]byte
		if _, err := rand.Read(raw[:]); err != nil {
			return CancelKey{}, nil, fmt.Errorf("generate frontend cancel key: %w", err)
		}
		key = CancelKey{ProcessID: binary.BigEndian.Uint32(raw[:4]), SecretKey: binary.BigEndian.Uint32(raw[4:])}
		if _, taken := r.byKey[key]; !taken && key.ProcessID != 0 && key.SecretKey != 0 {
			break
		}
	}
	r.byKey[key] = cancelEntry{client: client.Unmap(), cancel: cancel}
	return key, func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		delete(r.byKey, key)
	}, nil
}

// Cancel stops what the connection of key runs, when it is asked from the same address.
func (r *CancelRegistry) Cancel(key CancelKey, client netip.Addr) error {
	r.mu.Lock()
	entry, ok := r.byKey[key]
	r.mu.Unlock()
	if !ok || entry.client != client.Unmap() {
		return ErrInvalidCancelRequest
	}
	entry.cancel()
	return nil
}
