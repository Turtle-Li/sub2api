---
id: integrations-cc-switch
title: CC Switch 一键导入
category: 客户端与 API 接入
module: integrations
summary: 通过 CC Switch（CCS）桌面工具一键导入 TTAPI 密钥与连接配置，快速切换 Codex、Claude Code 与 Gemini CLI。
keywords:
  - CC Switch
  - CCS
  - 一键导入
  - ccswitch://
  - Codex 导入
  - Claude Code 导入
  - Claude 桌面端
  - Claude Desktop
audience: all
updated_at: 2026-12-20
ai_kb: true
faq_pairs:
  - q: 点击“导入到 CCS”没有反应怎么办？
    a: 先确认已安装并至少打开过一次 CC Switch 桌面版，浏览器弹窗询问打开外部应用时选择允许；若仍无反应，请重新安装官方最新版本以重新注册 ccswitch:// 协议，再重试导入。
  - q: 为什么后台点击“导入到 CCS”只导入了 Claude Code，Claude 桌面端没有导入？
    a: TTAPI 控制台一键导入目前仅写入 CC Switch 的 Claude（Claude Code）页签，不会自动写入 Claude Desktop（Claude 桌面端）页签。请更新到新版 CC Switch，切到左侧 Claude Desktop 面板，点击“将 Claude Code 中已有的供应商导入”或手动新增 Base URL 为 https://api.ttapi.cloud（不带 /v1）的 TTAPI 供应商，启用后彻底重启 Claude 桌面端即可。
---

# CC Switch 一键导入

**CC Switch（简称 CCS）** 是一款用来管理与一键切换 AI 编程客户端连接配置的桌面工具。通过 TTAPI 控制台内置的深链能力，你无需手动编辑配置文件即可完成接入。

## 第一步：安装 CC Switch

首次使用请先下载与你的系统（macOS Apple Silicon / Intel、Windows、Linux）匹配的官方安装包：

- **官方网站**：[https://ccswitch.io/zh/](https://ccswitch.io/zh/)
- **GitHub 官方 Releases**：[https://github.com/farion1231/cc-switch/releases/latest](https://github.com/farion1231/cc-switch/releases/latest)

::: tip 安装后务必先启动一次
安装完成后请手动打开一次 CC Switch，让操作系统完成 `ccswitch://` 自定义协议的注册，否则浏览器点击导入时可能无法唤起应用。
:::

## 第二步：从 TTAPI 控制台一键导入

1. 登录 [TTAPI API 密钥管理](https://ttapi.cloud/keys)，创建或找到目标 API 密钥。
2. 点击该密钥操作栏中的 **「导入到 CCS」**。
3. 浏览器弹出“是否允许打开 CC Switch”提示时，点击允许。
4. 在 CC Switch 确认导入并**启用（设为当前激活配置）**。

![API 密钥页面“导入到 CCS”操作入口](/media/tutorial-import-ccs.webp)

### 平台自动映射规则

控制台会根据密钥所绑定的分组平台自动识别目标客户端：

| TTAPI 分组平台 | 导入目标客户端 | 说明 |
| :--- | :--- | :--- |
| **OpenAI 分组** | Codex | 自动写入 Base URL、模型默认值与 WebSocket/HTTP 兼容配置；**拉取/添加模型时记得同时勾选「思考等级」**，否则 Codex 找不到对应思考档位（详见 [Codex 基础设置与思考等级](/integrations/codex-basic-settings)） |
| **Anthropic 分组** | Claude Code | 自动写入 Anthropic 兼容端点与认证头（**不包含 Claude 桌面端，桌面端需按下方步骤补充**） |
| **Gemini 分组** | Gemini CLI | 自动写入 Gemini 接入端点与认证配置 |
| **Antigravity 分组** | Claude 或 Gemini | 导入前会弹出选择，按你需要选定目标客户端 |

::: warning 使用 Claude 桌面端（Claude Desktop）必看
控制台「导入到 CCS」目前**只导入 Claude Code**，不会自动导入 **Claude 桌面端**。

如需在 Claude 桌面端使用 TTAPI：
1. 先按上方步骤完成一次 Anthropic 分组的 **「导入到 CCS」**（写入 Claude Code 页签）。
2. 在新版 CC Switch 左侧切换到 **Claude Desktop** 面板（看不到入口时先去 **设置 → 通用 → 应用可见性** 开启）。
3. 点击 **「将 Claude Code 中已有的供应商导入」** 一键同步，或点右上角 **`+`** 手动新增（Base URL 填 `https://api.ttapi.cloud`，**不要加 `/v1`**，保持「需要模型映射」关闭）。
4. 点击 **「启用」** 后，**完全退出并重新打开 Claude 桌面端**（macOS 按 `Cmd + Q`，Windows 退出系统托盘进程）。

完整的安装方法（含地区受限绕过与让 Codex 自动安装提示词）、桌面端详细配置及探测连不上说明，请查看 [Claude 安装与桌面端配置](/integrations/claude-install-and-setup)。
:::

## 第三步：启用并重启客户端

1. 在 CC Switch 列表中切换到对应客户端页签（如 Codex、Claude Code 或 Claude Desktop），确认刚导入的 TTAPI 配置处于**已启用**状态。
2. **完全退出并重新打开** Codex / Claude Code / Claude 桌面端 / 终端会话，确保环境变量和配置文件被重新加载。

::: info 在 CC Switch 中点测速 / 连接探测失败怎么办？
由于 TTAPI 的 Claude 专属上游仅允许标准 Claude Code 客户端调用（`claude_code_only`），在 CC Switch 或 Claude 桌面端触发的连接探测、测速或模型列表拉取可能会被拦截并提示失败，但这**不影响实际对话使用**。配置启用并彻底重启后，请直接发起真实对话验证。详见 [Claude 安装与桌面端配置](/integrations/claude-install-and-setup)。
:::

## 导入无反应怎么办

遇到导入或生效异常时，按以下顺序排查：

### 1. 点击“导入到 CCS”浏览器没有任何反应
- 确认本机已安装并至少运行过一次 CC Switch 桌面版。
- 检查浏览器地址栏右侧是否拦截了外部协议弹窗，手动允许 `ccswitch://` 唤起。
- 若仍无效，重新安装官方最新版 CC Switch 以修复系统协议注册，再重试导入。

### 2. 已经导入成功，但客户端仍在走旧配置
- 检查 CC Switch 中是否只是“导入”而没有点“启用”。
- 检查客户端所在终端或 IDE（如 VS Code / Cursor）是否通过 Shell 环境变量（`~/.zshrc`、`~/.bashrc`）硬编码覆盖了 `OPENAI_BASE_URL` / `ANTHROPIC_BASE_URL`。
- 完全退出客户端进程后重新启动。

### 3. 提示权限或模型不可用
- 核对密钥绑定分组是否与你请求的模型一致，并检查账户余额或对应订阅分组是否有效。详见 [HTTP 错误码与客户端排障](/faq/error-codes)。
