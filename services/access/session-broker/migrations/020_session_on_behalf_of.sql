-- ADR-0207: the person a session was opened for, when it is not the one who asked for it. Empty for
-- every existing and ordinary session, whose signed metadata does not change (ADR-0116).
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS on_behalf_of TEXT NOT NULL DEFAULT '';

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conname = 'sessions_on_behalf_of_somebody_else' AND conrelid = 'sessions'::regclass
    ) THEN
        ALTER TABLE sessions ADD CONSTRAINT sessions_on_behalf_of_somebody_else CHECK (on_behalf_of = '' OR on_behalf_of <> requested_by);
    END IF;
END $$;

-- "My sessions" (ADR-0161 § 2) are those a person holds: the index of migration 009, on the holder.
CREATE INDEX IF NOT EXISTS sessions_holder_created_idx
    ON sessions ((COALESCE(NULLIF(on_behalf_of, ''), requested_by)), created_at DESC, id DESC);
