-- ADR-0206 §2 : la prise en main d'une session demande son propre second facteur. Son action
-- manquait ici et dans le domaine : aucune prise en main ne pouvait être demandée.
ALTER TABLE mfa_action_challenges DROP CONSTRAINT IF EXISTS mfa_action_challenges_action_check;
ALTER TABLE mfa_action_challenges ADD CONSTRAINT mfa_action_challenges_action_check CHECK (
    (action IN ('secret:inject', 'secret:paste', 'session:observe', 'session:takeover')
        AND protocol IN ('ssh', 'vnc', 'rdp') AND target = '' AND request_digest = '')
    OR
    (action IN ('directory:user:create', 'directory:user:update', 'directory:user:enable', 'directory:user:reset')
        AND session_id = '' AND account_id = '' AND protocol = ''
        AND target <> '' AND request_digest ~ '^[0-9a-f]{64}$')
);

ALTER TABLE mfa_action_grants DROP CONSTRAINT IF EXISTS mfa_action_grants_action_check;
ALTER TABLE mfa_action_grants ADD CONSTRAINT mfa_action_grants_action_check
    CHECK (action IN ('secret:inject', 'secret:paste', 'session:observe', 'session:takeover'));
