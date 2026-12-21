-- Command Recorder integrity chain (ADR-0218).
-- Existing encrypted rows remain explicitly unchained (NULL sequence/MAC);
-- new writes are chained and readers fail closed on mixed/legacy sessions.
ALTER TABLE session_command_entries
    ADD COLUMN IF NOT EXISTS sequence_no BIGINT,
    ADD COLUMN IF NOT EXISTS previous_mac BYTEA,
    ADD COLUMN IF NOT EXISTS integrity_mac BYTEA;

CREATE UNIQUE INDEX IF NOT EXISTS uq_session_command_entries_sequence
    ON session_command_entries (session_id, sequence_no)
    WHERE sequence_no IS NOT NULL;

CREATE TABLE IF NOT EXISTS session_recording_integrity (
    session_id TEXT PRIMARY KEY,
    last_sequence BIGINT NOT NULL CHECK (last_sequence >= 0),
    head_mac BYTEA NOT NULL CHECK (octet_length(head_mac) = 32),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
