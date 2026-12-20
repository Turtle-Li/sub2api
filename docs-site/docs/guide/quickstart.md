---
id: guide-quickstart
title: 3 分钟快速接入
category: 快速开始
module: guide
summary: 四步完成 TTAPI 首次接入：选模型与分组、创建 API 密钥、导入 CC Switch 或客户端、发起首条请求并核对用量。
keywords:
  - 快速开始
  - 新手教程
  - 创建 API Key
  - 导入 CC Switch
  - 首次调用
audience: all
updated_at: 2026-12-19
ai_kb: true
faq_pairs:
  - q: 第一次使用 TTAPI 怎么快速跑通？
    a: 按 4 步操作即可：1. 在模型广场确认目标模型、所属分组与计费方式；2. 在控制台「API 密钥」创建密钥并绑定对应分组；3. 点击密钥行的「导入到 CCS」通过 CC Switch 一键启用，或手动填入 https://api.ttapi.cloud/v1；4. 重启客户端发一条测试消息，在「使用记录」核对费用。
---

# 3 分钟快速接入

按以下四个步骤，最快 3 分钟即可在 Codex、Claude Code、Gemini CLI 或任意兼容客户端中跑通第一次调用。

<StepList :steps="[
  { title: '选好模型与所属分组', desc: '前往模型广场确认你想用的模型、倍率及计费方式（按量余额或订阅分组）。', href: '/guide/concepts', linkLabel: '了解分组、余额与订阅区别 →' },
  { title: '在控制台创建 API 密钥', desc: '登录 ttapi.cloud 进入「API 密钥」，选择厂商与分组创建专属密钥。', href: '#第二步-创建-api-密钥', linkLabel: '查看创建步骤与截图 →' },
  { title: '导入到 CC Switch 或配置客户端', desc: '桌面端推荐使用 CC Switch 一键导入；开发者也可直接配置 API Base URL。', href: '/integrations/cc-switch', linkLabel: '查看 CC Switch 导入教程 →' },
  { title: '发起第一条请求并核对费用', desc: '重启客户端发出测试请求，随后在控制台「使用记录」确认模型、分组与费用。', href: '#第四步-发起第一次调用', linkLabel: '查看验证要点 →' }
]" />

## 第一步：选好模型和分组

先打开 [模型广场](https://ttapi.cloud/model-plaza) 确认目标模型所属的分组、倍率与价格。

::: tip 确认额度再调用
- **按量分组**消耗账户余额（或团队共享钱包余额）。
- **订阅分组**需要账号持有对应的有效订阅套餐，可在控制台「充值/订阅」购买，在「我的订阅」查看剩余额度与有效期。
- 同一个模型在不同分组下可能存在不同倍率，创建密钥时请核对选中的分组。
:::

## 第二步：创建 API 密钥

登录 [控制台](https://ttapi.cloud/keys) 进入 **「API 密钥」**，点击右上角 **「创建密钥」**：

1. **填写易认名称**：例如 `我的 Codex`、`公司 MacBook`，便于后续区分与单独吊销。
2. **选择厂商与分组**：GPT 选 OpenAI、Claude 选 Anthropic、Gemini 选 Google，国产模型在对应厂商分组中。
3. **按需配置限制**：可设置消费限额、有效期与钱包路由模式（加入团队后可选择走个人或团队钱包），核对无误后点击创建。

![创建 API 密钥界面标注：依次填写名称、选择厂商并选择对应分组](/media/tutorial-create-key.webp)

## 第三步：把密钥导入 CC Switch 或手动接入

回到「API 密钥」列表，找到刚刚创建的密钥，在操作栏中点击 **「导入到 CCS」**，浏览器会通过 `ccswitch://` 协议唤起本机 [CC Switch](https://ccswitch.io/zh/) 确认导入：

- **OpenAI 分组** → 自动映射至 **Codex**（首次使用建议接着完成中文、权限与思考等级配置：[Codex 基础设置与思考等级](/integrations/codex-basic-settings)）
- **Anthropic 分组** → 自动映射至 **Claude Code**（注：不包含 Claude 桌面端，桌面端安装与 CC Switch 配置请看 [Claude 安装与桌面端配置](/integrations/claude-install-and-setup)）
- **Gemini 分组** → 自动映射至 **Gemini CLI**

![API 密钥页面：右上角创建密钥，在对应密钥行点击“导入到 CCS”一键写入配置](/media/tutorial-import-ccs.webp)

::: info 不使用 CC Switch？
你也可以点击密钥行的 **「使用密钥」** 查看标准接入地址与环境变量，或直接参考：
- [主流编程客户端配置（Codex / Claude Code / Cherry Studio）](/integrations/coding-clients)
- [标准 API 协议与代码示例（cURL / Python / Node）](/integrations/api-quickstart)
:::

## 第四步：发起第一次调用

1. **完全重启目标客户端**：在 CC Switch 中确认已勾选启用刚导入的配置，然后退出并重新打开 Codex / Claude Code 等客户端，确保新配置生效。
2. **发送一条简短测试请求**：例如询问一句简单问题，使用当前分组支持的模型 ID。
3. **核对使用记录**：收到回复后，打开控制台 [使用记录](https://ttapi.cloud/usage)，确认记录中的模型名称、钱包归属（个人/团队）和费用符合预期。

## 常见卡点速查

- 点击「导入到 CCS」没有反应 → 查看 [CC Switch 导入排障](/integrations/cc-switch#导入无反应怎么办)
- 遇到 `401` / `403` / `429` 报错 → 查看 [HTTP 错误码速查表](/faq/error-codes)
- 想直接体验网页生图/生视频无需配 Key → 直接阅读 [创意工作台指南](/studio/creative-canvas)
