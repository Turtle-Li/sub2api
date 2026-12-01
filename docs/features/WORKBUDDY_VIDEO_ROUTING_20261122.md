# WorkBuddy 视频路由：H3 优先与独立可灵 3.0

## 模型与请求

| 工作台入口 | Sub2 模型 | 自有 WorkBuddy2API 模型 | 用户结算 |
| --- | --- | --- | --- |
| H3 | `minimax/h3` | `cn:minimax-video-h3` | 保留现有 H3 价卡。按核实的使用秒数结算，不能超过确认的报价。 |
| 可灵 3.0 | `kling-video-v3` | `cn:kling-video-v3` | 独立分组、授权和视频按秒价卡。成功时按用户确认的请求时长计费；例如选 5 秒，上游计量 6 秒仍按 5 秒结算。 |

- H3 目录、报价、作品和公开模型 ID 都不区分渠道。兼容的文生、首帧或首尾帧请求优先走自有 WorkBuddy 中转。通用 `references`（包括视频）只走 GoodPut：工作台按原顺序转发成 `media`，视频标记为 `reference_video`。不试探 WorkBuddy、不丢素材，也不换模型；没有视频时仍须按完整参数判定兼容性，部分画幅或超出中转体积限制的请求同样只走 GoodPut。`minimax/h3-fast` 不再是工作台新建选项，原公开 API 和已有作品保持独立。
- 可灵不属于 Seedance，也不套用 H3 的价卡或 GoodPut 的路由。工作台可选 5–15 秒，默认 5 秒；映射档位 `720P`，文生可传 `16:9`、`9:16`、`1:1`，图生不另传画幅；允许首帧加可选尾帧，不接受 seed 或额外参考素材。自有中转的整份 JSON 上限是 4 MiB（包含编码后的帧）。WorkBuddy 路由固定传 `enable_audio: true`、`watermark: true`。
- 既有真实样本各生成过一条 5 秒、带声音的首帧视频（H3 `768P`、可灵 `720P`）；同时使用首尾帧已验证 Sub2 到中转的字段映射，未做真实双帧生成验收。目录给出的范围和选项不是对所有组合的实单验证。
- WorkBuddy 积分是上游成本，不能换算成 Sub2 的收费或用成片播放时长反推。此前的 `0.32 点/秒` 是测算值，不是默认价，不可用于自动开通。

## 固定中转契约

参考仓库：`misakano7545/workbuddy2api-panel`，固定 revision `e2d0eb6a4039438f7ef50d2325ea80457a45d83c`。运维目标仍是自有 WorkBuddy2API，不调用 WorkBuddy/腾讯或可灵官方 API。

| 上游源文件 / 用例 | 采用的契约 |
| --- | --- |
| `internal/server/videos.go`、`videos_test.go` 的 `TestVideoUpstreamBody`、`TestVideosSubmitAsync`、`TestModelsListVideoEntries` | `POST /v1/videos/generations` 用 `wait:false`，按 `image` / `last_image` 提交（中转再翻成 `image_url` / `last_image_url`）；两个 `cn:` 模型 ID 不互换。 |
| `internal/server/videos.go` 的提交路径、`internal/server/handler.go` 的 OpenAI 错误信封 | `400/model_unavailable` 在选上游账号之前返回，`503/no_account` 只在本次一次账号都没选中时返回。其他错误不能证明未派发。 |
| `internal/upstream/videos.go` 及 `videos_test.go` 的 `TestParseVideoSubmit`、`TestParseVideoTaskDone`；`internal/server/videos_test.go` 的 `TestVideoRepeatPollKeepsUsage` | 绑定原任务查 `GET /v1/videos/{id}`，读取状态、`usage.output_video_duration` 和 `usage.credit`；成片仅从同一中转的 `/content` 获取。中转账本窗口为 12 小时。 |

上游为 MIT；Sub2 独立实现适配器，未复制或分发上游源码。后续如引入上游实质代码须保留其版权和许可声明。升级中转前应针对候选 revision 重新确认错误语义、任务及取片契约。固定版本中转自己可能换号重试，本接入只约束 **Sub2** 不在未知结果时跨渠道重发，不修改中转及其自动更新机制。

## 回退、对账与取片

- H3 可以在本地未派发，或收到中转精确的 `503/no_account` / `400/model_unavailable`、且无接单迹象时转 GoodPut。若已经写入钱包冻结，须先确认解冻成功，沿用同一个工作台任务和用户已确认的价格。GoodPut 原有价格上限仍生效。断线、超时、模糊错误、丢失回执或接单后落库失败不得自动重发；可灵没有 GoodPut 兜底。
- [迁移 295](../../backend/migrations/295_workbuddy_video_jobs.sql) 独立持久化 WorkBuddy 回执。任务按用户、原 Key（工作台钱包用零号命名空间）、分组、原 Sub2 上游账号与中转 origin 绑定。工作台只暴露自己的任务 ID、模型和已处理结果，不暴露中转原始任务 ID 或签名下载 URL。
- 后台观察完成并结算一次；状态查询、封面和取片不触发结算。明确失败退款；H3 成功但缺少可信用量或用量超过报价时进入审核，不超扣、不盲目退款。回执与成片的交付窗口为提交后 12 小时，与原 GoodPut 的窗口无关；过期仍可展示历史记录，不承诺可继续下载。请在窗口内保存成片。
- 工作台钱包作品的缓存封面也以原回执分渠道：WorkBuddy 回执按原工作台任务、用户、组、账号和中转校验，只读现有 JPEG，沿用 12 小时窗口。关掉新单的 H3 优先开关不影响存量作品；撤权、原绑定失效或已过期不再返回封面。不会为取封面改走 GoodPut、重新生成或重复扣费。

### Ops 人工对账

- 迁移 297 增加 `workbuddy_video_incident`。按原冻结任务去重，Ops 告警的 `dimensions.reservation_id` 用于对账。不能在通用告警里标记解决来跳过对账；确认接单后如又过期，同一条告警重新打开。
- `POST /api/v1/admin/ops/workbuddy-video-reviews/:id/resolve` 仅接受真人管理员 JWT，沿用已启用的 step-up。只在从原中转的调度记录或留存的终态回执**独立核实是同一次派发**后调用。提交 `evidence_ref`（不含 URL、签名、密钥或原始日志的内部凭证编号）、原 `account_id`、原 `relay_origin` 和 `outcome`。系统校验冻结记录、原任务绑定及可计费秒数；外部凭证内容由管理员核实。孤立的任务 ID、时间接近、404、超时或过期都不是证明。
- 如果收到了合法回执但两次落库都失败，Sub2 的内部日志带 `receipt_binding_sha256`；可用 `SHA-256(reservation_id + NUL + native_id)` 与从原中转查得的候选回执核对。日志不保留回执原文或取片链接；如果应答本身丢失且无法核实派发，继续保留冻结。
- `accepted` 要求 `native_id` 和仍有效的 12 小时窗口；只接回原回执，恢复正常 GET 轮询。`completed` 要求证实成功的 `native_id`，H3 传核实的 `billed_seconds`，可灵用原报价秒数（不传 `billed_seconds`）。`failed` 要求同一次派发确凿终止的 `native_id`，曾报告成功的任务不能以失败释放。`not_dispatched` 不传 `native_id`，只接受原 POST 有明确记录的 `rejection_code: no_account | model_unavailable`，且冻结单没有已绑定回执。
- 管理员 ID、动作与凭证编号和钱包变更同一事务提交，完全相同的对账请求可重试。人工终态可以依据留存的可靠证据在过期后结算或解冻，但不延长交付。无足够证据则保留冻结。接口不请求中转、不重放 POST，也不会触发 GoodPut 兜底。

## 启用与回滚

使用 [项目发布流程](../../deploy/README.md) 和私有 Registry 的 `projects/workbuddy2api.md` 核对批准的中转、注入方式及网络边界。下面只是配置示例，不含正式组 ID、密钥或价格：

```yaml
gateway:
  workbuddy_video_base_url: "https://owned-video-relay.example"
  workbuddy_video_prefer_h3: true
  workbuddy_video_kling_enabled: true
  video_studio_kling_group_id: 0 # 替换为已授权并设价的可灵专属组 ID，0 不开通
```

1. 先发布兼容迁移 295 的版本（默认 `workbuddy_video_base_url: ""`，不发新 WorkBuddy 单）；保留现有 H3 组配置和 GoodPut 账号。按项目既有出站策略允许批准的自有 origin，不放宽全局策略。Sub2 新建专用 OpenAI API Key 类型的**视频账号**：`base_url` 必须与批准的 origin 一致（可带 `/v1`），仅映射 `minimax/h3 → cn:minimax-video-h3` 和/或 `kling-video-v3 → cn:kling-video-v3`，绑定各自组。不修改已有 WorkBuddy 文本或生图账号的映射。
2. 可灵使用自己的公开 `standard` 钱包组 #49，允许媒体生成、精确白名单仅 `kling-video-v3`；可复用 H3 的 WorkBuddy 视频账号，但不复用 H3 的价格。1× 本站价为 **¥0.36/所选秒**，5 秒 ¥1.80。只有配置的组、已启用的调度、可用的映射和有效模型价卡才能形成工作台报价。普通用户不需要逐人授权，工作台可直接用钱包，Agent 则自行在「管理生视频 Key」选择渠道；限制公开组的用户仍遵守原有限制。未配置价卡、仅有组通用价或组 ID 为零时不新建。原生 `/v1/videos` 使用对应分组的有效 Key；仅工作台共享授权不授予公网 API 权限。
3. 停新单：设置 `workbuddy_video_prefer_h3: false` 和 `workbuddy_video_kling_enabled: false`。保留 origin、分组及用户授权、原 Sub2 上游账号和中转任务账本；不要先清空 URL、归属或价格相关配置。新 H3 恢复原 GoodPut 路径，现有任务仍能对账、查询和取片。
4. 排空后再移除中转配置或回退旧二进制。确认 `workbuddy_video_jobs` 无未解决的 `submitting`、`pending`、`review`，并让最后一批可下载任务的 12 小时窗口走完；审核单通过已批准的对账流程处理，不用重发或直接改动数据库清账。不删除迁移或账本记录，不恢复旧数据库快照。

## 验证

以本地假中转、假 GoodPut 和临时 PostgreSQL/Redis 校验路由、首尾帧映射、重复派发保护、钱包冻结与单次结算、任务归属、目录和历史兼容。日期为 2026-11-22 的真实首帧样本是既有证据，非本次工作台接入的付费验收。

2026-12-01，候选工作台的会话 HTTP 接口通过真实自有 WorkBuddy 中转生成了一条标准 H3 文生视频（5 秒、横屏）。使用隔离的 PostgreSQL/Redis、测试钱包和仅允许该中转的传输；没有生产钱包或 GoodPut 请求。未由客户端轮询时后台即完成一次结算；列表、详情和下载对应同一个任务，文件可完整解码。回执计量 5 秒，MP4 时长约 5.17 秒；两者不能混用。这验证候选代码与中转互通，不是生产已开通，也不是用户价格配置。`TestWorkBuddyVideoH3StudioKeepsAcceptedRouteAfterPreferenceChanges` 另覆盖接单后关闭优先路由，再提交同一请求 ID、查询和下载均不转 GoodPut、不二次冻结。
