-- ADR-0242 (a): what the watched namespaces of a cluster declare, and what an administrator decided of
-- it. A declaration is not an account: nothing here is read when a session opens.
CREATE TABLE IF NOT EXISTS vault_target_declarations (
    namespace         TEXT NOT NULL,
    name              TEXT NOT NULL,
    digest            TEXT NOT NULL,             -- of what it says; what an administrator read is this
    content           JSONB NOT NULL,
    problem           TEXT NOT NULL DEFAULT '',  -- why it cannot be adopted; its content is then empty
    gone              BOOLEAN NOT NULL DEFAULT false,
    account_id        TEXT REFERENCES privileged_accounts(id),
    adopted_digest    TEXT NOT NULL DEFAULT '',
    dismissed_digest  TEXT NOT NULL DEFAULT '',
    changed_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (namespace, name)
);
CREATE INDEX IF NOT EXISTS idx_vault_target_declarations_account
    ON vault_target_declarations (account_id) WHERE account_id IS NOT NULL;

-- The last time each namespace was read whole, and why it could not be since.
CREATE TABLE IF NOT EXISTS vault_target_namespaces (
    namespace    TEXT PRIMARY KEY,
    read_at      TIMESTAMPTZ,
    problem      TEXT NOT NULL DEFAULT '',
    reported_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);
