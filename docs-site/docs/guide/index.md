---
id: guide-overview
title: 平台能力总览
category: 快速开始
module: guide
summary: 全面了解 TTAPI 的五大核心能力：多模型 API 路由、创意工作台、TTAPI CLI、MCP 与团队统一钱包。
keywords:
  - TTAPI
  - 平台介绍
  - 能力总览
  - 多模型 API
  - 创意工作台
audience: all
updated_at: 2026-12-19
ai_kb: true
---

# 平台能力总览

TTAPI 是一套面向开发者、AI Agent 与视觉创作者的一体化多模型平台。你只需维护**一个账户与统一的接入入口**，即可按需调用主流大语言模型与多模态创作能力。

## 核心入口速览

| 入口 | 地址 | 用途 |
| :--- | :--- | :--- |
| **主站控制台** | `https://ttapi.cloud` | 管理 API 密钥、创意工作台、团队钱包、订阅与用量明细 |
| **API 接入地址** | `https://api.ttapi.cloud/v1` | 标准 OpenAI / Anthropic / Gemini 兼容协议入口 |
| **模型广场** | `https://ttapi.cloud/model-plaza` | 实时查看五大能力全部公开模型、倍率、计费单位与时长试算 |
| **模型服务状态** | `https://ttapi.cloud/status` | 实时查看各公开分组健康状态与近 12 小时可用率 |
| **文档中心** | `https://docs.ttapi.cloud` | 官方教程、模型手册、CLI 文档、团队指南与排障 FAQ |

## 五大核心能力

<DocCardGrid :items="[
  { title: '对话与编程 API', badge: 'OpenAI / Claude / Gemini', desc: '统一路由 GPT、Claude、Gemini、DeepSeek 等主流模型，无缝兼容 Codex、Claude Code、Cherry Studio 与标准 SDK。', href: '/models/chat' },
  { title: '图像与视频创作', badge: 'Seedance / 可灵 / Muse', desc: '聚合 Seedream、GPT Image、Seedance 家族、可灵 4.5 与 Muse Video 2，支持画廊生成、连续改图与首尾帧控镜。', href: '/studio/video-studio' },
  { title: '无限画布与音频工坊', badge: 'AI 导演 + 一键成片', desc: '在浏览器内用 AI 导演搭分镜、逐镜生成 TTS 旁白、叠加防冲突纯音乐 BGM，并一键云端轻合成导出 MP4。', href: '/studio/creative-canvas' },
  { title: 'TTAPI CLI 与 MCP', badge: 'Agent 原生', desc: '支持本机桌面与 Linux 无头 Device Flow 授权，把生图/生视频/配音/画布导出能力直接装进 Claude Code、Codex 与 Cursor。', href: '/cli/' }
]" />

## 我该从哪里开始？

- **我要接 Codex / Claude Code / Gemini CLI**：直接看 [3 分钟快速接入](/guide/quickstart) 和 [CC Switch 一键导入](/integrations/cc-switch)。
- **我要在代码里调 `/v1` 接口**：查看 [标准 API 协议与代码示例](/integrations/api-quickstart)。
- **我要在网页做图、做视频、剪短片**：直接进入 [Image Studio](/studio/image-studio)、[Video Studio](/studio/video-studio) 与 [无限画布](/studio/creative-canvas)。
- **我要让 AI Agent 或脚本自动出片**：安装 [TTAPI CLI](/cli/) 并挂载托管 Skill。
- **我们是多人团队共用额度**：阅读 [团队工作区与统一 Key 钱包路由](/account/wallet-routing)。
