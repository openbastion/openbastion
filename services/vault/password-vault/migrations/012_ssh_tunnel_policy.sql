-- ADR-0204: local SSH forwarding is disabled unless an administrator explicitly lists exact TCP destinations.
ALTER TABLE privileged_accounts
    ADD COLUMN IF NOT EXISTS ssh_tunnel_policy JSONB NOT NULL DEFAULT '{"destinations": []}'::jsonb;

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conname = 'privileged_accounts_ssh_tunnel_policy_shape'
          AND conrelid = 'privileged_accounts'::regclass
    ) THEN
        ALTER TABLE privileged_accounts
            ADD CONSTRAINT privileged_accounts_ssh_tunnel_policy_shape
            CHECK (
                CASE
                    WHEN jsonb_typeof(ssh_tunnel_policy) = 'object'
                     AND jsonb_typeof(ssh_tunnel_policy->'destinations') = 'array'
                    THEN jsonb_array_length(ssh_tunnel_policy->'destinations') <= 32
                    ELSE FALSE
                END
            );
    END IF;
END $$;
