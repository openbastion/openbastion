-- ADR-0225, incrément (a) : les événements d'audit dus. Un `deny` retire un accès et n'attend pas l'Audit
-- Service, mais son événement est écrit dans la même transaction, puis envoyé jusqu'à acceptation.
-- La politique d'amorçage suit le même chemin : l'audit peut démarrer après ce service. Aucun secret.
CREATE TABLE IF NOT EXISTS authorization_audit_owed (
    seq             BIGSERIAL PRIMARY KEY,
    actor_id        TEXT NOT NULL,
    action          TEXT NOT NULL,
    resource_type   TEXT NOT NULL,
    resource_id     TEXT NOT NULL,
    details         JSONB NOT NULL,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS authorization_audit_owed_due_idx ON authorization_audit_owed (next_attempt_at, seq);
