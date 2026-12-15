-- ADR-0204: the Broker's session-scoped SSH tunnel grant, signed with the session metadata.
ALTER TABLE sessions ADD COLUMN IF NOT EXISTS ssh_tunnel_allowed BOOLEAN NOT NULL DEFAULT FALSE;
