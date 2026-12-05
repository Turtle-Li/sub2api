# Sub2API 项目结构、分支拓扑与微服务解耦演进台账

> **维护约定（强制）**：本文档为本项目**唯一持续维护的全局结构、分支与模块拆分活文档**。每次完成阶段性开发、分支变更、模块迁出、上线切流或主项目精简任务后，执行者必须同步更新本文档中的**分支/提交表**、**模块解耦状态台账**与**待办清单**，确保任意新对话一读即明全貌。
>
> **精简铁律**：严格遵循「**先将功能完整独立进 `services/sub2-ext/` 并通过双 PG 双进程 E2E + 生产切流稳定观察 → 再执行 Phase 3 主项目代码精简**」原则；在上线验证无误、确认不再回滚 Core 原实现之前，**严禁提前删除 Core 主项目既有业务代码与数据库表**。

---

## 一、仓库与目录结构总览

仓库根路径（本地工作树内均为 `sub2api-src/`）：

```text
sub2api-src/
├── backend/                          # 东京 Core 主服务（Go / Gin / Ent / Wire）
│   ├── cmd/server/                   # Core 入口、Wire 依赖注入、ext_bridge_e2e_fork_test.go 跨进程夹具
│   ├── ent/                          # Ent schema 与生成代码（严禁手改；变更必须跑 make regen-check）
│   ├── migrations/                   # Core PG 迁移（386 个受守卫文件；新二开迁移必须 fork_YYYYMMDDHHMM_*.sql）
│   ├── internal/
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
│   │   ├── migrations/               # 扩展独立 PG 迁移（001 infra / 002 rewards 12 表 / 003 monitor_v3 3 表+镜像 / 004 shop 4 表+私有同步状态）
│   │   ├── echo/                     # Phase 1a 跨进程烟雾验证模块
│   │   ├── rewards/                  # Phase 1b 完整积分/签到/抽奖/农场/小游戏 + 75 卡藏卡
│   │   ├── monitorv3/                # Phase 1c 完整渠道监控 V3（同步镜像/脱敏探针/快照发布/配置保活）
│   │   ├── shop/                     # Phase 2 商城、履约、支付镜像、通知与自动动作状态机
│   │   └── shopaction/, shoperrors/, urlvalidator/  # 商城自动交付/撤销适配器、错误映射与 SSRF/URL 防护
│   ├── integration_test/             # 双 PG 18 + Redis 8.4 + Core/sub2-ext 双进程 E2E 与 run-local.sh
│   └── Dockerfile                    # 非 root (10001:10001)、GOMEMLIMIT=200MiB
├── deploy/
│   ├── aws-candidate/                # 东京 AWS 生产 Caddy/Compose（严格受保护：Caddyfile / compose.proxy.yml 零改动）
│   ├── sub2-ext/                     # 硅谷编排（256m+512m）、东京 HAProxy 桥（:18079）、备份脚本、本地联调模板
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
| **东京应用主节点** | AWS Tokyo (`54.248.123.174`) | 蓝绿双槽 + 宿主机 Caddy（实测 `sub2api-green` ~41.4 MiB，`sub2-int-bridge` ~17.5 MiB，宿主机 avail ~1,036~1,111 MiB） | 运行 Core 网关/计费/支付/鉴权、`ext_bridge` 应用层代理、独立 `sub2-int-bridge`（`172.20.0.250` / `96m`，公网 `:18079` TLS 1.3 mTLS 仅放行硅谷 `/32`，`option http-server-close` + systemd `sub2-int-bridge-route-sync.path` 毫秒级跟随 `/etc/sub2api-release-router/route.map` 做 `USR2` 热重载，并受限转发 `/api/daypass/automation/` 至 Daypass 上游）；**严禁修改 `deploy/aws-candidate/Caddyfile` 与 `compose.proxy.yml`** |
| **东京独立数据库** | `srv-jp-sub2api-db` (`sub2api-db`) | 2 vCPU / 1.9 GiB RAM（avail ~1,055 MiB）/ 50G 盘剩 15G（70%） | 保持纯 Core 数据节点（已保留 19 表切流前全量 `pg_dump -Fc` 备份于 `/root/sub2ext-cutover-backups/`）；**绝不对硅谷开放 5432 / 6379** |
| **硅谷扩展节点** | `srv-tencent-siliconvalley-2c4g` (`ykkk-sv`, `43.153.113.100`) | 2C4G（实测全栈 3 容器合计 **115.7 MiB**：`sub2-ext` 13.4 MiB + `sv-mtls-edge` 13.1 MiB + `sub2-ext-pg` 89.2 MiB，宿主机 avail **2,814 MiB**，到东京 RTT ~103.5 ms） | 运行 `sub2-ext`（256m / 0.75c / `GOMEMLIMIT=200MiB`）+ `sub2-ext-pg`（512m / 0.75c）+ `sv-mtls-edge`（96m HAProxy TLS 1.3 mTLS 边车 + 受限 Daypass 单目标持久化 NAT `sub2-ext-daypass-nat.service`）；公网仅放行 `:18090` 来源东京 `54.248.123.174/32` + 双向私有 CA 客户端证书强校验 |
| **上海分发节点** | `deploy/shanghai-image-delivery` | 4C8G 独立节点 | 承载 Image Studio 独立分发与旧站/Daypass，保留现有边界 |

---

## 三、Git 远程、活跃工作树与分支拓扑

### 3.1 Remotes
- `origin`：`https://github.com/Wei-Shaw/sub2api.git`（上游主线，当前基线 `v0.2.27` @ `4f41f253f4`）
- `fork`：`Turtle-Li/sub2api`（个人主 fork，`fork/main` @ `ff5fcff2b7` 起，全 6/6 GitHub CI 绿灯且已蓝绿上线）
- `ranxi`：`ranxi2001/Sub2API`（参考源）

### 3.2 当前活跃本地 Worktrees 与分支

| 分支 | 位置 | 当前 HEAD | 用途与状态 |
| --- | --- | --- | --- |
| `main` | `/Users/lijiayu/auto_work/sub2 api/sub2api-src` | `ff5fcff2b7`（随后同步） | 主工作区主分支（已对齐 `fork/main` 并上线） |
| **`t3/plugin-decoupling-phase-zero`**（当前解耦主分支） | `/Users/lijiayu/.t3/worktrees/sub2 api/t3-7cd55a14-a69d82984e0d0a78/sub2api-src` | `f8ed7ac67a` (+ 边车/台账提交) | **插件化与微服务解耦主分支**（Phase 0 + 1 + 2 已合入 `fork/main`、完成硅谷部署与全 4 模块线上切流实测验收，待观察稳定后进 Phase 3 精简） |
| `t3/team-workspace-budgets` | `/Users/lijiayu/.t3/worktrees/sub2 api/t3-7719f43d-26e54c66c80a0d49/sub2api-src` | `191261e49a` | 独立功能工作树（与 `fork/main` 对齐） |
| `t3/llm-playground-design` | `/Users/lijiayu/.t3/worktrees/sub2 api/t3-a4c32193-316f28b6a70e9ed9/sub2api-src` | `33063fb31c` | Playground 设计分支 |
| `t3/canvas-ai-storyboard-director` | `/Users/lijiayu/.t3/worktrees/sub2 api/t3-canvas-ai-storyboard-cd58627762f97fa9/sub2api-src` | `33063fb31c` | 无限画布 / 分镜优化分支（**按约定解耦期不触碰 `creative_canvas`**） |

### 3.3 解耦分支 `t3/plugin-decoupling-phase-zero` 分层提交索引（按时间正序）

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
| **Bridge Tuning** | `f8ed7ac67a` | `perf(deploy): pin IPv4 upstream, probe internal API health, and bound HAProxy threads/maxconn` | HAProxy `nbthread 1` / `maxconn 256` / `mem_limit 96m` + IPv4 固定上游 ✅ |
| **Prod Cutover** | *本提交* | `docs(ops): record 4-module production cutover and sync mTLS bridge route.map templates` | 同步 `option http-server-close` + `route.map` 热重载模板，登记 `echo`/`channel_monitor_v3`/`rewards`/`shop` 全 4 模块线上切流实测验收 ✅ |

*(最新变更后若新增提交，请直接追加到本表末尾并刷新 HEAD。)*

---

## 四、业务模块归属与解耦进度台账

| 模块 | 归属阶段 | 数据表（迁出 / 留 Core） | 独立服务状态 | 迁移与 E2E 验证 | 生产切流状态 | Core 原代码精简状态 |
| --- | --- | --- | --- | --- | --- | --- |
| **`ext_bridge` + `sub2-ext` 底座（含 `echo`）** | Phase 1a | `ext_internal_nonces`, `ext_outbox_jobs`（硅谷独占） | ✅ 已完成 | ✅ 双 PG/Redis 双进程 `-race` 零跳过 | ✅ **已切流 `ext`**（公网 `/api/v1/ext-echo/public` 200 OK） | 不适用（底座长期留存） |
| **`rewards`（含 75 卡藏卡）** | Phase 1b | 迁出 12 表（165 行）+ 挑战码表 / 留 Core 5 张钱包账本表 | ✅ 已完成 | ✅ 12 表正反向迁移 + 丢 200 重放 + 409 撤销 E2E 全绿 | ✅ **已切流 `ext`**（12 表 165 行双次 SHA-256 校验通过；`policy-sync` & `users/lookup` 200 OK，0 WARN/ERROR） | ⏸️ **保留原实现**（待线上观察稳定并经用户确认后进 Phase 3 精简） |
| **`channel_monitor_v3`** | Phase 1c | 迁出 3 表（5 行） / 留 Core `group_probes` + 执行器 + `/mode` | ✅ 已完成 | ✅ 3 表正反向迁移 + N3-B1 + M3-2 双进程 E2E 全绿 | ✅ **已切流 `ext`**（3 表 5 行双次 SHA-256 校验通过；公网 `/status` & `/incidents` 200 OK；每 30s `sync` + `status-snapshot` + `probe-config-sync` 200 OK） | ⏸️ **保留原实现**（待线上观察稳定并经用户确认后进 Phase 3 精简） |
| **`shop`（自营商城）** | **Phase 2** | 迁出 4 表（90 行：`shop_products` 4 / `shop_fulfillments` 30 / `shop_notifications` 40 / `shop_order_actions` 16）；`payment_orders` / `users` / 审计 / 幂等留 Core | ✅ 已完成 | ✅ 4 表双向迁移 + 丢 bind 补绑 + 同步兜底 + Step-Up + Daypass 409 撤销 + 密文双向互通 E2E 全绿（零跳过） | ✅ **已切流 `ext`**（4 表 90 行双次 SHA-256 校验通过；17/17 历史交付密文 AES-GCM 校验可解；`orders/sync` 30 条支付镜像齐平；Daypass `/ready` 经受限 mTLS 转发 200 OK） | ⏸️ **保留原实现**（待线上观察稳定并经用户确认后进 Phase 3 精简） |
| **`creative_canvas`（无限画布）** | 暂缓 | — | ⏸️ **明确不动**（正在另一分支持续优化） | — | — | 保留在 Core |
| **`model_trace`** | 留 Core | — | 🔒 留在 Core（题库仅 931 KB、全耦 Core，迁出零减负） | — | — | 保留在 Core |
| **`affiliate`（推广返佣）** | 上游原生 | — | 🔒 经核实为上游原生模块，保留在 Core | — | — | 保留在 Core |
| **`image_studio` / `video_studio`** | 待后续评估 | — | ⏸️ 强耦计费与媒体结算（已有上海独立分发节点） | — | — | 保留在 Core |

---

## 五、后续路线图与阶段门禁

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
3. **Phase 3（主项目代码精简 — Post-Cutover Slimming，⏳ 待线上观察稳定并经用户确认后启动）**
   - **前置门槛**：4 个模块已在硅谷稳定运行并通过用户真实使用验收、确认不再需要回滚至 Core 原路径；
   - 按模块逐一剥离 Core 中冗余的本地业务实现与常驻 Worker（保留窄内部接口、三态网关配置与共享核心模型），显著降低主仓与上游 `origin/main` 合并冲突面与进程常驻开销。

---

## 六、每次任务的文档更新规范（Update Protocol）

任何 Agent 或开发者在完成一个功能里程碑、分支操作、迁移验证或线上切流后，必须同步更新本文档：
1. 在 **§3.3 分层提交索引** 追加新提交的 SHA、摘要与验证状态，并刷新 **§3.2 活跃分支表** 中的最新状态/推送状态；
2. 在 **§4 业务模块归属与解耦进度台账** 更新对应模块的实现状态、验证证据路径、生产切流状态与精简状态；
3. 若新增迁移脚本、部署模板、内部 API Scope 或新顶层目录，同步更新 **§1 目录结构总览**；
4. 若产生新的上线注意事项或已知边界，记录在对应阶段说明与 **§5 路线图** 中。
