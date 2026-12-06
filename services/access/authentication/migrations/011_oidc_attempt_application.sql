-- ADR-0169 : une connexion OIDC en cours retient l'application qui l'a ouverte. Le code ne
-- s'échange qu'avec l'URL de retour de cette application, et seule sa page de retour la termine.
-- Les tentatives existantes sont celles de l'Admin UI, la seule application qui en ouvrait.
ALTER TABLE oidc_login_attempts ADD COLUMN IF NOT EXISTS application TEXT NOT NULL DEFAULT 'admin-ui';
