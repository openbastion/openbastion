-- ADR-0231 : une politique retirée quitte `policies` pour cette table, dans une seule instruction, avec
-- l'auteur, la date et le motif de son retrait. Aucune décision ne la lit : une version antérieure du
-- service, pendant une mise à jour progressive, n'applique donc pas une politique retirée.
CREATE TABLE IF NOT EXISTS policies_withdrawn (
    id                TEXT PRIMARY KEY,
    name              TEXT NOT NULL,
    role              TEXT NOT NULL,
    resource_pattern  TEXT NOT NULL,
    action_pattern    TEXT NOT NULL,
    effect            TEXT NOT NULL CHECK (effect IN ('allow','deny')),
    created_by        TEXT,
    created_at        TIMESTAMPTZ NOT NULL,
    withdrawn_by      TEXT NOT NULL,
    withdrawn_at      TIMESTAMPTZ NOT NULL DEFAULT now(),
    reason            TEXT NOT NULL
);
