-- ADR-0236 : un `allow` qui porte des conditions (horaire, réseau, second facteur) a sa propre table. Une
-- version antérieure du service, pendant une mise à jour progressive, ne la lit pas : elle n'accorde
-- rien, alors qu'une colonne de plus dans `policies` lui ferait accorder l'accès sans la condition.
-- `conditions` est leur forme canonique : la règle est unique avec elles.
CREATE TABLE IF NOT EXISTS policies_conditional (
    id                TEXT PRIMARY KEY,
    name              TEXT NOT NULL,
    role              TEXT NOT NULL,
    resource_pattern  TEXT NOT NULL,
    action_pattern    TEXT NOT NULL,
    effect            TEXT NOT NULL CHECK (effect = 'allow'),
    conditions        TEXT NOT NULL CHECK (conditions <> ''),
    created_by        TEXT,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT now(),
    CONSTRAINT policies_conditional_rule_key UNIQUE (role, resource_pattern, action_pattern, conditions)
);

-- Les conditions d'une politique retirée ; vide, elle n'en avait pas.
ALTER TABLE policies_withdrawn ADD COLUMN IF NOT EXISTS conditions TEXT NOT NULL DEFAULT '';
