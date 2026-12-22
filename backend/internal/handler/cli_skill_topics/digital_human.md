# TTAPI 数字人口播与对口型指南

先实时查数字人模型目录、可用画幅与最新按秒单价（模型与价格以实时返回为准）：

```sh
ttapi capabilities --module digital_human --compact --json
ttapi capabilities --module video --compact --json
ttapi assets list --type digital_human_plate --json
ttapi assets list --type character_turnaround --json
ttapi assets list --type audio_asset --json
```

数字人仅使用永久余额（`permanent_balance_only`），按驱动音频向上取整秒数计费（最低 5 秒起计，单次最长支持 180 秒；超过 60 秒自动静音分段无缝拼接，超出 60 秒部分按阶梯倍率计费）。每次生成前必须先用相同素材和参数执行 `ttapi video quote`，核对 `duration_seconds`、`estimated_max_cost`、`pricing_revision` 与 `billing` 后再确认提交。

## 1. 三档效果选型策略

| 效果档位 | 模型 ID | 支持输入形态 | 清晰度与画幅选择 | 适用场景 |
| --- | --- | --- | --- | --- |
| 极速口型档 | `dh-latentsync-lite` | **仅支持视频底片**（不支持单图） | 沿用原视频分辨率与画幅（`original` / `crop_mode: none`，原片 1080p 即出 1080p） | 已有清晰固定口播视频底片，需要最低成本大批量换台词/换口型 |
| **灵动口播档（默认推荐）** | `dh-infinitetalk-fast` | 视频底片（推荐）或单张正面人像图 | 标清：`480x480` / `448x832` / `832x480`；高清：`720x720` / `720x1280` / `1280x720`；1:1 方形可选 `avatar_square` 或 `none` | 面部表情与头部自然微动，适合知识分享、短视频口播、课程讲解与画中画头像 |
| 旗舰精修档 | `dh-infinitetalk-pro` | 视频底片（推荐）或单张正面人像图 | 标清：`480x480` / `448x832` / `832x480`；高清：`720x720` / `720x1280` / `1280x720`；1:1 方形可选 `avatar_square` 或 `none` | 高精度精修唇齿纹理、长段口播稳定无跳帧，适合商业主推与高质感正片 |

选型原则：
- **长效商用推荐万能视频底片（V2V）**：先实拍或用视频模型一次性生成 10–30 秒自然微动正脸底片，用 `ttapi assets promote --from-video <job_id> --type digital_human_plate --name "主播底片"` 存入长期资产，后续反复低价换口型，真人度与稳定性最高。
- **零门槛试用可用单张正面人像图（I2V）**：仅 `dh-infinitetalk-fast` 与 `dh-infinitetalk-pro` 支持单图直出（可复用角色三视图 `asset://<id>#front` 或人像底图 `asset://<id>#portrait_image`）；切勿把单图传给 `dh-latentsync-lite`。
- 视频底片与单张人像图**二选一**，不可同时传入；驱动音频（`--ref-audio`）为必传项（1 条）。

## 2. 标准创作与调用流程（支持 `asset://` 免上传直调）

```sh
# 方案 A：使用长期资产万能视频底片 + 驱动音频（推荐主打）
ttapi video quote \
  --model dh-infinitetalk-fast \
  --ref-video "asset://${plate_id}#plate_video" \
  --ref-audio "asset://${audio_id}#audio_file" \
  --json

# 用户确认报价与时长后提交（--prompt 可省略，或补充自然表情提示）
ttapi video generate \
  --model dh-infinitetalk-fast \
  --ref-video "asset://${plate_id}#plate_video" \
  --ref-audio "asset://${audio_id}#audio_file" \
  --quote-id "$pricing_revision" \
  --out ./talking_avatar.mp4 \
  --json
```

```sh
# 方案 B：单张正面人像图直出 + 旗舰全画幅竖屏 448x832
ttapi video quote \
  --model dh-infinitetalk-pro \
  --size 448x832 \
  --crop-mode none \
  --ref-image "asset://${turnaround_id}#front" \
  --ref-audio ./voiceover.wav \
  --json

# 用户确认后提交
ttapi video generate \
  --model dh-infinitetalk-pro \
  --size 448x832 \
  --crop-mode none \
  --ref-image "asset://${turnaround_id}#front" \
  --ref-audio ./voiceover.wav \
  --quote-id "$pricing_revision" \
  --out ./presenter_vertical.mp4 \
  --json
```

```sh
# 方案 C：极速省钱换口型（仅视频底片）
ttapi video quote --model dh-latentsync-lite --ref-video ./plate.mp4 --ref-audio ./voiceover.mp3 --json
ttapi video generate --model dh-latentsync-lite --ref-video ./plate.mp4 --ref-audio ./voiceover.mp3 --quote-id "$pricing_revision" --out ./lite_lipsync.mp4 --json
```

## 3. 音频时长、报价与故障红线

- 省略 `--seconds` 时，本地音频文件或已入库音频资产由服务端自动探测真实时长并向上取整计费（5–180 秒）；若传入外部 HTTPS 音频链接，需附带准确的 `--seconds`。
- 单次驱动音频最长支持 180 秒；超过 60 秒时，服务端会在自然静音/换气处自动分段并采用无闪烁交叉融合无缝拼接（超过 60 秒的部分默认按 ×1.25 阶梯计费，具体金额以 `ttapi video quote` 实时返回为准）。超过 180 秒请拆分多段配音后在无限画布拼接导出。
- 若参数、素材或画幅变化，必须重新执行 `ttapi video quote` 刷新 `pricing_revision` 并再次确认。
- 遇提交超时或 `poll_only`，严禁更换 `Idempotency-Key` 或 `request_id` 重提，只用 `ttapi video get <job_id>` 查询原任务状态。
