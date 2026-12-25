-- ADR-0207: who opened the request when it is not its requester, an administrator who opened the
-- session for them. Empty for every other request. Neither of the two may decide it.
ALTER TABLE workflow_requests ADD COLUMN IF NOT EXISTS initiator_user_id TEXT NOT NULL DEFAULT ''
    CHECK (initiator_user_id <> requester_user_id);
