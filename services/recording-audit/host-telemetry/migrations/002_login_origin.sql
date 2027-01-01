-- ADR-0251 (b): where a login came from. origin is session, bastion or outside; pending while the Session
-- Broker has not answered for the session a certificate names; '' for anything but a login, and for the
-- logins kept before this migration, which nobody related to anything.
ALTER TABLE host_events ADD COLUMN IF NOT EXISTS origin TEXT NOT NULL DEFAULT '';
ALTER TABLE host_events ADD COLUMN IF NOT EXISTS origin_reason TEXT NOT NULL DEFAULT ''; -- why a claim was not recognised
ALTER TABLE host_events ADD COLUMN IF NOT EXISTS asked_at TIMESTAMPTZ;                   -- when the Broker last failed to answer
CREATE INDEX IF NOT EXISTS ix_host_events_pending ON host_events (host_id, asked_at NULLS FIRST, id) WHERE origin = 'pending';

-- What happened since the alert was last told, for one that says how many.
ALTER TABLE host_alerts ADD COLUMN IF NOT EXISTS count INTEGER NOT NULL DEFAULT 0;
