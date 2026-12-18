# CC 视频交付与冻结处置（2026-12-18，本地待发布）

## 提交前：Seedance 素材模式

- 六个 CC Seedance 2.0 / 2.5 型号只接受纯文本、首帧（可加尾帧）或纯参考。首尾帧不能与图、音频、视频参考混用；不自动丢弃或重解释素材。纯参考模式可用「图1作为开场画面」弱引导，不保证锁帧。各型号原参考上限和计价规则不变。
- CLI 在读取素材、请求报价前检查角色；Studio、CLI HTTP 与 Bearer 在预约资金前返回 400。旧目录即使缓存了允许混传的标记，网页也不启用组合模式。已生成订单的归档、结算和查询不重新校验输入。
- 上游工作台 `create/js/api.js:159` 本地快照 SHA-256 `19cda4e7e0d128d7c6912e390b806592759b49de13991f98941de36eedf5e2ba`：发往 CC 的 `parameters` 显式带 `prompt_extend: false` 和 `watermark: false`，不是要求调用方新增参数。仅核对协议，未复制工作台代码。角色互斥由本地入口强制执行，不依赖上游纠错。

## 从生成到交付

- 可信的 SUCCEEDED 即确认成本，即使签名链接缺失也不退。同步创建成功时在同一事务绑定回执、写入成功时间并切换到 archiving。新生成并发只计未进入交付的任务；冻结资金仍计入余额与预算。
- 4 个归档 worker，租约 10 分钟。下载预算 240 秒，连续 45 秒无字节即中止；临时文件限 300,000,000 字节，核对状态、声明长度和容器头。403/404 重新获取签名；超过上海中转上限时直传 COS 分片。仅完整下载后 COS PUT 失败且不超过 50,000,000 字节可用 DB 兜底；记录 cc_video.archive_cos_fallback_db。元数据提交结果不明时不覆盖、不删除疑似已交付的对象。
- 写入凭证需持有有效租约。扣款需持有可交付凭证；先完成结算，再用独立 20 秒预算尝试海报和时长。Bearer 与数据库字节交付从 archived_at 保留 24 小时（旧行回退 created_at），Studio COS 遵循媒体保留策略。未结算的唯一成片不参与清理。
- 热重试间隔 10 秒、30 秒、1 分钟、2 分钟、5 分钟。第 6 次失败、20 分钟升级点或硬错即进入 review/archive_stalled，不扣不退。每 15 分钟冷抢救，距首次确认成功 72 小时后需人工重新入队。升级时间不是凭证或结算截止时间。

## 值班操作

1. 在冻结记录查看任务、阶段、失败码、次数和首次成功时间。Ops 按任务、规则、事故去重：2 次失败或 3 分钟未归档为 archive_slow；挂起为 archive_stalled；挂起且创建满 20 小时为 source_expiring。飞书与邮件使用既有投递队列、收件配置及静默策略；恢复归档或终态后消警。不得把上游 URL、签名、用户提示词写入告警。
2. 用户继续查询原任务。delivery_delayed 表示原任务已生成、未扣款、不可重发；下载返回 409、Retry-After: 300。CLI 使用 `ttai video get <id>` 或 `ttai video download <id> --out <path>`。
3. 确认归档条件已恢复时，管理员 POST `/api/v1/admin/users/:id/frozen-holds/retry-archive`，提交 source=cc_video、record_id（冻结记录 UUID）和可选 reason。202 仅表示入队；已持有凭证只唤醒结算。409 时先刷新状态和租约，绝不创建替代任务。
4. 只有人工核实永久丢失、仍挂起、无凭证且无活跃租约时，才可在原冻结处置接口提交 release_to_balance、confirm_unrecoverable=true 和明确理由。confirm_captured 也必须具有有效凭证。不可通过直接修改余额或任务状态处置。

## 验证边界

- 回归入口：backend/internal/service/cc_video_jobs_test.go、backend/internal/repository/cc_video_jobs_integration_test.go、backend/internal/handler/admin/cc_video_archive_test.go、backend/internal/handler/video_studio_journey_test.go、cli/internal/commands/video_recovery_test.go。
- 本地使用模拟 HTTP/COS、隔离 PG/Redis 与通知投递计划测试。上线前另验真实投递配置、临时盘空间、DB/WAL 增长、COS 读回及孤儿对象清理。不要让可自动退款的旧 worker 参与恢复；回滚先停止接单和旧作业，核对所有已生成冻结记录。
