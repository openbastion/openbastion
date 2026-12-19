-- ADR-0205: account-scoped Shadow observation is opt-in and disabled by default.
ALTER TABLE privileged_accounts
    ADD COLUMN IF NOT EXISTS shadow_enabled BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS shadow_consent_required BOOLEAN NOT NULL DEFAULT TRUE,
    ADD COLUMN IF NOT EXISTS shadow_default_duration_minutes INTEGER NOT NULL DEFAULT 30;

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conname = 'privileged_accounts_shadow_duration_range'
          AND conrelid = 'privileged_accounts'::regclass
    ) THEN
        ALTER TABLE privileged_accounts
            ADD CONSTRAINT privileged_accounts_shadow_duration_range
            CHECK (shadow_default_duration_minutes BETWEEN 1 AND 60);
    END IF;
END $$;

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conname = 'privileged_accounts_shadow_protocol'
          AND conrelid = 'privileged_accounts'::regclass
    ) THEN
        ALTER TABLE privileged_accounts
            ADD CONSTRAINT privileged_accounts_shadow_protocol
            CHECK (NOT shadow_enabled OR protocol IN ('rdp', 'vnc'));
    END IF;
END $$;
