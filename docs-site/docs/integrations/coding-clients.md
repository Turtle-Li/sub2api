---
id: integrations-coding-clients
title: 主流编程客户端配置
category: 客户端与 API 接入
module: integrations
summary: 手动配置 Codex、Claude Code、Gemini CLI 与 Cherry Studio 接入 TTAPI 的核心端点、环境变量与注意事项。
keywords:
  - Codex
  - Claude Code
  - Claude 桌面端
  - Claude Desktop
  - Gemini CLI
  - Cherry Studio
  - 编程客户端
  - 环境变量
audience: developer
updated_at: 2026-12-20
ai_kb: true
---

# 主流编程客户端配置

除了使用 [CC Switch 一键导入](/integrations/cc-switch)，你也可以在任意终端或桌面客户端中手动配置 TTAPI。在控制台 [API 密钥](https://ttapi.cloud/keys) 页面点击密钥行的 **「使用密钥」**，同样可以复制该密钥对应的完整配置片段。

## 通用接入信息

- **主 API 地址**：`https://api.ttapi.cloud/v1`（Anthropic / Gemini 客户端按协议要求填根域名 `https://api.ttapi.cloud`，具体以控制台「使用密钥」弹窗为准）
- **认证密钥**：你在 TTAPI 控制台创建的 `sk-...` API 密钥

## Codex（OpenAI Responses 协议）

Codex 默认走 OpenAI Responses（HTTP / WebSocket）协议，请使用绑定 **OpenAI 分组** 的 API 密钥。安装完 Codex 后的 **切换简体中文（需代理）、完整访问权限、可用推理级别、以及 CC Switch 拉取模型时配置思考等级**，请详见图文指南：[Codex 基础设置与思考等级配置](/integrations/codex-basic-settings)。

::: code-group
```toml [~/.codex/config.toml]
model_provider = "ttapi"
model = "gpt-5.4"

[model_providers.ttapi]
name = "TTAPI"
base_url = "https://api.ttapi.cloud/v1"
wire_api = "responses"
requires_openai_auth = true
```

```bash [环境变量示例]
export OPENAI_API_KEY="sk-your-ttapi-key"
export OPENAI_BASE_URL="https://api.ttapi.cloud/v1"
```
:::

::: tip 长上下文与 Compact 说明
TTAPI 已支持 Codex 远程 Compact 压缩路径（`/v1/responses/compact`），但具体可用性以所选分组支持范围为准。如遇 Compact 异常，请优先适当降低并发或查看 [Compact 报错排查](/faq/error-codes#long-context-compact-报错)。
:::

## Claude Code 与 Claude 桌面端（Anthropic Messages 协议）

尚未安装客户端（含地区受限环境安装、让 Codex 协助安装提示词），或需要通过 **CC Switch 配置 Claude 桌面端（Claude Desktop）**，请直接查看专门指南：[Claude 安装与桌面端配置](/integrations/claude-install-and-setup)。

命令行版 **Claude Code** 请使用绑定 **Anthropic 分组** 的 API 密钥，并通过环境变量或 `~/.claude/settings.json` 指定接入地址：

::: code-group
```bash [Shell 环境变量]
export ANTHROPIC_BASE_URL="https://api.ttapi.cloud"
export ANTHROPIC_AUTH_TOKEN="sk-your-ttapi-key"
claude
```

```json [~/.claude/settings.json]
{
  "env": {
    "ANTHROPIC_BASE_URL": "https://api.ttapi.cloud",
    "ANTHROPIC_AUTH_TOKEN": "sk-your-ttapi-key"
  }
}
```
:::

::: info Claude 桌面端探测报错提示
TTAPI 的 Claude 专属分组启用了 `claude_code_only` 校验，因此 Claude 桌面端或 CC Switch 发起的非 Claude Code 探测、测速或拉取 `/v1/models` 可能显示连不上，但实际在 Claude Code / 桌面端 Code 会话中发消息是正常可用的。
:::

## Gemini CLI

请使用绑定 **Gemini 分组** 的 API 密钥：

```bash
export GOOGLE_GEMINI_BASE_URL="https://api.ttapi.cloud"
export GEMINI_API_KEY="sk-your-ttapi-key"
gemini
```

## Cherry Studio / 通用桌面聊天客户端

在 Cherry Studio、ChatBox、NextChat 等通用客户端中接入步骤一致：

1. 新增或编辑对应提供商（OpenAI / Anthropic / Gemini / DeepSeek）。
2. **API 地址（Base URL）**：
   - OpenAI 兼容模式填写：`https://api.ttapi.cloud/v1`（部分客户端自动补 `/v1`，若重复可改填 `https://api.ttapi.cloud`）。
   - Anthropic 模式填写：`https://api.ttapi.cloud`。
3. **API Key**：粘贴对应分组的 TTAPI 密钥。
4. **添加模型**：从 [模型广场](https://ttapi.cloud/model-plaza) 复制该分组支持的确切模型 ID，发送一条测试消息即可完成验证。

::: warning 避免跨分组混填模型 ID
不同分组支持的模型集合不同。如果你把 Anthropic 分组的 Claude 模型填到绑定 OpenAI 分组的密钥下，会收到模型不可用或 `403` 错误。
:::
