-- ADR-0206: metadata-only attribution of accepted graphical inputs. Input bytes and key text
-- are never persisted; the hash binds the timeline marker to the normalized proxy input.
ALTER TABLE video_recording_events
    ADD COLUMN IF NOT EXISTS actor_user_id TEXT,
    ADD COLUMN IF NOT EXISTS actor_kind TEXT,
    ADD COLUMN IF NOT EXISTS takeover_request_id TEXT,
    ADD COLUMN IF NOT EXISTS input_sequence BIGINT,
    ADD COLUMN IF NOT EXISTS input_kind TEXT,
    ADD COLUMN IF NOT EXISTS input_sha256 TEXT,
    ADD COLUMN IF NOT EXISTS takeover_mode TEXT;

ALTER TABLE video_recording_events DROP CONSTRAINT IF EXISTS video_recording_events_kind_check;
ALTER TABLE video_recording_events ADD CONSTRAINT video_recording_events_kind_check CHECK (
    (event_type = 'secret_injection_started' AND source = 'vault'
        AND paste_bytes IS NULL AND paste_salt IS NULL AND paste_sha256 IS NULL
        AND actor_user_id IS NULL AND actor_kind IS NULL AND takeover_request_id IS NULL
        AND input_sequence IS NULL AND input_kind IS NULL AND input_sha256 IS NULL AND takeover_mode IS NULL)
    OR (event_type = 'secret_paste_started' AND source = 'operator'
        AND paste_bytes IS NOT NULL AND paste_salt IS NOT NULL AND paste_sha256 IS NOT NULL
        AND paste_bytes BETWEEN 1 AND 512 AND paste_salt ~ '^[0-9a-f]{32}$' AND paste_sha256 ~ '^[0-9a-f]{64}$'
        AND actor_user_id IS NULL AND actor_kind IS NULL AND takeover_request_id IS NULL
        AND input_sequence IS NULL AND input_kind IS NULL AND input_sha256 IS NULL AND takeover_mode IS NULL)
    OR (event_type = 'screen_input' AND source IN ('requester','administrator','system')
        AND actor_user_id IS NOT NULL AND length(actor_user_id) BETWEEN 1 AND 256
        AND actor_kind = source AND input_sequence IS NOT NULL AND input_sequence > 0
        AND (takeover_request_id IS NULL OR length(takeover_request_id) BETWEEN 1 AND 128)
        AND input_kind IN ('key','pointer','release_all','resize') AND input_sha256 ~ '^[0-9a-f]{64}$'
        AND paste_bytes IS NULL AND paste_salt IS NULL AND paste_sha256 IS NULL
        AND ((source = 'requester' AND ((takeover_request_id IS NULL AND takeover_mode IS NULL)
             OR (takeover_request_id IS NOT NULL AND takeover_mode IN ('shared','exclusive'))))
          OR (source IN ('administrator','system') AND takeover_request_id IS NOT NULL AND takeover_mode IN ('shared','exclusive'))))
);

CREATE INDEX IF NOT EXISTS idx_video_recording_events_input_timeline
    ON video_recording_events (session_id, input_sequence, event_id)
    WHERE event_type = 'screen_input';
