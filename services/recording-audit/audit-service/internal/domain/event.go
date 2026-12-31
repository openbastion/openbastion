// Package domain holds the Audit Service's entities. See
// docs/architecture/data-architecture.md §3 (audit_events) and §4 (hash chaining
// rationale).
package domain

import (
	"context"
	"errors"
	"time"
)

// Event mirrors the audit_events table.
type Event struct {
	ID           string
	Timestamp    time.Time
	ActorID      string // empty for a system action
	Action       string
	ResourceType string
	ResourceID   string
	Details      map[string]string
	Success      bool
	PrevHash     []byte
	Hash         []byte

	// HashVersion says how Hash was computed: the older formats and the current keyed
	// format are retained so the chain remains verifiable across upgrades.
	HashVersion int

	// Emitter is the service that wrote the event, as its mutual-TLS certificate names it
	// (ADR-0027) — never what the request says. Empty when internal TLS is disabled (dev) and
	// for events written before ADR-0027.
	Emitter string

	// KeyID names the chain key whose HMAC is Hash (HashV3, ADR-0027); empty before.
	KeyID string
}

// ChainReader reads the chain event by event. An error of the database itself wraps
// ErrAuditStoreUnavailable; an event that cannot be decoded does not: it was altered.
type ChainReader interface {
	// EventsFrom visits, in order, the event id and those that follow it: none if the chain does not
	// hold it, all of them when id is empty.
	EventsFrom(ctx context.Context, id string, visit func(*Event) error) error
	// EventsFromAtMost is EventsFrom, stopped after limit events: the rest is not even read.
	EventsFromAtMost(ctx context.Context, id string, limit int, visit func(*Event) error) error
	// HashOf finds the hash of one event; nil when the chain does not hold it.
	HashOf(ctx context.Context, id string) ([]byte, error)
}

const (
	HashV1 = 1 // legacy: fields concatenated without framing — verified, never written
	HashV2 = 2 // ADR-0026: a domain tag, then each field framed by its length — verified, never written
	HashV3 = 3 // current, ADR-0027: v2's framing, plus emitter and key id, under an HMAC with the chain key
	HashV4 = 4 // ADR-0068: v3 plus bounded, deterministically framed event details
)

// ErrInvalidEvent is returned for an event no emitter can mean (ADR-0025): a field that is
// missing, too long, not UTF-8, carrying a control character, or an action or resource type
// outside their alphabet. Nothing of it is appended to the chain.
const SessionAlertOutboxCapacity = 4096

var (
	ErrInvalidEvent = errors.New("invalid event")
	// ErrChainHeadMoved: the event was signed on a head that is no longer the last event — another
	// process appended one meanwhile. Nothing was written; it may be signed again on the new head.
	ErrChainHeadMoved = errors.New("the head of the audit chain moved: nothing written")
	// ErrAuditStoreUnavailable: the database did not answer. It says nothing of what the chain holds.
	ErrAuditStoreUnavailable = errors.New("the audit database cannot be read")
	// ErrEventRequestConflict: a request already used does not lead to the event it asks for (ADR-0247).
	ErrEventRequestConflict           = errors.New("audit event request conflict")
	ErrSessionAlertOutboxFull         = errors.New("session alert detection outbox full")
	ErrRecordingCheckpointConflict    = errors.New("recording checkpoint idempotency conflict")
	ErrRecordingCheckpointUnavailable = errors.New("recording checkpoint persistence unavailable")
	ErrRecordingCheckpointNotFound    = errors.New("recording checkpoint not found")
	ErrRecordingCheckpointMismatch    = errors.New("recording checkpoint does not match recording head")
)
