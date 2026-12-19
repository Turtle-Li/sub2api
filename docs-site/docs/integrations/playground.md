---
id: integrations-playground
title: 在线 Playground 对话调试台
category: 客户端与 API 接入
module: integrations
summary: 使用 TTAPI 内置在线 Playground 免代码测试 4 大协议、推理强度、Thinking 预算、Prompt 缓存与参数约束，快速验证模型效果。
keywords:
  - Playground
  - 在线调试
  - 推理强度
  - reasoning_effort
  - Thinking
  - Prompt Cache
  - claude_code_only
audience: all
updated_at: 2026-12-19
ai_kb: true
---

# 在线 Playground 对话调试台

在把某个新模型接入代码或客户端之前，建议先打开控制台内置的 **[Playground](https://ttapi.cloud/playground)** 进行实测。它支持零代码切换协议、调节深度思考与缓存参数，并实时展示单次调用的 Token 消耗与费用明细。

## 支持的四大协议与自动适配

Playground 直接复用你账号下已有的分组与 API 密钥（若尚未建 Key，可在界面引导下快速创建），并支持四套标准上游协议实时切换：

| 协议模式 | 对应平台 | 典型特点 |
| :--- | :--- | :--- |
| **`openai_responses`** | OpenAI / Codex | 支持 `reasoning_effort`（`low / medium / high / xhigh`）、工具调用与最新特性 |
| **`openai_chat`** | OpenAI 兼容 / 国产模型 | 通用对话、DeepSeek Reasoner 思维链与流式输出 |
| **`anthropic_messages`** | Anthropic Claude | 支持 Adaptive / Budget Thinking 与显式 Prompt Cache（`5m` / `1h`） |
| **`gemini_native`** | Google Gemini | 支持 Gemini 思考档位 / 预算与超长上下文测试 |

## 深度思考与采样参数防踩坑

很多开发者手写 API 时常因为参数互斥而收到 `400 Bad Request`。Playground 已根据每个模型的能力元数据自动做了保护，你写代码时也应遵守相同规则：

1. **开启 Thinking 后勿混传采样参数**：对于声明 `forbid_sampling_when_thinking` 的模型（如 Claude 扩展思考模式），开启思考后**不要同时传入 `temperature` 或 `top_p`**。
2. **`temperature` 与 `top_p` 互斥**：部分模型声明 `forbid_temp_and_top_p_together`，同一请求中只需传其中一项。
3. **推理强度与预算选择**：
   - OpenAI 推理模型：`low`（极速省钱）、`medium`（日常平衡）、`high` / `xhigh`（复杂算法与深度架构）。
   - Claude / Gemini 思考模型：按任务复杂度调节思考预算（Budget）或自适应思考（Adaptive），避免简单问答开过高思考预算造成不必要的输出 Token 消耗。

## 在 Playground 中验证 Prompt Cache

- 对支持 `anthropic_explicit` 缓存的 Claude 模型，可以直接在 Playground 切换 **`5m`（5 分钟）** 或 **`1h`（1 小时）** 缓存 TTL，连续发送两轮观察「缓存写入 / 缓存读取」Token 变化与实际降本效果。
- 对支持自动缓存的 OpenAI / Gemini 模型，满足最小缓存 Token 阈值（`min_cache_tokens`）后连续对话即可看到缓存命中统计。

## 常见提示说明

::: info 为什么某个分组在 Playground 里提示 `claude_code_only`？
部分专用订阅或专属分组为匹配上游客户端策略，仅允许通过 **Claude Code** 客户端发起调用，不允许通过通用网页 Playground 或第三方聊天工具直连。遇到该标识时，请改用对应标准按量分组测试，或直接通过 [CC Switch](/integrations/cc-switch) 导入到 Claude Code 中使用。
:::
