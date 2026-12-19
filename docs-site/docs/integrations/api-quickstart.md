---
id: integrations-api-quickstart
title: 标准 API 协议与代码示例
category: 客户端与 API 接入
module: integrations
summary: 提供 OpenAI Responses、OpenAI Chat Completions、Anthropic Messages 与 Gemini 原生协议的 cURL、Python、Node.js 调用示例。
keywords:
  - API 示例
  - OpenAI Responses
  - Chat Completions
  - Anthropic Messages
  - Gemini API
  - Python SDK
  - Node.js
  - cURL
audience: developer
updated_at: 2026-12-19
ai_kb: true
---

# 标准 API 协议与代码示例

TTAPI 提供标准兼容的 HTTP/SSE 与 WebSocket 网关，主流官方 SDK 只需替换 `base_url` 和 `api_key` 即可直接接入，无需引入私有 SDK。

## 接入端点总览

| 协议类型 | 推荐 Base URL | 典型路径 | 认证方式 |
| :--- | :--- | :--- | :--- |
| **OpenAI Responses（推荐）** | `https://api.ttapi.cloud/v1` | `POST /v1/responses` | `Authorization: Bearer <API_KEY>` |
| **OpenAI Chat Completions** | `https://api.ttapi.cloud/v1` | `POST /v1/chat/completions` | `Authorization: Bearer <API_KEY>` |
| **Anthropic Messages** | `https://api.ttapi.cloud` | `POST /v1/messages` | `x-api-key: <API_KEY>` + `anthropic-version` |
| **Gemini 原生协议** | `https://api.ttapi.cloud` | `POST /v1beta/models/{model}:generateContent` | `x-goog-api-key: <API_KEY>` |

::: info 请求体上限与超时
生产网关单次请求体默认上限为 **128 MiB**，超过该体积会被提前拦截并返回 `413` 中文提示。长耗时流式响应请确保客户端开启 `stream: true` 以避免中间链路空闲超时。
:::

## OpenAI Responses 协议示例

::: code-group
```bash [cURL]
curl https://api.ttapi.cloud/v1/responses \
  -H "Authorization: Bearer $TTAPI_API_KEY" \
  -H "Content-Type: application/json" \
  -d '{
    "model": "gpt-5.4",
    "input": "用三句话总结 TTAPI 的核心优势"
  }'
```

```python [Python]
from openai import OpenAI

client = OpenAI(
    base_url="https://api.ttapi.cloud/v1",
    api_key="sk-your-ttapi-key",
)

resp = client.responses.create(
    model="gpt-5.4",
    input="用三句话总结 TTAPI 的核心优势",
)
print(resp.output_text)
```

```ts [Node.js / TypeScript]
import OpenAI from 'openai'

const client = new OpenAI({
  baseURL: 'https://api.ttapi.cloud/v1',
  apiKey: process.env.TTAPI_API_KEY,
})

const resp = await client.responses.create({
  model: 'gpt-5.4',
  input: '用三句话总结 TTAPI 的核心优势',
})
console.log(resp.output_text)
```
:::

## OpenAI Chat Completions 协议示例

适用于通用对话应用、国产兼容模型与旧版 OpenAI SDK：

::: code-group
```bash [cURL]
curl https://api.ttapi.cloud/v1/chat/completions \
  -H "Authorization: Bearer $TTAPI_API_KEY" \
  -H "Content-Type: application/json" \
  -d '{
    "model": "gpt-5.4",
    "stream": true,
    "messages": [
      { "role": "user", "content": "写一个 Go 快速排序示例" }
    ]
  }'
```

```python [Python]
from openai import OpenAI

client = OpenAI(
    base_url="https://api.ttapi.cloud/v1",
    api_key="sk-your-ttapi-key",
)

stream = client.chat.completions.create(
    model="gpt-5.4",
    stream=True,
    messages=[{"role": "user", "content": "写一个 Go 快速排序示例"}],
)
for chunk in stream:
    delta = chunk.choices[0].delta.content
    if delta:
        print(delta, end="", flush=True)
```
:::

## Anthropic Messages 协议示例

::: code-group
```bash [cURL]
curl https://api.ttapi.cloud/v1/messages \
  -H "x-api-key: $TTAPI_API_KEY" \
  -H "anthropic-version: 2023-06-01" \
  -H "Content-Type: application/json" \
  -d '{
    "model": "claude-sonnet-4-6",
    "max_tokens": 1024,
    "messages": [
      { "role": "user", "content": "你好，请介绍一下你的代码审查能力。" }
    ]
  }'
```

```python [Python]
import anthropic

client = anthropic.Anthropic(
    base_url="https://api.ttapi.cloud",
    api_key="sk-your-ttapi-key",
)

msg = client.messages.create(
    model="claude-sonnet-4-6",
    max_tokens=1024,
    messages=[{"role": "user", "content": "你好，请介绍一下你的代码审查能力。"}],
)
print(msg.content[0].text)
```
:::

## 查询当前密钥可用模型列表

可通过标准 `/v1/models` 接口拉取当前 API 密钥所在分组实际开放的模型 ID：

```bash
curl https://api.ttapi.cloud/v1/models \
  -H "Authorization: Bearer $TTAPI_API_KEY"
```

::: tip 需要做图像、视频、配音与画布编排？
多模态媒体生成与云端成片导出推荐使用 [TTAPI CLI](/cli/)（支持零扣费报价 `quote`、幂等防重提与自动下载），或在网页端直接使用 [创意工作台](/studio/creative-canvas)。
:::
