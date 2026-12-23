package domain

import (
	"crypto/ed25519"
	"errors"
	"time"
)

// RemotePoint is a head the chain has had, signed by a key this service cannot read and kept
// where nothing can be deleted before a date (ADR-0230). Unlike an Anchor, it is numbered and
// names the point before it: one removed from the series is missed, and whoever holds the public
// key can verify it without being able to make one.
type RemotePoint struct {
	Sequence   uint64 // from 1, without a gap
	EventID    string
	Hash       []byte
	At         time.Time
	Previous   []byte // SHA-256 of what the point before signed; empty for the first
	KeyVersion uint64 // of the Transit key
	Signature  []byte // Ed25519
}

// PointKeys are the public keys of the signer, by version, as an administrator exported them.
type PointKeys map[uint64]ed25519.PublicKey

// ErrRemotePointsUnavailable is returned when the remote points cannot be read: as with
// ErrAnchorsUnavailable, no verdict on the chain.
var ErrRemotePointsUnavailable = errors.New("the remote checkpoints of the chain cannot be read")

// ErrRemotePointsDisagree is returned when the chain, or the series itself, is not what was
// signed: nothing more is published.
var ErrRemotePointsDisagree = errors.New("the remote checkpoints do not agree with the chain")
