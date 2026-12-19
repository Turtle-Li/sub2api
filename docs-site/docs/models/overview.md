---
id: models-overview
title: 模型能力总览与选型
category: 模型与计费
module: models
summary: 全面了解 TTAPI 五大公开能力分类（对话、生图、生视频、配音 TTS、AI BGM）的选型建议与实时公开目录。
keywords:
  - 模型总览
  - 模型广场
  - 模型选型
  - 实时价格
  - 多模态模型
audience: all
updated_at: 2026-12-19
ai_kb: true
---

# 模型能力总览与选型

TTAPI 将全线模型能力划分为五大公开品类，并在 [模型广场](https://ttapi.cloud/model-plaza) 提供纯公开标准价与时长/张数试算。下方表格会在部署上线后实时同步线上公开目录，所有具体倍率与最终售价均以模型广场或 CLI 实时报价为准。

<LiveCatalogTable category="all" />

## 场景选型速查

| 你的目标场景 | 推荐能力与主力方向 | 详细手册 |
| :--- | :--- | :--- |
| **代码工程、Agent 与复杂推理** | OpenAI GPT/Codex 系列、Anthropic Claude 系列 | [对话与编程模型](/models/chat) |
| **高性价比中文对话与批量文本** | DeepSeek、Kimi、GLM、MiniMax、Gemini | [对话与编程模型](/models/chat) |
| **商业海报、文字排版与连续改图** | GPT Image 2.6 / 2.5、Seedream 5.5、Gemini Image | [图像生成模型](/models/image) |
| **电影感短片、角色一致与高性价比视频** | 即梦 Seedance 2.5 / 2.0 家族（含真人人脸免审版） | [视频生成模型](/models/video) |
| **4–45s 长镜头与多图参考视频** | 可灵 Kling 4.5 / Kling 4.5 Ref | [视频生成模型](/models/video) |
| **4–30s 多比例创意视频** | Muse Video 2 | [视频生成模型](/models/video) |
| **中文旁白配音与声音复刻** | 千问 TTS（含声纹克隆）、Gemini TTS | [配音、声纹与 AI BGM](/models/audio) |
| **短片背景音乐与防冲突配乐** | Audio Studio AI BGM（14 场景预设） | [配音、声纹与 AI BGM](/models/audio) |

## 查看实时服务健康状态

如果你在调用某个特定模型时遇到持续超时或 `502`/`503` 错误，建议先打开 [模型服务状态页](https://ttapi.cloud/status) 查看对应公开分组近 12 小时健康条与可用率，确认是平台服务暂时波动还是本地配置问题。
