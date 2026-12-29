CREATE TABLE IF NOT EXISTS gallery_items (
    id BIGSERIAL PRIMARY KEY,
    public_id VARCHAR(96) NOT NULL UNIQUE,
    user_id BIGINT REFERENCES users(id) ON DELETE CASCADE,
    source_type TEXT NOT NULL CHECK (source_type IN ('video_job','image_job','canvas_export','digital_asset','official')),
    source_id TEXT NOT NULL,
    CHECK ((source_type = 'official') = (user_id IS NULL)),
    status TEXT NOT NULL DEFAULT 'published' CHECK (status IN ('processing','published','hidden_reported','withdrawn','removed')),
    is_featured BOOLEAN NOT NULL DEFAULT false,
    title VARCHAR(160) NOT NULL,
    subtitle VARCHAR(500) NOT NULL DEFAULT '',
    channel TEXT NOT NULL CHECK (channel IN ('video','image','drama','digital_human','canvas')),
    tags JSONB NOT NULL DEFAULT '[]' CHECK (jsonb_array_length(tags) <= 3),
    author_name TEXT NOT NULL,
    model TEXT NOT NULL DEFAULT '',
    ratio TEXT NOT NULL DEFAULT '',
    duration_ms BIGINT NOT NULL DEFAULT 0,
    prompt_public BOOLEAN NOT NULL DEFAULT false,
    prompt TEXT NOT NULL DEFAULT '',
    media_type TEXT NOT NULL CHECK (media_type IN ('video','image')),
    media_url TEXT NOT NULL,
    poster_url TEXT NOT NULL DEFAULT '',
    watermark_mode TEXT NOT NULL DEFAULT '',
    like_count BIGINT NOT NULL DEFAULT 0,
    remix_count BIGINT NOT NULL DEFAULT 0,
    report_count BIGINT NOT NULL DEFAULT 0,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX IF NOT EXISTS gallery_items_active_source_idx
    ON gallery_items(user_id, source_type, source_id) WHERE status IN ('processing', 'published', 'hidden_reported');
CREATE INDEX IF NOT EXISTS gallery_items_feed_idx ON gallery_items(status, created_at DESC, id DESC);
CREATE TABLE IF NOT EXISTS gallery_guideline_acceptances (
    user_id BIGINT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    version TEXT NOT NULL,
    accepted_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE TABLE IF NOT EXISTS gallery_likes (
    item_id BIGINT NOT NULL REFERENCES gallery_items(id) ON DELETE CASCADE,
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY(item_id, user_id)
);
CREATE TABLE IF NOT EXISTS gallery_reports (
    id BIGSERIAL PRIMARY KEY,
    item_id BIGINT NOT NULL REFERENCES gallery_items(id) ON DELETE CASCADE,
    reporter_user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    reason VARCHAR(100) NOT NULL,
    detail VARCHAR(1000) NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    UNIQUE(item_id, reporter_user_id)
);
CREATE TABLE IF NOT EXISTS gallery_user_bans (
    user_id BIGINT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    reason TEXT NOT NULL DEFAULT '',
    banned_by BIGINT REFERENCES users(id) ON DELETE SET NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
