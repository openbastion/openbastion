-- ADR-0226: how an SSH account opens. A 'certificate' account has no stored secret, so nothing to
-- rotate and no account that would rotate it.
ALTER TABLE privileged_accounts
    ADD COLUMN IF NOT EXISTS ssh_authentication TEXT NOT NULL DEFAULT 'password';

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conname = 'privileged_accounts_ssh_authentication'
          AND conrelid = 'privileged_accounts'::regclass
    ) THEN
        ALTER TABLE privileged_accounts
            ADD CONSTRAINT privileged_accounts_ssh_authentication
            CHECK (ssh_authentication = 'password'
                   OR (ssh_authentication = 'certificate' AND protocol = 'ssh'
                       AND rotation_policy = 'manual' AND reconciliation_account_id = ''));
    END IF;
END $$;
