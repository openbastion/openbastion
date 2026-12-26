-- ADR-0206: explicit, visible, attributed and bounded administrative takeover.
-- The optional state tail is signed in sessions; absence preserves legacy MAC encoding.
ALTER TABLE sessions
    ADD COLUMN IF NOT EXISTS takeover_request_id TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS takeover_state_digest BYTEA;

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conname = 'sessions_takeover_state_digest_shape'
          AND conrelid = 'sessions'::regclass
    ) THEN
        ALTER TABLE sessions
            ADD CONSTRAINT sessions_takeover_state_digest_shape
            CHECK (
                (takeover_request_id = '' AND takeover_state_digest IS NULL)
                OR (
                    takeover_request_id ~ '^tak_[0-9a-f]{32}$'
                    AND takeover_state_digest IS NOT NULL
                    AND octet_length(takeover_state_digest) = 32
                )
            );
    END IF;
END $$;

CREATE TABLE IF NOT EXISTS session_takeover_requests (
    id                  TEXT PRIMARY KEY CHECK (id ~ '^tak_[0-9a-f]{32}$'),
    session_id          TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    admin_user_id       TEXT NOT NULL,
    requester_user_id   TEXT NOT NULL,
    account_id          TEXT NOT NULL,
    protocol            TEXT NOT NULL CHECK (protocol IN ('rdp', 'vnc')),
    mode                TEXT NOT NULL CHECK (mode IN ('shared', 'exclusive')),
    status              TEXT NOT NULL CHECK (status IN (
        'pending_consent', 'approved', 'rejected', 'notification_required',
        'active', 'ended', 'expired', 'revoked'
    )),
    consent_mode        TEXT NOT NULL CHECK (consent_mode IN ('explicit', 'notification_only')),
    justification       TEXT NOT NULL CHECK (octet_length(justification) BETWEEN 10 AND 1024),
    ticket_reference    TEXT NOT NULL CHECK (
        octet_length(ticket_reference) BETWEEN 1 AND 128
        AND ticket_reference ~ '^[A-Za-z0-9][A-Za-z0-9._:/-]*$'
    ),
    duration_minutes    SMALLINT NOT NULL CHECK (duration_minutes BETWEEN 1 AND 15),
    requested_at        TIMESTAMPTZ NOT NULL,
    expires_at          TIMESTAMPTZ NOT NULL,
    takeover_expires_at TIMESTAMPTZ,
    lease_id            TEXT,
    decided_at          TIMESTAMPTZ,
    ended_at            TIMESTAMPTZ,
    consumed_seconds    INTEGER NOT NULL DEFAULT 0 CHECK (consumed_seconds BETWEEN 0 AND 900),
    overrun_seconds     INTEGER NOT NULL DEFAULT 0 CHECK (overrun_seconds BETWEEN 0 AND 900),
    end_reason_code     TEXT CHECK (end_reason_code IS NULL OR end_reason_code ~ '^[a-z][a-z0-9_]{0,63}$'),
    revision            BIGINT NOT NULL DEFAULT 1 CHECK (revision > 0),
    UNIQUE (session_id, id),
    CHECK (admin_user_id <> requester_user_id),
    CHECK (expires_at > requested_at),
    CHECK (takeover_expires_at IS NULL OR (takeover_expires_at > requested_at AND takeover_expires_at <= expires_at)),
    CHECK ((status IN ('approved','rejected','active') AND decided_at IS NOT NULL) OR status NOT IN ('approved','rejected','active')),
    CHECK ((status = 'active' AND takeover_expires_at IS NOT NULL) OR status <> 'active'),
    CHECK ((status IN ('pending_consent','notification_required','approved','rejected') AND takeover_expires_at IS NULL) OR status NOT IN ('pending_consent','notification_required','approved','rejected')),
    CHECK ((status IN ('ended','expired','revoked') AND ended_at IS NOT NULL AND end_reason_code IS NOT NULL) OR status NOT IN ('ended','expired','revoked')),
    CHECK ((status NOT IN ('ended','expired','revoked') AND ended_at IS NULL) OR status IN ('ended','expired','revoked')),
    CHECK ((status = 'pending_consent' AND consent_mode = 'explicit') OR status <> 'pending_consent'),
    CHECK ((status = 'notification_required' AND consent_mode = 'notification_only') OR status <> 'notification_required'),
    CHECK ((status = 'rejected' AND consent_mode = 'explicit') OR status <> 'rejected')
);

CREATE UNIQUE INDEX IF NOT EXISTS session_takeover_one_pending_or_active_idx
    ON session_takeover_requests (session_id)
    WHERE status IN ('pending_consent', 'approved', 'notification_required', 'active');
