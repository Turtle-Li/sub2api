# Sub2API Standalone Worker (`--mode=worker`) Runbook (Phase 4 WP4-1)

本目录提供与同区域 `sub2api --mode=gateway` 配合使用的单副本后台 Worker 部署示例（**不修改**任何冻结的 `deploy/aws-candidate/Caddyfile` 或 `deploy/aws-candidate/compose.proxy.yml`）。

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

基础 `Dockerfile` 默认 `HEALTHCHECK` 探测 `http://localhost:8080/health`，而 Worker 不启动 8080 端口，因此在 [docker-compose.worker.example.yml](./docker-compose.worker.example.yml) 中已显式覆盖为：

- `GET http://127.0.0.1:18089/internal/livez`：进程存活探针（始终 200）。
- `GET http://127.0.0.1:18089/internal/readyz`：仅在所有后台任务启动完成、未进入停机、无 `failed` 任务且 PostgreSQL + Redis 双 Ping 通过时返回 200；否则返回 503。
- `GET http://127.0.0.1:18089/internal/worker-status`：返回各任务的 `state`、`last_outcome`、`last_tick_at`、`last_success_at`、`last_error`；默认仅放行 loopback，配置 `0600` 权限的 `SUB2API_INTERNAL_HEALTH_TOKEN_FILE` 后需携带 `X-Sub2API-Health-Token` 请求头。
- `server.worker_health_addr` 在 WP4-1 强制限制为 loopback 地址（`127.0.0.1` / `::1` / `localhost`），并在启动任务前同步绑定端口，避免端口冲突时先抢占分布式锁。

## 4. 切流、缓存传播边界与安全回滚步骤

### 升级切换：严格两阶段 `pre-WP4-1 all` → `WP4-1A all` → `WP4-1B gateway + worker`
1. **阶段 A（WP4-1A 强制安全基线，启动 Worker 前必须完成）**：
   - 确认所有待上线节点使用**包含 WP4-1 / C-1 修复的同一固定不可变版本镜像**（`docker-compose.worker.example.yml` 仅通过 `${SUB2API_IMAGE:?...}` 强制非空注入；禁止使用 `:latest` 需由发布流水线/运维门禁校验）和完全一致的 `config.yaml`（特别是 `gateway.concurrency_slot_ttl_minutes`）。
   - **存量非空 Redis 契约预置（首次从 pre-WP4-1 升级必做）**：在滚动升级前确认全集群 `gateway.concurrency_slot_ttl_minutes` 为统一值 $M$（即 $S = M \times 60$ 秒），并在主 Redis 显式执行一次永久契约预置：
     ```bash
     redis-cli SET concurrency:cluster:slot_ttl_seconds:v1 <S> NX
     ```
     （注意：**严禁以“Redis 此刻恰好为空”替代 WP4-1A 升级前置检查**——若仍有未升级的 pre-WP4-1 旧版 `all` 进程存活，旧进程既不写 `:exp` 也不持有新版 Concurrency/UMQ 分布式 leader lock，必须先完成全量升级或隔离。）
   - 将**全部**现有 `sub2api --mode=all` 实例滚动升级到 WP4-1+ 固定镜像，并确认**零 pre-WP4-1 旧写入者 / 旧无锁清理进程残留**。
2. **阶段 B（WP4-1B 拆分启用，仅在全集群完成 WP4-1A 后执行）**：
   - 先启动 `sub2api --mode=worker`（此时 WP4-1A `all` 实例仍在运行，新版分布式 leader lock 保证 7 项共享任务同一时刻仅单活）。
   - 检查容器内 `http://127.0.0.1:18089/internal/readyz` 返回 `200`，并通过 `/internal/worker-status` 确认 7 个任务均处于 `running` 且实际推进 `last_tick_at` / `last_outcome`（注意：仅 `ready=true` 不等同于已接管全部周期任务，需结合 `last_tick_at` 与 `last_outcome` 判断）。
   - 逐台将 WP4-1A `all` 节点以 `--mode=gateway` 滚动替换；交接期间各周期任务按各自 leader lock TTL（30s~2m）平滑接管。
   - （全新环境空库部署时，首个 WP4-1+ 实例会在单条原子 Lua 内有界验证空库并自动登记永久契约键，无需手工 `SET NX`。）

### 跨进程版本缓存传播边界（M-4 契约）
- Worker 将 `openai_codex_client_version_synced` 与 `claude_code_client_version_synced` 写入 PostgreSQL `settings` 表；Gateway 侧 `SettingService` 对这两个键维护 **60 秒进程内 TTL 缓存**（`openAICodexClientVersionCacheTTL` / `claudeCodeClientVersionCacheTTL`）。
- 上游客户端发版频率为小时/天级，因此在 `gateway + worker` 拆分模式下明确接受 **≤ 60 秒** 的跨进程版本收敛延迟。

### 安全回滚：`gateway + worker` → 固定版 `all`（严禁回滚到无 C1 修复的旧镜像）
1. **先停止 `sub2api-worker` 容器**（发送 `SIGTERM`，`stop_grace_period: 25s` 覆盖 15s 停机宽限，确保分布式租约与连接干净释放；符合设计文档回滚顺序）。
2. **再将 Gateway 节点切回 `--mode=all`**，**且必须使用包含 C1/C-1 修复的固定版本镜像**（严禁回滚到启动期会按前缀清扫同 Redis 并发槽的旧版本镜像！），确认 `/health` 与 `/readyz` 恢复正常并观察 `all` 节点在下一个周期接管 7 项任务。

## 5. 强约束与红线

- **同区域约束**：Worker 必须与主 PostgreSQL、主 Redis 位于同一区域私有网络（如东京 AWS VPC），禁止跨公网或跨大区直连主库/主 Redis。
- **配置一致性**：若 Worker 与 Gateway 的 `gateway.concurrency_slot_ttl_minutes` 不一致，Worker 在启动阶段会直接 fail-closed 退出，防止误删长 TTL 活跃槽位。
- **不兼容组合**：`--mode=worker` 禁止与 `--setup`、`--require-openai-standby`、`--check-openai-standby` 或 `gateway.openai_standby.enabled: true` 同时使用。
