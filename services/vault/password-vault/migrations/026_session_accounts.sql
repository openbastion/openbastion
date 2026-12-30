-- ADR-0240 (b): the accounts made on databases for one session each. A role is written here before it
-- exists on the target, and its line goes once the target has confirmed that it no longer does and the
-- audit has it. No password is ever written.
CREATE TABLE IF NOT EXISTS vault_session_accounts (
    role             TEXT PRIMARY KEY CHECK (role ~ '^ob_[0-9a-f]{32}$'),
    account_id       TEXT NOT NULL REFERENCES privileged_accounts(id), -- never deleted under a role
    session_id       TEXT NOT NULL,
    operator_id      TEXT NOT NULL,
    profile          TEXT NOT NULL,
    state            TEXT NOT NULL CHECK (state IN ('creating', 'active', 'removing', 'removed')),
    ends_at          TIMESTAMPTZ NOT NULL,
    created_at       TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- When the sweep looks at it, whatever its state: a creation nobody finished, the end of the
    -- session, the next attempt at a removal, an event the audit has not taken.
    next_attempt_at  TIMESTAMPTZ NOT NULL,
    removing_since   TIMESTAMPTZ,
    attempts         INT NOT NULL DEFAULT 0,
    last_error       TEXT NOT NULL DEFAULT '',
    alerted_at       TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS idx_vault_session_accounts_due ON vault_session_accounts (next_attempt_at);
CREATE INDEX IF NOT EXISTS idx_vault_session_accounts_session ON vault_session_accounts (session_id);
CREATE INDEX IF NOT EXISTS idx_vault_session_accounts_account ON vault_session_accounts (account_id);

-- What a scope says of the session it is for, when an account is to be made for it: whose it is, and
-- when it ends. session_ended closes a scope of a session that is over, redeemed or not.
ALTER TABLE vault_scope_grants
    ADD COLUMN IF NOT EXISTS operator_id TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS session_ends_at TIMESTAMPTZ,
    ADD COLUMN IF NOT EXISTS session_ended BOOLEAN NOT NULL DEFAULT false;
CREATE INDEX IF NOT EXISTS idx_vault_scope_grants_session
    ON vault_scope_grants (session_id) WHERE session_ends_at IS NOT NULL;
