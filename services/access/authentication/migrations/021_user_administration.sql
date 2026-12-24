-- ADR-0229, incrément (c) : l'administration des comptes par l'API publique.

-- Le code d'activation d'un compte local : un seul à la fois, gardé par son seul SHA-256.
CREATE TABLE IF NOT EXISTS user_activation_codes (
    user_id    TEXT PRIMARY KEY REFERENCES users(id) ON DELETE RESTRICT,
    code_hash  BYTEA NOT NULL CHECK (octet_length(code_hash) = 32),
    expires_at TIMESTAMPTZ NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Un défi d'action (ADR-0097) porte aussi sur un geste d'administration : lié à l'utilisateur visé
-- (son nom, pour une création) et à l'empreinte de la demande, jamais à une session.
-- « session:observe » manquait aux deux contraintes : aucune observation ne démarrait sur PostgreSQL.
ALTER TABLE mfa_action_challenges ADD COLUMN IF NOT EXISTS target TEXT NOT NULL DEFAULT '';
ALTER TABLE mfa_action_challenges ADD COLUMN IF NOT EXISTS request_digest TEXT NOT NULL DEFAULT '';
ALTER TABLE mfa_action_challenges DROP CONSTRAINT IF EXISTS mfa_action_challenges_protocol_check;
ALTER TABLE mfa_action_challenges DROP CONSTRAINT IF EXISTS mfa_action_challenges_action_check;
ALTER TABLE mfa_action_challenges ADD CONSTRAINT mfa_action_challenges_action_check CHECK (
    (action IN ('secret:inject', 'secret:paste', 'session:observe')
        AND protocol IN ('ssh', 'vnc', 'rdp') AND target = '' AND request_digest = '')
    OR
    (action IN ('directory:user:create', 'directory:user:update', 'directory:user:enable', 'directory:user:reset')
        AND session_id = '' AND account_id = '' AND protocol = ''
        AND target <> '' AND request_digest ~ '^[0-9a-f]{64}$')
);

ALTER TABLE mfa_action_grants DROP CONSTRAINT IF EXISTS mfa_action_grants_action_check;
ALTER TABLE mfa_action_grants ADD CONSTRAINT mfa_action_grants_action_check
    CHECK (action IN ('secret:inject', 'secret:paste', 'session:observe'));
