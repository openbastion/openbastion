-- ADR-0176 : une passkey, identifiant WebAuthn découvrable enrôlé avec la vérification de
-- l'utilisateur exigée, connecte sans mot de passe. Chaque clé dit son genre, et ses drapeaux de
-- sauvegarde (BE, BS) : une passkey synchronisée par son fournisseur se montre comme telle.
ALTER TABLE mfa_webauthn_credentials ADD COLUMN IF NOT EXISTS kind TEXT NOT NULL DEFAULT 'security-key';
ALTER TABLE mfa_webauthn_credentials DROP CONSTRAINT IF EXISTS mfa_webauthn_credentials_kind_check;
ALTER TABLE mfa_webauthn_credentials ADD CONSTRAINT mfa_webauthn_credentials_kind_check
    CHECK (kind IN ('security-key', 'passkey'));
ALTER TABLE mfa_webauthn_credentials ADD COLUMN IF NOT EXISTS backup_eligible BOOLEAN NOT NULL DEFAULT false;
ALTER TABLE mfa_webauthn_credentials ADD COLUMN IF NOT EXISTS backed_up BOOLEAN NOT NULL DEFAULT false;

-- Les connexions par passkey en cours : liées à aucun compte, chacune sert une fois. Seul le
-- SHA-256 du défi est gardé, avec la cérémonie attendue.
CREATE TABLE IF NOT EXISTS passkey_challenges (
    challenge_hash BYTEA PRIMARY KEY,
    session        BYTEA NOT NULL,
    expires_at     TIMESTAMPTZ NOT NULL
);
CREATE INDEX IF NOT EXISTS passkey_challenges_expires_idx ON passkey_challenges (expires_at);
