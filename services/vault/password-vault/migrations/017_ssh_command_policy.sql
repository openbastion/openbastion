-- ADR-0228: the commands of an SSH account are judged by an explicit policy; empty, nothing is judged.
ALTER TABLE privileged_accounts
    ADD COLUMN IF NOT EXISTS command_policy JSONB NOT NULL DEFAULT '{"default": "allow", "rules": []}'::jsonb;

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
                     AND command_policy->>'default' IN ('allow', 'deny')
                     AND jsonb_typeof(command_policy->'rules') = 'array'
                    THEN jsonb_array_length(command_policy->'rules') <= 64
                    ELSE FALSE
                END
            );
    END IF;
END $$;
