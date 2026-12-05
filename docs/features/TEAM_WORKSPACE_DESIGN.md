# 团队工作区（Team Workspace）技术设计方案（v2.1 定稿版 — Team Principal 架构）

> **目标仓库**：`Turtle-Li/sub2api`（基线 `fork/main`，严禁误用上游 `origin/main`）  
> **审核状态**：经 Claude Opus 5.5 两轮实码严苛审核，**P0 = 0、P1 = 0（全部闭环，PASS）**，已固化全部 10 条后端实现防错铁律（第 9 章），待 Owner 拍板后进入 Codex 后端实现与主控前端实现。

---

## 1. 核心架构选型：Team Principal（团队主体用户模型）

### 1.1 为什么采用 Team Principal
现有 `sub2api` 代码库中有 15+ 条准入、余额、并发、在途预留、批扣、媒体 Hold、个人 Key 列表、个人统计与蓝绿排空旧二进制路径默认以 `apiKey.User` / `cmd.UserID` 为付款主体。将 Team Key 挂在成员个人 `user_id` 下天然处于 fail-open 风险态（任一漏补丁路径或旧容器均会静默扣成员个人钱包）。

**定稿采用 Team Principal 模型**：
- 每个团队在创建时通过独立原生 SQL（不走注册/后台建用户默认赠金、订阅、配额、邀请逻辑）生成一行**不可登录的影子主体用户** `users(id = principal_user_id)`，并在 `team_principals(user_id PK, team_id UNIQUE)` 建立强映射；
- **所有团队 API Key（含 `member` 成员 Key 与 `service` 服务 Key）的 `api_keys.user_id` 一律指向 `team.principal_user_id`**，成员归属记在 `team_api_key_bindings.member_user_id`；
- **团队共享钱包即 `users(id = principal_user_id)` 的 `balance` / `frozen_balance` / `wallet_available_paid` / `wallet_frozen_paid` / `wallet_component_version`**，且 `bonus_balance` 恒为 0。

### 1.2 核心架构红利
1. **资金本金与退款 100% 守恒**：原生复用 `migrations/245` paid-first 触发器 `trg_users_sync_wallet_paid_components`、`payment_wallet_fundings` 与 `reviewBalanceRefund`；团队直充以 `order_type = 'balance'`、`user_id = principal_user_id` 下单，绝不污染成员/Owner 个人余额、个人 `redeem_codes` 与会员等级。
2. **个人划转天然防退款套利**：Owner 个人永久余额转入团队主体时，个人侧触发器自动 paid-first 扣减可退本金，团队主体侧通用入账自动归类为不可退 unattributed 资金（不增 `wallet_available_paid`）。
3. **高并发合批扣费零侵入**：`UsageBillingLaneCombiner` 已按 `cmd.UserID`（即 `principal_user_id`）分片，同团队多成员高并发请求自动走现有 `ApplyBatch`（至多 128 条单事务合批），**零改动 `UsageBillingLaneCombiner`、`RequestFingerprint` 与 `validateUsageBillingBatch`**。
4. **个人资产物理零串账**：成员个人 `/api/v1/keys`、`/api/v1/usage`、Dashboard、`CountByUserID`、Image/Video Studio (`OwnedSessionKeyAuth`、`image_studio_keys.go`)、个人 `bonus_balance`、`user_subscriptions`、`user_platform_quotas`、`user_group_rates` 全部天然物理隔离 Team Key，**零改动 12 个个人统计函数**。
5. **蓝绿排空与回滚安全降级**：即使灰度切流/旧容器排空，旧二进制扣的仍是团队主体钱包；团队归档/停用时同步将 `principal_user.status = 'disabled'`，冻结/吊销 Key 时同步将 `api_keys.status = 'disabled'`，确保旧二进制也立即拒绝。

### 1.3 Team Principal 影子账号的 8 项强制隔离护栏
1. **绝对禁登录与认证**：
   - `email = 'team-principal-' || team_id || '@team.sub2api.invalid'`（RFC 2606 保留域名）；
   - `password_hash = '!TEAM_PRINCIPAL_NO_LOGIN!'`；
   - 登录、找回密码、OAuth 绑定、Passkey、TOTP、JWT 鉴权中间件统一拒绝 `team_principals`；
   - `balance_notify_enabled = false`；**全局邮件发送层统一跳过 `*.invalid` 收件人**（覆盖直充成功、风控邮件等全部发信点）。
2. **后台用户管理与批量操作屏蔽**：
   - `user_repo.go` 管理端用户列表/搜索/统计默认过滤 `NOT EXISTS (SELECT 1 FROM team_principals tp WHERE tp.user_id = users.id)`；
   - 管理端通用写接口明确拒绝 `team_principals`：`UpdateUserBalance` (`admin_user.go:531`)、`BindUserAuthIdentity` (`admin_user.go:926`)、`BatchUpdate*`、改密、发重置卡、直接删除等（团队管理统一走 `/api/v1/admin/teams`）。
3. **屏蔽个人激励/返利/奖励金/会员**：
   - 团队命令强制 `DisallowBonusBalance = true`，且 `CardCollectionService.OfferUsage` (`gateway_usage_billing.go:436`) 及后台奖励/发卡均拒绝 `team_principals`，确保 `principal.bonus_balance` 恒为 0；
   - `payment_fulfillment.go` 推广返利（`affiliate`）遇到 `team_principals` 跳过（返利为 0）；
   - `membership` 与 `rewards` 模块均对 `team_principals` 不可达。
4. **内容审核按 Key/成员独立计数，彻底防全队连坐（修复 P1-3）**：
   - `content_moderation.go:2318-2357` 与 `content_moderation_repo.go:230-245` 对 Team Key（`team_api_key_bindings` 命中）**改按 `api_key_id`（或 `member_user_id`）独立统计违规次数与 `last_auto_ban` 重置时间**，不再按 `principal_user_id` 全队累加；
   - 触发自动封禁时，**严禁对 `principal_user` 调用 `userRepo.Update`**；改为单事务将 `team_api_key_bindings.status = 'suspended'` 且 `api_keys.status = 'disabled'`，并写 `team_audit_logs`；
   - 风控命中通知邮件改为发往该 `member_user_id` 真实邮箱与团队活跃 Owner/Admin 邮箱（绝不发 `.invalid`）。
5. **团队 Key 数量与创建频控豁免（修复 P1-1）**：
   - `api_key_repo.go:46-50, 105-121`（`MaxAPIKeysPerUserGroup = 5`）及 `api_key_service.go:456-478`（`MaxActivePerUser`、`MaxPerUserPerHour`）会卡死团队在同组内扩容；
   - 为 Team Key 创建与改组提供专用仓储/Service 豁免参数，跳过上述三项按单用户计数限制，改由 **`team_members.max_api_keys`（默认 10）与团队总 Key 上限（默认 200）** 控制。
6. **`/v1/usage` 隐藏团队总余额防泄露（`gateway_handler.go:2052-2082`）**：
   - Team API Key 调用 `/v1/usage` 时，**严禁返回 `principal_user.Balance`**；改为返回 `mode: "team_budget"`、`planName: "团队工作区"` 及该 Key/成员自身剩余预算（未设限则 `remaining: null`），且仅统计该 `apiKey.ID`。
7. **全站 Team Key DTO 强制脱敏与禁改订阅组**：
   - 禁止 Team Key 使用 `custom_key`；明文仅在创建与轮换（`rotate`）时返回一次；
   - 所有 DTO（含 `dto/mappers.go:86-93`、团队接口、Admin `users/:id/api-keys`、`groups/:id/api-keys`）对 Team Key 强制脱敏（`sk-****xxxx`）；
   - 管理端 `PUT /api/v1/admin/api-keys/:id` 对 Team Key 强制校验不得绑定 `subscription` 类型分组。
8. **主并发仅通过团队设置 + 并发围栏修改**：
   - `principal_user.concurrency` 只能通过团队设置修改，且必须调用 `BeginUserConcurrencyAuthorizationFenceMutationAfterUserLock` 同步并发授权围栏。

---

## 2. 数据库 Schema 设计（零改 Ent，低锁增量 SQL 迁移）

全部新表通过原生 SQL 迁移创建，Repository 直接持有 `*sql.DB`，**零修改 `ent/schema/*.go` 与任何核心热表物理列**。
- `backend/migrations/308_team_workspace_core.sql`：建表、CHECK 约束、索引；
- `backend/migrations/309_team_workspace_triggers.sql`：Auth Cache 失效触发器（含 `users` 成员封禁级联失效触发器）与不可变护栏触发器。

### 2.1 核心表 DDL（`308_team_workspace_core.sql`）

```sql
SET LOCAL lock_timeout = '5s';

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
```

### 2.2 事务性失效触发器与不可变护栏（`309_team_workspace_triggers.sql`）
- **完全复用 `migrations/184_auth_cache_invalidation_outbox.sql:28-39` 已有的 `enqueue_auth_cache_invalidation(raw_key TEXT)`**（内置 `sha256`，零 `pgcrypto` 依赖）；
- **精确按策略列过滤（`AFTER UPDATE OF ... WHEN (...)`）**：
  1. `teams`：策略/状态列变更时失效该团队所有活跃 `team_api_key_bindings` 对应的 `api_keys.key`；
  2. `team_members`：状态/角色/限额/白名单列变更时失效该成员在该团队下的全部 Key；
  3. `team_api_key_bindings`：策略/状态列变更或 `DELETE` 时失效该 Key；
  4. `team_projects`：`status / code / cost_center / daily_budget_cap / monthly_budget_cap` 变更时失效引用该项目的 Key；
  5. **`users` 独立触发器（修复 P1-2，严禁覆盖 184/195 既有函数）**：新增 `trg_users_team_member_auth_cache_invalidate`（`AFTER UPDATE OF status, deleted_at OR DELETE ON users`，`WHEN (TG_OP = 'DELETE' OR OLD.status IS DISTINCT FROM NEW.status OR OLD.deleted_at IS DISTINCT FROM NEW.deleted_at)`），查询 `team_api_key_bindings WHERE member_user_id = OLD.id` 关联的 `api_keys.key` 并调用 `PERFORM enqueue_auth_cache_invalidation(k.key)`！确保成员个人账号被站长封禁或删除时，其全部 Team Key 快照与长连接实时失效！
- **不可变护栏触发器**：
  - `team_api_key_bindings` 上 `BEFORE UPDATE` 禁止修改 `api_key_id` 与 `team_id`；
  - `teams` 上 `BEFORE UPDATE OR DELETE` 禁止修改 `id` / `principal_user_id` 与物理 `DELETE`（彻底杜绝 `teams` 行 `KEY SHARE` 冲突）。
- **必须配套编写 PostgreSQL 真实迁移测试**：对全部 5 个表执行真实 `INSERT` + `UPDATE` 验证 `auth_cache_invalidation_outbox` 正确入队且零运行时错误。

---

## 3. 鉴权、端点白名单、WS 瞬断、并发与四层防超扣设计

### 3.1 Auth Snapshot v1030（Fail-Closed 加载）
- `APIKeyAuthSnapshot` 新增可选字段 `Team *APIKeyTeamSnapshot`（含 `TeamID`, `TeamStatus`, `BillingTimezone`, `MemberUserID`, `MemberUserStatus` [同步成员个人 `users.status` 与未软删], `MemberStatus`, `MemberRole`, `KeyScope`, `BindingStatus`, `DefaultProjectID`, `DefaultProjectCode`, `DefaultCostCenter`, `AllowedProjectIDs`, `AllowHeaderProjectOverride`, 全部预算/并发/RPM 限额, `EffectiveAllowedGroupIDs`, `EffectiveAllowedModels`）；
- `apiKeyAuthSnapshotVersion = 1030`（与上游 `28/29/30` 错开）；
- **Fail-Closed 加载铁律**：在 `GetByKeyForAuth` 命中 `apiKey` 后，先按主键查 `team_api_key_bindings`（个人 Key 仅在缓存 miss 时多一次极快主键点查，不额外维护 `team_principals` 内存集合）。**若 `apiKey.UserID` 属于 `team_principals` 但 `team_api_key_bindings` 缺失或查询出错，必须直接报错拒绝，绝对不可当作个人 Key 写入缓存放行！**

### 3.2 端点类别白名单（默认 Fail-Closed，修复 P1-4）
一期采用 **端点类别白名单（Allowlist-by-default-deny）** 保护，防止任何延迟计费或长会话新端点静默绕过预算与冻结：
- **`teamGate.AdmitAPIKey(c, apiKey)` 仅放行以下明确支持的端点类别**：
  1. 同步/流式对话与补全：`/v1/messages`、`/v1/chat/completions`、`/v1/completions`、`/v1/responses`（含 HTTP 与 WS、`/openai/v1/*`、`/backend-api/codex/responses`、`/antigravity/v1/*`、`/v1beta/*`、`/antigravity/v1beta/*`）；
  2. 向量化与模型查询：`/v1/embeddings`、`/v1/models`、`/antigravity/models`；
  3. 同步一次性生图（走 `RecordUsage` 即时扣费的路径）；
  4. 元信息查询：`/v1/usage`（已隐藏团队总余额）、`/v1/sub2api/billing`。
- **默认拒绝（含明确封堵的高风险旁路）**：
  - `GrokRealtime` 长连接（`grok_audio.go:24-155`，`gateway.go:462-468, 639-645`）→ 返回 `403 TEAM_ENDPOINT_NOT_SUPPORTED`；
  - Grok 视频生成/编辑/续写 & Seedance tasks（`grok_media.go:826-870`，`gateway.go:538-540`）→ 返回 `403 TEAM_ENDPOINT_NOT_SUPPORTED`；
  - OpenAI Live（`handler/openai_live.go`）→ 返回 `403 TEAM_ENDPOINT_NOT_SUPPORTED`；
  - Batch Image & 异步视频（GoodPut / HiAPI / WorkBuddy / Muse）→ 入口白名单拒绝 + **仓储层唯一收口双重保险**（`ReserveBatchImageBalance` 与 `ReserveVideoJob` 检查 `EXISTS team_principals` 直接拒绝）。

### 3.3 请求准入与策略检查链路
1. **基础鉴权与状态检查（`admitLoadedAPIKey` & `api_key_auth_google.go`，置于 `SimpleMode` 早退之前）**：
   - `apiKey.Team != nil` 时执行 `teamGate.AdmitAPIKey(c, apiKey)`：
     1. 端点类别白名单校验；
     2. 校验 `TeamStatus == 'active'`、`BindingStatus == 'active'`；若 `KeyScope == 'member'`，额外校验 `MemberStatus == 'active'` 且 `MemberUserStatus == 'active'`；
     3. 校验分组：`group != nil && group.IsActive() && !group.IsSubscriptionType()`，且命中 `EffectiveAllowedGroupIDs`（若非空）；专属分组权限原生复用 `principal_user` 的 `user_allowed_groups`；
     4. 解析项目归因头（`X-Sub2-Project` / `X-Team-Project`）：
        - `AllowHeaderProjectOverride == false` → 忽略头，锁定 `DefaultProjectID / DefaultProjectCode / DefaultCostCenter`；
        - `AllowHeaderProjectOverride == true` → 强校验正则 `^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`、命中该团队活跃 `team_projects`、且落在 Key `AllowedProjectIDs` 白名单内，否则 `400 INVALID_TEAM_PROJECT`；
        - 解析结果以不可变 `ResolvedTeamAttribution` 显式写入本次请求克隆的 `apiKey` / `RecordUsageInput`（不依赖会被 worker 丢弃的 `c.Request.Context()`）；
     5. **转发上游前强制剥离** `X-Sub2-Project`、`X-Team-Project`、`X-Sub2-Cost-Center`、`X-Cost-Center`。
2. **模型白名单与 Fallback 护栏**：
   - 直接在 `middleware/group_model_allowlist.go`（HTTP）和 `openai_gateway_handler.go:2768,3351`（WS 逐帧，使用当轮刷新后快照）加窄 Hook 校验 `EffectiveAllowedModels`；
   - `gateway_handler.go:1059-1077` 分组 fallback 跳过订阅组及不在团队分组白名单中的目标组。
3. **OpenAI Responses WS 每一 Turn Fail-Closed 瞬断（注意执行顺序！）**：
   - **关键顺序（防错提醒 #4）**：在 `openai_gateway_handler.go` 中 `BeforeRequest`（~3389 行）在 `BeforeTurn` 之前执行；因此须先刷新本 turn 的最新 `apiKey` 快照，再顺序执行：
     1. Fail-Closed 校验：Key 缺失/非 active，或 `TeamStatus / BindingStatus / MemberStatus / MemberUserStatus` 任一非 active → 立即返回 `NewOpenAIWSClientCloseError(PolicyViolation)` 断开连接；
     2. 逐帧模型白名单校验（基于本 turn 新快照）；
     3. 在 `reserveInflightBalanceCtx` 执行团队总余额 + 成员/Key/项目二级预算预留校验（基于本 turn 新快照）。
4. **二级预算预检、在途预留与 Codex 兼容**：
   - 团队总钱包余额与在途预留原生复用 `principal_user`；
   - 成员 / Key / 项目三级预算在 `CheckRequestLimitsAfterFunding` + `reserveInflightBalanceCtx` + `ReserveFixedCharge` 挂窄 Hook，单次 Redis Lua 原子校验全部 `cap > 0` 维度：
     ```
     spent(scope, period) + inflight(scope, period) + estimate <= cap
     ```
     全部满足才原子累加 `inflight`（15m TTL），任一超限回滚拒绝；
   - **明确超额上界**：结算层永不拒单丢账，并发流式场景单波理论超额上界 ≈ `effective_concurrency × (max_single_request_cost - estimate)`，通过并发槽限制 + 预留把超额压到最小；
   - **Redis 故障保护**：仅对 `cap > 0` 维度通过 `singleflight + 2s 本地短缓存 + 熔断器` 回源查 PG，防 DB 雪崩；查库亦失败则 Fail-Closed 返 `503`；
   - **Codex 计费错误兼容（防错提醒 #5）**：一律经由现有 `abortWithClientBillingError` / `billingErrorDetails` 映射为白名单错误码 `USAGE_LIMIT_EXCEEDED` / `INSUFFICIENT_BALANCE`（Codex HTTP 收 400、WS 握手收 426，绝不手写裸 429/403），细分码（如 `TEAM_MEMBER_DAILY_BUDGET_EXCEEDED`）通过 `X-Sub2-Billing-Reason` 头与中文文案透出。
5. **成员/Key 二级并发槽 & RPM 限流**：
   - 团队总并发/总 RPM 由 `principal_user.concurrency` / `principal_user.rpm_limit` 原生承载；
   - 在 `ConcurrencyHelper`（`gateway_helper.go:237,270`）与 `CheckRequestLimitsAfterFunding` 叠加成员/Key 细粒度并发槽（Redis Lua 原子申请 + `context.AfterFunc` 必释放）与 RPM 计数。

### 3.4 完整全局行锁偏序与扣费事务 Hook（修复 P1-6）

#### 3.4.1 严格全局行锁偏序（严禁任何事务违反）
> **`usage_billing_dedup`（唯一键插入） → `groups (FOR SHARE)` → `payment_orders (FOR UPDATE)` → `user_subscriptions (FOR UPDATE)` → `teams (FOR NO KEY UPDATE，严禁 FOR UPDATE/DELETE/改 id)` → `users (FOR NO KEY UPDATE, 按 id ASC)` → `team_budget_counters (按复合主键 ASC)` → `api_keys (FOR NO KEY UPDATE, 按 id ASC)` → `accounts (FOR NO KEY UPDATE, 按 id ASC)`**

- `PATCH teams` 同步更新 `principal_user.concurrency` 时：先锁 `teams (FOR NO KEY UPDATE)`，再锁 `users(principal_user_id) (FOR NO KEY UPDATE)` 并调用 `BeginUserConcurrencyAuthorizationFenceMutationAfterUserLock`；
- 扣费事务写 `team_budget_counters / team_usage_attributions / team_wallet_ledger` 仅拿 `teams KEY SHARE`，与 `teams FOR NO KEY UPDATE` **完全兼容不互斥**，彻底消除 AB-BA 死锁！
- 必须编写 PostgreSQL 真实交叉并发事务（划转 + 充值 + 修改团队设置 + 批扣 + 吊销并发）死锁回归测试。

#### 3.4.2 扣费事务 Hook 精确落点（防错提醒 #2、#3、#10）
- **精确挂载位置**：在 `usage_billing_repo.go:206-222`（`Apply`）与 `usage_billing_batch_repo.go:88-93`（`ApplyBatch`）中，**紧跟 `bonusbalance.Deduct` 之后、`api_keys` 与 `accounts` 更新之前**，调用可空 Hook `applyTeamBillingPostDeductTx(ctx, tx, appliedCmds, afterBalance)`（仅处理 `applied` 的命令）：
  1. 团队命令强制 `DisallowBonusBalance = true` 且 `principal.bonus_balance == 0`，因此 `balance_after = after`，`balance_before = after + total_debited` 绝对精确；
  2. 按复合主键升序原子 UPSERT `team_budget_counters`（使用 8 位量化 `debited_amount`），跨阈值/触顶/低余额同事务写 `team_budget_alert_outbox (ON CONFLICT DO NOTHING)`；
  3. 批量插入 `team_usage_attributions (ON CONFLICT (request_id, api_key_id) DO NOTHING)`；
  4. 插入 1 条 `team_wallet_ledger`（`usage_debit` 或 `usage_batch_debit`，幂等键基于已通过 `usage_billing_dedup` 认领的排序后 `request_id` 哈希，batch fallback 逐条重试天然幂等）；
  5. 提交后释放 Redis 预算预留，并以 generation fence CAS 同步 Redis 预算缓存。
- **降级旧路径 Fail-Closed（防错提醒 #10）**：`gateway_usage_billing.go:145-180` 的 legacy `postUsageBilling` 降级路径若遇到带 `TeamBilling` 载荷的命令，必须直接返回错误 Fail-Closed，严禁静默绕过预算计数器与归因表。

---

## 4. 资金渠道、退款投影与企业对公发票设计

### 4.1 团队直充订单（修复 P1-5）
- **下单**（`POST /api/v1/teams/:team_id/wallet/recharge-orders`，权限：`owner` / `admin`）：
  - 在下单服务增加 `createOrderOptions{TeamID}`：
    - 金额校验复用现有已启用的**公开纯余额充值档位**（遵循 `payment_order.go:385-401`；`PurchaseRules` 仅放行公开受众档位、不检查 principal 个人历史充值门槛，屏蔽针对特定个人的私密卡）；
    - **强制剥离个人附加权益**：订单 `product_snapshot` 中强制置 `concurrency = 0`、`reset_cards = 0`，禁用个人优惠券（彻底防止 `grantPaymentOrderConcurrency` 覆盖 Owner 设置的团队并发，也避免退款触发并发回收）；
    - **充赠额度（已拍板）**：保留该公开充值档位自带的 `balance_bonus`（充赠比例与个人公开档位一致）；
    - **高频线下对公/直转入账**：管理端 `/admin/teams` 提供头等公民级的**「站长手动加款/调账」**弹窗（支持记录实付金额/赠送金额/收款备注与幂等键，直接入账团队公账并落 `team_wallet_ledger`，完美适配团队老板直接转账给站长的主流场景）；
    - `payment_orders.user_id = team.principal_user_id`、`order_type = 'balance'`，同事务插入 `team_payment_orders(order_id, team_id, initiated_by_user_id)`。
- **履约与退款**：
  - 支付回调复用 `ExecuteBalanceFulfillment` 入账 `principal_user`，Hook 补写 `team_wallet_ledger(entry_type='recharge_order', idempotency_key='payment_order:'||order_id)` 并跳过返利；
  - 管理员退款直接复用 `reviewBalanceRefund`（锁 `payment_orders → users(principal_user_id)`，与已开票订单互斥）；
  - **完整流水视图（防错提醒 #9）**：团队钱包流水接口 `GET /api/v1/teams/:team_id/wallet/ledger` 联合投影 `team_wallet_ledger` 与 `wallet_principal_events(user_id = principal_user_id, event_kind IN refund_*)`，确保退款冻结/扣回/释放全过程在团队账单中清晰可查，零额外修改退款状态机！

### 4.2 Owner 个人永久余额单向划转（`POST /api/v1/teams/:team_id/wallet/transfer-in`）
- 仅限 `owner`；强制校验 `Idempotency-Key` 与 `acknowledge_non_refundable: true`；
- 事务内按 `id ASC` 以 `FOR NO KEY UPDATE` 锁定 `owner_user` 与 `principal_user`，仅扣永久余额 `users.balance >= $amount`（不动 `bonus_balance`）；
- 设置 `SET LOCAL sub2api.wallet_event_kind = 'team_transfer_out'` / `'team_transfer_in'` 留痕 `wallet_principal_events`，个人侧补记负向流水（`redeem_codes` 负值，已核实不影响 `298_membership_levels.sql:6` 的 `value > 0` 会员统计），团队侧写 `team_wallet_ledger(entry_type='personal_transfer_in')`；提交后对双方执行带 fence 余额缓存失效；
- 禁止团队余额自助转回个人钱包。

### 4.3 企业对公发票闭环（防错提醒 #7）
- 团队订单对应的 `payment_invoice_requests.user_id` 统一写入 `order.UserID`（即 `team.principal_user_id`）；
- `payment_invoice.go`（`CreateOrResubmitInvoiceRequest`、`GetOrderInvoiceRequest` — 移除 L748/L787 硬编码的 `UserIDEQ(currentUserID)`）与 `payment_handler.go` 订单状态/取消/恢复端点统一走 `canAccessPaymentOrder(ctx, order, currentUserID)`：
  - 普通订单：`order.UserID == currentUserID`；
  - 团队订单（`team_payment_orders` 命中）：调用者必须是该团队当前 **`active owner` 或 `active admin`**（离职下单人自动失权）。

---

## 5. RBAC 权限矩阵、安全红线与后台 Worker 规范

- **角色矩阵**：同 v2（Owner 全权；Admin 管普通 Member、项目、充值、发票、全队报表，严禁平级操作 Admin/Owner 或自提额；Member 仅见自身限额、自身 Key、自身报表；`allow_member_create_key` 默认 `false`）。
- **邀请安全**：仅存 `token_hash`；通用链接数据库 CHECK 强锁 `role = 'member'`；`POST /api/v1/teams/invitations/{preview,accept}` Token 一律放 Body（不进 URL 日志）；防暴力限流；过期惰性判断，无需清理 worker。
- **零 SSRF 与防发信滥用**：一期无任意 `alert_webhook_url`；告警邮件仅发往活跃 Owner/Admin 站内真实邮箱，按 `team_budget_alert_outbox` 唯一键去重 + 团队频控。
- **CSV 导出**：仅对文本列（非数值列）防公式注入（`= + - @ \t \r` 前置 `'`），UTF-8 BOM，跨度 ≤ 93 天、明细 ≤ 50,000 行，keyset 分页 + `statement_timeout = '30s'` + 每团队同时最多 1 路并发导出锁。
- **后台 Worker**：仅 `team_budget_alert_worker` 一个后台协程，每次 tick 与任务认领必检 `runtimegate.SharedWorkAllowed()` + `FOR UPDATE SKIP LOCKED` + `cmd/server/wire.go` 注册 `Stop()`。

---

## 6. Prompt Cache 命中率统一口径

- 经实码核实 Anthropic/OpenAI/Gemini 三平台写入 `usage_logs.input_tokens` 均已扣除缓存部分，统一采用**加权总命中率**：
  $$\text{Cache Hit Rate} = \frac{\sum \text{cache\_read\_tokens}}{\sum (\text{input\_tokens} + \text{cache\_creation\_tokens} + \text{cache\_read\_tokens})}$$
- 仅统计 `billing_mode = 'token'` 且 `image_count = 0` 的请求；分母为 0 返回 `null`（前端显示 `—`）。

---

## 7. REST API 契约与前端信息架构

- **用户端路由（`/api/v1/teams`）**：团队 CRUD/转让/归档、成员治理/一键冻结/解冻/离职吊销、邀请 CRUD/POST preview & accept、钱包余额/联合流水/划转/直充/订单（复接企业发票）、项目目录 CRUD、团队 Key CRUD & Rotate、多维报表/趋势/流式 CSV 导出、审计日志。
- **管理端路由（`/api/v1/admin/teams`）**：全局团队列表、启停团队（联动 `principal_user.status`）、手动调账、专属分组与团队倍率授权。
- **前端模块（`frontend/src/features/team-workspace/`）**：左侧导航「团队工作区」（受 `team_workspace_enabled` 控制）+ 6 个 Tab（总览 / 成员与邀请 / 团队密钥 / 项目与成本报表 / 财务与对公发票 / 设置与审计）+ 邀请加入页（`/teams/join`）+ 管理端「团队管理」（`/admin/teams`）。

---

## 8. 低上游冲突边界与蓝绿发布门控

- **上游高频核心文件 0 行修改**：`gateway_service.go`、`billing_service.go`、`usage_billing_lane.go`、`user_group_rate_resolver.go`、`usage_log_repo_*.go` 全部零修改；`ent/schema/*.go` 零修改。
- **蓝绿发布两阶段门控**：
  1. 合入代码与迁移 `308/309`，站点开关 `team_workspace_enabled` 默认 `false`；完成蓝绿切流并确认全部旧容器（含 WS drain）与回滚槽位均已更新为支持 Team Principal 的版本；
  2. 开启 `team_workspace_enabled = true` 正式对外开放；一旦产生真实团队数据，禁止回退至不识别 `team_principals` 的旧镜像。

---

## 9. 后端实现防错铁律（Codex Implementation Guardrails）

以下 10 条为 Claude 两轮实码审核沉淀的强制验收红线，后端实现与单元测试必须 100% 覆盖：
1. **快照 Fail-Closed**：`apiKey.UserID` 属于 `team_principals` 但绑定缺失或查询出错时，一律拒绝且不写个人快照缓存。
2. **扣费 Hook 精确落点**：紧跟 `bonusbalance.Deduct` 之后、`api_keys` 与 `accounts` 更新之前（`usage_billing_repo.go:206-222`、`usage_billing_batch_repo.go:88-93`），仅处理 `applied` 命令。
3. **零 Bonus 与精准流水口径**：团队命令强制 `DisallowBonusBalance = true`，`CardCollectionService.OfferUsage` 与后台发卡拒绝 `team_principals`，保障 `principal.bonus_balance == 0` 且 `balance_before = after + sum`。
4. **WS 每 Turn 顺序正确**：`openai_gateway_handler.go` 中先刷新本 turn 最新快照并做 Fail-Closed 校验，再基于新快照执行逐帧模型白名单与 `BeforeRequest`（~3389 行）预算预留。
5. **Codex 错误兼容**：团队预算/余额拒绝一律经由现有 `abortWithClientBillingError` / `billingErrorDetails` 映射为白名单码（Codex HTTP 400 / WS 握手 426），不手写裸 429/403。
6. **状态联动保障旧二进制安全**：吊销绑定同事务将 `api_keys.status = 'disabled'`；团队停用/归档同事务将 `principal_user.status = 'disabled'`。
7. **发票查询归属**：团队订单 `payment_invoice_requests.user_id = order.UserID (principal)`，移除 `payment_invoice.go:748,787` 的 `UserIDEQ(currentUserID)`，改由 `canAccessPaymentOrder` 实时校验活跃 Owner/Admin。
8. **影子用户全路径封堵**：独立 SQL 创建 principal（无注册赠金/订阅/配额/邀请）；拦截 `admin_user.go` 余额/身份绑定/批量改写；JWT 中间件拒登；发信层统一跳过 `*.invalid`。
9. **完整退款流水投影**：团队流水查询联合投影 `team_wallet_ledger` 与 `wallet_principal_events`，完整覆盖退款冻结/扣回/释放。
10. **旧降级路径 Fail-Closed**：`gateway_usage_billing.go:145-180` 的 legacy `postUsageBilling` 遇到团队命令时必须报错 Fail-Closed，不可绕过预算与归因。
