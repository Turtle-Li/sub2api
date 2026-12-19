---
id: cli-index
title: TTAPI CLI 简介与一键安装
category: TTAPI CLI
module: cli
summary: 安装并验证 TTAPI CLI（原 ttai），在 macOS、Linux、Windows 终端或 AI Agent 中直接调用全链路生图、生视频、配音、配乐与画布成片能力。
keywords:
  - TTAPI CLI
  - ttapi 安装
  - 命令行工具
  - 一键安装
  - ttapi update
  - ttai 升级
audience: developer
updated_at: 2026-12-19
ai_kb: true
---

# TTAPI CLI 简介与一键安装

**TTAPI CLI（`ttapi`）** 是面向开发者、脚本流水线与 AI Coding Agent（Claude Code / Codex / Cursor / Antigravity / OpenClaw）的官方命令行工具。通过它可以直接查询实时模型与价格、执行零扣费报价、调用全线生图/生视频/TTS/声纹/AI BGM，并编排导出无限画布成片。

![TTAPI CLI 自动化创作与 Agent 编排流水线示意](/docs-art/bento-cli.webp)

## 一键安装（自动校验 SHA-256）

<LiveCliInstall />

::: info 关于旧版 `ttai` / `sub2` 的兼容与无缝升级
如果你之前安装过旧版 `ttai` CLI，本机既有授权会自动沿用；运行新版安装脚本或执行 `ttapi update` 即可无缝迁移至最新版 `ttapi` 二进制。
:::

## 无 HOME 环境与自定义目录

在容器、CI 或无常规 `HOME` 目录的 Linux 环境中，先显式指定安装路径与配置目录（必须为绝对路径）：

```bash
export TTAPI_INSTALL_DIR="/opt/bin"
export TTAPI_CONFIG_DIR="/var/lib/ttapi-cli"
```

## 验证安装与检查健康状态

安装完成后，检查命令路径、运行诊断并确认登录态：

```bash
command -v ttapi || ls -l "$HOME/.local/bin/ttapi"
ttapi doctor --json
ttapi auth status --json
```

## 保持版本更新

CLI 每次响应都会附带版本与技能提醒（`meta.notices` 与 `cli_release`）。当收到 `CLI_UPDATE_*` 提示时，执行自更新命令即可：

```bash
ttapi update
```

## 下一步

<DocCardGrid :items="[
  { title: '授权登录与托管 Agent Skill', badge: '必读', desc: '完成本机浏览器登录或 Linux 无头服务器两阶段 Device Flow 授权，并将官方 Skill 接入你的 Agent。', href: '/cli/auth-and-skill' },
  { title: '核心命令全集与编排模板', badge: '速查', desc: '生图、生视频、配音、声纹、BGM、AI 导演与 storyboard.json / export.json 完整示例。', href: '/cli/commands' }
]" />
