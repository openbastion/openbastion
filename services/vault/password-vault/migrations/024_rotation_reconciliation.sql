-- ADR-0127 §5: a pending secret is held by one rotation at a time, until rotation_held_until. Free
-- (NULL, or past), its outcome on the target is unknown, and the sweep asks the target. A version
-- left pending before this migration is free: it is settled at the next sweep.
ALTER TABLE vault_secrets ADD COLUMN IF NOT EXISTS rotation_held_until TIMESTAMPTZ;
-- A Vault of the previous version, during an upgrade, does not write the column: its rotation in
-- progress is held all the same.
ALTER TABLE vault_secrets ALTER COLUMN rotation_held_until SET DEFAULT now() + interval '2 minutes';

-- ADR-0127 §6: who answers for the account, as the screens show it. Free text, never used to decide.
ALTER TABLE privileged_accounts ADD COLUMN IF NOT EXISTS owner TEXT NOT NULL DEFAULT '';

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conname = 'privileged_accounts_owner_length'
          AND conrelid = 'privileged_accounts'::regclass
    ) THEN
        ALTER TABLE privileged_accounts
            ADD CONSTRAINT privileged_accounts_owner_length CHECK (char_length(owner) <= 128);
    END IF;
END $$;
