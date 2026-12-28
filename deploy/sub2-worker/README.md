# Sub2API Standalone Worker (`--mode=worker`) Runbook (Phase 4 WP4-1)

东京生产使用 [Worker 发布脚本](../sub2api-worker-release.sh) 管理同区的单副本 Worker；本目录的 Compose 文件是独立环境的示例，**不要和生产脚本同时管理同一个 Worker**。启用拆分不需要修改冻结的 `deploy/aws-candidate/Caddyfile` 或 `deploy/aws-candidate/compose.proxy.yml`，也不新开宿主机端口。

## 1. 进程角色与三道独立闸门

- **进程角色 (`process_mode` / `SUB2API_PROCESS_MODE` / `--mode`)**：`all`（默认，向后兼容）、`gateway`（关闭已迁移的 7 个低耦合共享定时任务，保留所有数据面与核心计费）、`worker`（窄 Wire 依赖根，只运行已迁移的 7 个共享后台任务 + 仅限 loopback 的内部健康探针，**零路由、零 setup、零 DDL/migration/seed**）。
- **部署槽位栅栏 (`SUB2API_BACKGROUND_STATE_FILE`)**：控制蓝绿发布/主备切换时的共享后台任务所有权（`active`/`standby`），与 `process_mode` 正交。
- **HTTP 流量闸门 (`SUB2API_TRAFFIC_STATE_FILE`)**：仅作用于 Gateway 的 `/health` 与 `/readyz`，Worker **严禁**挂载或读取该文件。

## 2. WP4-1B 纳管的 7 个低耦合共享后台任务

1. `concurrency-slot-cleanup`（Redis 并发槽过期索引清理；启动及每轮清理强制校验共享 Redis `slot_ttl_seconds` 契约）
2. `user-msg-queue-cleanup`（Redis UMQ 孤儿锁过期索引对账）
3. `openai-codex-version-sync`（OpenAI Codex 客户端版本同步）
4. `claude-code-version-sync`（Claude Code CLI 版本同步）
5. `account-expiry`（到期账号自动暂停）
6. `idempotency-cleanup`（过期幂等记录批量清理）
7. `proxy-expiry`（到期代理扫描与路由状态失效）

## 3. 健康探针与容器 Healthcheck 覆盖

基础 `Dockerfile` 默认 `HEALTHCHECK` 探测 `http://localhost:8080/health`，而 Worker 不启动 8080 端口。生产脚本和 [Compose 示例](./docker-compose.worker.example.yml) 都把 Docker 健康检查改为 Worker 自己的 loopback `/internal/readyz`：

- `GET http://127.0.0.1:18089/internal/livez`：进程存活探针（始终 200）。
- `GET http://127.0.0.1:18089/internal/readyz`：仅在所有后台任务启动完成、未进入停机、无 `failed` 任务且 PostgreSQL + Redis 双 Ping 通过时返回 200；否则返回 503。
- `GET http://127.0.0.1:18089/internal/worker-status`：返回各任务的 `state`、`last_outcome`、`last_tick_at`、`last_success_at`、`last_error`；默认仅放行 loopback，配置 `0600` 权限的 `SUB2API_INTERNAL_HEALTH_TOKEN_FILE` 后需携带 `X-Sub2API-Health-Token` 请求头。
- `server.worker_health_addr` 在 WP4-1 强制限制为 loopback 地址（`127.0.0.1` / `::1` / `localhost`），并在启动任务前同步绑定端口，避免端口冲突时先抢占分布式锁。

## 4. 切流、缓存传播边界与安全回滚步骤

### 升级切换：严格两阶段 `pre-WP4-1 all` → `WP4-1A all` → `WP4-1B gateway + worker`
1. **阶段 A（WP4-1A 强制安全基线，启动 Worker 前必须完成）**：
   - 确认所有待上线节点使用**包含 WP4-1 / C-1 修复的同一固定不可变版本镜像**和匹配的 `config.yaml`（特别是 `gateway.concurrency_slot_ttl_minutes`）。生产脚本只用本机已加载的 release tag、digest 或 image ID，并在创建前解析为不可变 image ID；不拉取或接受 `:latest`。Compose 示例只强制镜像变量非空，仍需操作者确保其为固定版本。
   - **存量非空 Redis 契约预置（首次从 pre-WP4-1 升级必做）**：在滚动升级前确认全集群 `gateway.concurrency_slot_ttl_minutes` 为统一值 $M$（即 $S = M \times 60$ 秒），并在主 Redis 显式执行一次永久契约预置：
     ```bash
     redis-cli SET concurrency:cluster:slot_ttl_seconds:v1 <S> NX
     ```
     （注意：**严禁以“Redis 此刻恰好为空”替代 WP4-1A 升级前置检查**——若仍有未升级的 pre-WP4-1 旧版 `all` 进程存活，旧进程既不写 `:exp` 也不持有新版 Concurrency/UMQ 分布式 leader lock，必须先完成全量升级或隔离。）
   - 按 [架构台账 §6.4 东京生产蓝绿 SOP](../../docs/operations/PROJECT_ARCHITECTURE_AND_BRANCHES.md) 将**全部** `all` 实例滚动升级到 WP4-1+ 固定镜像，确认**零 pre-WP4-1 旧写入者 / 旧无锁清理进程残留**（包括在 drain 的旧槽）。保留 `SUB2API_RELEASE_PROCESS_MODE=preserve`、`SUB2API_RELEASE_WORKER_SYNC_ENABLED=false`；旧槽未设置 `SUB2API_PROCESS_MODE` 时，此策略保留缺省，不启动 Worker。生产流量槽用发布脚本管理角色，不另加 CLI 角色覆盖，也不在共享 `config.yaml` 中把缺省角色改为 `gateway` 或 `worker`。
2. **阶段 B（WP4-1B 拆分启用，仅在全集群完成 WP4-1A 后执行）**：
   - 先按下文生产 SOP 拉起 `sub2api --mode=worker`（此时 WP4-1A `all` 实例仍在运行，新版分布式 leader lock 保证 7 项共享任务同一时刻仅单活）。确认 Docker `healthy`、loopback `/internal/readyz` 返回 `200`，且 `/internal/worker-status` 显示 7 个任务已启动并推进 `last_tick_at` / `last_outcome`。
   - 再按下文蓝绿切换 `gateway`。观察 Worker 逐项接管：仅 `ready=true` 不代表已接管全部周期任务。交接受各任务的执行周期及 leader lock TTL（30s~2m）影响，应结合真实 tick/outcome 判断，而不是只看 Docker 状态。
   - （全新环境空库部署时，首个 WP4-1+ 实例会在单条原子 Lua 内有界验证空库并自动登记永久契约键，无需手工 `SET NX`。）

### 跨进程版本缓存传播边界（M-4 契约）
- Worker 将 `openai_codex_client_version_synced` 与 `claude_code_client_version_synced` 写入 PostgreSQL `settings` 表；Gateway 侧 `SettingService` 对这两个键维护 **60 秒进程内 TTL 缓存**（`openAICodexClientVersionCacheTTL` / `claudeCodeClientVersionCacheTTL`）。
- 上游客户端发版频率为小时/天级，因此在 `gateway + worker` 拆分模式下明确接受 **≤ 60 秒** 的跨进程版本收敛延迟。

### 安全回滚：`gateway + worker` → 固定版 `all`（严禁回滚到无 C1 修复的旧镜像）
1. 先暂停并行发布/定时触发，备齐已通过校验、包含 C1/C-1 修复的固定版 `all` 镜像。关闭 `SUB2API_RELEASE_WORKER_SYNC_ENABLED`，保留健康 Worker 前置门禁默认值；不要在尚未停止 Worker 时发起 `all` 发布。
2. **先停止 Worker，再启动 `all` 候选**。在受保护的发布环境执行 `"$WORKER_RELEASE" --stop` 再执行 `"$WORKER_RELEASE" --status`；必须确认 `running=false`。`--stop` 先关闭自动重启，再用 25 秒宽限发送 `SIGTERM`；失败或有未核清的 `-rollback-*` 时不要继续。
3. 将发布配置设为 `SUB2API_RELEASE_PROCESS_MODE=all`（`preserve` 会继续保留 `gateway`），经原 Router 或 Direct Caddy 蓝绿 SOP 发布固定版。确认 `/health`、`/readyz`、公开 API 及后台 7 项工作接管，无 Worker 自动重启，然后恢复允许的发布触发。**禁止回滚到启动期会按前缀清扫 Redis 并发槽的旧镜像。**
4. Worker 已停而 `all` 发布失败时，使用对应的受保护蓝绿恢复流程，先确定实际服务角色。若仍是 `gateway`，在确认没有已启用的 `all` 候选后，可用原已验证固定版本恢复一个 Worker；不要跳过租约、退款或连接排空门禁。角色转换期间可能短暂停止首批 7 项后台工作，不能以双开方式填补窗口。

## 5. 强约束与红线

- **同区域约束**：Worker 必须与主 PostgreSQL、主 Redis 位于同一区域私有网络（如东京 AWS VPC），禁止跨公网或跨大区直连主库/主 Redis。
- **配置一致性**：若 Worker 与 Gateway 的 `gateway.concurrency_slot_ttl_minutes` 不一致，Worker 在启动阶段会直接 fail-closed 退出，防止误删长 TTL 活跃槽位。
- **不兼容组合**：`--mode=worker` 禁止与 `--setup`、`--require-openai-standby`、`--check-openai-standby` 或 `gateway.openai_standby.enabled: true` 同时使用。

## 6. 东京蓝绿集成：安装、切槽与日常操作

**安装只更新脚本，不等于启用拆分。** 由已授权操作者按 [部署指南](../README.md) 使用同一审查版本的 `install-autodeploy.sh`，带 `--install-blue-green-helper`，并保留已核对的生产参数和 `/etc/sub2api-autodeploy.env`（常规更新不要用 `--replace-config`）。确认 `${APP_DIR}/scripts/` 中 Worker helper 为 `0750`，并与 blue-green helper、共享 `sub2api-external-runtime-contract.sh` 一同更新；不能只上传新版 blue-green 主脚本。不要把配置文件或令牌内容打印到发布日志。

| 生产配置 | 默认值 | 用途 |
| --- | --- | --- |
| `SUB2API_RELEASE_PROCESS_MODE` | `preserve` | 保留活动槽 env：未设置仍不写入，有且仅有一个 `all` / `gateway` 时保留；显式 `all` / `gateway` 可替换。`worker` 和未知角色禁止进入流量槽位。 |
| `SUB2API_RELEASE_REQUIRE_HEALTHY_WORKER` | `true` | 目标为 `gateway`（包括 `preserve` 得到 `gateway`）时，前进发布的候选启动前必须看到命名 Worker 正在运行、Docker `healthy` 且角色唯一为 `worker`；预创建、只校验外部配置和受保护回退不使用此前进门禁。正常发布不要关闭。 |
| `SUB2API_RELEASE_WORKER_SYNC_ENABLED` | `false` | 仅 WP4-1B 日常发布开启；切流事务收口后用新活动镜像滚更 Worker。 |
| `SUB2API_WORKER_CONTAINER` / `SUB2API_WORKER_HEALTH_ADDR` | `sub2api-worker` / `127.0.0.1:18089` | 单副本唯一名称与容器内健康地址；只允许 `127.0.0.1`、`[::1]` 或 `localhost` 加有效端口。 |

### 首次启动并切槽（WP4-1B）

先核对[独立连接池预算](../README.md#gateway-and-worker-connection-budgets)。本地和外部依赖模式的 `--sync` 都会移除源槽六个池参数，改用 `SUB2API_WORKER_DATABASE_*` 和 `SUB2API_WORKER_REDIS_*`。默认 PG 最大打开和空闲连接为 8 和 2，存活和空闲时间为 30 和 5 分钟，Redis 池大小和最小空闲数为 16 和 2。Worker 示例 Compose 也覆盖共享 YAML 中的池参数。

完成阶段 A 后，在东京项目授权的 root 操作上下文中加载受保护的发布环境。`ACTIVE_SLOT` 取已验证的活动槽：Router Mode 用控制器 `selected` 并确认无 intent；Direct Caddy Mode 要求启动、宿主机和 admin 三个视图指向同一槽。不要猜颜色。

```bash
set -a
. /etc/sub2api-autodeploy.env
set +a
WORKER_RELEASE="${SUB2API_WORKER_RELEASE_SCRIPT:-${SUB2API_APP_DIR:-/opt/sub2api}/scripts/sub2api-worker-release.sh}"
# ACTIVE_SLOT 由上面的检查取得，必须是运行中的已验证 WP4-1A all 槽。
IMAGE_ID=$(docker inspect "$ACTIVE_SLOT" --format '{{.Image}}')
"$WORKER_RELEASE" --sync "$IMAGE_ID" "$ACTIVE_SLOT"
"$WORKER_RELEASE" --status
```

`--sync` 不复制 Gateway 的超分、批图配送（含 COS、上海中继）、统一支付、飞书和日卡配置，也不挂载 Vault 卷。当前 7 个任务及 Worker 调度订阅只依赖数据库和 Redis，不消费这些 socket。镜像若自带这些环境变量，或候选多出挂载，会在启动前拒绝并走原回滚流程。未来如新增需凭据的任务，先补齐专用只读挂载、环境和 Agent 就绪校验。

`--sync` 用源槽业务 env 和同一个 `/app/data` 数据卷，本地依赖沿用源配置，外部依赖按和 Gateway 同一契约重写 PG/Redis env 并只读挂载 CA。采用可选令牌时，用 `SUB2API_INTERNAL_HEALTH_TOKEN_FILE` 指向现有 canonical 宿主文件（UID/GID `1000:1000`、`0600`），`--status` 在容器内读取并传请求头，不输出令牌。默认不挂后台文件；需要 Worker 独立后台闸门时，显式提供 `SUB2API_WORKER_BACKGROUND_STATE_FILE`（root:root `0644`、准备好 `active`，与 Gateway 的任何槽位或流量文件独立），在状态中确认 `shared_work_allowed`。Worker 不继承源槽的任何流量或后台绑定。省略源槽时，脚本尝试识别活动槽，无法可靠识别时只复用现有 Worker；首次部署建议显式传已验证的活动槽。

Worker 状态符合阶段 B 检查后，在 `/etc/sub2api-autodeploy.env` 设置以下值，再派发已审查镜像的正常蓝绿发布：

```dotenv
SUB2API_RELEASE_PROCESS_MODE=gateway
SUB2API_RELEASE_REQUIRE_HEALTHY_WORKER=true
SUB2API_RELEASE_WORKER_SYNC_ENABLED=true
```

- **Router Mode（推荐）**：仍走 HAProxy 渐进切流与旧连接排空。新槽取得流量和后台所有权、启动 drain 并清除 router intent 后，才同步 Worker。
- **Direct Caddy Mode**：仅沿用已获授权的 Direct 安装；保持原切流和退款回退门禁。节点事务 `commit-local` 且持久 drain unit 已启动后，才同步 Worker。前进阶段失败时，自动回退保留旧槽原角色，不取当前发布的角色覆盖值。

### 日常滚更、失败处理与 runtime-guard

- Worker 脚本默认持共享维护锁。发布协调器已持锁，调用时内部设 `SUB2API_WORKER_RELEASE_HOLD_LOCK=false`；**手工重跑不要设为 `false`**。滚更先禁用旧 Worker 自动重启，优雅停机并确认已停，再起新 Worker；Docker `healthy` 和容器内 `/internal/readyz` HTTP `200` 都通过后才删除旧副本。新实例失败则停止并移除它，恢复旧容器名称、原重启策略和原运行状态；若原来运行，必须重新验收就绪。短暂 Worker 空档属于单副本设计，Gateway 流量不受滚更阻挡。
- `worker-sync.log` 失败会令发布命令返回非零，**不会反切已验证的 Gateway**，也不会重新创建 router intent 或节点切流事务。先核对现有 Worker、Gateway 和日志 `/var/log/sub2api-release/<RUN_ID>/worker-sync.log`；确保旧新 Worker 没有双活。正常可按错误输出提示，用相同已验证镜像和当前活动槽，仅重跑 `"$WORKER_RELEASE" --sync "$IMAGE_ID" "$ACTIVE_SLOT"`，然后 `--status`。不要为重试 Worker 再跑整次蓝绿。若脚本被强制杀死或自动恢复未验证，保留的 `-rollback-*` 需要维护锁下人工核清；未确认哪一个已停、重启已禁用前，不要手工启动任一副本，不要删除唯一可回滚副本。
- `runtime-guard` 仍只修复 Gateway：Router Mode 自动只修当前选中槽；Direct 模式的历史 fallback 同时要求 fixed-egress 与进程角色匹配，缺省按 `all`，拒绝角色非法、重复或无法确认的历史回退。它不会跨 `gateway` / `all`、不会以 Worker 作流量候选、也不自动发布/回滚 Worker。Worker 不健康时先用 `--status` 查依赖和任务，再重复同一已验证 Worker 发布；若要拆分回退，走 §4 的先停 Worker、后切固定版 `all`。
