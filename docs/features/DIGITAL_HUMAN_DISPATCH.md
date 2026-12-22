# 数字人调度层（Core，默认关闭）

`OpsService.DigitalHumanDispatcher()` 返回当前 Ops 实例共享的调度器，关闭时为 nil。业务方完成授权、媒体归属与计费检查后才可调用 `Dispatch`；`digital_human` 仅在开启时进入原有 5 秒缓存的 Ops 概览，读取不会唤醒 GPU。事件环仅保留最近 64 个尝试或跳过事件，不记录 URL、输入、任务 ID、凭据或原始错误。

## 优先级与预算

- 总开关 `DIGITAL_HUMAN_ENABLED=false`。六个路由使用五个独立开关：`DIGITAL_HUMAN_{COLAB,MODAL,RUNNINGHUB,PPIO,AI302}_ENABLED`，默认均关闭；缺必要端点、凭据或工作流节点时跳过。仅使用受控 HTTPS 端点，HTTP 限显式回环测试。
- **默认算力瀑布流收口至 RunningHub（不默认往下流向高价商业兜底）**：
  - `DIGITAL_HUMAN_A1_PROVIDERS=colab_l4,modal,runninghub`：**极速口型档** `a1_latentsync` / `latentsync16`（原底片换嘴，默认 `20 steps / guidance_scale=1.5`）。
  - `DIGITAL_HUMAN_B1_PROVIDERS=colab_big,modal,runninghub`：同时承载 **灵动口播档** `b1_infinitetalk_fast`（默认 `4 steps / audio_guide_scale=1.5`）与 **旗舰精修档** `b1_infinitetalk_v2v`（默认 `6 steps / audio_guide_scale=1.5`），支持视频底片（`plate_video`）与单张人像（`portrait_image`）及标清/高清多画幅。如需临时引入 `ppio` / `ai302`，可显式覆盖环境变量。顺序严格优先，不按热度跨级或覆盖管理员配置。
- 环境变量在加载配置时读取，不监听进程外变更。对现有实例调用 `ReloadConfig` 原子切换后续请求配置，保留冷却与预算；失败不改变旧配置。已开始的请求沿用其路由和单价。`ProviderOverride` 只能选本档已配置的单个路由，不绕过预算或冷却。
- `DIGITAL_HUMAN_MODAL_MONTHLY_FREE_BUDGET_USD=28`、`DIGITAL_HUMAN_MODAL_RATE_USD_PER_SEC=0.001334`（Modal H100-80GB `$4.29/hr` + 64GiB RAM `$0.512/hr` 官方实测综合费率），支持可选 `DIGITAL_HUMAN_MODAL_BILLING_ENDPOINT_URL` 实时同步本月账单。UTC 自然月按回执到账时间累计 `billed_sec × 单价`，待结算任务按超时秒数估算并发占用，未知付费结果暂停本月 Modal 调用。

## 联调边界与 RunningHub 完整配置

凭据仅由授权进程环境注入 `DIGITAL_HUMAN_{COLAB_TOKEN,MODAL_TOKEN,RUNNINGHUB_API_KEY,PPIO_API_KEY,AI302_API_KEY}`，不写配置文件。所有 URL 和任务 ID 只在受控路径使用。

1. **Colab & Modal**：
   - Colab `/v1/digital-human/lipsync` 支持两种协议模式：`colab_protocol_mode=compat`（默认，严格对齐线上运行中的 `cvs-upscale-pool:20261220-dh` `LipsyncRequest` `extra="forbid"`，并自动对单张人像图零冷却跳过至 Modal / RunningHub I2V）与 `extended`（扩展字段模式）。
   - Colab 凭据支持直接环境变量 `DIGITAL_HUMAN_COLAB_TOKEN`，也可通过 `colab_agent_socket` + `colab_token_vault_ref` 复用既有 `/run/sub2api-upscale-vault/colab/public.sock` Vault Agent Socket（当 `colab_enabled=true` 且未单独配静态 Token 时自动继承 `image_upscale` 的 Colab BaseURL 与 Socket 配置）。
   - A1 `latentsync16` 可选配置 `colab_latentsync_bundle_url` / `colab_latentsync_bundle_sha256` 预构建权重包加速 L4 hydrate。
   - Modal 支持 200 同步直出及 202 异步提交 + 同源 `/status/{job_id}` 轮询，并验证 `output_url` 和必需的 `billed_sec`。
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
   - 默认上游超时已抬升：`runninghub_timeout_seconds=3600`（60 分钟）、`colab_request_timeout_seconds=3600`、`modal_timeout_seconds=2400`，外层执行上下文动态高于上游超时（≥90 分钟，上限 3 小时），`MediaCloud` 预签名输入/输出 URL TTL 同步抬升至 `2 小时`，避免客户端先于上游断开或签名过期。
   - 后台自动对账守护（`StartDigitalHumanReconciler`，默认每 `120s` 由 `background=active` 节点执行）：对滞留 `review` 的 RunningHub 任务只读回查 `/openapi/v2/query`（或 v1 `/status`），上游延迟 `SUCCESS` 自动补拉归档并结算，确认终态 `FAILED`/`1006` 自动全额退还用户余额并发送飞书告警（附 `taskId` 供核查 RH 币账单），同时每 30 分钟零消耗探测 `remainCoins` 并在低于 `runninghub_low_coins_threshold`（默认 `200`）时飞书预警。
4. **长视频（61–180 秒）防闪烁/防瞬移自动分段与阶梯定价**：
   - `DigitalHumanMaxSeconds=180`；超过 `long_clip_threshold_seconds`（默认 `60` 秒）时自动按阶梯计费（前 60 秒原价，超出部分默认 `long_clip_surcharge_multiplier=1.25`）。
   - 自动通过 FFmpeg `silencedetect` 在自然静音/换气处对齐帧边界切分（A1 额外对齐 16 帧 = `0.64s` 边界）：
     - **视频底片（V2V）**：先构建正放+倒放 ping-pong 连续无跳变底片，按对称重叠帧（默认 `400ms`）切片并受控并发派发（`segment_max_concurrency=2`）；
     - **单张人像（I2V）**：采用尾帧接力链式推理（从上一段静音切点处提取无损 PNG 尾帧作为下一段输入人像 + `200ms` 重叠），消除头部姿态与表情瞬移；
     - **最终合片**：统一帧率/尺寸/像素格式，经 `signalstats` 跨段亮度对齐 + `xfade=fade` 重叠平滑过渡，再一次性回灌用户原始完整音频轨，杜绝接缝闪烁、跳帧与音画漂移。
