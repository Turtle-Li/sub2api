---
id: studio-digital-human
title: 数字人口播创作与调用指南
category: 创意工作台
module: studio
summary: 完整介绍 TTAPI 三档数字人口播与对口型模型矩阵（dh-latentsync-lite / dh-infinitetalk-fast / dh-infinitetalk-pro）、万能视频底片拍摄与转存规范、单图直出说明、按秒定价以及 Web / CLI / API 调用示例。
keywords:
  - 数字人
  - 口播
  - 对口型
  - 万能底片
  - 单图直出
  - dh-latentsync-lite
  - dh-infinitetalk-fast
  - dh-infinitetalk-pro
  - 圆形画中画
audience: all
updated_at: 2026-12-22
ai_kb: true
faq_pairs:
  - q: 数字人三档模型怎么选？支持单张照片吗？
    a: 档位 1（dh-latentsync-lite）仅支持视频底片、价格最低，适合大批量底片换口型；档位 2（dh-infinitetalk-fast，默认推荐）与档位 3（dh-infinitetalk-pro）均同时支持万能视频底片与单张正面人像图直出。日常画中画口播推荐 dh-infinitetalk-fast，旗舰全画幅竖屏或极致零跳帧推荐 dh-infinitetalk-pro。
  - q: 数字人如何计费？单次最长支持多少秒？
    a: 按驱动音频向上取整秒数计费，最低 5 秒起计，单次最长支持 180 秒（超过 60 秒服务端会在静音换气点自动分段并采用无闪烁交叉融合无缝拼接，超出 60 秒部分默认按 ×1.25 阶梯计费），使用永久余额（或团队公账）预冻结并在成片归档后结算，任务明确失败自动全额退还冻结金额。
---

# 数字人口播创作与调用指南

TTAPI 数字人口播能力面向短视频讲解、课程录屏画中画、带货口播与品牌虚拟主播场景，提供**三档透明按秒计费模型矩阵**，并与长期数字资产（`digital_human_plate` / `character_turnaround` / `audio_asset`）、[Video Studio](/studio/video-studio)、[无限画布](/studio/creative-canvas) 及 `ttapi` CLI 深度打通。

## 一、三档产品矩阵与定价

所有数字人模型均按**驱动音频向上取整秒数**计费（**最低 5 秒起计，单次最长 180 秒**；超过 60 秒自动静音分段无缝拼接，超出部分默认 ×1.25），费用以实时报价为准（后台支持按分组配置改价与倍率）：

| 效果档位 | 模型 ID | 输入形态 | 清晰度与画幅选择 | 建议默认单价（CNY/秒） | 典型效果与场景 |
| --- | --- | --- | --- | --- | --- |
| 档位 1 · 极速口型档 | `dh-latentsync-lite` | **仅支持视频底片（V2V）** | 沿用原片画幅与清晰度（原片 1080p 即出 1080p） | ¥0.12 / 秒 | 仅重绘嘴部区域，完整保留原视频画质与构图，适合大批量低成本换台词 |
| **档位 2 · 灵动口播档（推荐）** | `dh-infinitetalk-fast` | 视频底片（推荐）+ 单张人像图（I2V） | 标清：`480×480` / `448×832` / `832×480`<br>高清：`720×720` / `720×1280` / `1280×720`<br>（1:1 方形可选人像居中裁切或原构图） | 标清方形 ¥0.18<br>标清全画幅 / 高清方形 ¥0.22<br>720p 高清全画幅 ¥0.36 | 面部表情与头部自然微动、音画同步流畅，适合知识口播、短视频与画中画讲解 |
| 档位 3 · 旗舰精修档 | `dh-infinitetalk-pro` | 视频底片（推荐）+ 单张人像图（I2V） | 标清：`480×480` / `448×832` / `832×480`<br>高清：`720×720` / `720×1280` / `1280×720`<br>（1:1 方形可选人像居中裁切或原构图） | 标清方形 ¥0.24<br>标清全画幅 / 高清方形 ¥0.32<br>720p 高清全画幅 ¥0.48 | 高精度精修唇齿纹理与光影细节、长段口播稳定无跳帧，适合商业主推与课程正片 |

::: tip 计费与结算保障
- 数字人仅使用**永久余额**（或已授权团队公账），不支持赠金抵扣。
- 提交前系统预冻结对应秒数费用，生成完成并归档至私有云存储后扣款结算；明确失败时自动全额退还。
- 单次驱动音频支持 **5–180 秒**：60 秒以内按基础按秒单价直出；超过 60 秒自动在自然静音/换气处切分并用连续底片（或尾帧接力）与亮度对齐交叉融合无缝拼接，超出 60 秒部分默认按 ×1.25 计费。超过 180 秒建议分段配音后在无限画布中合片导出。
:::

## 二、输入形态：万能视频底片（推荐） vs 单图直出

### 1. 推荐主打：万能视频底片（V2V）
一次性实拍或使用 Seedance 等视频模型生成一段 **10–30 秒自然微动底片**，存入长期资产 `digital_human_plate`，后续无限次低成本换口型，真人质感、眨眼与呼吸节奏最自然。

**拍摄 / 生成规范建议：**
- **人物居中、正面平视**：人脸占比适中，头部轻微自然呼吸与眨眼即可，避免大幅转身、低头或频繁手部遮挡嘴部。
- **光线均匀、背景简洁**：避免逆光剪影或剧烈频闪背景，确保面部轮廓清晰。
- **静音或闭嘴微动**：实拍时保持自然放松、嘴巴微闭或轻微笑意，不要大声念无关台词，口型贴合度最高。
- **推荐格式**：MP4 / WebM，25fps，清晰度 480p–1080p 均可。

**一键转存为长期底片资产：**
- **Web 端**：在 Video Studio 成片卡片或「数字资产」页面，将满意的底片视频一键转存为「数字人底片（`digital_human_plate`）」。
- **CLI 端**：
  ```sh
  # 将刚生成的底片视频直接转存为长期资产（免下载重传）
  ttapi assets promote --from-video "$video_job_id" --type digital_human_plate --name "主播标准口播底片" --json
  # 或直接上传本地实拍底片
  ttapi assets create --type digital_human_plate --name "实拍主播底片" --file ./anchor_plate.mp4 --slot plate_video --json
  ```

### 2. 零门槛补充：单张正面人像图直出（I2V）
- **适用档位**：`dh-infinitetalk-fast` 与 `dh-infinitetalk-pro` 原生支持单张正面高清人像图直出；`dh-latentsync-lite` 仅支持视频底片。
- **素材要求**：清晰正面半身或胸像（PNG/JPEG/WebP），无遮挡五官、光线自然，可直接引用角色三视图资产 `asset://<id>#front` 或人像底图 `asset://<id>#portrait_image`。
- **使用建议**：新手试稿与快速验证推荐单图直出；长期高频商用口播推荐沉淀万能视频底片。

## 三、Web 工作台与无限画布用法

1. **Video Studio「数字人口播」模式**：
   - 打开 **Video Studio**，切换到顶部的 **「数字人口播」** Tab；
   - 选择 3 档之一，上传或从长期资产库一键选取 **视频底片 / 正面人像图**，并上传或从 **音频资产（TTS）** 选取驱动音频；
   - 选完音频后前端即时显示音频秒数与预估费用，可自由选择 **标清流畅 / 高清精锐（720p）** 清晰度以及 **9:16 竖屏 / 16:9 横屏 / 1:1 方形** 画幅（选 1:1 方形时可按需开关人像居中裁切以适配圆形画中画）；
   - 成片支持直接播放、**小圆形框贴片预览切换**、原片下载及一键转存长期资产。
2. **无限画布（Creative Canvas）节点串联**：
   - 在画布中可直接新建数字人口播草稿节点，或将上游「角色图 / 底片视频节点」与「TTS 配音音频」连入数字人节点，一键批量生成口播片段并接入整条短片合片导出流水线。

## 四、CLI 与 API 调用示例

### 1. 查询数字人模型与长期资产
```sh
# 查询实时数字人模型与报价
ttapi capabilities --module digital_human --compact --json

# 查看已有万能底片与音频资产（获取 asset:// URI）
ttapi assets list --type digital_human_plate --json
ttapi assets list --type audio_asset --json
```

### 2. CLI 万能底片 + 驱动音频（推荐主力圆形档）
```sh
# 第一步：零扣费报价（省略 --seconds 时自动按驱动音频时长向上取整）
ttapi video quote \
  --model dh-infinitetalk-fast \
  --ref-video "asset://${plate_id}#plate_video" \
  --ref-audio "asset://${audio_id}#audio_file" \
  --json

# 第二步：确认费用与 pricing_revision 后提交并等待下载
ttapi video generate \
  --model dh-infinitetalk-fast \
  --ref-video "asset://${plate_id}#plate_video" \
  --ref-audio "asset://${audio_id}#audio_file" \
  --quote-id "$pricing_revision" \
  --out ./avatar_pip.mp4 \
  --json
```

### 3. CLI 单张人像图 + 旗舰全画幅竖屏（448×832）
```sh
ttapi video quote \
  --model dh-infinitetalk-pro \
  --size 448x832 \
  --crop-mode none \
  --ref-image "asset://${turnaround_id}#front" \
  --ref-audio ./speech.wav \
  --json

ttapi video generate \
  --model dh-infinitetalk-pro \
  --size 448x832 \
  --crop-mode none \
  --ref-image "asset://${turnaround_id}#front" \
  --ref-audio ./speech.wav \
  --quote-id "$pricing_revision" \
  --out ./presenter_full.mp4 \
  --json
```

### 4. JSON API 请求体结构（`POST /api/v1/cli/v1/video/jobs/quote` 与 `/video/jobs`）
```json
{
  "model": "dh-infinitetalk-fast",
  "size": "480x480",
  "crop_mode": "avatar_square",
  "quote_id": "<64-hex pricing_revision>",
  "request_id": "<lowercase-uuid-v4>",
  "media": [
    { "type": "reference_video", "url": "asset://da_dh_xxx#plate_video" },
    { "type": "reference_audio", "url": "asset://da_au_xxx#audio_file" }
  ]
}
```
