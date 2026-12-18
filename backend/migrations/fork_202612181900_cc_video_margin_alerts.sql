-- Existing catalog/cooldown writers only supply kind, dimension and expiry.
ALTER TABLE cc_video_health_signals
    ADD COLUMN IF NOT EXISTS detail TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS hit_count BIGINT NOT NULL DEFAULT 1,
    ADD COLUMN IF NOT EXISTS updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW();
