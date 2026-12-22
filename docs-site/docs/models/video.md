---
id: models-video
title: 视频生成模型（Seedance / 可灵 / Muse）
category: 模型与计费
module: models
summary: 详解 TTAPI 全线视频生成模型：即梦 Seedance 6 模型家族、可灵 Kling 4.5 与 Muse Video 2 的时长、分辨率、按秒计费及首尾帧与参考素材互斥规则。
keywords:
  - 视频模型
  - Seedance
  - 即梦视频
  - 可灵 4.5
  - Kling 4.5
  - Muse Video 2
  - 首尾帧
  - 参考图
  - 按秒计费
audience: all
updated_at: 2026-12-19
ai_kb: true
faq_pairs:
  - q: 即梦 / Seedance 2.0 和 2.5 的首尾帧与参考图可以同时传吗？
    a: 不可以。Seedance 2.0 与 2.5 全系列中，首尾帧（first_frame / last_frame）与参考素材（ref_image / ref_audio / ref_video）严格互斥。需要锁定开场/结尾画面请仅传首尾帧；需要多图主体一致性参考请仅传参考素材。
---

# 视频生成模型（Seedance / 可灵 / Muse）

TTAPI 聚合了 **即梦 Seedance 家族**、**可灵 Kling 4.5 系列**与 **Muse Video 2** 等主流视频生成模型，支持文生视频、首帧/首尾帧图生视频、多图参考以及同步原生音频生成。所有视频能力均采用**永久余额**结算。

<LiveCatalogTable category="video" />

## 三大主力视频家族对比

### 1. 即梦 Seedance 6 模型家族
覆盖 **2.5** 与 **2.0** 两代共 6 款独立模型，满足不同画质与成本梯度：
- **Seedance 2.5 系列**：`seedance-2.5`（旗舰主力）、`seedance-2.5-portrait`（真人人脸免审专版）、`seedance-2.5-flash`（高速高性价比），采用**纯按秒线性计费**，后台按分辨率清晰标注每秒单价。
- **Seedance 2.0 系列**：`seedance-2.0`、`seedance-2.0-fast`、`seedance-2.0-mini`，采用**按次基础价 + 步进读秒**计费，适合快速验证分镜节奏。

### 2. 可灵 Kling 4.5 系列
- **`kling-4.5`**：支持 **4–45 秒**长镜头生成，纯按秒透明计费，提供 480p 与 1080p 清晰度档位。
- **`kling-4.5-ref`**：专注**多图主体参考**，支持 **4–45 秒**生成（起步价 + 缓坡读秒计费），适合角色与商品外观一致性要求高的商业短片。

### 3. Muse Video 2
- 支持 **4–30 秒**灵活时长、**6 种画幅比例**与多种生成模式（`video_mode`），按次或按秒透明计费，适合多样化创意与竖屏社媒短片。

### 4. 数字人口播与对口型三档矩阵
- 面向口播、教程画中画与虚拟主播场景，提供 **极速口型档**（`dh-latentsync-lite`，原片画质·仅视频底片）、**灵动口播档**（`dh-infinitetalk-fast`，默认推荐·标清/高清多画幅）与 **旗舰精修档**（`dh-infinitetalk-pro`，零跳帧精修·标清/高清多画幅），按驱动音频向上取整 5–60 秒透明计费。详见 [数字人口播创作与调用指南](/studio/digital-human)。

## 首尾帧与参考素材互斥规则

::: danger 重要限制：切勿混用两类控制角色
在 **即梦 / Seedance 2.0、2.5 全系列** 模型中，**首尾帧** 与 **参考素材** 严格互斥：
- **锁定画面与机位变化**：仅传入首帧（`--first-frame`）和可选的尾帧（`--last-frame`），不要同时附带参考图/参考音频/参考视频。
- **保持人物/物体风格一致**：仅使用参考素材模式（`--ref-image`、`--ref-audio`、`--ref-video`，具体上限以实时模型能力为准）。在纯参考模式下，可在 Prompt 中用「图 1 作为开场画面」做弱引导，但不等同于严格锁帧。
- 不要把尾帧当成第二张风格参考图传入。
:::

## 原生音频与画布防冲突建议

- 若目标模型标注 `supports_audio: true` 且你计划在 [无限画布](/studio/creative-canvas) 中叠加独立旁白与 AI BGM：
  - **纯空镜/无台词镜头**：生成时关闭原生音频（CLI 传 `--audio=false`），并在提示词明确写上 `仅自然环境声，no background music`，避免底层自带音乐与全局 BGM 打架。
  - **需要保留对白或环境声**：生成时开启原生音频，并在画布合成时调节视频原声音量（默认挂载 BGM 时会自动静音镜头原声以防冲突）。

## 长耗时交付与成片归档机制

视频生成属于异步长任务：提交时会先预冻结对应费用，生成完成后自动转存至高速稳定存储（支持最高 300 MB 成片下载）。如果任务处于 `archiving` 或 `delivery_delayed`，请耐心等待或查询原任务 ID，**切勿重复提交新任务**。任务确认为终态失败/超时后，冻结款会自动原路退回。
