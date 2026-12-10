---
name: sub2-creative
description: 使用本机 sub2 CLI 登录创作工作台、查询能力与余额、管理画布并按报价生成素材。
---

# Sub2 Creative CLI Agent Skill（v1.0）

## 首次使用

1. 运行 `command -v sub2`。找不到时先停下，请用户安装可信发布的 `sub2` CLI 二进制，或在项目 `cli/` 目录执行 `go install ./cmd/sub2` 并将安装目录加入 PATH。
2. 运行 `sub2 auth status --json`。若 `logged_in` 为 `false`，直接运行以下命令打开浏览器，让用户本人点击一次同意授权。若地址仍是占位符，先请用户提供可信站点地址，不要猜测。若已登录其他站点，先确认目标，不要直接操作。

   ```sh
   sub2 login --base-url "<SUB2_BASE_URL>"
   ```

3. 运行 `sub2 capabilities --json` 获取当前可用模型和能力，再运行 `sub2 me --json` 核对账户、权限与额度。以下是按需选用的命令，不是批处理脚本；将变量替换为能力清单、用户输入或前一步返回的真实值。

## 安全与计费红线

- 严禁读取、输出或上传本地凭据文件（如 `~/.config/sub2/credentials.json`）、访问令牌或刷新令牌。只能用 CLI 查询登录状态。
- 严禁向 COS 或任何外部签名 URL 转发 Bearer 或 Authorization 头；使用 CLI 下载，不要自行携带凭据跟随重定向。
- 每次付费操作先用相同参数 `quote` 或 `--dry-run`，展示费用和余额要求；用户同意后才提交一次。只有 `llm` 和 `image` 可用赠金；`video`、`audio_tts`、`voice_enroll` 强制永久余额（`permanent_balance_only`）。
- 遇到 `retry_policy: "poll_only"` 或提交结果不明，严禁更换 `Idempotency-Key` 或 `request_id` 重提。保留原操作和资源 ID，仅查询原任务；没有查询入口时请用户核对，不得重新扣费。

## 画布：编辑不等于付费生成

```sh
sub2 canvas list --json
sub2 canvas create --title "分镜草稿" --json
sub2 canvas get "$canvas_id" --json
sub2 canvas director --json
sub2 canvas update "$canvas_id" --file ./update.json --json
sub2 canvas duplicate "$canvas_id" --title "备选分镜" --json
sub2 canvas storyboard "$canvas_id" --file ./storyboard.json --json
sub2 canvas patch "$canvas_id" --file ./patch.json --json
sub2 canvas bind "$canvas_id" --node "$node_id" --request-id "$request_id" --revision "$revision" --json
sub2 canvas delete "$canvas_id" --revision "$revision" --json
```

只在用户明确要求时删除。遇到版本冲突，重新读取画布并核对并发修改，不要直接覆盖。

## 生图与生视频

```sh
sub2 image quote --model "$image_model" --prompt "$prompt" --size 1K --json
sub2 image generate --model "$image_model" --prompt "$prompt" --size 1K --wait --json
sub2 image jobs --json
sub2 image get "$image_job" --json
sub2 image items "$image_job" --json
sub2 image result-files "$image_job" --json
sub2 image download "$image_job" --item "$custom_id" --out ./shot.png --json
sub2 image cancel "$image_job" --json

sub2 video quote --model "$video_model" --prompt "$prompt" --seconds 5 --json
sub2 video generate --model "$video_model" --prompt "$prompt" --seconds 5 --wait --json
sub2 video jobs --json
sub2 video get "$video_job" --json
sub2 video poster "$video_job" --out ./poster.jpg --json
sub2 video download "$video_job" --out ./clip.mp4 --json
```

## AI 配音与自定义声纹

只在用户确认有权使用样本后克隆声纹。首次合成用 `--out` 保存音频；幂等重放可能只有元数据，不会再次返回音频。

```sh
sub2 voice quote --model "$voice_model" --json
sub2 voice clone --model "$voice_model" --file ./sample.wav --name "旁白" --language zh --json
sub2 voice list --json
sub2 voice get "$voice_id" --json
sub2 voice update "$voice_id" --name "中文旁白" --json
sub2 tts quote --model "$tts_model" --voice "$voice_id" --text "$text" --json
sub2 tts generate --model "$tts_model" --voice "$voice_id" --text "$text" --out ./narration.mp3 --json
sub2 voice delete "$voice_id" --json
```

## AI 配乐与高潮点对齐

- 目录、资产读取/下载需要 `canvas:read`；报价与生成需要显式授权 `media:audio:bgm`；创建导出需要 `canvas:write`。
- 只用永久余额。报价不是备胎池预约：`spare_pool_hit` 是查询时的库存；同时展示 `pool_miss_cost`，让用户确认最高可能费用。标准预设的独享库存命中才半价；池空则按一单全价生成。自定义一单包含两版（上游确实返回两首时），可由 `metadata.sibling_asset_id` 取得 B 版。
- `--climax-shot` 是 `assembly.clips` 的 **0 基索引**，必须指向启用镜头。渲染端按实测视频裁切、转场重叠与片尾时长计算入点。手动入点用 `--bgm-start-offset-ms`，不能与 `--align-climax` 同用。

```sh
sub2 bgm catalog --json
sub2 bgm quote --preset-tag guofeng-cultural --json
sub2 bgm generate --preset-tag guofeng-cultural --idempotency-key "$approved_key" --wait --out ./music.mp3 --json
sub2 bgm get "$asset_id" --json
sub2 bgm download "$sibling_asset_id" --out ./music-b.mp3 --json
sub2 canvas export "$canvas_id" --file ./export.json --bgm-asset-id "$asset_id" --climax-shot 2 --align-climax --json
sub2 canvas exports "$canvas_id" --json
sub2 canvas export-get "$canvas_id" "$export_id" --json
sub2 canvas export-download "$canvas_id" "$export_id" --out ./finished.mp4 --json
```

生成结果不明只查原配乐资产，切勿换幂等键重试。
