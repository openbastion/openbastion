-- ADR-0229, incrément (a) : désactiver un utilisateur arrête tout ce qui portait son identité.

-- Compté à chaque désactivation et à chaque réactivation du compte. Chaque jeton porte celui du jour de son émission, et n'est
-- accepté que s'il est encore le même : réactiver le compte ne rend pas ses anciens jetons.
ALTER TABLE users ADD COLUMN IF NOT EXISTS token_epoch BIGINT NOT NULL DEFAULT 0;

-- Les événements d'audit dus : ce qui retire un accès n'attend pas l'Audit Service, mais son événement
-- est écrit dans la même transaction, puis envoyé jusqu'à acceptation. Aucun secret.
CREATE TABLE IF NOT EXISTS authentication_audit_owed (
    seq             BIGSERIAL PRIMARY KEY,
    actor_id        TEXT NOT NULL,
    action          TEXT NOT NULL,
    resource_type   TEXT NOT NULL,
    resource_id     TEXT NOT NULL,
    details         JSONB NOT NULL,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS authentication_audit_owed_due_idx ON authentication_audit_owed (next_attempt_at, seq);
