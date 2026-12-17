-- 1. Extend user_custom_voices with team ownership and quota-grant provenance.
--    Personal voices: team_id IS NULL, user_id = member user ID.
--    Team shared voices: team_id = teams.id, user_id = teams.principal_user_id, created_by_user_id = enrolling member.
ALTER TABLE user_custom_voices
    ADD COLUMN IF NOT EXISTS team_id BIGINT REFERENCES teams(id),
    ADD COLUMN IF NOT EXISTS created_by_user_id BIGINT,
    ADD COLUMN IF NOT EXISTS team_voice_grant_id BIGINT;

-- Backfill any pre-existing voices enrolled via team API keys (owned by team principal accounts).
UPDATE user_custom_voices ucv
SET team_id = tp.team_id
FROM team_principals tp
WHERE ucv.user_id = tp.user_id
  AND ucv.team_id IS NULL;

CREATE INDEX IF NOT EXISTS idx_user_custom_voices_team_active
    ON user_custom_voices (team_id, created_at DESC)
    WHERE team_id IS NOT NULL AND deleted_at IS NULL;

CREATE INDEX IF NOT EXISTS idx_user_custom_voices_disabled_reap
    ON user_custom_voices (updated_at ASC)
    WHERE status = 'disabled_locally' AND upstream_voice_id <> '';

-- 2. Team voice quota request & approval ledger.
--    Team voice capacity comes from the team principal's membership tier (user_membership_status).
--    Members submit requests -> team owner/admin approves (reserving N slots) -> enrollment consumes 1 slot.
CREATE TABLE IF NOT EXISTS team_voice_quota_requests (
    id                BIGSERIAL PRIMARY KEY,
    team_id           BIGINT NOT NULL REFERENCES teams(id) ON DELETE CASCADE,
    requester_user_id BIGINT NOT NULL REFERENCES users(id),
    requested_count   INT NOT NULL DEFAULT 1 CHECK (requested_count BETWEEN 1 AND 20),
    approved_count    INT NOT NULL DEFAULT 0 CHECK (approved_count >= 0),
    consumed_count    INT NOT NULL DEFAULT 0 CHECK (consumed_count >= 0 AND consumed_count <= approved_count),
    status            VARCHAR(20) NOT NULL DEFAULT 'pending'
                      CHECK (status IN ('pending', 'approved', 'rejected', 'revoked', 'consumed')),
    purpose           VARCHAR(500) NOT NULL DEFAULT '',
    review_note       VARCHAR(500) NOT NULL DEFAULT '',
    reviewed_by       BIGINT REFERENCES users(id),
    reviewed_at       TIMESTAMPTZ,
    revoked_at        TIMESTAMPTZ,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_team_voice_quota_requests_team_status
    ON team_voice_quota_requests (team_id, status, created_at DESC);

CREATE INDEX IF NOT EXISTS idx_team_voice_quota_requests_member_active
    ON team_voice_quota_requests (team_id, requester_user_id, id ASC)
    WHERE status = 'approved' AND revoked_at IS NULL AND consumed_count < approved_count;
