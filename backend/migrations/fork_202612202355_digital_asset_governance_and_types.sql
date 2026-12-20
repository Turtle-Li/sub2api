-- Digital Assets Governance, Full Modalities & Retention Tiers
-- 1. Extend digital_assets.asset_type to cover audio_asset (TTS/BGM) and reference_media (saved images/videos),
--    and add explicit retention_tier ('persistent' vs 'ephemeral').
-- 2. Add per-user admin governance overrides (disable, max_persistent_assets, storage_quota_mb).
-- 3. Add team-level persistent asset cap & disable switch.

ALTER TABLE digital_assets
    DROP CONSTRAINT IF EXISTS digital_assets_asset_type_check;

ALTER TABLE digital_assets
    ADD CONSTRAINT digital_assets_asset_type_check
    CHECK (asset_type IN ('voice', 'character_turnaround', 'digital_human_plate', 'audio_asset', 'reference_media'));

ALTER TABLE digital_assets
    ADD COLUMN IF NOT EXISTS retention_tier VARCHAR(16) NOT NULL DEFAULT 'persistent'
    CHECK (retention_tier IN ('persistent', 'ephemeral'));

CREATE INDEX IF NOT EXISTS idx_digital_assets_personal_persistent
    ON digital_assets (owner_user_id, retention_tier, asset_type)
    WHERE owner_space = 'personal' AND deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_digital_assets_team_persistent
    ON digital_assets (owner_team_id, retention_tier, asset_type)
    WHERE owner_space = 'team' AND deleted_at IS NULL;

-- Per-user digital asset governance overrides managed by site admins (privacy-preserving: metadata/quotas only).
CREATE TABLE IF NOT EXISTS user_digital_asset_policies (
    user_id               BIGINT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    disabled              BOOLEAN NOT NULL DEFAULT FALSE,
    disabled_reason       VARCHAR(500) NOT NULL DEFAULT '',
    max_persistent_assets INT NULL CHECK (max_persistent_assets IS NULL OR max_persistent_assets BETWEEN 0 AND 1000),
    storage_quota_mb      INT NULL CHECK (storage_quota_mb IS NULL OR storage_quota_mb BETWEEN 0 AND 1048576),
    updated_by            BIGINT NULL REFERENCES users(id) ON DELETE SET NULL,
    created_at            TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at            TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- Team-level persistent asset governance fields (aligned with team concurrency, voice cap, and storage quota).
ALTER TABLE teams
    ADD COLUMN IF NOT EXISTS max_persistent_assets INT NOT NULL DEFAULT 5
        CHECK (max_persistent_assets BETWEEN 0 AND 1000),
    ADD COLUMN IF NOT EXISTS assets_disabled BOOLEAN NOT NULL DEFAULT FALSE,
    ADD COLUMN IF NOT EXISTS assets_disabled_reason VARCHAR(500) NOT NULL DEFAULT '';
