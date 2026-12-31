ALTER TABLE gallery_items
    ADD COLUMN IF NOT EXISTS view_count BIGINT NOT NULL DEFAULT 0 CHECK (view_count >= 0),
    ADD COLUMN IF NOT EXISTS download_count BIGINT NOT NULL DEFAULT 0 CHECK (download_count >= 0);
