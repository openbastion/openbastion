-- ADR-0175 : chaque clé de sécurité porte le nom que son titulaire lui donne, pour la distinguer
-- des autres. Le nom ne décide de rien. Une clé enrôlée avant n'en a pas : la chaîne vide.
ALTER TABLE mfa_webauthn_credentials ADD COLUMN IF NOT EXISTS name TEXT NOT NULL DEFAULT '';
