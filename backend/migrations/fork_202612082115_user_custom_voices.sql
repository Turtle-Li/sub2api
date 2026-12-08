-- Multi-user isolated custom voice profiles bound to both Sub2API user accounts
-- and the upstream provider account that holds the enrolled voice asset.

CREATE TABLE IF NOT EXISTS user_custom_voices (
    id                 BIGSERIAL PRIMARY KEY,
    public_id          VARCHAR(96) NOT NULL,
    user_id            BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    api_key_id         BIGINT NULL REFERENCES api_keys(id) ON DELETE SET NULL,
    group_id           BIGINT NULL REFERENCES groups(id) ON DELETE SET NULL,
    account_id         BIGINT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    provider           VARCHAR(32) NOT NULL,
    platform           VARCHAR(32) NOT NULL,
    target_model       VARCHAR(128) NOT NULL DEFAULT '',
    preferred_name     VARCHAR(128) NOT NULL DEFAULT '',
    description        TEXT NOT NULL DEFAULT '',
    language           VARCHAR(32) NOT NULL DEFAULT '',
    upstream_voice_id  VARCHAR(256) NOT NULL,
    status             VARCHAR(32) NOT NULL DEFAULT 'ready',
    metadata           JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    deleted_at         TIMESTAMPTZ NULL
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_user_custom_voices_public_id
    ON user_custom_voices (public_id);

CREATE UNIQUE INDEX IF NOT EXISTS idx_user_custom_voices_account_upstream_active
    ON user_custom_voices (account_id, upstream_voice_id)
    WHERE deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_user_custom_voices_user_active
    ON user_custom_voices (user_id, created_at DESC, id DESC)
    WHERE deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_user_custom_voices_user_upstream_active
    ON user_custom_voices (user_id, upstream_voice_id)
    WHERE deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_user_custom_voices_upstream_active
    ON user_custom_voices (upstream_voice_id)
    WHERE deleted_at IS NULL;
