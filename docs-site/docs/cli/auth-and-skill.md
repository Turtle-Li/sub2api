---
id: cli-auth-and-skill
title: 授权登录与 Agent Skill 托管
category: TTAPI CLI
module: cli
summary: 详解 TTAPI CLI 的桌面浏览器登录、Linux/SSH/云端 Agent 两阶段非阻塞 Device Flow 授权、权限预设，以及托管 Agent Skill 的安装与同步。
keywords:
  - CLI 登录
  - Device Flow
  - 设备码登录
  - Agent Skill
  - preset
  - 权限预设
  - ttapi login
  - ttapi skill install
audience: developer
updated_at: 2026-12-19
ai_kb: true
---

# 授权登录与 Agent Skill 托管

TTAPI CLI 采用独立的 OAuth 授权流程（桌面端 PKCE / 远程端 RFC 8628 Device Flow），**绝不要求你在命令行里粘贴网页 JWT 或明文 API Key**，且所有凭据以 `0600` 权限落盘并支持按设备独立吊销。

## 权限预设（`--preset`）选择

登录时可按最小权限原则指定授权预设：

| 预设参数 | 权限范围 | 适用场景 |
| :--- | :--- | :--- |
| **`--preset full`（默认）** | 完整查询、创作生成，以及删除自己的画布与个人声纹 | 本人交互式主力设备（团队声纹不可经 CLI 删除） |
| **`--preset create`** | 查询与创作生成，**禁止删除**画布和声纹 | 自动化脚本、半托管 Agent 任务 |
| **`--preset read`** | 仅只读查询能力、报价、任务与下载 | 监控巡检、只读分析环境 |

## 方式一：本机桌面登录（macOS / Windows / 桌面 Linux）

执行登录命令后，会自动拉起本机浏览器进入 TTAPI 一键授权确认页：

```bash
ttapi login --base-url "https://ttapi.cloud"
```

如需限制删除权限，加上 `--preset create` 即可。

## 方式二：远程 Linux / SSH / 容器 / 云端 Agent（两阶段非阻塞设备码）

在无图形界面的远程服务器或由 AI Agent 驱动的会话中，请务必使用**两阶段非阻塞 Device Flow**：

### 第 1 步：发起授权申请

```bash
ttapi login --base-url "https://ttapi.cloud" --device --no-wait --json
```

命令会立即返回包含 `login_id`、`verification_uri`、10 位防钓鱼短码 `user_code`、有效期与授权范围的 JSON。

::: danger 安全提醒
- 仅私下向本人转达 `verification_uri` 与 `user_code`，**禁止公开分享短码**，**禁止读取或打印 `device_code`**。
- Agent 在本步骤必须停止并等待人类本人打开网页核对站点并点击批准。
:::

### 第 2 步：用户浏览器批准后领取凭据

在用户完成浏览器点击批准后，在**同一台机器、同一 `TTAPI_CONFIG_DIR`** 下执行：

```bash
ttapi login --complete --login-id "<login_id>" --json
```

若返回 `authorization_pending`，请按 `retry_after` 提示稍等再试；仅在状态返回 `authenticated` 后再继续后续任务。

## 安装与同步托管 Agent Skill

将 TTAPI 官方 `ttapi-creative` Skill 安装到你常用的 AI 编码宿主中后，AI Agent 会自动学会查实时报价、严格遵守资金安全红线并正确拼接多模态参数：

```bash
# 按你的宿主选一个：<claude-code|codex|cursor|openclaw|antigravity|agents>
ttapi skill install --host claude-code --adopt --json

# 如需安装到自定义目录
ttapi skill install --path ./my-skills --adopt --json
```

日常检查托管状态与同步官方更新：

```bash
ttapi skill status --json
ttapi skill sync --json
```

::: tip 随时离线或联网查阅内置指南
在终端中可随时执行 `ttapi guide --topic <director|media|audio|canvas>` 获取最新官方专题文档，无网时加 `--offline` 读取内置副本。
:::
