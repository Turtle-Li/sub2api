-- 1. Member-level preference: whether CLI may fall back to personal balance when team funds/budget are insufficient.
ALTER TABLE team_members
    ADD COLUMN IF NOT EXISTS cli_personal_fallback BOOLEAN NOT NULL DEFAULT FALSE;

-- 2. Single-team membership partial unique index (applied safely only when no legacy duplicates exist;
--    application transactions also serialize on users FOR UPDATE and reject any new multi-team join).
DO $$
BEGIN
    IF NOT EXISTS (
        SELECT 1
        FROM team_members
        WHERE status <> 'removed'
        GROUP BY user_id
        HAVING COUNT(*) > 1
    ) THEN
        CREATE UNIQUE INDEX IF NOT EXISTS idx_team_members_single_active_user
            ON team_members (user_id)
            WHERE status <> 'removed';
    ELSE
        RAISE WARNING 'idx_team_members_single_active_user skipped: duplicate non-removed team_members rows exist';
    END IF;
END $$;

-- 3. Authoritative ledger for in-flight CLI team budget reservations (replaces non-authoritative activity-table scans).
--    Settled amounts roll atomically into team_budget_counters + team_wallet_ledger inside the same DB transaction.
CREATE TABLE IF NOT EXISTS cli_team_budget_holds (
    id              BIGSERIAL PRIMARY KEY,
    hold_ref        VARCHAR(160) NOT NULL UNIQUE,
    team_id         BIGINT NOT NULL REFERENCES teams(id),
    member_user_id  BIGINT NOT NULL,
    daily_key       VARCHAR(10) NOT NULL,
    monthly_key     VARCHAR(10) NOT NULL,
    held_amount     NUMERIC(20,8) NOT NULL DEFAULT 0 CHECK (held_amount >= 0),
    settled_amount  NUMERIC(20,8) NOT NULL DEFAULT 0 CHECK (settled_amount >= 0),
    status          VARCHAR(16) NOT NULL DEFAULT 'held'
                    CHECK (status IN ('held', 'settled', 'released')),
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_cli_team_budget_holds_active_team
    ON cli_team_budget_holds (team_id, daily_key, monthly_key)
    WHERE status = 'held';

CREATE INDEX IF NOT EXISTS idx_cli_team_budget_holds_active_member
    ON cli_team_budget_holds (team_id, member_user_id, daily_key, monthly_key)
    WHERE status = 'held';

-- 4. Separate ownership (user_id) from billing account (billing_user_id / team_id) across media tables.
--    NULL billing_user_id preserves legacy behavior (COALESCE(billing_user_id, user_id)).
ALTER TABLE batch_image_jobs
    ADD COLUMN IF NOT EXISTS billing_user_id BIGINT,
    ADD COLUMN IF NOT EXISTS team_id BIGINT;

ALTER TABLE video_studio_jobs
    ADD COLUMN IF NOT EXISTS team_id BIGINT;

ALTER TABLE goodput_video_jobs
    ADD COLUMN IF NOT EXISTS billing_user_id BIGINT,
    ADD COLUMN IF NOT EXISTS team_id BIGINT;

ALTER TABLE hiapi_video_jobs
    ADD COLUMN IF NOT EXISTS billing_user_id BIGINT,
    ADD COLUMN IF NOT EXISTS team_id BIGINT;

ALTER TABLE workbuddy_video_jobs
    ADD COLUMN IF NOT EXISTS billing_user_id BIGINT,
    ADD COLUMN IF NOT EXISTS team_id BIGINT;

ALTER TABLE cc_video_jobs
    ADD COLUMN IF NOT EXISTS billing_user_id BIGINT,
    ADD COLUMN IF NOT EXISTS team_id BIGINT;

ALTER TABLE muse_studio_video_jobs
    ADD COLUMN IF NOT EXISTS billing_user_id BIGINT,
    ADD COLUMN IF NOT EXISTS team_id BIGINT;

ALTER TABLE canvas_bgm_jobs
    ADD COLUMN IF NOT EXISTS billing_user_id BIGINT,
    ADD COLUMN IF NOT EXISTS team_id BIGINT;

ALTER TABLE cli_idempotency_keys
    ADD COLUMN IF NOT EXISTS billing_team_id BIGINT;
