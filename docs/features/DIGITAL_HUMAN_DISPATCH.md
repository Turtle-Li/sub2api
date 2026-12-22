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

1. **Colab & Modal**：Colab `/v1/digital-human/lipsync` 严格对齐 `colab-video-scheduler` 的 `LipsyncRequest`；Modal 支持 200 同步直出及 202 异步提交 + 同源 `/status/{job_id}` 轮询，并验证 `output_url` 和必需的 `billed_sec`。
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
3. **防重放铁律**：只允许明确未提交或容量拒绝（如 `421` 队列满、`429`、`503`）切换。付费 POST 断连、无法确认的回执、已受理拿到 `taskId` 后的轮询/交付异常均停止，调用方必须按 `ExternalJobID` 或本地请求记录对账，绝不重发 `Dispatch`。
