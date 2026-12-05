SET LOCAL lock_timeout = '5s';

INSERT INTO settings (key, value, updated_at)
VALUES ('team_workspace_enabled', 'false', NOW())
ON CONFLICT (key) DO NOTHING;

-- 1. 团队工作区主表（钱包由 principal_user_id 对应的 users 行承载；严禁物理 DELETE 与修改 id）
CREATE TABLE IF NOT EXISTS teams (
    id                          BIGSERIAL PRIMARY KEY,
    slug                        VARCHAR(64) NOT NULL,
    name                        VARCHAR(120) NOT NULL,
    description                 TEXT NOT NULL DEFAULT '',
    owner_user_id               BIGINT NOT NULL,
    principal_user_id           BIGINT NOT NULL UNIQUE,
    status                      VARCHAR(20) NOT NULL DEFAULT 'active'
                                CHECK (status IN ('active', 'suspended', 'archived')),

    billing_timezone            VARCHAR(64) NOT NULL DEFAULT 'Asia/Shanghai',
    pending_billing_timezone    VARCHAR(64),
    timezone_effective_at       TIMESTAMPTZ,
    daily_budget_cap            NUMERIC(20,8) NOT NULL DEFAULT 0 CHECK (daily_budget_cap >= 0),
    monthly_budget_cap          NUMERIC(20,8) NOT NULL DEFAULT 0 CHECK (monthly_budget_cap >= 0),
    alert_threshold_pct         SMALLINT NOT NULL DEFAULT 80 CHECK (alert_threshold_pct BETWEEN 0 AND 100),
    low_balance_alert_threshold NUMERIC(20,8) NOT NULL DEFAULT 0 CHECK (low_balance_alert_threshold >= 0),

    allowed_group_ids           JSONB NOT NULL DEFAULT '[]'::jsonb,
    allowed_models              JSONB NOT NULL DEFAULT '[]'::jsonb,
    allow_member_create_key     BOOLEAN NOT NULL DEFAULT FALSE,
    max_members                 INT NOT NULL DEFAULT 50 CHECK (max_members >= 1 AND max_members <= 1000),
    max_api_keys                INT NOT NULL DEFAULT 200 CHECK (max_api_keys >= 1 AND max_api_keys <= 5000),

    invoice_profile             JSONB NOT NULL DEFAULT '{}'::jsonb,

    created_at                  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at                  TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    deleted_at                  TIMESTAMPTZ
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_teams_slug_active
    ON teams (LOWER(slug)) WHERE deleted_at IS NULL;
CREATE INDEX IF NOT EXISTS idx_teams_owner_user_id
    ON teams (owner_user_id) WHERE deleted_at IS NULL;

-- 2. 团队主体用户反查表（O(1) 主键识别影子用户）
CREATE TABLE IF NOT EXISTS team_principals (
    user_id     BIGINT PRIMARY KEY,
    team_id     BIGINT NOT NULL UNIQUE REFERENCES teams(id),
    created_at  TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- 3. 团队成员与成员级治理策略（支持已移除成员重新加入激活）
CREATE TABLE IF NOT EXISTS team_members (
    id                  BIGSERIAL PRIMARY KEY,
    team_id             BIGINT NOT NULL REFERENCES teams(id),
    user_id             BIGINT NOT NULL,
    role                VARCHAR(20) NOT NULL CHECK (role IN ('owner', 'admin', 'member')),
    status              VARCHAR(20) NOT NULL DEFAULT 'active'
                        CHECK (status IN ('active', 'suspended', 'removed')),

    daily_budget_cap    NUMERIC(20,8) NOT NULL DEFAULT 0 CHECK (daily_budget_cap >= 0),
    monthly_budget_cap  NUMERIC(20,8) NOT NULL DEFAULT 0 CHECK (monthly_budget_cap >= 0),
    alert_threshold_pct SMALLINT NOT NULL DEFAULT 80 CHECK (alert_threshold_pct BETWEEN 0 AND 100),
    concurrency_limit   INT NOT NULL DEFAULT 0 CHECK (concurrency_limit >= 0),
    rpm_limit           INT NOT NULL DEFAULT 0 CHECK (rpm_limit >= 0),
    allowed_group_ids   JSONB NOT NULL DEFAULT '[]'::jsonb,
    allowed_models      JSONB NOT NULL DEFAULT '[]'::jsonb,
    max_api_keys        INT NOT NULL DEFAULT 10 CHECK (max_api_keys >= 0),

    invited_by_user_id  BIGINT,
    joined_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    suspended_at        TIMESTAMPTZ,
    removed_at          TIMESTAMPTZ,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_team_members_team_user
    ON team_members (team_id, user_id);
CREATE UNIQUE INDEX IF NOT EXISTS idx_team_members_single_active_owner
    ON team_members (team_id) WHERE role = 'owner' AND status = 'active';
CREATE INDEX IF NOT EXISTS idx_team_members_user_active
    ON team_members (user_id, status);

-- 4. 团队邀请（仅存 SHA-256 token_hash；通用链接硬性限制 role='member'；过期惰性判定）
CREATE TABLE IF NOT EXISTS team_invitations (
    id                  BIGSERIAL PRIMARY KEY,
    team_id             BIGINT NOT NULL REFERENCES teams(id),
    token_hash          VARCHAR(64) NOT NULL UNIQUE,
    invite_type         VARCHAR(20) NOT NULL CHECK (invite_type IN ('email', 'link')),
    target_email        VARCHAR(255) NOT NULL DEFAULT '',
    role                VARCHAR(20) NOT NULL DEFAULT 'member' CHECK (role IN ('admin', 'member')),
    default_daily_cap   NUMERIC(20,8) NOT NULL DEFAULT 0 CHECK (default_daily_cap >= 0),
    default_monthly_cap NUMERIC(20,8) NOT NULL DEFAULT 0 CHECK (default_monthly_cap >= 0),
    max_uses            INT NOT NULL DEFAULT 1 CHECK (max_uses >= 1 AND max_uses <= 100),
    used_count          INT NOT NULL DEFAULT 0 CHECK (used_count >= 0 AND used_count <= max_uses),
    status              VARCHAR(20) NOT NULL DEFAULT 'active'
                        CHECK (status IN ('active', 'revoked', 'exhausted')),
    expires_at          TIMESTAMPTZ NOT NULL,
    created_by_user_id  BIGINT NOT NULL,
    revoked_by_user_id  BIGINT,
    revoked_at          TIMESTAMPTZ,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CHECK (invite_type <> 'link' OR role = 'member')
);

CREATE INDEX IF NOT EXISTS idx_team_invitations_team_status
    ON team_invitations (team_id, status, expires_at);

-- 5. 团队项目 / 成本中心目录
CREATE TABLE IF NOT EXISTS team_projects (
    id                  BIGSERIAL PRIMARY KEY,
    team_id             BIGINT NOT NULL REFERENCES teams(id),
    code                VARCHAR(64) NOT NULL,
    name                VARCHAR(120) NOT NULL,
    cost_center         VARCHAR(64) NOT NULL DEFAULT '',
    description         TEXT NOT NULL DEFAULT '',
    daily_budget_cap    NUMERIC(20,8) NOT NULL DEFAULT 0 CHECK (daily_budget_cap >= 0),
    monthly_budget_cap  NUMERIC(20,8) NOT NULL DEFAULT 0 CHECK (monthly_budget_cap >= 0),
    alert_threshold_pct SMALLINT NOT NULL DEFAULT 80 CHECK (alert_threshold_pct BETWEEN 0 AND 100),
    status              VARCHAR(20) NOT NULL DEFAULT 'active'
                        CHECK (status IN ('active', 'archived')),
    created_by_user_id  BIGINT NOT NULL,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at          TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_team_projects_team_code
    ON team_projects (team_id, LOWER(code));

-- 6. 团队 API Key 1:1 绑定表（api_keys.user_id = team.principal_user_id；无指向 api_keys 的 FK 防热表锁）
CREATE TABLE IF NOT EXISTS team_api_key_bindings (
    api_key_id                    BIGINT PRIMARY KEY,
    team_id                       BIGINT NOT NULL REFERENCES teams(id),
    member_user_id                BIGINT,
    key_scope                     VARCHAR(20) NOT NULL DEFAULT 'member'
                                  CHECK (key_scope IN ('member', 'service')),
    status                        VARCHAR(20) NOT NULL DEFAULT 'active'
                                  CHECK (status IN ('active', 'suspended', 'revoked')),
    suspension_reason             VARCHAR(32) NOT NULL DEFAULT '',
    default_project_id            BIGINT REFERENCES team_projects(id),
    allowed_project_ids           JSONB NOT NULL DEFAULT '[]'::jsonb,
    allow_header_project_override BOOLEAN NOT NULL DEFAULT FALSE,

    daily_budget_cap              NUMERIC(20,8) NOT NULL DEFAULT 0 CHECK (daily_budget_cap >= 0),
    monthly_budget_cap            NUMERIC(20,8) NOT NULL DEFAULT 0 CHECK (monthly_budget_cap >= 0),
    alert_threshold_pct           SMALLINT NOT NULL DEFAULT 80 CHECK (alert_threshold_pct BETWEEN 0 AND 100),
    concurrency_limit             INT NOT NULL DEFAULT 0 CHECK (concurrency_limit >= 0),
    rpm_limit                     INT NOT NULL DEFAULT 0 CHECK (rpm_limit >= 0),
    allowed_models                JSONB NOT NULL DEFAULT '[]'::jsonb,

    created_by_user_id            BIGINT NOT NULL,
    revoked_by_user_id            BIGINT,
    revoked_at                    TIMESTAMPTZ,
    created_at                    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at                    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CHECK (key_scope <> 'member' OR member_user_id IS NOT NULL)
);

CREATE INDEX IF NOT EXISTS idx_team_key_bindings_team_member
    ON team_api_key_bindings (team_id, member_user_id, status);
CREATE INDEX IF NOT EXISTS idx_team_key_bindings_member_active
    ON team_api_key_bindings (member_user_id) WHERE member_user_id IS NOT NULL AND status = 'active';
CREATE INDEX IF NOT EXISTS idx_team_key_bindings_team_project
    ON team_api_key_bindings (team_id, default_project_id) WHERE default_project_id IS NOT NULL;

-- 7. 团队预算周期计数器（O(1) 原子累加，支撑 team / member / api_key / project 日月预算）
CREATE TABLE IF NOT EXISTS team_budget_counters (
    team_id        BIGINT NOT NULL REFERENCES teams(id),
    scope_type     VARCHAR(16) NOT NULL CHECK (scope_type IN ('team', 'member', 'api_key', 'project')),
    scope_id       BIGINT NOT NULL,
    period_type    VARCHAR(10) NOT NULL CHECK (period_type IN ('daily', 'monthly')),
    period_key     VARCHAR(10) NOT NULL,
    spent_amount   NUMERIC(20,8) NOT NULL DEFAULT 0,
    request_count  BIGINT NOT NULL DEFAULT 0,
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (team_id, scope_type, scope_id, period_type, period_key)
);

-- 8. 团队钱包资金流水账（注：退款事件额外直接由 wallet_principal_events 联合投影，保障完整）
CREATE TABLE IF NOT EXISTS team_wallet_ledger (
    id              BIGSERIAL PRIMARY KEY,
    team_id         BIGINT NOT NULL REFERENCES teams(id),
    entry_type      VARCHAR(32) NOT NULL CHECK (entry_type IN (
                        'recharge_order',
                        'personal_transfer_in',
                        'admin_adjust',
                        'usage_debit',
                        'usage_batch_debit'
                    )),
    amount          NUMERIC(20,8) NOT NULL,
    balance_before  NUMERIC(20,8) NOT NULL,
    balance_after   NUMERIC(20,8) NOT NULL,
    actor_user_id   BIGINT,
    ref_type        VARCHAR(32) NOT NULL DEFAULT '',
    ref_id          VARCHAR(128) NOT NULL DEFAULT '',
    idempotency_key VARCHAR(160) NOT NULL,
    metadata        JSONB NOT NULL DEFAULT '{}'::jsonb,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_team_wallet_ledger_idem
    ON team_wallet_ledger (team_id, idempotency_key);
CREATE INDEX IF NOT EXISTS idx_team_wallet_ledger_team_created
    ON team_wallet_ledger (team_id, created_at DESC);

-- 9. 团队直充订单关联表（payment_orders.user_id = team.principal_user_id）
CREATE TABLE IF NOT EXISTS team_payment_orders (
    order_id             BIGINT PRIMARY KEY,
    team_id              BIGINT NOT NULL REFERENCES teams(id),
    initiated_by_user_id BIGINT NOT NULL,
    created_at           TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_team_payment_orders_team_created
    ON team_payment_orders (team_id, created_at DESC);

-- 10. 团队不可变成本归因明细表（与扣费同事务落库，保留 10 位参考费与 8 位实扣额；保留 180 天后归档）
CREATE TABLE IF NOT EXISTS team_usage_attributions (
    id                    BIGSERIAL PRIMARY KEY,
    team_id               BIGINT NOT NULL REFERENCES teams(id),
    request_id            VARCHAR(128) NOT NULL,
    api_key_id            BIGINT NOT NULL,
    member_user_id        BIGINT,
    project_id            BIGINT,
    project_code          VARCHAR(64) NOT NULL DEFAULT '',
    cost_center           VARCHAR(64) NOT NULL DEFAULT '',
    group_id              BIGINT,
    platform              VARCHAR(32) NOT NULL DEFAULT '',
    model                 VARCHAR(120) NOT NULL DEFAULT '',
    billing_mode          VARCHAR(20) NOT NULL DEFAULT 'token',
    input_tokens          INT NOT NULL DEFAULT 0,
    output_tokens         INT NOT NULL DEFAULT 0,
    cache_creation_tokens INT NOT NULL DEFAULT 0,
    cache_read_tokens     INT NOT NULL DEFAULT 0,
    image_count           INT NOT NULL DEFAULT 0,
    total_cost            NUMERIC(20,10) NOT NULL DEFAULT 0,
    actual_cost           NUMERIC(20,10) NOT NULL DEFAULT 0,
    debited_amount        NUMERIC(20,8) NOT NULL DEFAULT 0,
    created_at            TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE UNIQUE INDEX IF NOT EXISTS idx_team_usage_attributions_dedup
    ON team_usage_attributions (request_id, api_key_id);
CREATE INDEX IF NOT EXISTS idx_team_usage_attributions_team_time
    ON team_usage_attributions (team_id, created_at DESC, id DESC);
CREATE INDEX IF NOT EXISTS idx_team_usage_attributions_team_member_time
    ON team_usage_attributions (team_id, member_user_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_team_usage_attributions_team_project_time
    ON team_usage_attributions (team_id, project_id, created_at DESC);
CREATE INDEX IF NOT EXISTS idx_team_usage_attributions_team_key_time
    ON team_usage_attributions (team_id, api_key_id, created_at DESC);

-- 11. 团队预算与低余额预警 Outbox（仅发往活跃 Owner/Admin 邮箱，受 runtimegate 门控）
CREATE TABLE IF NOT EXISTS team_budget_alert_outbox (
    id              BIGSERIAL PRIMARY KEY,
    team_id         BIGINT NOT NULL REFERENCES teams(id),
    alert_kind      VARCHAR(24) NOT NULL CHECK (alert_kind IN ('budget_threshold', 'budget_exceeded', 'low_balance')),
    scope_type      VARCHAR(16) NOT NULL,
    scope_id        BIGINT NOT NULL,
    period_type     VARCHAR(10) NOT NULL,
    period_key      VARCHAR(16) NOT NULL,
    threshold_pct   SMALLINT NOT NULL DEFAULT 0,
    budget_cap      NUMERIC(20,8) NOT NULL DEFAULT 0,
    spent_amount    NUMERIC(20,8) NOT NULL DEFAULT 0,
    status          VARCHAR(20) NOT NULL DEFAULT 'pending'
                    CHECK (status IN ('pending', 'processing', 'sent', 'failed')),
    attempts        INT NOT NULL DEFAULT 0,
    next_attempt_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    last_error      TEXT NOT NULL DEFAULT '',
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE (team_id, alert_kind, scope_type, scope_id, period_type, period_key, threshold_pct)
);

-- 12. 团队管理审计日志（无指向 users 的 FK 防死锁）
CREATE TABLE IF NOT EXISTS team_audit_logs (
    id            BIGSERIAL PRIMARY KEY,
    team_id       BIGINT NOT NULL REFERENCES teams(id),
    actor_user_id BIGINT NOT NULL,
    action        VARCHAR(64) NOT NULL,
    target_type   VARCHAR(32) NOT NULL DEFAULT '',
    target_id     VARCHAR(64) NOT NULL DEFAULT '',
    detail        JSONB NOT NULL DEFAULT '{}'::jsonb,
    ip_address    VARCHAR(45) NOT NULL DEFAULT '',
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_team_audit_logs_team_created
    ON team_audit_logs (team_id, created_at DESC);
