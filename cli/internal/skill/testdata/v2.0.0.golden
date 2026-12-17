---
name: ttai-creative
description: 使用本机 ttai CLI 登录 TTAI 创作工作台、动态拉取实时模型/价格/版本信息、智能选择渠道并按报价生成图片/视频/配音/声纹/配乐与成片剪辑。
---

# TTAI Creative CLI Agent Skill（v2.0.0 · 跨平台与 Linux 远程设备流版）

> **核心原则**：站点支持的模型、渠道、价格与额度会随后台配置动态变化。**永远不要凭旧记忆猜测可用模型或单价**，每次任务开始前以 `ttai capabilities --json`（推荐配合 `--module <name> --compact` 控体积防截断）的实时返回为唯一真源。

## 1. 安装、环境自检、登录与动态指南

1. **检查安装**：运行 `command -v ttai`（若无交互 `PATH`，也可直接检查 `$HOME/.local/bin/ttai`）。如未安装，先确认运行环境属于用户本人且可安全保存凭据，再执行对应系统的一键安装脚本（纯静态二进制、内建 SHA-256 校验，兼容 Debian/Ubuntu/Alpine 与 `curl`/`wget`）：
   - macOS / Linux（`curl`）：
     ```sh
     (f="$(mktemp)" && trap 'rm -f "$f"' EXIT && curl -fsSL "<TTAI_BASE_URL>/cli/install.sh" -o "$f" && sh "$f")
     ```
   - Linux（仅 `wget` 的精简镜像，如已装 `ca-certificates` 的 Alpine）：
     ```sh
     (f="$(mktemp)" && trap 'rm -f "$f"' EXIT && wget -qO "$f" "<TTAI_BASE_URL>/cli/install.sh" && sh "$f")
     ```
   - Windows (PowerShell)：
     ```powershell
     irm "<TTAI_BASE_URL>/cli/install.ps1" | iex
     ```
   - 安装器会打印最终可执行文件绝对路径（默认 `$HOME/.local/bin/ttai`）；若无 `HOME`（如极简容器），可同时指定 `TTAI_INSTALL_DIR` 与绝对路径 `TTAI_CONFIG_DIR`。
2. **环境诊断与检查登录**：运行 `ttai doctor --json` 与 `ttai auth status --json`。
   - 若 `logged_in` 为 `true` 且 `refresh_uncertain` 为 `false`（`access_valid: true` 或 `can_refresh: true`），可直接调用 `ttai capabilities --json`（短效 access token 过期后 CLI 会自动安全轮换，无需重新登录）。
   - 若未登录（或 `refresh_uncertain: true`），先确认可信官方站点地址（不要沿用占位符），再按运行环境选择登录方式：
     - **远程 Linux / SSH / Docker 容器 / 云端 AI Agent（必用两阶段非阻塞设备码流）**：
       1. 发起待授权请求（默认 `--preset create` 申请只读与创作生成权限、不含删除权限；如需只读或全权限可传 `--preset read` / `--preset full` 或 `--scopes ...`）：
          ```sh
          ttai login --base-url "<TTAI_BASE_URL>" --device --no-wait --json
          ```
       2. 把返回的官方 `verification_uri`、10 位短码 `user_code`、设备名称、权限摘要与过期时间转达给用户，**停止本轮等待用户亲自在浏览器核对站点并手动输入短码批准**（严禁 Agent 自行操作用户浏览器页面，严禁打印或读取 `device-pending.json` / `device_code`）。
       3. 用户告知已批准后，在同一环境与 `TTAI_CONFIG_DIR` 下执行领取：
          ```sh
          ttai login --complete --login-id "<login_id>" --json
          ```
          确认返回 `status: "authenticated"` 后再继续调用 `capabilities`。若返回 `status: "authorization_pending"`，说明尚未批准或需按 `retry_after` 稍后再试。
     - **本机桌面环境（macOS / Windows / 带桌面浏览器 Linux）**：
       ```sh
       ttai login --base-url "<TTAI_BASE_URL>"
       ```
       拉起本机浏览器由用户本人点击一次同意授权即可。
3. **动态拉取能力与版本检查**：
   ```sh
   ttai capabilities --json
   # 推荐按模块精简查询，显著缩小输出体积、避免长上下文截断：
   ttai capabilities --module video --compact --json
   ttai capabilities --module image --compact --json
   ttai capabilities --module audio_tts,voice_clone --compact --json
   ttai me --json
   ```
   - 任意命令均可加 `-h` / `--help` 自发现完整子命令与参数（如 `ttai video --help`、`ttai video quote --help`）。
   - 若返回 `cli_release.update_available: true`（或 stderr 提示有新版），提醒用户可运行 `ttai update` 原地升级；若 `cli_release.update_required: true`，请先执行 `ttai update` 再继续。
   - 若需要同步最新使用说明或发现 `skill.version` 变化，执行 `ttai guide` 直接从服务端拉取最新指南（`ttai guide --out ./SKILL.md` 可保存本地）。

## 2. 多渠道智能选型与透明报价规范

`ttai capabilities --json`（支持 `--module <image|video|audio_tts|voice_clone|bgm|canvas>` 与 `--compact`）会实时返回每个模块的：
- `default_model`（站点动态推荐的当前可用默认模型）
- 每个模型的 `label`、`provider`、`recommended`、`tags`、`best_for`、`delegable`
- 本站真实实时售价：`site_prices`（图像各分辨率）、`video_quotes` / `video_size_quotes` / `reference_video_size_quotes`（视频按规格与时长，含参考视频价）、`unit_price` + `price_unit`（TTS 每万字 / 声纹克隆每次 / BGM 每首）及 `currency`
- `audio_tts.system_voices`（内置音色列表）与 `voice_clone` 的 `max_voices` / `used_voices` / `remaining_voices`

面对多渠道选择时，按以下 **三层决策策略** 服务用户（不要把一长串冷冰冰的模型 ID 直接甩给用户）：

1. **第 1 层 · 用户明确指定渠道/模型**（如「用 Seedance 2.5」「用 GPT Image 2.6 画海报」「用 Muse」「用 H3」）：
   - 直接命中对应可用模型 → 用精确参数执行 `quote` → 展示实际费用与余额要求，用户确认后下单。
2. **第 2 层 · 常规单次任务且未指定渠道**（如「画张配图」「配一段中文旁白」「配一首国风 BGM」）：
   - 结合任务特征、`default_model`、`recommended`、`tags`、`best_for` 与真实售价自动选出最合适的一档（例：含中文文字/海报排版选 GPT Image 2.6 Flare；常规高性价比配图选 `default_model`；中文旁白/克隆声纹选 `qwen-audio-3.1-tts-plus`；英文低成本旁白选 Gemini Flash TTS；常规短视频选 `default_model`）。
   - 执行 `quote` 后，用一句清晰的话说明：**选用模型 + 理由 + 实时报价 + 如需切换其他档位可告知**，用户确认后执行。
3. **第 3 层 · 高价、批量或多渠道价格/画质差异大的任务**（如 10 秒以上/多参考视频、批量生图、多镜头成片）：
   - 严禁替用户默默拍板。先根据 `capabilities` 中的实时售价整理 **2–3 档对比方案**（如「高性价比档 / 均衡推荐档 / 旗舰高画质档」，写清渠道、特点标签、实时单价与预估总价），让用户一眼选定后再精准 `quote` 并执行。

## 3. 安全与计费红线

- **严禁**读取、打印、上传、复制或泄露 `~/.config/ttai/credentials.json`、`device-pending.json` 或任何 `ttai_at_*` / `ttai_rt_*` / `ttai_dc_*` 令牌；严禁把凭据打包进 Docker 镜像或跨多台容器复制同一份 `credentials.json`（多实例请各自独立执行设备码授权，避免触发 Refresh Token 重放吊销）。
- **严禁**在公开日志、仓库或 Issue 中传播登录短码，严禁使用 API Key 或网页 JWT 替代 CLI OAuth。
- **严禁**向 COS 或任何外部签名 URL 转发 Bearer / Authorization 头；下载素材一律用 `ttai ... download` 命令。
- **资金规则**（以 `funding_policy` 为准）：仅 `llm` 和 `image` 支持赠金；`video`、`audio_tts`、`audio_bgm`、`voice_enroll` 强制使用**永久余额**（`permanent_balance_only`），`ttai me --json` 返回 `permanent_balance`、`bonus_balance` 与 `currency`。
- **先报价后扣费**：任何付费生成前必须用相同参数跑 `quote`（或 `--dry-run`），向用户确认费用后再提交（`/quote` 接口零扣费且不消耗付费限流桶，可自由比价）。
- **防重复扣费**：遇到 `retry_policy: "poll_only"` 或提交后网络超时/结果不明，**严禁**更换 `Idempotency-Key` 或 `request_id` 重提；只保留原 ID 查询或让用户核对。

## 4. 常用命令速查

### 生图与生视频

> **画幅与并发注意事项**：
> - 不同生图模型支持的 `aspect_ratios` 不同（例如 GPT Image 2.6 支持 `1:1 / 3:2 / 2:3 / 4:3 / 3:4 / 4:5 / 5:4` 而非 `16:9`；Gemini / 万相 / Seedream 支持 `16:9`），请以 `ttai capabilities --module image --compact --json` 返回的 `aspect_ratios` 为准。
> - 不同视频模型支持的 `sizes` 各不相同（例如 MiniMax H3 为 `1344x768` 等、Muse 为 `16:9` 等、Seedance 2.5 支持多种 `WxH`）。**请先通过 `ttai capabilities --module video --compact --json` 查看目标模型的 `sizes`、`supports_audio` 与 `max_concurrency` 再传参**，或直接省略 `--size` 由服务端自动选用该模型默认横屏规格。
> - 当前视频工作室钱包通道默认单并发（`max_concurrency: 1`），**多镜头短片请串行逐镜提交并等待完成**，避免并发触发 429。

```sh
ttai image quote --model "$image_model" --prompt "$prompt" --size 1K --json
# 单图一步生成并下载（--out / --out-dir 自动隐含 --wait；批量多图用 --out-dir）
ttai image generate --model "$image_model" --prompt "$prompt" --size 1K --out ./shot.png --json
ttai image jobs --json
ttai image items "$image_job" --json
ttai image download "$image_job" --item "$custom_id" --out ./shot.png --json
ttai image cancel "$image_job" --json

# 省略 --size 使用默认横屏规格，或按 capabilities 中该模型的 sizes 传入 --size <WxH|RATIO>
# 注：video/image quote 在本地校验完参考素材后仅传输轻量占位头，弱网下可秒级返回实时报价
ttai video quote --model "$video_model" --prompt "$prompt" --seconds 5 --json
ttai video generate --model "$video_model" --prompt "$prompt" --seconds 5 --out ./clip.mp4 --json
# 仅当目标模型 capabilities.supports_audio 为 true（如 wan/wan3.0-video）时传 --audio=false
ttai video quote --model "wan/wan3.0-video" --prompt "$prompt" --seconds 5 --audio=false --json
ttai video jobs --json
ttai video get "$video_job" --json
ttai video poster "$video_job" --out ./poster.jpg --json
ttai video download "$video_job" --out ./clip.mp4 --json
```

Seedance 系列支持 2.5（`seedance-2.5` / `seedance-2.5-portrait` 真人人脸免审 / `seedance-2.5-flash`，5–30 整秒，按秒计费）与 2.0（`seedance-2.0` / `seedance-2.0-fast` / `seedance-2.0-mini`，4–15 整秒，起步价含 4 秒 + 续秒加价）；可灵 4.5 系列支持 `kling-4.5`（4–45 整秒，480P/1080P，按秒计费，文生或首尾帧最多 2 图）与 `kling-4.5-ref`（4–45 整秒，480P/1080P，起步价含 4 秒 + 续秒加价，支持最多 6 张参考图 `--ref-image`）。上述 CC 渠道模型均支持本地文件或公网 URL，提交前请带完整素材 `quote` 并传 `--quote-id <pricing_revision>`；站点自动动态巡检上游在架规格并优先调度最优通道，若单次渠道失败并自动退款且重试仍不可用，请重新查看 `capabilities --module video --compact --json` 切换其他可用视频模型。

### AI 配音与自定义声纹

先用 `ttai tts voices --json` 查看系统内置音色（如 `Cherry`、`Ethan`、`alloy` 等）及已有自定义声纹，并检查 `capabilities --module voice_clone --json` 中的 `max_voices` / `used_voices` / `remaining_voices`（Lv.0 标准会员默认额度为 0，Lv.1–Lv.6 分别为 1–6 或按管理员配置）。仅在用户确认拥有声音样本授权后克隆。

- **TTS 字符计费提醒**：
  - 千问 3.1 TTS（`qwen-audio-3.1-tts-plus` 等 DashScope Qwen 模型）：**每个汉字按 2 字符计费**（`qwen_han2_no_ssml`）。
  - Gemini / 通用 TTS：按 Unicode 字符计 1 字符（`unicode_rune`）。
- 首次 `tts generate` 务必传 `--out` 保存文件（幂等重放不重传音频字节）；传入 `--board-id <canvas_id>` 可同时直存为画布音频资产并在 JSON 中返回 `audio_asset_id`，便于纯云端导出挂载逐镜旁白。

```sh
ttai tts voices --json
ttai tts quote --model "$tts_model" --voice "$voice_id" --text "$text" --json
ttai tts generate --model "$tts_model" --voice "$voice_id" --text "$text" --out ./narration.wav --board-id "$canvas_id" --json

ttai voice quote --model "$voice_model" --json
ttai voice clone --model "$voice_model" --file ./sample.wav --name "旁白" --language zh --json
ttai voice list --json
ttai voice get "$voice_id" --json
ttai voice update "$voice_id" --name "中文旁白" --json
ttai voice delete "$voice_id" --json
```

### AI 配乐、画布编排与成片剪辑

画布编辑本身不产生付费生成；遇到 409 版本冲突先 `canvas get` 刷新 `revision`。BGM 默认交付一首独享纯音乐（`estimated_cost == pool_miss_cost`，备胎池命中仅加速到货不改价），显式 `--mode custom_dual` 才生成双版。

```sh
ttai canvas list --json
ttai canvas create --title "分镜草稿" --json
ttai canvas get "$canvas_id" --json
ttai canvas storyboard "$canvas_id" --file ./storyboard.json --json
ttai canvas patch "$canvas_id" --file ./patch.json --json
ttai canvas bind "$canvas_id" --node "$node_id" --request-id "$request_id" --revision "$revision" --json
ttai canvas audio-upload --file ./voice_shot1.wav --board-id "$canvas_id" --kind tts --title "镜1旁白" --json
ttai canvas audio-list --board-id "$canvas_id" --json
ttai canvas audio-delete "$audio_asset_id" --json

ttai bgm catalog --json
ttai bgm quote --preset-tag guofeng-cultural --json
ttai bgm generate --preset-tag guofeng-cultural --idempotency-key "$approved_key" --wait --out ./music.mp3 --json
ttai bgm get "$asset_id" --json
ttai bgm download "$asset_id" --out ./music.mp3 --json

ttai canvas export "$canvas_id" --bgm-asset-id "$asset_id" --wait --out ./final.mp4 --json
ttai canvas export "$canvas_id" --file ./export.json --bgm-asset-id "$asset_id" --climax-shot 1 --align-climax --wait --out ./final.mp4 --json
ttai canvas exports "$canvas_id" --json
ttai canvas export-get "$canvas_id" "$export_id" --json
ttai canvas export-download "$canvas_id" "$export_id" --out ./finished.mp4 --json
```

**最小 `storyboard.json` 与 `export.json` 示例**：

```json
// storyboard.json（按分镜结构一次性落盘画布草稿；graph_version 须 >= 3，含 narration/assembly 时须为 4）
{
  "revision": 1,
  "graph_version": 4,
  "title": "极简黑色雕塑音箱 15 秒概念广告",
  "shots": [
    { "title": "镜1 · 微距纹理", "prompt": "微距推轨掠过哑光黑金属微孔，仅自然环境声，no background music", "narration": "每一道纹理，都为纯粹而生。" },
    { "title": "镜2 · 静水涟漪", "prompt": "低角度弧轨推进，镜面黑水荡起同心涟漪，仅自然环境声，no background music", "narration": "听见低频，在静水间共振。" }
  ]
}
```

```json
// export.json（纯云端多镜拼接 + 逐镜 TTS 旁白 + 独享 BGM 高潮对齐）
// 说明：canvas bind 仅用于在提交新视频前预占客户端生成的 request_id；若视频已由 `ttai video generate` 生成完成，无需再调用 bind，直接把已有 `video_id` 写入下方 `assembly.clips` 即可。
// 转场字段为 `transition`（"none" | "fade"，作用于切入该镜头的入场过渡，i>0 生效）与 `transition_ms`（毫秒）。
{
  "assembly": {
    "aspect_ratio": "16:9",
    "resolution": "720p",
    "fit_mode": "cover",
    "align_climax": true,
    "climax_shot_index": 1,
    "clips": [
      { "node_id": "<node1_uuid>", "video_id": "<video1_uuid>", "enabled": true, "video_volume": 0, "voiceover_audio_id": "<tts1_asset_uuid>", "voiceover_volume": 1.0 },
      { "node_id": "<node2_uuid>", "video_id": "<video2_uuid>", "enabled": true, "video_volume": 0, "transition": "fade", "transition_ms": 500, "voiceover_audio_id": "<tts2_asset_uuid>", "voiceover_volume": 1.0 },
      { "node_id": "<node3_uuid>", "video_id": "<video3_uuid>", "enabled": true, "video_volume": 0, "transition": "fade", "transition_ms": 500, "voiceover_audio_id": "<tts3_asset_uuid>", "voiceover_volume": 1.0 }
    ],
    "bgm": { "audio_id": "<bgm_asset_uuid>", "volume": 0.25, "fade_out_ms": 2000, "loop": true, "ducking": true }
  }
}
```

**多镜头成片音画规范**：
1. 每个镜头 Prompt 显式注明「仅自然环境声与台词，不要背景音乐（no background music）」，无对白镜头若渠道支持 `supports_audio: true` 默认传 `--audio=false`。
2. 画外音按镜头逐镜合成 TTS（推荐直接传 `tts generate --board-id "$canvas_id"`，或用 `canvas audio-upload --file ./voice.wav --board-id "$canvas_id" --kind tts` 上传）并把返回的 `audio_asset_id` 填到节点 `voiceover_audio_id` 或 `export.json` 的 `clips[i].voiceover_audio_id`。
3. 全片统一挂载一首纯音乐 BGM（默认 `0:00` 自然起播、结尾 `2.0s` 渐弱，自动 `ducking: true` 避让独立 TTS，并自动静音镜头原声以避免音轨叠撞；可用 `--video-volume 0.25` 保留轻微环境声或 `--keep-video-audio` 保留原声；`--climax-shot` 为 `assembly.clips` 的 0 基索引，不可与 `--bgm-start-offset-ms` 同用）。
