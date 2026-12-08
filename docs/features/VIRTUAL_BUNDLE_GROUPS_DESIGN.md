# 分层虚拟集合分组（Virtual Bundle Group）、默认模板与可编辑客户端过滤规则技术设计方案（v1.0 实施契约版）

> **目标仓库**：`Turtle-Li/sub2api`（`sub2api-src`，基线 `main` @ `46b323ba40`）  
> **审核状态**：经 Antigravity (Gemini 4) × Codex (`gpt-6.2-sol`) 实码交叉架构评审，全部 P0/P1 阻断项已闭环。  
> **协作与写入边界**：
> - **后端（Codex 负责）**：严格限定 `sub2api-src/backend/`（含 SQL 迁移、Repository、Service、Middleware、Handler、Routes、Tests）；
> - **前端（主控负责）**：严格限定 `sub2api-src/frontend/`（含 API 封装、类型、Admin 编排/模板/过滤规则/Explain 界面、User & Team 建 Key 体验、Vitest/Typecheck/Build）；
> - **共享契约**：双方严格遵守本文档第 4～6 章的数据库表、REST API 路径、JSON Schema、错误码与测试门禁，遵守“同一 worktree 同一时间仅一个写入者”的串行协作纪律。

---

## 1. 核心架构与不可违背的工程铁律

1. **三元解耦（禁止仅浅拷贝替换 `APIKey.GroupID`）**：
   - `entry_group_id`：`api_keys.group_id` 绑定的虚拟集合入口组（承接 Key 身份、总额度 `Quota`、5h/1d/7d 窗口、入口授权、团队/用户绑定）；
   - `leaf_group_id`：运行时路由解析命中的最终基础叶子组（承接模型白名单、价卡/单价、用户×组倍率与 RPM、高峰倍率、账号调度与 `usage_logs.group_id`）；
   - `resolved_platform`：最终供应平台（落入 `composite` 叶子组时由既有 `CompositeRouteResolver` 二次解析，承接 `user_platform_quotas`、Channel 匹配与 Ops 分桶）。
2. **独立虚拟类型侧表，零污染 `groups.platform`、零改 `ent/schema`**：
   - 不新增 `platform = 'bundle'`，不改造 `composite` 为第二套父子关系；
   - 通过原生 SQL 迁移 `backend/migrations/fork_202612082030_virtual_bundle_groups.sql` 新建侧表：`group_bundles`、`group_bundle_routes`、`api_key_capability_scopes`、`bundle_client_model_profiles`；
   - Bundle 组在 `groups` 表中作为普通标准按量分组行承载名称、描述、i18n、排序、状态与可见性，**由 `group_bundles` 侧表唯一标定其为虚拟集合组**（禁止直接绑定上游账号、禁止配置独立价卡、禁止设置 `subscription_type = 'subscription'`）。
3. **经已发布路径派生的授权（Path-Derived Authorization）**：
   - 用户或团队拥有入口 Bundle 权限，则请求经该 Bundle 当前已发布版本（`published_revision`）合法路径路由至活跃叶子组时，自动获得该叶子组模型的调用授权（免逐个子分组单独开权限）；
   - 仍严格执行所有有效约束的交集：`bundle.state = 'published'`、叶子组 `status = 'active'`、叶子组 `ModelAllowlist`、实时 `media_studio_model_policy`、Key 级 `allowed_capabilities`、以及 Team/Member/Binding 的 `allowed_models` 与 `allowed_capabilities`；
   - 首期禁用从 Bundle 路由进入后的传统跨组 `FallbackGroupID`，防止隐式绕过发布路径。
4. **后台可编辑客户端模型过滤规则 + 范围/格式正交**：
   - `GET /v1/models`（及 `/backend-api/codex/models`）读取后台可编辑的 `bundle_client_model_profiles` 规则表，按优先级自动识别客户端（预置 Codex、Claude Code、以及默认禁用的 Cursor 示例），**仅过滤目录展示，绝不改变真实执行端点的调用权限**；
   - **筛选范围（`scope` / `capability` / `client_profile`）**与**响应结构（`format=codex` vs OpenAI `list`）**严格拆为两个正交参数；
   - **显式覆盖最高优先**（`?scope=all`、`?capability=...`、`X-Sub2-Client-Scope: all` 仅取消展示过滤，绝不扩权）；普通 API / Skill 未命中过滤规则时默认返回全量授权模型及扩展元数据（`capabilities`, `endpoints`, `modalities`）；
   - **先授权、后筛选、再算 ETag**：严禁对 Bundle 使用静态默认模型兜底，未接入端点（如尚未实现的 BGM）绝不提前宣告；ETag/304 必须包含完整授权、客户端 Profile、格式、显式范围与 `bundle_revision` / `profile_revision` / `policy_revision`，且先复核撤权再返回 304。
5. **团队工作台与异步媒体安全护栏**：
   - 团队 `teams.allowed_group_ids` / `team_members.allowed_group_ids` 可直接授权已发布的 Bundle；
   - **本期 Team Key 在 Bundle 下支持同步能力（对话、同步生图、同步 TTS）**；
   - **保留现有 `teamGatewayRouteAllowed` 与批量图/视频个人 Hold 对 `Team Principal` 的显式拒绝护栏**（等待独立 Phase 落地 Team Per-Seat 异步资金凭证后再按供应商放开），Team Key 通过 Bundle 调用异步批量图或异步视频时返回明确 403 错误码 `TEAM_ASYNC_MEDIA_NOT_SUPPORTED`；
   - 异步持久化任务反查必须始终携带 `user_id + api_key_id + entry_group_id`（个人 Key）归属校验，严禁退化为仅按 `task_id + user_id` 查询。
6. **蓝绿发布门禁**：
   - 站点总开关 `virtual_bundle_groups_enabled`（写入 `settings` 表，默认 `false`，同步透出 `/settings/public`、管理设置读写审计及 `api_contract_test.go`）；
   - 嵌套层级开关 `virtual_bundle_max_depth`（默认 `2`，即首发支持 `L1 → L0` 两层；后续切为 `3` 即可无缝开放 `L2 → L1 → L0` 三层，硬上限 `3` 个节点 / `2` 条边）；
   - 当 `virtual_bundle_groups_enabled = false` 时：禁止签发新的 Bundle API Key、用户/团队可用分组列表隐藏 Bundle 组、网关拒绝新 Bundle 提交（保留管理员只读查看/配置与 Explain 调试能力，方便全量升版后灰度验证）。

---

## 2. 数据库 Schema 设计（`backend/migrations/fork_202612082030_virtual_bundle_groups.sql`）

全部采用低锁幂等 DDL（`SET LOCAL lock_timeout = '5s'`，`IF NOT EXISTS`），不修改 `ent/schema/*.go`。

```sql
SET LOCAL lock_timeout = '5s';

-- 1. 站点蓝绿门控与嵌套上限配置
INSERT INTO settings (key, value, updated_at)
VALUES
    ('virtual_bundle_groups_enabled', 'false', NOW()),
    ('virtual_bundle_max_depth', '2', NOW())
ON CONFLICT (key) DO NOTHING;

-- 2. 虚拟集合分组主侧表（group_id 关联 groups.id；虚拟组不挂账号、不设价卡）
CREATE TABLE IF NOT EXISTS group_bundles (
    group_id           BIGINT PRIMARY KEY REFERENCES groups(id),
    tier               VARCHAR(16) NOT NULL DEFAULT 'scenario_l2'
                       CHECK (tier IN ('domain_l1', 'scenario_l2')),
    template_code      VARCHAR(64) NOT NULL DEFAULT '',
    state              VARCHAR(16) NOT NULL DEFAULT 'draft'
                       CHECK (state IN ('draft', 'published', 'disabled')),
    published_revision BIGINT NOT NULL DEFAULT 0 CHECK (published_revision >= 0),
    allow_team         BOOLEAN NOT NULL DEFAULT TRUE,
    capabilities_cache JSONB NOT NULL DEFAULT '[]'::jsonb,
    published_at       TIMESTAMPTZ,
    created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_group_bundles_state
    ON group_bundles (state);

-- 3. 虚拟集合分组路由边（支持草稿编辑 revision=0 与已发布快照 revision=published_revision）
CREATE TABLE IF NOT EXISTS group_bundle_routes (
    id                BIGSERIAL PRIMARY KEY,
    bundle_group_id   BIGINT NOT NULL REFERENCES group_bundles(group_id) ON DELETE CASCADE,
    revision          BIGINT NOT NULL DEFAULT 0 CHECK (revision >= 0),
    slot_key          VARCHAR(64) NOT NULL DEFAULT '',
    capability_domain VARCHAR(24) NOT NULL
                      CHECK (capability_domain IN ('chat', 'image', 'video', 'tts', 'stt', 'bgm')),
    endpoint_scope    VARCHAR(32) NOT NULL DEFAULT 'any'
                      CHECK (endpoint_scope IN (
                          'any', 'responses', 'messages', 'chat_completions', 'embeddings',
                          'gemini', 'images_realtime', 'images_batch', 'videos',
                          'audio_speech', 'audio_transcriptions', 'audio_music'
                      )),
    model_match_type  VARCHAR(16) NOT NULL DEFAULT 'any'
                      CHECK (model_match_type IN ('any', 'exact', 'prefix')),
    model_pattern     VARCHAR(128) NOT NULL DEFAULT '',
    target_group_id   BIGINT NOT NULL REFERENCES groups(id),
    priority          INT NOT NULL DEFAULT 100 CHECK (priority >= 0 AND priority <= 100000),
    enabled           BOOLEAN NOT NULL DEFAULT TRUE,
    created_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CHECK (bundle_group_id <> target_group_id)
);

CREATE INDEX IF NOT EXISTS idx_group_bundle_routes_bundle_rev
    ON group_bundle_routes (bundle_group_id, revision, capability_domain, priority, id);
CREATE INDEX IF NOT EXISTS idx_group_bundle_routes_target
    ON group_bundle_routes (target_group_id, revision);

-- 4. API Key 级可选能力裁剪（空/无记录 = 继承集合全部能力）
CREATE TABLE IF NOT EXISTS api_key_capability_scopes (
    api_key_id           BIGINT PRIMARY KEY REFERENCES api_keys(id) ON DELETE CASCADE,
    allowed_capabilities JSONB NOT NULL DEFAULT '[]'::jsonb,
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- 5. 后台可编辑的客户端模型过滤规则表
CREATE TABLE IF NOT EXISTS bundle_client_model_profiles (
    id             BIGSERIAL PRIMARY KEY,
    code           VARCHAR(64) NOT NULL UNIQUE,
    name           VARCHAR(120) NOT NULL,
    description    TEXT NOT NULL DEFAULT '',
    enabled        BOOLEAN NOT NULL DEFAULT TRUE,
    is_builtin     BOOLEAN NOT NULL DEFAULT FALSE,
    priority       INT NOT NULL DEFAULT 100 CHECK (priority >= 0 AND priority <= 100000),
    match_rules    JSONB NOT NULL DEFAULT '{}'::jsonb,
    filter_policy  JSONB NOT NULL DEFAULT '{}'::jsonb,
    revision       BIGINT NOT NULL DEFAULT 1,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at     TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX IF NOT EXISTS idx_bundle_client_profiles_enabled_prio
    ON bundle_client_model_profiles (enabled, priority, id);

-- 预置默认客户端过滤规则（幂等 seed）
INSERT INTO bundle_client_model_profiles
    (code, name, description, enabled, is_builtin, priority, match_rules, filter_policy)
VALUES
(
    'codex',
    'Codex CLI / IDE',
    '自动识别官方 Codex 客户端及 /backend-api/codex/models，仅展示兼容 Responses 协议的对话与编程模型，隐藏媒体模型。',
    TRUE,
    TRUE,
    10,
    '{"paths":["/backend-api/codex/models"],"query_params":[{"key":"format","value":"codex"}],"user_agent_prefixes":["codex_cli_rs/","codex_vscode/","codex-tui/","codex/"],"originator_values":["codex_cli_rs","codex_vscode"],"header_equals":[]}'::jsonb,
    '{"allowed_capabilities":["chat"],"allowed_protocols":["responses"],"model_include_patterns":[],"model_exclude_patterns":[],"response_format":"codex_manifest"}'::jsonb
),
(
    'claude_code',
    'Claude Code',
    '通过严格 claude-cli UA 识别 Claude Code 客户端，仅展示兼容 Anthropic Messages 协议的对话模型，不误伤普通 Anthropic SDK。',
    TRUE,
    TRUE,
    20,
    '{"paths":[],"query_params":[],"user_agent_prefixes":["claude-cli/"],"originator_values":[],"header_equals":[]}'::jsonb,
    '{"allowed_capabilities":["chat"],"allowed_protocols":["messages"],"model_include_patterns":[],"model_exclude_patterns":[],"response_format":"openai_list"}'::jsonb
),
(
    'cursor_ide',
    'Cursor / 对话 IDE 示例',
    '默认禁用的可扩展规则示例：启用后在 Cursor 中拉取模型仅展示对话模型，不影响通过 Skill 调媒体 API。',
    FALSE,
    TRUE,
    40,
    '{"paths":[],"query_params":[],"user_agent_prefixes":["Cursor/"],"originator_values":[],"header_equals":[]}'::jsonb,
    '{"allowed_capabilities":["chat"],"allowed_protocols":["chat_completions","responses","messages"],"model_include_patterns":[],"model_exclude_patterns":[],"response_format":"openai_list"}'::jsonb
)
ON CONFLICT (code) DO NOTHING;

-- 6. 审计与持久化媒体任务双组归属增量列（保持向后兼容，可空）
ALTER TABLE usage_logs
    ADD COLUMN IF NOT EXISTS entry_group_id BIGINT;
CREATE INDEX IF NOT EXISTS idx_usage_logs_entry_group_created
    ON usage_logs (entry_group_id, created_at DESC)
    WHERE entry_group_id IS NOT NULL;

ALTER TABLE goodput_video_jobs
    ADD COLUMN IF NOT EXISTS entry_group_id BIGINT;
CREATE INDEX IF NOT EXISTS idx_goodput_video_jobs_entry_key
    ON goodput_video_jobs (user_id, api_key_id, entry_group_id)
    WHERE entry_group_id IS NOT NULL;

ALTER TABLE batch_image_jobs
    ADD COLUMN IF NOT EXISTS entry_group_id BIGINT,
    ADD COLUMN IF NOT EXISTS execution_group_id BIGINT;
```

> **后端实现注意**：迁移编写前请核实 `goodput_video_jobs` 与 `batch_image_jobs` 的实际表名（如实际名为 `video_jobs` / `image_batch_jobs` 以真实迁移为准），保证迁移 SQL 可在干净数据库与线上历史数据库上幂等执行，并补充对应 migration test。

---

## 3. 预置默认虚拟分组模板（Bundle Templates）

后端固定提供以下 4 套开箱模板目录，并在 `GET /api/v1/admin/bundles/templates` 返回时自动扫描当前站点活跃的基础分组，给出每个槽位的 `suggested_group_ids`（推荐候选组）：

| `code` | 名称 | 默认层级 | 预置能力槽位（`slots`） |
| :--- | :--- | :--- | :--- |
| `video_editing_suite` | **视频剪辑全链路套装**（推荐） | `scenario_l2` | 1. `codex_director`（`chat` / `responses`，Codex 编码与导演对话，必填建议）<br>2. `claude_script`（`chat` / `messages`，Claude 剧本与分镜对话，必填建议）<br>3. `image_studio`（`image` / `any`，全能生图：分镜/封面/参考图）<br>4. `video_studio`（`video` / `videos`，全能生视频：文生/图生/参考生）<br>5. `tts_voice`（`tts` / `audio_speech`，AI 配音与旁白）<br>6. `bgm_music`（`bgm` / `audio_music`，AI 配乐/BGM，**`optional: true`, `upcoming: true`**——当前无渠道时可留空不阻断发布，后续接通即挂即用） |
| `media_creation_suite` | **全能多模态创作套装** | `scenario_l2` | `image_studio`（`image`）+ `video_studio`（`video`）+ `tts_voice`（`tts`）+ `bgm_music`（`bgm`, `optional/upcoming`） |
| `coding_all_in_one` | **全能编码与对话套装** | `domain_l1` | `codex_director`（`chat` / `responses`）+ `claude_script`（`chat` / `messages`） |
| `audio_studio_suite` | **音频与配音套装** | `domain_l1` | `tts_voice`（`tts`）+ `stt_transcribe`（`stt`, `optional`）+ `bgm_music`（`bgm`, `optional/upcoming`） |

---

## 4. 后端热路径、路由算法与安全细节（Codex 实码实现规范）

### 4.1 不可变路由决策对象与中间件落点
- Auth Cache **仅缓存原始 `APIKey` 绑定**（不写入叶子投影，不改共享 `Group` 对象）。
- Bundle 路由缓存按 `published_revision` 维护不可变编译图，并在以下写操作时触发反向失效：Bundle 发布/停用、目标叶子组状态/白名单/模型定价更新、客户端过滤规则更新、`media_studio_model_policy` 更新。
- 在 `apiKeyAuth`（含 `teamGate`）之后、`groupModelAllowlist` 之前挂载 `BundleRouteMiddleware`：
  1. 若 `apiKey.Group` 非 Bundle，直接 `c.Next()`，零开销；
  2. 若 `virtual_bundle_groups_enabled == false` 或 `bundle.state != 'published'`，直接 fail-closed 返回 `403 BUNDLE_GROUP_DISABLED`；
  3. 识别请求端点对应的 `(capability_domain, endpoint_scope)`：
     - `/v1/chat/completions`, `/chat/completions` → `("chat", "chat_completions")`
     - `/v1/responses`, `/responses`, `/backend-api/codex/responses` → `("chat", "responses")`
     - `/v1/messages`, `/messages`, `/v1/messages/count_tokens` → `("chat", "messages")`
     - `/v1/embeddings`, `/embeddings` → `("chat", "embeddings")`
     - `/v1beta/models/*`（仅显式允许的 `generateContent`/`streamGenerateContent`/`models`）→ `("chat", "gemini")`
     - `/v1/images/generations`, `/v1/images/edits`, `/v1/images/generations/async` → `("image", "images_realtime")`
     - `/v1/images/batches*` → `("image", "images_batch")`
     - `/v1/videos*` → `("video", "videos")`
     - `/v1/audio/speech`, `/v1/tts`, `/v1/custom-voices*` → `("tts", "audio_speech")`
     - `/v1/audio/transcriptions`, `/v1/audio/translations`, `/v1/stt` → `("stt", "audio_transcriptions")`
     - 未列入显式映射表的路径（及当前未接通的 `/v1/audio/music*`）fail-closed 返回 `404 BUNDLE_ENDPOINT_NOT_SUPPORTED`；
  4. **Team 异步媒体门禁**：若 `apiKey.IsTeamCredential()` 且命中批量图或持久化视频提交/查询，保持现有拒绝语义并返回 `403 TEAM_ASYNC_MEDIA_NOT_SUPPORTED`；
  5. **Key 级能力裁剪校验**：若 `api_key_capability_scopes` 非空且不包含该 `capability_domain`，返回 `403 API_KEY_CAPABILITY_DENIED`；
  6. **按 `(capability_domain, endpoint_scope, model)` 递归解析至叶子组**：
     - 匹配优先级：`exact` > 最长 `prefix` > `any`，同级按 `endpoint_scope` 精确匹配 > `any`，再按 `priority ASC`, `id ASC`；
     - 递归时维护 `visited` 集合与 `depth <= max_depth`（受站点配置 `virtual_bundle_max_depth` 与硬上限 `3` 双约束）；
     - **无 `model` 异步任务查询/下载/取消**：必须带 `user_id + api_key_id + entry_group_id` 从任务表反查 `execution_group_id`（单目标且无任务记录时仅在受权任务存在下放行）；
  7. 校验叶子组 `status == 'active'`、非个人订阅组、且通过实时 `media_studio_model_policy`；
  8. 写入 `ResolvedBundleDecision` 至 `ctx`；向下游传递投影适配视图时，明确保存 `EntryGroupID` 供：
     - `usage_logs.entry_group_id` 写入；
     - 视频预留 SQL（修改预留查询兼容：`api_keys.group_id = $entry_group_id` 且任务表持久化 `entry_group_id` 与 `execution_group_id` / `group_id = leaf`）；
     - 批量图落库记录 `entry_group_id` + `execution_group_id`；
     - Team 同步资金预留路径识别经已发布 Bundle 路径派生的合法授权（校验 `entry_group_id` 在 Team/Member 允许列表 + `bundle_revision` 合法路由到 `leaf_group_id` + `allowed_models` 交集）。

### 4.2 客户端自适应 `/v1/models` 与 `GET /v1/capabilities`
- 规则判定顺序（仅作用于 Bundle Key；非 Bundle 老 Key 100% 保持既有行为）：
  1. 检查显式覆盖参数：`scope=all` / `X-Sub2-Client-Scope: all`（取消展示过滤，保留授权裁剪）或 `capability=image,video,...`；
  2. 否则按 `priority ASC` 遍历 `bundle_client_model_profiles` 中 `enabled = true` 的规则，逐条匹配 `paths`、`query_params`、`user_agent_prefixes`、`originator_values`、`header_equals`；
  3. 确定最终 `effective_response_format`：
     - 显式 `?format=codex` 或路径 `/backend-api/codex/models` → `codex_manifest`；
     - 显式 `?format=openai` → `openai_list`；
     - 否则跟随命中规则的 `filter_policy.response_format`（未命中则 `openai_list`）；
  4. **先授权聚合**：遍历该 Bundle 已发布图下的所有活跃叶子组，聚合实际可用模型（**不回落静态默认假模型**），与叶子白名单、实时 `media_studio_model_policy`、Key `allowed_capabilities`、Team/Member `allowed_models` 取交集，并为每个模型打标 `capabilities`、`protocols`、`endpoints`；
  5. **后展示过滤**：若未设置 `scope=all` 且命中客户端规则，按规则的 `allowed_capabilities`、`allowed_protocols`、`model_include_patterns`、`model_exclude_patterns` 过滤；
  6. **先复核撤权，再生成强隔离 ETag**：ETag 哈希输入包含 `entry_group_id + bundle_revision + profiles_revision + media_policy_revision + auth_scope_digest + client_profile_code + explicit_scope + response_format + model_ids_digest`。

---

## 5. REST API 共享契约（前后端严格对齐）

### 5.1 系统设置开关（扩展现有设置契约）
- `GET /api/v1/settings/public` & `GET/PUT /api/v1/admin/settings` 新增字段：
  ```json
  {
    "virtual_bundle_groups_enabled": false,
    "virtual_bundle_max_depth": 2
  }
  ```

### 5.2 管理员：虚拟集合分组管理（`/api/v1/admin/bundles`）
- **`GET /api/v1/admin/bundles/templates`** — 获取预置模板列表 + 站点候选子分组推荐：
  ```json
  {
    "code": 0,
    "data": {
      "templates": [
        {
          "code": "video_editing_suite",
          "name": "视频剪辑全链路套装",
          "description": "一站式包含 Codex 编码/导演、Claude 脚本、全能生图、全能生视频、AI 配音及预留 BGM 槽位",
          "default_tier": "scenario_l2",
          "slots": [
            {
              "slot_key": "codex_director",
              "label": "Codex 对话 / 导演模型",
              "capability_domain": "chat",
              "endpoint_scope": "responses",
              "model_match_type": "any",
              "model_pattern": "",
              "priority": 10,
              "optional": false,
              "upcoming": false,
              "suggested_group_ids": [12]
            }
          ]
        }
      ],
      "candidate_groups": [
        {
          "id": 12,
          "name": "OpenAI 标准钱包组",
          "platform": "openai",
          "status": "active",
          "is_bundle": false,
          "is_exclusive": false,
          "subscription_type": "standard",
          "detected_capabilities": ["chat", "image"]
        }
      ]
    }
  }
  ```
- **`GET /api/v1/admin/bundles`** — 列出所有虚拟集合分组（支持 `state`、`tier`、`search` 过滤）：
  返回 `items[]`，每项含 `group_id, name, description, tier, template_code, state, published_revision, allow_team, capabilities, draft_route_count, published_route_count, has_unpublished_changes, active_key_count, updated_at`。
- **`POST /api/v1/admin/bundles`** — 创建虚拟集合分组（支持直接从模板或自定义路由创建，并可选 `publish_immediately: true`）：
  ```json
  {
    "name": "视频剪辑全链路套装",
    "description": "一把 Key 通用 Codex / Claude Code 与全部视频工作流 Skill",
    "tier": "scenario_l2",
    "template_code": "video_editing_suite",
    "allow_team": true,
    "is_exclusive": false,
    "routes": [
      {
        "slot_key": "codex_director",
        "capability_domain": "chat",
        "endpoint_scope": "responses",
        "model_match_type": "any",
        "model_pattern": "",
        "target_group_id": 12,
        "priority": 10,
        "enabled": true
      }
    ],
    "publish_immediately": true
  }
  ```
- **`GET /api/v1/admin/bundles/:group_id`** — 获取集合详情（包含 `draft_routes[]`、`published_routes[]`、扩展后的能力摘要与拓扑层级视图）。
- **`PUT /api/v1/admin/bundles/:group_id`** — 更新元信息与草稿路由（传 `expected_updated_at` 防并发覆盖）。
- **`POST /api/v1/admin/bundles/:group_id/publish`** — 串行事务锁内执行全图防环校验、深度校验（`<= virtual_bundle_max_depth` 且 `<= 3`）、订阅组校验，递增 `published_revision` 并刷新编译路由缓存与反向失效索引。
- **`POST /api/v1/admin/bundles/:group_id/state`** — 启停状态切换（`{"state": "disabled" | "published"}`）。
- **`DELETE /api/v1/admin/bundles/:group_id`** — 仅允许删除无绑定活跃 API Key 且未被其他 Bundle 引用的虚拟集合组。
- **`POST /api/v1/admin/bundles/:group_id/explain`** — **Route Explain 路由与客户端目录模拟诊断**（复用正式解析器，绝不泄露上游账号）：
  - 请求：
    ```json
    {
      "use_draft": true,
      "endpoint_path": "/v1/videos",
      "http_method": "POST",
      "model": "wan/wan3.0-video",
      "simulate_client": {
        "user_agent": "codex_cli_rs/0.146.0",
        "originator": "codex_cli_rs",
        "query_scope": "",
        "query_format": ""
      }
    }
    ```
  - 响应：
    ```json
    {
      "code": 0,
      "data": {
        "matched": true,
        "capability_domain": "video",
        "endpoint_scope": "videos",
        "route_chain": [
          { "group_id": 90, "name": "视频剪辑全链路套装", "is_bundle": true, "matched_route_id": 4 },
          { "group_id": 18, "name": "统一生视频组", "is_bundle": false, "platform": "openai" }
        ],
        "leaf_group_id": 18,
        "leaf_group_name": "统一生视频组",
        "resolved_platform": "openai",
        "reject_reason": "",
        "eliminated_candidates": [
          { "route_id": 5, "target_group_id": 22, "reason": "capability_mismatch" }
        ],
        "client_profile_simulation": {
          "matched_profile_code": "codex",
          "matched_profile_name": "Codex CLI / IDE",
          "response_format": "codex_manifest",
          "visible_model_count": 6,
          "hidden_model_count": 14,
          "sample_visible_models": ["gpt-5.4", "gpt-5.3-codex"]
        }
      }
    }
    ```

### 5.3 管理员：可编辑客户端模型过滤规则（`/api/v1/admin/bundles/client-profiles`）
- **`GET /api/v1/admin/bundles/client-profiles`** — 列出所有过滤规则（按 `priority ASC`）。
- **`POST /api/v1/admin/bundles/client-profiles`** — 新建自定义客户端规则（校验 `code` 格式与防宽泛误伤护栏：至少配置 1 项有效匹配条件，禁止仅配 `anthropic-version` 或空前缀）。
- **`PUT /api/v1/admin/bundles/client-profiles/:id`** — 编辑规则（支持改名、启停、优先级、匹配条件、过滤策略）。
- **`DELETE /api/v1/admin/bundles/client-profiles/:id`** — 删除自定义规则（`is_builtin = true` 返回 `400 BUILTIN_PROFILE_CANNOT_DELETE`）。
- **`POST /api/v1/admin/bundles/client-profiles/:id/reset`** — 将内置规则一键恢复默认配置。
- **`POST /api/v1/admin/bundles/client-profiles/simulate`** — 输入模拟 `{ path, query, user_agent, originator, headers }`，实时返回命中的规则及原因。

### 5.4 用户端 & 团队端：套装可见性与 Key 能力裁剪
- 现有 `GET /api/v1/groups/available`（及团队可用分组列表）对每个 Group DTO 增量透出只读字段（向下兼容）：
  ```json
  {
    "is_bundle": true,
    "bundle_tier": "scenario_l2",
    "bundle_template_code": "video_editing_suite",
    "bundle_capabilities": ["chat", "image", "video", "tts"]
  }
  ```
- 现有 `POST /api/v1/keys` & `PUT /api/v1/keys/:id`（及团队 `WriteKey`）接受可选字段：
  ```json
  {
    "allowed_capabilities": ["chat", "image", "tts"]
  }
  ```
  空数组或省略 = 继承集合组全部能力；非空时仅允许集合组声明能力的子集；`DTO.APIKey` 返回 `allowed_capabilities`。
- 网关新增 **`GET /v1/capabilities`**（Bearer API Key 鉴权）：返回当前 Key 的入口组信息、有效能力列表、标准端点映射与各能力下实际授权的可用模型数组，供外部 Agent Skill 零硬编码调用。

---

## 6. 核心错误码契约

| HTTP | `reason` / `code` | 含义 |
| :---: | :--- | :--- |
| 400 | `BUNDLE_CYCLE_DETECTED` | 编排/发布时检测到路由环 |
| 400 | `BUNDLE_MAX_DEPTH_EXCEEDED` | 超过当前允许的最大嵌套深度 |
| 400 | `BUNDLE_SUBSCRIPTION_GROUP_FORBIDDEN` | 禁止将个人 `subscription` 订阅组纳入虚拟集合 |
| 400 | `BUNDLE_CLIENT_PROFILE_INVALID` | 客户端过滤规则不合法（空匹配器或过于宽泛如仅 `anthropic-version`） |
| 403 | `BUNDLE_GROUP_DISABLED` | 站点未开启集合分组功能或该集合组未发布/已停用 |
| 403 | `API_KEY_CAPABILITY_DENIED` | 当前 API Key 的能力裁剪开关禁用了该能力域 |
| 403 | `TEAM_ASYNC_MEDIA_NOT_SUPPORTED` | Team Key 暂不支持异步批量图/视频提交（同步能力已支持） |
| 404 | `BUNDLE_CAPABILITY_NOT_CONFIGURED` | 当前集合组未配置该能力域/模型的目标子分组 |
| 404 | `BUNDLE_ENDPOINT_NOT_SUPPORTED` | 该端点尚未纳入集合组路由支持表 |
| 409 | `BUNDLE_CONCURRENT_MODIFICATION` | 乐观锁冲突，需刷新后重试 |

---

## 7. 验证与验收门禁

1. **后端验证（Codex 交付必跑）**：
   - `cd backend && go test -race -count=1 ./internal/service/... ./internal/handler/... ./internal/server/... ./internal/repository/...`（覆盖迁移、防环/深度限制、客户端过滤规则与防误判、ETag 隔离、`ResolvedBundleDecision` 路由、双组落账、Key 能力裁剪、`api_contract_test`、以及 Team 同步放行 + 异步拒绝护栏）。
2. **前端验证（主控交付必跑）**：
   - `cd frontend && pnpm typecheck && npx vitest run && npm run build`。
3. **跨模型审查与文档同步**：
   - 前后端完工后由独立视角审查 diff，确认无 P0/P1 缺陷，再同步更新 `docs/operations/PROJECT_ARCHITECTURE_AND_BRANCHES.md`。
