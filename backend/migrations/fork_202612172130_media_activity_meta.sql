-- Add lightweight JSONB configuration metadata column to media_activity_logs
-- so CLI and Studio operations can display non-sensitive execution parameters
-- (resolution, image count, duration, aspect ratio, voice/instrumental, personal_fallback)
-- without storing prompt text or coupling observability to domain tables.
ALTER TABLE media_activity_logs
    ADD COLUMN IF NOT EXISTS meta JSONB NOT NULL DEFAULT '{}'::jsonb;
