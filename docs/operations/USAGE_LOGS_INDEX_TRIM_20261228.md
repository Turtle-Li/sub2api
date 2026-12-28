# 2026-12-28 用量日志索引精简与恢复手册

Batch 6A-1 / P1-11a 只涉及 Core 的 `public.usage_logs` 和管理端列表。前向迁移为 [fork_202612281330_trim_usage_logs_indexes_notx.sql](../../backend/migrations/fork_202612281330_trim_usage_logs_indexes_notx.sql)。以下容量取自本批提供的生产体检快照，本地验证未执行线上 DDL。

## 体检依据与上游分叉

生产统计连续 4 个月未重置。总库 4833 MB，`usage_logs` 堆 130 MB，29 个索引共 826 MB。按该快照，删除 6 个索引预计释放 134.7 MiB，保留其余 23 个。发版时按实际清单和大小复核。

对照上游 `v0.2.33`（`efc24fdc0b`）的 `backend/migrations/`。后续合并须逐项核查新查询、迁移及执行计划依赖，保留历史 SQL 和校验和。

| 来源 | 本次移除 | 合并时复查 |
| --- | --- | --- |
| `001_init.sql` | `idx_usage_logs_model` | `010` 的 `(model, created_at)` 仍以模型为首列 |
| `003_subscription.sql` | `idx_usage_logs_sub_created` | 保留 `idx_usage_logs_subscription_id`，供外键 `ON DELETE SET NULL` 定位引用行 |
| `005_schema_parity.sql` | `idx_usage_logs_billing_type` | 核对计费类型过滤的选择性 |
| `010_add_usage_logs_aggregated_indexes.sql` | `idx_usage_logs_api_key_created_at` | `249` 的 `idx_usage_logs_api_key_created_cost` 保留相同前导列 |
| `031_add_ip_address.sql` | `idx_usage_logs_ip_address` | 核对按 IP 检索的查询计划 |
| `076_add_usage_log_upstream_model_index_notx.sql` | `idx_usage_logs_created_model_upstream_model` | 保留 `226` 的 `idx_usage_logs_effective_upstream_model_created` 及模型错配查询需要的索引 |

上游集成测试 `TestUsageLog_UpstreamModelMismatchFilterAndPartialIndex` 位于 [usage_log_repo_stats_integration_test.go](../../backend/internal/repository/usage_log_repo_stats_integration_test.go)，会核对有效上游模型的执行计划。合并时还要运行 `TestMigrationEmbeddedNonTransactionalIndexes`，防止执行器将索引名中的 `created` 误识别为建索引命令。

## 授权发布前

1. 遵循[生产发布边界](../../AGENTS.md)和[蓝绿切换手册](../../deploy/CONNECTION_SAFE_CUTOVER_RUNBOOK.md)，只使用获准的 `main` 镜像。先确认维护锁、可用备份、磁盘余量和恢复路径。体检时磁盘仅余 16 GB，**严禁 `VACUUM FULL`**。
2. 在目标库只读检查 `pg_stat_activity`，确认没有活跃的 `pg_dump`、长事务或长期持有快照的空闲事务。存在阻塞风险时推迟变更，等待相关任务结束。

```sql
SELECT pid, application_name, state, xact_start, now() - xact_start AS xact_age,
       wait_event_type, wait_event
FROM pg_stat_activity
WHERE datname = current_database() AND pid <> pg_backend_pid()
  AND (application_name ILIKE 'pg_dump%' OR xact_start IS NOT NULL)
ORDER BY xact_start NULLS LAST;
```

3. 保存下列查询结果作为变更前基准。核对索引名、定义、有效性和大小。遇到同名异定义、无效索引或清单漂移时先查明原因。

```sql
SELECT c.relname, i.indisvalid, i.indisready,
       pg_relation_size(i.indexrelid) AS bytes, pg_get_indexdef(i.indexrelid) AS definition
FROM pg_index i
JOIN pg_class c ON c.oid = i.indexrelid
WHERE i.indrelid = 'public.usage_logs'::regclass
ORDER BY c.relname;
```

## 发布与验收

1. 由 Gateway 在启动时逐条执行 6 条 `DROP INDEX CONCURRENTLY IF EXISTS`。若中途失败，先复查清单及迁移记录。非事务语句可能已部分生效，禁止手改 `schema_migrations` 或重跑历史迁移。
2. **Gateway 上线后立即以同一镜像同步发布 Worker**，核对二者的镜像摘要和健康状态。Worker 的 [InitEntForWorker](../../backend/internal/repository/ent.go) 仅执行只读 [verifyStandbySchema](../../backend/internal/repository/standby_schema.go)，要求内嵌迁移与数据库双向同集、逐项校验和一致。旧镜像在新库上重启会校验失败。
3. 复跑索引清单查询，按基准确认仅少这 6 个索引，保留 23 个且关键索引有效。观察写入、管理端列表延迟、锁等待和慢查询计划，核对订阅、API Key、模型与时间筛选。
4. 在 `GET /api/v1/admin/usage` 上保留原筛选和排序，用 `next_cursor` 中的值续查，省略 `page` 或传 1。核对跨页同时间戳的 ID 不重复、末页省略游标。完整参数见[功能守卫手册](PROJECT_FEATURE_TREE_AND_GUARDRAILS.md)。

## 回滚重建

确认查询计划或延迟回退需要恢复索引时，在获准的维护窗口重新完成上述检查。以下 SQL 按生产 `pg_get_indexdef` 的表、访问方法和列顺序编写，添加了并发和幂等选项。使用开启自动提交、遇错即停的会话逐条执行，禁止包入事务或作为单条多语句请求发送。重建代码仅保存在本手册，`backend/migrations/` 下的 SQL 都会自动嵌入执行。

```sql
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_usage_logs_created_model_upstream_model ON public.usage_logs USING btree (created_at, model, upstream_model);
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_usage_logs_sub_created ON public.usage_logs USING btree (subscription_id, created_at);
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_usage_logs_api_key_created_at ON public.usage_logs USING btree (api_key_id, created_at);
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_usage_logs_model ON public.usage_logs USING btree (model);
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_usage_logs_ip_address ON public.usage_logs USING btree (ip_address);
CREATE INDEX CONCURRENTLY IF NOT EXISTS idx_usage_logs_billing_type ON public.usage_logs USING btree (billing_type);
```

重建后对照变更前清单逐条核对定义、`indisvalid` 和 `indisready`，基准为 29 个索引。失败时先查同名无效索引，`IF NOT EXISTS` 会跳过已有对象。保留已应用的迁移记录，Gateway 和 Worker 继续使用迁移集兼容的镜像。
