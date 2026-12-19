---
id: integrations-mcp
title: MCP 协议接入（OAuth 2.1）
category: 客户端与 API 接入
module: integrations
summary: 通过 OAuth 2.1 标准授权将 TTAPI MCP 端点接入 Claude Desktop、Cursor 等支持 MCP 的 AI 客户端，并安全管理已授权会话。
keywords:
  - MCP
  - OAuth 2.1
  - MCP 端点
  - 客户端授权
  - 撤销授权
audience: developer
updated_at: 2026-12-19
ai_kb: true
---

# MCP 协议接入（OAuth 2.1）

TTAPI 内置符合 **OAuth 2.1** 规范的远程 MCP（Model Context Protocol）接入点。你可以将支持远程 MCP 的 AI 客户端直接连接到你的 TTAPI 账户，无需手动复制粘贴长期静态密钥。

## 三步完成接入

<StepList :steps="[
  { title: '获取专属 MCP 端点地址', desc: '登录控制台进入「MCP 连接」（https://ttapi.cloud/settings/mcp），确认在线状态为 Online 并一键复制 Endpoint URL。' },
  { title: '在支持远程 MCP 的客户端填入端点', desc: '在 Claude Desktop、Cursor 或其他支持 Streamable HTTP / OAuth 2.1 的 MCP 客户端中添加该远程服务器地址。' },
  { title: '在浏览器中完成 OAuth 授权确认', desc: '首次连接时客户端会自动拉起 TTAPI 授权页面（/oauth/mcp/authorize），核对客户端名称与权限后点击同意即可。' }
]" />

## 授权管理与安全撤销

- 在控制台 [MCP 连接管理页](https://ttapi.cloud/settings/mcp) 可随时查看当前所有**已授权客户端列表**、授权时间与生效状态。
- 如不再使用某台设备或某个客户端，直接点击该条记录的 **「撤销授权」**，对应访问令牌会立即失效，不会影响你的 API 密钥或网页登录状态。

::: tip MCP vs TTAPI CLI 怎么选？
- 如果你使用支持远程 OAuth MCP 的对话客户端（例如桌面端聊天助手），**MCP** 开箱即用。
- 如果你在终端、Codex、Claude Code、Cursor 或 Linux 无头服务器中需要执行完整的多模态创作流水线（查实时报价、传本地图片/视频素材、下载成片 MP4、操控无限画布），推荐使用 [TTAPI CLI + 托管 Agent Skill](/cli/auth-and-skill)。
:::
