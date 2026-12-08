# Team Workspace 后端 API（当前实现）

**集成边界：管理面与团队网关均已接通。** `team_workspace_enabled` 默认关闭，开启后仅标准模式下的受支持网关端点接受团队 Key；后台治理不受开关限制。`cost_center` 是项目上的文本标签，没有独立资源或路由。

## 通用约定

- 用户侧用真实用户 JWT；后台团队路由要求站长 JWT，非全局 Admin API Key。后台状态、调账、分组授权额外用既有 step-up 认证。团队权限在服务器按当前成员身份检查，不信任客户端角色。
- `:team_id`、`:user_id`、`:key_id`、`:project_id`、`:invitation_id` 和支付 `:id` 都是正整数。日期字符串为 RFC3339（可带小数秒），ID、限额和金额在 JSON 中为 number。下文 `?` 表示字段可能省略；`| null` 表示已返回字段可能为 null。
- 除 CSV 外，成功包络 `{ "code": 0, "message": "success", "data": ... }`。失败 `{code: HTTP 状态码, message: string, reason?: string, metadata?: Record<string,string>}`，没有 `data`。常见原因：`TEAM_NOT_FOUND`（包括无权发现的资源）、`TEAM_FORBIDDEN`、`TEAM_INACTIVE`、`TEAM_INVALID_INPUT`、`TEAM_CONFLICT`、`TEAM_INVITATION_INVALID`、`TEAM_KEY_LIMIT`、`TEAM_IDEMPOTENCY_CONFLICT`、`INSUFFICIENT_BALANCE`。
- `page` 以下指 Query `after`（默认 `0`，排除该 ID）和 `limit`（默认 `50`，1–100）；成功 `data: {items: T[]}`，无 `total` 或游标字段。下一页用最后一行 `id`，**成员页例外，用 `user_id`**。`offset-page` 是 `offset`（默认 `0`，0–1000000）与相同 `limit`。没有注明的 Query 不参与计算。
- 团队 JSON 请求 Body 上限 64 KiB，拒绝未知字段。无需 Body 的请求不发送 Body；PATCH 字段未传或 `null` 即不修改（数组传 `[]` 以清空）。默认 HTTP 200；注明创建的团队、邀请、项目和 Key 返回 201。`OK` 指 `data: {ok: true}`。

## 团队 Key 网关

- 团队、Key 绑定、成员 Key 的成员与真实用户都必须为 `active`。站长须授权相应分组；团队 Key 不可用订阅组。模型白名单取团队、成员（仅成员 Key）、Key 与分组所有已配置策略的交集。
- 支持已注册的 `/v1/messages`、`/v1/chat/completions`、`/v1/completions`、`/v1/responses`（POST、WS GET；包含 POST `/compact`）、`/v1/embeddings`、`/v1/models`、`/v1/images/generations` / `edits`（同步、单张）、`/v1/usage`、`/v1/sub2api/billing` 及相应已注册的根路径与 `/openai/v1` 别名。Legacy Completions 仅分配 OpenAI API Key 上游，`prompt` 接受文本或非空文本数组，不接收不可审计的 token ID。Codex 兼容入口 `/backend-api/codex/responses` 同样支持；Antigravity 支持 `/antigravity/models`、`/antigravity/v1/messages|models|usage`，Gemini 原生 `/v1beta` 和 `/antigravity/v1beta` 支持模型发现、`generateContent` 与 `streamGenerateContent`。
- 其他类别默认 `403 TEAM_ENDPOINT_NOT_SUPPORTED`，包括批量生图、异步图片和视频的提交/查询/下载、OpenAI Live、Grok Realtime。端点准入不增加上游模型或分组本身的能力。
- 项目推荐头 `X-Sub2-Project: <project_code>`，`X-Team-Project` 为别名。`allow_header_project_override=false` 时忽略两个头，按已配置默认项目归因。允许覆盖时，项目编码须匹配 `^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`，属于当前团队活跃项目，且必须在非空的 `allowed_project_ids` 中；重复的头值须一致，非法返回 `400 INVALID_TEAM_PROJECT`。不传则使用默认项目（可能为空）。成本中心由项目决定；两个项目头和 `X-Sub2-Cost-Center` / `X-Cost-Center` 均不会作为客户端头转发上游。
- 响应头 `X-Sub2-Billing-Reason` 携带具体拒绝原因，例如 `TEAM_MEMBER_DAILY_BUDGET_EXCEEDED`、`TEAM_KEY_MONTHLY_BUDGET_EXCEEDED`、`TEAM_PROJECT_DAILY_BUDGET_EXCEEDED` 或 `TEAM_INSUFFICIENT_BALANCE`。Codex Responses 的 `X-Sub2-Error-Code` 仍为 `USAGE_LIMIT_EXCEEDED` / `INSUFFICIENT_BALANCE`（HTTP 400 / WS 握手 426）。升级后每轮重新校验 Key 与成员状态、项目和模型；失效关闭 WS（1008），不能再发送 HTTP 头。
- 对正 cap 按 `已结算 + 在途 + 本次估算 <= cap` 准入，团队、成员、Key、项目各自的日/月预算同时生效。Redis 不可用时对已设 cap 使用 PG 的短时只读回源判定已超限；无法确认可安全预留的请求返回 `503 BILLING_SERVICE_UNAVAILABLE`。
- 团队 `/v1/usage` 返回 `mode: "team_budget"`、`planName: "团队工作区"`、`remaining: number | null`（仅当前 Key/其成员已配置预算的最小剩余，按已结算扣费计算；均未配置为 `null`），另保留仅本 Key 的用量统计。不会返回团队钱包余额。

## 用户侧

以下路径以 `/api/v1/teams` 为前缀。`T = /:team_id`。

| Method | 路径 | Query | JSON Body | `data` |
|---|---|---|---|---|
| GET | 空 | `page` | — | `{items: Team[]}` |
| POST | 空 | — | `{name, slug?, description?}` | `Team`（201；`slug` 可选，留空存 `""`，非空在活跃团队内不区分大小写唯一） |
| POST | `/invitations/preview` | — | `{token}` | `InvitePreview` |
| POST | `/invitations/accept` | — | `{token}` | `Team` |
| GET | `T` | — | — | `Team` |
| PATCH | `T` | — | `TeamPatch` | `Team` |
| POST | `T/transfer-owner` | — | `{user_id}` | `OK` |
| POST | `T/archive` | — | — | `OK` |
| GET | `T/members` | `page` | — | `{items: Member[]}` |
| PATCH | `T/members/:user_id` | — | `MemberPatch` | `OK` |
| POST | `T/members/:user_id/freeze` | — | — | `OK` |
| POST | `T/members/:user_id/unfreeze` | — | — | `OK` |
| DELETE | `T/members/:user_id` | — | — | `OK` |
| GET | `T/invitations` | `page` | — | `{items: Invitation[]}` |
| POST | `T/invitations` | — | `InviteCreate` | `Invitation & {token: string}`（201、`Cache-Control: no-store`） |
| DELETE | `T/invitations/:invitation_id` | — | — | `OK` |
| GET | `T/wallet` | — | — | `Wallet` |
| GET | `T/wallet/ledger` | `offset-page` | — | `{items: LedgerEntry[]}` |
| POST | `T/wallet/transfer-in` | — | `{amount, acknowledge_non_refundable: true, reason?}`；必传 `Idempotency-Key` 请求头 | `LedgerEntry` |
| POST | `T/wallet/recharge-orders` | — | `RechargeCreate` | `Checkout` |
| GET | `T/wallet/recharge-orders` | `page` | — | `{items: PaymentOrder[]}` |
| GET | `T/api-keys` | `page` | — | `{items: TeamKey[]}` |
| POST | `T/api-keys` | — | `TeamKeyCreate` | `{api_key: TeamKey, key: string}`（201） |
| GET | `T/api-keys/:key_id` | — | — | `TeamKey` |
| PATCH | `T/api-keys/:key_id` | — | `TeamKeyPatch` | `{api_key: TeamKey}` |
| POST | `T/api-keys/:key_id/rotate` | — | 无或 `{}` | `{api_key: TeamKey, key: string}` |
| DELETE | `T/api-keys/:key_id` | — | 无或 `{}` | `{api_key: TeamKey}` |
| GET | `T/projects` | `page` | — | `{items: Project[]}`；普通成员为 `ProjectSummary[]` |
| POST | `T/projects` | — | `ProjectPatch`，`code`、`name` 必填 | `Project`（201） |
| PATCH | `T/projects/:project_id` | — | `ProjectPatch` | `Project` |
| DELETE | `T/projects/:project_id` | — | — | `Project`（`status: "archived"`） |
| GET | `T/audit-logs` | `page` | — | `{items: AuditEntry[]}` |
| GET | `T/reports/overview` | `start_at`, `end_at` | — | `Metrics` |
| GET | `T/reports/breakdown` | `start_at`, `end_at`, `dimension` | — | `{items: (Metrics & {key: string \| null})[]}` |
| GET | `T/reports/trend` | `start_at`, `end_at` | — | `{items: (Metrics & {key: string})[]}`，`key` 为 UTC `YYYY-MM-DD`，没有零值补点 |
| GET | `T/reports/export` | `start_at`, `end_at` | — | CSV 文件流（无 JSON 包络） |

### Team、成员、邀请、Key 与项目

- `Team`: `{id, slug, name, description, owner_user_id, status, role, created_at, updated_at}`。`status` = `active|suspended|archived`，`role` = `owner|admin|member|site_admin`。`owner|admin|site_admin` 另有 `{billing_timezone, pending_billing_timezone: string|null, timezone_effective_at: timestamp|null, daily_budget_cap, monthly_budget_cap, alert_threshold_pct, low_balance_alert_threshold, allow_member_create_key, max_members, max_api_keys, concurrency, rpm_limit, allowed_group_ids: number[], allowed_models: string[], daily_spent: number, monthly_spent: number, invoice_profile: InvoiceProfile}`。
- `TeamPatch`（只限 Owner）：`{name?: string, description?: string, billing_timezone?: IANA 时区, daily_budget_cap?: number, monthly_budget_cap?: number, alert_threshold_pct?: number, low_balance_alert_threshold?: number, allow_member_create_key?: boolean, max_members?: number, max_api_keys?: number, concurrency?: number, rpm_limit?: number, allowed_models?: string[], invoice_profile?: InvoiceProfile}`。时区改变安排到当前账单时区的下一月界。分组授权只能走后台专门的路由。
- `InvoiceProfile`: `{title_type?: string, title?: string, tax_identifier?: string, recipient_email?: string, recipient_phone?: string, remark?: string}`。Owner 的 PATCH 会替换整个对象（`{}` 清空；省略或 `null` 保持原值）。非管理者不返回该字段。
- `daily_spent` / `monthly_spent` 是该对象在团队**当前生效的账单时区**按日/月统计的已结算扣费，未发生扣费时为 `0`，不含在途金额。前端仅对正 cap 计算进度和预警。
- `Member`: `{id, team_id, user_id, email: string, username: string, daily_spent: number, monthly_spent: number, role, status, daily_budget_cap, monthly_budget_cap, alert_threshold_pct, concurrency_limit, rpm_limit, allowed_group_ids, allowed_models, max_api_keys, joined_at, suspended_at: timestamp|null, removed_at: timestamp|null, created_at, updated_at}`。普通成员只列自己。`status` = `active|suspended|removed`。
- `MemberPatch`: `{role?: "admin"|"member", daily_budget_cap?: number, monthly_budget_cap?: number, alert_threshold_pct?: number, concurrency_limit?: number, rpm_limit?: number, allowed_group_ids?: number[], allowed_models?: string[], max_api_keys?: number}`；仅 Owner 可改角色。冻结/解冻不能复活已吊销 Key；移除成员用新邀请重新加入，既有吊销 Key 不恢复。
- `InviteCreate`: `{invite_type: "email"|"link", target_email?: string, role?: "member"|"admin", default_daily_cap?: number, default_monthly_cap?: number, max_uses?: number, expires_in_hours?: number}`。默认 `role: "member"`、`max_uses: 1`、`expires_in_hours: 72`；有效期 1–720 小时。邮箱邀请必须指定 `target_email` 且只可用一次；通用链接只能是 `member`、不传邮箱、最多 100 次。`Invitation`: `{id, team_id, invite_type, target_email, role, default_daily_cap, default_monthly_cap, max_uses, used_count, status, expires_at, created_by_user_id, revoked_by_user_id: number|null, revoked_at: timestamp|null, created_at, updated_at}`。`status` = `active|revoked|exhausted|expired`（`expired` 由读时计算）；创建只回一次明文 `token`，不返回 `token_hash`。`InvitePreview`: `{team_id, team_slug, team_name, role, invite_type, expires_at}`。两种 Token 请求都要求登录、用 Body（不要放后端 URL）并共享每用户及每客户端 IP 的 20 次/分钟额度；超限 429，Redis 故障 503。
- `TeamKeyPatch`: `{name?: string, group_id?: number, default_project_id?: number, allowed_project_ids?: number[], allow_header_project_override?: boolean, daily_budget_cap?: number, monthly_budget_cap?: number, alert_threshold_pct?: number, concurrency_limit?: number, rpm_limit?: number, allowed_models?: string[], expires_at?: timestamp}`。`default_project_id: 0` 清除，`expires_at` 若传必须在将来，未提供清除过期时间的语义。`TeamKeyCreate` 为相同字段，另有 `{key_scope?: "member"|"service", member_user_id?: number}`，`name` 和 `group_id` 必填。默认 `member` 且默认归属调用者；`service` 不允许传 `member_user_id`。不接收 `custom_key`。服务 Key 由管理者管理；普通成员仅能看到自己的 Key。
- `TeamKey`: `{id, api_key_id, team_id, daily_spent: number, monthly_spent: number, member_user_id: number|null, key_scope, status, default_project_id: number|null, allowed_project_ids, allow_header_project_override, daily_budget_cap, monthly_budget_cap, alert_threshold_pct, concurrency_limit, rpm_limit, allowed_models, created_by_user_id, revoked_by_user_id: number|null, revoked_at: timestamp|null, created_at, updated_at, name, group_id: number|null, key_status, expires_at: timestamp|null, last_used_at: timestamp|null, credential_hint}`。`status` 是绑定状态 `active|suspended|revoked`，`key_status` 是底层 API Key 状态。`credential_hint` 不可用于鉴权；只在创建/轮换成功的外层 `data.key` 返回明文，Key 写接口响应 `Cache-Control: no-store`。不要把 `key` 写入页面日志、遥测或持久浏览器状态。
- `ProjectSummary`: `{id, code, name, cost_center, status}`（`status` = `active|archived`）；`Project` 另有 `{team_id, description, daily_budget_cap, monthly_budget_cap, daily_spent: number, monthly_spent: number, alert_threshold_pct, created_by_user_id, created_at, updated_at}`。`ProjectPatch`: `{code?: string, name?: string, cost_center?: string, description?: string, daily_budget_cap?: number, monthly_budget_cap?: number, alert_threshold_pct?: number}`。
- `AuditEntry`: `{id, team_id, actor_user_id, action, target_type, target_id: string, detail: object, ip_address, created_at}`；`actor_user_id: 0` 可表示自动操作。

### 钱包、报表与 CSV

- `Wallet`: `{balance, frozen_balance, wallet_available_paid, wallet_frozen_paid, wallet_component_version}`。只有管理者可读。个人划入限 Owner，`amount > 0`，仅永久余额、不可原路退、不可反向转回；相同请求重试复用同一 `Idempotency-Key`，不能在 Body 另传 `idempotency_key`。
- `LedgerEntry`: `{id, team_id, entry_type, amount, balance_before, balance_after, actor_user_id: number|null, ref_type, ref_id: string, metadata: object, source: "team_wallet_ledger"|"wallet_principal_events", created_at}`。两来源各有自己的 ID，前端行键用 `(source,id)`。团队来源的 `entry_type` 为 `recharge_order|personal_transfer_in|admin_adjust|usage_debit|usage_batch_debit`；退款来源是 `refund_reserve|refund_capture|refund_release`，`metadata` 含 `frozen_before`、`frozen_after`、`available_paid_before`、`available_paid_after`、`frozen_paid_before`、`frozen_paid_after`。`refund_capture.amount` 是冻结余额变化，`balance_before/after` 可能不变；不要把 `refund_reserve` 和 `refund_capture` 同时累计成重复支出。内部幂等键不返回。
- 时间窗口 `[start_at,end_at)`，必传 RFC3339，相差最多 93 天。普通成员仅看自身成本，管理者看全团队。`dimension` = `member|api_key|project|cost_center|model|group`；分组返回最多前 100 按 `debited_amount` 降序，数字型维度也用字符串 `key`，未归因可为 `null`。`Metrics`: `{request_count, debited_amount, total_cost, actual_cost, input_tokens, output_tokens, cache_creation_tokens, cache_read_tokens, image_count, cache_hit_rate: number|null}`；命中率是 0–1、只用非图片的 token 账，按 token 加权，无样本为 `null`。
- CSV：`Content-Type: text/csv; charset=utf-8`、`Content-Disposition: attachment; filename="team-usage.csv"`、UTF-8 BOM。每团队限一个并发导出，冲突 `TEAM_EXPORT_BUSY`；超过 50,000 行 `TEAM_EXPORT_TOO_LARGE`，不会静默截断。列按序为 `id,created_at,request_id,api_key_id,member_user_id,project_id,project_code,cost_center,group_id,platform,model,billing_mode,input_tokens,output_tokens,cache_creation_tokens,cache_read_tokens,image_count,total_cost,actual_cost,debited_amount`；可空的 ID 用空字符串，危险文本以 `'` 前缀规避表格公式解析，数字列保持数字。

## 站长侧

以下路径以 `/api/v1/admin/teams` 为前缀，`T = /:team_id`。

| Method | 路径 | Query | Body | `data` |
|---|---|---|---|---|
| GET | 空 | `page` | — | `{items: Team[]}`（`site_admin` 视图） |
| GET | `T` | — | — | `Team`（`site_admin` 视图） |
| PATCH | `T/status` | — | `{status: "active"\|"suspended"\|"archived"}` | `OK` |
| GET | `T/wallet` | — | — | `Wallet` |
| GET | `T/wallet/ledger` | `offset-page` | — | `{items: LedgerEntry[]}` |
| POST | `T/wallet/adjust` | — | `{amount, reason, idempotency_key, paid_amount?, bonus_amount?}` | `LedgerEntry` |
| PUT | `T/allowed-groups` | — | `{groups: [{group_id, rate_multiplier?: number}]}` | `OK` |

`archived` 不可恢复；`active` 可恢复悬停团队，但不能复活已吊销 Key。调账 `amount` 可以为正或负但不可为零；`reason` 必填；`paid_amount` 或 `bonus_amount` 传入时非负、之和不能超过 `amount`，且**只作为流水备注，不变成可原路退款的本金**。分组授权是全量替换，`groups: []` 清空、不能重复 ID；不接收订阅组；省略倍率不为对应组设置团队专属倍率。

## 充值、订单与发票复用契约

- `RechargeCreate`: `{amount: number, payment_type: string, payment_source?: string, return_url?: string, coupon_code?: string, coupon_revision?: string, openid?: string}`。`amount` 要匹配已启用的公开余额充值档位；券相关字段和个人 `openid` 不可传非空值；不可使用需要个人微信 OAuth 的结账。保留充赠余额；并发与重置卡不发放。仅现任 active Owner/Admin 可发起与访问。团队订单不出现在成员个人订单列表，不走匿名查单/恢复；站长退款复用既有后台流程，不在团队前台调用个人 `refund-request`。
- `Checkout`: `{order_id, amount, pay_amount, fee_rate, bonus_amount, status, payment_type, expires_at, result_type?, out_trade_no?, pay_url?, checkout_frame_url?, qr_code?, client_secret?, intent_id?, currency?, country_code?, payment_env?, oauth?, jsapi?, jsapi_payload?, payment_mode?, resume_token?, alipay_mobile_precreate_deep_link?, payment_discount?}`。团队新建订单不返回 `resume_token`，不要把匿名恢复令牌作为团队 UI 的依赖。渠道相关字段沿用现有 `CreateOrderResponse`，只按实际返回的对应渠道字段展示。若出现 `oauth`，其字段为 `{authorize_url?, appid?, openid?, scope?, state?, redirect_url?}`；`jsapi` 和 `jsapi_payload` 均为 `{appId?, timeStamp?, nonceStr?, package?, signType?, paySign?}`；`payment_discount` 为既有渠道扩展 object。
- `PaymentOrder`: `{id,user_id,amount,pay_amount,fee_rate,currency,payment_type,out_trade_no,status,order_type,created_at,expires_at,paid_at?,completed_at?,refund_amount,refund_requested_amount,refund_reason?,refund_requested_at?,refund_requested_by?,refund_request_reason?,plan_id?,provider_instance_id?,product_snapshot?,payment_status,fulfillment_status,refund_entitlement_status,needs_manual_review,cancellation_pending,invoice_eligible,invoice?}`。`user_id` 是 principal，不是操作人。
- `Invoice`: `{id,order_id,user_id,title_type,title,tax_identifier?,recipient_email,recipient_phone?,remark?,amount,currency,status,revision,provider,provider_invoice_id?,invoice_item_name?,invoice_code?,invoice_number?,document_filename?,document_size_bytes?,document_sha256?,email_delivery_status,email_delivery_attempts,email_delivery_error_kind?,email_delivery_attempted_at?,email_delivered_at?,email_retryable,feishu_notification_status?,feishu_notification_revision?,feishu_notification_attempts?,feishu_notification_error_kind?,feishu_notified_at?,feishu_retryable?,rejection_reason?,requested_at,processed_at?,issued_at?,created_at,updated_at}`。不包含 PDF 字节。

| Method | 完整路径 | Body（无 Query） | `data` |
|---|---|---|---|
| GET | `/api/v1/payment/orders/:id` | — | `PaymentOrder` |
| POST | `/api/v1/payment/orders/verify` | `{out_trade_no: string}` | `PaymentOrder` |
| POST | `/api/v1/payment/orders/:id/cancel` | — | `{message: string}` |
| POST | `/api/v1/payment/orders/:id/resume` | — | `Checkout`（仅底层渠道允许时） |
| GET | `/api/v1/payment/orders/:id/invoice` | — | `Invoice`（尚无记录时 404） |
| POST | `/api/v1/payment/orders/:id/invoice` | `{title_type: "enterprise", title, tax_identifier, recipient_email, recipient_phone?, remark?}` | `Invoice` |

## 动态开关

| Method | 完整路径 | Body（无 Query） | `data` |
|---|---|---|---|
| GET | `/api/v1/settings/public` | — | 原公开设置，另有 `team_workspace_enabled: boolean` |
| GET | `/api/v1/admin/settings` | — | 原管理设置，另有 `team_workspace_enabled: boolean` |
| PUT | `/api/v1/admin/settings` | 既有设置表单增加 `team_workspace_enabled?: boolean` | 原设置更新结果含 `team_workspace_enabled: boolean` |

更新请求省略字段会保留该开关旧值；不要以只包含开关字段的 Body 替代既有管理设置表单的提交逻辑。开关为 `false` 或用户侧查库失败时，用户团队所有非 GET 路由（含邀请预览）返回 403 `TEAM_WORKSPACE_DISABLED`；已授权 GET 和后台团队路由不受影响。这个开关不启用尚未接通的模型网关。
