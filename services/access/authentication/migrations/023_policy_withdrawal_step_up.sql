-- ADR-0231 : retirer une politique qui refuse rend un accès, et demande un second facteur lié à cette
-- politique et à ce motif. Comme un geste sur un compte (021), le défi porte une cible et une empreinte.
ALTER TABLE mfa_action_challenges DROP CONSTRAINT IF EXISTS mfa_action_challenges_action_check;
ALTER TABLE mfa_action_challenges ADD CONSTRAINT mfa_action_challenges_action_check CHECK (
    (action IN ('secret:inject', 'secret:paste', 'session:observe', 'session:takeover')
        AND protocol IN ('ssh', 'vnc', 'rdp') AND target = '' AND request_digest = '')
    OR
    (action IN ('directory:user:create', 'directory:user:update', 'directory:user:enable', 'directory:user:reset', 'authz:policy:withdraw')
        AND session_id = '' AND account_id = '' AND protocol = ''
        AND target <> '' AND request_digest ~ '^[0-9a-f]{64}$')
);
