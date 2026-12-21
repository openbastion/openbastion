CREATE TABLE IF NOT EXISTS video_recording_intent_audit_outbox (
    event_id          TEXT PRIMARY KEY,
    intent_id         TEXT NOT NULL REFERENCES video_recording_segment_intents(intent_id),
    event_type        TEXT NOT NULL CHECK (event_type IN ('prepared', 'recovered', 'abandoned', 'integrity_failed')),
    session_id        TEXT NOT NULL,
    first_sequence    BIGINT NOT NULL CHECK (first_sequence > 0),
    last_sequence     BIGINT NOT NULL CHECK (last_sequence >= first_sequence),
    ciphertext_sha256 BYTEA NOT NULL CHECK (octet_length(ciphertext_sha256) = 32),
    status            TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'delivered')),
    attempts          INTEGER NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    next_attempt_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    lease_owner       TEXT,
    lease_until       TIMESTAMPTZ,
    last_error        TEXT,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    delivered_at      TIMESTAMPTZ,
    CHECK ((lease_owner IS NULL) = (lease_until IS NULL)),
    CHECK ((status = 'delivered') = (delivered_at IS NOT NULL))
);

CREATE INDEX IF NOT EXISTS video_recording_intent_audit_outbox_pending
    ON video_recording_intent_audit_outbox (next_attempt_at, created_at)
    WHERE status = 'pending';
