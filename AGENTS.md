# Sub2API project operations

适用整个仓库、所有 worktree 与 Core/Ext。先查工作树、用户授权和下表；**命中主题后须先读 [原始分项约束及历史账本](docs/AGENTS-HISTORY.md) 的对应节和它列出的项目文档**。旧发布、测试、报告和批准不代表当前事实或新授权；冲突先停下核实。下文 `O/` = `docs/operations/`，`F/` = `docs/features/`。

| 任务 | 开工前必查 |
| --- | --- |
| **任何功能定位、新增模型/目录/路由/环境变量、跨层限制与防踩坑** | [**功能分支树与防踩坑守卫手册**](docs/operations/PROJECT_FEATURE_TREE_AND_GUARDRAILS.md)（含全仓 7 大域分支树、高频改动联动矩阵与已知隐形限制/暗雷台账）；**凡新增/变更功能模块、跨层限制或修复暗雷，必须在同批提交中同步更新该文档，禁止私加未登记的硬编码业务白名单**。 |
| **大仓调用链追踪、就近红线与机械架构守卫** | 改跨层代码前优先用项目 MCP `codebase-memory-mcp`（`trace_path` / `search_graph` / `detect_changes` / `manage_adr`）查真实调用面；进入高危目录须遵守就近守卫（`backend/internal/pkg/shanghaidelivery/AGENTS.md`、`backend/internal/handler/AGENTS.md`、`deploy/AGENTS.md`、`services/sub2-ext/AGENTS.md`、`cli/AGENTS.md`）；改完必跑 `cd backend && go test -count=1 ./internal/server/routes -run '^TestArchitectureGuard'`（已接入 `scripts/fork/pre-push-fast-check.sh`）。 |
| 架构、分支、shop/rewards/channel_monitor_v3、sub2-ext、ext_bridge、任何生产发布 | [结构与分支台账](docs/operations/PROJECT_ARCHITECTURE_AND_BRANCHES.md) §4、§6；每个里程碑、分支/提交批次、迁移验证或生产切换后同步 §3、§4 及待办，范围变化同步 §1/5/6。 |
| SSH、发布、应急、数据库、Caddy | [部署入口](deploy/README.md)、下面的 Release boundary、历史同名节和 Production host、当前项目与 Registry 的目标/回滚记录。 |
| 上游/兼容、验收 | 下表和历史 Upstream update scope / Upstream release integration，逐项核固定版本源码、测试、契约及许可，不能只看历史结论。 |
| 商品、计费、媒体、渠道和账号 | 本文末尾主题路由 → 历史同名节 → 指定文档和测试。不可逆动作须单独授权。 |

## Release boundary

- **通用禁令**：不得按旧记录选主机、动其他项目、泄露凭据、覆盖线上 Caddyfile、擅改入口/DNS、删除 Core 窄 API/账务/prober/历史迁移、回退旧库或不兼容镜像、重跑迁移或钱包缩放、删改财务事实、重复退款、重放不确定付费请求。先核下文目标隔离和业务门禁，真实验收另批。
- **CLI 版本必升门禁**：只要改动 `cli/` 下代码或内置 Skill（`cli/cmd`、`cli/internal`、`cli/skills`、`cli/go.mod`），必须至少递增一个小版本并三处同步（`cli/VERSION`、`cli/internal/commands/root.go`、`backend/internal/handler/cli_release.go`），禁止同版本号覆盖发布；发布前须通过 `bash cli/check-version-bump.sh` 与对应 Go 单测。
- **只允许 `main` → `fork/main` 上生产**，禁止直发开发、功能、worktree 分支。`fork` 是自有目标，`origin` 是第三方上游。推送或部署任一端前先 fetch，逐项核本机 main 全部待发提交；有未审或未授权任务列出并停等，全部获准后一起整合，不漏发、不强推、不绕保护。推送不授权部署；本地测试、构建或报告不授权 SSH、push、发布、生产配置、Caddy 变更或删缓存。
- 远程前先读 `deploy/README.md`，获准后只读核 root 管理的发布配置，不凭本地猜分支或活动容器。发布前核生产仓库与分支、活动容器健康、自动回滚路径。Core 仅显式 dispatch `sub2api-production-deploy.yml` 蓝绿；普通 push/tag 禁触发 Actions。Actions 构建打包精确 main 提交，生产只校验、加载镜像再切换，禁拉源码/编译。状态 `/opt/sub2api`、配置 `/etc/sub2api-autodeploy.env`、日志 `/var/log/sub2api-release/`。硅谷 Ext 走台账 §6 的 `git archive` 路径。
- 同机准备、提升、恢复前读 `deploy/CONNECTION_SAFE_CUTOVER_RUNBOOK.md`。首次挂 Caddy 是另排期的边缘变更。改路由前验证即使当前 Agent 失去 Sub2API 仍可用的回滚操作人/控制路径。默认逐步转新请求/WS 握手，旧连接排空；仅有证据的严重事故可一次性 `--force-cutover INC-…`，常规失败或低内存不准断连，未经另批禁回退至断连直发。
- 计划内 DB 切换、应用容器生命周期、Caddy 上游变更均须持共享生产维护锁；锁外禁裸 `docker stop`、`docker restart`、Compose 生命周期命令。应急走 `sub2api-runtime-guard.service`。改动或重启用 guard 前读 `docs/bugs/deployment/BUG-20260917-runtime-guard-vault-mount-contract.md`；已批 Vault 挂载校验与标准蓝绿助手一致，未知挂载失败关闭。
- 从 Caddy 判活动色；`sub2api-blue`、`sub2api-green`、旧 `sub2api` 可三者共存，Responses WS 可跨代。只选不存在或已停槽，禁固定双色轮换或停 drain 腾名。已批发布与旧 drain 重叠须保连接：逐代验只读 standby fence 和可用第三槽，按手册仅本进程开 retained-drain，持久默认失败关闭；更新所有保留监控到新活动槽，不要求用户断旧连接。
- Attachment Gateway 默认关；灰度仅明确批准的 API-key、用户或组 ID，`allow_unscoped=false`，Caddy 限制另变更。备机走 `deploy/standby/README.md`：保留选择启用的账号限制、转发、亲和隔离和受限启动，禁装无限制上游镜像、跳过主机发布后检查。

## Upstream update scope

先对照已启用生产配置、流量和自有行为。未启用且不能通过迁移、默认值、共享序列化或缓存物化影响现有路径的功能，只走正常合并、构建、迁移、发布门，不做本地修补。仅在命中线上路径、自有优化或有共享边界影响证据时加兼容，并记录依据。下列文件先读；未标前缀的均在 `docs/operations/`。

| 触发 / 先读 | 必保合同 |
| --- | --- |
| v0.2.31 `UPSTREAM_V0231_20261222.md` | 仅独立 `all` 可用 Supervisor；容器摘流不改变公共健康，进程退场先停后台、排空 HTTP/WS 与同步兜底再按因果顺序结算。禁启动时跨进程清槽或叠加监控锁。 |
| Claude web SSE / Cherry Studio：`CLAUDE_WEB_SSE_COMPAT_20261021.md` | Chat 完整帧转换、原生 `message_limit` 抑制、透传 usage drain 与 keepalive 边界。 |
| 账号测试：`ACCOUNT_TEST_INSTRUCTIONS_20261021.md` | API Key Responses 探针不加合成 Codex instructions；ChatGPT OAuth 按规范化上游模型选择，合并保留。 |
| v0.2.17 `UPSTREAM_V0217_20261017.md` | 吸收上游修复，保留自定义收款/重置卡履约、稳定退款引用、复核退款记账、固定出口发现。 |
| v0.2.16 `UPSTREAM_V0216_20261013.md`、`F/MODELTRACE.md`、`F/MODELTRACE_UPSTREAM.md`、`F/MODELTRACE_ALERTS_20261021.md` | GPT-6.1 Sol 订阅长上下文客户计费豁免随上游，fork 隐藏倍率仍生效。ModelTrace 手动/定时的 LM Detector 仅作证据；回滚保留旧错配设置、默认 `gpt-6.1-sol` → `gpt-6-astra` 关系和显式启用动作开关。 |
| v0.2.14/15 `UPSTREAM_V0215_20261009.md` | 保留 profile 感知协议路由、旧 OpenCode URL/资格、收款不发额度、仅 COMPLETED 支付成功、固定出口和内部点计费。计费探针遵守长 Retry-After，OpenCode 用量刷新另限 24h。迁移 242 只删平台成员 CHECK，保留应用校验。 |
| v0.2.9/10 `UPSTREAM_V0210_20260930.md`、`F/CC_SWITCH_CODEX_IMPORT_DEFAULT.md` | 保留支付/CNY 结算、固定出口、Grok 中继、exact-N、OpenCode 并集、手动发布。风控白名单仅记日志但仍留 `FullPrompt`；保留 CC Switch WS 设置、URL 规范化，核可编辑 OpenAI/Codex 导入默认值及上游。 |
| 出口地理、OpenAI/Codex developer 上下文重写、HTTP/WS 选账号转发：`OPENAI_PROXY_TIMEZONE_REWRITE_20260916.md` | 保留 user 角色排除及过期探针身份保护。 |
| v0.2.8 `UPSTREAM_V028_20260923.md` | OpenCode Go 窗口资格取上游 `opencode_go` 平台分支/挂载白名单与 fork 中继关键词/`upstream` 类型的并集；`service.IsOpenCodeGoUsageAccount` 和 `repository.opencodeGoUsageEligibleSQLFor` 同改，CASE 先 OpenCode 后 Ollama。迁移 239 用 `reasoning_effort_multipliers` 映射替换 `max_reasoning_effort_multiplier`，与 fork 的 `currency` 共存。 |
| v0.2.5 `UPSTREAM_V025_20260915.md` | OpenCode、站点计费模式、订阅批量操作、代理凭据、Images、WS、迁移合并均保留独立购买入口门、退款 hold、固定出口、exact-N。 |
| 订阅/钱包错误、Responses 状态码/响应体/兼容头：`CODEX_BILLING_ERROR_COMPAT_20260913.md` | 保留中文 HTTP 错误与升级前仅计费 WS 回退；普通 429 会让 Codex 丢弃 Sub2 消息而改报重试上限。 |
| v0.2.3 `UPSTREAM_V023_20260908.md`、v0.2.2 `UPSTREAM_V022_ALLOWLIST_20260907.md` | 236 即使存在另列也保 `models_list_config` 正本，常规合并不改 fork 物理名；模型白名单/滚动升级保留 Ent 旧存储键和生产禁用状态，235 不得重命名 drain/回滚二进制仍用的列。 |
| 原生 Responses 图片工具账号准入：`RESPONSES_IMAGE_ACCOUNT_ROUTING_20260907.md` | 核固定上游、本地行为合同和回归范围。 |

## 生产目标与隔离

- Core 目标按 `deploy/AWS_CANDIDATE_20260923.md`、`deploy/AWS_MIGRATION_RUNBOOK.md`、当前台账和实机只读证据复核。生产工作流的历史环境名 `aws-candidate`、模式 `activate`；运维别名 `sub2api-aws-candidate` 与 Actions 受限 `sub2api-github-deploy` 不得混用。不硬编码主机、端口、密钥；变更前复核节点。Azure `sub2api-candidate` 已删，过期 `sub2api-new` 不是目标；绝不碰 Turtle's GPT 的资源，隔离部署、Compose、容器、卷、端口、代理、备份和回滚。
- 发布/Caddy 先读 `O/WWW_ORIGIN_RECOVERY_20260912.md`；保留 www、自动 HTTP-01 和静态文件，禁用 API 示例覆盖线上 Caddyfile。TLS/代理改动先读 `deploy/API_CERT_AUTORENEW_20261108.md`、`deploy/API_PROXY_INGRESS_20261108.md`；保 Caddy 持久数据，核新证书和同站别名。
- 台湾入口先读 `deploy/gcp-taiwan-line/README.md`。固定地址仅 HAProxy TCP 80/443 传输，不承接 SSH、服务账号、凭据、应用、数据、Worker 或 OAuth 出口；未过切换及 Vault/Registry 门禁不得加协议、扩入口、释放地址或改 DNS。上海节点读 `deploy/shanghai-image-delivery/README.md`，保其他负载、私域、COS 回执与写栅栏；经老板授权仅扩展至白名单受控视频直拉并暂存发布到指定 COS，不作应用发布、视频源站或账本，不留上游 URL。
- Windows 只经 `turtle-windows` 做获准的 HTTP/WS/附件金丝雀，独立临时目录，不动无关软件文件。不复制地址、端口、凭据、中继信息，不打印 Codex/API 凭据。沿用客户端配置，仅报数字 Sub2 ID 和脱敏字节、数量、缓存、时间、状态、传输指标。

## 业务主题路由（原文分项必读）

- `echo`、rewards、`channel_monitor_v3`、shop 仅在 `services/sub2-ext/`，Core 经 `ext_bridge` mTLS 路由，已迁出路径保持 `503 MODULE_MOVED_TO_EXT`。禁删除 Core 窄内部 API、权威计费/支付/账本/prober 和 `backend/migrations/` 历史 SQL；未双 PG 双进程 E2E、切流验证与稳定观察前不裁剪。上游版本 v0.2.18–29 按历史两节逐版本读 `O/UPSTREAM_*`，保留三份 `243_*`、迁移兼容、Ent/Wire 再生成及所有本地修正。
- 商品/订单 → Shop product catalog and SKU、Payment catalog and reset-card purchases、Order operations and invoices、Admin custom collection。保购买快照、SKU 绑定、加密交付、收据、锁序、补偿与退款隔离；自动履约后禁旧库/不兼容镜像回退。Generic HTTP 启用单独审批与验收。自定义收款不发点；人工商店不自动发额度/订阅，不记录账号秘密，不经余额追回退款；发票通知不含税号、邮箱、PDF。
- 账务 → Internal credit denomination、Unified payment integration。禁重复缩放钱包、重跑迁移或还原旧库、删财务表回滚、为展示改财务状态。按代码/费率配对回退；一单最多一笔活跃退款尝试，含部分退款最多成功一次，可信成功才追回；保复核、证据、幂等、drain/readiness/CAS。签名材料限 Vault 和内存 Agent。
- 媒体 → 各 Provider 同名节、Session video workspace、Image Studio integration、Creative canvas、Image 2.5 upscale。逐项核固定来源、配额、所有权、分组与单账本；面板分享/缓存/发布不授予 API、生成或改价权。不重放不确定付费提交，不以重生修交付；回滚先排空相关 hold。Muse 媒体账号/Key 禁转聊天；原生桥密钥只走 stdin，超分 bearer 只驻内存。
- 账号/渠道 → Membership titles、Model availability status、Account daily request quotas、Account idle keep-alive、Channel model pricing、Multi-model provider accounts、Paid fallback accounts、Codex OAuth relay Fast compatibility、Gemini omitted output limits。保隐私和统计、计量、固定出口、付费隔离、WS 重连与无重放；线上测试仅限另批的专属组/Key/账号。会员中心视觉归 Claude、日常壳归 Gemini Neon，Codex 只做合同/集成/实机核验，不因此自动委派。
