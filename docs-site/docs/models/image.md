---
id: models-image
title: 图像生成模型
category: 模型与计费
module: models
summary: 介绍 TTAPI 支持的主流图像生成模型（GPT Image、Seedream、Gemini Image、万相、可灵图像等）、分辨率/参考图规则与资金方式。
keywords:
  - 生图模型
  - 图像生成
  - GPT Image
  - Seedream
  - Gemini Image
  - 万相
  - 批量生图
audience: all
updated_at: 2026-12-19
ai_kb: true
---

# 图像生成模型

TTAPI 整合了主流海内外图像生成模型，全面覆盖文生图、多图参考、连续改图、批量出图与高清超分。你可以在 [Image Studio](https://ttapi.cloud/image-studio) 网页端直接创作，也可以通过 [TTAPI CLI](/cli/commands) 自动化调用。

<LiveCatalogTable category="image" />

## 主力模型特点与适用场景

- **GPT Image 系列（2.6 / 2.5）**：极强的复杂指令遵循与中英文精准排版能力，非常适合海报文字、UI 概念图、信息图及多轮对话式连续改图。
- **Seedream 系列（如 5.5）**：出图质感偏商业视觉与影视审美，光影与人物皮肤纹理细腻，适合电商主图、人像写真与品牌视觉物料。
- **Gemini / Nano Banana 系列**：支持高效批量生成与多参考图融合，适合分镜前期探索、风格定调与多方案快速比稿。
- **万相 / 可灵图像系列**：本土审美、中文语境理解与国风/商业人像表现出色。

## 规格与参考图注意事项

1. **按实时能力传参**：不同模型支持的画幅比例（`aspect_ratios`）、像素规格（`sizes`）与最大参考图数量（`max_reference_images`）各不相同。在 CLI 调用前请先执行 `ttapi capabilities --module image --compact --json` 核对，切勿把视频分辨率直接套给生图模型。
2. **资金支持范围**：图像生成同时支持**永久余额与赠金**抵扣；批量或单次生成前均支持零扣费 `quote` 预览总价。
3. **批量生图**：网页端批量能力已统一整合至 [Image Studio](/studio/image-studio) 工作台，提交后后台异步持久化，关闭页面不会丢失任务。
