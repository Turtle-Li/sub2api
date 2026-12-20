-- 1. Add per-team default custom voice quota limit (aligned with teams concurrency model:
--    default 3, 0 disables team voice enrollment, otherwise effective limit is
--    GREATEST(teams.max_custom_voices, principal membership tier limit)).
ALTER TABLE teams
    ADD COLUMN IF NOT EXISTS max_custom_voices INT NOT NULL DEFAULT 3
        CHECK (max_custom_voices BETWEEN 0 AND 200);

-- 2. Platform-admin approval queue for teams requesting higher team custom-voice capacity.
--    Distinct from team_voice_quota_requests (which handles member -> team-admin slot grants).
CREATE TABLE IF NOT EXISTS team_voice_capacity_requests (
    id                BIGSERIAL PRIMARY KEY,
    team_id           BIGINT NOT NULL REFERENCES teams(id) ON DELETE CASCADE,
    requester_user_id BIGINT NOT NULL REFERENCES users(id),
    current_limit     INT NOT NULL DEFAULT 0 CHECK (current_limit >= 0),
    requested_limit   INT NOT NULL CHECK (requested_limit BETWEEN 1 AND 200),
    approved_limit    INT CHECK (approved_limit IS NULL OR approved_limit BETWEEN 1 AND 200),
    reason            VARCHAR(500) NOT NULL DEFAULT '',
    status            VARCHAR(20) NOT NULL DEFAULT 'pending'
                      CHECK (status IN ('pending', 'approved', 'rejected', 'cancelled')),
    review_note       VARCHAR(500) NOT NULL DEFAULT '',
    reviewed_by       BIGINT REFERENCES users(id),
    reviewed_at       TIMESTAMPTZ,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_team_voice_capacity_requests_one_pending
    ON team_voice_capacity_requests (team_id)
    WHERE status = 'pending';

CREATE INDEX IF NOT EXISTS idx_team_voice_capacity_requests_status_created
    ON team_voice_capacity_requests (status, created_at DESC, id DESC);

CREATE INDEX IF NOT EXISTS idx_team_voice_capacity_requests_team_created
    ON team_voice_capacity_requests (team_id, created_at DESC, id DESC);

-- 3. Idempotent read-model backfill: project historical CLI gateway team-wallet debits
--    (e.g. CLI TTS / voice enrollment settled via team_wallet_ledger ref_type='cli_gateway')
--    into team_usage_attributions so team usage reports reflect them without touching any
--    wallet balances or financial ledger rows.
INSERT INTO team_usage_attributions (
    team_id, request_id, api_key_id, member_user_id,
    project_id, project_code, cost_center, group_id, platform,
    model, billing_mode,
    input_tokens, output_tokens, cache_creation_tokens, cache_read_tokens, image_count,
    total_cost, actual_cost, debited_amount, created_at,
    billable_amount, wallet_debited
)
SELECT
    twl.team_id,
    ul.request_id,
    ul.api_key_id,
    COALESCE(twl.actor_user_id, ul.user_id),
    NULL,
    '',
    '',
    ul.group_id,
    COALESCE(g.platform, ''),
    COALESCE(ul.model, ''),
    COALESCE(NULLIF(ul.billing_mode, ''), 'per_request'),
    COALESCE(ul.input_tokens, 0),
    COALESCE(ul.output_tokens, 0),
    COALESCE(ul.cache_creation_tokens, 0),
    COALESCE(ul.cache_read_tokens, 0),
    COALESCE(ul.image_count, 0),
    COALESCE(ul.total_cost, 0),
    COALESCE(ul.actual_cost, 0),
    ABS(twl.amount),
    ul.created_at,
    COALESCE(ul.actual_cost, 0),
    ABS(twl.amount)
FROM team_wallet_ledger twl
JOIN usage_logs ul
  ON ul.request_id = twl.ref_id
 AND ul.user_id = COALESCE(twl.actor_user_id, ul.user_id)
LEFT JOIN groups g
  ON g.id = ul.group_id
WHERE twl.ref_type = 'cli_gateway'
  AND twl.entry_type = 'usage_debit'
  AND twl.ref_id <> ''
ON CONFLICT (request_id, api_key_id) DO NOTHING;

-- 4. Set default voice enrollment price to 0.5 CNY when audio_studio_wallet already exists
--    with a zero enrollment price so voice creation is no longer free by accident.
UPDATE settings
SET value = jsonb_set(
        jsonb_set(value::jsonb, '{voice_enrollment_price}', '0.5'::jsonb, true),
        '{voice_enrollment_currency}',
        to_jsonb(COALESCE(NULLIF(value::jsonb->>'voice_enrollment_currency', ''), 'CNY')),
        true
    )::text,
    updated_at = NOW()
WHERE key = 'audio_studio_wallet'
  AND COALESCE((value::jsonb->>'voice_enrollment_price')::numeric, 0) = 0;
