-- Private Logo/Icon overlay assets and asynchronous FFmpeg light-assembly export jobs
-- for Creative Canvas V4 M3 (strong user_id tenant isolation).

CREATE TABLE IF NOT EXISTS canvas_overlay_assets (
    id          UUID PRIMARY KEY,
    user_id     BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    title       VARCHAR(120) NOT NULL,
    mime_type   VARCHAR(64) NOT NULL,
    width       INTEGER NOT NULL DEFAULT 0 CHECK (width >= 0),
    height      INTEGER NOT NULL DEFAULT 0 CHECK (height >= 0),
    byte_size   BIGINT NOT NULL DEFAULT 0 CHECK (byte_size >= 0),
    storage_key TEXT NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_canvas_overlay_assets_user_created
    ON canvas_overlay_assets (user_id, created_at DESC);

CREATE TABLE IF NOT EXISTS canvas_export_jobs (
    id                 UUID PRIMARY KEY,
    user_id            BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    board_id           UUID NOT NULL REFERENCES creative_canvases(id) ON DELETE CASCADE,
    status             VARCHAR(24) NOT NULL DEFAULT 'queued' CHECK (status IN ('queued', 'running', 'completed', 'failed', 'canceled')),
    progress_pct       INTEGER NOT NULL DEFAULT 0 CHECK (progress_pct BETWEEN 0 AND 100),
    title              VARCHAR(160) NOT NULL DEFAULT '',
    aspect_ratio       VARCHAR(16) NOT NULL DEFAULT '16:9',
    resolution         VARCHAR(16) NOT NULL DEFAULT '720p',
    renderer_mode      VARCHAR(24) NOT NULL DEFAULT 'local',
    spec_snapshot_json JSONB NOT NULL DEFAULT '{}'::jsonb,
    duration_ms        INTEGER NOT NULL DEFAULT 0 CHECK (duration_ms >= 0),
    byte_size          BIGINT NOT NULL DEFAULT 0 CHECK (byte_size >= 0),
    output_storage_key TEXT NOT NULL DEFAULT '',
    error_message      TEXT NOT NULL DEFAULT '',
    created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    completed_at       TIMESTAMPTZ NULL,
    expires_at         TIMESTAMPTZ NULL
);

CREATE INDEX IF NOT EXISTS idx_canvas_export_jobs_user_board_created
    ON canvas_export_jobs (user_id, board_id, created_at DESC);

CREATE INDEX IF NOT EXISTS idx_canvas_export_jobs_user_active
    ON canvas_export_jobs (user_id, status)
    WHERE status IN ('queued', 'running');

CREATE INDEX IF NOT EXISTS idx_canvas_export_jobs_expires_at
    ON canvas_export_jobs (expires_at)
    WHERE expires_at IS NOT NULL AND output_storage_key <> '';
