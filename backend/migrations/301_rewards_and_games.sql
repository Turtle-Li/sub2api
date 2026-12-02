SET LOCAL lock_timeout = '5s';

ALTER TABLE users ADD COLUMN IF NOT EXISTS bonus_balance NUMERIC(20,8) NOT NULL DEFAULT 0;
DO $$ BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conname = 'chk_users_bonus_balance_non_negative'
          AND conrelid = 'users'::regclass
    ) THEN
        ALTER TABLE users ADD CONSTRAINT chk_users_bonus_balance_non_negative CHECK (bonus_balance >= 0) NOT VALID;
    END IF;
END $$;

ALTER TABLE usage_logs ADD COLUMN IF NOT EXISTS bonus_cost NUMERIC(20,8) NOT NULL DEFAULT 0;
DO $$ BEGIN
    IF NOT EXISTS (
        SELECT 1 FROM pg_constraint
        WHERE conname = 'chk_usage_logs_bonus_cost_non_negative'
          AND conrelid = 'usage_logs'::regclass
    ) THEN
        ALTER TABLE usage_logs ADD CONSTRAINT chk_usage_logs_bonus_cost_non_negative CHECK (bonus_cost >= 0) NOT VALID;
    END IF;
END $$;

CREATE TABLE reward_daily_budgets (
    budget_date DATE PRIMARY KEY,
    issued_credit NUMERIC(20,8) NOT NULL DEFAULT 0 CHECK (issued_credit >= 0),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE reward_checkin_networks (
    checkin_date DATE NOT NULL,
    network CIDR NOT NULL,
    checkins INT NOT NULL CHECK (checkins > 0),
    PRIMARY KEY (checkin_date, network)
);

CREATE TABLE bonus_balance_buckets (
    id BIGSERIAL PRIMARY KEY,
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    bucket_key VARCHAR(16) NOT NULL,
    granted_amount NUMERIC(20,8) NOT NULL DEFAULT 0 CHECK (granted_amount >= 0),
    consumed_amount NUMERIC(20,8) NOT NULL DEFAULT 0 CHECK (consumed_amount >= 0),
    expired_amount NUMERIC(20,8) NOT NULL DEFAULT 0 CHECK (expired_amount >= 0),
    revoked_amount NUMERIC(20,8) NOT NULL DEFAULT 0 CHECK (revoked_amount >= 0),
    reserved_amount NUMERIC(20,8) NOT NULL DEFAULT 0 CHECK (reserved_amount >= 0),
    remaining_amount NUMERIC(20,8) NOT NULL DEFAULT 0 CHECK (remaining_amount >= 0),
    expires_at TIMESTAMPTZ NOT NULL,
    status VARCHAR(16) NOT NULL DEFAULT 'active' CHECK (status IN ('active','consumed','expired','revoked')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    settled_at TIMESTAMPTZ,
    UNIQUE(user_id, bucket_key),
    CHECK (granted_amount = consumed_amount + expired_amount + revoked_amount + reserved_amount + remaining_amount)
);
CREATE INDEX bonus_balance_buckets_active_user_idx ON bonus_balance_buckets(user_id, expires_at, id) WHERE status = 'active';
CREATE INDEX bonus_balance_buckets_active_expiry_idx ON bonus_balance_buckets(expires_at) WHERE status = 'active';

-- Image holds reserve bonus without touching the permanent frozen wallet.
-- Keep the funding receipt for settlement retries, including session-wallet jobs.
CREATE TABLE batch_image_bonus_funding (
    batch_id TEXT PRIMARY KEY,
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    api_key_id BIGINT NOT NULL,
    reserved_bonus NUMERIC(20,8) NOT NULL CHECK (reserved_bonus > 0),
    bonus_cost NUMERIC(20,8) NOT NULL DEFAULT 0 CHECK (bonus_cost >= 0 AND bonus_cost <= reserved_bonus),
    state TEXT NOT NULL DEFAULT 'held' CHECK (state IN ('held','captured','released'))
);
CREATE TABLE batch_image_bonus_allocations (
    batch_id TEXT NOT NULL REFERENCES batch_image_bonus_funding(batch_id) ON DELETE CASCADE,
    bucket_id BIGINT NOT NULL REFERENCES bonus_balance_buckets(id) ON DELETE CASCADE,
    amount NUMERIC(20,8) NOT NULL CHECK (amount > 0),
    revoke_unused BOOLEAN NOT NULL DEFAULT FALSE,
    PRIMARY KEY (batch_id, bucket_id)
);
CREATE INDEX batch_image_bonus_allocations_bucket_idx ON batch_image_bonus_allocations(bucket_id);

-- Only bonus-spending requests need receipts. Keeping attribution separately
-- from best-effort usage writes allows idempotent retries to recover the split.
CREATE TABLE usage_bonus_receipts (
    request_id TEXT NOT NULL,
    api_key_id BIGINT NOT NULL,
    bonus_cost NUMERIC(20,8) NOT NULL CHECK (bonus_cost > 0),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (request_id, api_key_id)
);
CREATE INDEX usage_bonus_receipts_created_at_idx ON usage_bonus_receipts(created_at);

CREATE TABLE bonus_credit_ledger (
    id BIGSERIAL PRIMARY KEY,
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    bucket_id BIGINT NOT NULL REFERENCES bonus_balance_buckets(id) ON DELETE CASCADE,
    bucket_key VARCHAR(16) NOT NULL,
    event_type VARCHAR(32) NOT NULL CHECK (event_type IN ('grant','expired','revoked')),
    source_type VARCHAR(32) NOT NULL,
    source_ref VARCHAR(128) NOT NULL,
    amount NUMERIC(20,8) NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL,
    notes VARCHAR(200) NOT NULL DEFAULT '',
    operator_id BIGINT REFERENCES users(id) ON DELETE SET NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX bonus_credit_ledger_user_idx ON bonus_credit_ledger(user_id, created_at DESC);
CREATE INDEX bonus_credit_ledger_event_date_idx ON bonus_credit_ledger(event_type, created_at);
CREATE UNIQUE INDEX bonus_credit_ledger_unique_grant_idx ON bonus_credit_ledger(user_id, source_type, source_ref) WHERE event_type = 'grant';

CREATE TABLE reward_system_configs (
    id SMALLINT PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    revision BIGINT NOT NULL DEFAULT 1,
    config_json JSONB NOT NULL,
    updated_by BIGINT REFERENCES users(id) ON DELETE SET NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE TABLE user_checkin_records (
    id BIGSERIAL PRIMARY KEY,
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    checkin_date DATE NOT NULL,
    cycle_day SMALLINT NOT NULL CHECK (cycle_day BETWEEN 1 AND 31),
    streak_count INT NOT NULL,
    membership_level SMALLINT NOT NULL,
    multiplier_bps INT NOT NULL,
    base_credit NUMERIC(20,8) NOT NULL,
    final_credit NUMERIC(20,8) NOT NULL,
    streak_bonus_credit NUMERIC(20,8) NOT NULL DEFAULT 0,
    bucket_key VARCHAR(16) NOT NULL,
    bonus_lottery_tickets INT NOT NULL DEFAULT 0,
    bonus_water_drops INT NOT NULL DEFAULT 0,
    used_makeup_protection BOOLEAN NOT NULL DEFAULT FALSE,
    client_ip INET,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE(user_id, checkin_date)
);
CREATE INDEX user_checkin_records_ip_idx ON user_checkin_records(checkin_date, client_ip);

CREATE TABLE user_reward_wallets (
    user_id BIGINT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    lottery_tickets INT NOT NULL DEFAULT 0 CHECK (lottery_tickets >= 0),
    farm_coins BIGINT NOT NULL DEFAULT 0 CHECK (farm_coins >= 0),
    water_drops INT NOT NULL DEFAULT 0 CHECK (water_drops >= 0),
    seed_inventory JSONB NOT NULL DEFAULT '{}'::jsonb,
    current_streak INT NOT NULL DEFAULT 0,
    longest_streak INT NOT NULL DEFAULT 0,
    total_checkins INT NOT NULL DEFAULT 0,
    last_checkin_date DATE,
    makeup_used_month VARCHAR(7) NOT NULL DEFAULT '',
    makeup_used_count INT NOT NULL DEFAULT 0,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE TABLE user_farm_plots (
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    plot_index SMALLINT NOT NULL CHECK (plot_index BETWEEN 0 AND 15),
    crop_key VARCHAR(32) NOT NULL DEFAULT '',
    planted_at TIMESTAMPTZ,
    mature_at TIMESTAMPTZ,
    watered BOOLEAN NOT NULL DEFAULT FALSE,
    pest_active BOOLEAN NOT NULL DEFAULT FALSE,
    pest_cleared_at TIMESTAMPTZ,
    PRIMARY KEY (user_id, plot_index)
);
CREATE TABLE user_minigame_records (
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    game_key VARCHAR(32) NOT NULL CHECK (game_key IN ('turtle_run','2048','minesweeper')),
    best_score INT NOT NULL DEFAULT 0,
    best_meta JSONB NOT NULL DEFAULT '{}'::jsonb,
    play_count INT NOT NULL DEFAULT 0,
    last_play_new_record BOOLEAN NOT NULL DEFAULT FALSE,
    last_played_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (user_id, game_key)
);
CREATE TABLE reward_activity_logs (
    id BIGSERIAL PRIMARY KEY,
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    activity_type VARCHAR(32) NOT NULL,
    activity_date DATE NOT NULL,
    ref_key VARCHAR(64) NOT NULL DEFAULT '',
    payload JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX reward_activity_logs_user_idx ON reward_activity_logs(user_id, activity_type, activity_date);
CREATE INDEX reward_activity_logs_date_idx ON reward_activity_logs(activity_date, activity_type);
CREATE UNIQUE INDEX reward_activity_logs_daily_minigame_idx ON reward_activity_logs(user_id, activity_date) WHERE activity_type = 'minigame_claim';

INSERT INTO reward_system_configs(id, config_json) VALUES (1, $seed$
{
  "enabled": true,
  "checkin_enabled": true,
  "lottery_enabled": true,
  "farm_enabled": true,
  "minigames_enabled": true,
  "timezone": "Asia/Shanghai",
  "eligibility": {
    "min_total_recharged": 50,
    "min_membership_level": 1,
    "match_mode": "or"
  },
  "anti_abuse": {
    "require_captcha": true,
    "min_challenge_delay_ms": 800,
    "max_checkins_per_ip_daily": 3,
    "max_active_bonus_balance": 5.0,
    "daily_global_credit_budget": 200.0
  },
  "bonus_policy": {
    "expire_weeks_after_bucket": 1
  },
  "checkin": {
    "reward_mode": "random_range",
    "fixed_credit": 0.1,
    "min_credit": 0.05,
    "max_credit": 0.15,
    "cycle_days": 7,
    "streak_bonus_credit": 0.2,
    "streak_bonus_lottery_tickets": 1,
    "daily_water_drops": 1,
    "level_multipliers_bps": [10000, 11500, 13000, 15000, 17500, 20000, 25000],
    "monthly_makeup_protection_by_level": [0, 0, 1, 1, 2, 2, 3]
  },
  "lottery": {
    "daily_draw_limit": 10,
    "prizes": [
      { "id": "bonus_small", "name": "小额算力包", "type": "bonus_credit", "amount": 0.15, "weight": 38, "enabled": true },
      { "id": "bonus_medium", "name": "中额算力包", "type": "bonus_credit", "amount": 0.35, "weight": 22, "enabled": true },
      { "id": "bonus_large", "name": "高额算力盲盒", "type": "bonus_credit", "amount": 0.80, "weight": 8, "enabled": true },
      { "id": "bonus_jackpot", "name": "锦鲤算力大奖", "type": "bonus_credit", "amount": 2.00, "weight": 2, "enabled": true },
      { "id": "farm_coins_pack", "name": "丰收算力果", "type": "farm_coins", "amount": 120, "weight": 15, "enabled": true },
      { "id": "water_pack", "name": "加速露水礼盒", "type": "water_drops", "amount": 3, "weight": 10, "enabled": true },
      { "id": "rare_lotus_seed", "name": "Cache 锦鲤莲种子", "type": "rare_seed", "item_key": "cache_lotus", "amount": 1, "weight": 5, "enabled": true }
    ]
  },
  "farm": {
    "plots_by_level": [4, 5, 6, 7, 8, 9, 12],
    "water_speedup_percent": 20,
    "daily_pest_clear_limit": 5,
    "pest_clear_coins": 5,
    "crops": [
      { "key": "flash_sprout", "name": "Flash 嫩芽", "seed_cost": 10, "grow_minutes": 120, "harvest_coins": 22, "rare_only": false, "enabled": true },
      { "key": "sonnet_berry", "name": "Sonnet 浆果", "seed_cost": 25, "grow_minutes": 480, "harvest_coins": 81, "rare_only": false, "enabled": true },
      { "key": "opus_melon", "name": "Opus 金瓜", "seed_cost": 55, "grow_minutes": 1440, "harvest_coins": 247, "rare_only": false, "enabled": true },
      { "key": "cache_lotus", "name": "Cache 锦鲤莲", "seed_cost": 0, "grow_minutes": 720, "harvest_coins": 280, "bonus_lottery_tickets": 1, "rare_only": true, "enabled": true }
    ],
    "exchange_items": [
      { "id": "ex_credit_020", "name": "$0.20 限时算力额度", "target_type": "bonus_credit", "cost_coins": 200, "reward_amount": 0.20, "weekly_limit": 3, "enabled": true },
      { "id": "ex_credit_050", "name": "$0.50 限时算力额度", "target_type": "bonus_credit", "cost_coins": 480, "reward_amount": 0.50, "weekly_limit": 2, "enabled": true },
      { "id": "ex_lottery_ticket", "name": "盲盒抽奖券 ×1", "target_type": "lottery_ticket", "cost_coins": 160, "reward_amount": 1, "weekly_limit": 3, "enabled": true },
      { "id": "ex_water_drop", "name": "加速露水 ×2", "target_type": "water_drops", "cost_coins": 30, "reward_amount": 2, "weekly_limit": 10, "enabled": true }
    ]
  },
  "minigames": {
    "daily_claim_enabled": true,
    "daily_reward_coins": 40,
    "daily_reward_water_drops": 1,
    "daily_reward_bonus_credit": 0.0,
    "thresholds": {
      "turtle_run": 300,
      "2048": 256,
      "minesweeper": 1
    }
  }
}
$seed$::jsonb) ON CONFLICT (id) DO NOTHING;
