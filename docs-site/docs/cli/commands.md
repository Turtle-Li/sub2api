---
id: cli-commands
title: 核心命令全集与编排模板
category: TTAPI CLI
module: cli
summary: TTAPI CLI 全套实战命令速查：实时能力查询、零扣费 quote 报价、生图、生视频、TTS、声纹克隆、AI BGM、AI 导演与无限画布成片导出 JSON 模板。
keywords:
  - CLI 命令
  - ttapi capabilities
  - ttapi image
  - ttapi video
  - ttapi tts
  - ttapi voice
  - ttapi bgm
  - ttapi director
  - ttapi canvas
  - storyboard.json
  - export.json
audience: developer
updated_at: 2026-12-19
ai_kb: true
---

# 核心命令全集与编排模板

使用 CLI 的黄金铁律是：**先查实时能力（`capabilities`）→ 再执行零扣费报价（`quote` / `--dry-run`）→ 确认费用后再正式提交（`generate`）**。模型 ID、规格、价格和并发上限均以实时接口返回为唯一真源。

## 1. 查询实时能力、价格与账户余额

```bash
# 查询全模块或按模块精简查询（推荐 --compact 避免输出过长）
ttapi capabilities --json
ttapi capabilities --module image --compact --json
ttapi capabilities --module video --compact --json
ttapi capabilities --module audio_tts,voice_clone --compact --json
ttapi capabilities --module bgm --compact --json

# 查看当前账户永久余额、赠金、币种与默认钱包策略
ttapi me --json
```

## 2. 图像生成与下载

```bash
# 1. 零扣费报价
ttapi image quote --model "$image_model" --prompt "$prompt" --size "$image_size" --json

# 2. 确认费用后生成并等待落盘（--out 隐含等待）
ttapi image generate --model "$image_model" --prompt "$prompt" --size "$image_size" --out ./shot.png --json

# 3. 查询历史任务与下载已有结果
ttapi image jobs --json
ttapi image items "$image_job" --json
ttapi image download "$image_job" --item "$custom_id" --out ./shot.png --json
```

## 3. 视频生成与参考素材

- 渠道报价返回 `pricing_revision` 时，提交必须附带 `--quote-id <pricing_revision>`。
- Seedance 2.0/2.5 全系列中，**首尾帧（`--first-frame` / `--last-frame`）与参考素材（`--ref-image` / `--ref-audio` / `--ref-video`）互斥**。
- 仅在模型支持音频（`supports_audio: true`）且需要关闭原声时传 `--audio=false`。

```bash
# 参考图视频报价（纯文生视频去掉 --ref-image）
ttapi video quote --model "$video_model" --prompt "$prompt" --seconds 5 --ref-image ./shot.png --json

# 确认报价后提交并等待下载
ttapi video generate \
  --model "$video_model" \
  --prompt "$prompt" \
  --seconds 5 \
  --ref-image ./shot.png \
  --quote-id "$pricing_revision" \
  --out ./clip.mp4 \
  --json

# 后续查询、拉封面或重新下载
ttapi video jobs --json
ttapi video get "$video_job" --json
ttapi video poster "$video_job" --out ./poster.jpg --json
ttapi video download "$video_job" --out ./clip.mp4 --json
```

## 4. 配音 TTS、声纹克隆与 AI BGM

::: code-group
```bash [TTS 语音合成]
ttapi tts voices --json
ttapi tts quote --model "$tts_model" --voice "$voice_id" --text "$text" --json

# 首次合成务必传 --out；可附加 --board-id 直存画布
ttapi tts generate \
  --model "$tts_model" \
  --voice "$voice_id" \
  --text "$text" \
  --out ./narration.wav \
  --board-id "$canvas_id" \
  --json
```

```bash [自定义声纹克隆]
ttapi voice list --json
ttapi voice quote --model "$voice_model" --json
# 确认声音授权与费用后克隆
ttapi voice clone --model "$voice_model" --file ./sample.wav --name '旁白' --language zh --json
ttapi voice update "$voice_id" --name '中文主旁白' --json
# 删除个人声纹（团队声纹不可经 CLI 删除）
ttapi voice delete "$voice_id" --json
```

```bash [AI BGM 配乐]
ttapi bgm catalog --json
ttapi bgm quote --preset-tag "$preset_tag" --json
# 确认费用后使用固定幂等键提交（如需双版加 --mode custom_dual）
ttapi bgm generate \
  --preset-tag "$preset_tag" \
  --idempotency-key "$approved_key" \
  --wait \
  --out ./music.mp3 \
  --json
```
:::

## 5. AI 导演分镜与提示词润色

```bash
# 1. 预估分镜费用
ttapi director quote \
  --mode storyboard \
  --prompt '暴雨霓虹夜巷，黑风衣侦探发现发光怀表' \
  --preset cinematic \
  --shots 4 \
  --board-id "$canvas_id" \
  --json

# 2. 确认后直接原子写入目标画布（或改用 --out ./storyboard.json 先本地审阅）
ttapi director storyboard \
  --prompt '暴雨霓虹夜巷，黑风衣侦探发现发光怀表' \
  --preset cinematic \
  --shots 4 \
  --board-id "$canvas_id" \
  --apply \
  --json

# 3. 润色提示词或咨询剪辑节奏（先 --dry-run 预估，确认后去掉）
ttapi director optimize --prompt '咖啡杯特写' --action camera --dry-run --json
ttapi director assist --prompt '给第 2 镜增加情绪转折与运镜衔接建议' --board-id "$canvas_id" --dry-run --json
```

## 6. 画布编排与一键成片导出

```bash
# 创建与查看画布
ttapi canvas list --json
ttapi canvas create --title '产品概念短片' --json
ttapi canvas get "$canvas_id" --json

# 按 storyboard.json 写入分镜（graph_version 含旁白/编排时为 4）
ttapi canvas storyboard "$canvas_id" --file ./storyboard.json --json

# 一步导出成片（支持对齐指定镜头高潮，0 基索引）
ttapi canvas export "$canvas_id" \
  --file ./export.json \
  --bgm-asset-id "$bgm_asset_id" \
  --climax-shot 1 \
  --align-climax \
  --wait \
  --out ./final.mp4 \
  --json
```

### 最小 `export.json` 参考模板

```json
{
  "assembly": {
    "aspect_ratio": "16:9",
    "resolution": "720p",
    "fit_mode": "cover",
    "align_climax": true,
    "climax_shot_index": 1,
    "clips": [
      {
        "node_id": "<node1_uuid>",
        "video_id": "<video1_uuid>",
        "enabled": true,
        "video_volume": 0,
        "voiceover_audio_id": "<tts1_asset_uuid>",
        "voiceover_volume": 1.0
      },
      {
        "node_id": "<node2_uuid>",
        "video_id": "<video2_uuid>",
        "enabled": true,
        "video_volume": 0,
        "transition": "fade",
        "transition_ms": 500,
        "voiceover_audio_id": "<tts2_asset_uuid>",
        "voiceover_volume": 1.0
      }
    ],
    "bgm": {
      "audio_id": "<bgm_asset_uuid>",
      "volume": 0.25,
      "fade_out_ms": 2000,
      "loop": true,
      "ducking": true
    }
  }
}
```

::: info 互斥参数提醒
`--align-climax`（自动对齐高潮镜头）与手动偏移 `--bgm-start-offset-ms` 互斥，不可同时传入。
:::
