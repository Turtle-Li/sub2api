---
id: faq-support
title: 联系人工客服与排障模板
category: 常见问题
module: faq
summary: 当文档与自助排查未能解决你的问题时，如何按标准模板脱敏整理信息并快速联系 TTAPI 人工客服处理。
keywords:
  - 人工客服
  - 客服微信
  - Turtle_Li
  - 报错反馈
  - 排障模板
  - 工单
audience: all
updated_at: 2026-12-19
ai_kb: true
faq_pairs:
  - q: 怎么联系 TTAPI 人工客服？
    a: 可添加官方客服微信 Turtle_Li。联系时请附带：使用的客户端或工作台名称、分组/模型名称、任务 ID 或订单号、完整报错信息与发生时间（截图前务必遮挡完整 API 密钥及敏感个人信息）。
---

# 联系人工客服与排障模板

如果自助查阅文档与 [模型服务状态页](https://ttapi.cloud/status) 后仍未解决，欢迎直接联系人工支持协助核查。

## 官方人工客服联系方式

- **客服微信**：`Turtle_Li`
- **适用场景**：账号/团队权限核查、支付订单与发票咨询、持续异常任务对账、企业/团队席位定制。

## 发送前请准备以下 5 项信息（最快定位）

复制下方模板填写后发送给客服，可省去反复来回沟通，大幅缩短排查时间：

```text
【TTAPI 问题排查信息】
1. 发生时间：YYYY-MM-DD HH:MM（精确到分钟）
2. 使用入口：Codex / Claude Code / Cherry Studio / Image Studio / Video Studio / 无限画布 / TTAPI CLI
3. 涉及模型与分组：（例如 gpt-5.4 / seedance-2.5 / 分组名称）
4. 任务 ID / 订单号 / Request ID：（如有）
5. 报错截图或完整返回文案：（请先遮挡完整 API Key、密码与个人敏感信息！）
```

::: danger 隐私与安全提醒
截图或粘贴日志前，**务必遮挡完整的 `sk-...` API 密钥、CLI `credentials.json` 令牌以及支付隐私信息**。官方客服绝不会向你索要账号登录密码或明文私钥。
:::

## 二期 AI 客服预告

当前文档站已完整接入结构化知识库构建管道（`/llms.txt`、`/kb-chunks.json`、`/kb-faq.json`）。下一阶段我们将基于这套知识库与实时只读接口（模型广场 / 服务状态）上线 **7×24 小时 TTAPI AI 客服**，让绝大多数接入、模型选型与报错排查在站内秒级闭环，复杂账务与定制问题再一键转接人工客服。
