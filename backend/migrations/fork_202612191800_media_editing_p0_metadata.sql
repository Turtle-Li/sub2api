-- P0 media editing prerequisite metadata contracts (docs/features/AI_VIDEO_EDITING_SPEC_V1.md).
-- Additive nullable columns only; preserves all legacy rows, billing ledgers, and holds.
ALTER TABLE video_studio_jobs
    ADD COLUMN IF NOT EXISTS media_sha256 TEXT,
    ADD COLUMN IF NOT EXISTS media_probe JSONB;

ALTER TABLE canvas_bgm_spare_pool
    ADD COLUMN IF NOT EXISTS media_metadata JSONB;
