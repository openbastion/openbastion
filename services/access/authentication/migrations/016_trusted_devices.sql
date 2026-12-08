-- ADR-0178: trust is a browser-profile bearer cookie. Only its SHA-256 is kept;
-- the raw 256-bit token never enters PostgreSQL, the audit, or application logs.
CREATE TABLE IF NOT EXISTS trusted_devices (
    id            BYTEA PRIMARY KEY CHECK (octet_length(id) = 16),
    user_id       TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    token_hash    BYTEA NOT NULL UNIQUE CHECK (octet_length(token_hash) = 32),
    name          TEXT NOT NULL,
    created_at    TIMESTAMPTZ NOT NULL,
    expires_at    TIMESTAMPTZ NOT NULL CHECK (expires_at > created_at),
    last_used_at  TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS trusted_devices_user_created_idx
    ON trusted_devices (user_id, created_at, id);
CREATE INDEX IF NOT EXISTS trusted_devices_expiry_idx
    ON trusted_devices (expires_at);
