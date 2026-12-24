# 数字人调度层（Core，默认关闭）

`OpsService.DigitalHumanDispatcher()` 返回当前 Ops 实例共享的调度器，关闭时为 nil。业务方完成授权、媒体归属与计费检查后才可调用 `Dispatch`；`digital_human` 仅在开启时进入原有 5 秒缓存的 Ops 概览，读取不会唤醒 GPU。事件环仅保留最近 64 个尝试或跳过事件，不记录 URL、输入、任务 ID、凭据或原始错误。

## 优先级与预算

- 总开关 `DIGITAL_HUMAN_ENABLED=false`。六个路由使用五个独立开关：`DIGITAL_HUMAN_{COLAB,MODAL,RUNNINGHUB,PPIO,AI302}_ENABLED`，默认均关闭；缺必要端点、凭据或工作流节点时跳过。仅使用受控 HTTPS 端点，HTTP 限显式回环测试。
- **默认算力瀑布流收口至 RunningHub（不默认往下流向高价商业兜底）**：
  - `DIGITAL_HUMAN_A1_PROVIDERS=colab_l4,modal,runninghub`：**极速口型档** `a1_latentsync` / `latentsync16`（原底片换嘴，默认 `20 steps / guidance_scale=1.5`）。
  - `DIGITAL_HUMAN_B1_PROVIDERS=colab_big,modal,runninghub`：同时承载 **灵动口播档** `b1_infinitetalk_fast`（默认 `4 steps / audio_guide_scale=1.5`）与 **旗舰精修档** `b1_infinitetalk_v2v`（默认 `6 steps / audio_guide_scale=1.5`），支持视频底片（`plate_video`）与单张人像（`portrait_image`）及标清/高清多画幅。如需临时引入 `ppio` / `ai302`，可显式覆盖环境变量。顺序严格优先，不按热度跨级或覆盖管理员配置。
- 环境变量在加载配置时读取，不监听进程外变更。对现有实例调用 `ReloadConfig` 原子切换后续请求配置，保留冷却与预算；失败不改变旧配置。已开始的请求沿用其路由和单价。`ProviderOverride` 只能选本档已配置的单个路由，不绕过预算或冷却。
- `DIGITAL_HUMAN_MODAL_MONTHLY_FREE_BUDGET_USD=28`（线上可按当前剩余额度下调，如 `25`）、B1 `infinitetalk14b` 费率 `DIGITAL_HUMAN_MODAL_RATE_USD_PER_SEC=0.001334`（H100-80GB）、A1 `latentsync16` 费率固定按 L4 `$0.000270/s` 计算；支持可选 `DIGITAL_HUMAN_MODAL_BILLING_ENDPOINT_URL` 实时同步，同时 `StartDigitalHumanReconciler` 每次巡检都会按数据库当月已结算单段/分段账本汇总（`SumDigitalHumanMonthlyCostUSD`）同步回调度器，避免重启后重置月度额度。UTC 自然月按引擎与超时硬预算闸门准入（`spent + reserved + newReserve <= budget`），结算时若 worker 回报 `estimated_cost_usd` 低于理论费率下限（70%）则按理论下限入账，未知付费结果暂停本月 Modal 调用。

## 联调边界与 RunningHub 完整配置

凭据仅由授权进程环境注入 `DIGITAL_HUMAN_{COLAB_TOKEN,MODAL_TOKEN,RUNNINGHUB_API_KEY,PPIO_API_KEY,AI302_API_KEY}`，不写配置文件。蓝绿脚本（`deploy/sub2api-blue-green-release.sh`）按非空键静默合并、拒绝 CR/LF、在容器复用前校验凭据一致性、支持 `SUB2API_DIGITAL_HUMAN_REVOKE_KEYS` 显式撤销并在历史回滚时忽略新覆盖；`sub2api-worker` 刻意继承这些凭据用于只读对账。所有 URL 和任务 ID 只在受控路径使用。

1. **Colab & Modal**：
   - Colab `/v1/digital-human/lipsync` 支持两种协议模式：`colab_protocol_mode=compat`（默认，对齐旧 `extra="forbid"` 协议）与 `extended`（推荐线上启用，支持单图、画幅裁剪与 `gpu_tier` 路由；两种模式均在发往 Colab 前严格校验 `output_put_url` 并按 Pydantic 边界 clamp `guidance_scale`/`inference_steps`/`fps`/`boot_timeout_seconds`/`prompt`/`request_id`）。Colab 节点已移除慢速 `T4` 降级（仅走 `L4,A100:highmem,A100,G4,H100`），且仅当本轮分配了每尝试独立 `output_put_url` staging key 时，Colab 5xx/超时后才允许切换至后续渠道，防止迟到的 Colab 上传覆盖 Modal 成片。
   - Colab 凭据支持直接环境变量 `DIGITAL_HUMAN_COLAB_TOKEN`，也可通过 `colab_agent_socket` + `colab_token_vault_ref` 复用既有 `/run/sub2api-upscale-vault/colab/public.sock` Vault Agent Socket（仅当数字人 BaseURL 留空或与超分同源时，加载和热更新才继承超分 Socket 与引用；共享 Socket 未配时归一到 `/run/sub2api-upscale-vault/public.sock`。独立域名须自行配置，动态 bearer 不得出现在任务 ID 中）。
   - A1 `latentsync16` 可选配置 `colab_latentsync_bundle_url` / `colab_latentsync_bundle_sha256` 预构建权重包加速 L4 hydrate。
   - Modal 同时承载 A1 `latentsync16`（L4）与 B1 `infinitetalk14b`（H100），支持 200 同步直出及 202 异步提交 + 同源 `/status/{job_id}` 轮询；202 拿到 `job_id` 即刻通过 `onSubmission` 落库，供 `reconcileModalReviewJob` 只读回查与私有 staging 归档补单（绝不重发）。Modal `LatentSync` 权重仅由纯 CPU `prepare_latentsync_weights` 写入共享 Volume，L4 worker 以只读模式启动，`/health` 真实检查两套引擎权重就绪状态。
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
     - `DIGITAL_HUMAN_RUNNINGHUB_WORKFLOW_ID`：B1 视频底片（V2V）主工作流/AI 应用 ID（旗舰档，且作为灵动档回退）
     - `DIGITAL_HUMAN_RUNNINGHUB_FAST_WORKFLOW_ID`：可选，灵动档（4 步）视频底片专用 ID
     - `DIGITAL_HUMAN_RUNNINGHUB_IMAGE_WORKFLOW_ID`：可选，B1 单张人像直出（I2V）专用 ID
     - `DIGITAL_HUMAN_RUNNINGHUB_FAST_IMAGE_WORKFLOW_ID`：可选，灵动档单张人像专用 ID
     - `DIGITAL_HUMAN_RUNNINGHUB_A1_WORKFLOW_ID`：可选，极速口型档（A1，仅视频底片）专用 ID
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
   - 只允许明确未提交或容量拒绝（如 `421` 队列满、`429`、`503`、`UNSUPPORTED_INPUT`）切换。付费 POST 断连、无法确认的回执、已受理拿到 `taskId` 后的轮询/交付异常均停止，绝不重发 `Dispatch`。
   - 默认上游超时已按串行瀑布流闭环收敛：`colab_request_timeout_seconds=2400`（40 分钟，daemon `deadline_sec=2280` 且子进程静默卡死按进程组硬杀）、`modal_timeout_seconds=2700`（45 分钟，比 Modal worker 2400s 多留 5 分钟冷启与轮询余量）、`runninghub_timeout_seconds=3600`（60 分钟）；外层单段执行预算按有效串行链叠加并封顶于 `MediaCloud` 预签名 `3 小时` TTL 内，同时付费渠道提交前必须通过剩余 deadline 充裕校验（不足直接 `DEADLINE_INSUFFICIENT` 停止，不提交半截付费任务）。每次 `output_put_url` 渠道尝试独立签发隔离 staging key，归档仅读胜出尝试的对象并强校验 `bytes` 与 `sha256`。
   - `StartDigitalHumanReconciler` 默认每 120 秒在允许共享工作的进程运行。领取条件为 `next_poll_at` 到期，`FOR UPDATE SKIP LOCKED` 租约 5 分钟；在途预约覆盖执行预算，过期未完成单仅转 `review`，不重发。运行中、查询异常和人工核查分别按 1、5、15 分钟退避。余额独立探测，成功后 30 分钟内不重复查询，默认不足 200 RH 币提醒。
   - 单段 RunningHub 受理即落库。回查需所有非空 taskId 一致；成功须有有效视频，明确失败、取消、超时、过期或无冲突且无输出的 1006 才可退款。805、1504、未知错误、冲突或查询异常保留冻结并告警。已有同用户/任务/回执归档优先，校验对象路径、有效期、大小和 SHA-256 后才结算。无有效归档不能交付；数字人成片上限 300 MB。
4. **长视频（61–180 秒）与阶梯定价**：
   - 所有订单派发前以解码后的音频样本核验时长；向上取整不得超过申报秒数，180 秒端点允许 250 ms 容器误差。默认前 60 秒原价，超出部分按 `long_clip_surcharge_multiplier=1.25`；90 秒为 97.5 个计费秒，180 秒为 210 个。倍率 1.0 表示原价。重叠和补帧不另向用户计费。
   - V2V 使用连续正反底片、默认 400 ms 重叠、并发上限默认 2；A1 含重叠的实际窗口按 16 帧补齐。I2V 使用 200 ms 重叠和尾帧接力。按帧裁剪或复制尾帧，依绝对帧位置 `xfade`，使用 `signalstats` 校正亮度，回灌母带音轨，核验音视频时长和目标尺寸。
   - 公网仅允许校验解析地址的 HTTPS，不跟随重定向；私有暂存直接读。FFmpeg/ffprobe 进程级串行，限制协议与容器，先缩放再按 ≤3 秒块倒放，concat 仅相对路径。临时工作目录按 4 GiB 检查；上线仍需目标机峰值内存、磁盘与并发实测。
5. **迁移与故障恢复（本轮本地待复审，并非上线记录）**：
   - 先 `fork_202612220100_digital_human_video_jobs.sql`，再 `fork_202612230100_digital_human_long_clips_and_segments.sql`。后者仅放宽三种数字人的工作台时长，新增父单恢复字段、到期领取索引和 `digital_human_video_segments`；其他模型仍限 120 秒。新代码依赖新表，升级前需做 PostgreSQL 集成验证。
   - 父单保存计划和母带时长，每段单独保存渠道、回执、窗口、成本和暂存键。零受理失败可退款清理；有受理或情况不明则保留冻结与暂存、飞书升级。分段或历史长单绝不按单个 taskId 交付或退款；仅持久化的完整合片可重试归档和父单结算，无合片仅观测子任务并人工处理。核查前不要删除暂存、自动重放或手动按单段结算。
