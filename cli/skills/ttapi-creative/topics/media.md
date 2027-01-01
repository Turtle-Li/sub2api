# TTAPI 生图与生视频

图片报价和生成可用 `--lane realtime|economy`，两次命令保持同一车道。省略时默认走实时链路。只有明确选择慢车道时才用 `--lane economy`，例如 `ttapi image quote --lane economy --model gpt-image-2.5-flare --prompt "台灯" --size 1K --json`。慢车道采用 OpenAI Batch 的 24 小时处理窗口，仅支持白名单 GPT Image 纯文生图和 PNG、JPEG、WebP，不接受参考图、角色、复杂度或动画参数。不可用时不会切换车道。用户价格以报价为准，默认不享受上游半价。2K/4K 按请求档位计价，超分不另收费。

生图和视频可重复传 --character @标识，先用 characters resolve 确认图序与槽位。

先查实时模型、渠道、售价、币种与 `skill.agent_policy`。未指定模型时优先推荐并调用同系列最新版本（如 `default_model` 或 `recommended: true`，价格相同时优先新版）。图片可用赠金，视频仅用永久余额；若 `ttapi me` 显示 `billing_mode: "team"`，个人余额为 0 属正常，实际是否可支付以 `quote` 返回的 `billing` 字段为准。
以下是分步示例，不是批处理脚本。每次 `generate` 前用相同模型、参数和完整素材执行零扣费 `quote`，展示总价与 `billing` 状态并等用户确认（若 `billing.sufficient: false`，转达 `billing.message`）。

```sh
ttapi capabilities --module image --compact --json
ttapi capabilities --module video --compact --json
ttapi image quote --help
ttapi video generate --help
```

## 图片

核对目标模型的 `aspect_ratios`、分辨率和 `site_prices`，不要把视频画幅套给图片。`image_size` 取实时支持值。
CLI 2.4.1 起，`image quote` 和 `image generate` 使用相同参数。GPT Image 支持 `--aspect-ratio` 取 1:1、2:3、3:2、3:4、4:3、4:5、5:4、9:16、16:9、21:9。按实时 `response_mime_types` 选择 `--format png|jpeg|jpg|webp`，默认 PNG。`--quality auto|low|medium|high` 适用于 GPT Image，2.6 另支持 xhigh 和 max。2.5 和 2.6 可选 `--complexity low|medium|high`。使用 `--background auto|opaque|transparent` 时，透明背景只支持 PNG 或 WebP。

仅 GPT Image 2.6 的 1K 纯文生图可选 `--format gif` 或 `--format svg`，不能带参考图。仅 GIF 可选 `--frame-count`（2–16）和 `--frame-duration-ms`（20–2000）。下载以实际返回格式为准，格式不符不要自动重生成。

`--out` 与 `--out-dir` 隐含等待；单图指定文件，批量用目录。查询已有结果不要再生成。

```sh
ttapi image quote --model "$image_model" --prompt "$prompt" --size "$image_size" --json
# 用户确认后
ttapi image generate --model "$image_model" --prompt "$prompt" --size "$image_size" --out ./shot.png --json
ttapi image jobs --json
ttapi image items "$image_job" --json
ttapi image download "$image_job" --item "$custom_id" --out ./shot.png --json
# 仅在用户要求取消时
ttapi image cancel "$image_job" --json
```

## 视频与参考素材

按 `sizes`、时长范围、`supports_audio` 和 `max_concurrency` 选参数。可省略 `--size` 使用模型默认规格。
多镜头默认串行提交并等完成，只有实时并发上限允许时才并发。按 `video_quotes`、`video_size_quotes` 和 `reference_video_size_quotes` 区分基础价、规格价与参考视频价。

- 文生视频不传参考素材；图生视频先区分首帧、首尾帧和参考图模式，不能把尾帧当成第二张风格参考图。
- 即梦 / Seedance 2.0、2.5 全系列：首尾帧与参考素材互斥。锁定画面和机位只传 `--first-frame` 和可选的 `--last-frame`；多图/音视频参考只用 `--ref-image`、`--ref-audio`、`--ref-video`（以模型能力为准）。`--file` 中的 `media` 同样不能混用两类角色。纯参考模式可在提示词中用「图1作为开场画面」弱引导，不保证锁帧。
- 参考图用 `--ref-image`；首尾帧、参考视频和参考音频的具体参数先查 `ttapi video quote --help` 与 `ttapi video generate --help`。核对能否混用、数量、格式和总时长。
- 使用已获授权的本地文件或渠道支持的公网 URL。图像与视频报价会先在本地校验参考素材，再传轻量占位信息；正式提交仍需原素材。
- 渠道返回 `pricing_revision` 时，提交必须带 `--quote-id <pricing_revision>`，不要用任务 ID 代替。参数、素材或报价版本变化后重新报价确认。

```sh
# 参考图示例；纯文生任务在报价和生成中同时去掉 --ref-image
ttapi video quote --model "$video_model" --prompt "$prompt" --seconds "$seconds" --ref-image ./shot.png --json
# 拿到报价中的 pricing_revision 并获用户确认后
ttapi video generate --model "$video_model" --prompt "$prompt" --seconds "$seconds" --ref-image ./shot.png --quote-id "$pricing_revision" --out ./clip.mp4 --json
```

仅在 `supports_audio: true` 时使用 `--audio=false`；报价与生成保持一致。数字人口播：Echo（`echo`）只支持视频底片，Pulse（`pulse`，默认推荐）和 Aura（`aura`）支持视频底片或单张人像；Nova（`nova`）只支持单张人像加音频，Aria（`aria`）支持单张人像（真人/虚拟）或动画/虚拟角色参考视频（≥2s，不支持真人视频）加音频，两者均默认 1080p，5–180 秒单段按秒计费，不加收长片费。详细选型与示例见 `ttapi guide --topic digital_human`。独立配音、配乐见 `ttapi guide --topic canvas`。

```sh
ttapi video jobs --json
ttapi video get "$video_job" --json
ttapi video poster "$video_job" --out ./poster.jpg --json
ttapi video download "$video_job" --out ./clip.mp4 --json
```

## 个人与团队数字资产（长期资产管理 · 临时转存 · 免上传直调）

平台将云空间分为两层：**临时创作云盘**（生图、生视频、TTS、BGM 按会员等级 7/14 天自动清理）与**长期数字资产**（永久保留、严格按等级限制总件数，适合固定数字人底片、主角三视图、常用 BGM/参考图）。

1. **先发现再调用**：生成前先查用户个人、团队自有与成员共享的长期资产，直接引用返回的 `asset://<asset_id>#<slot>`（服务端自动鉴权并从私有对象存储拉取，免重复上传）：
```sh
ttapi assets list --json
ttapi assets list --type digital_human_plate --json
ttapi assets list --type character_turnaround --scope team --json
ttapi assets get "$asset_id" --json
ttapi video quote --model "$video_model" --prompt "$prompt" --ref-video "asset://${plate_id}#plate_video" --json
ttapi image quote --model "$image_model" --prompt "$prompt" --ref "asset://${turnaround_id}#front" --json
```

2. **将 CLI 刚生成的万能底片 / 三视图 / 音频直接设为长期存储**（服务端对象存储直拷，免下载再上传；试稿默认不转存，待用户确认定稿后再转存）：
```sh
# 查看当前未过期的临时作品（含 batch_id / item_id / video_job_id / audio_asset_id）
ttapi assets ephemeral --json
# 生图结果转存为角色三视图（正面）
ttapi assets promote --from-image "$image_job" --item "$custom_id" --type character_turnaround --slot front --name "主角-标准三视图" --json
# 将同一角色的侧面/背面图追加到已有资产的新槽位（共用 1 个长期件数，不额外占额度！）
ttapi assets promote --from-image "$side_job" --item "$side_item" --asset "$turnaround_id" --slot side --json
# 生视频结果转存为数字人万能底片（或 --scope team --team-id <id> 存入团队空间）
ttapi assets promote --from-video "$video_job" --type digital_human_plate --name "主播口播万能底片" --json
# TTS / BGM 转存为长期音频资产
ttapi assets promote --from-audio "$audio_asset_id" --type audio_asset --name "品牌片头BGM" --json
# 本地已有素材直接建档上传 / 删除释放长期名额
ttapi assets create --type reference_media --name "品牌产品白底图" --file ./product.png --slot reference_image --json
ttapi assets upload "$asset_id" --slot back --file ./back.png --json
ttapi assets delete "$asset_id" --json
```


提交超时、结果不明或 `poll_only` 时，只按原 ID 查询，禁止换 `Idempotency-Key` 或 `request_id` 重提。
仅在确认失败和资金状态后再讨论切换渠道。下载只用 CLI，不向外部签名 URL 转发 `Authorization`。
