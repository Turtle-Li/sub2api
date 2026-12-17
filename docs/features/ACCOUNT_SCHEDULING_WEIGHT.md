# 同优先级账号调度权重

本地分支 `t3/weighted-account-scheduling`，基于 `939a4d7147`。不改 Ent、SQL schema、并发上限、账务或既有会话资格。无生产变更。

## 配置

管理端在 `extra.scheduling_weight` 保存 1–10000 的整数。缺省和无效存量值按 100 参与分配；提交 `null`、空串或 0 删除该键，其他非法输入返回 400。完整和精简账号 DTO 共用 `extra`，Redis 调度投影保留此键。所有账号恢复默认值即可停用加权，无须清缓存或清除粘性。

- 单账号 PUT：仅传权重或同时传少量 `extra` 字段时按补丁合并。完整编辑表单在修改权重且包含完整 `extra` 时传 `replace_extra: true`，以保留其他可选配置通过省略删除的既有语义。未提交权重时保留原值。
- 批量编辑只在勾选时提交。批量和增量写入将清除值规范成 `null`，同一条 JSONB 合并语句只减去 `scheduling_weight`，不对其他字段做全局去空。

## 调度边界

固定参考：`Wei-Shaw/sub2api`，`v0.2.29` (`b0d97176144fddc6e860a011bb43e10397650165`)，沿用仓库 LGPL-3.0 许可及原署名。对照 `backend/internal/service/` 下的 `gateway_scheduling.go`、`openai_gateway_scheduling.go`、`gemini_messages_compat_service.go` 和 `scheduler_layered_filter_test.go`、`scheduler_shuffle_test.go`。权重为 fork 扩展，不复用高级调度的打分参数。

在原有可调度、未满载候选中，只在同优先级和适用的费率、compact、最早重置、OAuth 偏好分组内抽取。权重相同沿用既有选路；权重不同时给每个候选抽取独立的 `Exp(1) / weight`，按从小到大尝试。指数分布的无记忆性让每次移除后的下一次选择仍按剩余权重成比例。权重 300 和 100 表示新会话首选约 75% 和 25%，不承诺请求总量或 token 占比。满载、资格失效和实际抢槽失败仍可改变最终分布。

覆盖默认 OpenAI 调度（含关闭 LoadBatch 和读取负载失败）、通用网关负载感知与模型路由及其读负载失败回退、Gemini Messages 兼容选号。不改变可选的 OpenAI 高级调度器、普通/付费池隔离、旧绑定命中与排队逻辑。

## 本地验证

- `backend` 的 `./internal/service ./internal/repository ./internal/handler/admin ./internal/handler/dto`：`go test -tags=unit` 和常规 `go test` 均通过，`golangci-lint v2.14.0` 报告 0 项问题。
- `backend/internal/{service,repository,handler/admin}/account_scheduling_weight_test.go`：解析、写入、JSONB 删除、调度缓存、优先级、满载、抢槽重试、粘性。固定种子 10000 次，负载 0/0 和 20/0 时 300 权重均首选 7548 次。另有 Gemini 绑定与 OpenAI `previous_response_id` 回归。
- 前端账号组件、账号视图与词条完整性检查共 933 项通过，`pnpm check:i18n`、`pnpm typecheck`、`pnpm lint:check` 通过。全量 Vitest 5175 项通过；`forkLocaleIsolation` 冻结快照、`UsersView` 的 Pinia 初始化、`shopPaymentFeedback` 的存储断言共 15 项失败，在本分支基点导出的未改动源码中复现。新增三对文案仅在 fork 覆盖文件，不改冻结基线。
