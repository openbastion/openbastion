ALTER TABLE video_recording_segments
    ADD COLUMN IF NOT EXISTS s3_version_id TEXT;

ALTER TABLE video_recording_segments
    ADD CONSTRAINT video_recording_segments_s3_version_id_nonempty
    CHECK (s3_version_id IS NULL OR length(s3_version_id) > 0);
