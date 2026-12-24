-- ADR-0206: every keyboard and pointer input is a row here, so a session's few markers (ADR-0111,
-- ADR-0133) sit among hundreds of thousands. Reading the markers alone must not walk the inputs.
CREATE INDEX IF NOT EXISTS idx_video_recording_events_markers
    ON video_recording_events (session_id, occurred_at, event_id)
    WHERE event_type <> 'screen_input';
