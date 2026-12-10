CREATE TABLE IF NOT EXISTS canvas_bgm_spare_pool (
    id UUID PRIMARY KEY,
    preset_tag TEXT NOT NULL,
    model TEXT NOT NULL,
    provider_id TEXT NOT NULL,
    title TEXT NOT NULL,
    prompt TEXT NOT NULL DEFAULT '',
    storage_key TEXT NOT NULL UNIQUE,
    mime_type TEXT NOT NULL DEFAULT 'audio/mpeg',
    byte_size BIGINT NOT NULL DEFAULT 0,
    duration_ms INT NOT NULL DEFAULT 0,
    intro_ms INT NOT NULL DEFAULT 0,
    build_ms INT NOT NULL DEFAULT 0,
    climax_ms INT NOT NULL DEFAULT 0,
    energy_curve_json JSONB NOT NULL DEFAULT '[]'::jsonb,
    upstream_task_id TEXT NOT NULL DEFAULT '',
    status TEXT NOT NULL DEFAULT 'available' CHECK (status IN ('available', 'claimed')),
    claimed_by_user_id BIGINT,
    claimed_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS idx_canvas_bgm_spare_pool_claim ON canvas_bgm_spare_pool (preset_tag, status, created_at);

-- Durable, permanent-balance-only ledger. Its lock protects the one wallet
-- hold and ties terminal settlement to publication of the user's audio takes.
-- Retained independently of user-facing assets, which can be deleted.
CREATE TABLE IF NOT EXISTS canvas_bgm_jobs (
    asset_id UUID PRIMARY KEY,
    user_id BIGINT NOT NULL,
    request_id TEXT NOT NULL,
    request_hash TEXT NOT NULL,
    group_id BIGINT NOT NULL,
    account_id BIGINT,
    hold_amount NUMERIC(20,8) NOT NULL CHECK (hold_amount >= 0),
    actual_amount NUMERIC(20,8) NOT NULL DEFAULT 0 CHECK (actual_amount >= 0 AND actual_amount <= hold_amount),
    currency TEXT NOT NULL,
    state TEXT NOT NULL CHECK (state IN ('submitting', 'processing', 'completed', 'failed', 'unknown')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    deadline_at TIMESTAMPTZ NOT NULL,
    poll_after TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    poll_token UUID,
    UNIQUE (user_id, request_id)
);
CREATE INDEX IF NOT EXISTS idx_canvas_bgm_jobs_slots ON canvas_bgm_jobs(account_id, deadline_at)
    WHERE state IN ('submitting', 'processing', 'unknown');
CREATE INDEX IF NOT EXISTS idx_canvas_bgm_jobs_sweep ON canvas_bgm_jobs(poll_after, deadline_at)
    WHERE state IN ('submitting', 'processing', 'unknown');
