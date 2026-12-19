-- ADR-0205: durable signed-audit delivery for post-transition Shadow lifecycle events.
-- The outbox intentionally has no FK to sessions: deleting a session must not erase
-- an audit obligation that has not yet been acknowledged by Audit Service.
CREATE TABLE IF NOT EXISTS session_shadow_audit_outbox (
    event_id       TEXT PRIMARY KEY,
    actor_id       TEXT NOT NULL,
    action         TEXT NOT NULL,
    resource_type  TEXT NOT NULL,
    resource_id    TEXT NOT NULL,
    details        JSONB NOT NULL DEFAULT '{}'::jsonb,
    success        BOOLEAN NOT NULL,
    attempts       INTEGER NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    due_at         TIMESTAMPTZ NOT NULL DEFAULT now(),
    lease_until    TIMESTAMPTZ,
    lease_token    TEXT,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK ((lease_until IS NULL) = (lease_token IS NULL))
);
CREATE INDEX IF NOT EXISTS session_shadow_audit_outbox_due_idx
    ON session_shadow_audit_outbox (due_at, event_id);
