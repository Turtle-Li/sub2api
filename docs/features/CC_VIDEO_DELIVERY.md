# CC 视频交付与冻结处置（2026-12-18，本地待发布）

## 调度中心阶段 0：报价、预留与历史读取

- 新报价和预留使用 `floor-markup-30pct-v1`。按 8 位小数账本单位检查实际售价（含用户倍率）≥ 上游成本 × 1.30；成本加价率 +30% 对应会计毛利率 23.08%。支持同一模型按分辨率独立配置纯按秒 (`res`)、纯按次缓坡 (`res:base` + `res:step`) 与混合缓坡 (`res` + `res:base` + `res:step`，按 `min(per_sec * t, base + (t - min) * step)` 计费，严格单调、无硬封顶)。目录静默隐藏不达标组合；真实提交无合规候选时返回 503，不扣费、不发生成请求。已失效但仍有合规候选的报价仍返回 409。
- 发布检查按分辨率和是否有视频分别核对全部时长，逐秒取所有覆盖该秒的可用 SKU 中的最低成本审计 30% 硬地板。任一时长无合规候选阻断发布；其余 SKU 只列最低有效倍率下的合规时长。例：720p 售价 ¥0.40/s、按次成本 ¥4.20 时，5–13 秒不可走该兜底，14 秒起可走。
- 真实拦单写入 `margin_floor_blocked`（按规则默认 P0 级推送）；上游派发确认（非 `failed`）后，若实际成本高于实时目录基准主 SKU（忽略冷却）或加价率低于 50%，写入 `fallback_low_margin`（P1 级推送）。每个模型/档位/SKU 首次异步写入，后续 10 秒合并，写库瞬时失败保留计数最多重试 3 次；样本只含内部 SKU、时长、金额和比率。Ops 规则经既有飞书投递队列发送，活跃满 30 分钟且有新命中才滚动提醒，15 分钟无命中在下次扫描时解决。进程意外退出可能丢失未刷新的内存计数；信号不是账本。
- 未知 ID 容忍采用视频命名空间白名单（Go 与 PostgreSQL 共用 `VideoStudioUnknownVideoPattern` / `VideoStudioNonVideoMarkerPattern`）：仅忽略已知视频家族命名空间内的未知 ID（如 `seedance-2.6`/`vidu-2.0`/`kling-5.0`），不授予能力、不毒丸同组已有视频模型，且严格拒绝混入任何 LLM/图片模型（如 `kimi-k2`/`glm-4.6`/`grok-beta`）的分组；HiAPI 与 Muse 专组同步容忍未知视频 ID，避免误路由。新单仍须模型在售、目标在白名单且原有授权有效。已存 CC 任务用账本、内部 `lane` 或 `ccv_` 回执识别，读取仍核对用户、Key、分组及现有访问权限，不重新检查在售状态。下架不取消归档、结算、清理或已有保留期限。
- 先应用 `fork_202612181900_cc_video_margin_alerts.sql` 和 `fork_202612181901_video_studio_lane.sql`，只增带默认值的列；旧写入可省略新字段。回滚二进制保留新增列。旧二进制不执行地板且不识别新告警语义（回滚后 15 分钟内残留毛利信号会被旧版 `syncCCHealth` 归类到 `ELSE` 文案），混跑期间不能假设所有请求已受保护；后续阶段回滚应以本阶段为底线。

<details>
<summary>阶段 0 改动清单与本地验收入口</summary>

- `backend/internal/handler`：[cc_video.go](../../backend/internal/handler/cc_video.go)、[creative_canvas.go](../../backend/internal/handler/creative_canvas.go)、[creative_canvas_storyboard_media_test.go](../../backend/internal/handler/creative_canvas_storyboard_media_test.go)、[video_studio.go](../../backend/internal/handler/video_studio.go)、[video_studio_direct_test.go](../../backend/internal/handler/video_studio_direct_test.go)、[video_studio_journey_test.go](../../backend/internal/handler/video_studio_journey_test.go)。
- `backend/internal/repository`：[cc_video_jobs_integration_test.go](../../backend/internal/repository/cc_video_jobs_integration_test.go)、[cc_video_margin_test.go](../../backend/internal/repository/cc_video_margin_test.go)、[goodput_video_jobs.go](../../backend/internal/repository/goodput_video_jobs.go)、[ops_repo_video_incidents.go](../../backend/internal/repository/ops_repo_video_incidents.go)、[ops_repo_video_incidents_integration_test.go](../../backend/internal/repository/ops_repo_video_incidents_integration_test.go)、[public_video_wallets_integration_test.go](../../backend/internal/repository/public_video_wallets_integration_test.go)、[video_studio.go](../../backend/internal/repository/video_studio.go)、[video_studio_test.go](../../backend/internal/repository/video_studio_test.go)。
- `backend/internal/server/middleware`：[api_key_auth.go](../../backend/internal/server/middleware/api_key_auth.go)、[api_key_auth_cc_video_test.go](../../backend/internal/server/middleware/api_key_auth_cc_video_test.go)、[studio_agent.go](../../backend/internal/server/middleware/studio_agent.go)。
- `backend/internal/service`：[cc_video_catalog_test.go](../../backend/internal/service/cc_video_catalog_test.go)、[cc_video_health.go](../../backend/internal/service/cc_video_health.go)、[cc_video_jobs.go](../../backend/internal/service/cc_video_jobs.go)、[cc_video_jobs_test.go](../../backend/internal/service/cc_video_jobs_test.go)、[cc_video_lane_test.go](../../backend/internal/service/cc_video_lane_test.go)、[cc_video_margin_test.go](../../backend/internal/service/cc_video_margin_test.go)、[cc_video_plan.go](../../backend/internal/service/cc_video_plan.go)、[cc_video_test.go](../../backend/internal/service/cc_video_test.go)、[goodput_video_jobs.go](../../backend/internal/service/goodput_video_jobs.go)、[goodput_video_request.go](../../backend/internal/service/goodput_video_request.go)、[goodput_wan_video.go](../../backend/internal/service/goodput_wan_video.go)、[media_cloud.go](../../backend/internal/service/media_cloud.go)、[media_publish_fork.go](../../backend/internal/service/media_publish_fork.go)、[media_publish_fork_test.go](../../backend/internal/service/media_publish_fork_test.go)、[openai_gateway_service.go](../../backend/internal/service/openai_gateway_service.go)、[studio_agent.go](../../backend/internal/service/studio_agent.go)、[video_studio.go](../../backend/internal/service/video_studio.go)、[video_studio_poster.go](../../backend/internal/service/video_studio_poster.go)、[video_studio_unified_group.go](../../backend/internal/service/video_studio_unified_group.go)、[video_studio_unified_group_test.go](../../backend/internal/service/video_studio_unified_group_test.go)、[video_studio_wallet.go](../../backend/internal/service/video_studio_wallet.go)、[workbuddy_video_request.go](../../backend/internal/service/workbuddy_video_request.go)。
- `backend/migrations`：[fork_202612181900_cc_video_margin_alerts.sql](../../backend/migrations/fork_202612181900_cc_video_margin_alerts.sql)、[fork_202612181901_video_studio_lane.sql](../../backend/migrations/fork_202612181901_video_studio_lane.sql)。
- 文档：本页。仅针对阶段 0，不包含动态注册表或客户端改造。

在 `backend` 目录执行（集成测试需要可用的本机 Docker，使用隔离的 PostgreSQL 和 Redis）：

```sh
go test -race -timeout 30m ./internal/service/... ./internal/handler/... ./internal/repository/... ./internal/server/middleware ./internal/server/routes ./migrations
go test -race -tags unit -timeout 30m ./internal/service/... ./internal/handler/... ./internal/repository/... ./internal/server/middleware ./internal/server/routes -run 'Test(CCVideo|VideoStudio|CreativeCanvas|CanvasStoryboard|GoodPut.*Video|MediaPublish|StudioAgent|ServeStudioAgent|KlingVideo|HiAPIVideo|MediaCloud|OpsAlert.*(Feishu|Video)|GatewayGroupModelAllowlist_UnifiedVideoGroup)'
go test -race -tags integration -v ./internal/repository -run 'Test(CCVideoMarginHealthRollup|VideoIncidentHealthTransitions|CCVideoReservationSnapshotAndPollLease|PublishedVideoWalletsReserveWithoutPerUserGrants|VideoStudioFutureModelsAllowOnlyExistingTargets|VideoStudioReceiptIsSingleWriterOwnerBoundAndRestartSafe)$'
```

</details>

## 提交前：Seedance 素材模式

- 六个 CC Seedance 2.0 / 2.5 型号只接受纯文本、首帧（可加尾帧）或纯参考。首尾帧不能与图、音频、视频参考混用；不自动丢弃或重解释素材。纯参考模式可用「图1作为开场画面」弱引导，不保证锁帧。各型号原参考上限和计价规则不变。
- CLI 在读取素材、请求报价前检查角色；Studio、CLI HTTP 与 Bearer 在预约资金前返回 400。旧目录即使缓存了允许混传的标记，网页也不启用组合模式。已生成订单的归档、结算和查询不重新校验输入。
- 上游工作台 `create/js/api.js:159` 本地快照 SHA-256 `19cda4e7e0d128d7c6912e390b806592759b49de13991f98941de36eedf5e2ba`：发往 CC 的 `parameters` 显式带 `prompt_extend: false` 和 `watermark: false`，不是要求调用方新增参数。仅核对协议，未复制工作台代码。角色互斥由本地入口强制执行，不依赖上游纠错。

## 从生成到交付

- 可信的 SUCCEEDED 即确认成本，即使签名链接缺失也不退。同步创建成功时在同一事务绑定回执、写入成功时间并切换到 archiving。新生成并发只计未进入交付的任务；冻结资金仍计入余额与预算。
- 4 个归档 worker，租约 10 分钟。下载预算 240 秒，连续 45 秒无字节即中止；临时文件限 300,000,000 字节，核对状态、声明长度和容器头。403/404 重新获取签名；超过上海中转上限时直传 COS 分片。仅完整下载后 COS PUT 失败且不超过 50,000,000 字节可用 DB 兜底；记录 cc_video.archive_cos_fallback_db。元数据提交结果不明时不覆盖、不删除疑似已交付的对象。
- 写入凭证需持有有效租约。扣款需持有可交付凭证；先完成结算，再用独立 20 秒预算尝试海报和时长。Bearer 与数据库字节交付从 archived_at 保留 24 小时（旧行回退 created_at），Studio COS 遵循媒体保留策略。未结算的唯一成片不参与清理。
- 热重试间隔 10 秒、30 秒、1 分钟、2 分钟、5 分钟。第 6 次失败、20 分钟升级点或硬错即进入 review/archive_stalled，不扣不退。每 15 分钟冷抢救，距首次确认成功 72 小时后需人工重新入队。升级时间不是凭证或结算截止时间。

## 上海受控直拉（独立开关，默认关闭）

- 仅 COS 归档启用、命中准入、通过 HTTPS 与出站校验的任务使用。上海 `/etc/sub2api-image-delivery.conf` 推荐设 `IMAGE_DELIVERY_FETCH_ENABLED=true` 并留空 `IMAGE_DELIVERY_FETCH_ALLOWED_HOSTS=`（不再维护静态 CDN 域名白名单，改为依靠 AWS Tailnet 单源鉴权 + HTTPS 443 有效公网域名 + 内部/保留后缀拦截 + 逐跳全公网 IPv4/IPv6 DNS 校验含 NAT64/保留段与固定 IP 拨号 + 视频容器魔数嗅探 + 300 MB/并发/磁盘配额）；默认关闭（404），`IMAGE_DELIVERY_FETCH_ALLOWED_HOSTS` 仅作为可选附加限制向后兼容。只暂存视频和摘要，不留来源链接。详见 `deploy/shanghai-image-delivery/README.md`。
- AWS `/etc/sub2api-autodeploy.env` 沿用 `BATCH_IMAGE_SHANGHAI_DELIVERY_URL`，新增 `BATCH_IMAGE_SHANGHAI_VIDEO_FETCH_ENABLED=false`、`BATCH_IMAGE_SHANGHAI_VIDEO_FETCH_CANARY_USER_ID=0`。单人灰度为 false + 正数用户 ID，全量为 true + 0，回退为 false + 0。须先确认蓝绿脚本白名单、校验与容器透传均已覆盖这两个新变量；单改 env 文件不能视为已生效。不要改动图片灰度开关。
- 东京先申请暂存（270 秒），拿到摘要才签发 180 秒 PUT/HEAD 并请求发布（200 秒）。上海对账、不覆盖；东京核对两阶段回执及 COS 私读长度，Studio 复用媒体元数据写栅栏，Bearer 用独立私有键。原租约保存交付凭证后才结算，随后清理暂存；上海每分钟回收超过 30 分钟的孤儿。Studio 结算后异步读回，最多并发 2、独立 20 秒生成海报及真实时长，不阻塞交付。
- 上海 404/405 退避 5 分钟，连接或临时故障走东京原受控下载。`host_not_allowed` 只记域名并触发告警，东京仍须 `validateOutboundURL` 和仅公网拨号；先核实 CDN 归属再补白名单。`ssrf_blocked`、`invalid_url`、`too_large`、`not_video` 为硬错，禁止改道绕过。任何路径都不得记录链接、查询串或签名。

## 告警与客户端重试

- 先执行前向迁移 `fork_202612181500_video_incidents_and_health.sql` 与 `fork_202612182330_disable_admin_alert_emails.sql`。全部 `ops_alert_rules`、`ops_email_notification_config.alert.enabled` 与 `account_quota_notify_enabled` 关闭管理员提醒邮件；CC、GoodPut、WorkBuddy、HiAPI 和 Muse 任务事故及 CC 渠道健康仅经 `ops_alert_deliveries` 飞书投递队列在事件仍为 `firing` 异常态时发送（投递前已恢复 `resolved` 直接跳过）；按静默与事件去重。HiAPI、Muse 扫描复核及超时任务，管理员确认终态后消警。CC 新增提交待核实 `submit_review`、生成超过 30 分钟 `generation_stalled`、归档后 3 分钟未结算 `settle_stalled`。
- 渠道健康事件按规则、类型和维度只保留一个进行中事件。`tier_unavailable`、`model_delisted`、`model_cooldown` 仅保留目录和管理诊断，不再创建告警事件；同步时自动收口这三类旧 `firing`。价格异常随目录恢复消警；连续 3 次目录同步失败告警，成功恢复。上海拒绝域名在成功或 30 分钟无新拒绝后恢复。资金、毛利及实际交付和冻结事故不因静默停售而降级。告警只用本地模型/档位、任务标识或校验过的域名，不复制上游原文。
- 仅明确未提交或已拒绝并解冻才提示本次未扣费、`retry_after_delay`。回执不明时费用暂冻结；成片未就绪时查询原任务。两者均 `poll_only`、`resubmit_allowed=false`，不得以超时或 429 单独推断可重发。

## 值班操作

1. 在冻结记录查看任务、阶段、失败码、次数和首次成功时间。Ops 按任务、规则、事故去重：实际失败 2 次或超过 10 分钟（超出单次 9 分钟归档预算）仍未归档为 archive_slow；挂起为 archive_stalled；挂起且创建满 20 小时为 source_expiring。归档和结算类告警仅在 completed 或 failed 后消警，不能因凭证已归档而提前消警。不得把上游 URL、签名、用户提示词写入告警。
2. 用户继续查询原任务。delivery_delayed 表示原任务已生成、未扣款、不可重发；下载返回 409、Retry-After: 300。CLI 使用 `ttai video get <id>` 或 `ttai video download <id> --out <path>`。
3. 确认归档条件已恢复时，管理员 POST `/api/v1/admin/users/:id/frozen-holds/retry-archive`，提交 source=cc_video、record_id（冻结记录 UUID）和可选 reason。202 仅表示入队；已持有凭证只唤醒结算。409 时先刷新状态和租约，绝不创建替代任务。
4. 只有人工核实永久丢失、仍挂起、无凭证且无活跃租约时，才可在原冻结处置接口提交 release_to_balance、confirm_unrecoverable=true 和明确理由。confirm_captured 也必须具有有效凭证。不可通过直接修改余额或任务状态处置。

## 验证边界

- 回归入口：backend/internal/service/cc_video_jobs_test.go、backend/internal/repository/cc_video_jobs_integration_test.go、backend/internal/handler/admin/cc_video_archive_test.go、backend/internal/handler/video_studio_journey_test.go、cli/internal/commands/video_recovery_test.go。
- 本地使用模拟 HTTP/COS、隔离 PG/Redis 与通知投递计划测试。上线前另验真实投递配置、临时盘空间、DB/WAL 增长、COS 读回及孤儿对象清理。不要让可自动退款的旧 worker 参与恢复；回滚先停止接单和旧作业，核对所有已生成冻结记录。
