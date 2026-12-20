-- SPDX-License-Identifier: AGPL-3.0-or-later
-- Copyright (C) OpenBastion Contributors
--
-- ADR-0205: opaque Proxy lease identity is persisted with the signed active Shadow projection.
ALTER TABLE session_shadow_requests
    ADD COLUMN IF NOT EXISTS lease_id TEXT;

DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conname = 'session_shadow_lease_id_shape'
          AND conrelid = 'session_shadow_requests'::regclass
    ) THEN
        ALTER TABLE session_shadow_requests
            ADD CONSTRAINT session_shadow_lease_id_shape
            CHECK (lease_id IS NULL OR lease_id ~ '^lease_[0-9a-f]{64}$');
    END IF;
END $$;

CREATE UNIQUE INDEX IF NOT EXISTS session_shadow_lease_id_unique_idx
    ON session_shadow_requests (lease_id)
    WHERE lease_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS session_shadow_active_lease_idx
    ON session_shadow_requests (session_id, id)
    WHERE status = 'active' AND lease_id IS NOT NULL;
