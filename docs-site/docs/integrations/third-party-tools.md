---
id: integrations-third-party-tools
title: 更多第三方工具与框架接入
category: 客户端与 API 接入
module: integrations
summary: 完整涵盖 Cursor、Cline / Roo Code、OpenCode、Dify / FastGPT / n8n、Vercel AI SDK 与 LangChain 接入 TTAPI 的标准配置与避坑要点。
keywords:
  - Cursor
  - Cline
  - Roo Code
  - OpenCode
  - Dify
  - n8n
  - Vercel AI SDK
  - LangChain
  - 第三方工具
audience: developer
updated_at: 2026-12-19
ai_kb: true
faq_pairs:
  - q: Cursor 怎么接入 TTAPI 的 API Key？
    a: 打开 Cursor Settings -> Models -> OpenAI API Key，填入绑定 OpenAI 或兼容分组的 TTAPI Key，并开启 Override OpenAI Base URL，填写 https://api.ttapi.cloud/v1，再在模型列表添加该分组支持的 Model ID 即可。
---

# 更多第三方工具与框架接入

TTAPI 完全兼容 OpenAI、Anthropic 与 Gemini 标准接口协议，除 [CC Switch / Codex / Claude Code / Gemini CLI / Cherry Studio](/integrations/coding-clients) 外，还可直接接入主流 AI IDE 插件、工作流编排平台与应用开发 SDK。

## 1. Cursor

1. 打开 **Cursor Settings → Models**。
2. 在 **OpenAI API Key** 处粘贴绑定 OpenAI / OpenAI 兼容分组的 TTAPI 密钥。
3. 展开 **Override OpenAI Base URL** 并开启开关，填入：
   ```text
   https://api.ttapi.cloud/v1
   ```
4. 点击 **Add Custom Model**，填入该分组在 [模型广场](https://ttapi.cloud/model-plaza) 中展示的确切模型 ID 并勾选启用。

::: tip 注意 Cursor 内置功能边界
部分 Cursor 专有订阅特性（如官方托管 Tab 补全）走 Cursor 官方账号，自定义 Base URL 主要接管 Chat / Composer / Agent 对话请求。
:::

## 2. Cline & Roo Code（VS Code 插件）

Cline 与 Roo Code 支持按厂商协议原生接入，建议**按分组平台选对应 Provider**，以完整发挥 Prompt Caching 省钱优势：

- **接 Anthropic（Claude）分组（推荐）**：
  - API Provider 选 **`Anthropic`**
  - 勾选 **Use custom base URL**，填入：`https://api.ttapi.cloud`（**不要加 `/v1`**）
  - 填入绑定 Anthropic 分组的 TTAPI API Key，并选择对应 Claude 模型。
- **接 OpenAI / DeepSeek / 国产模型分组**：
  - API Provider 选 **`OpenAI Compatible`**
  - Base URL 填入：`https://api.ttapi.cloud/v1`
  - API Key 填入对应分组的 TTAPI 密钥，Model ID 填写该分组支持的模型名。

## 3. OpenCode

在 OpenCode 配置中指定自定义 Provider 即可接入 OpenAI / Anthropic 兼容分组（以 OpenAI 兼容为例）：

```json
{
  "$schema": "https://opencode.ai/config.json",
  "provider": {
    "ttapi": {
      "npm": "@ai-sdk/openai-compatible",
      "name": "TTAPI",
      "options": {
        "baseURL": "https://api.ttapi.cloud/v1",
        "apiKey": "{env:TTAPI_API_KEY}"
      },
      "models": {
        "gpt-5.4": { "name": "GPT-5.4" }
      }
    }
  }
}
```

## 4. Dify / FastGPT / n8n / Coze 等低代码工作流

在工作流平台的「模型供应商设置」中选择 **OpenAI-API-Compatible（OpenAI 兼容接口）**：

| 配置项 | 填写值 | 说明 |
| :--- | :--- | :--- |
| **API Endpoint / Base URL** | `https://api.ttapi.cloud/v1` | 若平台界面提示自动拼接 `/v1`，则填 `https://api.ttapi.cloud` |
| **API Key** | `sk-your-ttapi-key` | 建议为生产工作流单独创建一把密钥并设置消费上限 |
| **Model Name** | 精确 Model ID | 从模型广场核对当前密钥所属分组支持的模型名 |
| **Stream Mode** | 建议开启 | 防止长文本输出触发工作流平台 HTTP 读取超时 |

## 5. 开发框架 SDK（Vercel AI SDK & LangChain）

::: code-group
```ts [Vercel AI SDK (TypeScript)]
import { createOpenAI } from '@ai-sdk/openai'
import { generateText } from 'ai'

const ttapi = createOpenAI({
  baseURL: 'https://api.ttapi.cloud/v1',
  apiKey: process.env.TTAPI_API_KEY,
})

const { text } = await generateText({
  model: ttapi('gpt-5.4'),
  prompt: '用要点列出 API 幂等设计的三个原则',
})
console.log(text)
```

```python [LangChain (Python)]
from langchain_openai import ChatOpenAI

llm = ChatOpenAI(
    base_url="https://api.ttapi.cloud/v1",
    api_key="sk-your-ttapi-key",
    model="gpt-5.4",
    streaming=True,
)

for chunk in llm.stream("用要点列出 API 幂等设计的三个原则"):
    print(chunk.content, end="", flush=True)
```
:::

::: warning 接入通用避坑清单
- **重复 `/v1` 导致 404**：不同客户端对路径拼接习惯不同，如果报 `404 Not Found`，优先检查是否拼成了 `/v1/v1/chat/completions`。
- **拉不到模型列表**：请先在控制台确认该 API Key 绑定的分组已启用且包含对应模型，也可以先用 `curl https://api.ttapi.cloud/v1/models -H "Authorization: Bearer $KEY"` 验证连通性。
:::
