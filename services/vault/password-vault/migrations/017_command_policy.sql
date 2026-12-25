-- ADR-0228: which commands of an SSH session are permitted, signalled or refused. An account that
-- exists already permits every command, as before.
ALTER TABLE privileged_accounts
    ADD COLUMN IF NOT EXISTS command_policy JSONB NOT NULL DEFAULT '{"rules": [], "otherwise": "allow"}'::jsonb;

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conname = 'privileged_accounts_command_policy_shape'
          AND conrelid = 'privileged_accounts'::regclass
    ) THEN
        ALTER TABLE privileged_accounts
            ADD CONSTRAINT privileged_accounts_command_policy_shape
            CHECK (
                CASE
                    WHEN jsonb_typeof(command_policy) = 'object'
                     AND jsonb_typeof(command_policy->'otherwise') = 'string'
                     AND jsonb_typeof(command_policy->'rules') = 'array'
                    THEN jsonb_array_length(command_policy->'rules') <= 64
                    ELSE FALSE
                END
            );
    END IF;
END $$;
