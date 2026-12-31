# Sub2 × 统一支付服务接入

> 2026-09-22 本地取消及晚到付款自动退款的后续契约见 `operations/PAYMENT_LOCAL_CANCELLATION_20260922.md`，已完成本地验证但尚未发布，不能据此推断线上版本已具备能力。

## 责任边界

Sub2 创建并持有业务订单、用户余额/订阅和履约状态。统一支付服务持有支付订单与可信资金
状态，接收支付宝/微信异步通知，再把签名事件投递给 Sub2。浏览器返回不作为支付成功
依据，也不触发发货。

浏览器始终返回 Sub2 自己管理的固定页面：

```text
https://www.turtleligpt.com/payment/result
```

该页面使用发起支付前已写入浏览器的短期恢复快照，继续轮询 Sub2 本地订单。统一支付服务
不决定产品页面，也不会向返回 URL 附加业务订单参数。

## 沙箱数据流

1. Sub2 先创建本地 `PENDING` 订单，并生成唯一 `out_trade_no`。
2. Sub2 后端用 `pay-v1` + Ed25519 调用统一支付服务的 `POST /v1/payment-orders`；金额只以整数分发送。
3. 前端打开返回的 `checkout_url`；支付宝预创建和微信 Native 订单同时返回
   `checkout_code_url`，由 Sub2 使用同一个页面二维码组件展示。支付宝未开通预创建时，
   `checkout_url` 是官方 page.pay 顶层兜底页面。
4. 支付宝/微信异步通知统一支付服务；统一支付服务验签并落库。
5. 统一支付服务向 Sub2 投递 `POST /api/v1/payment/webhook/unified`。
6. Sub2 验证原始正文签名、事件时间窗、环境/组织/产品/应用作用域、支付订单 ID、业务订单号和整数分金额。
7. PostgreSQL inbox 以 `event_id` 和 `(payment_order_id, sequence)` 全副本去重，并用每个支付单的
   `max_processed_sequence` 与活动处理租约阻止旧支付事件或并发执行；通过后，Sub2 调用原有幂等发货逻辑。
   退款终态允许较小 sequence 进入对应退款尝试的幂等处理，游标仍只增不减，避免另一笔退款的
   较新事件掩盖尚未处理的资金事实。

`payment.order.paid_after_close` 只记录异常证据，不会发货。关闭状态未知时本地订单保持待确认，
不会猜测为未支付。回调原文不写数据库或日志，inbox 只保存白名单标识和 SHA-256。

当前固定公网地址：

- 统一支付服务 API：`https://pay.totools.cn`
- 支付宝沙箱异步通知：`https://pay.totools.cn/channel/v1/alipay/notify/alipay-shared-sandbox`
- 统一支付 → Sub2 Webhook：`https://api.turtleligpt.com/api/v1/payment/webhook/unified`
- 浏览器返回页：`https://www.turtleligpt.com/payment/result`

## 契约来源与固定快照

本适配器以同一工作区的 `统一支付服务` 项目为权威契约源；检查时该仓库基线为
`6f26137586132f5fcf5c0cc96931fc78461a94eb`。由于 SDK 当前仍是源项目工作树材料，以下
Git blob ID 作为本次接入的可复现固定快照：

- `sdk/go/payclient/client.go`：`3dd14896ff9d06e2e5cecfea0cca9210aac47e24`
- `sdk/go/payclient/types.go`：`9a4829f36b202a9904cfc38b752d31c7f1c63063`
- `sdk/go/payclient/webhook.go`：`b7e32459b4298eea72a0cd054ff409d614be05a9`
- `sdk/go/payclient/strictjson.go`：`52874ff1396066b419eb0f2e0cfdae338085f86c`
- `sdk/go/payclient/client_test.go`：`92fc86ca1d762fc84022f4eec930d8c3819f4f8a`
- `sdk/go/payclient/webhook_test.go`：`57f8f467ec97600133dd5b94228ae94af22f7216`
- `contracts/webhook-event.schema.json`：`1e310eeb5a072ca16e2a5916f86b001238d2675a`
- `contracts/openapi.yaml`：`0bcfa34ee58bcd8f346a4bac86db9e2d89829c48`
- `internal/service/refunds.go`：`3db6468b025c8e6b60dde5af0725f5aed36694a3`
- `internal/service/refunds_test.go`：`08332f6c61705a99454c75a171d4ed2adef1ce3c`
- `cmd/payment-vault-agent/main.go`：`8efe1e50f728eaf91c423904ee50f5e8c4ab4b1e`
- `cmd/payment-vault-agent/main_test.go`：`1626d11bf2c9a89477c14b46d2e9117baaefb369`
- `internal/secrets/vault_agent.go`：`0f83e6ea8aca48ee92ef377239c349620502e432`
- `internal/secrets/vault_agent_test.go`：`252ef74cacd152399e58ebcd8753756499e52b22`

采用行为包括 `pay-v1` 十行签名、原始 request-target、严格 JSON、Webhook 四行签名、
五分钟时间窗和范围校验。有意差异是 Sub2 只开放支付宝和微信、由现有 Provider 接口适配下单/
查单/关单，并由 Sub2 PostgreSQL 实现 SDK 明确留给产品侧的持久去重与 sequence 栅栏。
退款使用可选 `UnifiedRefundProvider`，保留传统同步 `Provider.Refund` 的统一支付拒绝实现。
本轮采用固定 blob 中已实现的退款 `POST 202` 和查询契约；不能把旧基线提交中的规划态
`501` 当作当前契约。REST 退款响应有环境/组织/产品范围，应用由请求签名及原支付单关联约束；
Webhook 仍显式携带并校验应用范围。
源项目当前没有单独许可证文件；这次是同一所有者内部项目间的契约复用，若未来对外分发
独立 SDK，必须先补许可证与 NOTICE 决策。

## 配置与密钥

运行时变量见 `deploy/.env.example`。其中：

- `UNIFIED_PAYMENT_REQUEST_PRIVATE_KEY_VAULT_REF`：Sub2 自有 Ed25519 私钥的 Vault 引用；不是密钥值。
- `UNIFIED_PAYMENT_VAULT_AGENT_SOCKET`：固定指向共享只读卷中的内存代理 Unix socket。
- `UNIFIED_PAYMENT_WEBHOOK_PUBLIC_KEYS_JSON`：统一支付服务 Webhook 公钥集合，不是私钥。紧凑单行 JSON 对象，
  1–5 个 `sub2.webhook.<环境>.v<1-999>`（无前导零）→ 规范 44 字符 Base64 Ed25519 公钥（当前 active 加轮换中的
  retiring）。`sub2api-unified-payment-config.sh` 与 `sub2api-blue-green-release.sh` 共用
  `deploy/sub2api-unified-payment-contract.sh` 严格校验；已有 managed block 一次只允许单独变更公钥行，禁止与
  `UNIFIED_PAYMENT_ENABLED` 或其他字段同时修改。
- `UNIFIED_PAYMENT_PAYMENT_METHODS`：允许 Sub2 暴露的统一支付方式，应用配置默认 `alipay,wechat_pay`。
  已有 Compose/蓝绿沙箱发布路径未显式指定时只保留 `alipay`，扩展方式必须显式配置并在中央
  服务中匹配相同环境的可用通道。公共配置脚本兼容原 12 行输入，并分别接受可选的方式和
  `UNIFIED_PAYMENT_WEBHOOK_URL`（最多 14 行）；缺少后者的旧 managed block 保持可读，蓝绿候选
  容器会收到固定的 `https://api.turtleligpt.com/api/v1/payment/webhook/unified`。
- `UNIFIED_PAYMENT_RETURN_URL`：必须精确等于 Sub2 的 `/payment/result`，不能用通配符。
- `UNIFIED_PAYMENT_WEBHOOK_URL`：必须精确等于固定的公网 HTTPS Webhook 地址，不能填内网、
  `.local`、`.localhost` 或其他端口。

仓库只记录 Vault 引用和不含秘密的部署说明。不得把私钥写入 `.env` 模板、配置文件、镜像层、
日志或备份归档。

Sub2 请求签名私钥和支付服务 Webhook 签名私钥是两套独立 Ed25519 密钥。创建工具
`sub2api-payment-vault-request` 的 JSON 输出只能直接管道送入 `infra-vault create-item`；不得重定向
到文件或显示在终端。该工具默认 `--profile sandbox`；`--profile live` 仅生成 `app.sub2.live` 的
新建 Vault 项请求元数据和独立密钥对，不会启用路由、注入密钥或执行发布。运行时由 SHA-256 固定的 `sub2api-payment-vault-activate` 一次性校验两组
公私钥关系，随后把私钥分别送入两端的内存代理，只把公钥登记到数据库和 Sub2 公共配置。

后台来源为空表示“自动选择（优先统一支付）”；`unified_alipay` / `unified_wxpay` 明确选择
统一支付，官方/易支付来源则固定到实际服务商。后台“已配置”表示运行时能力已载入，
不代表真实通道支付或退款验收通过。`payment_unified_enabled` / `payment_unified_methods`
只从服务器读取，不能从保存设置请求修改；旧版按钮 enabled 字段不作为新路由开关。

### 绑定版本与二进制回滚

管理员保存的主键 `payment_unified_public_binding_v1` 保持旧版可读的原始
`StoredIntegration` JSON；选择手动配置时仍删除这个键。因此回滚到旧二进制时，它可以继续直接
读取原始 JSON，或在键不存在时回退到部署配置。新二进制把 revision、原始 JSON 的 SHA-256 和
手动模式 tombstone 写到独立的
`payment_unified_public_binding_revision_v1` 键。旧二进制忽略该键。

新二进制只在一个 PostgreSQL 事务中同时比较并写入主键、revision 键和精确的 idempotency lease；
网络同步不持有数据库锁。这样已过期的执行器、延迟的 DELETE 重试和丢失响应后的重放都不能把较新的
绑定删除或回退。主键不存在不是足够的版本条件：手动模式的 revision tombstone 也必须一致。

首次启用这个版本前，先记录这两个**不含私钥**设置键的公共快照，并排空所有仍会写入旧主键的旧 API
副本。蓝绿期间不能同时让旧二进制和新二进制接收绑定 POST/DELETE；回滚时先排空新写入者，再恢复旧
流量。旧二进制可立即读取主键或其删除状态，revision 键无需删除。恢复新二进制前，必须重新排空旧
写入者，并以同一受控事务恢复已审计的主键和匹配的 revision 快照。

如果主键的 SHA-256 与 revision 元数据不一致，新二进制返回
`UNIFIED_PAYMENT_BINDING_METADATA_MISMATCH`，不会自动“重基”或猜测哪个写入者正确。此时停止所有
绑定写入者，保留两个键及相关审计记录，确定权威公共配置后再用经过审查的双键 CAS 恢复；不得只删
revision 键或在旧写入者仍在线时修复。

`UNIFIED_PAYMENT_ENABLED` 只是 Sub2 运行时 gateway 开关，可在 live 注册/绑定阶段显式保持 `false`，
注册完成后以同一严格公共配置显式改为 `true`。它不修改 `PaymentConfig.Enabled`、购买页面开关或任何
产品履约设置。

### 运行时故障隔离、Webhook 密钥轮换与热生效（2027-01，本地待发布）

- **三态运行时与 Vault 故障隔离**：统一支付拆分为部署开关（`Configured`）、公共配置就绪（`PublicReady`）与
  出站签名就绪（`RemoteReady`）。当 `UNIFIED_PAYMENT_ENABLED=true` 但 Vault 代理不可用、绑定读取异常或配置
  损坏时，Gateway **照常启动**（不拖垮 LLM 代理主链路），状态记为 `unavailable_vault`、`unavailable_config` 或
  `binding_metadata_mismatch`；当 `UNIFIED_PAYMENT_ENABLED=false` 时，历史绑定读取异常也不阻塞启动。请求私钥
  通过 Vault agent socket 按 5 秒起翻倍（上限 5 分钟）单飞懒加载，并发请求最多等待 3 秒复用结果，恢复免重启；
  私钥仅驻留内存并在停机 `Close()` 时 `clear`。
- **Webhook 400/503 分流与仅 DB 刷新（策略 A）**：验签顺序调整为「格式/头部/Base64 → 公钥查表 → Ed25519 验签 →
  ±300 秒时间窗 → 严格 JSON 与 scope 校验 → inbox Claim」。格式错或已知公钥签名错继续返回 `400`；未知 `key_id`
  返回 `503` 并触发单飞限频（≤1 次/分钟）仅重读 DB 绑定（零出站 HTTP、不制造内存双真相）；验签通过但超出时间窗返回
  `503` 并记录时钟告警（不触发刷新）；公共配置未就绪亦返回 `503`。所有 `503` 均不写入 inbox。私钥不可用但公钥可用时，
  Webhook 验签与纯 DB 订单/退款履约照常工作。
- **完整绑定原子热更新（兼容 H-08 多回跳域名）**：`Gateway` 以 `atomic.Pointer` 整体替换验签公钥、支持方式、
  `return_url`、`allowed_return_urls`（H-08）及已应用 `digest/revision`，单次调用仅读取同一快照；不可变部署 scope
  变化一律拒绝。管理员保存绑定或切回手动模式在 DB 提交前均执行无私钥候选快照全量校验；事务提交后从 DB 重读收敛，
  常规单活动槽即刻生效（`pending_restart=false`），同时经状态查询、未知 key 与 readiness 探针完成幂等重放或蓝绿双槽收敛。
  DB 绑定读取失败或 `MetadataMismatch` 绝不静默回退环境变量，`GET` 接口保持 `409` 并记录 `ERROR` 日志。
- **路由 fail-closed（不新增第二套开关）**：保持 `payment_visible_method_*_enabled` 不参与路由（兼容存量配置）。
  部署启用统一支付且来源为自动选择时，归属方式在运行时不可用时于创建本地 `payment_orders` 之前返回
  `503 UNIFIED_PAYMENT_UNAVAILABLE`（用户侧不暴露内部 `reason`），不静默回退旧服务商；显式旧渠道 source 保留为运维
  逃生口。覆盖普通充值、订阅、团队充值、商城恢复、重置卡、管理员实测与查单路径。
- **退款 `NOT_SENT` 细分与缺单保护**：新退款在预留用户权益（`reserve`）之前检查 `RemoteReady`，降级时不冻结权益；
  `advance`、`ResumeUnifiedRefund`、`ConfirmExternalUnifiedRefund` 在发起 `httpClient.Do` 之前遇到
  `ErrUnavailable` 记录去重后的 `*_NOT_SENT` 审计并返回 `503`，不改尝试状态、预留或幂等键，`Resume`/`Confirm` 跳过
  恢复 GET；一旦进入网络 I/O 则严格维持既有 `UNCONFIRMED` 语义。`LookupPaymentOrderByProductOrderNo` 遇
  `ErrUnavailable` 只重试，绝不映射为 `Found=false`。
- **蓝绿发布 readiness 门禁**：新增 `GET /internal/unified-payment-readiness`，仅认直连回环 `RemoteAddr` 且无任何
  转发头（`X-Forwarded-For`/`X-Forwarded-Host`/`X-Real-IP`/`Forwarded`/`CF-Connecting-IP`/`True-Client-IP`），
  其余请求一律 `404`（含 CORS preflight 隐藏）；合法本地回环返回 HTTP `200` 与脱敏 JSON
  `{"enabled":bool,"ready":bool,"state":"...","reason":"..."}`（`Cache-Control: no-store`）。接入
  `deploy/sub2api-blue-green-release.sh`（覆盖常规蓝绿与 router prepare，正向默认 `enforce`，回滚/恢复与应急传 `warn`）；
  不接入 `/health`、`/internal/readyz`、`sub2api-runtime-guard.sh` 或 `sub2api-worker-release.sh`。
- **密钥轮换 SOP 与回滚约束**：
  1. 正确轮换顺序：中央先新增 `v(N+1)` 为 `active`/保留 `vN` 为 `retiring`（暂不切 endpoint `signing_key_id`）→
     在 Sub2 管理端点击「验证并保存配置」（绑定模式热生效）或按单行轮换更新受管多公钥块 → 确认当前在线槽及所有可回滚目标
     镜像均已认识新 key → 中央切换 `signing_key_id` → 观察稳定后再下线旧 key。
  2. 回滚约束：老版本二进制对未知 `key_id` 返回 `400`（中央将标为 `DEAD`），故中央切换为仅新 key 签名后不得直接回滚到
     不认识新 key 的旧镜像；老版本部署脚本仅接受单个 `.v1` 公钥，若必须回退老脚本且中央仍保留 `v1`，须先将受管配置该行
     恢复为单把 `v1` 公钥。

## 管理员余额退款

迁移 `237_unified_payment_refund_attempts.sql` 新增退款尝试与追加式结果证据；迁移
`240_payment_refund_reclaim.sql` 另外记录订单的累计已结算退款与当前在途申请金额，并把
订阅 reset-card 发放记录关联回支付订单。原有 `(order_id, action)` 发货审计唯一约束保持不变。
执行流程：

1. 在本地订单行锁内验证原支付范围和可退款状态，保存独立 `product_refund_no`、幂等键、
   通道整数分、余额最小单位、扣回选择及请求摘要，将订单置为 `REFUND_PENDING` 后提交。
2. 事务外发送中央退款请求。`202`、`APPROVED`、`PROCESSING`、`UNKNOWN` 或任何无法确认的
   HTTP 结果均不扣回余额、不释放本地活动尝试。重启或人工查单时复用相同退款号和请求正文；
   已知远端退款 ID 时直接查询该记录。
3. 查询或已验签 Webhook 的 `SUCCEEDED` 在订单锁内一次性提交退款终态、可用余额扣回及审计。
   提前到达的 Webhook 可以绑定远端 ID，较晚的 HTTP 受理响应不能覆盖成功状态。
   `FAILED` 保留历史尝试且不扣余额，允许管理员重新发起新的尝试。
4. 金额、方式或远端 ID 不一致、互斥终态、无法关联本地申请的可信退款，均保留证据并阻断该订单
   的后续自动退款处理。余额已被消费而无法完整扣回时，记录实际扣回量并转人工复核。
   已标记人工复核后仍保留后续可信资金事实，不再自动处理权益。
   管理员提交或查单收到成功结果但携带人工处理警告时，后台保留警告提示。

退款证据只保存经校验的归一化白名单字段，包括 event/source、范围、支付与退款关联、
金额、币种、方式、通道状态、失败码和完成时间，不保存原始 Webhook body。
正常结果、终态冲突、无法关联及永久拒绝路径均写入追加式证据；证据写入失败时不永久 ACK。

2026-09-19 产品规则更新：一个订单最多成功退款一次，部分退款成功后也不再接受新退款；失败申请仍可重试，已有在途申请继续按同一退款号恢复。历史累计金额不得超过
订单可退款金额；`refund_amount` 是已确认成功的累计金额，`refund_requested_amount` 是当前
在途申请，通道请求金额是累计目标的整数舍入差值。待确认、金额/方式冲突或失败状态会阻断
下一次自动处理，直到查单或人工处理完成。用户自助退款仍受服务商开关、余额产品和权益安全
栅栏限制，不因管理员接口而开放。

余额档位的 bonus 必须在不可变购买快照中证明已折入 `PaymentOrder.amount`，普通余额扣回会
一并回收；余额不足时只按实际可用余额扣回并转人工复核。订阅 bonus、并发升级、reset card
以及订阅的部分退款没有可安全逆向的权益流水，均拒绝自动退款并要求人工撤销/核对；reset
grant 的订单关联只提供可审计证据，不会在未知状态下自动删除权益。所有通道金额采用整数比例
和整数舍入，旧产品浮点 DTO 只在边界转成最小单位，不参与新的通道退款运算。

测试用密钥只在本地生成并用于 `httptest`。本地测试、浏览器配置夹具及 PostgreSQL 并发测试
不等于支付宝沙箱或微信真实付款验收。激活器默认仍保留既有 `sandbox` 流程；`--profile live`
只接受显式的 `--sub2-host sub2api-candidate` 或 `--sub2-host sub2api-new`。live 路径在两端内存
代理完成私钥注入后，只输出公共 enrollment bundle，不执行自动 SQL、运行时配置或普通购买启用。
微信真实 0.01 元仍须在已授权的 live 应用、通道和测试运行环境内单独验收，不能把 live 微信请求
装进 Alipay sandbox 范围。

## 2026-09-07 本地实现验证

状态：`IMPLEMENTATION_READY`。T1–T5 的本地开发与限定独立复审完成；代码和新增迁移
仍在本地工作区。本记录不把本地结果描述为已完成的发布、真实通道验收或用户验收。用户已授权
受控的 live 测试与部署准备，但普通购买入口保持关闭。

- 后端支付相关单元回归通过：`go test -tags=unit ./internal/payment/... ./internal/service ./internal/handler ./internal/handler/admin ./internal/config ./internal/repository -run 'Test.*(Unified|Payment|Refund|VisibleMethod|Gateway|Webhook)' -count=1`。
- 最后证据字段修复后的限定回归通过：`go test -tags=unit ./internal/payment/unifiedpay ./internal/service -run 'Test.*Unified|TestRefundWebhook' -count=1`。
- 最后改动后的 PostgreSQL 竞态检查通过：`go test -race -tags=integration ./internal/repository -run '(TestUnifiedRefundPostgres|TestUnifiedWebhookInboxPostgres)' -count=1`，25.674 秒。支付宝与微信均覆盖 8 并发申请同一退款、查询/签名回调交错及重复、早回调/晚 HTTP 受理响应；另覆盖退款低 sequence 进入业务处理而不回退 cursor。
- 前端设置、支付回跳和付款流程的 6 个测试文件共 96 项通过；新增 `AdminOrdersView.refund.spec.ts` 的 3 项提交/查单提示测试通过；最终 `pnpm typecheck` 通过。
- `deploy/tests/unified-payment-config-test.sh` 和 `deploy/tests/blue-green-external-runtime-mock-test.sh` 均通过；
  此处列出的本地验证没有执行发布脚本或生产迁移。已授权的 live 测试与部署按下面的 profile、
  Vault 和运行时门槛单独执行，普通购买入口仍保持关闭。
- 本地浏览器夹具核对了实际设置页的统一支付配置、来源选择、保存反馈及 390px 宽度下新增配置区域。夹具不连接真实账户，不能据此宣称整页移动端或线上端到端验收。
- 独立审查未发现 P1；可信退款证据字段遗漏的 P2 已修复并经只读复审关闭，限定复审未发现新的可行动 P1/P2。`git diff --check` 与新增 Go 文件格式检查通过。

剩余边界：真实支付宝/微信通道与税务发票仍需按 live 验收门槛单独验证；不可逆订阅权益和
订阅部分退款继续保留人工复核限制。
在用户已授权的 live 测试与部署范围内，T6 由测试环境 owner 完成运行时激活及支付宝沙箱/微信
实际扫码、付款、关单与退款验收；发布操作者仍须确认部署记录、Vault 注册和环境门槛。真实通道
结果仍待记录，普通购买入口在整个准备和测试期间保持关闭。

`knowledge_candidate: no`；原因：这是本项目接入与验证记录，尚无需要推广的通用规则；
分类建议：保留为项目文档，后续真实验收结果追加到本节。

## 发布顺序与故障边界

1. 固定并预装同一 Sub2 commit 的 `linux/amd64` 镜像；先安装并校验蓝绿发布脚本、公共配置脚本和
   `sub2api-unified-payment-vault-container.sh`。
2. 启动无网络的 `sub2api-payment-vault`，此时它必须处于“等待注入”而非健康状态；共享卷只包含
   `public.sock`，私有注入 socket 位于容器专属 tmpfs。
3. 支付服务 Worker 的内存代理加入 Sub2 Webhook 私钥引用时，只停止 Worker；API、PostgreSQL 和
   公网支付宝/微信回调入口继续运行。运行时、通道、Sub2 Webhook 三个字段全部重新注入后才允许
   Worker 恢复。
4. 默认 `sandbox` 激活器保留既有顺序：先注入两端内存私钥，再事务登记 Sub2 请求公钥、精确
   返回地址、Webhook 公钥和端点，最后写入 Sub2 的无秘密运行时块。live 激活必须显式使用
   `--profile live --sub2-host sub2api-candidate` 或 `--profile live --sub2-host sub2api-new`；它完成
   两端私钥注入后只输出公共 enrollment bundle，并在独立的登记/持有证明步骤前停止。live 路径不
   自动执行 SQL、不改运行时 gateway，也不启用普通购买。任何一步失败均停止，不启动新 Sub2 容器。
5. 只有两端内存代理和支付 Worker 均健康后，才执行 Sub2 蓝绿发布。候选容器必须逐项比对所有
   公共配置、只读 socket 卷和镜像 revision，健康失败不得切换 Caddy。

激活不创建支付单。回滚优先恢复旧 Sub2 流量；不得删除支付数据库、Webhook inbox、审计记录或
Vault 项。任一内存代理重启都会主动清空密钥并 fail-closed，必须由 owner 重新运行固定消费者。

## 启用前检查

- sandbox profile 的支付服务侧产品应用为 `app.sub2.sandbox`，环境为 `sandbox`；live profile 为
  `app.sub2.live` / `live`，并只能使用上述两个显式 Sub2 target alias。
- 支付服务登记 Sub2 请求签名公钥；Sub2 配置支付服务 Webhook 公钥。
- 支付服务的产品 Webhook 目标精确指向 Sub2 `/api/v1/payment/webhook/unified`。
- 支付服务允许的返回 URL 精确包含 Sub2 `/payment/result`。
- `UNIFIED_PAYMENT_ENABLED` 在 live 注册和绑定时可以保持 `false`，完成公共登记和持有证明后才可
  显式开启；它不改变 `PaymentConfig.Enabled`。普通购买入口在 live 测试和部署准备期间保持关闭，
  不需要创建伪造的本地支付服务商实例。
- 先完成回调重复、乱序、延迟、签名错误、金额不符和超时未知状态演练，再切换生产环境。

## 管理员 1–2 分实测

生产通道和产品绑定就绪后，在管理后台“支付订单”的“管理员小额实测”选择 1 分或 2 分，再选支付宝或微信。接口要求当前有效管理员会话及已有的二次认证；普通用户购买设置继续关闭，不需要临时放开购买入口。

测试创建自己的普通余额订单，手续费和额外赠送均为零。支付宝打开返回的收银台；微信在管理员页面本地生成 Native 二维码。二维码或浏览器返回不表示到账，以已验签的统一支付通知及订单履约结果为准，到账后可从原订单执行退款。

接口为 `POST /api/v1/admin/payment/owner-test/orders`，请求仅含整数 `amount_fen`（1 或 2）及 `payment_type`（`alipay` 或 `wxpay`），必须携带 `Idempotency-Key`。身份、订单类型、正式环境和回调范围全部由服务器决定。同一意图遇到网络中断时保留原请求键重试，不能换键猜测原请求失败。该入口属于部署后的验收手段；文档存在不代表生产通道已经通过真实支付验收。

## 2026-09-20 支付宝原生二维码展示

支付宝桌面端优先使用 `alipay.trade.precreate` 返回的 `qr_code`，统一支付服务
通过 `checkout_code_url` 返回该原生二维码内容，Sub2 与微信 Native 使用同一个
页面二维码组件渲染。支付宝 `page.pay` 地址仅作为商户未开通当面付时的顶层收银台
兜底，不能放进 iframe，也不能把网页地址冒充原生二维码。
到账仍只认后端查单或可信通知，不认二维码组件加载、浏览器回跳或页面打开事件。

本次读取并保存在中央仓库对象库的固定契约快照：

- `internal/service/orders.go`: `e0015337d2d266e09c6f89a6fb6dbf37f3f2b03c`
- `internal/channel/alipay/sdk.go`: `8690f6bd37364b923f7883027af81474f2013692`
- `sdk/go/payclient/types.go`: `a8cdb1d963f1a8ac4f79d796542749b7a1da2d2d`
- `contracts/openapi.yaml`: `3db42b8b797a7ff6ea01e7eeb3b5e11dcaeeaaca`

官方协议和固定 SDK 的出处、许可和有意差异记录在中央项目
`docs/支付通道上游参考.md` 的同日条目。两端严格校验官方 HTTPS 网关、page.pay
方法、RSA2/签名和嵌入参数；页面 CSP 仅扩展必要的支付宝 frame 来源。
