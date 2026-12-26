-- ADR-0237, increment (c): accounts that open a Redis or Valkey database. It has a number, not a name.
ALTER TABLE privileged_accounts DROP CONSTRAINT IF EXISTS privileged_accounts_tls_pin_pair;
ALTER TABLE privileged_accounts ADD CONSTRAINT privileged_accounts_tls_pin_pair
    CHECK ((tls_certificate_sha256 = '' AND target_domain = '') OR
           (protocol IN ('vnc', 'rdp', 'postgresql', 'mysql', 'redis') AND tls_certificate_sha256 <> '' AND target_domain <> ''));

ALTER TABLE privileged_accounts DROP CONSTRAINT IF EXISTS privileged_accounts_database;
ALTER TABLE privileged_accounts ADD CONSTRAINT privileged_accounts_database
    CHECK (database_mode IN ('read_only', 'read_write') AND
           CASE protocol
               WHEN 'postgresql' THEN octet_length(database_name) BETWEEN 1 AND 63
               WHEN 'mysql' THEN char_length(database_name) BETWEEN 1 AND 64
               WHEN 'redis' THEN database_name ~ '^(0|[1-9][0-9]{0,8})$'
               ELSE database_name = '' AND database_mode = 'read_only'
           END);
