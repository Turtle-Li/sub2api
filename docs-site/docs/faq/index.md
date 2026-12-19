---
id: faq-index
title: 高频问题速查总览
category: 常见问题
module: faq
summary: TTAPI 最常见的使用问题索引，按客户端接入、报错码、多模态媒体生成与账务退款分类，帮你秒级定位解决方案。
keywords:
  - FAQ
  - 常见问题
  - 排障总览
  - 帮助中心
audience: all
updated_at: 2026-12-19
ai_kb: true
---

# 高频问题速查总览

这里整理了 TTAPI 日常最高频的排查路径。你也可以直接按顶部 **`⌘K` / `Ctrl+K`** 搜索具体的模型名称、CLI 命令或 HTTP 状态码。

<DocCardGrid :items="[
  { title: '模型维护、临时下线与服务波动应对', badge: '维护 / 下线 / 平替', desc: '模型突然搜不到、临时维护、报错 502/503 或网络抖动时的状态自查、同档位替代模型与备用线路。', href: '/faq/service-incidents-and-daily-issues' },
  { title: '对话与编程工具日常常见问题', badge: 'Codex / Claude / Cursor', desc: '解决 Codex 断连与 Compact 报错、Claude Thinking 冲突、缓存未命中、回答截断与控费建议。', href: '/faq/coding-and-chat-daily' },
  { title: '生图、视频、配音与画布日常问题', badge: 'Seedance / 可灵 / 画布', desc: '解答 Seedance 真人审核拦截换 portrait、视频长排队退款、批量生图结算、声纹样本与画布重试。', href: '/faq/creative-studio-daily' },
  { title: '账号、安全、扣费与团队协作问题', badge: '充值 / 安全 / 团队', desc: '覆盖充值到账与开票、永久余额 vs 赠金、Key 泄露止损、免登录查余额、团队预算与 2FA 异常。', href: '/faq/account-security-and-billing-daily' },
  { title: 'HTTP 错误码与 Compact 排障', badge: '401 / 403 / 429', desc: '快速排查认证失败、分组权限不足、限流并发、413 体积超限、502/503 与 Codex Compact 报错。', href: '/faq/error-codes' },
  { title: '客户端接入、网络与环境 FAQ', badge: '客户端 / 代理', desc: '解决 Base URL 重复 /v1、Shell 环境变量覆盖、claude_code_only、Cursor/Cherry 拉模型与 PowerShell 拦截。', href: '/faq/client-and-network' },
  { title: '多模态生成、归档与退款 FAQ', badge: '归档 / 退款规则', desc: '解答赠金使用范围、Seedance 首尾帧互斥、视频归档延迟、任务失败自动退款与音频防冲突。', href: '/faq/media-and-billing' },
  { title: '联系人工客服与排障模板', badge: '人工支持', desc: '自助排查未解决时，如何按标准模板提供脱敏信息以便最快定位处理。', href: '/faq/support' }
]" />

## 新手最常问的 5 个问题

### 创建密钥时找不到想用的分组？
请先核对所选厂商是否正确（如 GPT 在 OpenAI、Claude 在 Anthropic、Gemini 在 Google）。如果是**订阅分组**，需要先购买对应的有效订阅套餐，购买完成后刷新 [API 密钥](https://ttapi.cloud/keys) 页面即可看到该分组。

### 为什么模型广场和状态页显示正常，但我还是调不通？
按顺序核对四项：
1. 你填写的 **Model ID** 是否属于当前 API 密钥绑定的分组（不要跨分组混填）。
2. 客户端 **API Base URL** 是否多写了或少写了 `/v1`。
3. 密钥是否开启了**钱包路由到团队钱包**，而当前团队余额或你的成员预算已用尽。
4. 是否启用了旧的本地 Shell 环境变量（`OPENAI_BASE_URL` / `ANTHROPIC_BASE_URL`）覆盖了新配置。

### 已经在 CC Switch 导入了配置，客户端为什么没生效？
在 CC Switch 中切换到对应客户端标签页，确认新配置已被勾选为**当前启用状态**，然后**完全退出并重新打开** Codex / Claude Code / 终端窗口。

### 原来的 `/helpcenter` 旧使用指南去哪了？
旧版单页使用指南已全面升级为当前独立文档中心 `https://docs.ttapi.cloud`，涵盖模型手册、创意工作台、TTAPI CLI、团队钱包与完整排障指南；原有 `/helpcenter` 链接已自动跳转到当前官方文档中心。

### 文档里的价格和线上实时价格不一致以哪个为准？
请始终以 [模型广场](https://ttapi.cloud/model-plaza) 当前实时页面展示或 `ttapi capabilities` / `quote` 实时报价接口返回为唯一真源。
