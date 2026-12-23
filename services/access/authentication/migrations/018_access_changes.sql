-- ADR-0223, incrément (b) : boîte d'envoi vers le Session Broker. Les rôles d'un utilisateur changés y laisse une ligne,
-- dans la même transaction ; elle est effacée quand le Broker l'a acceptée, ou après une heure, quand
-- son balayage a déjà reposé la question pour chaque session. Aucune décision, aucun secret.
CREATE TABLE IF NOT EXISTS authentication_access_changes (
    id              TEXT PRIMARY KEY,
    subject         TEXT NOT NULL,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
