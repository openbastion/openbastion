-- ADR-0251 (c): what is watched beside the journal: the accounts, their groups, the keys that open them,
-- and the files that say who may enter.
ALTER TABLE host_events ADD COLUMN IF NOT EXISTS uid   BIGINT;
ALTER TABLE host_events ADD COLUMN IF NOT EXISTS file  JSONB;                     -- what the system says of it, never what it holds
ALTER TABLE host_events ADD COLUMN IF NOT EXISTS watch TEXT NOT NULL DEFAULT '';
