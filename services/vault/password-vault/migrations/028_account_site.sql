-- ADR-0250 (a): the site whose agents reach the target; empty, OpenBastion reaches it itself. Two sites
-- may use the same addresses: a target is a site and an address.
ALTER TABLE privileged_accounts ADD COLUMN IF NOT EXISTS site TEXT NOT NULL DEFAULT '';
CREATE UNIQUE INDEX IF NOT EXISTS uq_privileged_accounts_site_target_name ON privileged_accounts (site, target_host, name);
ALTER TABLE privileged_accounts DROP CONSTRAINT IF EXISTS privileged_accounts_target_host_name_key;
