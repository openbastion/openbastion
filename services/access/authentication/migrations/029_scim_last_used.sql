-- ADR-0244 (c) : quand un fournisseur a appelé pour la dernière fois avec ce secret, à la minute près.
-- Un fournisseur qui n'appelle plus n'annonce plus de départ.
ALTER TABLE scim_tokens ADD COLUMN IF NOT EXISTS last_used_at TIMESTAMPTZ;
