-- ADR-0229, incrément (b) : la relecture de chaque annuaire entre deux connexions. Une ligne par
-- annuaire : la réplique qui avance next_at est celle qui le relit. Aucun secret.
CREATE TABLE IF NOT EXISTS directory_resyncs (
    identity_provider TEXT PRIMARY KEY,
    next_at           TIMESTAMPTZ NOT NULL,
    -- L'alerte en cours : pourquoi les dernières passes n'appliquent rien, et quand on l'a dit.
    -- Vide : la dernière passe a tout appliqué.
    alert             TEXT NOT NULL DEFAULT '',
    alerted_at        TIMESTAMPTZ
);
