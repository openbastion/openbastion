-- ADR-0250 (a): the remote sites, their agents and their keys. Neither a secret nor an account is here.
CREATE TABLE IF NOT EXISTS agent_sites (
    name         TEXT PRIMARY KEY,
    description  TEXT NOT NULL DEFAULT '',
    created_by   TEXT NOT NULL,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS agents (
    id                TEXT PRIMARY KEY,
    site              TEXT NOT NULL REFERENCES agent_sites(name),
    name              TEXT NOT NULL,
    key_sha256        TEXT NOT NULL DEFAULT '',  -- of its public key; empty until it enrols
    token_sha256      TEXT NOT NULL DEFAULT '',  -- of its enrolment token; empty once used
    token_expires_at  TIMESTAMPTZ,
    created_by        TEXT NOT NULL,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    enrolled_at       TIMESTAMPTZ,
    revoked_by        TEXT NOT NULL DEFAULT '',
    revoked_at        TIMESTAMPTZ
);
-- A name may serve again once its agent is revoked; a key never does.
CREATE UNIQUE INDEX IF NOT EXISTS uq_agents_site_name ON agents (site, name) WHERE revoked_at IS NULL;
CREATE UNIQUE INDEX IF NOT EXISTS uq_agents_key ON agents (key_sha256) WHERE key_sha256 <> '';
CREATE UNIQUE INDEX IF NOT EXISTS uq_agents_token ON agents (token_sha256) WHERE token_sha256 <> '';

-- What each running instance says of itself and of the agents connected to it, every few seconds.
CREATE TABLE IF NOT EXISTS agent_control_instances (
    name     TEXT PRIMARY KEY,
    seen_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS agent_presence (
    instance  TEXT NOT NULL REFERENCES agent_control_instances(name) ON DELETE CASCADE,
    agent_id  TEXT NOT NULL REFERENCES agents(id),
    waiting   INTEGER NOT NULL,
    tunnels   INTEGER NOT NULL,
    version   TEXT NOT NULL,
    arch      TEXT NOT NULL,
    since     TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (instance, agent_id)
);
