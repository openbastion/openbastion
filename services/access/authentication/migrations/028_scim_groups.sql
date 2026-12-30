-- ADR-0244 (b) : les groupes qu'un fournisseur annonce, et la garde contre une coupure de masse. Un
-- groupe ne donne aucun rôle : il dit ce que perd quelqu'un qui le quitte.
CREATE TABLE IF NOT EXISTS scim_groups (
    id TEXT PRIMARY KEY,
    provider TEXT NOT NULL,
    external_id TEXT NOT NULL,          -- '' : le fournisseur n'en donne pas
    display_name TEXT NOT NULL CHECK (display_name <> ''),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX IF NOT EXISTS scim_groups_external_id_idx ON scim_groups (provider, external_id) WHERE external_id <> '';
CREATE UNIQUE INDEX IF NOT EXISTS scim_groups_display_name_idx ON scim_groups (provider, lower(display_name)) WHERE external_id = '';

CREATE TABLE IF NOT EXISTS scim_members (
    group_id TEXT NOT NULL REFERENCES scim_groups (id) ON DELETE CASCADE,
    person_id TEXT NOT NULL REFERENCES scim_persons (id) ON DELETE CASCADE,
    PRIMARY KEY (group_id, person_id)
);
CREATE INDEX IF NOT EXISTS scim_members_person_idx ON scim_members (person_id);

-- Les rôles qu'une personne vient de perdre, le temps qu'une connexion commencée avant soit finie ou
-- périmée : ce que son fournisseur avait signé alors ne les rend pas.
CREATE TABLE IF NOT EXISTS scim_withheld_roles (
    provider TEXT NOT NULL,
    external_id TEXT NOT NULL,
    role TEXT NOT NULL,
    until TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (provider, external_id, role)
);

-- La garde : depuis quand des coupures sont retenues, quand cela a été dit, et jusqu'à quand un
-- administrateur l'a levée.
CREATE TABLE IF NOT EXISTS scim_guards (
    provider TEXT PRIMARY KEY,
    held_at TIMESTAMPTZ,
    told_at TIMESTAMPTZ,
    confirmed_until TIMESTAMPTZ
);

-- La dernière fois que SCIM a retiré à un compte tous ses rôles.
ALTER TABLE users ADD COLUMN IF NOT EXISTS scim_cut_at TIMESTAMPTZ;
