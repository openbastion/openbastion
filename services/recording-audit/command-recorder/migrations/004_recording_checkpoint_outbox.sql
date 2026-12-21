-- ADR-0218: a recording write and its external audit checkpoint are one local transaction.
-- The outbox survives process crashes; only an explicit Audit Service acknowledgement marks it delivered.
CREATE TABLE IF NOT EXISTS recording_checkpoint_outbox (
    operation_id TEXT PRIMARY KEY,
    session_id TEXT NOT NULL,
    last_sequence BIGINT NOT NULL CHECK (last_sequence >= 1),
    head_mac BYTEA NOT NULL CHECK (octet_length(head_mac) = 32),
    status TEXT NOT NULL CHECK (status IN ('pending', 'delivered')),
    attempts INTEGER NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    audit_event_id TEXT,
    last_error TEXT,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    delivered_at TIMESTAMPTZ,
    CHECK ((status = 'pending' AND audit_event_id IS NULL AND delivered_at IS NULL)
        OR (status = 'delivered' AND audit_event_id IS NOT NULL AND delivered_at IS NOT NULL))
);
CREATE INDEX IF NOT EXISTS idx_recording_checkpoint_outbox_due
    ON recording_checkpoint_outbox (next_attempt_at, created_at, operation_id)
    WHERE status = 'pending';
