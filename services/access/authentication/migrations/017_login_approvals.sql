-- ADR-0179: number-matched approvals of an in-progress login, only two minutes.
ALTER TABLE mfa_challenges
    ADD COLUMN IF NOT EXISTS push_requests INTEGER NOT NULL DEFAULT 0
    CHECK (push_requests >= 0 AND push_requests <= 3);

CREATE TABLE IF NOT EXISTS mfa_login_approvals (
    id              TEXT PRIMARY KEY,
    user_id         TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    challenge_hash  BYTEA NOT NULL UNIQUE CHECK (octet_length(challenge_hash) = 32),
    number_hash     BYTEA NOT NULL CHECK (octet_length(number_hash) = 32),
    application     TEXT NOT NULL CHECK (application IN ('admin', 'user', 'unknown')),
    source_address  TEXT NOT NULL,
    requested_at    TIMESTAMPTZ NOT NULL,
    expires_at      TIMESTAMPTZ NOT NULL CHECK (expires_at > requested_at),
    last_polled_at  TIMESTAMPTZ,
    status          TEXT NOT NULL CHECK (status IN ('pending', 'deciding', 'approved', 'denied')),
    decision_claim  BYTEA,
    approved_by     TEXT,
    CHECK ((status = 'deciding') = (decision_claim IS NOT NULL))
);
CREATE UNIQUE INDEX IF NOT EXISTS mfa_login_approvals_one_pending_per_user
    ON mfa_login_approvals (user_id) WHERE status IN ('pending', 'deciding');
CREATE INDEX IF NOT EXISTS mfa_login_approvals_expiry_idx
    ON mfa_login_approvals (expires_at);
