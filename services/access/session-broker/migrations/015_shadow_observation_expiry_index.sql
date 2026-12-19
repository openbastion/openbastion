-- SPDX-License-Identifier: AGPL-3.0-or-later
-- Copyright (C) OpenBastion Contributors
--
-- ADR-0205: Broker-owned deadline reconciliation is the durable fallback when a Proxy
-- closure callback cannot be delivered (for example during a Proxy process restart).
CREATE INDEX IF NOT EXISTS session_shadow_active_expiry_idx
    ON session_shadow_requests (observation_expires_at, session_id, id)
    WHERE status = 'active';
