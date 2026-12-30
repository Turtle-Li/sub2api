ALTER TABLE gallery_items
    ADD COLUMN IF NOT EXISTS seed_like_count BIGINT NOT NULL DEFAULT 0 CHECK (seed_like_count >= 0);

CREATE TABLE IF NOT EXISTS gallery_bot_like_events (
    id BIGSERIAL PRIMARY KEY,
    item_id BIGINT NOT NULL REFERENCES gallery_items(id) ON DELETE CASCADE,
    idempotency_key VARCHAR(128) NOT NULL UNIQUE,
    delta INTEGER NOT NULL CHECK (delta <> 0 AND delta >= -100000 AND delta <= 10),
    quality_tier VARCHAR(16) NOT NULL DEFAULT '',
    quality_score SMALLINT NOT NULL DEFAULT 0 CHECK (quality_score >= 0 AND quality_score <= 100),
    reason VARCHAR(500) NOT NULL DEFAULT '',
    bot_actor VARCHAR(64) NOT NULL DEFAULT 'gallery-auto-like',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS gallery_bot_like_events_item_idx
    ON gallery_bot_like_events(item_id, created_at DESC);

CREATE INDEX IF NOT EXISTS gallery_bot_like_events_created_idx
    ON gallery_bot_like_events(created_at DESC);
