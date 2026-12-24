-- ADR-0206: the longest administrative takeover an account allows, in minutes. 15 is the product's
-- ceiling and the value of every existing account; a policy can only shorten it.
ALTER TABLE privileged_accounts
    ADD COLUMN IF NOT EXISTS takeover_max_minutes INTEGER NOT NULL DEFAULT 15;

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conname = 'privileged_accounts_takeover_max_range'
          AND conrelid = 'privileged_accounts'::regclass
    ) THEN
        ALTER TABLE privileged_accounts
            ADD CONSTRAINT privileged_accounts_takeover_max_range
            CHECK (takeover_max_minutes BETWEEN 1 AND 15);
    END IF;
END $$;
