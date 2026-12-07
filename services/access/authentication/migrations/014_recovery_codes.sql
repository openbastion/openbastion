-- ADR-0177 : les codes de récupération. Pour chaque code, seulement son HMAC-SHA256 sous une clé
-- dérivée de MFA_SECRET_KEY_HEX, l'identifiant du compte dans le message : la base seule ne permet
-- ni de retrouver un code ni de le copier sur un autre compte. Un code utilisé garde sa ligne
-- (used_at) jusqu'à la génération suivante, qui remplace tout.
CREATE TABLE IF NOT EXISTS mfa_recovery_codes (
    user_id    TEXT NOT NULL,
    code_hash  BYTEA NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    used_at    TIMESTAMPTZ,
    PRIMARY KEY (user_id, code_hash)
);

-- La preuve de second facteur qui précède une génération est un défi de plus, du genre
-- « recovery_codes » : jamais un défi de connexion, et l'inverse.
ALTER TABLE mfa_challenges DROP CONSTRAINT IF EXISTS mfa_challenges_kind_check;
ALTER TABLE mfa_challenges ADD CONSTRAINT mfa_challenges_kind_check
    CHECK (kind IN ('required', 'enrollment_required', 'recovery_codes'));
