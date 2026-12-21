CREATE TABLE IF NOT EXISTS video_recording_segment_intents (
    intent_id          TEXT PRIMARY KEY,
    session_id         TEXT NOT NULL REFERENCES video_recordings(session_id),
    first_sequence     BIGINT NOT NULL CHECK (first_sequence > 0),
    last_sequence      BIGINT NOT NULL CHECK (last_sequence >= first_sequence),
    object_key         TEXT NOT NULL UNIQUE,
    ciphertext_sha256  BYTEA NOT NULL CHECK (octet_length(ciphertext_sha256) = 32),
    status             TEXT NOT NULL CHECK (status IN ('pending', 'completed', 'abandoned', 'integrity_failed')),
    attempts           INTEGER NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    next_attempt_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    lease_owner        TEXT,
    lease_until        TIMESTAMPTZ,
    last_error         TEXT,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    completed_at       TIMESTAMPTZ,
    CHECK ((lease_owner IS NULL) = (lease_until IS NULL)),
    CHECK ((status = 'completed') = (completed_at IS NOT NULL))
);

CREATE UNIQUE INDEX IF NOT EXISTS video_recording_segment_intents_active_sequence
    ON video_recording_segment_intents (session_id, first_sequence)
    WHERE status IN ('pending', 'integrity_failed');

CREATE INDEX IF NOT EXISTS video_recording_segment_intents_recovery
    ON video_recording_segment_intents (next_attempt_at, created_at)
    WHERE status = 'pending';

ALTER TABLE video_recording_segments
    ADD COLUMN IF NOT EXISTS write_intent_id TEXT;

ALTER TABLE video_recording_segments
    ADD CONSTRAINT video_recording_segments_write_intent_fk
    FOREIGN KEY (write_intent_id) REFERENCES video_recording_segment_intents(intent_id);

CREATE UNIQUE INDEX IF NOT EXISTS video_recording_segments_write_intent_unique
    ON video_recording_segments (write_intent_id)
    WHERE write_intent_id IS NOT NULL;
