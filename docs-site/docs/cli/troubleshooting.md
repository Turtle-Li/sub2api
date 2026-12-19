---
id: cli-troubleshooting
title: 诊断排障与资金安全红线
category: TTAPI CLI
module: cli
summary: 排查 TTAPI CLI 环境、存储权限、画布版本冲突、网络超时防重提与资金安全红线。
keywords:
  - ttapi doctor
  - poll_only
  - 幂等键
  - 409 版本冲突
  - CLI 排障
  - 资金安全
audience: developer
updated_at: 2026-12-19
ai_kb: true
---

# 诊断排障与资金安全红线

![TTAPI CLI 安全边界与凭证保护示意](/docs-art/cli-security.webp)

## 用 `ttapi doctor` 一键体检

遇到环境路径、凭据权限、网络连通或本地文件锁异常时，先运行内置诊断命令：

```bash
ttapi doctor --check-storage --json
ttapi auth status --json
```

常见诊断项含义：
- **凭据权限检查**：确认 `credentials.json` 权限为 `0600` 且跨进程文件锁可用。
- **登录态刷新**：当 `logged_in: true`、`refresh_uncertain: false` 且 `access_valid` 或 `can_refresh` 为真时可直接运行；否则按提示重新 `ttapi login`。
- **无 HOME 环境**：显式配置 `TTAPI_INSTALL_DIR` 与绝对路径 `TTAPI_CONFIG_DIR` 后重试。

## 五条必须遵守的资金与幂等红线

::: danger 自动化脚本与 AI Agent 必守规则
1. **遇 `poll_only` 或超时严禁换键重提**：付费任务提交后若遇网络超时、结果不明或响应包含 `retry_policy: "poll_only"`，**只能保留原任务 ID / `Idempotency-Key` 查询状态**，严禁换新键重新提交，防止重复扣费。
2. **先报价后提交**：每次提交前以完全一致的参数与素材调用 `quote`（或 `--dry-run`）；参数或 `pricing_revision` 发生变化必须重新报价确认。
3. **核对永久余额与赠金**：仅 `llm` 与 `image` 可用赠金；`director`、`video`、`audio_tts`、`audio_bgm`、`voice_enroll` 仅消耗永久余额。
4. **严禁向外部下载链接透传令牌**：下载成片必须使用 `ttapi ... download` 命令，不得手动携带 `Authorization: Bearer` 访问签名 COS URL。
5. **严禁泄露本地凭据文件**：不得读取、输出或打包 `credentials.json`、`device-pending.json` 及 `ttapi_at_*` / `ttapi_rt_*` / `ttapi_dc_*` 令牌。
:::

## 常见 CLI 报错处理

| 现象 / 错误 | 原因 | 解决方法 |
| :--- | :--- | :--- |
| **`409 Conflict`（画布写入失败）** | 画布已在网页端或其他会话被修改，本地 `revision` 过期 | 先执行 `ttapi canvas get "$canvas_id" --json` 获取最新 `revision` 并合并差异，切勿盲目覆盖 |
| **`pricing_revision` 校验失败** | 报价后模型单价或规格变更，或未传 `--quote-id` | 重新执行 `quote` 获取最新 `pricing_revision` 并在提交时通过 `--quote-id` 传入 |
| **团队声纹无法删除** | 安全策略禁止经 CLI 删除团队共享声纹 | 请团队管理员登录网页控制台统一管理团队声纹 |
| **收到 `CLI_UPDATE_*` 提醒** | 当前 CLI 版本落后于服务端要求 | 运行 `ttapi update` 升级后再继续操作 |
| **收到 `SKILL_UPDATED` / `SKILL_BREAKING`** | 官方 Agent Skill 规范已更新 | 核对变更后运行 `ttapi skill sync --json` 同步最新规范 |
