-- ADR-0202: browser SFTP directions are explicit per-account opt-ins.
-- Both are disabled for existing and newly created accounts.
ALTER TABLE privileged_accounts
    ADD COLUMN IF NOT EXISTS browser_sftp_upload_enabled BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS browser_sftp_download_enabled BOOLEAN NOT NULL DEFAULT FALSE;
