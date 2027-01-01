-- ADR-0252 : un secret révoqué ou fini qui sert encore, à la minute près ; et le silence déjà dit d'un
-- fournisseur, jusqu'à sa prochaine requête. `since` est sa dernière requête au secret valable ; vide :
-- il n'a jamais appelé.
ALTER TABLE scim_tokens ADD COLUMN IF NOT EXISTS refused_at TIMESTAMPTZ;
CREATE TABLE IF NOT EXISTS scim_silences (
    provider TEXT PRIMARY KEY,
    reason TEXT NOT NULL CHECK (reason IN ('no_request', 'secret_refused', 'no_secret')),
    since TIMESTAMPTZ,
    told_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
