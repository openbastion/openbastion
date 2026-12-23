-- ADR-0223, incrément (b) : un autre service signale un changement qui a pu retirer un droit. La
-- demande est gardée une fois par émetteur (un `kind` a un seul émetteur) et `cause_event_id` ; elle
-- ne porte aucune décision et n'accorde rien.
CREATE TABLE IF NOT EXISTS session_reevaluation_requests (
    kind           TEXT NOT NULL CHECK (kind IN ('policy', 'user', 'account')),
    cause_event_id TEXT NOT NULL,
    subject        TEXT NOT NULL,
    received_at    TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (kind, cause_event_id)
);
CREATE INDEX IF NOT EXISTS session_reevaluation_requests_received_idx ON session_reevaluation_requests (received_at);

-- Le dernier changement signalé pour la session et pas encore suivi d'une réponse (`kind:id`), puis,
-- une fois la session coupée, celui qui l'a fait réévaluer. Vide : aucun.
ALTER TABLE session_reevaluations ADD COLUMN IF NOT EXISTS change_ref TEXT NOT NULL DEFAULT '';
