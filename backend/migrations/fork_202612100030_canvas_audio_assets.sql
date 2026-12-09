-- Unified private audio asset storage for Creative Canvas & Audio Studio
-- (TTS voiceovers, uploaded BGM/SFX, preset library references, and reserved AI BGM jobs).

CREATE TABLE IF NOT EXISTS canvas_audio_assets (
    id                 UUID PRIMARY KEY,
    user_id            BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    board_id           UUID NULL REFERENCES creative_canvases(id) ON DELETE SET NULL,
    kind               VARCHAR(32) NOT NULL CHECK (kind IN ('tts', 'bgm', 'sfx', 'upload')),
    source             VARCHAR(32) NOT NULL CHECK (source IN ('tts_generated', 'preset_library', 'user_upload', 'ai_bgm_generated')),
    title              VARCHAR(160) NOT NULL,
    mime_type          VARCHAR(64) NOT NULL DEFAULT 'audio/mpeg',
    duration_ms        INTEGER NOT NULL DEFAULT 0 CHECK (duration_ms >= 0),
    byte_size          BIGINT NOT NULL DEFAULT 0 CHECK (byte_size >= 0),
    storage_key        TEXT NOT NULL DEFAULT '',
    status             VARCHAR(24) NOT NULL DEFAULT 'completed' CHECK (status IN ('pending', 'processing', 'completed', 'failed')),
    model              VARCHAR(128) NOT NULL DEFAULT '',
    voice_id           VARCHAR(160) NOT NULL DEFAULT '',
    metadata_json      JSONB NOT NULL DEFAULT '{}'::jsonb,
    billing_request_id VARCHAR(128) NULL,
    error_message      TEXT NOT NULL DEFAULT '',
    created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    expires_at         TIMESTAMPTZ NULL
);

CREATE INDEX IF NOT EXISTS idx_canvas_audio_assets_user_created
    ON canvas_audio_assets (user_id, created_at DESC);

CREATE INDEX IF NOT EXISTS idx_canvas_audio_assets_user_board_created
    ON canvas_audio_assets (user_id, board_id, created_at DESC)
    WHERE board_id IS NOT NULL;

CREATE UNIQUE INDEX IF NOT EXISTS idx_canvas_audio_assets_user_billing_req_unique
    ON canvas_audio_assets (user_id, billing_request_id)
    WHERE billing_request_id IS NOT NULL;

CREATE INDEX IF NOT EXISTS idx_canvas_audio_assets_expires_at
    ON canvas_audio_assets (expires_at)
    WHERE expires_at IS NOT NULL;
