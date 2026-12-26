# 数字人调度层（Core，默认关闭）

`OpsService.DigitalHumanDispatcher()` 返回当前 Ops 实例共享的调度器，关闭时为 nil。业务方完成授权、媒体归属与计费检查后才可调用 `Dispatch`；`digital_human` 仅在开启时进入原有 5 秒缓存的 Ops 概览，读取不会唤醒 GPU。事件环仅保留最近 64 个尝试或跳过事件，不记录 URL、输入、任务 ID、凭据或原始错误。

## 媒体活动与管理员调度观测（2026-12-25）

- CLI 与 Web Studio 数字人使用 `operation=7`（`digital_human`，筛选也接受 `dh`、`7`）。`fork_202612250010` 只迁移旧 `operation=2` 且模型小写以 `dh-` 开头的记录；仅重算这些 UTC 小时、来源中的 2/7，排除状态 1、4。终态可匹配旧 2；补偿优先按用户查 Studio，再按同用户的 Studio ID、公开 ID 或内部 ID 查数字人任务。
- 每任务独立队列串行写 `active_provider`、`dispatch_stage`、`provider_started_at`、`gpu_name`、`worker_name`、`cold_start` 和 `fallback_trace`；每段另存 `active_provider/gpu_name`。分段跳次用从 0 开始的 `segment_index` 区分，同时在跑的段不会被刚结束的段覆盖。回执按原业务路径持久化；观测超时或失败不改变派发、账本、租约和结算。终态以任务 `state` 为准，单独同步展示阶段。
- 仅管理员列表批量读取调度，详情另读有序分段。处于 `pending/submitting` 的 Colab 未确认卡型时，管理员详情最多一次 GET `/v1/digital-human/status?request_id=…`，使用内部任务 UUID（分段追加 `_sNN`），1.5 秒超时、不跟随重定向、不唤醒 GPU。失败回退数据库和候选池。用户列表与统计没有内部调度对象；用户端不渲染该组件。
- A1 按渠道区分准备时间和推理速度，`s` 为音频秒数。Modal L4 预装权重，估算 `90+55s`；RunningHub 为 `60+45s`；Colab 等其他渠道的 L4/G4/A100/H100 分别为 `240+110s`、`240+75s`、`240+50s`、`240+35s`。例如 9 秒任务在 Modal L4 预计 585 秒，在 Colab L4 预计 1230 秒；冷启动和下载可能使实耗超出区间。
- B1 在 H100/A100/G4 上分别为 `90+30t`、`180+55t`、`180+85t`，RunningHub 为 `40+18t`（plus 推理项 ×0.85）。`t` 为音频秒数乘档位系数（4 步 1、6 步 1.45）及分辨率系数（480/720/1080p：1/1.65/2.4）。两档区间均为 ±20%；Colab 未知卡按通用池 A100–L4、大卡池 H100–G4 包络。未标定渠道按同档硬件范围参考，不表示实际卡型。
- A1/B1 分段长片详情按已规划的窗口及每批最慢段累加，再计 45 秒拼接；列表或尚无计划时按默认 40 秒目标估段，默认 V2V 并发 2、I2V 串行，实际队列与并发配置可能有偏差。单段剩余按渠道耗时，长片按总耗时计算。`overdue` 仅为管理员提示，不能触发重试、退款或改变计费。

## 优先级与预算

- 总开关 `DIGITAL_HUMAN_ENABLED=false`。八个路由使用七个独立开关：`DIGITAL_HUMAN_{COLAB,MODAL,RUNNINGHUB,PPIO,AI302,VIDU,HEYGEN}_ENABLED`，默认均关闭；缺必要端点、凭据或工作流节点时跳过。仅使用受控 HTTPS 端点，HTTP 限显式回环测试。
- **A1/B1 默认算力瀑布流收口至 RunningHub（不默认往下流向高价商业兜底）**：
  - `DIGITAL_HUMAN_A1_PROVIDERS=colab_l4,modal,runninghub`：**Echo** `a1_latentsync` / `latentsync16`（原底片换嘴，默认 `20 steps / guidance_scale=1.5`）。
  - `DIGITAL_HUMAN_B1_PROVIDERS=colab_big,modal,runninghub`：同时承载 **Pulse** `b1_infinitetalk_fast`（默认 `4 steps / audio_guide_scale=1.5`）与 **Aura** `b1_infinitetalk_v2v`（默认 `6 steps / audio_guide_scale=1.5`），支持视频底片（`plate_video`）与单张人像（`portrait_image`）及标清/高清多画幅。如需临时引入 `ppio` / `ai302`，可显式覆盖环境变量。顺序严格优先，不按热度跨级或覆盖管理员配置。
- 环境变量在加载配置时读取，不监听进程外变更。对现有实例调用 `ReloadConfig` 原子切换后续请求配置，保留冷却与预算；失败不改变旧配置。已开始的请求沿用其路由和单价。`ProviderOverride` 只能选本档已配置的单个路由，不绕过预算或冷却。
- `DIGITAL_HUMAN_MODAL_MONTHLY_FREE_BUDGET_USD=28`（线上可按当前剩余额度下调，如 `25`）、B1 `infinitetalk14b` 费率 `DIGITAL_HUMAN_MODAL_RATE_USD_PER_SEC=0.001334`（H100-80GB）、A1 `latentsync16` 费率固定按 L4 `$0.000270/s` 计算；支持可选 `DIGITAL_HUMAN_MODAL_BILLING_ENDPOINT_URL` 实时同步。生产调度器默认启用 **fail-closed 持久化月账本守门**：`StartDigitalHumanReconciler` 启动即刻执行一次账本同步（不等首个 60s tick），每次 Modal 准入也会校验账本健康态并在需要时同步数据库当月已结算单段/分段成本与未出账在途/`review` 任务预留占用（`QueryDigitalHumanMonthlyLedger`），账本未同步或查询失败时拒绝放行 Modal（返回 `BUDGET_LEDGER_UNSYNCED` 并安全降级至后续渠道）；准入闸门强制 `spent + max(localReserved, ledgerInFlightUSD) + newReserve <= budget`，在线结算与后台补单统一执行 70% 理论费率下限（`dhEffectiveModalCostUSD`），未知付费结果计入预留并触发重新同步；持久化账本健康且仍有余额即可继续准入，不设整月锁。

## 公开目录与计费

公共目录、模型广场、Video Studio 与创作能力按 `echo → pulse → aura → nova → aria` 展示，优先级依次为 80、85、90、95、98。`digital_human` 的默认推荐仍是 `pulse`；不可用时按 `aura → echo → nova → aria` 选择，沿用可委派优先规则。公开标签统一为「数字人 · 代号」，渠道、引擎、算力信息只供内部调度和管理员观测。下列价格为 CNY/秒的基础参考价，不覆盖分组定价和倍率；实际以提交前重新核验的报价为准。

| 代号 / ID | 输入（均需一条驱动音频） | 输出与参考价 | 长片 |
| --- | --- | --- | --- |
| Echo / `echo` | 仅视频底片，局部换口型 | 原画幅 0.12 | 同 Pulse |
| Pulse / `pulse` | 底片或单图，日常口播 | 480×480 为 0.18；448×832、832×480、720×720 为 0.22；720×1280、1280×720 为 0.36 | 默认超过 60 秒部分 ×1.25 |
| Aura / `aura` | 底片或单图，唇齿光影精修 | 同 Pulse 的三组尺寸，依次 0.24 / 0.32 / 0.48 | 同 Pulse |
| Nova / `nova` | 仅单张正面人像，真人或虚拟角色动作 | 540p / 720p / 默认 1080p，依次 0.24 / 0.36 / 0.48 | 单段线性 |
| Aria / `aria` | 单张正面人像（真人/虚拟），或动画/虚拟角色参考视频（≥2s，不支持真人视频） | 仅 1080p，0.68 | 单段线性 |

两款单段模型均支持动作提示词。`digitalHumanPricingParams` 为其返回 `180, 1`，工作台、能力接口、模型广场与公共目录均按模型返回阈值和倍率。180 秒默认画质参考金额分别为 86.40 和 122.40 CNY。

### 旧 ID 兼容与滚动升级

- `dh-latentsync-lite`、`dh-infinitetalk-fast`、`dh-infinitetalk-pro`、`dh-nova`、`dh-aria` 依次对应上述五个代号。仅在模型字段去空白、转小写后精确匹配；不处理音色字段，`echo`、`nova` 仍可作为 TTS 音色。
- 旧请求、分组白名单、模型价卡和历史回执可继续使用别名。报价按新 ID、旧 ID、分组通用档位、默认价依次查找；新任务只写新 ID。对外列表按新 ID 去重，不显示别名。查询、轮询和补偿不改写历史任务、不重发生成。
- 新写入前先应用 `fork_202612260230_digital_human_codename_ids.sql`，扩展两张任务表约束与目录函数，按需刷新新 ID 分组的价卡。保留旧 ID 约束和原账务，不自动授权、改价或回填任务。Nova / Aria 两种拼写均允许超过 60 秒的原生单段结算。

## Nova：Vidu 官方 S3 Avatar Offline（C1，默认关闭）

`nova` 对应 `c1_vidu_s3` / `vidu_s3`。只接受一张正面人像和一条驱动音频，`crop_mode=none`，5–180 秒一次提交，不切段、不经其他付费通道。需总开关、渠道开关和分组白名单同时放行。对外默认 1080p；540p / 720p / 1080p 分别映射 480p / 720p / 1080p 计费档，基础参考价 0.24 / 0.36 / 0.48 CNY 每秒，5–180 秒线性计价。实测 1080p 上游成本为 1 credit/s，不作为零售价。管理员展示 `Vidu Official (S3)`，音频 s 秒的参考耗时为 45+1.5s 至 90+2.5s 秒，另沿用统一浮动区间。前向迁移只扩展检查约束与刷新相关分组价卡，不自动授权或改价。

| 进程环境变量 | 默认值及用途 |
| --- | --- |
| `DIGITAL_HUMAN_C1_PROVIDERS` | `vidu`，不接受重复项或其他渠道 |
| `DIGITAL_HUMAN_VIDU_ENABLED` | `false` |
| `DIGITAL_HUMAN_VIDU_BASE_URL` | `https://api.vidu.cn`，仅受控 HTTPS 源站，HTTP 限本机回环测试 |
| `DIGITAL_HUMAN_VIDU_API_KEY` | 无默认值，仅受管进程注入；不写配置文件、不经普通透传 |
| `DIGITAL_HUMAN_VIDU_MODEL` | `vidu-s3` |
| `DIGITAL_HUMAN_VIDU_DEFAULT_RESOLUTION` | `1080p`，内部调用未给 TargetSize 时使用 |
| `DIGITAL_HUMAN_VIDU_POLL_INTERVAL_MILLIS` | `4000`，范围 1–60000 |
| `DIGITAL_HUMAN_VIDU_TIMEOUT_SECONDS` | `900`，范围 1–10800，仍受外层准入窗口限制 |
| `DIGITAL_HUMAN_VIDU_COOLDOWN_SECONDS` | `60`，范围 1–86400 |
| `DIGITAL_HUMAN_VIDU_LOW_CREDITS_THRESHOLD` | `200`，设 0 关闭后台余额探测 |
| `DIGITAL_HUMAN_VIDU_CREDIT_CNY_RATE` | `0.03125`，仅将上游积分折算为成本估值，非用户结算价格 |

所有 API 请求均为 `Authorization: Token <apiKey>`，不跟随重定向，回执最多 1 MiB。`POST /ent/s_avatar/offline` 传 image、audio、model、resolution 及安全的 payload；空 prompt 不传 timeline，合法 actions 对象直接转发，否则将自然语言前 2000 字包成覆盖申报时长的单个动作。取得安全 task_id 先写提交栅栏，再查结果。只有明确拒绝或确认终态失败才退费；无可靠回执、提交中断、持久化失败或成片无效均保留冻结，禁止重放。日志不含密钥、自由文本报错和媒体链接。

单次 `GET /ent/v2/tasks/{task_id}/creations` 最多 20 秒；非空 id/task_id 须一致，成功仅取合法 HTTPS 原片 url，不用水印或封面。失败却带原片、串单或状态不明均不能退款。连续瞬态异常最多容忍 10 分钟，运行中重置预算；超时带回执转 `handoff_poll`，后台每分钟只读续查。先恢复已有归档，再按终态补归档结算或解冻；长时运行与异常走飞书。独立 `GET /ent/v2/credits` 汇总套餐余额和最高并发（兼容 `concurrency_limit`、`concurrency`，取最大值），成功后 30 分钟内不重复探测。停用前先排空在途及 review 单，避免撤销凭据后无法回查。

### Manual 联调（另行授权）

在 `backend/` 下，以授权环境注入 Key；不把凭据、签名链接写入命令历史。以下三条分开运行，前两条只读。回查另需 `DIGITAL_HUMAN_VIDU_TEST_TASK_ID`。最后一条会实际消耗积分，须预先准备获准的 `DIGITAL_HUMAN_VIDU_TEST_IMAGE_URL` 和 `DIGITAL_HUMAN_VIDU_TEST_AUDIO_URL`，可选同前缀 `MODEL`、`RESOLUTION`、`PROMPT`、`SECONDS`（默认 5，按素材设置）、`SAVE_OUTPUT`（新文件路径，不覆盖）。超时先按已打印的 task_id 回查，不重新生成。

```bash
go test -count=1 -tags=manual -v ./internal/service -run '^TestViduLiveAccountProbe$'
go test -count=1 -tags=manual -v ./internal/service -run '^TestViduLiveQueryTask$'
DIGITAL_HUMAN_VIDU_LIVE_CONFIRM=1 go test -count=1 -tags=manual -timeout 20m -v ./internal/service -run '^TestViduLiveDispatch$'
```

## Aria：HeyGen v3 Avatar 6（D1，默认关闭）

`aria` → `d1_heygen_avatar6` → `heygen_avatar6`，仅走 `DIGITAL_HUMAN_D1_PROVIDERS=heygen`。总开关、渠道、端点、密钥和分组授权均满足才可下单。Aria 支持单张正面人像（真人/虚拟均可，构造 `reference_images`）及动画/虚拟/风格化角色参考视频（≥2s、≤50 MB，构造 `reference_videos`，与单图二选一，且不支持真人视频底片）；仅 1080p、`crop_mode=none`，5–180 秒原生单段。零售参考 0.68 CNY/秒，报价、冻结、参考金额及用量均不追加长片倍率（180 秒参考 122.40 CNY）。两款原生长片共用非分段归档与账本结算分支；其他超过 60 秒的任务仍须验证合片。

| 环境变量（以下均加 `DIGITAL_HUMAN_HEYGEN_` 前缀） | 默认与边界 |
| --- | --- |
| `ENABLED` / `BASE_URL` | `false` / `https://api.heygen.com`；仅受控 HTTPS 源站，HTTP 仅限回环测试 |
| `API_KEY` | 无默认值，只由受管进程环境注入 `DIGITAL_HUMAN_HEYGEN_API_KEY`，不写配置文件、不进普通透传 |
| `MODEL` / `DEFAULT_RESOLUTION` | `heygen-avatar-6-turbo` / `1080p`；不开放 2K |
| `SERVICE_TIER` / `MOTION_EXPRESSIVENESS` | 均为 `default`（不下发）；可分别选 `fast` 和 `less` |
| `POLL_INTERVAL_MILLIS` / `TIMEOUT_SECONDS` / `COOLDOWN_SECONDS` | 4000 / 900 / 60，范围分别 1–60000、1–10800、1–86400 |
| `LOW_BALANCE_USD_THRESHOLD` / `RATE_USD_PER_SEC` | 5（0 关闭探测，最高 1000000）/ 0.05（0–100）；只估算成本，fast 翻倍。按上游成片秒数，缺失时用申报音频秒数 |

- `X-Api-Key` 鉴权。`POST /v3/models/avatars` 只发一次，`motion_prompt` 上限 1200 字、`motion_expressiveness` 仅允许 `default`/`less`；非 2xx 仍先核回执，所有非空 ID 必须安全且一致，持久化后才轮询。提交返回 HTTP 422 且明确无回执时，无论 JSON 或纯文本都按 `submit / BAD_REQUEST` 释放冻结；有回执先持久化续查，冲突或疑似残缺回执仍按不确定处理。429 的整数 Retry-After 限 1–600 秒。上传后断连、歧义回执、落库失败、无效成片 URL 均不得重放或盲退。
- `GET /v3/models/videos/{video_id}` 单次上限 20 秒，连续异常预算 10 分钟，超时转后台续查。对账先查归档，再按原 ID 只读查询；确认失败才退，冲突保留冻结。管理员 ETA 为音频 s 秒对应 30+1.5s 至 90+3s 秒的参考范围，不作为超时或退款依据。
- `GET /v3/users/me` 仅解析计费信息；独立 10 秒超时与 30 分钟成功节流，钱包或有上限的 usage_based 低于阈值触发飞书告警，不把订阅积分或无上限账号当作零美元。`POST /v3/pricing/estimate` 携带 `type`、`duration_seconds` 与原 `body`，`not_estimable` 不等于免费，不触发生成。
- **线上零消耗预检已验证（2026-12-25）**：`GET /v3/users/me` 返回 `wallet` USD 余额结构；`POST /v3/pricing/estimate` 已实测 `heygen-avatar-6-turbo` 1080p（单图与视频底片同价）为 `0.05 api_credit/s`（fast 翻倍为 `0.10`）、`heygen-avatar-6` 1080p 为 `0.10 api_credit/s`；估价通过不代表可以生成。标准账户实测真人 `reference_videos` 返回 422（`realistic_human_reference_not_allowed`），适配器将其映射为受审错误码 `REALISTIC_HUMAN_VIDEO_NOT_ALLOWED` 自动释放冻结并提示仅支持动画/虚拟角色参考视频，不向前端透传上游原文。

### Manual 联调（另行授权）

在 `backend/` 单独运行 `go test -count=1 -tags=manual -timeout 20m -v ./internal/service -run '^TestHeyGenLiveAccountProbe$'`，按需替换为 `TestHeyGenLiveEstimate`、`TestHeyGenLiveQueryTask` 或 `TestHeyGenLiveDispatch`。回查需 `DIGITAL_HUMAN_HEYGEN_TEST_VIDEO_ID`；估价和生成需 `DIGITAL_HUMAN_HEYGEN_TEST_AUDIO_URL` 与同前缀 `IMAGE_URL`，可选 `SECONDS`、`PROMPT`。仅生成需要 `DIGITAL_HUMAN_HEYGEN_LIVE_CONFIRM=1`，会产生费用；`SAVE_OUTPUT` 指向不存在的本机文件。受理后只查原任务，不重复运行生成测试。

## 联调边界与 RunningHub 完整配置

凭据仅由授权进程环境注入 `DIGITAL_HUMAN_{COLAB_TOKEN,MODAL_TOKEN,RUNNINGHUB_API_KEY,PPIO_API_KEY,AI302_API_KEY,VIDU_API_KEY,HEYGEN_API_KEY}`，不写配置文件。蓝绿脚本（`deploy/sub2api-blue-green-release.sh`）在 `resolve_release_overrides` 中统一计算 7 个数字人渠道凭据和下述 3 个东京中转键的规范期望集合（合并覆盖、源容器继承、显式撤销 `SUB2API_DIGITAL_HUMAN_REVOKE_KEYS` 及历史隔离回滚保护），拒绝 CR/LF、禁止日志回显，并在容器复用前对全部 10 键（含未覆盖的继承键）执行存在/缺失/唯一/等值校验。回滚流程仅恢复目标历史容器自身环境；紧急凭据吊销须通过显式正向 `SUB2API_DIGITAL_HUMAN_REVOKE_KEYS` + 重建容器执行，两者职责分离。`sub2api-worker` 刻意继承这些凭据用于 `StartDigitalHumanReconciler` 只读对账（`/status/{job_id}`、RunningHub 与 Vidu 查询），且剥离 Gateway 专用 Vault 凭据。所有 URL 和任务 ID 只在受控路径使用。

1. **Colab & Modal**：
   - Colab `/v1/digital-human/lipsync` 支持两种协议模式：`colab_protocol_mode=compat`（默认，对齐旧 `extra="forbid"` 协议）与 `extended`（推荐线上启用，支持单图、画幅裁剪与 `gpu_tier` 路由；两种模式均在发往 Colab 前严格校验 `output_put_url` 并按 Pydantic 边界 clamp `guidance_scale`/`inference_steps`/`fps`/`boot_timeout_seconds`/`prompt`/`request_id`）。Colab 节点已移除慢速 `T4` 降级（仅走 `L4,A100:highmem,A100,G4,H100`），任务从入队起贯彻单一 `deadline`（扣除排队/冷启/下载/推理/上传时间，超时即硬终止）并对日志与异常中的预签名 URL 执行统一脱敏；仅当本轮分配了每尝试独立 `output_put_url` staging key 时，Colab 5xx/超时后才允许切换至后续渠道，防止迟到的 Colab 上传覆盖 Modal 成片。
   - Colab 凭据支持直接环境变量 `DIGITAL_HUMAN_COLAB_TOKEN`，也可通过 `colab_agent_socket` + `colab_token_vault_ref` 复用既有 `/run/sub2api-upscale-vault/colab/public.sock` Vault Agent Socket（仅当数字人 BaseURL 留空或与超分同源时，加载和热更新才继承超分 Socket 与引用；共享 Socket 未配时归一到 `/run/sub2api-upscale-vault/public.sock`。独立域名须自行配置，动态 bearer 不得出现在任务 ID 中）。
   - A1 `latentsync16` 可选配置 `colab_latentsync_bundle_url` / `colab_latentsync_bundle_sha256` 预构建权重包加速 L4 hydrate。
   - Modal 同时承载 A1 `latentsync16`（L4）与 B1 `infinitetalk14b`（H100），支持 200 同步直出及 202 异步提交 + 同源 `/status/{job_id}` 轮询；202 拿到 `job_id` 即刻将 `(provider, native_id, staged_output_key)` 持久化落库（`onSubmission` 失败重试一次仍失败则以 `SUBMISSION_PERSIST_FAILED` 停止并转 `review` 告警，绝不吞错、绝不降级重放）。`/status/{job_id}` 仅在确认 Modal 远端执行终态异常（`RemoteError`/`ExecutionError`/`FunctionTimeoutError`/`InputCancellation`）时返回 HTTP 200 `status="failed"`，控制面/网络等瞬态错误按 `unknown` 处理，明确遗失或已过期可返回 HTTP 200 `lost`；`reconcileModalReviewJob` 仅按已持久化的 `staged_output_key` 校验归属并从私有 staging 归档（绝不从外部 URL 猜测路径、绝不回退公网 GET），补单同样强制校验 `bytes > 0` 与 64-hex `sha256`。Modal `LatentSync` 权重仅由 `max_containers=1` 的纯 CPU `prepare_latentsync_weights` 写入共享 Volume 并记录资产清单与 commit 标记，L4/H100 worker 以只读模式启动，`/health` 真实校验 Volume reload 与双引擎权重就绪状态（异常返回 HTTP 503）。
2. **RunningHub（支持 v1 / v2、Workflow / AI 应用、三档双形态与媒体自动上传）**：
   - 基础与协议开关：
     - `DIGITAL_HUMAN_RUNNINGHUB_ENABLED=true`
     - `DIGITAL_HUMAN_RUNNINGHUB_API_KEY=<密钥>`（仅进程环境注入）
     - `DIGITAL_HUMAN_RUNNINGHUB_BASE_URL=https://www.runninghub.ai`（推荐国际站，与海外服务器链路直连且单价略优；国内站为 `https://www.runninghub.cn`）
     - `DIGITAL_HUMAN_RUNNINGHUB_API_MODE=v2`（默认 `v1` 兼容旧配置；推荐线上使用 `v2`，走 `Authorization: Bearer` + `/openapi/v2/run/{workflow|ai-app}/{id}` + `/openapi/v2/query`）
     - `DIGITAL_HUMAN_RUNNINGHUB_TARGET_TYPE=workflow`（或 `ai_app`，分别对应 ComfyUI 私有工作流与封装好的 AI 应用 WebApp）
     - `DIGITAL_HUMAN_RUNNINGHUB_INSTANCE_TYPE=default`（同素材实测 24GB `default` 性价比最高：5.8s 6步 V2V 耗时 `3m10s`、扣 `31.62` 分 ≈ `¥0.31`；48GB `plus` 快 28s 但贵 14%；84GB `ultra` 未提速反贵 130%。适配器默认对 `480p` 标清使用 `default`，遇到 `720p` 高清画幅像素积 `> 480×864` 时自动升 `plus` 防 OOM）
     - `DIGITAL_HUMAN_RUNNINGHUB_UPLOAD_MEDIA=true`（标准 `LoadVideo`/`LoadImage`/`LoadAudio` 节点不认外部签名 URL 时必须开启；服务端会先拉取受控素材并上传至 `/openapi/v2/media/upload/binary` 或 `/task/openapi/upload`，把返回的 `fileName` 注入节点）
     - `DIGITAL_HUMAN_RUNNINGHUB_COOLDOWN_SECONDS=60`（遇到队列满 `421`/`TASK_QUEUE_MAXED` 或 `429`/`503` 时自动退避冷却）
   - 分档与输入形态路由（按需配置，未配置的档位或形态会零冷却跳过，不影响已配好的档位）：
     - `DIGITAL_HUMAN_RUNNINGHUB_WORKFLOW_ID`：B1 视频底片（V2V）主工作流/AI 应用 ID（Aura，且作为 Pulse 回退）
     - `DIGITAL_HUMAN_RUNNINGHUB_FAST_WORKFLOW_ID`：可选，Pulse （4 步）视频底片专用 ID
     - `DIGITAL_HUMAN_RUNNINGHUB_IMAGE_WORKFLOW_ID`：可选，B1 单张人像直出（I2V）专用 ID
     - `DIGITAL_HUMAN_RUNNINGHUB_FAST_IMAGE_WORKFLOW_ID`：可选，Pulse 单张人像专用 ID
     - `DIGITAL_HUMAN_RUNNINGHUB_A1_WORKFLOW_ID`：可选，Echo（A1，仅视频底片）专用 ID
   - 节点映射（所有节点均支持 `nodeId` 或 `nodeId:fieldName` 语法，如 `13:video`、`133:image`、`67:value`）：
     - 必配媒体节点：`DIGITAL_HUMAN_RUNNINGHUB_VIDEO_NODE_ID`（默认字段 `video`）、`DIGITAL_HUMAN_RUNNINGHUB_AUDIO_NODE_ID`（默认字段 `audio`）；单图直出需配 `DIGITAL_HUMAN_RUNNINGHUB_IMAGE_NODE_ID`（默认字段 `image`），若单图工作流与视频工作流独立部署，可分别覆写 `DIGITAL_HUMAN_RUNNINGHUB_IMAGE_AUDIO_NODE_ID` / `DIGITAL_HUMAN_RUNNINGHUB_IMAGE_WIDTH_NODE_ID` / `DIGITAL_HUMAN_RUNNINGHUB_IMAGE_HEIGHT_NODE_ID` / `DIGITAL_HUMAN_RUNNINGHUB_IMAGE_STEPS_NODE_ID` / `DIGITAL_HUMAN_RUNNINGHUB_IMAGE_PROMPT_NODE_ID` / `DIGITAL_HUMAN_RUNNINGHUB_IMAGE_AUDIO_SCALE_NODE_ID`；A1 可选覆写 `DIGITAL_HUMAN_RUNNINGHUB_A1_VIDEO_NODE_ID` / `DIGITAL_HUMAN_RUNNINGHUB_A1_AUDIO_NODE_ID`。
     - 可选参数节点：`DIGITAL_HUMAN_RUNNINGHUB_PROMPT_NODE_ID`（默认 `text`）、`DIGITAL_HUMAN_RUNNINGHUB_WIDTH_NODE_ID`（默认 `width`）、`DIGITAL_HUMAN_RUNNINGHUB_HEIGHT_NODE_ID`（默认 `height`）、`DIGITAL_HUMAN_RUNNINGHUB_STEPS_NODE_ID`（默认 `steps`）、`DIGITAL_HUMAN_RUNNINGHUB_CROP_MODE_NODE_ID`（默认 `crop_mode`）、`DIGITAL_HUMAN_RUNNINGHUB_AUDIO_SCALE_NODE_ID`（默认 `audio_guide_scale`）、`DIGITAL_HUMAN_RUNNINGHUB_FPS_NODE_ID`（默认 `fps`）。
   - 已对齐参数并保存的 RunningHub 国际站私有 ComfyUI 工作流（`BASE_URL=https://www.runninghub.ai`、`API_MODE=v2`、`TARGET_TYPE=workflow`、`UPLOAD_MEDIA=true`，匹配 `MeiGen-AI InfiniteTalk Single + Wan2.1-I2V-14B + LightX2V LoRA` 在 `ComfyUI-WanVideoWrapper` 下的实测稳定配方：`scheduler=dpm++_sde`、`shift=11`、`cfg=1`、`audio_cfg_scale=1.0`、`fps=25`、`0:00~2:00` 音频不截断；**注意**：LightX2V 为 CFG 蒸馏 LoRA，线上请勿配置 `AUDIO_SCALE_NODE_ID` 把原版脚本的 `1.5` 强灌进 ComfyUI 的 `audio_cfg_scale`，否则会触发过曝发黄）：
     - V2V 视频底片驱动（`sub2api-dh-infinitetalk-v2v`）：`2135298069787938817`（`13:video`、`32:audio`、`67:value` 宽、`68:value` 高、`10:steps` 灵动4/旗舰6、`25:positive_prompt`）；
     - I2V 单张人像直出（`sub2api-dh-infinitetalk-i2v`）：`2135299166019620866`（`133:image`、`125:audio`、`171:width` 宽、`171:height` 高、`128:steps` 灵动4/旗舰6、`135:positive_prompt`，`lora=0.8`、`colormatch=mkl`）。
   - 联调自检命令（受 `//go:build manual` 标签保护，默认单测不会触发）：
     - 0 消耗验证 Key 与余量：`DIGITAL_HUMAN_RUNNINGHUB_API_KEY=... go test -tags=manual -v -run TestRunningHubLiveAccountProbe ./internal/service`
     - 单次真机任务实测（消耗算力，需显式二次确认）：`DIGITAL_HUMAN_RUNNINGHUB_LIVE_CONFIRM=1 DIGITAL_HUMAN_RUNNINGHUB_API_KEY=... ... go test -tags=manual -v -run TestRunningHubLiveDispatch ./internal/service`
3. **防重放铁律、超时保障与自动对账**：
   - 只有明确未提交或容量拒绝才可切换（如 421 队列满、429、无回执的 Modal 纯文本 500/503、UNSUPPORTED_INPUT）。有回执优先，付费 POST 断连或结果不明绝不重发。Modal/PPIO 受理后每次 GET 独立限时 20s，间隔 5→10→15s；5xx、429、传输异常及 unknown 连续容忍 10min，queued/running/processing/uploading 等有效进度清零。HTTP 200 明确 failed、取消或确认无产出且没有 Modal 已上传证据时才直接退费，不再降级。
   - 默认 `colab_request_timeout_seconds=1020`、`modal_timeout_seconds=3300`、`runninghub_timeout_seconds=3600`。默认三渠道全开单段 2h28m（硬上限 2h51m），长片按批次估算、最多 4h。付费提交前保留完整渠道预算 + 2min，不足则 DEADLINE_INSUFFICIENT。仅 Modal 下发剩余时间减 60s 的 `deadline_sec`。Colab `compat` 和 `extended` 的 `LipsyncRequest` 都禁止此字段；由调度器 `driver.py` 在转发给 daemon 时计算，否则请求会被 422 拒绝。每次尝试重签私有输入，独立签发 3h 输出 `u<uid>/<jobID>/attempt_<tag>_a<n>_<uuid>.mp4`，禁止把其他尝试的对象或公网 URL 当成私有输出。
   - 执行实例每 60s 续约；无心跳超过 5min 时对账器用 FOR UPDATE SKIP LOCKED 接管，旧 NULL 心跳行回退原 next_poll_at / updated_at 判定。只有提交栅栏前且无回执才按未受理退费；已越栅栏而无回执须核查，绝不凭空推断未计费。有回执的单段轮询或执行超时进入 `review_reason=handoff_poll`，保留冻结、提示后台续查，不作故障报警。每分钟回查，禁止回放 POST。
   - `StartDigitalHumanReconciler` 启动即同步账本，默认每 60s 扫描，单轮及单笔领取租约各 15min。补单归档从 WithoutCancel 派生独立 10min 上下文，Copy 最多 60s。常规运行中、查询异常、人工核查按 1/5/15min 退避。余额独立探测，成功后 30min 内不重复，默认不足 200 RH 币提醒。
   - 单段 RunningHub 与 Modal 受理即落库。RunningHub 回查需所有非空 taskId 一致；成功须有有效视频，明确失败、取消、超时、过期或无冲突且无输出的 1006 才可退款。805、1504、未知错误、冲突或查询异常保留冻结并告警。Modal `lost` 或 `unknown` 超过 `created_at + executeTimeout + 2h` 时先核对本单私有输出，可信中转摘要可直接复制，否则读取并验证大小、容器、计算 SHA-256。只有无已上传证据且确无有效成片时才按 `MODAL_LOST` 退费；越权、存储不可用或归档结果不明保留冻结。已有同用户/任务/回执归档优先，校验对象路径、有效期、大小和 SHA-256 后才结算。无有效归档不能交付；数字人成片上限 300 MB。
   - **Modal v2 已上传优先**：同步或轮询 HTTP 200 的 `failed/error/cancelled/canceled/no_output` 若带 `output_uploaded:true`，按 `POST_UPLOAD_FAILURE` 保留冻结，回查视为 `unknown`。单段对账不等过期就按持久化 `staged_output_key` 校验并尝试归档，成功后结算并同步月账本。缺失、无效或存储故障均告警待重试；即使原为 `handoff_poll`，也应记录已上传证据，后续 `lost` 不得覆盖该证据或触发退款。
4. **长视频（61–180 秒）与阶梯定价**：
   - 所有订单派发前以解码后的音频样本核验时长；向上取整不得超过申报秒数，180 秒端点允许 250 ms 容器误差。Echo、Pulse、Aura 默认前 60 秒原价，超出部分按 `long_clip_surcharge_multiplier=1.25`；90 秒为 97.5 个计费秒，180 秒为 210 个。倍率 1.0 表示原价。重叠和补帧不另向用户计费。
   - 仅 A1/B1 超过分段阈值时执行以下拼接，C1/D1 均不分段，且全程原价。V2V 使用连续正反底片、默认 400 ms 重叠、并发上限默认 2；A1 含重叠的实际窗口按 16 帧补齐。I2V 使用 200 ms 重叠和尾帧接力。按帧裁剪或复制尾帧，依绝对帧位置 `xfade`，使用 `signalstats` 校正亮度，回灌母带音轨，核验音视频时长和目标尺寸。
   - 公网仅允许校验解析地址的 HTTPS，不跟随重定向；私有暂存直接读。FFmpeg/ffprobe 进程级串行，限制协议与容器，先缩放再按 ≤3 秒块倒放，concat 仅相对路径。临时工作目录按 4 GiB 检查；上线仍需目标机峰值内存、磁盘与并发实测。
5. **迁移与故障恢复（本轮本地待复审，并非上线记录）**：
   - 另批发布前按顺序核验前向迁移：`fork_202612220100_digital_human_video_jobs.sql` → `fork_202612230100_digital_human_long_clips_and_segments.sql` → `fork_202612240100_digital_human_staged_output_key.sql` → `fork_202612250010_digital_human_activity_observability.sql` → `fork_202612250100_digital_human_reliability.sql` → `fork_202612250200_digital_human_nova_aria.sql`。新版本依赖 owner_instance、heartbeat_at、failure_category、failure_stage、upstream_error_code 和 digital_human_upload_receipts；不可回删旧列或在途回执。
   - 父单保存计划和母带时长，各段单独保存渠道、回执、窗口、成本和暂存键。某段失败只停止新段，等待已派发段收口。零受理，或已受理段全部明确失败且无成功/不确定段，可整单退费；部分成功或仍不确定保留冻结、暂存并告警。补单只读观察子任务，不能凭单个回执结算父单；仅完整合片可交付。
   - 失败归因限定 upstream_capacity / upstream_runtime / transfer_network / our_code / user_input。Modal/Colab v2 只接受 `dhSafeStage`、`dhSafeUpstreamCode` 和 `dhAllowedLogErrorCodes` 的固定枚举，不保存原始异常、签名或凭据。`MODAL_NO_FACE_DETECTED` 属输入问题，提交、查询、状态、管线、权重不可用及 `COLAB_DH_DUPLICATE` 属容量问题；上传下载错误或对应的 `inftalk_*` / `latentsync_*` 阶段属传输问题，推理、编码、OOM、`MODAL_DEADLINE_EXCEEDED` 等默认属运行时问题。
   - 活动日志保留 open(1/4) 扫描，另按 `idx_media_activity_failures` 顺序有界轮扫近 30 天带资源 ID 的 review(5)，仅限操作 1/2/4/7。业务表明确结案才纠偏到 2/3；未找到、进行中、待核查均跳过，不重写为 `RECONCILE_STALE`。锁定创建时间和 ID 对应的旧 5 行，同一事务按原 UTC 创建小时冲销旧桶并计入新桶（含重复次数、金额、时长）；旧视频 2 升为数字人 7 时冲销归原视频分类。并发已结案行不重复计数。

## 东京上传与同桶归档（本地实现，默认关闭）

- `DIGITAL_HUMAN_TOKYO_INGEST_ENABLED=false` 保留 COS 直签 PUT。启用须指定 `DIGITAL_HUMAN_TOKYO_INGEST_BASE_URL`（HTTPS origin）及仅进程环境注入的 `DIGITAL_HUMAN_TOKYO_INGEST_SECRET`（至少 32 字符，禁止空白）；配置不全拒绝启用。不使用 COS 全球加速。
- `PUT /api/v1/digital-human/upload/:ticket` 不使用用户 JWT；3h HMAC-SHA256 票据绑定 user_id、job_id、attempt、stage_key、max_bytes、exp、jti。日志前隐藏票据。进程级 2 槽，私有临时目录上限 2 GiB，按 max_bytes + 1 流式限长（最多 300,000,000 字节），检验 MP4/QuickTime/WebM 容器并计算 SHA-256。数据库租约串行提交，未提交断线可重试，已提交拒绝覆盖。成功仅返回 ok、stage_key、bytes、sha256。
- 东京经现有私有 MediaCloud PUT 和 Tailnet 上海中继 /v1/objects 落 staging。单段校验 worker 的 bytes/SHA-256、有中转回执时交叉核对，优先走 S3 兼容同桶 Copy + HEAD，不为封面回读大文件。源对象缺失直接交给对账处理；其他 Copy 错误回退到同一私有 staging 的限长流式读取，复核大小与 SHA-256，禁止改用公网 URL。长片本地合片核验后直接归档，保留旧 staging 补单。RunningHub 复用上海 video fetch 灰度开关和安全回退；安全拒绝不可绕过。旧中继或未开启 fetch 仍可能走原链路。
- 边缘契约：AWS Caddy 模板的 `api`、`api-proxy`（`ttapi.cloud` 与 `turtleligpt.com`）仅对 `PUT /api/v1/digital-human/upload/*` 使用 `300MB`（`300000000` 字节，非 `300MiB`），与 `DigitalHumanUploadMaxBytes = shanghaidelivery.MaxObjectBytes` 对齐。已知 Content-Length 超限直接返回 413，流式读取同限。非 PUT 沿用默认限制，后端拒绝；Responses、`/v1/images/batches` 和默认路径仍是 `128MiB`（`134217728` 字节）。不得记录原始票据 URL。
- 上线另批：先核验迁移、上海中继与 worker，再核验边缘大小、超时、访问日志脱敏和蓝绿配置一致性。须先更新受审 Caddy 发布器，再按对应镜像提交独立发布模板；仓库对齐不代表公网已生效。回滚前停止签新票并排空在途任务和最长 3h 的票据，保留数据库及冻结记录；不得直接切掉旧票据接收方或重放任务。
