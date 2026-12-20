-- Unified Personal & Team Digital Assets Framework
-- Supports voice, character_turnaround, digital_human_plate (and future asset types)
-- with strict owner_space isolation ('personal' vs 'team') and revocable personal->team sharing.

-- 1. Unified digital assets registry table.
CREATE TABLE IF NOT EXISTS digital_assets (
    id                 BIGSERIAL PRIMARY KEY,
    public_id          VARCHAR(96) NOT NULL,
    asset_type         VARCHAR(32) NOT NULL
                       CHECK (asset_type IN ('voice', 'character_turnaround', 'digital_human_plate')),
    owner_space        VARCHAR(16) NOT NULL
                       CHECK (owner_space IN ('personal', 'team')),
    owner_user_id      BIGINT NULL REFERENCES users(id) ON DELETE CASCADE,
    owner_team_id      BIGINT NULL REFERENCES teams(id) ON DELETE CASCADE,
    created_by_user_id BIGINT NULL REFERENCES users(id) ON DELETE SET NULL,
    name               VARCHAR(160) NOT NULL DEFAULT '',
    description        TEXT NOT NULL DEFAULT '',
    tags               JSONB NOT NULL DEFAULT '[]'::jsonb,
    cover_storage_key  TEXT NOT NULL DEFAULT '',
    cover_mime_type    VARCHAR(64) NOT NULL DEFAULT '',
    status             VARCHAR(32) NOT NULL DEFAULT 'ready'
                       CHECK (status IN ('draft', 'processing', 'ready', 'disabled_locally', 'failed', 'deleted')),
    source_kind        VARCHAR(32) NOT NULL DEFAULT 'native',
    source_ref_id      VARCHAR(128) NULL,
    spec               JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    deleted_at         TIMESTAMPTZ NULL,
    CONSTRAINT chk_digital_assets_owner_space_strict CHECK (
        (owner_space = 'personal' AND owner_user_id IS NOT NULL AND owner_team_id IS NULL)
        OR
        (owner_space = 'team' AND owner_team_id IS NOT NULL AND owner_user_id IS NULL)
    )
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_digital_assets_public_id
    ON digital_assets (public_id);

CREATE UNIQUE INDEX IF NOT EXISTS idx_digital_assets_source_active
    ON digital_assets (source_kind, source_ref_id)
    WHERE source_ref_id IS NOT NULL AND deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_digital_assets_personal_active
    ON digital_assets (owner_user_id, asset_type, created_at DESC, id DESC)
    WHERE owner_space = 'personal' AND deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_digital_assets_team_active
    ON digital_assets (owner_team_id, asset_type, created_at DESC, id DESC)
    WHERE owner_space = 'team' AND deleted_at IS NULL;

-- 2. Multi-slot asset items (e.g., front/side/back turnaround images, digital human plate video & portrait, reference audio).
CREATE TABLE IF NOT EXISTS digital_asset_items (
    id          BIGSERIAL PRIMARY KEY,
    asset_id    BIGINT NOT NULL REFERENCES digital_assets(id) ON DELETE CASCADE,
    slot        VARCHAR(48) NOT NULL,
    sort_order  INT NOT NULL DEFAULT 0,
    title       VARCHAR(160) NOT NULL DEFAULT '',
    mime_type   VARCHAR(64) NOT NULL DEFAULT '',
    byte_size   BIGINT NOT NULL DEFAULT 0 CHECK (byte_size >= 0),
    width       INT NOT NULL DEFAULT 0 CHECK (width >= 0),
    height      INT NOT NULL DEFAULT 0 CHECK (height >= 0),
    duration_ms INT NOT NULL DEFAULT 0 CHECK (duration_ms >= 0),
    storage_key TEXT NOT NULL DEFAULT '',
    sha256      VARCHAR(64) NOT NULL DEFAULT '',
    metadata    JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_digital_asset_items_asset_sort
    ON digital_asset_items (asset_id, sort_order ASC, id ASC);

-- 3. Personal-to-Team revocable sharing grants.
--    Personal assets remain owned by owner_user_id (never merged into team quota);
--    sharing grants read/use permission ONLY to active members of target team while the owner remains active in that team.
CREATE TABLE IF NOT EXISTS digital_asset_shares (
    id                BIGSERIAL PRIMARY KEY,
    asset_id          BIGINT NOT NULL REFERENCES digital_assets(id) ON DELETE CASCADE,
    team_id           BIGINT NOT NULL REFERENCES teams(id) ON DELETE CASCADE,
    shared_by_user_id BIGINT NOT NULL REFERENCES users(id),
    permission        VARCHAR(16) NOT NULL DEFAULT 'use'
                      CHECK (permission IN ('use')),
    created_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    revoked_at        TIMESTAMPTZ NULL
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_digital_asset_shares_active_unique
    ON digital_asset_shares (asset_id, team_id)
    WHERE revoked_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_digital_asset_shares_team_active
    ON digital_asset_shares (team_id, created_at DESC)
    WHERE revoked_at IS NULL;

-- Database-level guard: ONLY personal-space assets owned by shared_by_user_id can be shared to a team.
CREATE OR REPLACE FUNCTION enforce_digital_asset_share_personal_owner()
RETURNS TRIGGER AS $$
DECLARE
    v_space VARCHAR(16);
    v_owner BIGINT;
    v_deleted TIMESTAMPTZ;
BEGIN
    IF NEW.revoked_at IS NOT NULL THEN
        RETURN NEW;
    END IF;
    SELECT owner_space, owner_user_id, deleted_at
      INTO v_space, v_owner, v_deleted
      FROM digital_assets
     WHERE id = NEW.asset_id;
    IF NOT FOUND OR v_deleted IS NOT NULL THEN
        RAISE EXCEPTION 'digital asset % does not exist or is deleted', NEW.asset_id;
    END IF;
    IF v_space <> 'personal' OR v_owner IS DISTINCT FROM NEW.shared_by_user_id THEN
        RAISE EXCEPTION 'only the personal owner may share a personal digital asset';
    END IF;
    RETURN NEW;
END;
$$ LANGUAGE plpgsql;

DROP TRIGGER IF EXISTS trg_digital_asset_shares_enforce_personal ON digital_asset_shares;
CREATE TRIGGER trg_digital_asset_shares_enforce_personal
    BEFORE INSERT OR UPDATE OF asset_id, shared_by_user_id, revoked_at
    ON digital_asset_shares
    FOR EACH ROW
    EXECUTE FUNCTION enforce_digital_asset_share_personal_owner();

-- 4. Idempotent backfill of existing custom voices into digital_assets.
INSERT INTO digital_assets (
    public_id,
    asset_type,
    owner_space,
    owner_user_id,
    owner_team_id,
    created_by_user_id,
    name,
    description,
    tags,
    status,
    source_kind,
    source_ref_id,
    spec,
    created_at,
    updated_at
)
SELECT
    'da_v_' || regexp_replace(ucv.public_id, '^cv_', ''),
    'voice',
    CASE WHEN ucv.team_id IS NOT NULL THEN 'team' ELSE 'personal' END,
    CASE WHEN ucv.team_id IS NULL THEN ucv.user_id ELSE NULL END,
    ucv.team_id,
    COALESCE(ucv.created_by_user_id, CASE WHEN ucv.team_id IS NULL THEN ucv.user_id ELSE NULL END),
    COALESCE(NULLIF(ucv.preferred_name, ''), ucv.public_id),
    COALESCE(ucv.description, ''),
    '[]'::jsonb,
    CASE
        WHEN ucv.status IN ('draft', 'processing', 'ready', 'disabled_locally', 'failed', 'deleted') THEN ucv.status
        WHEN ucv.status = 'pending' OR ucv.status = 'pending_reconcile' THEN 'processing'
        ELSE 'ready'
    END,
    'custom_voice',
    ucv.public_id,
    jsonb_build_object(
        'voice_id', ucv.public_id,
        'provider', ucv.provider,
        'platform', ucv.platform,
        'target_model', ucv.target_model,
        'language', ucv.language
    ),
    ucv.created_at,
    ucv.updated_at
FROM user_custom_voices ucv
WHERE ucv.deleted_at IS NULL
  AND NOT EXISTS (
      SELECT 1
      FROM digital_assets da
      WHERE da.source_kind = 'custom_voice'
        AND da.source_ref_id = ucv.public_id
        AND da.deleted_at IS NULL
  )
ON CONFLICT (public_id) DO NOTHING;
