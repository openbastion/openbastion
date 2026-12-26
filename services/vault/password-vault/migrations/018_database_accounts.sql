-- ADR-0237: accounts that open a database. The database is named by the account, never by the
-- operator, and a session may only read unless an administrator says otherwise.
ALTER TABLE privileged_accounts
    ADD COLUMN IF NOT EXISTS database_name TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS database_mode TEXT NOT NULL DEFAULT 'read_only';

-- The TLS pin of ADR-0071 also identifies a database server.
ALTER TABLE privileged_accounts DROP CONSTRAINT IF EXISTS privileged_accounts_tls_pin_pair;
ALTER TABLE privileged_accounts ADD CONSTRAINT privileged_accounts_tls_pin_pair
    CHECK ((tls_certificate_sha256 = '' AND target_domain = '') OR
           (protocol IN ('vnc', 'rdp', 'postgresql') AND tls_certificate_sha256 <> '' AND target_domain <> ''));

ALTER TABLE privileged_accounts DROP CONSTRAINT IF EXISTS privileged_accounts_database;
ALTER TABLE privileged_accounts ADD CONSTRAINT privileged_accounts_database
    CHECK (database_mode IN ('read_only', 'read_write') AND
           octet_length(database_name) <= 63 AND
           (protocol = 'postgresql') = (database_name <> '') AND
           (protocol = 'postgresql' OR database_mode = 'read_only'));
