---
id: studio-digital-human
title: 数字人口播创作与调用指南
category: 创意工作台
module: studio
summary: Echo、Pulse、Aura、Nova 和 Aria 的输入要求、按秒定价、视频底片与单图用法，以及 Web、CLI 和 API 示例。
keywords:
  - 数字人
  - 口播
  - 对口型
  - 万能底片
  - 单图直出
  - echo
  - pulse
  - aura
  - nova
  - aria
  - 圆形画中画
audience: all
updated_at: 2026-12-25
ai_kb: true
faq_pairs:
  - q: 五款数字人模型怎么选？支持单张照片吗？
    a: 视频保留原画质选 Echo。默认选 Pulse，重视唇齿细节选 Aura，两者接受真人/虚拟视频底片或单张人像。单张照片需要动作控制选 Nova；需要半身讲师手势，或用动画/虚拟角色参考视频（不支持真人视频）直出 1080p 选 Aria。
  - q: 数字人如何计费？单次最长支持多少秒？
    a: 按驱动音频时长向上取整，最低计 5 秒，单次最长 180 秒。Echo、Pulse、Aura 超过 60 秒自动分段拼接，仅超出部分按 ×1.25 计费。Nova、Aria 在 5–180 秒内单段直出，按秒线性计费，超过 60 秒不加价。
---

# 数字人口播创作与调用指南

TTAPI 数字人口播能力面向短视频讲解、课程录屏画中画、带货口播与品牌虚拟主播场景，提供**五款按秒计费的模型**，并与长期数字资产（`digital_human_plate` / `character_turnaround` / `audio_asset`）、[Video Studio](/studio/video-studio)、[无限画布](/studio/creative-canvas) 及 `ttapi` CLI 深度打通。

## 一、五款模型与定价

每次都需要一条驱动音频。以下是基础单价，实际费用以当前分组的实时报价为准。

| 模型 | 模型 ID | 人物素材（二选一时只传一种） | 输出规格 | 默认价（元/秒） |
| --- | --- | --- | --- | --- |
| Echo · 原画质 | `echo` | 仅视频底片 | `original`，沿用原片分辨率和构图 | 0.12 |
| Pulse · 默认推荐 | `pulse` | 底片或单张人像 | 标清方形 / 标清横竖屏或高清方形 / 高清横竖屏 | 0.18 / 0.22 / 0.36 |
| Aura · 细腻稳态 | `aura` | 底片或单张人像 | 同 Pulse，注重唇齿和光影细节 | 0.24 / 0.32 / 0.48 |
| Nova · 动作控制 | `nova` | 仅单张人像 | 540p / 720p / 1080p（默认） | 0.24 / 0.36 / 0.48 |
| Aria · 讲解手势 | `aria` | 单张人像，或动画/虚拟角色视频（≥2s，不支持真人视频） | 仅 1080p | 0.68 |

Pulse 和 Aura 标清支持 `480x480`、`448x832`、`832x480`，高清支持 `720x720`、`720x1280`、`1280x720`。只有方形输出可选 `avatar_square` 人像居中裁切；横竖屏使用 `none`。

::: tip 计费与结算保障
- 数字人仅使用**永久余额**（或已授权团队公账），不支持赠金抵扣。
- 提交前系统预冻结对应秒数费用，生成完成并归档至私有云存储后扣款结算；明确失败时自动全额退还。
- 按驱动音频时长向上取整，最低计 5 秒，单次最长 180 秒。Echo、Pulse、Aura 超过 60 秒自动分段拼接，仅超出部分按 ×1.25 计费。Nova、Aria 在 5–180 秒内单段直出，按秒线性计费，超过 60 秒不加价。例如 120 秒口播，Pulse 标清方形为 0.18 × (60 + 60 × 1.25) = 24.30 元，Nova 1080p 为 0.48 × 120 = 57.60 元。
:::

## 二、输入形态：万能视频底片（推荐） vs 单图直出

### 1. 推荐主打：万能视频底片（V2V）
一次性实拍或使用 Seedance 等视频模型生成一段 **10–30 秒自然微动底片**，存入长期资产 `digital_human_plate`，后续无限次低成本换口型，真人质感、眨眼与呼吸节奏最自然。

**拍摄 / 生成规范建议：**
- **人物居中、正面平视**：人脸占比适中，头部轻微自然呼吸与眨眼即可，避免大幅转身、低头或频繁手部遮挡嘴部。
- **光线均匀、背景简洁**：避免逆光剪影或剧烈频闪背景，确保面部轮廓清晰。
- **自然口播**：正面看镜头，保持自然的嘴部动作和眨眼，避免长时间闭嘴或遮住嘴部。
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

### 2. 单张正面人像图直出（I2V）与 Aria 动画参考视频
- Echo 仅支持视频底片，Pulse、Aura 支持真人/虚拟视频底片与单图。Nova 只接受一张正面人像（`--ref-image`）和一条驱动音频（`--ref-audio`），不接收视频底片。Aria 支持单张正面人像（真人或虚拟角色均可），也支持**动画 / 二次元 / 风格化角色参考视频**（`--ref-video`，须 ≥ 2 秒、≤ 50 MB），**不支持真人视频底片**（真人视频底片请选用 Echo / Pulse / Aura，或改传单张正面人像图）。两者均默认 1080p，保留输入素材原始宽高比；`--crop-mode` 可省略或填 `none`。`--prompt` 可选，用于描述动作，不代替台词音频。
- **素材要求**：清晰正面半身或胸像（PNG/JPEG/WebP），无遮挡五官、光线自然，可直接引用角色三视图资产 `asset://<id>#front` 或人像底图 `asset://<id>#portrait_image`。
- **使用建议**：新手试稿与快速验证推荐单图直出；长期高频商用口播推荐沉淀万能视频底片。

## 三、Web 工作台与无限画布用法

1. **Video Studio「数字人口播」模式**：
   - 打开 **Video Studio**，切换到顶部的 **「数字人口播」** Tab；
   - 从当前账号可用的模型中选择一款，上传或从长期资产库一键选取 **视频底片 / 正面人像图**，并上传或从 **音频资产（TTS）** 选取驱动音频；
   - 选完音频后查看计费秒数与预估费用。Echo 沿用原片画幅，Pulse 和 Aura 可选清晰度、画幅与方形裁切；Nova 可选分辨率，Aria 固定 1080p。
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
  --model pulse \
  --ref-video "asset://${plate_id}#plate_video" \
  --ref-audio "asset://${audio_id}#audio_file" \
  --json

# 第二步：确认费用与 pricing_revision 后提交并等待下载
ttapi video generate \
  --model pulse \
  --ref-video "asset://${plate_id}#plate_video" \
  --ref-audio "asset://${audio_id}#audio_file" \
  --quote-id "$pricing_revision" \
  --out ./avatar_pip.mp4 \
  --json
```

### 3. CLI 单张人像图 + Aura 全画幅竖屏（448×832）
```sh
ttapi video quote \
  --model aura \
  --size 448x832 \
  --crop-mode none \
  --ref-image "asset://${turnaround_id}#front" \
  --ref-audio ./speech.wav \
  --json

ttapi video generate \
  --model aura \
  --size 448x832 \
  --crop-mode none \
  --ref-image "asset://${turnaround_id}#front" \
  --ref-audio ./speech.wav \
  --quote-id "$pricing_revision" \
  --out ./presenter_full.mp4 \
  --json
```

### 4. CLI 原生 1080p 单段直出（Nova / Aria）

Nova：真人或虚拟角色单图直出，按提示调整动作。可把两条命令的分辨率同时改成 540p 或 720p。

```sh
ttapi video quote --model nova --size 1080p --ref-image ./portrait.jpg --ref-audio ./speech.wav --prompt "面向镜头微笑，讲到重点时轻轻点头" --json
# 核对本次金额、时长和 billing，经用户确认后，将该报价的 pricing_revision 赋给同名变量。
ttapi video generate --model nova --size 1080p --ref-image ./portrait.jpg --ref-audio ./speech.wav --prompt "面向镜头微笑，讲到重点时轻轻点头" --quote-id "$pricing_revision" --out ./nova.mp4 --json
```

Aria（单张正面人像）：固定机位的半身讲解，真人或虚拟角色均可，选择手部清晰可见的照片。只支持 1080p。

```sh
ttapi video quote --model aria --size 1080p --ref-image ./portrait.jpg --ref-audio ./speech.wav --prompt "正面讲解，用自然的小幅手势强调重点" --json
# 核对本次金额、时长和 billing，经用户确认后，将该报价的 pricing_revision 赋给同名变量。
ttapi video generate --model aria --size 1080p --ref-image ./portrait.jpg --ref-audio ./speech.wav --prompt "正面讲解，用自然的小幅手势强调重点" --quote-id "$pricing_revision" --out ./aria.mp4 --json
```

Aria（动画 / 虚拟角色参考视频，≥ 2 秒，不支持真人视频）：只支持 1080p，传 `--ref-video` 与 `--ref-audio`。

```sh
ttapi video quote --model aria --size 1080p --ref-video ./anime_character.mp4 --ref-audio ./speech.wav --prompt "保持生动表情与自然手势讲解" --json
# 核对本次金额、时长和 billing，经用户确认后，将该报价的 pricing_revision 赋给同名变量。
ttapi video generate --model aria --size 1080p --ref-video ./anime_character.mp4 --ref-audio ./speech.wav --prompt "保持生动表情与自然手势讲解" --quote-id "$pricing_revision" --out ./aria_anime.mp4 --json
```

### 5. JSON API 报价与提交

先向 `POST /api/v1/cli/v1/video/jobs/quote` 发送以下请求体（替换为自己的资产 ID）。选择 Aria 时将 `model` 改为 `aria`，重新报价。确认费用后，在相同请求体中增加 `quote_id`（本次 `pricing_revision`）和 `request_id`（新的小写 UUID v4），再向 `POST /api/v1/cli/v1/video/jobs` 提交。

```json
{
  "model": "nova",
  "size": "1080p",
  "crop_mode": "none",
  "prompt": "面向镜头微笑，讲到重点时轻轻点头",
  "media": [
    {
      "type": "reference_image",
      "url": "asset://da_ct_xxx#front"
    },
    {
      "type": "reference_audio",
      "url": "asset://da_au_xxx#audio_file"
    }
  ]
}
```
