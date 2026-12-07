INSERT INTO settings (key, value, updated_at)
VALUES ('team_seat_subscription_enabled', 'false', NOW())
ON CONFLICT (key) DO NOTHING;

ALTER TABLE teams
    ADD COLUMN IF NOT EXISTS billing_mode VARCHAR(24) NOT NULL DEFAULT 'balance'
        CHECK (billing_mode IN ('balance', 'seat_subscription')),
    ADD COLUMN IF NOT EXISTS overage_policy VARCHAR(24) NOT NULL DEFAULT 'block'
        CHECK (overage_policy IN ('block', 'overage_pool', 'fallback_balance')),
    ADD COLUMN IF NOT EXISTS subscription_policy_version BIGINT NOT NULL DEFAULT 1;

CREATE TABLE IF NOT EXISTS team_subscription_cycles (
    id                         BIGSERIAL PRIMARY KEY,
    team_id                    BIGINT NOT NULL REFERENCES teams(id),
    cycle_no                   INT NOT NULL CHECK (cycle_no >= 1),
    status                     VARCHAR(20) NOT NULL
                               CHECK (status IN ('scheduled', 'active', 'expired', 'revoked')),
    cycle_days                 INT NOT NULL CHECK (cycle_days BETWEEN 1 AND 31),
    starts_at                  TIMESTAMPTZ NOT NULL,
    expires_at                 TIMESTAMPTZ NOT NULL,
    seat_count                 INT NOT NULL CHECK (seat_count >= 1 AND seat_count <= 1000),
    default_seat_quota         NUMERIC(20,8) NOT NULL CHECK (default_seat_quota > 0),
    overage_pool_quota         NUMERIC(20,8) NOT NULL DEFAULT 0 CHECK (overage_pool_quota >= 0),
    overage_pool_used          NUMERIC(20,8) NOT NULL DEFAULT 0 CHECK (overage_pool_used >= 0),
    overage_pool_reserved      NUMERIC(20,8) NOT NULL DEFAULT 0 CHECK (overage_pool_reserved >= 0),
    overage_pool_version       BIGINT NOT NULL DEFAULT 1,
    source_type                VARCHAR(24) NOT NULL CHECK (source_type IN ('redeem_code', 'admin_grant')),
    source_ref                 VARCHAR(128) NOT NULL DEFAULT '',
    created_by_user_id         BIGINT,
    settled_at                 TIMESTAMPTZ,
    revoked_by_user_id         BIGINT,
    revoked_at                 TIMESTAMPTZ,
    revoke_reason              TEXT NOT NULL DEFAULT '',
    created_at                 TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at                 TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CHECK (overage_pool_used + overage_pool_reserved <= overage_pool_quota),
    UNIQUE (team_id, cycle_no),
    UNIQUE (team_id, id),
    CHECK (expires_at = ((starts_at AT TIME ZONE 'UTC') + make_interval(days => cycle_days)) AT TIME ZONE 'UTC')
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_team_sub_cycles_one_active
    ON team_subscription_cycles (team_id) WHERE status = 'active';
CREATE INDEX IF NOT EXISTS idx_team_sub_cycles_team_status_starts
    ON team_subscription_cycles (team_id, status, starts_at ASC, id ASC);
CREATE INDEX IF NOT EXISTS idx_team_sub_cycles_active_expires
    ON team_subscription_cycles (expires_at) WHERE status = 'active';
CREATE INDEX IF NOT EXISTS idx_team_sub_cycles_scheduled_starts
    ON team_subscription_cycles (starts_at, id) WHERE status = 'scheduled';

CREATE TABLE IF NOT EXISTS team_subscription_seats (
    id                 BIGSERIAL PRIMARY KEY,
    team_id            BIGINT NOT NULL,
    cycle_id           BIGINT NOT NULL,
    seat_no            INT NOT NULL CHECK (seat_no >= 1 AND seat_no <= 1000),
    assigned_user_id   BIGINT,
    assignment_version BIGINT NOT NULL DEFAULT 1,
    quota_limit        NUMERIC(20,8) NOT NULL CHECK (quota_limit > 0),
    used_amount        NUMERIC(20,8) NOT NULL DEFAULT 0 CHECK (used_amount >= 0),
    reserved_amount    NUMERIC(20,8) NOT NULL DEFAULT 0 CHECK (reserved_amount >= 0),
    assigned_at        TIMESTAMPTZ,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (cycle_id, seat_no),
    UNIQUE (team_id, id),
    UNIQUE (cycle_id, id),
    CHECK (used_amount + reserved_amount <= quota_limit),
    FOREIGN KEY (team_id, cycle_id) REFERENCES team_subscription_cycles (team_id, id),
    FOREIGN KEY (team_id, assigned_user_id) REFERENCES team_members (team_id, user_id)
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_team_sub_seats_cycle_user
    ON team_subscription_seats (cycle_id, assigned_user_id)
    WHERE assigned_user_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_team_sub_seats_team_user
    ON team_subscription_seats (team_id, assigned_user_id)
    WHERE assigned_user_id IS NOT NULL;

CREATE TABLE IF NOT EXISTS team_subscription_funding_holds (
    id                 BIGSERIAL PRIMARY KEY,
    hold_token         VARCHAR(96) NOT NULL UNIQUE,
    team_id            BIGINT NOT NULL REFERENCES teams(id),
    api_key_id         BIGINT NOT NULL,
    member_user_id     BIGINT,
    cycle_id           BIGINT,
    seat_id            BIGINT,
    assignment_version BIGINT NOT NULL DEFAULT 0,
    policy_version     BIGINT NOT NULL DEFAULT 0,
    overage_policy     VARCHAR(24) NOT NULL
                       CHECK (overage_policy IN ('block', 'overage_pool', 'fallback_balance')),
    budget_dimensions  JSONB NOT NULL DEFAULT '[]'::jsonb,
    estimate_amount    NUMERIC(20,8) NOT NULL DEFAULT 0 CHECK (estimate_amount >= 0),
    reserved_seat      NUMERIC(20,8) NOT NULL DEFAULT 0 CHECK (reserved_seat >= 0),
    reserved_pool      NUMERIC(20,8) NOT NULL DEFAULT 0 CHECK (reserved_pool >= 0),
    reserved_wallet    NUMERIC(20,8) NOT NULL DEFAULT 0 CHECK (reserved_wallet >= 0),
    status             VARCHAR(20) NOT NULL DEFAULT 'held'
                       CHECK (status IN ('held', 'settled', 'released', 'expired')),
    request_id         VARCHAR(128),
    billable_amount    NUMERIC(20,8) NOT NULL DEFAULT 0 CHECK (billable_amount >= 0),
    seat_debited       NUMERIC(20,8) NOT NULL DEFAULT 0 CHECK (seat_debited >= 0),
    pool_debited       NUMERIC(20,8) NOT NULL DEFAULT 0 CHECK (pool_debited >= 0),
    wallet_debited     NUMERIC(20,8) NOT NULL DEFAULT 0 CHECK (wallet_debited >= 0),
    unfunded_amount    NUMERIC(20,8) NOT NULL DEFAULT 0 CHECK (unfunded_amount >= 0),
    admitted_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    lease_expires_at   TIMESTAMPTZ NOT NULL,
    settled_at         TIMESTAMPTZ,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    FOREIGN KEY (team_id, cycle_id) REFERENCES team_subscription_cycles (team_id, id),
    FOREIGN KEY (cycle_id, seat_id) REFERENCES team_subscription_seats (cycle_id, id),
    CHECK (seat_id IS NULL OR cycle_id IS NOT NULL),
    CHECK (billable_amount = seat_debited + pool_debited + wallet_debited + unfunded_amount)
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_team_sub_holds_settled_req
    ON team_subscription_funding_holds (request_id, api_key_id)
    WHERE request_id IS NOT NULL AND status = 'settled';
CREATE INDEX IF NOT EXISTS idx_team_sub_holds_active_lease
    ON team_subscription_funding_holds (team_id, status, lease_expires_at)
    WHERE status = 'held';
CREATE INDEX IF NOT EXISTS idx_team_sub_holds_cycle_held
    ON team_subscription_funding_holds (cycle_id)
    WHERE status = 'held' AND cycle_id IS NOT NULL;

CREATE TABLE IF NOT EXISTS team_redeem_codes (
    id                 BIGSERIAL PRIMARY KEY,
    code_digest        VARCHAR(64) NOT NULL UNIQUE CHECK (code_digest ~ '^[0-9a-f]{64}$'),
    code_hint          VARCHAR(32) NOT NULL,
    batch_idem_key     VARCHAR(160) NOT NULL DEFAULT '',
    code_action        VARCHAR(24) NOT NULL
                       CHECK (code_action IN ('seat_subscription', 'add_seats', 'topup_pool')),
    seat_count         INT CHECK (seat_count IS NULL OR (seat_count >= 1 AND seat_count <= 1000)),
    per_seat_quota     NUMERIC(20,8) CHECK (per_seat_quota IS NULL OR per_seat_quota > 0),
    cycle_days         INT CHECK (cycle_days IS NULL OR (cycle_days BETWEEN 1 AND 31)),
    cycle_count        INT CHECK (cycle_count IS NULL OR (cycle_count BETWEEN 1 AND 24)),
    pool_quota         NUMERIC(20,8) CHECK (pool_quota IS NULL OR pool_quota >= 0),
    allow_create_team  BOOLEAN NOT NULL DEFAULT FALSE,
    bind_team_id       BIGINT REFERENCES teams(id),
    status             VARCHAR(20) NOT NULL DEFAULT 'unused'
                       CHECK (status IN ('unused', 'used', 'disabled')),
    expires_at         TIMESTAMPTZ,
    used_by_team_id    BIGINT REFERENCES teams(id),
    used_by_user_id    BIGINT,
    used_at            TIMESTAMPTZ,
    redeem_receipt     JSONB,
    notes              TEXT NOT NULL DEFAULT '',
    created_by_user_id BIGINT NOT NULL,
    deleted_at         TIMESTAMPTZ,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CHECK (
        (code_action = 'seat_subscription'
            AND seat_count IS NOT NULL AND per_seat_quota IS NOT NULL
            AND cycle_days IS NOT NULL AND cycle_count IS NOT NULL
            AND (NOT allow_create_team OR bind_team_id IS NULL))
        OR (code_action = 'add_seats'
            AND seat_count IS NOT NULL AND per_seat_quota IS NOT NULL
            AND cycle_days IS NULL AND cycle_count IS NULL AND pool_quota IS NULL
            AND allow_create_team = FALSE)
        OR (code_action = 'topup_pool'
            AND pool_quota IS NOT NULL AND pool_quota > 0
            AND seat_count IS NULL AND per_seat_quota IS NULL
            AND cycle_days IS NULL AND cycle_count IS NULL
            AND allow_create_team = FALSE)
    )
);

CREATE INDEX IF NOT EXISTS idx_team_redeem_codes_list
    ON team_redeem_codes (created_at DESC, id DESC) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_team_redeem_codes_used_team
    ON team_redeem_codes (used_by_team_id) WHERE used_by_team_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_team_redeem_codes_bind_team
    ON team_redeem_codes (bind_team_id) WHERE bind_team_id IS NOT NULL AND deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_team_redeem_codes_batch_idem
    ON team_redeem_codes (created_by_user_id, batch_idem_key) WHERE batch_idem_key <> '';

CREATE TABLE IF NOT EXISTS team_subscription_ledger (
    id              BIGSERIAL PRIMARY KEY,
    team_id         BIGINT NOT NULL REFERENCES teams(id),
    cycle_id        BIGINT REFERENCES team_subscription_cycles(id),
    seat_id         BIGINT REFERENCES team_subscription_seats(id),
    entry_type      VARCHAR(32) NOT NULL CHECK (entry_type IN (
                        'cycle_activated',
                        'cycle_scheduled',
                        'cycle_expired',
                        'cycle_revoked',
                        'seats_added',
                        'seat_assigned',
                        'seat_unassigned',
                        'pool_topup',
                        'policy_updated',
                        'funding_tail_expired'
                    )),
    amount          NUMERIC(28,8) NOT NULL DEFAULT 0,
    actor_user_id   BIGINT,
    ref_type        VARCHAR(32) NOT NULL DEFAULT '',
    ref_id          VARCHAR(128) NOT NULL DEFAULT '',
    idempotency_key VARCHAR(160) NOT NULL,
    metadata        JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_team_sub_ledger_idem
    ON team_subscription_ledger (team_id, idempotency_key);
CREATE INDEX IF NOT EXISTS idx_team_sub_ledger_team_id
    ON team_subscription_ledger (team_id, id ASC);

ALTER TABLE team_usage_attributions
    ADD COLUMN IF NOT EXISTS billable_amount NUMERIC(20,8) NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS subscription_cycle_id BIGINT,
    ADD COLUMN IF NOT EXISTS subscription_seat_id  BIGINT,
    ADD COLUMN IF NOT EXISTS seat_debited          NUMERIC(20,8) NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS pool_debited          NUMERIC(20,8) NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS wallet_debited        NUMERIC(20,8) NOT NULL DEFAULT 0,
    ADD COLUMN IF NOT EXISTS unfunded_amount       NUMERIC(20,8) NOT NULL DEFAULT 0;
-- Range GiST operators are built in; a singleton range represents the team ID.
-- Unlike a lookup trigger, exclusion also sees concurrent uncommitted inserts.
ALTER TABLE team_subscription_cycles ADD CONSTRAINT team_sub_cycles_no_overlap
    EXCLUDE USING gist (numrange(team_id, team_id, '[]') WITH &&, tstzrange(starts_at, expires_at, '[)') WITH &&)
    WHERE (status IN ('scheduled', 'active'));

DROP TRIGGER IF EXISTS trg_teams_auth_cache_invalidate ON teams;
CREATE TRIGGER trg_teams_auth_cache_invalidate
AFTER UPDATE OF status, deleted_at, owner_user_id, billing_timezone, pending_billing_timezone, timezone_effective_at,
    daily_budget_cap, monthly_budget_cap, alert_threshold_pct, low_balance_alert_threshold, allowed_group_ids, allowed_models,
    billing_mode, overage_policy, subscription_policy_version ON teams
FOR EACH ROW WHEN (
    ROW(OLD.status, OLD.deleted_at, OLD.owner_user_id, OLD.billing_timezone, OLD.pending_billing_timezone, OLD.timezone_effective_at,
        OLD.daily_budget_cap, OLD.monthly_budget_cap, OLD.alert_threshold_pct, OLD.low_balance_alert_threshold, OLD.allowed_group_ids, OLD.allowed_models,
        OLD.billing_mode, OLD.overage_policy, OLD.subscription_policy_version)
    IS DISTINCT FROM
    ROW(NEW.status, NEW.deleted_at, NEW.owner_user_id, NEW.billing_timezone, NEW.pending_billing_timezone, NEW.timezone_effective_at,
        NEW.daily_budget_cap, NEW.monthly_budget_cap, NEW.alert_threshold_pct, NEW.low_balance_alert_threshold, NEW.allowed_group_ids, NEW.allowed_models,
        NEW.billing_mode, NEW.overage_policy, NEW.subscription_policy_version)
) EXECUTE FUNCTION enqueue_team_workspace_auth_cache_invalidation();

-- Administrative operation receipts, separate from the public business ledger.
CREATE TABLE team_subscription_operations (
    team_id BIGINT NOT NULL REFERENCES teams (id),
    idempotency_key VARCHAR(160) NOT NULL,
    fingerprint VARCHAR(64) NOT NULL,
    receipt JSONB NOT NULL,
    PRIMARY KEY (team_id, idempotency_key)
);

UPDATE team_usage_attributions SET billable_amount=debited_amount,wallet_debited=debited_amount WHERE debited_amount<>0;

ALTER TABLE teams ADD COLUMN IF NOT EXISTS group_rate_factor NUMERIC(12,6) NULL
    CHECK (group_rate_factor IS NULL OR (group_rate_factor >= 0.0001 AND group_rate_factor < 1000000));

CREATE TABLE IF NOT EXISTS user_team_creation_policies (
    user_id BIGINT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    billing_mode VARCHAR(24) NOT NULL DEFAULT 'balance' CHECK (billing_mode IN ('balance', 'seat_subscription')),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
