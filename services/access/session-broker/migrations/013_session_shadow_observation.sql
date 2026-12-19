-- ADR-0205: the current Shadow request and cumulative budget are bound to the signed
-- session metadata. Old sessions keep an absent optional tail and retain their old MAC.
ALTER TABLE sessions
    ADD COLUMN IF NOT EXISTS shadow_request_id TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS shadow_state_digest BYTEA;

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conname = 'sessions_shadow_state_digest_shape'
          AND conrelid = 'sessions'::regclass
    ) THEN
        ALTER TABLE sessions
            ADD CONSTRAINT sessions_shadow_state_digest_shape
            CHECK (
                (shadow_request_id = '' AND shadow_state_digest IS NULL)
                OR (
                    shadow_request_id ~ '^shd_[0-9a-f]{32}$'
                    AND shadow_state_digest IS NOT NULL
                    AND octet_length(shadow_state_digest) = 32
                )
            );
    END IF;
END $$;

CREATE TABLE IF NOT EXISTS session_shadow_requests (
    id                  TEXT PRIMARY KEY CHECK (id ~ '^shd_[0-9a-f]{32}$'),
    session_id          TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    observer_user_id    TEXT NOT NULL,
    requester_user_id   TEXT NOT NULL,
    account_id          TEXT NOT NULL,
    protocol            TEXT NOT NULL CHECK (protocol IN ('rdp', 'vnc')),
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
    duration_minutes    SMALLINT NOT NULL CHECK (duration_minutes BETWEEN 1 AND 60),
    requested_at        TIMESTAMPTZ NOT NULL,
    expires_at          TIMESTAMPTZ NOT NULL,
    observation_expires_at TIMESTAMPTZ,
    decided_at          TIMESTAMPTZ,
    ended_at            TIMESTAMPTZ,
    consumed_seconds    INTEGER NOT NULL DEFAULT 0 CHECK (consumed_seconds BETWEEN 0 AND 3600),
    overrun_seconds     INTEGER NOT NULL DEFAULT 0 CHECK (overrun_seconds BETWEEN 0 AND 3600),
    end_reason_code     TEXT CHECK (end_reason_code IS NULL OR end_reason_code ~ '^[a-z][a-z0-9_]{0,63}$'),
    revision            BIGINT NOT NULL DEFAULT 1 CHECK (revision > 0),
    UNIQUE (session_id, id),
    CHECK (observer_user_id <> requester_user_id),
    CHECK (expires_at > requested_at),
    CHECK (observation_expires_at IS NULL OR (observation_expires_at > requested_at AND observation_expires_at <= expires_at)),
    CHECK ((status IN ('approved','rejected','active') AND decided_at IS NOT NULL) OR status NOT IN ('approved','rejected','active')),
    CHECK ((status = 'active' AND observation_expires_at IS NOT NULL) OR status <> 'active'),
    CHECK ((status IN ('pending_consent','notification_required','approved','rejected') AND observation_expires_at IS NULL) OR status NOT IN ('pending_consent','notification_required','approved','rejected')),
    CHECK ((status IN ('ended','expired','revoked') AND ended_at IS NOT NULL AND end_reason_code IS NOT NULL) OR status NOT IN ('ended','expired','revoked')),
    CHECK ((status NOT IN ('ended','expired','revoked') AND ended_at IS NULL) OR status IN ('ended','expired','revoked')),
    CHECK ((status = 'pending_consent' AND consent_mode = 'explicit') OR status <> 'pending_consent'),
    CHECK ((status = 'notification_required' AND consent_mode = 'notification_only') OR status <> 'notification_required'),
    CHECK ((status = 'rejected' AND consent_mode = 'explicit') OR status <> 'rejected')
);

CREATE UNIQUE INDEX IF NOT EXISTS session_shadow_one_pending_or_active_idx
    ON session_shadow_requests (session_id)
    WHERE status IN ('pending_consent', 'approved', 'notification_required', 'active');
CREATE INDEX IF NOT EXISTS session_shadow_observer_recent_idx
    ON session_shadow_requests (observer_user_id, requested_at DESC, id DESC);

CREATE TABLE IF NOT EXISTS session_shadow_budgets (
    session_id          TEXT PRIMARY KEY REFERENCES sessions(id) ON DELETE CASCADE,
    consumed_seconds    INTEGER NOT NULL DEFAULT 0 CHECK (consumed_seconds BETWEEN 0 AND 3600),
    reserved_seconds    INTEGER NOT NULL DEFAULT 0 CHECK (reserved_seconds BETWEEN 0 AND 3600),
    reserved_request_id TEXT,
    active_request_id   TEXT,
    active_since        TIMESTAMPTZ,
    revision            BIGINT NOT NULL DEFAULT 1 CHECK (revision > 0),
    CHECK ((reserved_request_id IS NULL) = (reserved_seconds = 0)),
    CHECK ((active_request_id IS NULL) = (active_since IS NULL)),
    CHECK (active_request_id IS NULL OR active_request_id = reserved_request_id),
    CHECK (consumed_seconds + reserved_seconds <= 3600),
    FOREIGN KEY (session_id, reserved_request_id)
        REFERENCES session_shadow_requests(session_id, id),
    FOREIGN KEY (session_id, active_request_id)
        REFERENCES session_shadow_requests(session_id, id)
);
