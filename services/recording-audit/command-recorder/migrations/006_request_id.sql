-- ADR-0245: a batch sent again is recognised, never written twice. The key lives on the outbox row,
-- which the entries' own transaction writes, one per session and batch. The digest is keyed with the
-- session's key: a plain one would let whoever reads the table guess a short command.
-- Both columns stay empty for the rows written before, and by a recorder that does not know them.
ALTER TABLE recording_checkpoint_outbox
    ADD COLUMN IF NOT EXISTS request_id TEXT,
    ADD COLUMN IF NOT EXISTS request_digest BYTEA
        CHECK ((request_id IS NULL) = (request_digest IS NULL) AND (request_digest IS NULL OR octet_length(request_digest) = 32));
CREATE UNIQUE INDEX IF NOT EXISTS recording_checkpoint_outbox_request_idx
    ON recording_checkpoint_outbox (session_id, request_id) WHERE request_id IS NOT NULL;
