# TTAPI 生图与生视频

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

仅在 `supports_audio: true` 时使用 `--audio=false`；报价与生成保持一致。独立配音、配乐见 `ttapi guide --topic canvas`。

```sh
ttapi video jobs --json
ttapi video get "$video_job" --json
ttapi video poster "$video_job" --out ./poster.jpg --json
ttapi video download "$video_job" --out ./clip.mp4 --json
```

提交超时、结果不明或 `poll_only` 时，只按原 ID 查询，禁止换 `Idempotency-Key` 或 `request_id` 重提。
仅在确认失败和资金状态后再讨论切换渠道。下载只用 CLI，不向外部签名 URL 转发 `Authorization`。
