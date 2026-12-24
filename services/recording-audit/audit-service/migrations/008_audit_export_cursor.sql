-- ADR-0227 §1: how far the export to a SIEM has gone, one row per series. The events themselves are
-- not copied: audit_events is the queue.
CREATE TABLE IF NOT EXISTS audit_export_cursor (
    name               TEXT PRIMARY KEY,
    sequence           BIGINT NOT NULL CHECK (sequence >= 0),
    event_id           TEXT NOT NULL,             -- '' before the first event of the chain
    event_hash         BYTEA,
    event_hash_version INTEGER NOT NULL,
    announced_host     TEXT NOT NULL DEFAULT '',  -- the host audit.export_started was written for
    active             BOOLEAN NOT NULL DEFAULT TRUE,
    failing_since      TIMESTAMPTZ,
    reported_reason    TEXT NOT NULL DEFAULT '',  -- of audit.export_failing, '' when not written
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT now()
);
