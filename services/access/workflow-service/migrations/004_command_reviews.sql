-- ADR-0228 (c): the review of one command line. Such a request has no assigned approver: whoever
-- holds the right on the account decides it, so it carries no manager and no hierarchy revision.
-- It names lines of the recording and never holds them. No existing row is changed.
ALTER TABLE workflow_requests
    ADD COLUMN IF NOT EXISTS session_id TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS rule INTEGER NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS program TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS first_sequence BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS last_sequence BIGINT NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS consumed_at TIMESTAMPTZ;

ALTER TABLE workflow_requests DROP CONSTRAINT IF EXISTS workflow_requests_resource_type_check;
ALTER TABLE workflow_requests DROP CONSTRAINT IF EXISTS workflow_requests_hierarchy_revision_check;
ALTER TABLE workflow_requests DROP CONSTRAINT IF EXISTS workflow_requests_kind_check;
ALTER TABLE workflow_requests ADD CONSTRAINT workflow_requests_kind_check CHECK (
    (resource_type = 'session' AND hierarchy_revision > 0 AND session_id = '' AND rule = 0 AND program = ''
        AND first_sequence = 0 AND last_sequence = 0 AND consumed_at IS NULL)
    OR
    (resource_type = 'command' AND hierarchy_revision = 0 AND session_id <> '' AND rule > 0 AND program <> ''
        AND first_sequence > 0 AND last_sequence >= first_sequence
        AND (consumed_at IS NULL OR status = 'approved')));

ALTER TABLE workflow_approvals DROP CONSTRAINT IF EXISTS workflow_approvals_hierarchy_revision_check;
ALTER TABLE workflow_approvals DROP CONSTRAINT IF EXISTS workflow_approvals_kind_check;
ALTER TABLE workflow_approvals ADD CONSTRAINT workflow_approvals_kind_check CHECK (
    (hierarchy_revision > 0 AND approver_user_id <> '') OR (hierarchy_revision = 0 AND approver_user_id = ''));

-- A terminal waits for one decision at a time.
CREATE UNIQUE INDEX IF NOT EXISTS workflow_requests_one_pending_command_idx
    ON workflow_requests (session_id) WHERE resource_type = 'command' AND status = 'pending';
CREATE INDEX IF NOT EXISTS workflow_requests_pending_command_idx
    ON workflow_requests (created_at, id) WHERE resource_type = 'command' AND status = 'pending';
