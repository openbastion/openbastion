-- ADR-0218: idempotency key and payload digest commit atomically with the signed audit event.
CREATE TABLE IF NOT EXISTS recording_checkpoint_idempotency (
    operation_id TEXT PRIMARY KEY,
    payload_digest BYTEA NOT NULL CHECK (octet_length(payload_digest) = 32),
    audit_event_id TEXT NOT NULL UNIQUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
