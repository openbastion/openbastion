-- ADR-0244 : ce qu'un fournisseur d'identité annonce par SCIM. Une personne n'est pas un compte : elle
-- n'a aucun rôle, et rien ici ne permet d'en donner un.
CREATE TABLE IF NOT EXISTS scim_persons (
    id TEXT PRIMARY KEY,
    provider TEXT NOT NULL,
    -- Ce que le fournisseur signe à la connexion : c'est ce qui lie la personne à son compte.
    external_id TEXT NOT NULL CHECK (external_id <> ''),
    user_name TEXT NOT NULL,
    display_name TEXT NOT NULL,
    active BOOLEAN NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- Supprimée par son fournisseur : la marque reste, et la connexion est refusée.
    deleted_at TIMESTAMPTZ
);
CREATE UNIQUE INDEX IF NOT EXISTS scim_persons_external_id_idx ON scim_persons (provider, external_id);
CREATE UNIQUE INDEX IF NOT EXISTS scim_persons_user_name_idx ON scim_persons (provider, lower(user_name)) WHERE deleted_at IS NULL;

-- Le secret d'un fournisseur, par sa seule empreinte.
CREATE TABLE IF NOT EXISTS scim_tokens (
    id TEXT PRIMARY KEY,
    provider TEXT NOT NULL,
    token_hash BYTEA NOT NULL UNIQUE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    expires_at TIMESTAMPTZ NOT NULL,
    revoked_at TIMESTAMPTZ,
    expiry_told BOOLEAN NOT NULL DEFAULT false
);

-- L'identifiant sous lequel le fournisseur annonce le titulaire du compte, relevé à sa connexion ;
-- vide : c'est external_subject.
ALTER TABLE users ADD COLUMN IF NOT EXISTS announced_id TEXT NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS users_announced_idx ON users (identity_source, identity_provider, announced_id) WHERE announced_id <> '';
