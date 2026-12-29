-- ADR-0240: who the sessions of a database account are on the target. 'shared': the account itself.
-- 'per_session': the account is the creator, never given to anyone, that makes one account for each
-- session, with the rights of database_profile.
ALTER TABLE privileged_accounts
    ADD COLUMN IF NOT EXISTS database_identity TEXT NOT NULL DEFAULT 'shared',
    ADD COLUMN IF NOT EXISTS database_profile TEXT NOT NULL DEFAULT '';

ALTER TABLE privileged_accounts DROP CONSTRAINT IF EXISTS privileged_accounts_database_identity;
ALTER TABLE privileged_accounts ADD CONSTRAINT privileged_accounts_database_identity
    CHECK ((database_identity = 'shared' AND database_profile = '') OR
           (database_identity = 'per_session' AND protocol = 'postgresql' AND
            octet_length(database_profile) BETWEEN 1 AND 63));
