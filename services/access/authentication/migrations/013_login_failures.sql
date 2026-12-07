-- ADR-0181 : le serveur compte les échecs de connexion par identifiant saisi, qu'un compte existe ou
-- non, et verrouille l'identifiant au seuil. L'identifiant n'est jamais gardé en clair : seulement
-- son HMAC-SHA256 sous une clé du service. Une ligne d'une fenêtre passée, sans verrou en cours, est
-- supprimée par la purge périodique (index sur window_started_at).
CREATE TABLE IF NOT EXISTS login_failures (
    identifier_mac    BYTEA PRIMARY KEY,
    failures          INTEGER NOT NULL,
    window_started_at TIMESTAMPTZ NOT NULL,
    locked_until      TIMESTAMPTZ
);
CREATE INDEX IF NOT EXISTS login_failures_window_idx ON login_failures (window_started_at);
