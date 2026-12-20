-- ADR-0218: historical rows are explicitly classified, never silently backfilled as verified.
ALTER TABLE session_recording_integrity
    ADD COLUMN IF NOT EXISTS integrity_status TEXT NOT NULL DEFAULT 'verified'
    CHECK (integrity_status IN ('verified', 'legacy-unanchored'));

-- Preserve the evidence exactly as it is. A legacy session receives a visible status and an
-- empty placeholder head, not fabricated sequence numbers or MACs.
INSERT INTO session_recording_integrity (session_id, last_sequence, head_mac, integrity_status)
SELECT DISTINCT session_id, 0, decode(repeat('00', 32), 'hex'), 'legacy-unanchored'
FROM session_command_entries
WHERE sequence_no IS NULL
ON CONFLICT (session_id) DO UPDATE
SET integrity_status = 'legacy-unanchored', updated_at = now();
