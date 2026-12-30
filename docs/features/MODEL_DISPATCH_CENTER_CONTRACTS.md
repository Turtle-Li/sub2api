# 独立 AI 模型调度中心 — 阶段 1 / 阶段 2 共享接口与架构契约（已冻结）

> **基线**：基于阶段 0 本地 commit `915a73a9f3`（`feat/model-dispatch-center`）
> **权威依据**：
> - `/Users/lijiayu/auto_work/sub2 api/docs/model-dispatch-center-design-20261218.md`
> - `/Users/lijiayu/auto_work/sub2 api/docs/model-dispatch-center-claude-review-20261218.md`
> **约束**：主站后端（`backend/`）、前端（`frontend/`）、CLI（`cli/`）与独立调度中心（`services/model-dispatch-center/`）必须 100% 严格遵循本文档的路由、签名、字段、错误码与定价公式；任何单边偏离视为契约缺陷。

---

## 1. 安全鉴权、HMAC 防重放与急停契约（P0-7）

### 1.1 专用权限目录（`backend/internal/pkg/adminaccess/catalog.go`）
全部新增路由位于 `/api/v1/admin/dispatch/*`，全部登记为 `scope = "global"`：

| 权限 ID | 允许路由（方法 + 完整路径） | 说明 |
|---|---|---|
| `dispatch:read` | `GET /dispatch/publications/:idempotency_key` | 只读查询发布事实，不授予租约或写操作 |
| `dispatch.catalog.read` | `GET /dispatch/identity`, `GET /dispatch/capabilities`, `GET /dispatch/catalog`, `GET /dispatch/upstream-models`, `GET /dispatch/publications/:idempotency_key`, `POST /dispatch/lease` | 读取站点、目录、发布事实及续租 |
| `dispatch.plan` | `POST /dispatch/plan` | 执行视频/LLM 领域发布前检查与方案生成（含 `l1_eligible` 裁决与 `min_effective_factor`） |
| `dispatch.apply.video` | `POST /dispatch/apply`, `POST /dispatch/rollback`（仅当 `domain == "video.cc"`） | 执行视频动态注册表快照激活、受管分组价格/白名单发布与一键回滚 |
| `dispatch.apply.llm_observe` | `POST /dispatch/apply`（`domain="llm"`、`execution_mode="l2_approved"`；`mode` 可省略或为 `observe_or_l2_approved`） | 仅限有 `approval_ref` 的 L2 定价提案，传 `llm_payload`，不得混入 `video_payload`，永不允许 L1 |
| `dispatch.apply.media_price` | `POST /dispatch/apply`（`domain="media.price"`、`execution_mode="l2_approved"`） | 仅限带飞书 `approval_ref` 的 L2 媒体渠道调价提案，传 `media_price_payload`（受控 11 模型白名单），永不允许 L1 或 rollback |
| `dispatch.probe.run` | `POST /dispatch/probes` | 通过主站 Probe Broker 执行受控探针 |

**强制隔离规则**：
1. **禁止 `FullAccess` 密钥调用 `/api/v1/admin/dispatch/*`**：即使调用方使用 `FullAccess` Scoped Key 或旧式全局 Admin API Key，dispatch 中间件必须拒绝（返回 `403 DISPATCH_FULL_ACCESS_FORBIDDEN`）；仅允许拥有上述显式 `dispatch.*` 权限的专用 Scoped Key（且必须通过 HMAC 验签），或人工 JWT 管理员（用于人工运维查看/急停配置）。
2. **人工急停开关（仅 JWT 管理员可写）**：
   - `settings.dispatch_writes_enabled`：默认 `false`（关闭时所有 `apply`/`rollback`/`probes` 写操作返回 `403 DISPATCH_WRITES_DISABLED`，`plan` 与只读接口照常）。
   - `settings.dispatch_l1_enabled`：默认 `false`（关闭时 `plan` 永远返回 `l1_eligible=false`，`apply` 拒绝 `execution_mode="l1"` 返回 `403 DISPATCH_L1_DISABLED`）。
   - `settings.dispatch_hmac_secret`（或环境变量 `DISPATCH_HMAC_SECRET`，不落明文日志；仅 JWT 管理员或运维配置可写，Scoped Key 与 Dispatch Key 均无权读写）。
   - `settings.dispatch_site_instance_id`（首次启动生成 ULID/UUID 持久化，迁移保留，永不自动重置）。

### 1.2 HMAC-SHA256 签名与防重放规范
所有使用 Scoped Key 调用 `/api/v1/admin/dispatch/*` 的请求，必须携带：
- `x-api-key`: `adm_sc_...`（带对应 `dispatch.*` 权限，且受 IP 白名单约束）
- `X-Dispatch-Timestamp`: Unix 秒级时间戳十进制字符串（例如 `"1797600000"`），主站校验 `|now - ts| <= 60s`，超窗返回 `401 DISPATCH_SIGNATURE_EXPIRED`
- `X-Dispatch-Nonce`: 16~64 字符唯一随机串（`^[A-Za-z0-9_-]{16,64}$`），主站使用 Redis `SETNX dispatch:nonce:<nonce> 1 EX 300`（无 Redis 时使用有界 TTL 内存去重表）防重放，重复返回 `401 DISPATCH_NONCE_REPLAY`
- `X-Dispatch-Signature`: `hex(HMAC-SHA256(secret, signingString))`（小写 hex，常量时间比对 `hmac.Equal`）

**规范签名串 `signingString`（精确 `\n` 分隔，共 5 行）**：
```text
<UPPERCASE_HTTP_METHOD>
<CANONICAL_REQUEST_PATH_WITH_QUERY>
<X-Dispatch-Timestamp>
<X-Dispatch-Nonce>
<LOWERCASE_HEX_SHA256_OF_RAW_BODY>
```
说明：
- `<CANONICAL_REQUEST_PATH_WITH_QUERY>` 为 `req.URL.RequestURI()`（例如 `/api/v1/admin/dispatch/catalog?since=01J...`；无 query 时为 `/api/v1/admin/dispatch/plan`）；
- 无请求体（如 `GET`）时 `<LOWERCASE_HEX_SHA256_OF_RAW_BODY>` 为空字节 SHA256：`e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855`。

---

## 2. 主站 `/api/v1/admin/dispatch/*` 完整 API 契约

所有成功响应统一遵循主站 JSON 规范（或直接返回 `data` 字段包裹，保持与 `/api/v1/admin/media-studio/*` 一致：使用主站 `response.Success(c, payload)` 即 `{"code":0,"message":"success","data":{...}}`；错误返回标准 `{"code":...,"message":...,"reason":"<ERROR_CODE>"}`）。

### 2.1 `GET /api/v1/admin/dispatch/identity`
```json
{
  "site_instance_id": "01K...",
  "writes_enabled": false,
  "l1_enabled": false,
  "active_registry_revision": "01K...",
  "pointer_version": 12,
  "server_time_unix": 1797600000
}
```

### 2.2 `GET /api/v1/admin/dispatch/capabilities`
```json
{
  "registry_capability_version": 6,
  "min_online_capability_version": 6,
  "online_processes": [
    {"process_id": "green-1", "slot": "green", "binary_version": "v1.0.0", "registry_capability_version": 6, "last_seen": "2026-12-18T12:00:00Z"}
  ],
  "video_cc": {
    "protocol_adapters": ["cc_seedance_v1", "cc_kling_v1", "cc_happywan_v1", "cc_wan_v1"],
    "resolutions": ["480p", "720p", "1080p", "4k"],
    "ratios": ["16:9", "9:16", "1:1", "4:3", "3:4", "21:9"],
    "materials": ["nv", "all"],
    "origins": ["https://api.meaicc.com"],
    "min_seconds_bound": 1,
    "max_seconds_bound": 120,
    "margin_floor_markup": 0.30,
    "margin_floor_version": "floor-markup-30pct-v1"
  },
  "llm": {
    "l1_allowed": false,
    "mode": "observe_and_l2_only"
  }
}
```

### 2.3 `GET /api/v1/admin/dispatch/catalog?since=<revision_id>`
返回主站唯一真相源（SSOT）视图：
```json
{
  "site_instance_id": "01K...",
  "registry_revision_id": "01K...",
  "pointer_version": 12,
  "changed": true,
  "registry": { /* VideoModelRegistryPayload 见第 3 节 */ },
  "video_groups": [
    {
      "group_id": 50,
      "name": "生视频",
      "dispatch_managed": true,
      "dispatch_canary": false,
      "rate_multiplier": 1.0,
      "video_rate_independent": false,
      "video_rate_multiplier": 1.0,
      "min_effective_factor": 0.85,
      "allowlist_enabled": true,
      "allowlist_models": ["seedance-2.5", "kling-4.5"],
      "hybrid_video_prices": {"wan/wan3.0-video": {"480p": 0.30, "720p": 0.60, "1080p": 1.20}},
      "price_cards": [
        {
          "model_id": "seedance-2.5",
          "currency": "CNY",
          "pricing_mode": "per_second",
          "managed_by": "manual",
          "pricing_revision": 3,
          "card_revision": 0,
          "card_hash": "sha256...",
          "locked_until": null,
          "tiers": {"480p": 0.33, "720p": 0.40, "1080p": 0.51}
        }
      ]
    }
  ],
  "llm_pricing_defaults": [
    {
      "model": "gpt-6.3",
      "input_price_per_mtok": 2.5,
      "output_price_per_mtok": 10.0,
      "updated_at": "2026-12-18T12:00:00Z"
    }
  ]
}
```

### 2.4 `POST /api/v1/admin/dispatch/lease`
单实例控制面抢占/续约租约（防双开）：Core 接受 `ttl_seconds=1..600`，中心 `LEASE_TTL_SECONDS=6..600`，默认 180 秒，按 TTL/3（默认 60 秒）刷新身份并续约。旧的显式 30 秒继续有效。
- Request: `{"lease_key": "dispatch_leader", "holder_id": "mdc-cn4c4g-1", "ttl_seconds": 180}`
- Response (`200`): `{"acquired": true, "lease_key": "dispatch_leader", "holder_id": "mdc-cn4c4g-1", "expires_at": "2026-12-18T12:03:00Z", "fencing_token": 42}`
- 已被其他活跃实例持有时返回 `200` 且 `acquired: false`（并给出当前 `holder_id` 和 `expires_at`）。
- **阶段 B 必接**：`apply`、`rollback` 顶层透传本实例成功取得的 `holder_id` 与 `fencing_token`（正整数）。同一写事务提交前锁定 `dispatch_leader`，校验持有人、令牌严格相等且未过期；旧令牌、伪造更高令牌、失效租约均返回 `409 STALE_FENCING_TOKEN`。仅从未建立租约记录时兼容两字段均省略。二者不参与业务幂等摘要，换主恢复时须用新租约重新签名。

### 2.5 `GET /api/v1/admin/dispatch/upstream-models?domain=<llm|video.cc>&account_ref=<opaque>`
主站只读代理拉取需要鉴权的上游 `/v1/models`（绝不返回上游密钥、URL 或原始 Header，带缓存与限速）：
```json
{
  "domain": "llm",
  "account_ref": "acct_sha256_prefix",
  "cached": true,
  "fetched_at": "2026-12-18T12:00:00Z",
  "models": [{"id": "gpt-6.3", "owned_by": "openai"}]
}
```

### 2.6 `POST /api/v1/admin/dispatch/plan`（复用泛化 `MediaPublishService`）
- Request:
```json
{
  "proposal_id": "prop_01K...",
  "site_instance_id": "01K...",
  "domain": "video.cc",
  "action": "upsert_model | update_price | adopt_manual_card | delist_model | restore_model | cleanup_tiers | archive_model | update_llm_default_price",
  "requested_mode": "l1 | l2",
  "required_capability": 2,
  "video_payload": {
    "model_spec": { /* DynamicCCModelSpec */ },
    "skus": [ /* []DynamicCCSKU */ ],
    "group_updates": [
      {
        "group_id": 50,
        "allowlist_action": "add | keep | remove",
        "expected_pricing_revision": 3,
        "tiers": {"480p": 0.33, "720p": 0.40, "1080p": 0.51},
        "target_managed_by": "dispatch"
      }
    ],
    "dry_run_probe": true
  }
}
```
LLM Plan 独立提交，`model` 接受 2–128 个字符，首位字母或数字，其余限字母、数字、`.`、`_`、`:`、`/`、`-`。Apply 须原样复用 `llm_payload`；`capabilities.llm.mode` 是策略描述，不是 Apply 必填字段。
```json
{
  "proposal_id": "prop_llm_01K...",
  "site_instance_id": "01K...",
  "domain": "llm",
  "action": "update_llm_default_price",
  "requested_mode": "l2",
  "required_capability": 1,
  "llm_payload": {
    "model": "gpt-6.3",
    "input_price_per_mtok": 2.5,
    "output_price_per_mtok": 10.0,
    "suggested_markup_rate": 0.80,
    "group_profit_updates": []
  }
}
```
- Response:
```json
{
  "plan_id": "plan_01K...",
  "site_instance_id": "01K...",
  "domain": "video.cc",
  "plan_hash": "sha256...",
  "expires_at": "2026-12-18T12:15:00Z",
  "l1_eligible": false,
  "l1_denial_reasons": ["dispatch_l1_enabled_false", "new_logical_model_requires_l2"],
  "effective_risk_level": "L2",
  "capability_gate": {"ok": true, "required": 2, "min_online": 2, "lagging_processes": []},
  "revisions": {
    "registry_revision_id": "01K...",
    "pointer_version": 12,
    "group_pricing_revisions": {"50:seedance-2.5": 3},
    "media_publish": { /* MediaPublishRevisions */ }
  },
  "min_effective_factor": 0.85,
  "dry_run_ok": true,
  "dry_run_errors": [],
  "margin_summary": {
    "floor_markup_rate": 0.30,
    "floor_gross_margin": 0.2308,
    "primary_checks": [
      {"resolution": "720p", "has_video": false, "primary_sku": "cc-sd2.5-720", "user_price": 0.40, "upstream_cost": 0.22, "markup_rate": 0.8182, "gross_margin": 0.45, "min_factor_markup_rate": 0.5455, "ok": true}
    ],
    "fallback_windows": [
      {"resolution": "720p", "has_video": false, "sku": "cc-sd2.5-t-720", "rate": 0.85, "min_profitable_seconds": 15, "max_profitable_seconds": 30, "always_blocked": false}
    ]
  },
  "blockers": [],
  "warnings": []
}
```
**服务端硬校验规则**：
1. `manual`（含旧卡空归属）不可由普通动作修改保留档位售价或接管（仅结构增删档例外，见 §4.3），`MANUAL_OWNED_CARD` 是 **blocker**，L2 也不能覆盖；`force_override_manual=true` 无效且拒绝。`upsert_model` 不传价格时保留原卡；下架只移除白名单。独立接管必须 `action="adopt_manual_card"`、`requested_mode="l2"`，仅传原 `model_spec.id`、空 `skus`，`group_updates` 示例：`{"group_id":50,"allowlist_action":"keep","expected_pricing_revision":8,"expected_card_revision":0,"expected_card_hash":"<catalog.card_hash>","target_managed_by":"dispatch","tiers":{}}`。从 `/catalog` 对应 `price_cards[]` 原样取 `card_revision`（0 也必传）和 `card_hash`，纳入 Plan Hash，版本或指纹不匹配阻断 `MANUAL_CARD_MISMATCH`。Apply 必须携带人工审批及相同 payload；只接管，不改价，后续调价重新 Plan；
2. LLM 利润门换算：凡写入 `profit_min_margin` 时，请求侧只传 `suggested_markup_rate`，主站服务端自动换算 `g = m / (1 + m)` 并校验 `g + buffer < 1`，一期 LLM 永远返回 `l1_eligible = false`；
3. 能力矩阵越界（未知 `protocol_adapter` / 分辨率 / 画幅 / 材质 / 源站）：`effective_risk_level = "L3"`、`l1_eligible = false` 并写入 `blockers`。

### 2.7 `POST /api/v1/admin/dispatch/apply` & `POST /api/v1/admin/dispatch/rollback`
- Apply Request:
```json
{
  "idempotency_key": "apply_01K...",
  "holder_id": "mdc-cn4c4g-1",
  "fencing_token": 42,
  "site_instance_id": "01K...",
  "proposal_id": "prop_01K...",
  "plan_id": "plan_01K...",
  "plan_hash": "sha256...",
  "domain": "video.cc",
  "execution_mode": "l1 | l2_approved | auto_unavailable",
  "approval_ref": {
    "channel": "feishu | auto_unavailable",
    "approver_id": "ou_xxx | system",
    "approved_at": "2026-12-18T12:05:00Z",
    "card_action_id": "act_xxx | auto_prop_xxx"
  },
  "expected_revisions": {
    "registry_revision_id": "01K...",
    "pointer_version": 12,
    "group_pricing_revisions": {"50:seedance-2.5": 3}
  },
  "video_payload": { /* 同 plan；LLM 时改为 llm_payload，二选一 */ }
}
```
- Apply 必须原子/有序执行：
  1. 验急停开关 `dispatch_writes_enabled`（及 L1 时的 `dispatch_l1_enabled`）、`site_instance_id`、幂等键；
  2. 验能力版本门（不满足返回 `409 CAPABILITY_GATE_BLOCKED`）；
  3. 校验 CAS（`pointer_version` 与 `group_pricing_revisions`，冲突返回 `409 REVISION_CONFLICT`）；
  4. 在锁内重算方案，复核不可越过的 `manual`、缩档及下架证据和冷却门；L1 仅允许操作 `dispatch_managed == true` 分组；`auto_unavailable` 仅允许 `video.cc` 下的整模型下架（`delist_model`，需实时 `delistEvidence` 通过）与纯档位归档（`upsert_model`，需实时 `tierShrinkEvidence`，只将确认缺失的分辨率和原 SKU 转为归档，零价卡写入、零其他配置变更）。不要求开启 `dispatch_l1_enabled`，常规自动停售不推送；恢复及清理均不得使用该通道；
  5. **顺序保证（防毒丸）**：先写入 `video_model_registry_revisions` + 更新 `video_model_registry_models` + 移动 `video_model_registry_pointer` + 广播 Redis `video_registry_changed` → 再更新目标分组价格卡（递增 `pricing_revision`）与白名单；
  6. **回读自检**：校验新指针、完整不可变 payload（模型规格、分辨率、SKU 集合、能力及摘要）、分组版本、白名单和全价卡，并复核路由/利润门；失败仅尝试有围栏的补偿，不能把验证失败视为已回滚。
- Apply Response:
```json
{
  "applied": true,
  "idempotent": false,
  "publication_id": "01K...",
  "status": "VERIFIED",
  "new_registry_revision_id": "01K...",
  "previous_registry_revision_id": "01K...",
  "new_pointer_version": 13,
  "new_group_pricing_revisions": {"50:seedance-2.5": 4},
  "readback_verified": true
}
```
- Rollback Request:
```json
{
  "idempotency_key": "rb_01K...",
  "site_instance_id": "01K...",
  "domain": "video.cc",
  "holder_id": "mdc-cn4c4g-1",
  "fencing_token": 42,
  "mode": "compensate_publication",
  "source_publication_id": "<publication_id>",
  "expected_current_revision_id": "<new_registry_revision_id>",
  "expected_current_pointer_version": 13,
  "target_registry_revision_id": "<previous_registry_revision_id>",
  "reason": "shadow_reconcile_drift"
}
```

- 自动补偿必须使用上述模式和完整围栏。视频发布 `publication_id` 即该次新 revision ID。只允许退至本次发布的直接父版本，事务内复核同站发布事实、当前指针及其代次、所有受影响组的发布结果（含 `pricing_revision`、白名单、价卡）。出现后继写、指针往返或组漂移均 `409 REVISION_CONFLICT`，不可降级重试。`mode="rollback_to_revision"` 或省略模式仅供管理员显式回退至祖先版本；提供任何补偿围栏也会启用严格校验。

#### 2.7.1 `GET /api/v1/admin/dispatch/publications/:idempotency_key`

凭仅限本端点的 `dispatch:read` 或既有 `dispatch.catalog.read` scoped key + HMAC 请求，普通 JWT 不放行。路径使用原始业务幂等键（不加 `write:`），按本机 `site_instance_id` 隔离，可传同名 query 核对站点。只读查询不要求写开关。成功响应示例：

```json
{"status":"VERIFIED","publication_id":"rev-b","new_registry_revision_id":"rev-b","previous_registry_revision_id":"rev-a","new_pointer_version":13,"new_group_pricing_revisions":{"50:seedance-2.5":4},"updated_at":"2026-12-18T12:05:02Z","readback_verified":true,"applied":true,"idempotent":false}
```

`NOT_FOUND`（200，无记录，无更新时间）、`COMMITTED_VERIFYING`（已提交，尚不能证明结果）、`VERIFIED`、`ROLLED_BACK`、`ROLLBACK_FAILED`。超时或 `VERIFY_PENDING` 后先查原键，不换键重发。GET 在同一个只读快照中比对发布证明，匹配可直接返回 `VERIFIED`；同一业务请求幂等重放可持久化验证状态，不重复应用。证据不足不得推断成功。`updated_at` 为记录最后落库时间；源发布被成功回滚后应按 `ROLLED_BACK` 处理。

#### 2.7.2 CC 准入及成本快照

- 仅已满足 CC 专用能力与源站限制的账号可配置 `credentials.cc_sku_policy`，例如 `{"mode":"registry_managed","allowed_families":["seedance"],"allowed_adapters":["cc_seedance_v1"],"denied_skus":["cc-example"],"policy_revision":1}`。默认 `exact` 保留原行为（映射非空须有完全相等的 SKU → SKU，无通配或改写；未配置或空映射仍限 CC 专用账号）。`registry_managed` 免枚举，不免当前/候选注册表、协议、家族、源站、状态与分组校验。两模式均先拒绝黑名单，非空家族和适配器列表均须命中；未知模式拒绝。`policy_revision` 可选非负 int64。
- 只取成功目录中包含 `default` 的行，`model_price × group_ratio.default` 十进制乘法四舍五入至 6 位，倍率缺失按 1，非法倍率拒绝；描述含独立的 `0视频`（可有空格）标为 `nv`，否则 `all`。同 SKU 同成本同材质合并，不一致隔离该 SKU。`catalog_state` 的目录状态 `fresh / uninitialized / stale`，SKU 还可为 `conflicting`。默认 TTL 30 分钟，冷启动或过期时拒绝新付费提交及预约（503），冲突 SKU 不可用；健康备选可用。不以静态成本兜底，不影响旧任务轮询、归档、下载、结算。
- 能力 v4：按完整候选 payload 及分组价卡语义推导最低 `required_capability`（4k 或整模型下架字段至少 2；含 `archived_resolutions`、`archived_at` 或归档 SKU 至少 3；含 `disabled` 退化按秒 SKU、三键混合缓坡 `{res, res:base, res:step}` 或默认 `base_plus_second` 下的单档按秒覆盖至少 4），客户端不能降级，任一活跃 gateway/worker 版本不足即阻断；一旦生产注册表进入 v4（存在在售 v4 分组价卡语义），后续修订持续保留 v4 能力下限直至所有旧版本节点排空。历史 seed 与其它 revision 同样从不可变数据库 payload 读取。Seedance v1 必须支持帧和媒体、帧与参考互斥，禁止组合；Kling 维持帧版与多图参考版分离。所有 active/canary SKU 的分辨率必须由模型声明，减少已有档位必须额外通过 §4.3 的缺失证据双检。
- `(group_id, model_id, tier)` 滚动 24h 内再次改价 `price_change_cooldown`，7 天内再次降价 `price_decrease_cooldown`，两者均为 Plan/Apply 硬阻断，不因 L2 跳过。

### 2.8 `POST /api/v1/admin/dispatch/probes`（Probe Broker，P0-9）
**防 SSRF 铁律**：严禁接收 `url`、`account_id`、`headers`、`raw_body` 等任意透传字段（出现未知字段直接 `DisallowUnknownFields` 返回 `400`）。
- Request:
```json
{
  "proposal_id": "prop_01K...",
  "domain": "video.cc | llm",
  "model_id": "seedance-2.6",
  "sku_id": "cc-sd2.6-480",
  "spec_hash": "sha256...",
  "probe_kind": "zero_cost_quote | llm_1token | video_smoke",
  "budget_cap_cny": 1.0,
  "idempotency_key": "probe_01K..."
}
```
- 主站预算账本强锁（`dispatch_probe_ledger`，事务 `SELECT ... FOR UPDATE`）：
  - 全站日上限：`¥10.00 / 天`
  - 单家族日上限：`¥3.00 / 天`
  - 单模型日上限：`¥1.50 / 天`
  - 去重：同一 `(model_id, sku_id, spec_hash)` 24h 内只允许真实探针 1 次（返回缓存/幂等结果）；
  - 冷却：同一家族连续 2 次真实探针失败冷却 24h；
  - `video_smoke` 仅允许使用 `min_seconds` + 最低分辨率 + 无参考素材构造；
  - 超额返回 `429 PROBE_BUDGET_EXCEEDED`。
- Response（严格脱敏，绝不返原始响应体、Header 或上游 URL）：
```json
{
  "probe_id": "prb_01K...",
  "idempotent": false,
  "status": "passed | failed | dry_run_ok",
  "http_status": 200,
  "latency_ms": 420,
  "actual_cost_cny": 0.90,
  "parsed_fields": ["task_id", "status"],
  "archive_readable": true,
  "budget_remaining_cny": {"daily": 9.10, "family": 2.10, "model": 0.60},
  "error_code": ""
}
```

---

## 3. 动态视频模型注册表快照与 `/video/models` 下发契约（P0-3 / P0-6）

### 3.1 `VideoModelRegistryPayload`（存储于 `video_model_registry_revisions.payload`）
```json
{
  "schema_version": 1,
  "required_capability": 2,
  "models": [
    {
      "id": "seedance-2.5",
      "family": "seedance",
      "protocol_adapter": "cc_seedance_v1",
      "origin": "https://api.meaicc.com",
      "status": "active",
      "pricing_mode": "per_second",
      "label": "Seedance 2.5",
      "tags": ["音画同步", "参考视频"],
      "best_for": "综合质量与音画一致性",
      "display_priority": 10,
      "min_seconds": 5,
      "max_seconds": 30,
      "default_seconds": 5,
      "resolutions": ["480p", "720p", "1080p"],
      "ratios": ["16:9", "9:16", "1:1", "4:3", "3:4", "21:9"],
      "supports_frames": true,
      "supports_combined_frames_and_references": false,
      "supports_media": true,
      "max_reference_images": 30,
      "max_reference_audios": 10,
      "max_reference_videos": 10,
      "max_prompt_chars": 15000,
      "frame_ref_exclusive": true,
      "spec_sha256": "..."
    }
  ],
  "skus": [
    {
      "id": "cc-sd2.5-720",
      "logical_model": "seedance-2.5",
      "resolution": "720p",
      "material": "all",
      "upstream_unit": "second",
      "upstream_cost": 0.22,
      "min_seconds": 5,
      "max_seconds": 30,
      "billing_granularity": "per_second",
      "ratios": [],
      "baseline_cost_min": 0.05,
      "baseline_cost_max": 1.00,
      "status": "active"
    }
  ]
}
```
状态机：`draft | canary | active | delisted | archived`（永不物理删除；仅 `active`/`canary` 可下单，`delisted`/`archived` 仍可查、可轮询、可下载、可结算）。

#### Capability v6：万相混合采购通道

- `family=wan`、`protocol_adapter=cc_wan_v1` 或非空 `hybrid_target_model` 要求所有在线 Core 至少支持 v6。仅 Wan 可绑定已有 GoodPut Wan 目标，目标唯一。`wan-3.0` 绑定 `wan/wan3.0-video`，只在管理侧显示；工作台、公开目录与账单沿用目标 ID。协议固定使用 CC 源站，首尾帧与参考素材互斥，不沿用 HappyWan 扩图额度。
- 调度中心将 `w3-c1`、`w3-p-c1` 等短名和 `[cc-]wan3[.0][-t]-<分辨率>[p]` 归入同一逻辑模型。短名描述必须恰含一个 480p、720p 或 1080p 和明确的合法时长范围。与 HappyWan 一样，须有 `per_second_billing`、`upstream_unit`、`billing_granularity` 至少一种一致的结构化单位证据；缺失、相互冲突或描述相悖即隔离，不推测成本单位。
- `video_groups[].hybrid_video_prices` 是 `groups.video_model_prices` 的 Wan 只读投影。混合提案须 L2，`group_updates` 为空，不写 `model_pricing`、不调整白名单，也不创建重复售价。按已授权受管分组的 `min_effective_factor` 计算每个 SKU 的 `primary_checks` 和 `fallback_windows`；仅需覆盖目标分辨率子集。按次和按秒采购均须至少有一个时长达到 30% **成本加价率**，全时长亏损则阻断。示例：倍率 1、720p 售价 0.60 元/秒、采购 3.50 元/次时，5–7 秒走 GoodPut，8–30 秒可走 CC；1080p 售价 1.20 元/秒、采购 4 元/次时，5–30 秒可走 CC。
- 提交时须模型 active 或分组获准 canary、账号策略匹配逻辑模型、实时目录与售价币种一致、素材可用。指定 seed、audio 或启用水印/扩写直接走 GoodPut。CC 预留及交付使用公开任务模型，计划保留逻辑模型、SKU 和快照；激活时补齐外键身份，不增加 SQL 迁移。查询、下载和终态处理依持久化车道与回执隔离，不依赖当前是否仍开放新建。
- 只允许已证实未发、无回执、非审核且白名单同步错误通过原子条件更新将 `lane=cc` 改为空。任何不确定结果、502、已有 CC 流水或回执均不得跨通道重放。GoodPut `wan/wan2.7-r2v` 含参考视频限制 2–10 秒，仅图 2–15 秒；内联视频校验 MIME/魔数与 8 MiB 限额后暂存到私有 COS，签发 1 小时 HTTPS 地址，明确拒单或未发时限时清理。失败诊断仅经脱敏限长后进入日志与活动摘要，不改公众错误。

### 3.2 `/video/models` 与 `CCVideoAdminRoutingStatus` 动态下发字段（供前端与 CLI 消费）
`VideoStudioModel`（`/video/models` 单项 JSON）必须完整包含以下动态能力字段，使前端（`VideoComposer.vue`、`catalogueCache.ts`、`api.ts`、`VideoModelPicker.vue`）和 CLI（`video_media.go`）无需任何模型 ID 硬编码：
- `id`, `provider`（`"cc"` / `"wan"` / `"muse"` / `"h3"` / `"kling"`）, `family`, `label`, `tags`, `best_for`
- `min_seconds`, `max_seconds`, `default_seconds`, `resolutions`, `sizes`, `ratios`
- `billing_strategy`（`"per_second"` | `"base_plus_second"`）, `currency`（`"CNY"` | `"USD"`）, `price_tiers`（如 `["480p","720p"]` 或 `["720p:base","720p:step"]`）
- `supports_frames`, `supports_combined_frames_and_references`, `supports_media`, `frame_ref_exclusive`
- `max_reference_images`, `max_reference_audios`, `max_reference_videos`, `max_prompt_chars`
- `registry_revision_id`（顶层或模型级携带）

---

## 4. 独立调度中心规则定价与插件契约（阶段 2）

### 4.1 `DomainPlugin` 接口（`services/model-dispatch-center/internal/plugin/plugin.go`）
```go
type DomainPlugin interface {
    Domain() string // "video.cc" | "llm"
    Normalize(raw UpstreamSnapshot) ([]Observation, error)
    Propose(ctx context.Context, obs []Observation, cur MainCatalog) ([]Proposal, error)
    Classify(p Proposal) RiskLevel // 仅允许调高风险；主站 Plan 拥有 L1 最终裁决权
    PlanRequest(p Proposal, siteInstanceID string) (path string, body []byte, err error)
}
```

### 4.2 视频定价策略引擎（确定性基线 + GPT-6.3-Astra 策略顾问 + 30% 硬地板护栏）
- **单分辨率三态定价（零新增 SQL 迁移，复用 `res` / `res:base` / `res:step` 三键）**：
  - **纯按秒（`{res}`）**：`per_sec = ceil_0.01(max(1.80, 1.30 / f_min) * c_s)`，用户按 `per_sec * t` 线性计费（常规加价约 `+80%`）。
  - **纯按次缓坡（`{res:base, res:step}`）**：默认起步加价 `VIDEO_REQUEST_BASE_MARKUP=0.50`，须处于地板至满时长加价之间且不超过 3.00。满时长目标 `VIDEO_MAX_DURATION_MARKUP=1.80`。默认 `base = ceil_0.10(max(1.50 * C_req, 1.30 / f_min * C_max))`，初始 `step = max(0.05, ceil_0.01(1.30 * C_req / (Smax - Smin)))`（单一时长取 0.05）。含混合退化按次在内，步长最高取 `floor_0.01(base / Smin)`；不足 0.01 时取 0.01 并将起步价抬至 `ceil_0.10(0.01 * Smin)`。
  - **混合缓坡（`{res, res:base, res:step}`，强制 `step < per_sec`）**：用户价取 `min(per_sec * t, base + (t - Smin) * step)`。按秒和混合缓坡起步均沿用 `VIDEO_DEFAULT_MARKUP=0.80`，双覆盖退化为按次时也沿用该起点。两类缓坡均优先使用命中的 `VIDEO_PRICE_BANDS`，按最大时长目标与起步加价率之差（至少 0.30）计算步长。短/中时长按秒计费（+80%），过拐点后无缝切入单调缓坡递增（**不设硬封顶**，时长越长利润越高，同时杜绝长片极端虚高）。
- **高推理模型策略顾问 + 数学护栏**：
  - 调度中心默认支持接入主站 `gpt-6.3-astra`（`AI_ANALYZER_REASONING_EFFORT=medium`、`AI_PRICING_ADVISOR_ENABLED=true`）结合各秒成本曲线优化报价并输出中文策略说明；
  - 按档下发 `reprice_reason` 和严格模式白名单。仅按秒全覆盖只允 `per_second`；仅按次全覆盖或双覆盖但按次从最短时长即占优，只允 `base_plus_second`，仅此时给出 `target_request_base_markup_rate` 与 `target_max_duration_markup_rate`。多时长按次档的顾问步长至少为 `max(0.05, floor_0.01(基线步长 × 0.70))`，受起步价除以最短时长的上限约束。可选降价与 `ladder_lift` 免除此下限；其余双覆盖只允 `per_second` / `hybrid_ramp`。混合分段覆盖不送顾问。空白名单、未选模式夹带非零价格均拒绝。
  - 顾问与新增、改动的托管档位（含缓坡起算点变化）用 `big.Rat` 逐秒验证：总价严格递增、平均单秒价及相邻秒差价不升；单一时长仍须 `step × Smin ≤ base`。混合须 `0 < step < per_sec`，且起点 `base > per_sec × Smin`、终点 `base + step × (Smax−Smin) < per_sec × Smax`。同卡未改动旧档不追溯曲线新规；保留全画幅、素材、时长最低倍率 ≥30% 地板与分辨率阶梯校验。
  - AI 逐秒报价不得触发 `isTierOverpriced`，也不得超过最优覆盖成本的 `1 + VIDEO_OVERPRICE_REQUEST_MARKUP` 倍（默认 `1 + 2.60 = 3.60`）、确定性基线的 1.5 倍；按秒全覆盖时还须 `sale(s) ≤ per_second_ceiling × s`（纯按秒基线单价）。任一护栏失败或顾问不可用即回退确定性基线；可选优化不得在任一共同时长涨价。
- **底线校验**：在 `min_effective_factor` 下，逐秒最优覆盖 SKU 必须满足运行时硬地板 **`+30% markup`**（`gross_margin >= 23.08%`），否则不允许提交发布。
- **按秒退化、大降价解封与打破只涨不降**：
  - 某活跃档位所有按秒 SKU 缺失、仅剩按次 SKU 时，稳定确认（≥6 次且 ≥1h）后标记缺失按秒 SKU 为 `disabled` 并将该档位走 L2 切为纯按次 `base+step`；
  - 活跃档位的已注册 `disabled` SKU 回归（`ReenableSKU`）按结构变更稳定观察 ≥6 次且 ≥1h，走 L2 恢复为模型对应的 `active` / `canary`，同步成本、必要的基线、素材与时长。原无可售按秒通道的档位重新获得按秒供给时，若纯按次价虚高或按秒/混合缓坡更优，未锁定的 `dispatch` 卡按 `per_sec_recovered` 重新核价。人工卡仍满足地板且无需改价时只恢复路由；阻断地板或最短时长调整的人工卡须先单独经 L2 `adopt_manual_card`，下一轮再提规格与定价方案；
  - 既有 SKU 经 1h 稳定确认发生大幅降价越出原 `[baseline_cost_min, baseline_cost_max]` 时，在 L2 提案中同步刷新基线窗口并解析描述中的 SKU 时长下限（如「最低10秒」），解除 Core `price_anomaly` 隔离；
  - 当成本明显下降或现行售价相对最优成本超过虚高线（按秒 `>150%`、按次/混合任意时长 `>260%`）时，允许托管价卡走 L2 降价/切混合缓坡审批（仍受 7 天降价冷却保护，绝不触碰人工价卡）。
- **防震荡与防污染**：
  - 批量熔断：单次 Diff 新增 `>3 SKU` 或 `>1 逻辑模型` → 整上游冻结 L2
  - 稳定窗口：新增 SKU、通道能力变更及规格修复须 连续 `≥6` 次轮询且 `≥1h` 存在且价格稳定才建提案
  - 迟滞带：既有 SKU 成本变动 `<5%` 不单独调价；达到阈值须连续 `≥2` 次且 `≥1h`；仅实际零售提价可申请 L1，同档售价 24h 最多改 1 次，实际零售降价强制 L2 且 7 天最多 1 次。暴涨不适用 L1。
  - 仅 `video.cc`：相对注册成本上涨 `≥50%` 立即置 `quarantined=1`，标记 `PriceSpike`，稳定 ≥6 次且 ≥1h 后才交 `gpt-6.3-astra` 对照同族在售/灰度模型（`family_peers`）与替代通道仲裁。未配置或仲裁失败时维持隔离并告警，禁止自动跟涨；真实 L3（单位、重复报价、未知参数、时长无交集等）不可由 AI 放行。`llm` / `media.price` 不变。
  - 仅 `remediate_spec` 要求每个暴涨 SKU 唯一归入 `allow_spike_skus`（刷新成本基线、复核覆盖与地板，人工 L2、Verified 后解封）或 `keep_quarantined_skus`（仅暴涨或归档恢复项，健康变更正常出卡，Verified 后才记忆隔离）。放行或收窄受人工卡阻挡时先单独提托管。全批均应隔离（含不值得恢复的人工卡旧模型暴涨）用 `keep_quarantined`，只填全部隔离项。`adopt_manual_card` / `escalate` 不携带编辑；`defer_additions` 仅填全部新增的 `drop_incompatible_additions`。未用数组 `[]`、整数 `null`，互斥违规拒绝，诊断仅列决策及仲裁数量。
  - 全部保持隔离时，按 `meta[spike-decision:<source>:<model>|<sku>]` 记录经济与规格指纹、判断、理由和时间，仅首次知会；`change_intents` 置 `deferred,due=0`，同指纹不重入队、不再调用 AI 或每日告警。上游价格或规格变化后重新稳定评估，暴涨回落至 `<50%` 自动解除暴涨隔离并清除判断。普通延后仍为 24h。复用 SQLite `user_version=3`，无迁移。
  - 已注册 SKU 的 `cap2:` 指纹仅取分辨率、上游素材、计费单位及冲突证据、上游时长边界（按 1–120 秒解析，不用注册规格兜底）与未知参数标记。旧非空指纹的有效同经济隔离决定首次匹配时原地升级，此后严格相等；空指纹沿用经济匹配。新 SKU 仍绑定完整描述。意图按语义字段计算指纹，不哈希原文 `Detail`，完整观测仍存档。
  - AI 未配置或仲裁失败进入 `blocked_policy`，不写隔离决定；按来源、模型、意图指纹在 `meta` 记次，依次延后 1h、4h、12h、24h（封顶），与状态转换同事务。能力查询临时错误或撤回降价等非 AI 重规划不计次。语义变化或 `Verified` 清零。
  - 每日新增上限：已取消每日数量上限（新增逻辑模型仍保持连续 `≥6` 次且 `≥1h` 稳定窗口与强制 L2 人工审批，不再按自然日拦截个数）

### 4.3 既有档位的采购成本、结构和审批（双端一致）

**成本与售价分开决策，兼顾 30% 硬地板与防虚高。** `video.cc` 的成本变动不直接等同于零售变动。每个分组按最低有效倍率、可售时长和画幅检查原价：若原价跌破 30% 硬地板、按秒通道下架退化为纯按次，或因成本大幅下降/混合按次选项出现导致现价超过虚高阈值（按秒 `>150%`、按次/混合任意时长 `>260%`），受管 `dispatch` 价卡走 L2 审批核价（普通降价与形态切换仍受 7 天降价冷却与人工卡只读保护）；否则在原价已处于合理盈利走廊时只同步采购成本，不频繁震荡零售价。若修正后仍不满足地板，禁止发布。

- 紧急修复只进 L2。调度中心按档聚合全部分组的 `RepriceReasons`，仅当各组均属 `degraded_to_request`、`floor_guard`、`severe_overprice`、`ladder_inversion` 或有逐组 `RequiredLadderCuts` 证据的 `per_sec_recovered` / `ladder` 时，才跳过本地 24 小时调价和 7 天降价冷却。Core 不采信本地原因，在 Plan 和 Apply 中独立按组、档、最低倍率、合法素材、画幅、秒数核算目标 active/canary SKU 的最低可用成本。原在售档在共有区间无报价或不足成本 × 1.30，且新价全区间达标时豁免两项冷却并记录 `emergency_floor_recovery_requires_l2`。仅退化但原价安全仍由 Core 执行冷却。人工卡、锁定卡、已归档档位自身的改价无此豁免。
- 分辨率恢复时，即便按秒 SKU 一直处于活跃状态，受管未锁定的在售旧按次缓坡也可按 `per_sec_recovered` 回落。按秒目标在长片超过原价时，可保留旧缓坡作为混合上限。原低档与新开放高档实际倒挂，或与归档恢复高档持平，且新低档全程低于新高档、共有时长无涨价并通过地板时，允许 L2 必要阶梯降价免冷却，Core 记录 `tier_ladder_reprice_requires_l2`。普通新增高档仅持平时保留冷却。
- 低档退化、破地板或升本后，逐组预检各高档，仍有冲突时以 `ladder_lift` 联动抬升受管未锁定高档。确定性缓坡逐秒覆盖高档原价、成本基线和低档价加 0.01 元，并校验曲线与地板。顾问可见只读 `sibling_tiers` 原价和样例，仅能返回目标档，联动高档可提议缓坡。顾问未启用或未过原有价格上限等校验时采用确定性方案。联动高档本身适用普通冷却，核验成功后单独记调价时钟。
- 纯成本更新：`action=upsert_model`、`kind=成本更新`、L2，提交包含新采购价的完整 `skus`，各组 `tiers={}`，不标记 `Lower` 或 `RetailTiers`。分组 CAS 递增，价卡内容、卡版本和归属不动，不写 `dispatch_price_changes`，不计入零售冷却。实际售价变动仍由调度中心建单和主站 Plan/Apply 共同检查冷却。
- 新旧售价按各自最短时长起算，仅比较共有秒数；同形态组件降价及最短时长移动导致的隐式降价也受冷却。`proposals.body.RepriceReasons` 统一按 `模型:档位#组号` 记录。财务地板或负毛利优先于冷却。遇本地或主站预检冷却，仅可撤回非必要的 `per_sec_recovered` / `overprice_or_drop` 降价；提高最短时长时按原步长平移起步价，保留结构、恢复与必要调价，重算差异、阶梯和地板。仍有实质变更且无降价才可不调用 AI 再规划一次，仍须 L2。
- 不可拆或再次冷却则置 `deferred`，已有提案时与状态转换同事务。按受影响档位最近降价后 7 天、最近调价后 24 小时的实际剩余时间延后；主站阻断但本地无有效记录时才回退至降价 6h、普通调价 2h。同指纹到期前不编译、不调用 AI，到期由下一轮有效观测唤醒。
- 结构变化使用 `upsert_model`，仅纯档位归档可走 `auto_unavailable`，扩档、恢复和混合变更须 L2。新增档按规则定价，归档时保留原 SKU 和原价键，纯归档各组 `keep` 且 `tiers={}`，不改价卡版本或归属。老档降本或无需调价的涨本随单写入；需要提价的老档涨本留待独立调价单。主站始终按实时成本复核路由和地板，不能靠延后更新绕过。恢复、扩档、规格修复或 AI 收窄规格/归档后，按最终在售档位刷新并校验最高分辨率标签与 4K 退费提示，保留人工说明；普通单独归档与仅仲裁暴涨不刷新元数据。
- 人工卡（含空归属）永远禁止 `update_price`。仅当原卡未锁、确有档位结构变化、保留档所有价格键及数值严格一致时，主站允许结构更新并记录 `manual_card_tier_change_requires_l2`，否则 `MANUAL_OWNED_CARD`。协议中的 `target_managed_by=dispatch` 不是接管授权。已有卡按原始归属写回，只有新建卡和独立 `adopt_manual_card` 才能取得调度归属。锁定卡可以不动价卡只同步成本。

**缩档证据。** 非空有效目录内，活跃或灰度模型仍有通道、但某已声明档位无可用通道且无冲突，才发 `missing_tier:<model>:<res>`（`ShrinkRes` 可选，旧 JSON 兼容）。复用 SQLite `user_version=3` 的 `sku_stability_state`；连续至少 6 次且持续至少 1 小时才就绪。恢复、冲突、采样中断会打断计数。整模型缺失仅走 §5.3；禁止缩到零档。

- 主站仅允许 `resolutions / archived_resolutions / label / tags / best_for / display_priority / spec_sha256` 随档位变化，不得夹带协议、源站、家族、能力、计费模式或状态变化。主站记录 `tier_shrink_requires_l2`；Plan、Apply 锁内重算及提交前均要求实时目录 `fresh`、已知模型非空、无待确认丢失、拟归档档位没有活跃通道、对应旧 SKU 在已知、发现、冲突集合中均不存在。证据不符阻断，Apply 返回 `409 TIER_SHRINK_EVIDENCE_STALE` 并回滚事务。
- **历史仅无视频通道例外**：Plan、Apply 和发布后回读均以发布前注册表为准。仅旧模型允许参考视频、旧档已声明且至少一个 `active/canary` SKU、该档全部此类 SKU 均为 `nv` 时，免检该档携带参考视频的路径；无参考视频路由、全部时长、画幅、账号、成本地板仍必检。新模型、新档、原有 `all` 的档位均不继承，此例外不授予参考视频能力。

**可逆归档与人工清理（能力 v3，无新增 SQL 迁移）。**

- 归档分辨率从 `resolutions` 移入 `archived_resolutions`（分辨率 → UTC 时间），对应 SKU 改为 `status=archived`，`archived_at` 与档位一致。Core 为新增归档统一赋时，拒绝篡改旧时钟。字段均可省略；完整 revision 摘要绑定时间，`spec_sha256` 保留归档集合及状态但排除动态时间。原分组价卡保留，报价、下单、可售目录过滤归档档位；管理诊断与控制面仍能读到归档事实。
- 对原 SKU 的恢复观测不按新档定价。持续回归满 1 小时且至少 6 次采样后走 L2，移回 `resolutions`，原 SKU 恢复 `active` 并清除时间。仅 `upsert_model` 正在恢复的档位可同步刷新合法素材（`all` / `nv`）与模型范围内的有序时长；如 4–30s 收窄为 5–30s，可由 `remediate_spec(set_min_seconds=5)` 提案，受阻的人工阶梯卡先单独审批托管。仍归档 SKU 不可变，清理与自动不可用边界不变。双端仍校验全时长、画幅、参考视频覆盖及 30% 加价地板；原价安全且无需调价时保留。Core 保持 `RegistryCapability=6`，无 SQL 迁移。
- `VIDEO_ARCHIVE_RETENTION_DAYS=7`（默认 7 天，仅接受 7–90 的整数，越界拒绝启动；Core 硬下限 7 天）。按模型、档位、归档时间标识同一次清理；上游再现会重算缺失期。到期仅发一次飞书确认，拒绝、失效、未批或证据变化均保留。单卡及批卡逐项重取目录再执行；Core Plan、Apply 锁内和提交前再次核验，冲突、重新发现通道或证据过期以 `ARCHIVE_EVIDENCE_STALE` 拒绝。要求 `requested_mode=l2`、`execution_mode=l2_approved`、`approval_ref.channel=feishu` 及有效人员、动作和时间，禁止整批批准删除。
- 到期产生的 `cleanup:<key>` 是本地审批候选，不计入同模型的 SKU 集合指纹或上游事实。`SnapshotHash` 绑定非清理观测、分组策略及排序后的不可用和无视频通道清单；仅有整模型清理的 `delisted` 模型也有非空摘要。同模型普通变更优先，清理按档位串行；后到期档位不打断稳定计数或挤掉仍符合条件的在途清理。每轮均用新观测复核，真实上游或策略变化仍使旧证据失效。
- `cleanup_tiers` 仅为仍在售模型清除到期档位、对应 SKU 及对应 `res` 或 `res:base`、`res:step` 价键，保留其他价键和原归属。`archive_model` 仅将到期 `delisted` 模型转为 `archived`，撤下公示，不带 SKU 或分组更新，保留模型行、价卡、SKU 和历史任务。历史读路径继续执行所有权校验和原下载有效期。

**飞书明细及部分审批。** 单卡和批量逐项共用「➕ 增加了什么」「➖ 去掉了什么」「💰 价格变化」，无增减时省略对应段，价格段始终显示。逐组逐档说明售价、保留人工价或删除价卡，逐 SKU 说明新增成本、成本变化及按次备选节省区间；毛利率算例采用最低倍率和最短时长，不等同于加价率。下架与恢复展示白名单及公示变化。部分审批按模型串行重读目录、复核上游快照并重做 Plan，只允许随前一项刷新分组 CAS；模型、SKU、授权、价卡归属、锁、售价或审批依据漂移均不得沿用旧批准。

---

### 4.4 每日全量视频价格审核

- `VIDEO_DAILY_AUDIT_ENABLED=true`，`VIDEO_DAILY_AUDIT_HOUR=9`（0–23，Asia/Shanghai，UTC+8）。主节点可写且对账完成后，每日到点或当天首次恢复运行时执行一次。开启时，SQLite `meta` 的 `daily_price_audit:force=1` 可越过时间和日期限制。目录与报价分别最多尝试 3 次，读取或归一化失败保留上次成功日期和强制标记。成功时同一事务保存 `daily_price_audit:last_date`、`daily_price_audit:last_summary`、通知和修复意向，消费强制标记。飞书投递失败沿用持久重试。
- 对 active/canary 模型按受管分组、授权范围和灰度权限逐卡检查。用实际报价、计费单位、时长、素材、画幅及最低有效倍率重建成本。检查无效曲线（`invalid_curve`）、地板缺口（`floor_breach`）、相邻分辨率任意一秒低档不低于高档（`resolution_inversion`）、虚高（`severe_overprice`）、按秒恢复后残留按次价（`stale_fallback_ramp`）和阶梯失衡（`ramp_imbalance`）。失衡指步长低于 §4.2 下限或起步价超过确定性基线的 115%。若高档回落会重新倒挂，保留必要的 `ladder_lift`。Wan 绑定售价仅检查盈利窗口。
- 无异常发送通过摘要。人工卡、锁定卡仅提醒；缺失、冲突和成本暴涨保留常规稳定性门禁。对已生效、证据完整的未锁定 dispatch 卡，按模型提交带 `daily_price_audit:` 标记的完整报价，直接进入 Propose、Plan 和飞书 L2 审批。日审不清空其他模型意向。常规巡检按模型快照哈希保留证据未变化的日审任务；变化后原审批失效。只有批准后才允许 Apply，沿用版本、实时证据和回读校验。
- 主站独立核算 `audit_anomaly_remediation_requires_l2`。仅同一在售区间、画幅、参考视频能力和分辨率的原价卡，目标档涉及原有倒挂（含相等）或原价某秒严格超过实时最优覆盖成本的 3.60 倍，且新卡所有档逐秒达到 30% 成本加价地板、严格递增分辨率阶梯并且不超过 3.60 倍，才可按该原因豁免 24 小时和 7 天冷却。虚高修正不可提高任一共同时长售价；阶梯重平衡允许短片降价、长片提价，单纯重平衡及一般优化仍受冷却。手动触发不扩大写权限。

## 5. 视频模型下架生命周期与模型广场动态打标契约（仅视频，不含 LLM）

### 5.1 对用户零暴露“上游”原则（硬性产品红线）
- 面向用户的公开接口（`/api/v1/model-plaza/media`）与所有用户侧前端文案（模型广场等）**严禁**出现「上游」「渠道」「冷却」「代理」「upstream」「relay」「cooling」等暴露中转身份的字眼。
- 仅暴露源头视角的中性三态 `availability`：
  - `available`（正常可调用；兼容旧客户端可省略或显式返回 `"available"`）
  - `temporarily_unavailable`（短期波动/维护中：保留卡片但置灰，显示 **「暂不可用」** + **「当前维护中，稍后恢复」**，恢复后自动还原）
  - `delisted`（经持续缺失确认下架：公告过渡期内保留卡片但置灰，显示 **「已下架」** + 可选 **「推荐替代：`<replacement_model>`」**，隐藏价格与下单入口；超过公告截止时间或人工设为隐藏后从广场彻底隐藏）

### 5.2 主站注册表与 `MediaStudioModelPolicy` 增量契约
1. **增量 SQL 迁移**（`backend/migrations/fork_202612192359_video_model_plaza_lifecycle.sql`）：
   ```sql
   ALTER TABLE video_model_registry_models
     ADD COLUMN IF NOT EXISTS replacement_model text NOT NULL DEFAULT '',
     ADD COLUMN IF NOT EXISTS delisted_at timestamptz,
     ADD COLUMN IF NOT EXISTS plaza_notice_until timestamptz;
   ```
2. **`DynamicCCModelSpec` / `ccModelSpec` 新增可选字段**（`omitempty`，不影响未下架模型既有 `SpecSHA256`）：
   - `replacement_model` (`string`)
   - `delisted_at` (`*time.Time`, RFC3339)
   - `plaza_notice_until` (`*time.Time`, RFC3339)
3. **`dispatchVideo`（`POST /api/v1/admin/dispatch/plan` 与 `/apply` 的 `video_payload`）在 `action="delist_model"` 时新增可选字段**：
   - `replacement_model` (`string`, 可选；非空时须匹配 `dispatchID` 且不等于自身)
   - `plaza_notice_days` (`*int`, 可选；`nil` 默认 `14` 天，`0` 表示立刻不在广场公示，`1..90` 表示公示 N 天；`restore_model` 时自动清空 `replacement_model` / `delisted_at` / `plaza_notice_until`)
   - **空分组更新放行**：当 `action == "delist_model"` 且全站所有托管组白名单均已不含该模型时，允许 `group_updates` 为空数组，仅将注册表状态置为 `delisted` 并写入广场公告元数据。
   - **主站证据门**：Plan 和 Apply 均要求新鲜非空有效目录、无待确认缺失且目标模型所有 SKU 均已消失；仍在线、目标冲突或证据不可信均以 `DELIST_EVIDENCE_STALE` 硬阻断，L2 也不可绕过。恢复使用 `restore_model` + L2，`model_spec.status` 对齐原 `active` / `canary`，仅可给下架前已授权且现仍托管的组 `add`，不得带价格，保留人工策略。无法证明原授权时 `RESTORE_SCOPE_MISMATCH`。
4. **管理后台入口 B（`MediaStudioModelPolicy`，`PUT /api/v1/admin/media-studio/model-policy`）新增可选字段**（`omitempty`）：
   - `plaza_status`: `"" | "auto" | "delisted" | "hidden"`
   - `replacement_model`: `string`（非空时须匹配 `mediaStudioModelID` 且不等于自身）
   - `plaza_notice_until`: `string`（可选 `YYYY-MM-DD`，按 UTC 当日结束 `23:59:59Z` 判定过期）
   - 当 `plaza_status == "delisted"` 时，新单准入与 `disabled == true` 等效拒绝（不接收新单，不影响历史已下单任务）。
5. **公开模型广场 `MediaPlazaModel` 新增可选字段**（`omitempty`）：
   - `availability`: `"available" | "temporarily_unavailable" | "delisted"`
   - `replacement_model`: `string`
   - `delisted_at`: `string`（RFC3339）
   - `plaza_notice_until`: `string`（RFC3339）
6. **展示裁决优先级（管理后台手动覆盖 > 注册表下架状态 > 实时目录可用性）**：
   1. `policy.PlazaStatus == "hidden"` → 广场直接隐藏；
   2. `policy.PlazaStatus == "delisted"` → 若已过 `policy.PlazaNoticeUntil` 则隐藏，否则展示 `delisted`（替代模型优先取 `policy.ReplacementModel`，其次注册表 `spec.ReplacementModel`）；
   3. 注册表 `spec.Status == "delisted"` → 若无有效 `spec.PlazaNoticeUntil` 或当前时间已超过则隐藏，否则在 CC/统一视频分组以 `delisted` 展示（含替代模型、隐藏报价、不影响下单鉴权）；
   4. 白名单内且未禁用，但实时无合规可下单规格（如冷却、地板拦截或目录暂失）→ 以 `temporarily_unavailable` 置灰展示（绝不暴露原因细节）；
   5. 正常 → `available`。
7. **缓存一致性**：`ModelPlazaMediaService.loadBaseCatalog` 的 `revInputs` 纳入 `currentRegistry().id` 与 `currentRegistry().version`（以及当前已下架模型的可见性窗口状态），保证多进程下注册表状态变更及时生效。

### 5.3 独立调度中心 `videocc` 自动下架判定时机与 L2 审批规则
- **防抖动窗口**：仅当 `videocc.Fetch` 拉回**非空有效目录且存在其它有效 CC SKU**，而注册表中某 `active`/`canary` 视频模型的**全部有效 SKU 均缺失**时，才记一次模型缺失观测（`Missing: true`，`SKU: "missing:<model_id>"`）。巡检分别对主站目录和上游抓取的瞬时错误最多尝试 3 次，退避 2 秒、4 秒，可随上下文取消。重试成功只记一次采样。重试耗尽或归一化失败写入空快照，打断连续计数。
- **单模型预警**：连续 3 次缺失且未到下架门槛时，按 `video.cc:missing_model:<model_id>` 去重发送飞书预警。多模型异常沿用 L3 熔断。模型离开缺失列表后解除告警，仅观察到在售通道回归时发恢复通知，已下架不报恢复。预警不改变既有下架执行和审批规则。
- **主站目录日志**：只检查 active/canary 模型。首次快照缺档或档位由有到无记录 `cc_video.upstream_tier_unavailable`（WARN），由无到有记录 `cc_video.upstream_tier_recovered`（INFO），连续同状态刷新不重复记录。
- **自动发起下架门槛**：连续缺失 **≥ 6 次**完整采样 **且** 持续时长 **≥ 6 小时**（环境变量 `DISPATCH_VIDEO_DELIST_CONFIRM_HOURS`，默认 `6`，最小 `1`），才会生成 `action="delist_model"` 的 L2 风险提案，纯停售可按 §2 的 `auto_unavailable` 规则执行，不走 L1。
- **批量缺失熔断**：单次轮询若同时检测到 `> 1` 个活跃视频模型同时缺失，判定为异常波动，升级 `L3` 告警人工介入，禁止批量发起下架。
- **自动推演替代模型**：优先选取同 `family` 中状态为 `active` 且版本号高于当前模型的最新模型（如 `seedance-2.5` → `seedance-2.6`），默认 `plaza_notice_days = 14`（环境变量 `DISPATCH_VIDEO_DELIST_NOTICE_DAYS`，默认 `14`，范围 `0..90`）。
- **双人工操作入口**：
  - 入口 1：飞书交互审批卡片处理恢复和到期清理，拒绝则保留当前状态；
  - 入口 2：管理后台「媒体模型目录 → 启停与原价」抽屉（随时手动改自动/已下架/立即隐藏、修改推荐替代模型与公示截止日期）。
- **默认放权**：服务启动默认全量 **L2 模式**（所有常规提案生成飞书交互审批卡片，含 `上游成本`、`markup`、`gross_margin` 算例，绑定 `plan_id + revisions`，4 小时过期，审批回调强验签名+审批人白名单+改价不得破 +30% 地板；视频整模型下架与纯档位归档走受限 `auto_unavailable` 静默止损）。

---

## 6. 媒体渠道 L2 调价闭环契约（`media.price`，Kie.ai + GoodPut，无新增 SQL 迁移）

1. **权限与范围**：
   - 新增细粒度全站权限 `dispatch.apply.media_price`（`POST /api/v1/admin/dispatch/apply`）；强制 `domain="media.price"`、`action="update_media_price"`、`requested_mode="l2"`、`execution_mode="l2_approved"` 及飞书 `approval_ref`，永不允许 `l1`、`auto_unavailable` 或 `rollback`。
   - 写边界白名单严格限定于 11 个受控媒体模型：`suno-v6`（Kie BGM）、`doubao-seedream-5-5` / `wan2.7-image` / `wan2.7-image-pro`（Kie/GoodPut 生图）、`minimax/h3` / `minimax/h3-fast` / `wan/wan2.7-t2v` / `wan/wan2.7-i2v` / `wan/wan2.7-r2v` / `wan/wan3.0-video` / `wan/wan3.0-video-prime`（GoodPut 视频）。
2. **`GET /api/v1/admin/dispatch/capabilities` & `/catalog` 增量字段**：
   - `/capabilities` 新增 `"media_price": {"l1_allowed": false, "mode": "l2_only"}`。
   - `/catalog` 保留全部旧字段不变，增量输出 `"usd_to_cny_rate"`（绕过 15s 缓存实时读取结算汇率）与 `"media_groups"`（含各组 `pricing_revision`、`min_rate_factor` / `min_image_factor` / `min_video_factor`、`media_price_cards`（含 `card_hash` 与 `locked_until`）、`video_model_prices` 与 `video_model_price_hashes`）。
3. **Plan / Apply 硬校验与围栏补偿**：
   - `media_price_payload` 包含 `provider`、`model_id`、`upstream_currency`、`upstream_costs`、`group_updates[]`（每项绑定 `group_id`、`expected_pricing_revision`、`expected_card_hash`、`target_storage` (`model_pricing` | `video_model_prices`)、`billing_mode`、`currency`、`per_request_price` / `tiers`）。
   - 服务端使用 `math/big.Rat` 精确验算 `target_price * min_effective_factor >= converted_upstream_cost * 1.30`（未通过阻断 `margin_floor_breached`）；`video_model_prices` 强制 `USD` 且仅接受 `LookupVideoBillingResolution` 规范小写分辨率；多模型共享 `ChannelModelPricing` 卡自动拆出目标单模型卡而不改同卡其他模型；事务写入同时校验 `pricing_revision` 与整列 JSONB CAS，提交后立即失效分组与模型广场缓存并回读验证，不一致时按围栏精确补偿。
4. **独立调度中心止噪与上线顺序**：
   - `pricewatch` 屏蔽 `index:*` 纯 `Variants` 档位数变动与已被 `detail:*` 覆盖的外围起价变动；`MEDIA_PRICE_DISPATCH_ENABLED=true` 时，受控模型的正常价格变动仅在真实成本击穿 30% 毛利地板并经连续 2 次一致采样后通过 `plugins/mediaprice` 发起飞书 L2 审批卡片，抑制重复纯文本提醒（下架、解析异常与连续采集失败仍发高危纯文本兜底）。
   - **部署顺序**：先升级东京 Core 并为 `DISPATCH_API_KEY` 增授 `dispatch.apply.media_price` 权限，再升级独立调度中心 `model-dispatch-center`。
