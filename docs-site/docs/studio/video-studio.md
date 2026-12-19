---
id: studio-video-studio
title: Video Studio · 视频创作工作台
category: 创意工作台
module: studio
summary: 详解在 TTAPI Video Studio 中使用品牌双栏选择器调用 Seedance、可灵 4.5 与 Muse Video 2 进行文生、首尾帧与多图参考视频创作，以及状态与下载说明。
keywords:
  - Video Studio
  - 视频工作台
  - 文生视频
  - 图生视频
  - 首尾帧
  - 多图参考
  - 视频下载
audience: creator
updated_at: 2026-12-19
ai_kb: true
---

# Video Studio · 视频创作工作台

**Video Studio**（[前往工作台](https://ttapi.cloud/video-studio)）采用品牌双栏模型选择器，整合了即梦 Seedance 家族、可灵 Kling 4.5 与 Muse Video 2，覆盖从 4 秒高爆短视频到 45 秒长镜头的多样创作需求。

![Video Studio 动态视频生成工作台示意](/docs-art/studio-video.webp)

## 三种核心生成模式

| 生成模式 | 适用场景 | 实操要点 |
| :--- | :--- | :--- |
| **文生视频（T2V）** | 灵感探索、空镜氛围、无固定主体限制的创意画面 | 不上传任何参考图，重点写清「主体 + 动作 + 景别运镜 + 光影风格」 |
| **首帧 / 首尾帧控镜** | 严格锁住开场画面、商品外观，或实现精确的镜头起止转场 | 上传首帧（及可选尾帧）；**切勿与多图参考同时混用** |
| **多图 / 多模态参考** | 保持角色长相、服装、场景风格或物体外观跨镜头一致 | 选用支持多图参考的模型（如 Seedance 2.5、Kling 4.5 Ref），上传清晰参考图 |

::: warning Seedance 互斥提醒
使用 Seedance 2.0 / 2.5 全系列时，**首尾帧**与**参考素材**严格互斥：锁画面选首尾帧，锁主体一致性选参考图，不要将尾帧当作第二张参考图上传。
:::

## 任务状态与成片下载解读

视频生成提交后会经历以下清晰状态流转：

1. **`queued` / `processing`（生成中）**：上游模型正在渲染视频帧，已预冻结对应永久余额。
2. **`archiving`（成片归档中）**：视频已生成完毕，正在通过高速国内中转链路归档至稳定对象存储，**很快即可播放与下载**。
3. **`delivery_delayed`（交付延迟）**：上游文件传输出现短时波动，系统后台会自动重试拉取与对账，请勿重复提交新任务。
4. **`completed`（已完成）**：可直接在画廊预览播放，并支持最高 **300 MB** 高清原片本地下载。
5. **`failed`（已失败并自动退款）**：上游确认为终态失败后，预冻结的永久余额自动全额原路退还。

::: tip 想要组合多个镜头、配旁白、加 BGM 并剪成一条完整短片？
单镜头在 Video Studio 体验极佳；如果你要制作包含 3–8 个镜头的完整故事短片或广告片，强烈推荐使用 [无限画布 Creative Canvas](/studio/creative-canvas)。
:::
