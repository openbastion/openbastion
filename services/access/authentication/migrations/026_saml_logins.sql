-- ADR-0243 : ce qu'une assertion SAML vérifiée a dit, entre la réponse du fournisseur et la page qui
-- finit la connexion. Une minute, pris une fois (DELETE ... RETURNING), sous l'empreinte du code.
CREATE TABLE IF NOT EXISTS saml_logins (
    code_hash BYTEA PRIMARY KEY,
    provider TEXT NOT NULL,
    application TEXT NOT NULL,
    browser_challenge TEXT NOT NULL,
    subject TEXT NOT NULL,
    display_name TEXT NOT NULL,
    roles TEXT[] NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX IF NOT EXISTS saml_logins_expires_idx ON saml_logins (expires_at);
