# Sub2API 项目结构、分支拓扑与微服务解耦演进台账

> **维护约定（强制）**：本文档为本项目**唯一持续维护的分支拓扑、提交演进、微服务解耦与发布 SOP 活文档**；**按业务功能直达代码/表/跨层限制与全仓隐形白名单防踩坑清单**请见配套文档 [**PROJECT_FEATURE_TREE_AND_GUARDRAILS.md**](./PROJECT_FEATURE_TREE_AND_GUARDRAILS.md)。每次完成阶段性开发、分支变更、模块迁出、上线切流或限制清理后，执行者必须同步更新两份活文档，确保任意新对话一读即明全貌。
>
> **精简铁律**：严格遵循「**先将功能完整独立进 `services/sub2-ext/` 并通过双 PG 双进程 E2E + 生产切流稳定观察 → 再执行 Phase 3 主项目代码精简**」原则；在上线验证无误、确认不再回滚 Core 原实现之前，**严禁提前删除 Core 主项目既有业务代码与数据库表**。

---

## 一、仓库与目录结构总览

Core 本地前向迁移（2026-12-30，待发布）为 `backend/migrations/fork_202612292200_public_gallery.sql`，新增公开画廊 5 张表（`gallery_items`、`gallery_likes`、`gallery_reports`、`gallery_guideline_acceptances`、`gallery_user_bans`）及防重/筛选/举报索引，用于支撑 `/gallery` 公开画廊、官方案例种子、四大工作台与 CLI 2.4.0 一键公开发布（独立 R2 桶 `ttapi-gallery` 动态双层水印副本，不修改历史迁移或私有媒体表）。

Core 本地前向迁移（2026-12-29，未发布）为 `backend/migrations/fork_202612291430_library_community_and_collections.sql`，新增灵感库云端收藏夹、可分享合集及社区 Skill 审核托管 5 张表（`library_user_favorites`、`library_collections`、`library_collection_items`、`library_community_skills`、`library_community_skill_files`），含 GitHub 双库去重部分唯一索引 `uq_library_community_skills_active_github_repo` 与原创 5 MiB 字节上限检查约束；不修改历史迁移或官方静态目录。

Core 本地前向迁移（2026-12-28，未发布）为 `backend/migrations/fork_202612281330_trim_usage_logs_indexes_notx.sql`，逐条并发删除 6 个用量日志索引。[恢复 SQL 和上游分叉清单](USAGE_LOGS_INDEX_TRIM_20261228.md)单独保存在运维文档中。

Core 本地前向迁移（2026-12-28，未发布）`backend/migrations/fork_202612281400_wallet_hold_components.sql` 新增个人冻结构成、默认关闭的单行开关和单语句钱包版本标记，不回填历史冻结，不修改迁移 245。

2026-12-28 本地前向迁移 `backend/migrations/fork_202612281430_shanghai_slot_cleanup_and_archive_attempt_key.sql` 新增独立清理表 `shanghai_slot_cleanup_tasks` 和到期、批次索引。仅 `cc_video_jobs` 与 `digital_human_video_jobs` 新增可空 `archive_attempt_key`。保留原 Studio 交付列和历史迁移。

Core 本地前向迁移（2026-12-28，未发布）：`backend/migrations/fork_202612280430_cli_idempotency_grant_notx.sql` 在事务外并发创建 `cli_idempotency_keys(grant_id)` 索引，供授权过期清理使用。

Core 本地前向迁移（2026-12-24，未发布）：`backend/migrations/fork_202612242340_backfill_cli_team_media_attributions.sql` 从团队钱包负向用量流水幂等回填媒体及人工确认扣费的报表归因，按原任务补齐业务字段。只写 `team_usage_attributions`，不改余额、流水、预算计数器或历史迁移。

Core 本地前向迁移（2026-12-25，未发布）：`backend/migrations/fork_202612250010_digital_human_activity_observability.sql` 增加数字人调度观测列、活动关联索引并按受影响的 UTC 小时和来源重算视频及数字人统计。保留原任务账本和历史迁移。

Core 本地前向迁移（2026-12-24，未发布）：`backend/migrations/fork_202612241930_cli_oauth_refresh_recovery.sql` 为 `cli_oauth_credentials` 新增刷新尝试和父 RT 的摘要、恢复计数及父代部分索引；不回填旧凭据。

Core 上游前向迁移（2026-12-22，本地合并）：`backend/migrations/253_group_image_price_8k.sql` 原样增加可空的 `groups.image_price_8k`；不重命名历史迁移、不改已有费率，不涉及 Ext 数据库。

Core 本地前向迁移（2026-12-21，未发布）：`backend/migrations/fork_202612211800_cc_video_jobs_drop_legacy_resolution_check.sql` 删除 `cc_video_jobs` 旧列级分辨率检查，保留统一的 CNY 与 480p、720p、1080p、4k 约束；不修改历史迁移或既有任务数据。

同批 `backend/migrations/fork_202612211840_cc_video_overload_retry.sql` 为 `cc_video_jobs` 增加共享重试计数（0–2）、可空的短期输入和领取/过期索引。仅在可重试的待生成回执上保留提示词、外部素材 URL 与内联素材的 COS 序号，不保存内联字节或为其生成的签名链接；进入归档、复核、终态或用尽重试并绑定回执时清除，另由清理 worker 清除创建满 30 分钟的输入。历史任务无输入，不补发。

Core 待发布迁移（2026-12-18）：`backend/migrations/fork_202612181140_cc_video_delivery_and_concurrency.sql` 增加交付凭证、租约及并发索引；`fork_202612181230_cc_video_ops_alerts.sql` 增加逐任务告警、部分唯一索引与冷抢救索引。

仓库根路径（本地工作树内均为 `sub2api-src/`）：

```text
sub2api-src/
├── backend/                          # 东京 Core 主服务（Go / Gin / Ent / Wire）
│   ├── cmd/server/                   # Core 入口、Wire 依赖注入、ext_bridge_e2e_fork_test.go 跨进程夹具
│   ├── cmd/media-render/             # 无状态 FFmpeg 轻合成渲染服务入口（独立构建部署至硅谷 sub2-media-render，零 DB/Redis 依赖）
│   ├── ent/                          # Ent schema 与生成代码（严禁手改；变更必须跑 make regen-check）
│   ├── migrations/                   # Core PG 迁移（受守卫文件；新二开迁移必须 fork_YYYYMMDDHHMM_*.sql）
│   ├── internal/
│   │   ├── canvasrender/             # 纯标准库 FFmpeg filter_complex/ASS 字幕/Logo 贴片/片尾卡/HMAC 签名引擎（Core 与 media-render 共用）
│   │   ├── forkext/                  # Phase 0 抽离的二开注册表（workers / httproutes / paymentfulfillment）
│   │   ├── config/                   # 含 internal_api 与 ext_bridge（bridge + webhook 双密钥独立校验）
│   │   ├── pkg/internalrequest/      # Phase 0/1 共享字节级 HMAC 签名原语
│   │   ├── server/middleware/        # InternalHMAC、ExtBridgeProxy（三态 core|frozen|ext、46 字节断言绑定、熔断）
│   │   ├── server/routes/            # fork_routes.go（白名单注册）、rewards.go、channel_monitor_v3.go、shop.go
│   │   ├── handler/                  # Core 公开/管理端 + /internal/v1/* 窄内部接口（auth/rewards/monitor_v3/shop）
│   │   ├── service/                  # 核心网关/计费/支付/账户 + 待验证后精简的二开业务服务
│   │   └── shopaction/               # 商城订单自动履约（DeepSeek receiver / webhook）协议与传输层
├── frontend/                         # Vue 3 + Vite + Pinia 前端
│   └── src/locales/
│       ├── en/, zh/                  # 上游 22 个 locale 文件保持 0 diff vs origin/main
│       └── fork/                     # Phase 0 隔离的二开文案命名空间（含 forkManifest.ts 冻结基线）
├── services/sub2-ext/                # 独立 Go Module（github.com/Turtle-Li/sub2-ext，零 Wei-Shaw/sub2api 依赖）
│   ├── cmd/sub2-ext/                 # 扩展服务入口（HTTP /metrics /readyz /healthz、后台 Worker、outbox CLI）
│   ├── internal/
│   │   ├── config/, hmacauth/, assertion/, coreclient/  # 双向分方向 HMAC、PG 防重放、46 字节断言、分级超时客户端
│   │   ├── dblock/, outbox/, metrics/, testpg/          # 独占会话 PG Advisory Lock、6 态 Outbox 租约状态机
│   │   ├── migrations/               # 扩展独立 PG 迁移（001 infra / 002 rewards 12 表 / 003 monitor_v3 3 表+镜像 / 004 shop 4 表+私有同步状态 / 005 card_drop_seen / 006 shop_product_whitelist）
│   │   ├── echo/                     # Phase 1a 跨进程烟雾验证模块
│   │   ├── rewards/                  # Phase 1b 完整积分/签到/抽奖/农场/小游戏 + 75 卡藏卡
│   │   ├── monitorv3/                # Phase 1c 完整渠道监控 V3（同步镜像/脱敏探针/快照发布/配置保活）
│   │   ├── shop/                     # Phase 2 商城、履约、支付镜像、通知与自动动作状态机
│   │   └── shopaction/, shoperrors/, urlvalidator/  # 商城自动交付/撤销适配器、错误映射与 SSRF/URL 防护
│   ├── integration_test/             # 双 PG 18 + Redis 8.4 + Core/sub2-ext 双进程 E2E 与 run-local.sh
│   └── Dockerfile                    # 非 root (10001:10001)、GOMEMLIMIT=200MiB
├── deploy/
│   ├── aws-candidate/                # 东京 AWS 生产 Caddy/Compose（严格受保护：Caddyfile / compose.proxy.yml 零改动）
│   ├── media-render/                 # 硅谷无状态 FFmpeg 轻合成微服务 Dockerfile 与 Compose 模板（Alpine + FFmpeg + Noto CJK）
│   ├── sub2-ext/                     # 硅谷编排（256m+512m）、东京 HAProxy 桥（:18079）、备份脚本、本地联调模板
│   ├── sub2-worker/                  # Phase 4 WP4-1B：同区单副本 Core Worker Compose 示例与升级/回滚手册
│   ├── sub2api-worker-release.sh     # 单副本 Worker 安全滚更、就绪检查、回滚、停机和状态
│   ├── sub2api-external-runtime-contract.sh # Gateway/Worker 共用的外部 PG/Redis 与 CA 校验
│   ├── sub2api-{server,blue-green}-release.sh # 蓝绿角色选择、Worker 前置门禁和切流后同步
│   ├── tests/phase4-blue-green-worker-test.sh # fake Docker 上的 Phase 4 发布与回退回归
│   └── shanghai-image-delivery/      # 上海独立图片分发节点
├── scripts/fork/                     # 合并 KPI、迁移守卫、12 表 rewards / 3 表 monitor_v3 / 4 表 shop 正反向迁移脚本与测试
├── docs/
│   ├── operations/                   # 持续维护的运维与架构总控文档（本文档 + FORK_MERGE_GOVERNANCE.md）
│   ├── features/                     # 各业务特性设计与契约文档（受 .gitignore 显式白名单控制）
│   └── design/                       # 本地详设草稿（默认 gitignored，如 PHASE1_SUB2_EXT_DESIGN_20261204.md / PHASE2_SHOP_EXT_DESIGN_20261205.md）
└── output/                           # 各阶段本地验收报告与原始日志（gitignored，不入库）
```

---

## 二、生产主机与网络拓扑约束

| 节点 | 主机/别名 | 规格与现状 | 职责与绝对红线 |
| --- | --- | --- | --- |
| **东京应用主节点** | AWS Tokyo (`54.248.123.174`) | 蓝绿双槽（WP4-1B `gateway` 模式，当前活动槽 `sub2api-green`）+ 单副本 `sub2api-worker` + 宿主机 Caddy（实测 `gateway` ~89~116 MiB、`sub2api-worker` ~18 MiB、`sub2-int-bridge` ~17.5 MiB，宿主机 avail ~1,055~1,111 MiB） | 运行 Core 网关/计费/支付/鉴权（`gateway`）、同区单副本 `sub2api-worker`（仅 loopback `:18089`，零宿主机端口）、`ext_bridge` 应用层代理、`gateway.canvas_export`（`mode: remote`，指向 `http://172.20.0.250:18092`）、独立 `sub2-int-bridge`（`172.20.0.250` / `96m`，内网 `:18090` 转发硅谷 `sub2-ext`、内网 `:18092` 注入 `X-Sub2-Edge-Target: media-render` 复用 TLS 1.3 mTLS 转发硅谷 `sub2-media-render`，公网 `:18079` TLS 1.3 mTLS 仅放行硅谷 `/32`，`option http-server-close` + systemd `sub2-int-bridge-route-sync.path` 毫秒级跟随 `/etc/sub2api-release-router/route.map` 做 `USR2` 热重载，并受限转发 `/api/daypass/automation/` 至 Daypass 上游）；**严禁修改 `deploy/aws-candidate/Caddyfile` 与 `compose.proxy.yml`** |
| **东京独立数据库** | `srv-jp-sub2api-db` (`sub2api-db`) | 2 vCPU / 1.9 GiB RAM（avail ~1,055 MiB）/ 50G 盘剩 15G（70%） | 保持纯 Core 数据节点（已保留 19 表切流前全量 `pg_dump -Fc` 备份于 `/root/sub2ext-cutover-backups/`）；**绝不对硅谷开放 5432 / 6379** |
| **硅谷扩展节点** | `srv-tencent-siliconvalley-2c4g` (`ykkk-sv`, `43.153.113.100`) | 2C4G（实测 `sub2-ext` + `sv-mtls-edge` + `sub2-ext-pg` 合计 ~116 MiB；新增无状态 `sub2-media-render` 静息 **2.7 MiB** / 硬限 1.5c & 1280m，宿主机 avail **~2,600 MiB**，到东京 RTT ~103.5 ms） | 运行 `sub2-ext`（256m / 0.75c / `GOMEMLIMIT=200MiB`）+ `sub2-ext-pg`（512m / 0.75c）+ `sub2-media-render`（`/opt/sub2-media-render/`，非 root `10001:10001`、`read_only`、`tmpfs /tmp 768m`、1.5c/1280m、`pids_limit 128`、FFmpeg 6.1.2 + `Noto Sans CJK SC`、1 并发槽 + HMAC-SHA256 防重放、零公网端口、零 DB/Redis 访问）+ `sv-mtls-edge`（96m HAProxy TLS 1.3 mTLS 边车，按 `X-Sub2-Edge-Target` 分流 `sub2-ext` / `media-render` + 受限 Daypass 单目标持久化 NAT `sub2-ext-daypass-nat.service`）；公网仅放行 `:18090` 来源东京 `54.248.123.174/32` + 双向私有 CA 客户端证书强校验 |
| **上海分发节点** | `deploy/shanghai-image-delivery`（`srv-image-124222154203`） | 4C8G 独立节点（Tailnet 专网） | 承载 Image Studio 独立分发 + 受控两阶段视频 `fetch-and-put` 国内直拉上游成片并直写上海 COS（本地域名白名单 `IMAGE_DELIVERY_FETCH_ALLOWED_HOSTS` + 公网 IP 校验 + 流式落盘限流；不触碰旧站/Daypass/Nginx 边界） |

---

## 三、Git 远程、活跃工作树与分支拓扑

2026-12-28 本地整合分支 `t3/stage2-audit-remediation-all` 从 `de6de12262` 依次整合 6A-1（`f3a0160454`）、6A-2（`6e55cef199`）、6B（`2a08c1f525`）和 6C（`766c6f7d49`）。后续独立提交收紧上海清理条件和退款钱包写入，保留默认关闭的冻结快照开关。未推送、未发布。

2026-12-28 的 Batch 6B 在 `t3/wallet-hold-components-ledger` 基于 `de6de12262` 独立开发，范围为 Core P1-07 逐笔冻结、团队主钱包隔离及退款复核。未推送，未执行生产迁移或开关变更。

### 3.1 Remotes
- 本地集成候选：[v0.2.31 合并契约](UPSTREAM_V0231_20261222.md)（`eb78a33700`，含主线程 P1/P2 停机边界加固）+ `v0.2.32`（`998890b2d8`，基线 `fork/main` `eae98320db`）。
- `origin`：`https://github.com/Wei-Shaw/sub2api.git`（已合入上游 `v0.2.30` @ `bbdd6de938` 并于 2026-12-18 发布上线，见 [v0.2.30 合并契约](UPSTREAM_V0230_20261218.md)；前序 `v0.2.29` @ `b0d9717614` 见 [v0.2.29 合并契约](UPSTREAM_V0229_20261212.md)）
- `fork`：`Turtle-Li/sub2api`（个人主 fork，生产发布唯一主干；东京 Core 线上当前运行 `b01dce1f2a` / `v0.2.32` 镜像，运行 Phase 4 WP4-1B `sub2api-green` `gateway` + `sub2api-worker`，硅谷运行 `sub2-ext:a7356b0c44-amd64` 与 `sub2-media-render:a7356b0c44-amd64`；`fork/main` 最新已推至 `075cddb7d4` 待确认发布）
- `ranxi`：`ranxi2001/Sub2API`（参考源）

### 3.2 当前活跃本地 Worktrees 与分支

2027-01-01，`main` 本地工作树完成**统一支付精简加固（小步 1 + 小步 2 合并，Gemini + Codex + Claude Opus 5.5 三方会审版）**：实现 Vault 故障隔离降级启动（不阻塞 Gateway）、Webhook 400/503 分流与策略 A 仅 DB 限频刷新、兼容 H-08 多回跳域名的完整绑定原子热更新、全下单入口 fail-closed 与退款 `NOT_SENT`、直连回环 `/internal/unified-payment-readiness` 蓝绿/Router 门禁（`runtime-guard` 与 `worker` 不动）、部署脚本 1–5 把公钥单行轮换（新增 `deploy/sub2api-unified-payment-contract.sh` 并纳入 `install-autodeploy.sh`）以及 `UnifiedPaymentBinding.vue` 轻量运行状态展示。旧历史分支 `sub2-payment-hardening-20261009` 保持原样未合并。已提交本地 `main`，未推送、未发布。

2026-12-28，`fix/frontend-ux-polish-v2` 基于 `cdc287af32` 在独立工作树实现前端导航/持久壳层（Batch 1）、灵感库零黑屏与生视频封面缓存修复（Batch 2）及全站工作台首屏零 CLS 骨架化与视觉精修（Batch 3），未提交、未推送、未上线。

2026-12-28 的 `t3/usage-logs-trim-keyset-pagination` 从 `main` 的 `de6de12262` 隔离实现 Batch 6A-1，未推送、未上线。

2026-12-28，`t3/pool-budget-dbstats` 从 `main` 的 `de6de12262` 隔离实施 Batch 6A-2（P1-12），未推送、未上线。

2026-12-28 本地分支 `t3/shanghai-safe-cancel-video-head` 基于 `de6de12262` 实现 Batch 6C（P1-22、P2-05b）。未推送、未执行生产迁移或发布。

2026-12-28：`t3/sub2-audit-remediation-all` 从本地 `main` 的 `7e2e654d23` 隔离整合审查批次 1A–5，未推送、未上线。

2026-12-27：`t3/fix-checkin-invalid_challenge-caddy-real` 从 `384151fa7e` 隔离修复签到挑战，已合并至 `main` 并推送 `fork/main`，未上线（待统一发布）。

2026-12-26：`feat/free-media-tools` 隔离分支，阶段一 `0ed20e7890`（Core、CLI 2.2.11），阶段二为本地兼容性修正及 Web 工具箱，未推送、未上线。

2026-12-25：`main` 本地工作树将数字人公开目录统一为 Pulse / Aura / Echo / Nova / Aria。前三款 ID 不变；`dh-nova`（Vidu C1）与 `dh-aria`（HeyGen D1）均仅接受一张正面人像 + 音频，默认 1080p，渠道分别默认关闭；未提交、未推送、未发布。

2026-12-25：`t3/digital-human-reliability-ingest` 为本地隔离开发，未推送、未执行生产迁移或发布。范围为数字人受理后续查、心跳接管、分段收口、东京票据中转（默认关）与上海同桶归档（S3 兼容 Copy，非缺失错误回退私有暂存读取，中继推送总预算 300s）；不调整前端、冻结边缘或生产记录。

2026-12-22：`main` 已完成[数字人三档产品矩阵与跨云调度](../features/DIGITAL_HUMAN_DISPATCH.md)（含 Web 视频工作台、无限画布、模型广场、管理端定价、CLI/Skill、`digital_human_video_jobs` 迁移与 RunningHub 国际站 V2V/I2V OpenAPI v2 真机闭环验收），合入 `main` 待生产发布；默认关闭，不改变下表生产状态。

| 分支 | 位置 | 当前 HEAD | 用途与状态 |
| --- | --- | --- | --- |
| `t3/integrate-reporting-digital-human-reliability` | 隔离 T3 工作树 `t3-bab32bad-04eb97c689bee234/sub2api-src` | `d7998a5c11` + `1138e93ff7`、`07493cb69d`、`b0f2579e42` | 团队报表、数字人活动与可靠性集成；仅本地，未推送、未部署 |
| `t3/team-reporting-reconciliation` | 隔离 T3 工作树 `sub2api-src/` | 基于 `b3b740b5c2` | 团队报表、CSV 与流水对账；未推送、未发布 |
| `t3/digital-human-activity-observability` | T3 独立 worktree `t3-f57f91d3-df3d71a8a856ad0d/sub2api-src` | 基线 `b3b740b5c2` → `a4abf5e0b3` + 本批 | 数字人活动分类与管理员算力观测；补修 A1 渠道估时、失败跳次的机器信息保留及同页记录隔离；仅本地，未推送、未部署 |
| `t3/cli-oauth-refresh-recovery` | 隔离 T3 工作树 `sub2api-src/` | 基于 `d2d0c4783c` | CLI 2.2.8 授权续期与刷新恢复，本地实现，待独立审核，未推送、未发布 |
| `t3/merge-upstream-v0231-blue-green` | 隔离工作树 `t3-50c7c4ac-b0cf8b33848f3669/sub2api-src/` | 依次双父合并 `v0.2.31`（`99e844eea9`）+ `v0.2.32`（`998890b2d8`） | 合并上游 v0.2.31（含蓝绿隔离与防丢账加固）与 v0.2.32，待推送 `fork/main` 并触发 CI/蓝绿发布。 |
| `t3/dispatch-archive-and-throttle` | 隔离 T3 工作树 `sub2api-src/` | 实现至 `b6e5950bd2` + 本台账 | 基于 `ede6296c27`，CC 可用性告警降噪、轮询降频、可逆档位归档与飞书 L2 清理；Core 已独立复核，中心二轮返修待复核及隔离 PostgreSQL 验证，未推送、未发布 |
| `t3/fix-video-gemini-batch-billing` | 隔离 T3 工作树 `sub2api-src/` | 实现至 `81cfe27a32` + 本台账 | 基于 `dd75903c9d`，修复 4K 预留、官方 Gemini Batch、CLI 视频活动记录和 CC 过载重试；待复核与隔离 PG 验证，未推送、未发布 |
| `t3/weighted-account-scheduling` | 隔离 T3 工作树 `sub2api-src/` | 已合入本地 `main` | 同优先级账号级无放回加权随机调度；已独立复核并合入本地 `main`，未推送、未发布 |
| `main` | `/Users/lijiayu/auto_work/sub2 api/sub2api-src` | 线上已发至 `c31ffbeab4` | 主工作区；已完成 2026-12-20 CLI 最低推荐版本对齐 `2.2.3`、实时 `agent_policy` + Skill revision 7 自动升级引导及同批次 `feat/model-dispatch-center` 联合东京生产发布 |
| `t3/merge-upstream-v0.2.28` | 独立 T3 工作树（`sub2api-src/`） | 已同步 `fork/main` | 上游 `v0.2.28`（`aa5d53fe81`）双父合并及 CI/竞态收口；CI `#48012879832` **6/6 全绿**，已于 2026-12-08 完成东京生产蓝绿（`sub2api-blue`）+ `sub2api-worker` 上线验收 |
| `t3/sub2api-phase4-modular-split` | 独立 T3 工作树（`sub2api-src/`） | 已同步 `fork/main` | WP4-1A/B 进程拆分与蓝绿发布适配代码（`3de4c59910`）已推送 `fork/main`、CI `#47805726520` 6/6 全绿，并已完成东京生产 **WP4-1A (`all`) → WP4-1B (`gateway + sub2api-worker`)** 切流与长稳验收 |
| `t3/ws-ingress-slot-leak-wave1` | 独立 T3 工作树（`sub2api-src/`） | 已同步 `fork/main` | Responses WebSocket 入站生命周期 Wave 1（`abc16e2d2a`）；已完成独立逐行复核与全套 `-race` 验收，并随 `5f07a14638` 于 2026-12-08 完成东京生产上线 |
| **`t3/plugin-decoupling-phase-zero`**（当前解耦主分支） | `/Users/lijiayu/.t3/worktrees/sub2 api/t3-7cd55a14-a69d82984e0d0a78/sub2api-src` | 与 `fork/main` 实时同步 | **插件化与微服务解耦主分支**（Phase 0 + 1 + 2 已合入 `fork/main`、完成硅谷部署与全 4 模块线上切流实测验收，待观察稳定后进 Phase 3 精简） |
| `t3/team-workspace-budgets` | `/Users/lijiayu/.t3/worktrees/sub2 api/t3-7719f43d-26e54c66c80a0d49/sub2api-src` | `191261e49a` | 独立功能工作树（与 `fork/main` 对齐） |
| `t3/llm-playground-design` | `/Users/lijiayu/.t3/worktrees/sub2 api/t3-a4c32193-316f28b6a70e9ed9/sub2api-src` | `33063fb31c` | Playground 设计分支 |
| `t3/canvas-ai-storyboard-director` | `/Users/lijiayu/.t3/worktrees/sub2 api/t3-canvas-ai-storyboard-cd58627762f97fa9/sub2api-src` | `33063fb31c` | 无限画布 / 分镜优化分支（**按约定解耦期不触碰 `creative_canvas`**） |

### 3.3 解耦分支 `t3/plugin-decoupling-phase-zero` 分层提交索引（按时间正序）

Batch 6C 独立基线 `de6de12262`，本批提交涵盖上海控制协议、Gateway 清理任务和视频持久化尝试键。验证入口见 §4。

独立审查整合分支依次保留 1A `6e5e3ab3c8`、1B `3526028f16`、2A `983b298580`、2B `48d6c85344`、3A `a2c9a6e878`、3B `c60aeecc2a`、4A `3031b692b7`、4B `f08bf74155`，收尾批次 Batch 5 为 `00cd01aec0`。四个 Go 模块本地编译、架构守卫、核心竞态回归、双 PostgreSQL 18 与 Redis 联调、前端关键用例及本地快速检查通过。

独立功能分支 `feat/free-media-tools` 从 `0ed20e7890` 续作，不属于插件迁出；参见 [4g 契约](PROJECT_FEATURE_TREE_AND_GUARDRAILS.md#4g-免费媒体工具箱契约)。

| 阶段 | 提交 SHA | 提交说明 | 范围与门禁状态 |
| --- | --- | --- | --- |
| **Phase 0** | `7a87b26d89` | `chore(fork): add merge governance, regen check, migration guard, and fork contract test split` | 合并治理、`make regen-check`、386 迁移守卫 ✅ |
| **Phase 0** | `7687e2a865` | `refactor(i18n): isolate fork frontend locales under fork namespace` | 上游 22 个 locale 0 diff，528 前端测试全绿 ✅ |
| **Phase 0** | `aa0faece51` | `feat(internal-api): add service HMAC auth, token introspect handler, and Caddy isolation` | `/internal/v1` HMAC、Introspect、Caddy 隔离 4/4 ✅ |
| **Phase 0** | `d1265e395d` | `refactor(forkext): extract worker, route, and payment fulfillment registries` | `internal/forkext` 三大注册表骨架 ✅ |
| **Phase 1a** | `9c36d96b9e` | `feat(ext-bridge): add Core three-state ext_bridge proxy, signed assertion, and echo routes` | Core 三态代理、46 字节签名断言、熔断与头净化 ✅ |
| **Phase 1a** | `c8ffcdace7` | `feat(sub2-ext): add standalone extension microservice runtime, PG reliability primitives, and deploy templates` | `services/sub2-ext` 底座、PG 锁/防重放/Outbox、`echo` E2E ✅ |
| **Phase 1b-1** | `2ff6250b42` | `feat(rewards-ext): add Core internal rewards APIs, three-state routing, stats merge, and RemoteCardDropSink` | Core 5 内部接口（复用 `idempotency_records` + `23505` 回放）、`RemoteCardDropSink` ✅ |
| **Phase 1b-2a** | `28424b1c2c` | `feat(sub2-ext): implement rewards and 75-card collection service with 12-table migration and Tx1/Tx2 Outbox` | 硅谷 12 表 + 75 卡藏卡 + Tx1/Tx2 零丢更新状态机 ✅ |
| **Phase 1b-2b** | `27d973003b` | `feat(rewards-ext): add 12-table bidirectional migration script and two-process fault-injection E2E` | 12 表正反向迁移脚本 + 双进程丢 200 重启重放 E2E ✅ |
| **Phase 1c-1** | `b6d6426d01` | `feat(monitor-v3-ext): add Core monitor internal sync, N3-B1 probe config guard, Redis snapshot, and three-state routing` | Core 4 同步接口、N3-B1 15 分钟停跑、M3-2 Redis 快照 ✅ |
| **Phase 1c-2** | `6fdf2f7035` | `feat(monitor-v3-ext): implement sub2-ext monitor v3, 3-table migration script, and two-process E2E` | 硅谷 `monitorv3` + 3 表迁移脚本 + 双进程全量 E2E ✅ |
| **Docs** | `5d3e753b08` | `docs(ops): add living project architecture, branch topology, and decoupling ledger` | 持续维护架构/分支总控活文档与 `AGENTS.md` 登记 ✅ |
| **Phase 2a** | `3e8ba6a5ed` | `feat(forkext): add Phase 2a shop Core three-state bridge and narrow internal APIs` | Core 17 条商城路由三态、Step-Up 前置、6+5 双向窄接口、支付/退款兼容、真实 PG 18/Redis 8.4 集成测试全绿 ✅ |
| **Phase 2b-1** | `d9a377b89d` | `feat(sub2-ext): implement standalone shop service, 004_shop schema, and workers` | 硅谷独立 `shop`/`shopaction`、4 表 + 3 私有表、AES-GCM 跨端互通密文、3 Worker 与真实 PG 18 测试全绿 ✅ |
| **Phase 2b-2** | `51def3019d` | `feat(sub2-ext): add Phase 2b-2 shop 4-table migration script and two-process E2E` | 4 表正反向迁移脚本（17/17 迁移测试）+ Echo/Rewards/Monitor V3/Shop 四套双进程 `-race` E2E 零跳过零竞争全绿 ✅ |
| **Docs** | `c8ed70d264` | `docs(ops): update architecture ledger with Phase 2 shop decoupling` | 刷新架构总控活文档 ✅ |
| **Merge Main** | `5e7202794b` | `merge(main): integrate latest main (d685072a55) into decoupling branch and align fork hooks` | 合入最新 `main`（Team Workspace / Playground / Canvas / Paid-Fallback），修补 `RemoteCardDropSink` 跳过 `TeamPrincipal`、`fork/` locale 隔离与 390 迁移基线 ✅ |
| **Frontend Fix** | `f1fd49b1fe` | `fix(frontend): update teamWorkspace test import to relocated fork locale path` | 修复 `teamWorkspace.spec.ts` 路径，前端 539/539 文件（4,898 用例）+ 四套双进程 `-race` E2E 全绿 ✅ |
| **Deploy mTLS** | `4bbbdf9e0a` | `feat(deploy): add public-IP TLS 1.3 mTLS HAProxy sidecar manifests for Tokyo <-> Silicon Valley` | 双端公网 TLS 1.3 mTLS HAProxy 边车模板与私有 CA 证书生成脚本 ✅ |
| **Ext tzdata** | `572462b249` | `fix(sub2-ext): embed tzdata in binary and Alpine runtime image for Asia/Shanghai snapshots` | `sub2-ext` 内嵌 `time/tzdata` + Alpine `tzdata`，硅谷实机部署 `/readyz` 200 OK ✅ |
| **CI Clean** | `784ac11386` | `chore(ci): clear golangci-lint, eslint warnings, and fork migration count guard` | 一次性清零 17 处 `golangci-lint`、14 处前端 ESLint 错误 + 4 警告与迁移上限（81→83） ✅ |
| **CI Shop IT** | `0f187f62ac` | `test(shop): auto-start disposable PG 18 and Redis 8.4 testcontainers when env DSN unset` | 无外置 DSN 时自动拉起一次性 PG 18 + Redis 8.4 testcontainers，消除 CI 跳过/失败 ✅ |
| **Build Fix** | `ff5fcff2b7` | `fix(build): restore wire tool go.sum entries dropped during dubias upgrade` | 恢复 `wire` `go.sum`，GitHub CI run `47494956265` **6/6 全绿**，构建验签镜像 `sub2api:auto-20261205-000337-ff5fcff2` 上线东京 ✅ |
| **Bridge Tuning** | `07a69c3442` | `perf(deploy): pin IPv4 upstream, probe internal API health, and bound HAProxy threads/maxconn` | HAProxy `nbthread 1` / `maxconn 256` / `mem_limit 96m` + IPv4 固定上游 ✅ |
| **Prod Cutover** | `4f4bf864a0` | `docs(ops): record 4-module production cutover and sync mTLS bridge route.map templates` | 同步 `option http-server-close` + `route.map` 热重载模板，登记全 4 模块线上切流验收；双端（东京 `sub2api:auto-20261205-024808-4f4bf864` + 硅谷 `sub2-ext:4f4bf864a0-amd64` 含 `005_card_drop_seen.sql`）均已上线 ✅ |
| **Release Playbook** | `887be14149` | `docs(ops): add microservice ownership routing and dual-host release SOP to AGENTS.md and architecture guide` | 在 `AGENTS.md` 与本文档 §6 补齐新对话防踩坑路由表（`shop`/`rewards`/`monitor-v3` 归属硅谷 `sub2-ext`）与东京/硅谷双端发布 SOP ✅ |
| **Phase 3 WP3-1** | `2a46c70a9a` | `refactor(monitor-v3): remove retired Core local monitor-v3 implementation (Phase 3 WP3-1)` | 移除 Core 旧本地 3 表 CRUD / 状态页 / 故障页 / 广场实时计算代码（净减 3,941 行），保留探针执行器、4 个同步接口与 Redis 快照消费 ✅ |
| **Phase 3 WP3-2** | `a4248a1f15` | `refactor(rewards): remove retired Core local rewards and card-collection implementation (Phase 3 WP3-2)` | 移除 Core 旧本地签到/农场/转盘/小游戏与 `CardCollectionService`（含 `StagePreInfra` Worker，净减 6,646 行），保留 Core 账本 3 路由、6 内部接口、`RemoteCardDropSink` 与 `ExtRewardsPolicy` ✅ |
| **Phase 3 WP3-3** | `9dbcf595fd` | `refactor(shop): remove retired Core local shop implementation, notification worker, and 4 ent schemas (Phase 3 WP3-3)` | 移除 4 个 `shop_*` Ent Schema、`ShopNotificationService` 后台 Worker、`internal/shopaction/` 及旧本地商城实现（净减 30,916 行），保留 6 内部接口、5 回调、17 代理路由、Step-Up 与 Core 支付下单桥接 ✅ |
| **Phase 3 Docs** | `02c02167cd` | `docs(ops): record Phase 3 Core slimming completion (-41.5k lines) in ledger and AGENTS.md` | 刷新架构总控活文档与 `AGENTS.md`；Phase 3 累计净精简 41,503 行，4 套双进程 `-race` E2E + `make regen-check` + `golangci-lint` + 迁移守卫全绿 ✅ |
| **Phase 4 WP4-1 Core** | `59772b2002` | `feat(phase4): split process modes (all/gateway/worker) with safe multi-process cleanup and graceful WS drain (WP4-1)` | 三进程模式（`all`/`gateway`/`worker`）、窄 Worker 装配与回环探针、多进程安全 Redis 并发槽/UMQ Lua 清理、WS/Live 优雅排空与计费闭环 ✅ |
| **Phase 4 WP4-1 Deploy** | `4f1d8bf8cc` | `feat(deploy): adapt blue-green release, runtime-guard, and standalone worker sync for Phase 4 WP4-1` | 蓝绿发布 `SUB2API_RELEASE_PROCESS_MODE` 受控切槽与健康 Worker 前置门禁、单副本 `sub2api-worker-release.sh`（自动回滚）、Router/Direct 切流后联动与 `runtime-guard` 同角色降级保护 ✅ |
| **Phase 4 WP4-1 Fix** | `02efc30667` | `fix(phase4): forward Gin WriteHeaderNow in WS capture writer and clear golangci-lint v2.14.0 issues` | 修复 `wsNetConnCaptureWriter` 转发 Gin `WriteHeaderNow()`/`Flush()`（全仓 `internal/handler` + `internal/service` 单测 100% PASS），清零 6 处 `golangci-lint v2.14.0` 静态检查告警（0 issues） ✅ |
| **Phase 4 WP4-1 IT** | `3de4c59910` | `test(umq): migrate stale-index integration test to atomic reconcileLockScript` | 迁移 UMQ 集成测试至 `reconcileLockScript`；GitHub CI run `#47805726520` **6/6 全绿**；构建验签镜像 `sub2api:auto-20261207-032526-3de4c599`（Deploy run `#47809096931`），于 2026-12-07 完成东京生产 **WP4-1A (`all`) → WP4-1B (`gateway` + `sub2api-worker`)** 全链路切流 ✅ |
| **Phase 4 WP4-1 Docs** | `e6f79bb25c` | `docs(ops): record Phase 4 WP4-1A/1B Tokyo production cutover and 1.5h soak verification` | 登记 WP4-1A/1B 生产上线台账、Redis 永久 TTL 契约预置、宿主机脚本升级与 1.5h 稳态巡检证据，已随本批整合合入 `fork/main` ✅ |
| **WS Ingress Wave 1** | `abc16e2d2a` | `fix(openai-ws): eliminate ingress 15m slot leaks and CLOSE-WAIT hangs (Wave 1)` | 连接级唯一常驻 Reader + 硬关/join、上游 Pool 三原语拆分、`ctx_pool` 轮级有界截止（0ms/750ms/3s/5s）与唯一 `AfterTurn` 结算、守卫修补与 14 项新增 `-race` 回归；已随 `5f07a14638` 上线东京生产 ✅ |
| **Team Seat Subs** | `0513f7009a` | `feat(team): add enterprise per-seat subscriptions, TM- redeem codes, creation billing plans, and global group rate factor` | 企业按席位包月团队订阅、`TM-` 兑换码、建团计费策略与团队全局分组倍率（独立迁移 `fork_202612070200_team_seat_subscriptions.sql`，零 Ent 改动，`team_seat_subscription_enabled` 门控）；已随 `5f07a14638` 上线东京生产 ✅ |
| **Upstream v0.2.28** | `8189e678dc` | `merge(upstream): integrate v0.2.28 (aa5d53fe81) preserving Wave 1, Team seats, payment fences and opt-in defaults` | 双审裁决解决 80 冲突与 Top 10 雷区；完整接入 Ollama Cloud、Composite 候选池（opt-in）、零拷贝/流式 hash、SSE panic、Antigravity 429、`(accountID, proxyID)` 熔断键、MiniMax M4、API Key 防枚举、动态 WS 阈值与 Team-aware 排队（opt-in）及 gzip/zstd（opt-in）；剔除 `#9256` Bridge 丢父链 Bug，严守 Wave 1 I1–I7、本地取消支付红线与固定出口 ✅ |
| **WS & CI Hardening** | `07ec32a929`..`5f07a14638` | `fix(ws,ci,attachment_gateway): preserve Close ACK handshake, isolate upstream write from peer FIN, check detached deadline, and clear CI lint/integration checks` | 修复 3 处真实生产竞态（下行写出 `writeContext` 保护 Close ACK 握手、上游 `beginSend` 后写入隔离对端 FIN 竞态、`attachment_gateway` 独立计时器壁钟截止兜底）+ 清零 17 项 `golangci-lint` 与集成测试隔离；CI `#48012879832` **6/6 全绿**；Deploy `#48052708318` 验签镜像 `sub2api:auto-20261208-035024-5f07a146`（`d0eb0626d3c2`）上线东京 `sub2api-blue` ✅ |
| **Main Rollup + Sticky Fix** | `8b3f12f7f5`..`18123ad9cf` | `merge(main): team optional slug + creative-canvas AI director models + main-only release rule + fast post-turn sticky bind fix` | 整合本地 `main` 全部已提交任务（团队可选 slug 含 `fork_202612081500_team_optional_slug.sql`、创意画布 AI 导演模型管理与分层选择器），固化“禁止开发分支直发线上、仅允许 `main` 发布”铁律，并根治客户端收到终态帧极快关闭时跳过 `BindResponseAccount` 的生产竞态；CI `#48060454824` **6/6 全绿**；Deploy `#48064113062` 验签镜像 `sub2api:auto-20261208-045820-18123ad9`（`63671241c4f9`）完成东京 `sub2api-green`（`v0.2.28`）+ `sub2api-worker` 上线（双 `route.map` 同步 `green 100`、公网与跨海探活全 200、7/7 任务 `running`、0 `ERROR`） ✅ |
| **Unified TTS + Virtual Bundles** | `cd56726ad1`..`b2a94b6905` | `feat(tts,bundles): unify multi-platform audio speech / custom voices and add hierarchical virtual bundle groups with compact key picker` | 整合多平台统一 TTS 与多租户自定义音色（`fork_202612082115_user_custom_voices.sql` + `25ec62d120` 收口）以及分层虚拟集合分组（`fork_202612082030` / `2031`、4 套默认模板、可编辑客户端 `/v1/models` 过滤规则、Route Explain、三元解耦热路径，并将聚合分组与彩色能力徽章原生融入个人/团队分组选择器、移除多余卡片与裁剪开关）；CI `#48114343235` **6/6 全绿**；Deploy `#48118504217` 验签镜像 `sub2api:auto-20261208-093209-b2a94b69`（`0ded24922b7a`）完成东京 `sub2api-green`（`gateway`）+ `sub2api-worker` 蓝绿上线（双 `route.map` 同步 `green 100`、公网与跨海探活全 200、7/7 任务 `running`、0 `ERROR`）；线上已开启 `virtual_bundle_groups_enabled=true` 并以管理员专属测试态（`is_exclusive=true`，仅授权 `user_id=1`）发布 3 个简洁命名的聚合分组（`#52 视频创作`、`#53 多模态媒体`、`#54 全能对话`） ✅ |
| **Creative Canvas V4 + Media Render** | `ba153f780c`..`f9a871bf0e` | `feat(creative-canvas): add latest-2-gen director defaults, M1 batch render, M2 Audio Studio TTS, and M3 decoupled remote FFmpeg assembly export` | 无限画布 V4 全套上线：AI 导演收口为各家族最新两代且 GPT 置顶默认、M1 真·一键全部生成（可暂停/续跑/重试失败）、M2 Audio Studio（零 Key TTS + 旁白绑定 + 6 首内置情绪 BGM + 上传音轨 + `BGMProviderRegistry` AI BGM 扩展槽，迁移 `fork_202612091200_canvas_audio_assets.sql`）、M3 轻合成导出 + 导演整片配方预填 + 顶栏瘦身（迁移 `fork_202612091500_canvas_export.sql`、`canvas_export_jobs` / `canvas_overlay_assets`）及 `cmd/media-render` 独立 FFmpeg 渲染服务；CI `#48375464142` **6/6 全绿**；Deploy `#48382772301` 验签镜像 `sub2api:auto-20261209-111603-f9a871bf`（`bfd2a74dc989`）上线东京 `sub2api-blue`（`gateway`）+ `sub2api-worker`（开启 `gateway.canvas_export.mode=remote`，指向 `http://172.20.0.250:18092`）；硅谷上线 `sub2-media-render:f9a871bf0e-amd64` 复用现有 `:18090` TLS 1.3 mTLS，跨海实测竖屏裁切+旁白+BGM 闪避+`Noto Sans CJK SC` 中文字幕+透明 Logo+1.5s 片尾卡 **3.16s** 出片 `205 KB` MP4、静息内存 `2.7 MiB` ✅ |
| **ModelTrace LM Detector Alerts** | `8b82116b01` | `fix(modeltrace): enable LM Detector alerts, consecutive failure notifications, and allowlisted SSE error codes` | 打通 LM Detector 81 模型参考库 `mismatch` 判定与飞书告警/可选暂停，新增连续 2 轮探测失败或未校准疑似降质（`partial` 漂移）的只提醒不暂停飞书告警（含冷却去重与升级即报），白名单透出 SSE 标准错误码（如 `server_is_overloaded`）并修复历史弹窗 `rec.error` 遮蔽通知标签问题；零迁移；CI `#48595186102` **6/6 全绿**；Deploy `#48600100141` 验签镜像 `sub2api:auto-20261210-090802-8b82116b`（`4d96186c559a`，首次切槽遇 `runtime-guard` 维护锁后经官方 `--prebuilt` 补切成功）完成东京 `sub2api-green`（`gateway`）+ `sub2api-worker` 上线（双 `route.map` 同步 `green 100`、公网与跨海探活全 200、Worker 7/7 任务 `running`、双进程 0 `ERROR`） ✅ |
| **Model Status UX & Homepage Nav** | `cf49939260` | `feat(monitor-v3,home): refine public model status scoring, 24h fallback, idle-healthy strip, and same-tab homepage links` | 公共分组状态卡片改用高门槛抗抖动评分（`≥50%` 且 `≥3` 错标黄、`≥95%` 且 `≥3` 错标红、取消 TTFT 标黄、排除 `invalid_request`）、采集新鲜时无异常空闲格展示绿格 `operational`（`source="none"` 不伪造样本）、180 分钟不足 20 条自动回退近 24 小时真实统计（`window_minutes=1440`），移除“样本不足/暂无近期数据”露出，修复 Core 快照白名单遗漏 `"observed"`，同步发布官网静态首页不可变资源 `turtleroute-status-20261211-v13` 并取消官网首页 8 处站内链接 `target="_blank"` 改为当前页跳转；零迁移；**已随 `a7356b0c44` 完成三端联动上线（东京 Core `sub2api-blue` + 硅谷 `sub2-ext:a7356b0c44-amd64` + 官网静态首页 `v13` 全 `200`）** ✅ |
| **Mythic Cutscene + Sub2 Creative CLI + Canvas V4 AI BGM** | `80fcd03511`..`a7356b0c44` | `feat(canvas,bgm,cli): integrate Kie.ai Suno AI BGM, unified pricing, auto-tag spare pool, anti-conflict audio, Sub2 CLI, and mythic cutscene reliability` | 合并发布三项主干更新：① 藏卡神话过场动画播放、预加载与浏览器格式适配加固（`80fcd03511`）；② Sub2 Creative CLI 全套 OAuth PKCE/幂等/配音/声纹名额观测与 `media:audio:bgm` / `sub2 bgm` / `sub2 canvas export --wait --out final.mp4` 一步成片；③ 无限画布 V4 AI BGM（Kie.ai Suno V6 + 14 中文场景标签与自动归类 + 统一单曲价与静默备胎池 + 30 天过期删库删 COS 对象 + 默认 `0:00` 原生起播与 `qsin` 结尾渐弱 + 手动波形精调/换气低谷吸附 + Seedance 原声防冲突默认静音三态控制 + 最终成片交付卡）及渲染端 HMAC `/analyze-audio`。新增迁移 `fork_202612100035` / `100105` / `100230` / `110030` / `110040`（全部已在生产库自动生效）；CI `#48828404145` **6/6 全绿**；Deploy `#48833066756` **3/3 全绿**，验签镜像 `sub2api:auto-20261211-091514-a7356b0c`（`2f5a25c87db2`）上线东京 `sub2api-blue`（`gateway`）+ `sub2api-worker`（双 `route.map` 同步 `green 0`、7/7 任务 `running`、0 `ERROR`），同步上线硅谷 `sub2-ext:a7356b0c44-amd64`（跨海 `/readyz` 200）与 `sub2-media-render:a7356b0c44-amd64`（跨海 `/healthz` 200、`/analyze-audio` HMAC 校验生效） ✅ |
| **Upstream v0.2.29 + LM Detector 84-Model Bank** | `906696ddde`..`4be72b0c39` | `Merge tag 'v0.2.29' + chore(modeltrace): update LM Detector reference bank to dubias dbd87fdc (84 models, incl. gpt-6.3-astra)` | 合并上游 `v0.2.29`（`b0d9717614`：GPT-6.3 Astra 全链路支持与 Codex v0.177.3 元数据、API Key 自定义中转档位计费开关与 CPR Fast 兼容、OAuth 自动用卡 5h/7d 分窗口触发、Go 1.27.5、Compact fallback 持久推理上限与 `configuration_update` 校验加固，见 [UPSTREAM_V0229_20261212.md](UPSTREAM_V0229_20261212.md)），同步将内嵌 LM Detector 参考库升级至 `Ikaleio/dubias@dbd87fdc57`（84 模型，新增 `gpt-6.3-astra`、`qwen4-35b-a3b`、`muse-ember-1.1`，保持 `sdk/go v0.2.2` 且通过上游 conformance 14/11/49/13 校验）；零迁移；CI `#48989118874` **6/6 全绿**；Deploy `#48991259784` **3/3 全绿**，验签镜像 `sub2api:auto-20261212-073055-4be72b0c`（`3e8324a51688`）上线东京 `sub2api-green`（`gateway`）+ `sub2api-worker`（双 `route.map` 同步 `green 100`、公网与跨海探活全 200、Worker 7/7 任务 `running`、双进程 0 `ERROR`），并已将线上活跃监控账号 `#222` / `#249` 的 ModelTrace 待测模型切换为 `gpt-6.3-astra` ✅ |
| **Seedance 6-Model Family + Linear Per-Second Pricing + UI Redesign** | `d7969d0561`..`932762cc71` | `feat(video-studio): expand Seedance family to 6 models with linear per-second pricing, dynamic routing, brand-first picker, and soft charcoal UI` | 扩充 Seedance 家族至 6 款模型（`seedance-2.5`、`seedance-2.5-portrait` 更名「真人人脸免审」、`seedance-2.5-flash`、`seedance-2.0`、`seedance-2.0-fast`、`seedance-2.0-mini`，零冲突隔离单模型 HiAPI 组），用户侧解耦为纯按秒线性计费（后台按分辨率自由配每秒价、提供约 80% 加价参考与实时毛利/下架预警），内部融合单一权威动态目录同步器（5 分钟巡检 + 503 即时冷却与主动刷新 + `group_ratio` + `"0 视频"` 动态限流 + 上下架/调价结构化告警）；一并合入软炭黑用户工作台 UI 改版（`349e524241`）、品牌双栏视频选择器（`97c58a5dc6`）与 `fork/main` CLI v1.2.4 / `FAILED` 回执修复。新增迁移 `fork_202612160110_cc_seedance_family.sql`；CI `#49610164222` **6/6 全绿**；Deploy `#49614386421` 构建验签镜像 `sub2api:auto-20261215-103051-932762cc`（`51d76989cb56`，清理 60 个旧未引用 `sub2api:auto-*` 释放至 40G 后经官方 `--prebuilt` 切槽成功）上线东京 `sub2api-blue`（`gateway`）+ `sub2api-worker`（双 `route.map` 同步 `green 0`、公网 `/health` & `/api/v1/ext-echo/public` & 跨海 `/readyz` 全 200、Worker 7/7 `running`、动态目录同步已成功拉通 `api.meaicc.com/api/pricing` 且 0 `ERROR`） ✅ |
| **CLI v2.0.0 Linux Device Flow + Studio Header + Frozen Hold Diagnostics + Seedance Step Pricing + WS 1013 Fix** | `bcaaaba3cb`..`3eb39fd29c` | `feat(cli): implement CLI v2.0.0 with Linux RFC 8628 device flow, two-phase agent login, and doctor diagnostics (+ main rollup & WS 1013 fix)` | 整合上线 `main` 批次：① 前端 Studio 顶栏重设计与暗色壳/修复 `/teams` 404（`bcaaaba3cb`）；② 管理端冻结余额诊断与安全原子释放（`034c1e94e4`）；③ Seedance 2.0 按次基础+步进计费配置（`231ea19b04`）；④ Sub2 Creative CLI v2.0.0 全套（RFC 8628 Linux Device Flow、10 位无歧义防钓鱼短码、`--preset read\|create\|full`、`sub2 login --device --no-wait/--complete` 两阶段 Agent 登录、`sub2 doctor --check-storage`、`0600` 凭据与跨进程文件锁、纯静态 Linux 二进制与 BusyBox/curl/wget `install.sh`，迁移 `fork_202612161645_cli_oauth_device_authorizations.sql`，提交 `881b66d6e0`）；⑤ 清理 5 处 `golangci-lint` 告警（`aab6e800df`）与修复 OpenAI WS 下行写中途收到 `ErrOpenAIWSIngressLeaseLost`/`SessionPreempted` 时 `writeContext` 立即中断吞掉 `1013` Close 帧的竞态（`3eb39fd29c`，本地 `GOMAXPROCS=2` 300/300 全绿）。CI `#49847756236` **6/6 全绿**；Deploy `#49852793807` 构建验签镜像 `sub2api:auto-20261216-090447-3eb39fd2`（`2b02da1acd59`，经官方 `--prebuilt` 补切成功）上线东京 `sub2api-green`（`gateway`）+ `sub2api-worker`（双 `route.map` 同步 `green 100`、`/health` & `/api/v1/ext-echo/public` & `/oauth/cli/device` & 跨海 `/readyz` 全 200）；并在上海腾讯云 2C2G（`srv-tencent-shanghai-2c2g`）完成真实一键安装、无 `HOME`/`doctor`、Device Flow 授权换票、Gemini TTS（`6s`）、GPT Image（`34s`）、Gemini 生图（`292s`）、Muse 生视频（`93s`）、精准账务核对（`1.015376 CNY`）与 `sub2 logout` 吊销实测验收 ✅ |
| **CLI One-Click Device Consent + CC Kling 4.5 + WorkBuddy Kling Retirement + CC Long-Hang Auto-Refund Hardening** | `809f51d6af`..`b636cbb6e0` | `feat(video-studio): integrate Kling 4.5 via CC API, retire WorkBuddy Kling new submits, and harden CC long-hang refunds (+ CLI one-click consent UI)` | 合并上线 `main` 两项更新：① CLI 设备授权页简化为一键授权体验并省略零值 JSON 时间戳（`809f51d6af`）；② 经 CC API 全线接入可灵 4.5 两款模型（`kling-4.5` 纯按秒 4–45s、`kling-4.5-ref` 多图参考 4–45s 起步价+缓坡读秒，对应 4 个上游 SKU `cc-kling-4.5-480`/`-t-480`/`-1080`/`-t-1080`、约 80% 默认毛利推荐价与后台按分辨率配置/一键填入），下线 WorkBuddy 可灵（`kling-video-v3`）新任务提交同时完整保留历史任务查询/下载/退款能力（线上 `workbuddy_video_kling_enabled: false` 已确认），并加固 CC 上游长卡单（如 180 分钟自动退款场景）防误判防重复扣费机制（已提交任务绝不换渠道/模型兜底、12h 轮询窗口、终态 `FAILURE`/`TIMEOUT`/`TIMED_OUT`/`CANCELLED`/`CANCELED`/`EXPIRED` 冲突核验后自动解冻退款）；同步修复 CLI 视频时长/参考图校验与技能文档一致性。新增迁移 `fork_202612171430_cc_kling45.sql`；CI `#50011672784` **6/6 全绿**；Deploy `#50015315726` **3/3 全绿**，验签镜像 `sub2api:auto-20261217-010238-b636cbb6`（`e00e30c72fb0`）上线东京 `sub2api-blue`（`gateway`）+ `sub2api-worker`（双 `route.map` 同步 `green 0`、公网 `/health` & `/api/v1/ext-echo/public` & `/oauth/cli/device` & 跨海 `/readyz` 全 200、Worker 7/7 `running`、CC 动态目录同步拉通 `api.meaicc.com/api/pricing` 并完整识别可灵 4.5 4 SKU、双进程 0 `ERROR`） ✅ |
| **账号调度权重** | `git log -1 --diff-filter=A -- backend/internal/service/account_scheduling_weight.go` | `feat(accounts): weight new-session scheduling within priority tiers` | [调度契约与本地验证](../features/ACCOUNT_SCHEDULING_WEIGHT.md)，无迁移 |

| **TTAI CLI Rebrand + CLI Team Billing & Media Activity + Team Voice Quota + Usage Feed Redesign** | `45c22bda26`..`60fb911e44` | `feat(cli,team,usage): TTAI CLI rebrand, CLI team billing & media activity, team voice quota sharing, CDN asset hashing, and user usage/wallet redesign` | 合并上线 `fork/main` 批次：① CLI 全面去 `sub2` 品牌化更名为 `TTAI` 并保留静默兼容（`45c22bda26`，Dockerfile 五端交叉编译 `ttai`）；② 单团队约束与 CLI 默认优先团队扣费/回退个人开关、按月分区 `media_activity_logs` + 小时聚合与配置 `meta` 观测底座、静态品牌/展示媒体迁入 Vite Hash 与顶栏 CLI 入口、团队硬配额越权封堵与 CLI 同步限流、团队声纹配额申请审批全员共享与上游 DashScope 1000 槽位强制同步清理/Reaper 追删（`8baf88a038`）；③ 全链路「团队钱包 / 个人钱包」只读关联与筛选（API Key / 用量分析 / 用量明细 / CLI 活动）、新版用量明细补齐 13 项旧版特效 + 分项计价展开 + 固定轨道对齐、CLI 创作记录图标与 `meta` 胶囊双轨对齐（`3593c8c941`）；④ 补齐 `api_contract_test` / `embed_test` / `cli_m3_integration_test` 断言与 `errcheck`/`gofmt`（`60fb911e44`）。新增迁移 `fork_202612171920` / `1935` / `2115` / `2130`；CI `#50102507862` **6/6 全绿**；Deploy `#50107741044` 验签镜像 `sub2api:auto-20261217-090417-60fb911e`（`cdd8ce30dadf`，50%→100% 遇瞬时 `active_swap` 暂停后经官方 `--recover-release-router finish` 补切成功）上线东京 `sub2api-green`（`gateway`）+ `sub2api-worker`（双 `route.map` 同步 `green 100`、公网 SPA 6 项主资源 & `/health` & `/api/v1/ext-echo/public` & `/cli/manifest.json` & `/oauth/cli/device` & 跨海 `/readyz` 全 200、Worker 7/7 `running`、双进程 0 业务 `ERROR`） ✅ |
| **CLI v2.2.1 + Isolated Public Model Catalog & Model Status Redesign** | `6ecbae3604`..`72ee33730d` | `feat(cli,catalog,status): CLI v2.2.1 latest model recommendations + isolated public model catalog (/api/v1/catalog) + unified model status page` | 合并上线 `fork/main` 两项主干更新：① CLI v2.2.1 推荐最新模型、统一 `full` 删除预设与 `no-store` 能力指引（`6ecbae3604`）；② Core 内建独立公开模型广场隔离层 `GET /api/v1/catalog` 与 `frontend/src/features/model-catalog/`（纯公开标准价、对话/生图/生视频含时长试算器/TTS 含声纹克隆/BGM 含备胎池折扣五能力平权一级 Tab、中性克制筛选风格、彻底剔除聚合分组与 `channel_id`、纯查价无冗余按钮、上游原广场文件 0 diff），同步重构 `/status` 模型状态页（与模型广场共用软炭黑壳及双页胶囊顶栏、顶部健康总览条、厂商/状态筛选与异常置顶、底部固定单行限额倒计时不撑高卡片，完整保留 189 项既有测试契约与管理员内联配置）。零迁移；CI `#50159529776` **6/6 全绿**；Deploy `#50163887259` 构建验签镜像 `sub2api:auto-20261217-134514-72ee3373`（`963d2eed609c`，遇 `docker load` 后瞬时 `memory_psi` `1.45%` 拒止后待归零 `0.00%` 经官方 `--prebuilt` 补切成功）上线东京 `sub2api-blue`（`gateway`）+ `sub2api-worker`（双 `route.map` 同步 `green 0`、公网 `/health` & `/api/v1/ext-echo/public` & `/api/v1/model-status` & `/cli/manifest.json`（`2.2.1`）& `/model-plaza` & `/status` & 跨海 `/readyz` 全 200；`/api/v1/catalog` 实测返回 24 对话 / 19 生图 / 15 生视频 / 4 TTS+声纹克隆 / 2 BGM+6 预设且零 `channel_id` / `composite` 泄露；Worker 7/7 `running`、双进程 0 `ERROR`） ✅ |
| **Seedance/CC Video P1 + Shanghai Direct Fetch + 5-Provider Ops Alerts + Muse Video 2 + Team Unified Keys + TTAPI Brand & CLI v2.2.2** | `370ef6fbf0`..`bff8dd098a` | `feat(video,muse,team,brand,cli): Shanghai controlled fetch-and-put, unified 5-provider video Ops alerts & UX, admin/studio UI, Muse Video 2 4-30s, unified team keys/concurrency, catalog split, and TTAPI CLI v2.2.2` | 联合发布 `main` 批次：① **Seedance/CC 视频 P1**（`10143f291d`..`fd5295f744`）：上海中转机 `srv-image-124222154203` 升级两阶段受控 `fetch-and-put`（二进制 SHA-256 `dc00ff367467...`，白名单 `IMAGE_DELIVERY_FETCH_ALLOWED_HOSTS=plcdn.meaicc.com,.meaicc.com,.r2.cloudflarestorage.com`、公网 IP/重定向 SSRF 校验、300 MB 流式落盘、防覆盖对账与孤儿回收），东京 Core 蓝绿脚本透传并全量开启 `BATCH_IMAGE_SHANGHAI_VIDEO_FETCH_ENABLED=true` / `CANARY_USER_ID=0`（安全硬错禁止回退、非白名单主机自动降级并告警），全 5 视频通道（CC/GoodPut/WorkBuddy/HiAPI/Muse）统一接入邮件+飞书持久化告警及去重消警与全链路脱敏中文错误提示，管理端冻结面板暴露 `delivery_phase`/`failure_code`/`重新归档`/`confirm_unrecoverable` 高危确认，Web Studio 完整支持 `delivery_delayed`/`archiving` 展示与 300 MB 下载上限；② **Muse Video 2 增强**（`370ef6fbf0`：4–30s 时长、6 比例、`video_mode`、按次/按秒计费）；③ **模型目录按能力拆分**（`dacf594526`）；④ **团队统一 API Key 钱包路由与并发模型**（`9c9d42d424`：`personal`/`team`/`team_then_personal` 热切换、50 并发池与成员有效并发、`/admin/teams` 与 `/keys` 改版）；⑤ **TTAPI 品牌统一与 CLI `v2.2.2`**（`16a55d7e41`：CLI 更名 `ttapi` 并保留 `ttai-*` 旧名无缝下载升级；`deploy/aws-candidate/Caddyfile` 含 `ttapi.cloud` 改动，本次发布保持 `deploy_caddy=false` 未覆盖线上 Caddy）；⑥ **CI 与集成测试收口**（`5469837045`、`bff8dd098a`：修复纯个人 Key 零拷贝透传与 `repository/team_auth.go` 外层 `rows` 未提前关闭导致的事务单连接 `pq: unexpected Parse response 'C'`）。新增迁移 `fork_202612181500_video_incidents_and_health.sql`、`fork_202612181700_unified_team_keys_and_concurrency.sql`；CI `#50276495410` **6/6 全绿**；Deploy `#50280411917` 主发布 `build-and-deploy` 一次通过（非阻断 `standby-candidate` 因 `upload-artifact@v7` 未回传 `INPUT_ARTIFACT` 待后续修 workflow），验签镜像 `sub2api:auto-20261218-030115-bff8dd09`（`e5bb8cbb948d` / `v0.2.30`）上线东京 `sub2api-blue`（`gateway`）+ `sub2api-worker`（双容器均已注入 `BATCH_IMAGE_SHANGHAI_VIDEO_FETCH_ENABLED=true` / `CANARY_USER_ID=0`、`sub2api-worker` 容器内直连上海 `/health` 返回 `204`、公网 `/health` & `/api/v1/ext-echo/public` & `/cli/manifest.json`（`2.2.2` / 5 平台）& `/cli/download/{ttai,ttapi}-darwin-arm64` & 跨海 `/readyz` 全 200、Worker 9 任务运行、双进程 0 `ERROR`） ✅ |
| **ModelTrace Severe Auto-Pause/Recovery + Default Next UI & Auth Shell + Usage Cost-Tag Wallet Badges + Muse Catalog & Media Activity** | `b7792872d9`..`e963d539a9` | `feat(modeltrace,ui,usage,catalog,keys): account-named alerts with severe auto-pause/cooldown recovery, default next UI & auth shell, compact 团/个 cost-tags, Muse pricing, media activity & in-place key wallet switching` | 联合发布 `main` 批次：① **ModelTrace 监控与自动恢复升级**（`b28d9fe601`、`e963d539a9`）：全部飞书告警携带脱敏账号名称与 ID（`账号：<name>（ID：<id>）`），分级区分同代相邻小版本漂移（`minor`，如 `6.3-astra → 6.2-astra`，仅提醒不暂停）与跨代/跨系严重偏移（`severe`，如 `6.3-astra → 5.6-luna`），严重偏移在开启 `pause_on_mismatch` 时同时暂停账号调度（`schedulable=false`）与常规指纹监控（写入 `accounts.extra.modeltrace.auto_pause`），到达 `auto_recovery_cooldown_hours`（默认 24h，可选 24/36/48h，范围 1–168h，受 `auto_recover_paused_account` 门控）后自动执行单次复检，正常则自动放开调度、恢复监控并飞书通知，人工放开自动清标；② **默认新版首页与新版登录壳**（`b28d9fe601`）：`DEFAULT_USER_UI_VERSION` 切换为 `'next'`，移除 `AuthLayout.vue` 旧版登录壳与切回开关；③ **用量明细费用旁钱包微标与管理端按钱包筛选**（`b28d9fe601`、`f1a1cbd1b8`）：`WalletScopeBadge` 图标化并新增 `variant="cost-tag"`（`团`/`个`，EN `T`/`P`），将微标安放在管理端 `UsageTable` 费用列和用户端 `UserUsageActivityFeed` 费用行旁，不挤压用户名与 API Key 轨道，完整团队名收进悬停/展开明细，同时为 `/admin/usage` 补齐 `wallet_scope` 筛选与缓存隔离；④ **并入同批次主干改进**：Muse 模型广场按秒/按次精准标价（`b7792872d9`）、CLI/媒体 Tab 排序与视频型号/规格回填（`8ef9f52c44`）、API Key 钱包就地切换与团队策略明确报错（`638cbb373b`）。零迁移、`deploy_caddy=false`；CI `#50461539039` **15/15 全绿**；Deploy `#50462233538` `build-and-deploy` 一次通过，验签镜像 `sub2api:auto-20261219-000015-e963d539`（`63ed121a4c46` / `v0.2.30`）上线东京 `sub2api-green`（`gateway`）+ `sub2api-worker`（双 `route.map` 同步 `green 100`、公网 `/health` & `/api/v1/ext-echo/public` & 上海跨海 `/readyz` 全 200、Worker 9 任务运行且连续 5 次健康探针 `ExitCode=0`、双进程 0 业务 `ERROR`） ✅ |
| **CLI Team Billing Context + Unified 6-Quote Precheck + Friendly Errors + CLI v2.2.3 & Skill Rev 6** | `7d504d2a7f`..`bbc7123852` | `feat(cli,team): expose privacy-safe team billing context, unify CLI quote funding & friendly errors, and release CLI v2.2.3` | 生产发布 `main` 批次：① **隐私安全团队扣费上下文**：`/cli/v1/me` 新增 `team_role` 与 `billing_context`（`payer`、`personal_balance_required`、`team_wallet_eligible`、`team_wallet_status`、`member_budget`、`note`），按团队钱包实际余额扣减在途占用仅输出粗粒度状态（`available`/`empty`/`not_eligible`/`unknown`）及本人个人限额，绝不向普通成员泄露团队具体金额或团队总限额；② **统一 6 项 CLI `quote` 预检与分角色友好中文报错**：抽离 `EvaluateCLIBilling` 复用于生图/生视频/TTS/声纹克隆/BGM/AI 导演 6 个 `quote` 端点（均返回 `200` + `billing.sufficient`/`insufficient_code`/`insufficient_reason`/`message`，正式提交仍严格返回 `402`/`403` 拦截），修复 BGM `quote` 遗漏团队钱包检查与误报 `user_balance: 0`、AI 导演 `quote` 未校验资助及各场景区分管理员/普通成员中文提示；③ **CLI `v2.2.3` 客户端 Bug 修复与 Skill Revision 6**：修复 `parseAPIError` 吞嵌套 `error.message`、`writeError` 重复 `HTTP xxx [CODE]:` 前缀、视频自动预估失败仍提交/双层包装、`BillingReview` 分支漏 `url.PathUnescape` 及 `bgm`/`director` 未拦截 `--dry-run --out` 冲突，同步更新实时 `agent_policy` 与内嵌/静态 Skill Revision 6（`88f3b59d0166`），五端二进制升级至 `v2.2.3`。零迁移、`deploy_caddy=false`；CI `#50528318802` **15/15 全绿**；Deploy `#50529019704` 构建验签镜像 `sub2api:auto-20261219-112535-bbc71238`（`d5467bd2ec4c` / `v0.2.30`，`before-switch` 遇 `docker load` 后瞬时 `active_swap` 拒止，复查宿主机 `mem_available=1040 MiB` / `PSI=0.0%` / `swap=0.0` 后按 SOP §6.4 经官方 `--prebuilt` 切槽成功）上线东京 `sub2api-green`（`gateway`）+ `sub2api-worker`（双 `route.map` 同步 `green 100`、公网 `/health` & `/api/v1/ext-echo/public` & `/cli/manifest.json`（`2.2.3` / `skill_revision=6` / 5 平台）& `/cli/skill.md` & `/cli/downloads/ttapi-darwin-arm64`（206）& 跨海 `/readyz` 全绿、Worker 9 任务运行、双进程 0 业务 `ERROR`） ✅ |
| **CLI Min-Version 2.2.3 + Agent Auto-Update Guidance (Skill Rev 7) + Dispatch Center Rollup** | `b355c75dcd`..`c31ffbeab4` | `feat(cli): bump min supported version to 2.2.3 and guide agents to auto-run ttapi update (+ feat/model-dispatch-center rollup)` | 联合发布 `main` 批次：① **CLI 最低推荐版本对齐与 Agent 主动升级引导**（`b355c75dcd`）：将服务端 `CLIMinSupportedVersion` 从 `1.0.0` 提升至 `2.2.3`（并与 `effectiveCLIMinVersion` 联防避免高于 `latest_version`），`capabilities.skill.agent_policy.rules` 第 1 条及 `cli_skill.md` Revision 7（`fdda138da6db`，`min_cli_version: "2.2.3"`）明确要求 Agent 见到 `CLI_UPDATE_REQUIRED` / `CLI_UPDATE_AVAILABLE` 或 `cli_release.update_available: true` 时先直接替用户执行 `ttapi update --json` 完成升级再继续任务；② **并入同批次 `feat/model-dispatch-center` 收口提交**（`0f79fb09d2`..`c31ffbeab4`）：独立调度中心飞书自建应用直连卡片、WebSocket 长连接回调、就地更新审批卡片及蓝绿脚本可选透传 `DISPATCH_HMAC_SECRET` / `DISPATCH_VIDEO_ACCOUNT_ID`。零迁移、`deploy_caddy=false`；CI `#50534427109` **15/15 全绿**；Deploy `#50535132505` 构建验签镜像 `sub2api:auto-20261219-122458-c31ffbea`（`9e12be7be7d0` / `v0.2.30`，`before-start` 遇 `docker load` 后瞬时 `memory_psi` 拒止，复查宿主机 `mem_available=1036 MiB` / `PSI=0.01%` 后按 SOP §6.4 经官方 `--prebuilt` 切槽成功）上线东京 `sub2api-green`（`gateway`）+ `sub2api-worker`（双 `route.map` 同步 `green 100`、公网 `/health` & `/api/v1/ext-echo/public` & `/cli/manifest.json`（`latest=2.2.3` / `min=2.2.3` / `skill_revision=7` / 5 平台）& `/cli/skill.md`（`x-ttapi-skill-revision: 7`）& 跨海 `/readyz` 全 200、Worker `ready`、双进程 0 报错） ✅ |
| **Core 媒体修复** | `0dce54f254` | `fix(media): allow 4K reservations, handle Gemini batch operations and record actual CLI holds` | 4K 约束前向迁移；Gemini Operation 终态、文件下载与 JSONL 索引；CLI 区分报价、冻结、已释放并脱敏记录 503。迁移守卫及单测、Go 迁移测试、定向 race（含 unit 标签）和 vet 通过；仓储集成仅编译通过，Docker 启动前检查超时。 |
| **Core 媒体首轮台账** | `ad273fb823` | `docs(operations): record Core media fixes and pending 4K integration check` | 记录首轮验证范围及待补事项。 |
| **官方 Gemini Batch** | `674f790b1c` | `fix(gemini): route official batch outputs directly and handle managed file expiry` | 选号和执行排除第三方中转，长文件名直走下载，过滤空/OK 错误，托管输出清理容错。本地 TLS 模拟验证上传至结算清理，3 条结果仅 1 条成功计费。 |
| **CC 视频过载重试** | `81cfe27a32` | `fix(video): retry confirmed CC overload refusals twice on the original hold` | 同步与异步在原冻结上共享两次重试上限，最短间隔 5 秒；领取一次性发单权，拒绝旧轮询误退。迁移守卫、迁移测试、service/handler/repository 定向 race（含 unit）及后端 `go vet ./...` 通过；隔离 PG/Redis 集成仅编译通过。 |
| **CC 静默与降频** | `a348d30863` | `fix(dispatch): silence availability alerts and slow lease and CC catalog polling` | 仅静默缺档、下架及冷却，收口历史 firing；保留资金、同步与交付事故告警。租约默认 180 秒、60 秒续约；Core 目录常规刷新 5 分钟。SQL mock、租约边界和定时器 race 通过。 |
| **Core 注册表 v3** | `0b4a7ab8ff` | `feat(dispatch): retain archived video tiers and guard approved cleanup in Core` | 兼容旧 revision，归档保留价卡、SKU 与任务；清理必须飞书 L2、满 7 天及实时证据。常规三包 race、迁移守卫与迁移测试通过；无新增 SQL。 |
| **CC 测试隔离** | `c72b4aa598` | `test(dispatch): assert quiet health filters and isolate the CLI pricing fixture` | 毛利 SQL 断言同步验证三类静默条件，CLI 旅程只使用固定目录。三包相关 unit race、四次 CLI 旅程、repository 全量 unit race 及 vet 通过；全量 unit 限制见 §5。 |
| **调度中心归档** | `b59d9838ae` | `feat(dispatch): restore archived tiers and require one-time Feishu cleanup approval` | 静默停售、原价恢复、按归档时间去重、到期逐项审批与执行前复核；中心全量 race、vet、gofmt 及 Stage A 契约通过。 |
| **调度中心审核返修** | `b6e5950bd2` | `fix(dispatch): isolate archive deadlines from evidence and preserve pending approvals` | 隔离清理时钟、保留仍符合条件的在途档位，启动校验 7–90 天。两种哈希顺序、普通调价稳定计数及整模型审批回归通过；中心无缓存全量 race、vet、gofmt、Stage A 13 项及迁移守卫通过。 |
| **Core 上游 v0.2.31** | `eae98320db` + `eb78a33700`（本次 merge 的两个父提交） | 合并上游热重载、健康头、8K 定价及网关修复 | 独立 all 与容器分层，保留结算门禁、锁、槽位与 Core/Ext 边界；[离线验证记录](UPSTREAM_V0231_20261222.md#本地验证)。 |
| **ModelTrace 恢复二次复核门禁** | 待推送 `fork/main`（基于 `9dd077df89`） | `feat(modeltrace): require two 15-minute confirmation probes before auto-resuming paused accounts` | 自动暂停账号在首次复检（定时或手测）正常后不再立即放开调度，改为进入确认期（`1/3`）并按每 15 分钟自动连续复核 2 次（再观察 30 分钟，共 3 次连续正常）后才放开调度；提前手测不推进进度、严重异常复发立即回退冷却、非取消 `inconclusive` 重置进度 1h 后重试，后台改为每分钟检查到期复检（无到期静默）并同步前端蓝色确认徽标；零迁移，待择机蓝绿发布。 |
| **数字人全链路加固与 CLI 版本护栏** | `021c67b443`..`b01dce1f2a`（已上线东京生产） | CLI `2.2.5` → `2.2.6`；前向迁移 `fork_202612220100` → `fork_202612230100` | [数字人三档矩阵与分段拼接](../features/DIGITAL_HUMAN_DISPATCH.md)已随 `b01dce1f2a`（`v0.2.32`）上线东京生产运行；后续 `7b81807b3e`（CLI 音色克隆活动记录）与 `075cddb7d4` 待统一发布。 |
| **去上海中继静态白名单 + 数字人上传 503 修复 + 功能分支树与暗雷台账** | `075cddb7d4`..`2c4b0ebc6a`（已推送 `fork/main`，待发布上海中继 + 东京 Core） | 移除 `shanghaidelivery` 二级子目录与窄 MIME 静态白名单、修复数字人暂存上传吞错伪装 422，并建立全仓功能分支树与隐形限制台账 | `shanghaidelivery`/`repository`/`service`/`handler` 定向 `-race`（含 `-tags=unit`）、`cmd/image-delivery` 编译及 `go vet` 全绿；上线须先更新上海节点 `/opt/sub2api-image-delivery/image-delivery`，再蓝绿发布东京 Core。详见 [PROJECT_FEATURE_TREE_AND_GUARDRAILS.md](./PROJECT_FEATURE_TREE_AND_GUARDRAILS.md)。 |
| **隐形白名单与跨层暗雷首批清理（H-01~H-05 / H-07 / M-04 / M-05）** | `f95e808ea0`..`2b51c16b62`（已合入本地 `main`，待推送与发布） | 补齐 CLI `/video/models`、去硬编码 COS/CDN 主机、统一视频错误码/日志/receipt 与数字人网关路由；蓝绿声明式非敏感业务 env 透传、共享精确挂载契约与 Worker 剥离 Gateway Vault | 后端定向 `-race`（含 `-tags=unit`）、`go vet`、`go build ./cmd/server ./cmd/image-delivery` 与部署脚本 `bash -n`、`shellcheck`、3 套专项回归全绿；未改动冻结 `Caddyfile` 与 `compose.proxy.yml`。 |
| **CLI 2.2.8** | `t3/cli-oauth-refresh-recovery`（基线 `d2d0c4783c`） | OAuth 活跃续期、限时恢复与旧 profile 清理 | Core/CLI 本地单测；未做生产验收 |
| **团队扣费统一归因** | `t3/team-reporting-reconciliation`（基线 `b3b740b5c2`） | 媒体结算同事务投影、历史回填、无密钥聚合及流水成员展示 | 本地迁移契约、仓储/服务单测及前端组件验证；未做生产验收 |
| **数字人活动观测** | `t3/digital-human-activity-observability`（基线 `b3b740b5c2`） | 独立能力 7、异步逐跳记录、管理员只读探针及耗时估算 | 迁移契约、Core 测试、前端面板测试；无生产操作 |
| **数字人 Aria 动画参考视频 + CLI v2.2.12** | `c6ea6c650c`（已上线东京生产） | `feat(digital-human): support stylized/animated reference videos for Aria (CLI v2.2.12)` | 放开 `aria` 动画/虚拟/风格化角色参考视频输入（`reference_videos`，≥2s/≤50 MB，不支持真人视频，422 `realistic_human_reference_not_allowed` 映射为 `REALISTIC_HUMAN_VIDEO_NOT_ALLOWED` 自动退费），保持 `nova` 仅单图；同步前端工作台/画布/目录/广场文案、Skill `rev 11` 与 CLI `v2.2.12`。零迁移、`deploy_caddy=false`；CI `#51909772356` **16/16 全绿**；Deploy `#51910769860` 验签镜像 `sub2api:auto-20261225-224905-c6ea6c65`（`3f9b2810e663` / `v0.2.32`，`before-start` 遇 `docker load` 后瞬时 `memory_psi` 拒止后待内存回稳至 `928 MiB` / `PSI=0.00%` 按 §6.4 经官方 `--prebuilt` 切槽成功）上线东京 `sub2api-blue`（`gateway`）+ `sub2api-worker`（双 `route.map` 同步 `green 0`、公网 `/health` & `/api/v1/ext-echo/public` & `/cli/manifest.json`（`2.2.12` / `skill_revision=11` / 5 端）& `/api/v1/catalog`（`aria.supports_plate_video=true`）& 跨海 `/readyz` 全 200、双进程 0 报错） ✅ |
| **LM Detector v0.4.0 + 89 模型库 + xhigh/max 档位** | `68bb8e4eb0`（已随 `97cf4a8f31` 上线东京生产） | `chore(modeltrace): upgrade LM Detector to dubias sdk/go v0.4.0 (89 models) and support xhigh/max reasoning effort` | 升级 `github.com/Ikaleio/dubias/sdk/go` 至 `v0.4.0`（纯 Go 两阶段候选重排、样本数均衡加权、序列转移特征），更新内置参考库至 `fec1f13a4a`（89 模型，补齐 `gpt-6.3-astra` / `gpt-6.2-sol` / `gpt-6.2-astra` / `gpt-6-astra` 的 `xhigh`/`max` 档位样本，新增 7 个模型、退役 2 个模型，通过上游 conformance 14/11/49/13 校验）；前后端全局设置新增 `xhigh` / `max` 推理档位选项（保持默认 `low`，老款 GPT-5.x 经 `normalizeOpenAIReasoningEffortForModel` 自动 `max → xhigh` 降级）；零迁移，随 `97cf4a8f31` 合体发布上线东京 `sub2api-green` + `sub2api-worker` ✅ |
| **灵感与实测库（`/library`）+ CLI v2.2.13 + `LIBRARY_*` 蓝绿透传** | `ddd611fcf8`..`97cf4a8f31`（已上线东京生产） | `feat(library): add visual inspiration library, CLI v2.2.13, and blue-green LIBRARY_* passthrough` & `fix(library): satisfy golangci-lint errcheck and ST1013 checks` | 新增登录可见的视觉画廊 `/library`（Skills / Ads / ASO / Playbooks / Directions、ON/OFF 对比、ASO 高清灯箱、AI/CLI/工作台流转）、Web JWT `/api/v1/library/*` 与 CLI OAuth `/api/v1/cli/v1/library/*` 只读接口（singleflight 防击穿、零硬编码存储主机、零迁移）、`ttapi library` CLI `v2.2.13` + Skill `rev 12` 及蓝绿声明式 `LIBRARY_*` 透传（禁止 `LIBRARY_LOCAL_DIR`）。东京主机维护锁下同步新版 `sub2api-blue-green-release.sh`（SHA `99817994...`，保留 `.bak-20261226-library`）并配置 `LIBRARY_ENABLED=true` 指向独立海外 R2 域 `https://library-cdn.ttapi.cloud`；CI `#51934196971` 全绿；Deploy `#51935257698` **3/3 全绿**（验签镜像 `sha256:ad02b85aa0b5...` / `v0.2.32`）一次性上线 `sub2api-green` + `sub2api-worker`（0 重启 0 OOM、双 `route.map` 同步 `green 100`、公网 `/health` `/api/v1/ext-echo/public` `/library` `/cli/skill.md` & 跨海 `/readyz` 全 200、`/api/v1/library/meta` 未登录 401、`/cli/manifest.json` 验签 `2.2.13` / `rev 12` / 5 端可用、东京直连 R2 CDN 200） ✅ |
| **商城商品买家白名单（`sub2-ext`）** | `feat/shop-product-whitelist` → `fork/main` | `feat(sub2-ext/shop): add per-product buyer allowlist (allowed_user_ids) hiding and checkout enforcement` | 新增硅谷前向迁移 `006_shop_product_whitelist.sql`（`shop_products.allowed_user_ids BIGINT[]`，NULL/空数组表示全员开放），对非白名单买家在列表隐藏、详情与 Daypass 选卡返 `404 SHOP_PRODUCT_NOT_FOUND`、并在 `Prepare`/`Bind`（含未绑预热 intent）强拦截返 `403 SHOP_PRODUCT_NOT_ALLOWED`，同时对买家视图与订单快照剥离白名单字段且兼容旧管理后台保存不覆盖原白名单；真实 PG 18 `-race` 全量测试通过，仅需发布硅谷 `sub2-ext`（零 Core 改动） ✅ |
| **Batch 6A-1 / P1-11a** | `t3/usage-logs-trim-keyset-pagination`（基线 `de6de12262`） | 精简用量索引、修正并发迁移命令识别、增加管理端可选游标 | 本地迁移检查、Repository 与管理端竞态测试、架构守卫通过。未执行生产迁移。 |
| **TTAPI 旗舰电影级首页 V3 + 14 大模型系列详情页 + R2 CDN 托管接入** | `feat/homepage-redesign-v2`（基线 `51ee596c4e`，待整合 `main` 并推送） | `feat(home,catalog): cinema-editorial homepage redesign, model series detail pages, and optional R2 CDN showcase delivery` | 重构公开首页为 100vh 连续流动影像展映首屏 + 5 步全流程制片管线 + 旗舰模型系列画廊 + 可扩展流动作品展映墙（含新生成 AI 漫剧与棚拍数字人口播素材），新增 `/model-plaza/series/:slug` 独立系列详情页（支持 480p–4K / 1K–4K 分辨率单价、时长费用试算、cURL/CLI 联动代码与 60s 目录内存缓存）并双向打通 `/model-plaza` 全部模型卡片；前端 canonical / OG / `robots.txt` / `sitemap.xml` 统一指向 `https://ttapi.cloud/`；`Dockerfile`、生产构建 workflow 与 `scripts/fork/sync-home-showcase-r2.sh` 接入零硬编码 `VITE_HOME_SHOWCASE_CDN_BASE` R2 CDN 能力。无 DB 迁移、未改动冻结 Caddyfile。 |

**Batch 6A-2 / P1-12** 为 Gateway 和 Worker 分配独立连接池预算，按进程采样 DBStats。以 `git log -1 --diff-filter=A -- deploy/sub2api-pool-contract.sh` 定位提交。本地发布模拟、配置和仓储竞态测试、架构守卫均通过，无迁移。

*(最新变更后若新增提交，请直接追加到本表末尾并刷新 HEAD。)*

---

## 四、业务模块归属与解耦进度台账

Batch 2 仅改 Core 的灵感库、会话清理、视频画廊及对应媒体读取策略。缓存分区、时限和撤销条件见[功能守卫 §4h 与本地整合](PROJECT_FEATURE_TREE_AND_GUARDRAILS.md#4h-灵感与实测库library契约)。不改变生成、计费、授权或数据表。

前端持久布局仅涉及 Core 的 Vue 客户端。路由选择和回退见[功能守卫 §4j](PROJECT_FEATURE_TREE_AND_GUARDRAILS.md#4j-前端持久布局与导航)，回归入口为 `PersistentAppShell.spec.ts`、`useAppShellHost.spec.ts`、`AppHeader.spec.ts`、`NavigationProgress.spec.ts`、`useRoutePrefetch.spec.ts` 和 `scrollBehavior.spec.ts`。

用量日志留在 Core。管理端列表支持按 ID 或时间与 ID 降序续查，保留页码契约。验证见 `TestUsageLogsIndexTrimMigration`、`TestMigrationEmbeddedNonTransactionalIndexes`、`TestUsageLogRepositoryCursor*` 和 `TestUsageAdminList*`。用户端与统计路径不变。

Core 负责 [Gateway 与 Worker 的连接池预算](../../deploy/README.md#gateway-and-worker-connection-budgets)。蓝绿复用与历史回退由 `deploy/tests/blue-green-external-runtime-mock-test.sh` 覆盖，Worker 由 `deploy/tests/phase4-blue-green-worker-test.sh` 覆盖。后端验证见 `TestLoadPoolConfigFromReleaseEnv` 和 `TestDBStatsSamplerDeltasAndShutdown`。未切流，不涉及 Ext 或数据库结构变更。

**Core 钱包 P1-07（Batch 6B）**。个人冻结在 `wallet_hold_components` 按业务键保存 8 位小数的实付、非实付与独立赠金快照。团队沿用 `cli_team_budget_holds`，业务冻结不动冻结实付。锁序、退款与孤儿规则见[功能守卫](PROJECT_FEATURE_TREE_AND_GUARDRAILS.md)。验证入口为 `TestWalletHoldPostgres*`、`TestPaymentRefundWalletHoldReview` 和 `TestWalletHoldComponentsMigration`。

滚动升级先应用前向迁移，保持 `wallet_hold_component_rollout.enabled = FALSE`。旧版进程不会结清新账本，过早开启会遗留永久 held 行并高估受保护实付。须在全部蓝绿槽、Worker 和其他钱包写入进程均完成镜像切换、旧槽请求与后台任务全部排空后，经运维单独授权执行下列单条 SQL。

```sql
UPDATE wallet_hold_component_rollout
SET enabled = TRUE, enabled_at = CURRENT_TIMESTAMP, updated_at = CURRENT_TIMESTAMP
WHERE singleton AND NOT enabled
RETURNING enabled, enabled_at;
```

暂停新增快照时仍须由兼容版本结清已跟踪冻结。不可仅关开关就切回旧写入进程。先排空并核实无 held 记录，保留历史账本与退款审计，禁止删表或恢复旧库。

Core 在退款预占、捕获和释放的同一条钱包更新中显式标记版本。无变化且无标记的更新保持既有报价版本。回归入口为 `TestWalletHoldPostgresStatementMarker`、`TestWalletHoldPostgresLegacyNoRowsClearsEvent` 和 `TestPaymentRefundPostgresGiftOnlyWalletMarkers`。

- **多图交付** 由东京 Core 管理意图、索引写栅栏和重试。Gateway 的 `BatchImageWorkerRuntime` 在 `SharedWorkAllowed` 下用 `SKIP LOCKED` 及 45 秒租约认领，复查批次锁和记录版本。独立 Worker 不启动该循环。上海按原分片锁处理取消与本地回收，保留单图 DELETE 兼容。验证见 `TestShanghaiCancelSlot`、`TestShanghaiReapImageSlots`、`TestBatchImageShanghaiDirectCleanupOrder`。
- **视频交付** CC 以归档令牌、数字人以执行所有者或接管租约绑定尝试键。东京负责校验 COS 元数据、魔数及入库，上海只处理受控传输。丢回执后优先复用已验证的对象，保留单账本与结算边界。验证见 `TestCCVideoAttemptHEADAdoption`、`TestDigitalHumanShanghaiArchiveAttempt` 和 `TestShanghaiVideoArchiveKeysAreLeaseFenced`。

审查整合仅本地验证，归属和生产流量不变。Core 负责团队退款净额、视频拆解暂存、超分逐项检查点、跨媒体数据库容量和 Live 停机。Ext 负责商城事务外预检、奖励隔离及 MonitorV3 快照预警。验证入口为 `TestPaymentTeamRefundNetWallet`、`TestBatchImageMediaByteaPostgresSerializesWriters`、`TestDaypassPrepareReleasesConnectionAndRechecksRevisionPG` 和 `services/sub2-ext/integration_test/run-local.sh`。另用独立 PostgreSQL 18 验证管理员范围、固定出口及回滚，未变更生产账号策略。

签到挑战沿用 Ext 单次消费与 IP、UA 校验，前端共享预取，边缘模板限定 Cloudflare 来源。无迁移或接口变化。验证见 `test_internal_caddy_isolation.py`、`rewardChallengeCache.spec.ts`、`RewardCaptchaModal.spec.ts` 和 Ext `challenge_test.go`。

| 模块 | 归属阶段 | 数据表（迁出 / 留 Core） | 独立服务状态 | 迁移与 E2E 验证 | 生产切流状态 | Core 原代码精简状态 |
| --- | --- | --- | --- | --- | --- | --- |
| 免费媒体工具箱 | 留 Core | Redis 按用户限额，无新表 | 复用 Core 鉴权，隔离于付费钱包 | `TestMediaTools*`、`frontend/src/features/media-tools/__tests__/`，仅本机 Mock | 默认关闭，未上线 | 不改变付费调度 |
| 团队报表与对账 | 留 Core | `team_wallet_ledger`、`team_budget_counters`、`team_usage_attributions` | 不新增服务 | `backend/migrations/team_cli_media_attribution_backfill_migration_test.go`、`backend/internal/repository/{cli_team_attribution,team_reconciliation}_test.go`；未做线上 E2E | 未发布 | 保留原扣费与预算规则 |
| 数字人 C1 / D1 | 留 Core | `digital_human_video_jobs`、`video_studio_jobs`、`video_studio_price_directory` | 复用现有调度、归档与账本 | 前向迁移 `fork_202612250200_digital_human_nova_aria.sql` / `fork_202612260230_digital_human_codename_ids.sql` 已上线；`c6ea6c650c` 零迁移，CI `#51909772356` 16/16 全绿 | ✅ **已随 `c6ea6c650c` 上线东京生产**（`sub2api-blue` + `sub2api-worker`、`CLI v2.2.12` / `Skill rev 11`） | 5–180 秒单段线性；Nova 仅单图 540p/720p/1080p 为 0.24/0.36/0.48，Aria 支持单图或动画/虚拟角色参考视频（不支持真人视频）仅 1080p 为 0.68 CNY/秒 |
| 数字人媒体活动 | 留 Core | `media_activity_logs/hourly`、数字人任务与分段 | 复用调度器与现有活动 API | `digital_human_activity_observability_migration_test.go`、`digital_human_observability_test.go`、`MediaActivityPanel.spec.ts`；未验生产 | 未发布 | 保留受理回执、账本与恢复路径 |
| CLI OAuth 刷新 | Core + CLI | `cli_oauth_grants`、`cli_oauth_credentials` 留 Core | 无新增服务 | `backend/migrations/cli_oauth_migration_test.go`、`backend/internal/repository/cli_oauth_test.go`、`cli/internal/auth/refresh_recovery_test.go`；未跑实库 | 未发布 | 保留旧客户端无 attempt 时的重放吊销 |
| 数字人三档产品矩阵与 A1/B1 调度 | 留 Core | `digital_human_video_jobs`、`digital_human_video_segments`、`digital_human_upload_receipts`（前向迁移至 `fork_202612250100`） | 独立跨云调度器（Colab/Modal/RunningHub），脱敏 Ops + Modal/RunningHub 心跳接管与对账 + 东京签名上传/上海 S3 Copy 与私有暂存回退 + 61–180s 防闪烁分段拼接引擎 | [离线/RunningHub/Colab/对账/真 FFmpeg 拼接单测](../../backend/internal/service/digital_human_reconciler_stitcher_test.go)、[迁移测试](../../backend/migrations/digital_human_video_jobs_migration_test.go)、CLI 护栏、前端数字人用例（全量 Vitest 有基线失败） | 本轮修复未发布；先验证 PostgreSQL 前向迁移与领取、归档、结算事务 | 复用 VideoStudio 钱包冻结/结算、`MediaCloud`（每次尝试重签，3h TTL）、现有飞书告警与 `asset://` 体系 |
| 进程级蓝绿与容器自然排空 | Core | Core `groups.image_price_8k`；排空无新表 | Supervisor 限独立 `all`，容器锁定关闭；Ext 不接管请求结算 | [迁移守卫及进程、部署模拟测试](UPSTREAM_V0231_20261222.md#本地验证)，未做线上 E2E | 未发布 | 保留现有路由、后台围栏与四阶段关停 |
| CC 视频可用性与归档生命周期 | Core 控制面 + 独立模型调度中心 | Core 注册表 revision JSONB、分组价卡与健康事件；中心 SQLite `meta`、观测、审批及发件箱 | 纯停售保留配置，恢复与清理分开审批；同模型逐档排队，清理到期不改变上游证据 | 无新增迁移；[契约](../features/MODEL_DISPATCH_CENTER_CONTRACTS.md)、[Core 回归](../../backend/internal/service/dispatch_archive_test.go)、[中心审批回归](../../services/model-dispatch-center/internal/kernel/archive_test.go)、[配置边界](../../services/model-dispatch-center/internal/config/config_test.go)；PG 待实跑 | 仅本地，未切流 | 保留历史视频读链、账户路由及资金保护 |
| CC 视频交付与冻结处置（含上海直拉 & 5 通道告警） | 留 Core + 上海中转节点 | `cc_video_jobs`、`cc_video_health_signals`、`video_studio_jobs`、`ops_alert_events`、`ops_alert_deliveries` | Core 归档/结算 Worker + 上海 `sub2api-image-delivery` + CLI `v2.2.2` | [隔离 PG/Redis 测试](../../backend/internal/repository/cc_video_jobs_integration_test.go)、[处置与验证](../features/CC_VIDEO_DELIVERY.md)、CI `#50276495410` 6/6 全绿 | ✅ **已于 2026-12-18 随 `bff8dd098a` 上线生产**（上海直拉全量开启 `ENABLED=true`，`worker→上海` 实测 `204`） | 首尾帧与参考素材互斥；禁止上游成功后自动退款；归档凭证先于扣款；5 通道飞书+邮件去重告警与脱敏中文提示 |
| 账号调度权重 | 留 Core | `accounts.extra.scheduling_weight` | 不拆分 | [本地单测](../features/ACCOUNT_SCHEDULING_WEIGHT.md)，无迁移 | 未发布 | 不改变粘性、并发及付费池边界 |
| **`ext_bridge` + `sub2-ext` 底座（含 `echo`）** | Phase 1a | `ext_internal_nonces`, `ext_outbox_jobs`（硅谷独占） | ✅ 已完成 | ✅ 双 PG/Redis 双进程 `-race` 零跳过 | ✅ **已切流 `ext`**（公网 `/api/v1/ext-echo/public` 200 OK） | 不适用（底座长期留存） |
| **`rewards`（含 75 卡藏卡）** | Phase 1b / Phase 3 | 迁出 12 表（165 行）+ 挑战码表 / 留 Core 5 张钱包账本表 | ✅ 已完成 | ✅ 12 表正反向迁移 + 丢 200 重放 + 409 撤销 E2E 全绿 | ✅ **已切流 `ext`**（12 表 165 行双次 SHA-256 校验通过；`policy-sync` & `users/lookup` 200 OK） | ✅ **Phase 3 WP3-2 已完成**（净减 6,646 行，移除 `CardCollectionService` Worker；仅留账本 3 管理路由 + 6 内部接口 + `RemoteCardDropSink`） |
| **`channel_monitor_v3`** | Phase 1c / Phase 3 | 迁出 3 表（5 行） / 留 Core `group_probes` + 执行器 + `/mode` | ✅ 已完成 | ✅ 3 表正反向迁移 + N3-B1 + M3-2 双进程 E2E 全绿 | ✅ **已切流 `ext`**（3 表 5 行双次 SHA-256 校验通过；公网 `/status` & `/incidents` 200 OK） | ✅ **Phase 3 WP3-1 已完成**（净减 3,941 行；仅留探针执行器 + 4 同步接口 + Redis 快照消费 + `/mode`） |
| **`shop`（自营商城）** | Phase 2 / Phase 3 | 迁出 4 表（90 行）；`payment_orders` / `users` / 审计 / 幂等留 Core | ✅ 已完成 | ✅ 4 表双向迁移 + 丢 bind 补绑 + 同步兜底 + Step-Up + Daypass 409 撤销 + 密文双向互通 E2E 全绿 | ✅ **已切流 `ext`**（4 表 90 行双次 SHA-256 校验通过；17/17 历史密文可解；Daypass 经受限 mTLS 200 OK） | ✅ **Phase 3 WP3-3 已完成**（净减 30,916 行，移除 4 个 Ent Schema、`ShopNotificationService` Worker 与 `internal/shopaction/`；仅留 6 内部接口 + 5 回调 + 下单/Step-Up/代理） |
| **`creative_canvas`（无限画布 V4 + AI BGM + CLI + 独立 FFmpeg 渲染）** | 核心留 Core + 重渲染/音频分析解耦至硅谷 | Core 留 `creative_canvases` / `canvas_audio_assets` / `canvas_bgm_jobs` / `canvas_bgm_spare_pool` / `canvas_bgm_spare_blob_deletes` / `canvas_export_jobs` / `canvas_overlay_assets`（COS 存音频/Logo/成片）；硅谷 `sub2-media-render` 完全无状态无库 | ✅ **已上线**（`sub2-media-render:a7356b0c44-amd64` 含 `/analyze-audio` 与 `qsin` 淡入淡出，复用现有 mTLS 边车） | ✅ CI `#48828404145` **6/6 全绿** + Deploy `#48833066756` **3/3 全绿** + 硅谷跨海 `/healthz` 200 & `/analyze-audio` HMAC 401 验收通过 | ✅ **已于 2026-12-12 随 `main`（`a7356b0c44`）完成东京 `sub2api-blue` + `sub2api-worker` + 硅谷 `sub2-media-render` 双端上线** | Core 仅做轻量元数据编排、BGM 调度与 COS 读写，不安装也不运行 FFmpeg |
| **`model_trace`** | 留 Core | 无迁移（复用 `accounts.extra.modeltrace` 与 `settings`） | 🔒 留在 Core（题库随 `lmdetector` 内嵌、全耦 Core，迁出零减负） | ✅ 上游 conformance 14/11/49/13 + 本地 `-race -tags unit -shuffle=on` + CI `#51934196971` 全绿（2026-12-26 升级至 `dubias sdk/go v0.4.0` + 89 模型库含 GPT 6.x `xhigh`/`max` 样本，并开放全局 `xhigh`/`max` 配置项） | ✅ **已于 2026-12-26 随 `97cf4a8f31`（Deploy `#51935257698`）上线东京生产**（`sub2api-green` + `sub2api-worker`） | 保留在 Core |
| **灵感与实测库（`/library`）** | 留 Core + 独立海外 R2 CDN | 无 DB 迁移（静态目录 JSON + R2 媒体） | 复用 Core JWT / CLI OAuth 只读鉴权与独立 R2 桶 `ttapi-library`（`library-cdn.ttapi.cloud`） | ✅ 前后端 + CLI `v2.2.13` + 蓝绿 `LIBRARY_*` 透传单测、CI `#51934196971` 及 CI `#51995970801`（16/16）全绿；公网 `/library` 200、`/api/v1/library/preview` 200、`/api/v1/library/meta` 与 `/recommend` 未鉴权 401 验证通过 | ✅ **已于 2026-12-27 随 `c93c3490b6`（`sub2api-blue` + `sub2api-worker`）升级视觉画廊改版、首页预览、Editorial 素材与 AI 筛选推荐**（R2 已 100% 全量同步 35,757/35,757 文件 / 10.61 GB，0 失败） | 不涉及模块迁出 |
| **`affiliate`（推广返佣）** | 上游原生 | — | 🔒 经核实为上游原生模块，保留在 Core | — | — | 保留在 Core |
| **`image_studio` / `video_studio`** | 待后续评估 | `cc_video_jobs`、`batch_image_jobs`、`media_activity_logs` 留 Core | 强耦计费与媒体结算（已有上海独立分发节点） | `backend/internal/` 下 `service/batch_image_provider_gemini_test.go`（本地 TLS）、`service/cc_video_overload_test.go`（共享次数、异常不重放、COS 重新签名）、`handler/video_studio_journey_test.go`（拒绝/冻结/退费）及 `repository/cc_video_jobs_integration_test.go`（待实跑） | 此批修复未发布 | 仍用原账本；CC 失败原因、重试输入清除与退款在同一事务内完成 |
| **Core 共享定时任务（首批 7 项）** | Phase 4 WP4-1A/B | 仍用 Core 同区 PG/Redis（已预置永久契约 `concurrency:cluster:slot_ttl_seconds:v1=1800`）；无表迁出 | ✅ **已上线**（同镜像单副本 `sub2api-worker`，不属于 `sub2-ext`） | ✅ 本地真 PG 18 / Redis 8.4 + CI `#47805726520` 6/6 全绿 + 6 套蓝绿测试 | ✅ **已完成 WP4-1A → WP4-1B 东京生产切流（2026-12-07）**（`sub2api-green` `gateway` + `sub2api-worker` ~18 MiB；7/7 任务真实 tick `success`；1.5h 3,205 请求含 7 次 WS `101`，双进程 0 `ERROR`） | 未删实现；`all` 仍保留用于安全回退，`gateway` 不启动首批 7 项 |
| **OpenAI Responses WebSocket ingress** | 留 Core（Wave 1） | 无迁移、无配置或依赖变更 | `backend/internal/handler` 与 `backend/internal/service` | 本地 WS Close / TCP FIN、写背压、控制退出、快速关闭粘性绑定、真实用量与三个槽位回归 + CI `#48060454824` 6/6 全绿；见下 | ✅ **已于 2026-12-08 随 `main`（`18123ad9cf` / `v0.2.28`）完成东京生产蓝绿（`sub2api-green`）与 Worker 同步上线** | 不涉及模块迁出或精简 |
| **Virtual Bundle Groups（虚拟集合分组）** | 留 Core | 原生 SQL 侧表 4 张（`group_bundles`、`group_bundle_routes`、`api_key_capability_scopes`、`bundle_client_model_profiles`）+ 双组归属列；零 Ent 改动 | `backend/` + `frontend/`（`virtual_bundle_groups_enabled=true`，3 个管理员专属测试聚合分组 `#52 视频创作` / `#53 多模态媒体` / `#54 全能对话`） | CI `#48114343235` **6/6 全绿**（含后端单测/集成测试 + `golangci-lint` 0 issues + 前端构建与测试） | ✅ **已于 2026-12-09 随 `main`（`b2a94b6905`）完成东京生产蓝绿（`sub2api-green`）与 Worker 同步上线** | 不涉及模块迁出 |

### Responses WebSocket 入站生命周期 Wave 1（2026-12-07，已合入 `fork/main`）

- 入站在 `Accept` 后只启动一个 reader，首帧、轮间和换号换模式共用有界 FIFO；独立断连信号优先于排队帧。保留 hijack 的硬关句柄；只消费 hijack 时已缓冲的 HTTP 字节，再读原始传输，避免 TCP FIN 被 `net/http` 误作 HTTP 控制取消。固定依赖 `github.com/coder/websocket v1.8.14` 的 `accept.go`、`read.go`、`close.go` 用于核对缓冲与 Close ACK/`CloseNow` 的既有行为，不修改或复制其源码。
- `ctx_pool` 的普通断连预算：未开始发送立即取消；已发送无承认/输出为 `750ms`，有承认或输出为同一断连起点的 `3s`。未知裸错从首次观察起算 `5s`（包含下行写）；断连取较早截止，保活及重复错误不续期。异常上游不可再借并硬关/join 后才释放轮次槽位，保留实际观测 token 和已交付的完成图片。lease loss 和已具备资格的 OAuth 会话抢占不走普通 drain；HTTP bridge 的下行背压也不再绕开控制取消。
- 保留 [v0.2.24 固定参考和 CPR 协议边界](UPSTREAM_V0224_20261120.md#后续兼容responses-ws-ctx_pool-的-upstream_unavailable)：只有符合完整形状和来源的 `upstream_unavailable` 是 CPR 本轮终态，终态不是重放凭证。模糊容量错误不增设自动换号；原样 `previous_response_id` 不跨号。测试入口为 Handler / Service 各自的 `openai_ws_wave1_lifecycle_test.go` 及既有 upstream-unavailable 回归。

---

## 五、后续路线图与阶段门禁

- Batch 2 待独立验收，关注重复切换频道、切号后缓存隔离、视频筛选切换与刷新撤权。
- 前端导航 Batch 1 待独立验收，重点复核灵感库跨频道保留状态、独立页面布局及移动侧栏遮挡关系。

- P1-11a 发布前排查活跃 `pg_dump` 和长事务，Gateway 上线后立即以同一镜像发布 Worker，按[恢复手册](USAGE_LOGS_INDEX_TRIM_20261228.md)复核迁移集、索引和查询计划。
- P1-12 待独立验收与发布授权。安装两份发布脚本和共享池校验脚本后，显式设置 Gateway 六项值。分批核对每个存活槽及 Worker 的实际连接数、DBStats 等待增量和同库余量，旧槽排空前不能假设已达到 `24+24+8=56`。
- Batch 6B 待独立验收及发布授权。先核对上节写入进程和旧槽排空条件，再决定是否开启逐笔快照。
- Batch 6C 待独立验收与发布授权。**先编译部署上海 `image-delivery` 并验证，再蓝绿发布东京 Core 并同步发布 Worker**。观察清理积压、旧版告警及未发布单图。回滚保留新增表列、意图行和受保护对象，排空新 Core 后再考虑回退中继。

- 审查整合待独立验收及发布授权。切换前排空进程内视频拆解队列，核查临时盘、数据库实际余量及滞留归档。1 GiB 逻辑字节门禁不覆盖 WAL、索引和历史死元组。

- 签到修复的 Caddy 模板须独立评审并另获发布授权。发布后再核验代理出口轮换时的签到及 Ext 拒绝原因。

- 免费工具真实服务验收及启用另批，确认源格式支持、双端模型名与北京时间额度重置。禁以真实媒体调用作为常规探活。
- Nova / Aria 启用前核对[官方参数与本地契约差异](../features/DIGITAL_HUMAN_DISPATCH.md)、Aria 单图限制与无回执 422 退款、隔离库长片结算与蓝绿凭据继承。实际联调及发布须另批。

- 团队报表已独立审核，集成后仍待发布授权；发布前在隔离 PostgreSQL 核验回填前后流水、预算及余额不变，留意新旧 Core 并存期间旧实例结算的归因缺口。不得重放扣费或重跑历史迁移。
- 数字人活动切换前须另批验证历史桶、查询计划和迁移锁耗时；先上 `fork_202612250010`，再切换 Core。旧调度器无状态接口时允许只显示候选卡池；不得用推理提交探活。

- CLI 2.2.8 待独立审核与发布授权。先确保迁移和所有 Core 实例支持刷新恢复，再分发 CLI；仅重试同一刷新尝试，不自动重放业务请求。见[授权护栏](PROJECT_FEATURE_TREE_AND_GUARDRAILS.md)。

- 数字人上线切流前另批：按顺序执行 `fork_202612220100_digital_human_video_jobs.sql` → `fork_202612230100_digital_human_long_clips_and_segments.sql` → `fork_202612240100_digital_human_staged_output_key.sql` → `fork_202612250010_digital_human_activity_observability.sql` → `fork_202612250100_digital_human_reliability.sql` 迁移，确认网关与后台使用同一新 schema 后，由受控环境变量注入 Colab/Modal/RunningHub 凭据与国际站私有工作流 ID（标清默认 `default` 24GB、720p 自动升 `plus` 48GB）；严禁把进程内估算当成账本或重放不确定付费任务。东京上传默认关闭，启用须先核实 `DIGITAL_HUMAN_TOKYO_INGEST_{ENABLED,BASE_URL,SECRET}` 蓝绿继承/撤销、worker、边缘专用限额与日志脱敏；回滚排空 3h 票据与在途冻结，保留前向表。

- v0.2.31 尚未推送或部署。另获授权后只从审核过的 `main` 发布，先核对全部待发迁移及在途图片任务，再按原容器门禁验 Worker、健康头、旧槽连接与跨版本静态资源。不以进程级 SIGUSR2 代替切槽；回退不删列、不重放不确定的计费任务。

- CC 归档（`t3/dispatch-archive-and-throttle`）：Core 已独立复核，中心已修复清理观测污染、在途档位被抢占及保留期下限不一致，待返修复核。Docker 本地探活超时，仓储 integration 仅编译；需在隔离 PostgreSQL/Redis 的 `backend/` 运行 `go test -count=1 -tags integration ./internal/repository -run '^Test(CCVideoHealthAvailabilityRetired|CCVideoMarginHealthRollup|VideoIncidentHealthTransitions)$'`，核验历史 firing 收口、真实资金和交付告警不退化。Core 全量 `-race -tags unit` 仍有监控、缩略图和 Gin 基线测试竞态，以及大帧 WebSocket 超时、service 10 分钟总超时；本次改动的 Go 文件格式无差异，未夹带两处无关的基线 gofmt 修整。
- 发布另行授权：先将全部 Core gateway/worker 升至注册表能力 3，再启用新调度中心。旧配置显式 `LEASE_TTL_SECONDS=30` 不随默认值变化；`VIDEO_ARCHIVE_RETENTION_DAYS=7`（仅接受 7–90 的整数，越界拒绝启动）。若从旧版中心升级，先排空旧摘要绑定的审批，避免因摘要算法变更而失效。回退先关写排空、对账，含 v3 归档信息时不得直接回退旧二进制；保留 SQLite 审批和去重事实，详见[控制面说明](../../services/model-dispatch-center/README.md)。
- Core 媒体修复：本机 Docker 无响应，需在隔离 PostgreSQL/Redis 的 CI 跑 `go test -count=1 -tags integration -v ./internal/repository -run '^TestCCVideoReservationSnapshotAndPollLease$'`（在 `backend/`），核对 4k 落库、冻结 6.30 和释放、调度/领取互斥、旧轮询无法退款、重试输入擦除及 Studio 失败快照。已受理的 Gemini 任务仅按已有任务名继续轮询，禁止重新提交付费生成；本次未回填历史活动记录。
- CC 过载：两份 20261221 迁移先于新代码，启用前先隔离旧轮询 worker，避免误将等待重试的 `submitting/overload_retry` 转复核。仅明确未生成且无冲突证据时允许重试；用尽后确认失败才全退并提示“当前模型繁忙，请稍后再试”。超时、模糊 5xx、回执冲突和复核任务不得重发。领取后崩溃交普通轮询复核，禁止人工还原重试标记；回退前先排空重试队列及在途发单、核实冻结，保留新列及历史账务。
- CC 视频交付：两条新迁移须按顺序先于新 worker；上线前另行授权验证真实 COS、上游及飞书/邮件。同步检查自定义视频 AI 指南是否仍推荐混传（内置指南已更新）。回滚前隔离旧轮询、退款和清理逻辑，核对已生成未结算冻结单，禁止旧版本接管这些任务。
- 账号调度权重：已完成独立代码审查、后端 `-race` 测试与前端账号/i18n 复测并合入本地 `main`，暂未推送 `fork/main` 或发布。冻结词典测试与现行词典有既存差异，保持 Phase 0 基线不动。

1. **Phase 2（✅ 已完成本地开发、迁移与双进程 E2E 验收）：`shop` 自营商城独立迁入 `services/sub2-ext/`**
   - 保留 `payment_orders`、支付通道（支付宝/微信/统一支付）、退款单据与 `AdminComplianceGuard` / `AuditLog` / `idempotency_records` 在 Core；
   - 借助 Phase 0 已抽离的 `forkext/paymentfulfillment` 与三态 `ext_bridge`（`core|frozen|ext`），将商城商品/SKU 目录、履约单、订单自动动作队列（`shopaction` / DeepSeek receiver）、买家/管理端通知、Daypass 联调客户端与 4 张商城独占表迁入 `services/sub2-ext/`，与 Core 共享 AES-256-GCM 密文格式实现无缝双向互解；
   - 使用 `scripts/fork/migrate_sub2ext_shop.py` 执行 4 表正反向迁移（强制冻结写路由、排空租约与备份确认，反向五重门禁拒绝未排空回滚且绝不修改 Core 财务/用户数据）；
   - Daypass 财务围栏触发后自动进入 `COMPENSATING`、向 receiver 发出 `revoke`、置终态 `REVOKED/CLOSED` 并落 Core `SHOP_ACTION_REVOKED` 审计（与 Core 原版 `finishShopRevocation` 契约完全一致：`action_review` 飞书告警仅在撤销失败转人工 `REVIEW_REQUIRED` 时入队；若后续希望自动撤销成功也发飞书，可作为独立功能需求在 Core/Ext 同步新增）。
2. **硅谷生产落地与全 4 模块灰度切流（✅ 已于 2026-12-05 完成并全量线上验收）**
   - 采用**公网单 IP 白名单 + 双端轻量 HAProxy TLS 1.3 mTLS（私有 CA 双向客户端证书 + CN 校验）**直连架构（零 Tailnet/WG 新隧道、零修改生产 `Caddyfile` 与 `sub2api-db` 防火墙）；
   - 按 `echo` → `channel_monitor_v3` → `rewards` → `shop` 顺序完成 `frozen` 窗口迁移、原版脚本双次 SHA-256 与序列校验、切 `ext` 与端到端验收；
   - **生产运维关键经验（Runbook）**：
     1. 东京 `sub2-int-bridge` 必须使用 `option http-server-close`、`retries 0`、拆分 `app_blue`/`app_green` 后端并通过 systemd `sub2-int-bridge-route-sync.path` 实时同步 `/etc/sub2api-release-router/route.map` 触发 `USR2` 热重载，否则空闲 keep-alive 连接会阻断蓝绿发布旧槽 drain；
     2. 多模块分批切流时，若硅谷在 `rewards` 数据迁入前已解除维护暂停，默认种子配置可能以较新时间戳提前写入东京 `settings` 的 `ext_rewards_policy_snapshot` 触发后续 `409 POLICY_REVISION_CONFLICT`，迁入生产配置后清除该旧种子行即可恢复 `200 OK`；
     3. 商品 #3（`DeepSeek API 不限量订阅卡`）的 `newapi.daypass.v1` 适配器在快照与校验中强绑定 Tailnet 监听地址，通过既有 TLS 1.3 mTLS 边车增加仅限 `CN=sub2-ext-sv` 且仅路径前缀 `/api/daypass/automation/` 的受限转发（加硅谷单目标持久化 NAT `sub2-ext-daypass-nat.service`）即可零改代码/数据、零开公网端口打通。
3. **Phase 3（主项目代码精简 — Post-Cutover Slimming，✅ 已于 2026-12-05 完成并全量通过门禁）**
   - 分三波（WP3-1 `channel_monitor_v3` -3,941 行 → WP3-2 `rewards` -6,646 行 → WP3-3 `shop` -30,916 行）累计净精简 **41,503 行**冗余业务与 Ent ORM 生成代码，移除 2 个冗余后台常驻 Worker（`CardCollectionService`、`ShopNotificationService`）与 4 个 `shop_*` Ent Schema；
   - 严格保留全部窄内部接口、权威账本/支付/探针层、历史 SQL 迁移（392 文件零漂移）与 `ext_bridge` 网关代理（非 `ext` 态统一返回 `503 MODULE_MOVED_TO_EXT`），显著缩小与上游 `origin/main` 的合并冲突面。
4. **Phase 4 WP4-1（✅ 已于 2026-12-07 完成 WP4-1A → WP4-1B 东京生产切流与稳态验收）**
   - 同一 Core 二进制支持 `all`（默认、兼容原单进程）、`gateway`（保留数据面、核心计费和其余任务，不启首批 7 项）、`worker`（窄 Wire 根，仅运行首批 7 项；不启动业务路由、setup、迁移、密钥初始化或 seed）。优先级为 `--mode` > `SUB2API_PROCESS_MODE` > `process_mode` > `all`；角色门、后台槽位栅栏和 Gateway 流量闸门相互独立。
   - [独立 Worker 部署模板与 Runbook](../../deploy/sub2-worker/README.md) 使用与 Gateway 相同的不可变镜像及匹配配置，和 PG/Redis 同区，不暴露端口、不挂载 Gateway 流量闸门文件。容器用 `127.0.0.1:18089/internal/readyz` 覆盖默认健康检查；`/internal/livez` 只查存活，`/internal/readyz` 查任务状态及 PG/Redis，`/internal/worker-status` 用于确认各任务实际推进。
   - **生产落地实证（2026-12-07，`3de4c59910`）**：先在东京外置 TLS Redis 预置永久契约 `SET concurrency:cluster:slot_ttl_seconds:v1 1800 NX`（`TTL=-1`），以 `all` 模式蓝绿切流完成 WP4-1A 并确认旧槽优雅排空零残留；随后经 `install-autodeploy.sh --install-blue-green-helper` 更新宿主机脚本、启动单副本 `sub2api-worker` 并开启 `SUB2API_RELEASE_PROCESS_MODE=gateway` + `SUB2API_RELEASE_WORKER_SYNC_ENABLED=true`，完成 `sub2api-green`（`gateway`）灰度切流与切流后自动 `worker-sync`。1.5 小时实测 `sub2api-worker` 仅占 ~18 MiB / 0.00% CPU、7/7 共享任务全部真实 tick `success`，`sub2api-green` 处理 3,205 请求（含 7 次 WS `101`）双进程 0 `ERROR`，`runtime-guard` 兼容巡检正常，宿主机可用内存 ~1,055 MiB。
   - **切流和 Worker 事务分开**：Router Mode 清除 intent 或 Direct Caddy 提交节点状态并启动持久 drain 后才同步 Worker。Worker 同步失败会报错并尝试恢复旧 Worker，不反切 Gateway。`runtime-guard` 的历史 fallback 仅限同角色；WP4-1B → WP4-1A 不是自动 fallback，必须先禁用联动并安全停 Worker，再蓝绿发布含 C1 的固定版 `all`，不得启回无 C1 的旧版本。
   - **冻结边界**：不改历史迁移、Ent、`deploy/aws-candidate/Caddyfile`、`deploy/aws-candidate/compose.proxy.yml`、防火墙、前端、`.github` 或 `creative_canvas`。资金恢复与核心一致性任务和 WP4-1C 后续任务不迁出。

---

## 六、新对话速查：改动位置路由表与双端发布 SOP

> **给其他对话 / 新协作者的首要提醒**：线上 `echo`、`rewards`、`channel_monitor_v3`、`shop` 均已处于 `ext` 态，真实后端流量由硅谷独立微服务 **`services/sub2-ext/`** 承接；**Phase 3 已彻底移除 `backend/` 中这 3 个模块的旧本地业务实现**（不再存在旧代码双写问题，非 `ext` 态统一返回 `503 MODULE_MOVED_TO_EXT`）。

上海图片与视频协议变更须遵守[两阶段发布与回滚顺序](../../deploy/shanghai-image-delivery/README.md#required-rollout-order-for-slot-cancellation-and-video-recovery)。取消只在 AWS 对端控制监听器开放，旧上海 404/405 不能清除任务。

### 6.1 按业务模块定位代码与运行节点（先查表再动手）

| 你要改的内容 | 线上实际运行位置 | 必须修改的代码目录 | 发布目标 |
| --- | --- | --- | --- |
| 免费媒体工具箱 | 东京 Core（已随 `3c4069ce15` 上线，`/app/data/config.yaml` + `/app/data/.media-tools-api-key`）+ Office Mini `100.113.31.45:8195`（`com.turtleli.media-tools` LaunchAgent，Bearer 鉴权 + 生产超分避让） | `backend/internal/{repository/media_tools_cache.go,service/media_tools*.go,handler/media_tools.go}`、`cli/internal/commands/tools.go`、`frontend/src/features/media-tools/` | 东京 Core + CLI `v2.2.11`（Skill `rev 10`）+ Office Mini |
| [数字人使用记录与算力观测](../features/DIGITAL_HUMAN_DISPATCH.md) | 东京 Core（已随 `3c4069ce15` 全量上线） | `backend/internal/{service,repository,handler}/*{digital_human,media_activity}*`、`internal/server/router.go`、`frontend/src/components/usage/` | Core 与内嵌前端；无 Ext、CLI 二进制变更 |
| [数字人五档纯音乐代号矩阵与跨云调度](../features/DIGITAL_HUMAN_DISPATCH.md) | 东京 Core（已随 `c6ea6c650c` 上线，分组 `#50` 为 `echo / pulse / aura / nova / aria`，Aria 已支持动画参考视频，CLI `v2.2.12` / Skill `rev 11`）+ 独立 `docs-site` & WeKnora（`124.222.154.203` 待同步新文档） | `backend/internal/{config,service,handler,repository}/digital_human*.go`、`backend/internal/pkg/shanghaidelivery/`、`backend/migrations/fork_202612260230_digital_human_codename_ids.sql`、`frontend/src/features/{video-studio,creative-canvas,model-plaza}/`、`cli/`、`docs-site/docs/{studio/digital-human,models/video}.md` | 东京 Core → 分组 `#50` 配置 → `docs-site` & WeKnora |
| CC 视频与媒体渠道（`media.price`）L2 飞书审批调价、通道回归与暴涨 AI 仲裁 | 东京 Core（已随 `c93c3490b6` 上线，含 `8d751eeafd` 归档恢复放行与 `dispatch.apply.media_price`）+ 独立模型调度中心（`111.231.164.29` 已升级至 `c93c3490b6` / `e4cf45f1...`） | `backend/internal/{pkg/adminaccess,service/dispatch*}`、`services/model-dispatch-center/internal/{config,kernel,store,plugins/{videocc,mediaprice},pricewatch,feishu}` | 先 Core 全实例，再升级独立调度中心 |
| CC 视频归档、冻结处置、上海直拉与 5 通道告警 | 东京 Core + 上海分发节点（`srv-image-124222154203`） | `backend/internal/{service,repository}/cc_video*`、`backend/internal/pkg/shanghaidelivery/`、`repository/ops_repo_cc_video.go`、`frontend/src/{components/admin/user,features/video-studio}/`、`cli/internal/commands/` | 东京 Core + 上海 `image-delivery` + CLI |
| **自营商城（`shop`）后端业务**：商品/SKU/价格、履约单状态机、买家信息加解密、自动发卡/Daypass 客户端、邮件/飞书通知编排、4 张 `shop_*` 表 | 硅谷 `sub2-ext`（`ykkk-sv`） | `services/sub2-ext/internal/shop/`、`services/sub2-ext/internal/shopaction/`、`services/sub2-ext/internal/migrations/` | **必须发布硅谷 `sub2-ext`**（若同步改了内部契约，再发东京 Core） |
| **自营商城（`shop`）前端 / 支付 / 退款 / 鉴权 / 内部窄接口**：商城页面 UI、支付宝/微信/统一支付下单与回调、退款、`payment_orders`、Step-Up 合规守卫、`POST /api/v1/shop/orders`、`/internal/v1/shop/*` | 东京 Core（`sub2api-aws-candidate`） | `frontend/`、`backend/internal/server/routes/shop.go`、`backend/internal/handler/internal_shop_handler.go`、`backend/internal/service/payment_shop.go`、`shop_ext_*.go` | **必须发布东京 Core** |
| **互动奖励（`rewards`）后端业务**：签到、农场、转盘、小游戏、75 卡藏卡、开包、掉落已读状态、12 张奖励/藏卡表 | 硅谷 `sub2-ext`（`ykkk-sv`） | `services/sub2-ext/internal/rewards/`、`services/sub2-ext/internal/migrations/` | **必须发布硅谷 `sub2-ext`** |
| **互动奖励（`rewards`）前端 / 主余额发放 / CSP / 掉卡投递**：游戏中心与图鉴前端、`bonus_credit` 主账本与 3 条账本管理路由、CSP 策略、`RemoteCardDropSink`、`/internal/v1/rewards/*` | 东京 Core（`sub2api-aws-candidate`） | `frontend/`、`backend/internal/service/rewards_ext_*`、`backend/internal/handler/rewards_internal.go`、`backend/internal/server/middleware/security_headers.go` | **必须发布东京 Core**（若涉及 CSP 等默认值，同时核查线上 `config.yaml` 是否显式覆盖） |
| **渠道监控 V3（`channel_monitor_v3`）后端**：配置/分类/组件 3 表、状态页与故障聚合、快照生成 | 硅谷 `sub2-ext`（`ykkk-sv`） | `services/sub2-ext/internal/monitorv3/`、`services/sub2-ext/internal/migrations/` | **必须发布硅谷 `sub2-ext`** |
| **渠道监控 V3 前端 / 探针执行 / 模式切换**：状态页前端、`group_probes` 探测、`/mode`、Redis 快照读取、`/internal/v1/monitor/v3/*` | 东京 Core（`sub2api-aws-candidate`） | `frontend/`、`backend/internal/server/routes/channel_monitor_v3.go`、`backend/internal/service/channel_monitor_v3*` | **必须发布东京 Core** |
| **无限画布 FFmpeg 轻合成渲染器（`sub2-media-render`）**：多镜拼接/裁切、旁白+BGM 闪避混音、ASS 中文字幕烧录、Logo 贴片与片尾卡 | 硅谷 `sub2-media-render`（`ykkk-sv`，`/opt/sub2-media-render/`，经 `:18092` mTLS 边车） | `backend/cmd/media-render/`、`backend/internal/canvasrender/`、`deploy/media-render/` | **需重建硅谷 `sub2-media-render` 镜像**（若同步改了 `RenderPlan` 协议，再发东京 Core） |
| **Core 核心业务与其他未迁出模块**：API 代理网关、计费/订阅、用户/Team Workspace、Playground、`creative_canvas`（编排/AI 导演/Audio Studio/导出任务元数据）、`model_trace`、`image_studio` / `video_studio` | 东京 Core（`sub2api-aws-candidate`；生图分发含上海节点） | `backend/`、`frontend/` | **仅需发布东京 Core** |

### 6.2 分支与多对话并行协作规范
- **发布分支铁律（强制）**：**严禁任何开发分支、特性分支或 worktree 分支直接发布到线上；只有 `main`（`fork/main`）分支允许作为线上发布分支。**
- **发版前全量汇总本地 `main`（强制）**：在推送至 `fork/main` 或触发任何线上发布（东京 Core `sub2api-production-deploy.yml` / 硅谷 `sub2-ext`）前，除 `git fetch fork main` 外，**必须检查本地主工作区 `main`（`/Users/lijiayu/auto_work/sub2 api/sub2api-src`）上是否存在其他已提交但尚未推送的任务**，并将其全部合入 `main` 后统一校验发布；严禁只发布当前开发分支自己的任务而遗漏本地 `main` 已提交的其他任务，亦严禁强推（force push）或丢弃其他对话已推送的提交。
- **独立模块边界约束**：`services/sub2-ext/go.mod` 严禁引入 `github.com/Wei-Shaw/sub2api`；两地通过 `/internal/v1/*` 与 `/ext-internal/v1/*`（HMAC 签名 + TLS 1.3 mTLS）通信。

### 6.3 硅谷 `sub2-ext` 发布 SOP（`ykkk-sv`）
当改动涉及 `services/sub2-ext/` 时，按以下标准流程验证与滚动上线：
1. **本地测试**：
   ```bash
   (cd services/sub2-ext && go test ./...)
   ```
   （若涉及双端联调契约变更，加跑 `services/sub2-ext/integration_test/run-local.sh`。）
2. **使用 `git archive` 纯净打包上传并原生 `amd64` 构建上线**（**严禁在 macOS 上直接用 `tar -czf` 打包**，否则 AppleDouble 隐藏文件 `._*.sql` 会被 `//go:embed *.sql` 嵌进二进制导致 PostgreSQL 启动报 `invalid message format`！）：
   ```bash
   SHA=$(git rev-parse --short=10 HEAD)
   git archive --format=tar "HEAD:services/sub2-ext" | gzip | \
     ssh -o BatchMode=yes ykkk-sv "sudo rm -rf /tmp/sub2-ext-build-${SHA} && sudo mkdir -p /tmp/sub2-ext-build-${SHA} && sudo tar -xzf - -C /tmp/sub2-ext-build-${SHA}"

   ssh -o BatchMode=yes ykkk-sv "sudo bash -s '${SHA}'" <<'EOF'
   set -euo pipefail
   SHA="$1"
   TMPDIR="/tmp/sub2-ext-build-${SHA}"
   trap 'rm -rf "${TMPDIR}"' EXIT
   docker build -t "sub2-ext:${SHA}-amd64" "${TMPDIR}"
   sed -i "s|^SUB2_EXT_IMAGE=.*|SUB2_EXT_IMAGE=sub2-ext:${SHA}-amd64|" /opt/sub2-ext/.env
   cd /opt/sub2-ext
   docker compose -f docker-compose.siliconvalley.public-mtls.yml up -d sub2-ext
   sleep 3
   docker logs --tail 15 sub2-ext-siliconvalley-sub2-ext-1
   EOF
   ```
3. **上线后必验**：
   - 从东京确认跨海 mTLS 探活返回 `200`：`ssh sub2api-aws-candidate 'curl -sS -w " HTTP=%{http_code}\n" http://172.20.0.250:18090/readyz'`；
   - 若新增了 `services/sub2-ext/internal/migrations/00X_*.sql`，检查硅谷 `ext_schema_migrations` 确认已自动应用且 `sub2-ext` 日志零 WARN / 零 ERROR。

### 6.4 东京 Core（前端 + 后端）发布 SOP（`sub2api-aws-candidate`）
当改动涉及 `frontend/` 或 `backend/` 时，按以下官方流程发布（生产服务器严禁现场编译）：
1. **推送前本地快检 + 等待 CI 全绿**：推送前先跑 `bash scripts/fork/pre-push-fast-check.sh` 拦截格式/lint/单测低级错误，再推送至 `fork/main` 并等待 GitHub Actions `CI` workflow（含 `shell`、`docker-bind-mount`、`frontend`、`golangci-lint`、`release-helpers` 及分片并行后端汇总门禁 `test`）全部 `success`：
   ```bash
   FULL_SHA=$(git rev-parse HEAD)
   gh -R Turtle-Li/sub2api run list --commit "${FULL_SHA}" --workflow CI
   ```
2. **触发官方构建与蓝绿发布**：
   ```bash
   gh -R Turtle-Li/sub2api workflow run sub2api-production-deploy.yml \
     --ref main \
     -f expected_commit="${FULL_SHA}" \
     -f deployment_target=aws-candidate
   ```
3. **已知瞬时门禁补切处理**：若日志显示 `Archive digest and image identity verified` 已加载验签镜像 `sub2api:auto-...`，但随后 2 秒内因 `docker load` 解压引发瞬时 `memory_psi` 被 `before-start memory gate` 拒止，无需重跑构建——等数十秒 `psi` 归 0 后，直接在东京以该验签镜像调用官方切槽脚本即可：
   ```bash
   ssh sub2api-aws-candidate 'sudo bash -lc "set -a; . /etc/sub2api-autodeploy.env; set +a; /opt/sub2api/scripts/sub2api-server-release.sh --prebuilt <VERIFIED_IMAGE_TAG> <FULL_SHA> <VERSION> \"\${SUB2API_PUBLIC_HEALTH_URL:-https://www.turtleligpt.com/health}\" retry-\$(date +%Y%m%d-%H%M%S)"'
   ```
4. **上线后必验**：
   - 东京 `sub2-int-bridge-route-sync.path` 会毫秒级自动同步 `/etc/sub2api-release-router/route.map` 到 `/opt/sub2api/sub2-int-bridge/route/route.map` 并热重载 HAProxy，核对两文件一致；
   - 验证 `/health`、`/api/v1/ext-echo/public` 及对应业务接口返回正常。

**Phase 4 角色门禁（操作详见 [Worker Runbook](../../deploy/sub2-worker/README.md)）**：
- **WP4-1A**：使用已审查的 release bundle 安装新版蓝绿/Worker helpers，不改变冻结代理文件；保留 `SUB2API_RELEASE_PROCESS_MODE=preserve`、`SUB2API_RELEASE_REQUIRE_HEALTHY_WORKER=true`、`SUB2API_RELEASE_WORKER_SYNC_ENABLED=false`。按上述流程滚更固定版 `all`，确认旧写入者和旧清理进程全部退出。
- **首次 WP4-1B**：在同区以已验证活动槽镜像执行 `sub2api-worker-release.sh --sync IMAGE ACTIVE_SLOT`，用 `--status` 验证 Docker healthy、loopback readyz 和 7 项任务。再把生产配置设为 `gateway`、开启 `SUB2API_RELEASE_WORKER_SYNC_ENABLED=true`，保持健康 Worker 门禁。默认名称 `sub2api-worker`，容器内健康地址 `127.0.0.1:18089`，不发布 Worker 端口或继承 Gateway 流量文件。日常仍用原 Router/Direct 发布入口，原有连接排空和回退门禁不变。
- **区分失败阶段**：若错误来自切流收口后的 `worker-sync.log`，Gateway 仍在验证成功的目标槽。先确认实际活动槽和 Worker 状态，再单独重跑 Worker sync；不要依据单个非零退出码回滚 Gateway 或重复切色。若要回到 WP4-1A，先禁用联动、`--stop` 并确认 Worker 已停，**再**以 `all` 发布固定 C1 镜像；runtime-guard 不会替操作者完成跨角色回退。

### 6.5 跨端联动发布顺序与配置覆盖检查
- 3A / 4B 另获批准后先准备调度中心的持久告警与恢复能力，先升级硅谷 Ext，再执行东京 Core 前向索引迁移并核验索引有效，随后切换 Core 和配套 Worker，最后分发 CLI 2.3.1。双端 MonitorV3 状态快照均须小于 512 KiB。旧槽排空需在维护锁内验证独立 mTLS 路由，保留 Worker 45 秒停止窗口。
- **顺序原则（向后兼容）**：若一个需求同时改了 `services/sub2-ext/`（如新增列/扩展 API 字段）与 `frontend/` / `backend/`，**先发布硅谷 `sub2-ext`（确保新字段向后兼容旧前端），再推送并蓝绿发布东京 Core**。
- **线上配置覆盖检查**：若改动修改了 `backend/internal/config/config.go` 的默认值（例如 CSP `DefaultCSPPolicy`、`ext_bridge` 等），务必检查东京生产 `/var/lib/docker/volumes/sub2api-candidate-data/_data/config.yaml` 是否显式写死了旧值，避免默认值更新被线上配置覆盖。
- **绝对红线**：严禁修改生产 `/opt/sub2api/Caddyfile`、`deploy/aws-candidate/Caddyfile`、`compose.proxy.yml` 或东京 DB `sshd_config` / 5432 防火墙；严禁对硅谷开放东京 DB `5432`/`6379`。

---

## 七、每次任务的文档更新规范（Update Protocol）

任何 Agent 或开发者在完成一个功能里程碑、分支操作、迁移验证或线上切流后，必须同步更新本文档：
1. 在 **§3.3 分层提交索引** 追加新提交的 SHA、摘要与验证状态，并刷新 **§3.2 活跃分支表** 中的最新状态/推送状态；
2. 在 **§4 业务模块归属与解耦进度台账** 更新对应模块的实现状态、验证证据路径、生产切流状态与精简状态；
3. 若新增迁移脚本、部署模板、内部 API Scope 或新顶层目录，同步更新 **§1 目录结构总览**；
4. 若产生新的上线注意事项、跨层限制或清理了已知白名单/暗雷，同步更新 [PROJECT_FEATURE_TREE_AND_GUARDRAILS.md](./PROJECT_FEATURE_TREE_AND_GUARDRAILS.md)（§2 分支树、§3 联动矩阵、§4 暗雷台账）与本文档 **§5 路线图**。
