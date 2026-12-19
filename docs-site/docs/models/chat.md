---
id: models-chat
title: 对话与编程模型
category: 模型与计费
module: models
summary: TTAPI 对话与编程大语言模型手册，涵盖 OpenAI GPT/Codex、Claude、Gemini 及国产主力模型的协议差异、缓存与长上下文计费。
keywords:
  - 对话模型
  - 编程模型
  - GPT
  - Claude
  - Gemini
  - DeepSeek
  - 缓存计费
  - 长上下文
audience: all
updated_at: 2026-12-19
ai_kb: true
---

# 对话与编程模型

TTAPI 聚合了 OpenAI、Anthropic、Google 及主流国产大语言模型。你可以在下方浏览实时公开目录，并在 [模型广场](https://ttapi.cloud/model-plaza) 查看每个模型所属分组的精确倍率与时段费率。

<LiveCatalogTable category="chat" />

## 协议与客户端匹配

使用 API 密钥调用对话模型时，请确保**客户端协议**与**密钥绑定的分组平台**匹配：

- **OpenAI 分组**：优先使用 **Responses API**（`/v1/responses`，Codex 与新 SDK 默认协议），也支持标准 **Chat Completions**（`/v1/chat/completions`）。
- **Anthropic 分组**：使用 **Messages API**（`/v1/messages`），原生支持 Claude Code、Prompt Caching 与流式 SSE。
- **Gemini 分组**：支持 Gemini 原生协议及兼容调用，适合超长上下文与多模态文档理解。
- **国产模型分组**：DeepSeek、Kimi、GLM、MiniMax 等，普遍采用 OpenAI 兼容协议。

## 计费要点说明

1. **展示价格已含倍率**：模型广场中展示的 `$/百万 tokens` 或 `¥/百万 tokens` 均已折算该分组倍率。
2. **输入 / 缓存 / 输出分项计量**：支持缓存命中的模型（如 GPT / Claude 系列）会自动按缓存读取单价结算，大幅降低代码库多轮对话成本；可在 [使用记录](https://ttapi.cloud/usage) 展开每条请求的**分项计价明细**。
3. **长上下文阶梯定价**：部分高阶模型在单次请求超过指定上下文阈值后触发长上下文倍率（分为整单计费 `whole_request` 或超额部分边际计费 `marginal`），可在模型广场分组详情中核对。
4. **个人与团队均可调用**：支持永久余额、赠金、对应分组订阅套餐，以及加入团队后的团队钱包扣费。
