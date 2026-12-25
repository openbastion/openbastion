-- ADR-0234: every revision of a session is kept, signed, until the Audit Service attested it, so that a
-- session changed several times during an outage of the Audit Service is attested in order afterwards.
-- An entry holds digests only; its MAC is under the key PostgreSQL never holds (ADR-0116 §2).
CREATE TABLE IF NOT EXISTS session_metadata_unattested (
    session_id      TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
    revision        BIGINT NOT NULL CHECK (revision > 0),
    previous_sha256 BYTEA NOT NULL CHECK (octet_length(previous_sha256) = 32),
    metadata_sha256 BYTEA NOT NULL CHECK (octet_length(metadata_sha256) = 32),
    key_id          TEXT NOT NULL,
    mac             BYTEA NOT NULL CHECK (octet_length(mac) = 32),
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (session_id, revision)
);
