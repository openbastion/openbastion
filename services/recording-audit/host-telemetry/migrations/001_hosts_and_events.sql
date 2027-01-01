-- ADR-0251 (a): the hosts a Security Agent watches, and what it saw there. Neither a secret nor an account
-- of OpenBastion is here, and nothing here is proof: the audit chain is elsewhere.
CREATE TABLE IF NOT EXISTS monitored_hosts (
    id                TEXT PRIMARY KEY,
    name              TEXT NOT NULL,
    site              TEXT NOT NULL DEFAULT '',   -- of the accounts that target it; empty: reached directly
    addresses         JSONB NOT NULL,             -- as those accounts name them
    key_sha256        TEXT NOT NULL DEFAULT '',   -- of its agent's public key; empty until it enrols
    token_sha256      TEXT NOT NULL DEFAULT '',   -- of its enrolment token; empty once used
    token_expires_at  TIMESTAMPTZ,
    created_by        TEXT NOT NULL,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    enrolled_at       TIMESTAMPTZ,
    revoked_by        TEXT NOT NULL DEFAULT '',
    revoked_at        TIMESTAMPTZ,
    -- Where its agent is: the events follow one another, and the last batch is known by its content.
    last_event        BIGINT NOT NULL DEFAULT 0,
    last_batch_sha256 TEXT NOT NULL DEFAULT '',
    last_batch_at     TIMESTAMPTZ,
    last_seen_at      TIMESTAMPTZ,
    silent            BOOLEAN NOT NULL DEFAULT false,
    agent_version     TEXT NOT NULL DEFAULT '',   -- as the agent says, like the two below
    agent_arch        TEXT NOT NULL DEFAULT '',
    behind_seconds    INTEGER NOT NULL DEFAULT 0,
    -- What it may still send now, and since when that was counted.
    budget            DOUBLE PRECISION NOT NULL DEFAULT 20000,
    budget_at         TIMESTAMPTZ NOT NULL DEFAULT now()
);
-- A name may serve again once its agent is revoked; a key never does.
CREATE UNIQUE INDEX IF NOT EXISTS uq_monitored_hosts_name ON monitored_hosts (name) WHERE revoked_at IS NULL;
CREATE UNIQUE INDEX IF NOT EXISTS uq_monitored_hosts_key ON monitored_hosts (key_sha256) WHERE key_sha256 <> '';
CREATE UNIQUE INDEX IF NOT EXISTS uq_monitored_hosts_token ON monitored_hosts (token_sha256) WHERE token_sha256 <> '';

CREATE SEQUENCE IF NOT EXISTS host_events_id_seq;

-- One partition a day, by the date of arrival, which no agent chooses: the service makes those of the days
-- to come, and removes whole those that are past their term.
CREATE TABLE IF NOT EXISTS host_events (
    id           BIGINT NOT NULL DEFAULT nextval('host_events_id_seq'),
    received_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    host_id      TEXT NOT NULL,
    number       BIGINT NOT NULL,                 -- its place in what that agent sent
    kind         TEXT NOT NULL,
    at           TIMESTAMPTZ NOT NULL,            -- the host's clock, like the next
    until        TIMESTAMPTZ,
    account      TEXT NOT NULL DEFAULT '',
    target       TEXT NOT NULL DEFAULT '',
    method       TEXT NOT NULL DEFAULT '',
    address      TEXT NOT NULL DEFAULT '',
    port         INTEGER NOT NULL DEFAULT 0,
    key          TEXT NOT NULL DEFAULT '',
    session      TEXT NOT NULL DEFAULT '',
    program      TEXT NOT NULL DEFAULT '',
    refused      BOOLEAN NOT NULL DEFAULT false,
    reason       TEXT NOT NULL DEFAULT '',
    count        INTEGER NOT NULL DEFAULT 0
) PARTITION BY RANGE (received_at);
CREATE INDEX IF NOT EXISTS ix_host_events_at ON host_events (at DESC, id DESC);
CREATE INDEX IF NOT EXISTS ix_host_events_host ON host_events (host_id, at DESC, id DESC);

-- What is to be said on the audit trail, and when it last was. The trail may not answer: it waits here.
CREATE TABLE IF NOT EXISTS host_alerts (
    host_id    TEXT NOT NULL REFERENCES monitored_hosts(id),
    action     TEXT NOT NULL,
    details    JSONB NOT NULL,
    raised_at  TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp(),
    told_at    TIMESTAMPTZ,
    PRIMARY KEY (host_id, action)
);
