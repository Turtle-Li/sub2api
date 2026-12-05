-- The runner globs *.sql, sorts lexically and keys its checksum by filename.
-- This fork migration follows all numbered source-schema migrations.
CREATE TABLE IF NOT EXISTS finance_daily_ledger (
    ledger_date DATE NOT NULL,
    group_id BIGINT NOT NULL,
    platform TEXT NOT NULL,
    account_id BIGINT NOT NULL,
    currency VARCHAR(3) NOT NULL CHECK (currency IN ('USD', 'CNY')),
    usage_count BIGINT NOT NULL,
    paid_usage_credits NUMERIC NOT NULL,
    bonus_usage_credits NUMERIC NOT NULL,
    estimated_upstream_cost NUMERIC NOT NULL,
    bonus_upstream_cost NUMERIC NOT NULL,
    bonus_upstream_cost_by_source JSONB NOT NULL,
    cash_conversion_rate NUMERIC,
    confirmed_cash_revenue NUMERIC,
    affiliate_accrued_credits NUMERIC NOT NULL,
    affiliate_accrual NUMERIC,
    estimated_gross_profit NUMERIC,
    refreshed_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (ledger_date, group_id, platform, account_id, currency)
);

-- Grants precede usage and have no group, account, or currency. Keep them
-- outside the dimensional ledger so neither joins nor filters multiply them.
CREATE TABLE IF NOT EXISTS finance_daily_reward_grants (
    ledger_date DATE NOT NULL,
    source_type TEXT NOT NULL,
    granted_credits NUMERIC NOT NULL,
    refreshed_at TIMESTAMPTZ NOT NULL,
    PRIMARY KEY (ledger_date, source_type)
);

-- An empty day is a valid completed snapshot, distinct from an unrun day.
CREATE TABLE IF NOT EXISTS finance_daily_ledger_runs (
    ledger_date DATE PRIMARY KEY,
    refreshed_at TIMESTAMPTZ NOT NULL
);
