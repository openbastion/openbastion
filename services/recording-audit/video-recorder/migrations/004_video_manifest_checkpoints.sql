-- ADR-0218: ordered cryptographic manifest for encrypted video segments.
ALTER TABLE video_recordings
    ADD COLUMN IF NOT EXISTS manifest_sequence BIGINT NOT NULL DEFAULT 0 CHECK (manifest_sequence >= 0),
    ADD COLUMN IF NOT EXISTS manifest_head BYTEA NOT NULL DEFAULT decode(repeat('00', 32), 'hex') CHECK (octet_length(manifest_head) = 32),
    ADD COLUMN IF NOT EXISTS manifest_status TEXT NOT NULL DEFAULT 'verified' CHECK (manifest_status IN ('verified', 'legacy-unanchored'));

-- Existing video segments have no historical manifest proof. Preserve them as unanchored.
UPDATE video_recordings r SET manifest_status = 'legacy-unanchored'
WHERE EXISTS (SELECT 1 FROM video_recording_segments s WHERE s.session_id = r.session_id);

CREATE TABLE IF NOT EXISTS video_recording_manifest (
    session_id TEXT NOT NULL REFERENCES video_recordings(session_id),
    manifest_sequence BIGINT NOT NULL CHECK (manifest_sequence >= 1),
    first_sequence BIGINT NOT NULL CHECK (first_sequence >= 1),
    last_sequence BIGINT NOT NULL CHECK (last_sequence >= first_sequence),
    object_key TEXT NOT NULL,
    ciphertext_sha256 BYTEA NOT NULL CHECK (octet_length(ciphertext_sha256) = 32),
    previous_digest BYTEA NOT NULL CHECK (octet_length(previous_digest) = 32),
    digest BYTEA NOT NULL CHECK (octet_length(digest) = 32),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (session_id, manifest_sequence),
    UNIQUE (session_id, first_sequence)
);

CREATE TABLE IF NOT EXISTS video_recording_checkpoint_outbox (
    operation_id TEXT PRIMARY KEY,
    session_id TEXT NOT NULL REFERENCES video_recordings(session_id),
    last_sequence BIGINT NOT NULL CHECK (last_sequence >= 1),
    head_digest BYTEA NOT NULL CHECK (octet_length(head_digest) = 32),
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
CREATE INDEX IF NOT EXISTS idx_video_recording_checkpoint_due
    ON video_recording_checkpoint_outbox (next_attempt_at, created_at, operation_id)
    WHERE status = 'pending';
