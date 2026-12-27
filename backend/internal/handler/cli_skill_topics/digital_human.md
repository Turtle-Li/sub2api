# TTAPI 数字人口播与对口型指南

使用 --character @标识 时仅传一个角色，另用 --ref-audio 明确提供驱动音频。Echo 取底片，Nova 取人像。

先实时查生图、视频、数字人模型目录、可用画幅与最新单价（模型与价格以实时返回为准），并先检查用户是否已有长期数字人底片与音频资产：

```sh
ttapi capabilities --module digital_human --compact --json
ttapi capabilities --module video --compact --json
ttapi capabilities --module image --compact --json
ttapi assets list --type digital_human_plate --json
ttapi assets list --type character_turnaround --json
ttapi assets list --type audio_asset --json
```

数字人仅使用永久余额（`permanent_balance_only`），按驱动音频向上取整秒数计费（最低 5 秒起计，单次最长支持 180 秒；Echo、Pulse、Aura 默认仅对超过 60 秒的部分阶梯计费，Nova、Aria 单段按秒计费）。每次生成前必须先用相同素材和参数执行 `quote`，核对费用、`pricing_revision` 与 `billing` 后再由用户确认提交。

## 1. 开工前先引导用户选路线（不要闷头拿证件照硬跑）

1. **已有定稿底片直接复用**：先看 `ttapi assets list --type digital_human_plate --json`，若已有满意底片，直接跳到第 4 节做对口型换台词，避免重复花钱造底片。
2. **没有底片时，主动引导用户在以下三条路线中选择一条**：
   - **路线 A｜真人实拍底片（真人度最高，有条件优先推荐）**：引导用户用手机固定机位、穿深色有质感上衣、坐书桌/办公场景（可放麦克风或电脑作前景）、拉自然侧光，实拍 **15–30 秒自然口播或轻微点头微笑的 1080p 正面半身视频**，入库为 `digital_human_plate` 后反复低价换台词。
   - **路线 B｜AI 万能底片三步法（无实拍条件时的默认主力推荐）**：**① 先用生图模型生成“单反实拍感”场景人像底图（用户确认像真拍） → ② 用旗舰 AI 视频模型（非数字人）生成 10–15 秒 1080p“自然口播态”万能底片（用户确认自然并转存） → ③ 再用数字人模型（`echo` 纯改口型，或 `pulse` / `aura` 改面部表情+口型）驱动配音成片**。
   - **路线 C｜单图直出 / 动画角色参考视频**：已有高质量正面人像时，多画幅或小头像选 Pulse，重视唇齿细节选 Aura；需要 1080p 单段长口播时，真人或虚拟角色动作控制选 Nova（仅单图），半身讲师手势或**动画/二次元/风格化角色参考视频（≥2s，不支持真人视频）**选 Aria。先查目录确认可用。
3. **证件照/大头照强制拦截引导**：当用户只发了一张**纯白底证件照、大头自拍或惨白平光照**，却希望做出半身口播、知识分享或演播室出镜效果时，**必须主动告知用户风险并引导改走路线 B**：直接拿白底证件照硬扩图或直接对口型会出现严重的“平光抠图贴纸感”和僵硬感；应先保留人脸特征重绘成真实演播室/书房场景实拍感静图，确认后再做 AI 视频底片与对口型。

## 2. AI 万能底片标准三步法（生图 → 旗舰 AI 视频底片 → 数字人换口型）

**核心原则：万能底片必须用通用旗舰 AI 视频模型生成，不要用数字人模型生成底片，也不要跳过“实拍感静图确认”直接生视频。**

### 第一步：生图模型造“实拍感”场景底图（决定 80% 真人度）
- 查 `ttapi capabilities --module image --compact --json` 选最新主力生图模型，用 `--ref` 传入用户原照锁定人物面部 ID。
- **画幅先对齐成片版式**：全屏竖屏口播选 `9:16`；横屏左右分屏（左人物 + 右演示卡片）按左侧人物框选 `3:4` 或 `9:16`，避免后期拉伸模糊。
- **提示词必含要素**：
  - 保留参考图人物五官、发型与眼镜特征，但**彻底重构服装与打光**：替换掉纯白平光 T 恤与证件照惨白平光，改为深色/有质感衬衫或日常休闲装，加入柔和的演播室冷暖侧光与背景轮廓光，让人物边缘自然吃进环境光（严禁惨白人物硬贴深色纯虚化背景）；
  - **真实纵深与前景锚点**：真实书房/办公室/演播室虚化景深，人物自然坐姿半身出镜，桌面搭配电容麦克风、笔记本或书本等真实前景（避免人直挺挺浮在空背景里、双手悬空）。
- **人工验收门禁**：先将静图展示给用户确认——**静态图一眼看着不像真实相机拍的，严禁进入第二步**。

```sh
# 第一步示例：以用户照片为面部参考，生成演播室实拍感场景底图
ttapi image quote \
  --model "$image_model" \
  --ref ./user_photo.jpg \
  --aspect-ratio 9:16 \
  --size 2K \
  --prompt "写实人像摄影，严格保持参考图人物五官与气质，身穿深色质感休闲衬衫，自然坐在真实书房演播桌前，前景桌面有一支专业黑色电容麦克风，背景为深色木质书架与柔和暖冷氛围灯虚化景深，自然侧逆光轮廓光与皮肤质感，固定三脚架中景半身正面平视镜头，索尼微单实拍质感" \
  --json

# 用户确认报价后生成，并先让用户验收静图
ttapi image generate \
  --model "$image_model" \
  --ref ./user_photo.jpg \
  --aspect-ratio 9:16 \
  --size 2K \
  --prompt "写实人像摄影，严格保持参考图人物五官与气质，身穿深色质感休闲衬衫，自然坐在真实书房演播桌前，前景桌面有一支专业黑色电容麦克风，背景为深色木质书架与柔和暖冷氛围灯虚化景深，自然侧逆光轮廓光与皮肤质感，固定三脚架中景半身正面平视镜头，索尼微单实拍质感" \
  --out ./plate_anchor.png \
  --json
```

### 第二步：旗舰 AI 视频模型生成“自然口播态”万能底片（10–15 秒 · 1080p）
- 查 `ttapi capabilities --module video --compact --json` 选高质量原生 1080p 通用视频模型（如 Seedance / Kling / Wan / H3 等，非数字人 模型），优先选该模型支持的较长单次时长（推荐 **10–15 秒**，尽量不用 5 秒短底片硬撑 30 秒以上长口播）。
- **最关键红线：必须生成“自然口播态”，严禁生成“闭嘴发呆态”，也严禁生成“大幅表演态”**：
  - **禁止闭嘴发呆底片（如“只自然眨眼”）**：底片上半张脸处于沉默发呆状态，后续喂给 `echo`（仅改嘴部）会出现上半张脸僵硬、只有嘴一张一合的恐怖谷感；
  - **禁止大幅转头、摊手、夸张大笑**：音频长于底片时服务端会自动做**正放+倒放（ping-pong）循环**补齐时长，大幅手势一倒放立刻变鬼畜且与新台词重音脱节；转侧脸或手抬高遮嘴更会直接导致口型崩坏。
- **万能底片提示词黄金规范**：
  - **机位锁死**：固定三脚架中景正脸平视镜头，严禁推拉摇移与画面晃动；
  - **自然口播状态**：人物始终正面注视镜头，像正在从容自然地与观众娓娓道来一样（眼神专注有交流感、自然眨眼、眉眼与头部随说话节奏极轻微起伏、肩胸自然呼吸）；
  - **克制肢体动作**：双手自然轻放桌面或胸腹下方做极小幅自然微动，**严禁手部抬到下巴/嘴唇高度、严禁大幅侧头转脸、严禁夸张大笑**。
- **首尾帧闭环优先**：若所选模型支持首尾帧锁定（`--first-frame` 与 `--last-frame` 均传同一张确认过关的 `./plate_anchor.png`，注意遵守 `media.md` 中“首尾帧与 `--ref-image` 互斥”规则），可让起止姿态完全一致、循环衔接最自然；若模型仅支持单首帧，则传 `--first-frame ./plate_anchor.png` 锁住开场构图。
- **定稿后转存长期资产**：先让用户看底片确认自然无鬼畜，再执行 `ttapi assets promote` 存入 `digital_human_plate`（试稿不转存）。

```sh
# 第二步示例：用旗舰 AI 视频模型生成 10 秒 1080p 自然口播态万能底片（首尾帧同图闭环）
ttapi video quote \
  --model "$video_model" \
  --seconds 10 \
  --first-frame ./plate_anchor.png \
  --last-frame ./plate_anchor.png \
  --prompt "固定三脚架中景机位，无任何推拉摇移，人物始终正面直视镜头，处于从容自然的口播讲解状态，眼神专注温和、自然眨眼、头部与眉眼有极轻微的交谈律动与呼吸起伏，双手自然放在桌面小幅轻柔微动，严禁手部抬高遮挡下巴或嘴部，严禁大幅转头成侧脸或夸张大笑，真实演播室实拍光影与画质" \
  --json

# 用户确认报价后生成
ttapi video generate \
  --model "$video_model" \
  --seconds 10 \
  --first-frame ./plate_anchor.png \
  --last-frame ./plate_anchor.png \
  --quote-id "$pricing_revision" \
  --prompt "固定三脚架中景机位，无任何推拉摇移，人物始终正面直视镜头，处于从容自然的口播讲解状态，眼神专注温和、自然眨眼、头部与眉眼有极轻微的交谈律动与呼吸起伏，双手自然放在桌面小幅轻柔微动，严禁手部抬高遮挡下巴或嘴部，严禁大幅转头成侧脸或夸张大笑，真实演播室实拍光影与画质" \
  --out ./plate_raw.mp4 \
  --json

# 用户验收底片自然后，转存为长期数字人万能底片资产（后续无限复用）
ttapi assets promote \
  --from-video "$plate_job_id" \
  --type digital_human_plate \
  --name "主播口播万能底片" \
  --json
```

### 第三步：按底片质量与效果诉求，选对数字人模型改口型 / 改面部
- **已有高质量 1080p“自然口播态”实拍底片或 AI 万能底片，追求原片超清画质 + 最低成本批量换词** → 首选 **`echo`**（只重绘嘴部区域，完整保留 1080p 原片肤质、眼镜、衣褶、手部与布光，单价最低）。
- **需要随新音频重新驱动眼神、微表情与头部节奏，或底片表情偏平** → 选 **`pulse`**（默认推荐）或 **`aura`**（商业精修），并**显式指定高清画幅与 `--crop-mode none`**。

## 3. 数字人模型选型矩阵

| 效果档位 | 模型 ID | 支持输入形态 | 清晰度与画幅选择 | 适用场景与边界 |
| --- | --- | --- | --- | --- |
| Echo（1080p 原画保真） | `echo` | **仅支持视频底片**（不支持单图） | 沿用原视频分辨率与画幅（`original` / `crop_mode: none`，原片 1080p 即出 1080p） | **搭配实拍口播底片或第二步生成的“自然口播态”1080p AI 万能底片**，保留原画清晰度且单价最低；**严禁喂闭嘴发呆底片或大幅转头/遮嘴底片** |
| **Pulse（默认推荐）** | `pulse` | 视频底片（推荐）或单张正面人像图 | 标清：`480x480` / `448x832` / `832x480`；高清：`720x720` / `720x1280` / `1280x720`；1:1 方形可选 `avatar_square` 或 `none` | 随音频驱动面部表情与头部自然微动，适合知识分享、短视频口播、课程讲解与画中画头像 |
| Aura | `aura` | 视频底片（推荐）或单张正面人像图 | 标清：`480x480` / `448x832` / `832x480`；高清：`720x720` / `720x1280` / `1280x720`；1:1 方形可选 `avatar_square` 或 `none` | 高精度精修唇齿纹理、长段口播稳定无跳帧，适合商业主推与高质感正片 |
| Nova | `nova` | 仅单张正面人像 | 540p / 720p / 默认 1080p；`crop_mode: none` | 真人和虚拟角色，动作提示词控制表情与动作，5–180 秒单段直出 |
| Aria | `aria` | 单张正面人像（真人/虚拟），或**动画/虚拟角色参考视频（≥2s，不支持真人视频）** | 仅 1080p；`crop_mode: none` | 半身讲师自然手势，或动画/二次元/风格化角色口播；支持动作提示词，5–180 秒单段直出；**严禁传真人视频底片** |

默认基础价（元/秒）：Echo 原画质 0.12。Pulse 为 0.18 / 0.22 / 0.36，Aura 为 0.24 / 0.32 / 0.48，依次对应标清方形、标清横竖屏或高清方形、高清横竖屏。Nova 的 540p / 720p / 1080p 分别为 0.24 / 0.36 / 0.48；Aria 的 1080p 为 0.68（单图与动画参考视频同价）。以当前账号实时报价为准。

选型与画幅红线：
- **Nova**：只接受一张正面人像（`--ref-image`）和一条驱动音频（`--ref-audio`），不接收视频底片。默认 1080p，保留人像原始宽高比；`--crop-mode` 可省略或填 `none`。`--prompt` 可选，用于描述动作，不代替台词音频。
- **Aria**：接受一张正面人像（`--ref-image`，真人或虚拟角色均可），或一段**动画 / 二次元 / 风格化角色参考视频**（`--ref-video`，须 ≥ 2 秒、≤ 50 MB，与 `--ref-image` 二选一），并搭配一条驱动音频（`--ref-audio`）。**严禁向 Aria 传入真人视频底片**（上游将直接拦截并自动释放冻结金额；真人视频底片请使用 `echo` / `pulse` / `aura`，或改传单张正面人像图）。仅支持 `1080p`，保留素材原始宽高比，`--crop-mode` 可省略或填 `none`。
- **仅 Pulse / Aura：严禁省略半身口播的 `--size` 与 `--crop-mode none`**：`pulse` / `aura` 默认值为 `480x480` + `crop_mode=avatar_square`（居中裁切为方形小头像，仅适合角落圆形/方形画中画）。凡是**半身出镜、全屏竖屏/横屏主画面或左右分屏大窗**，必须显式传入高清全画幅与 `--crop-mode none`（如 `--size 720x1280 --crop-mode none`、`--size 1280x720 --crop-mode none` 或 `--size 720x720 --crop-mode none`），防止被裁成糊掉的大头方框。
- 视频底片（`--ref-video`）与单张人像图（`--ref-image`）**二选一**，不可同时传入；驱动音频（`--ref-audio`）为必传项（1 条）。
- 切勿把单张图片传给 `echo`；也不要先用普通 I2V 把一张白底大头照做成“只会眨眼的无声视频”再去喂 `pulse` / `aura`（既多花钱又二次损画质、锁死头部律动）。

## 4. 数字人调用示例（支持 `asset://` 免上传直调）

```sh
# 方案 A：高质量 1080p 口播态万能底片 + 原画保真纯换口型（超清 + 最低单价）
ttapi video quote \
  --model echo \
  --ref-video "asset://${plate_id}#plate_video" \
  --ref-audio "asset://${audio_id}#audio_file" \
  --json

# 用户确认报价与时长后提交
ttapi video generate \
  --model echo \
  --ref-video "asset://${plate_id}#plate_video" \
  --ref-audio "asset://${audio_id}#audio_file" \
  --quote-id "$pricing_revision" \
  --out ./talking_1080p.mp4 \
  --json
```

```sh
# 方案 B：万能底片 + Pulse / Aura 高清全画幅（重驱动微表情与头部律动）
ttapi video quote \
  --model pulse \
  --size 720x1280 \
  --crop-mode none \
  --ref-video "asset://${plate_id}#plate_video" \
  --ref-audio "asset://${audio_id}#audio_file" \
  --json

# 用户确认报价与时长后提交（--prompt 可省略，或补充自然表情提示）
ttapi video generate \
  --model pulse \
  --size 720x1280 \
  --crop-mode none \
  --ref-video "asset://${plate_id}#plate_video" \
  --ref-audio "asset://${audio_id}#audio_file" \
  --quote-id "$pricing_revision" \
  --out ./talking_expressive.mp4 \
  --json
```

```sh
# 方案 C：单张实拍感正面人像图直出（快速验证 / 无视频底片）
ttapi video quote \
  --model aura \
  --size 720x1280 \
  --crop-mode none \
  --ref-image "asset://${turnaround_id}#front" \
  --ref-audio ./voiceover.wav \
  --json

# 用户确认后提交
ttapi video generate \
  --model aura \
  --size 720x1280 \
  --crop-mode none \
  --ref-image "asset://${turnaround_id}#front" \
  --ref-audio ./voiceover.wav \
  --quote-id "$pricing_revision" \
  --out ./presenter_vertical.mp4 \
  --json
```

### 原生 1080p 单段直出（Nova / Aria）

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

Aria（动画 / 虚拟角色参考视频，≥ 2 秒，不支持真人视频）：只支持 1080p，传 `--ref-video` 与 `--ref-audio`（勿同时传 `--ref-image`）。

```sh
ttapi video quote --model aria --size 1080p --ref-video ./anime_character.mp4 --ref-audio ./speech.wav --prompt "保持生动表情与自然手势讲解" --json
# 核对本次金额、时长和 billing，经用户确认后，将该报价的 pricing_revision 赋给同名变量。
ttapi video generate --model aria --size 1080p --ref-video ./anime_character.mp4 --ref-audio ./speech.wav --prompt "保持生动表情与自然手势讲解" --quote-id "$pricing_revision" --out ./aria_anime.mp4 --json
```

## 5. 音频时长、成片交付与故障红线

- 省略 `--seconds` 时，本地音频文件或已入库音频资产由服务端自动探测真实时长并向上取整计费（5–180 秒）；若传入外部 HTTPS 音频链接，需附带准确的 `--seconds`。
- 按驱动音频时长向上取整，最低计 5 秒，单次最长 180 秒。Echo、Pulse、Aura 超过 60 秒自动分段拼接，仅超出部分按 ×1.25 计费。Nova、Aria 在 5–180 秒内单段直出，按秒线性计费，超过 60 秒不加价。超过 180 秒请拆分配音后在无限画布拼接导出。
- **成片字幕与节奏红线**：将数字人口播与字幕、演示卡片合成最终视频时，必须依据 TTS 实际音频时长与逐句时间戳对齐字幕和画面切换，严禁凭感觉估算切分导致音字错位；单条口播超过 15 秒时，建议每 5–8 秒穿插全屏信息卡片或 B-roll 切镜，提升完播率并避免暴露底片循环感。
- 若参数、素材或画幅变化，必须重新执行 `ttapi video quote` 刷新 `pricing_revision` 并再次确认。
- 遇提交超时或 `poll_only`，严禁更换 `Idempotency-Key` 或 `request_id` 重提，只用 `ttapi video get <job_id>` 查询原任务状态。
