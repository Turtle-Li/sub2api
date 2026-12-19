---
id: cli-agent-workflows
title: AI Agent 自动化编排实战
category: TTAPI CLI
module: cli
summary: 教你在 Claude Code、Codex、Cursor 或 Antigravity 中接入 TTAPI 托管 Skill，用自然语言让 AI Agent 安全完成查价、生图、生视频与画布成片导出。
keywords:
  - AI Agent
  - Agent Skill
  - Claude Code 出片
  - Codex 出片
  - 自动化工作流
  - 自然语言出片
  - ttapi-creative
audience: developer
updated_at: 2026-12-19
ai_kb: true
---

# AI Agent 自动化编排实战

装好 [TTAPI CLI](/cli/) 并挂载托管 Skill（`ttapi-creative`）后，你不需要自己背任何 CLI 参数——直接用中文在 **Claude Code、Codex、Cursor 或 Antigravity** 里提需求，Agent 会自动遵守报价确认与资金安全红线，把整条创作流水线跑完。

## 第一步：一次性完成接入

```bash
# 1. 完成本机或 Linux Device Flow 登录（自动化场景推荐 --preset create 防误删）
ttapi login --base-url "https://ttapi.cloud" --preset create

# 2. 将官方托管 Skill 安装到你的 Agent 宿主
ttapi skill install --host claude-code --adopt --json
# 其他宿主可选：codex | cursor | openclaw | antigravity | agents
```

新开一个 Agent 对话会话，无需再贴任何 URL 或文档链接，Agent 即可自动命中 `ttapi-creative` 技能。

## 第二步：直接可用的 4 套 Agent 对话指令

### 场景 1：让 Agent 先查价给三档方案，你点头再出图
```text
用 ttapi 帮我设计一张极简哑光黑桌面音箱的 16:9 宣传海报。
先查当前可用的生图模型实时价格，给我列高性价比/主力/旗舰 2-3 个选项和精确报价，等我选定后再生成并保存到 ./poster.png。
```

### 场景 2：从现有图片生成首尾帧广告视频
```text
用 ttapi 把 ./frame_start.png 作为首帧、./frame_end.png 作为尾帧，生成一条 5 秒 1080p 产品微距推轨视频。
请先核对支持首尾帧的实时视频模型，用 quote 报出精确价格，我确认后再提交并下载到 ./clip.mp4。
```

### 场景 3：一句话让 Agent 全链路建画布、配音加 BGM 并导出成片
```text
用 ttapi 帮我做一条 3 镜头的咖啡品牌清晨概念短片：
1. 先建一个新画布，用 AI 导演规划 3 镜分镜（先 quote 报价给我确认）；
2. 分镜确认后，帮我挑性价比高的生视频模型逐镜报价并出片（关闭视频原生背景音乐）；
3. 用中文温柔女声合成逐镜旁白，再选一首「清晨治愈」纯音乐 BGM；
4. 开启旁白压低和高潮对齐第 2 镜，云端导出最终成片到 ./coffee_ad.mp4。
```

### 场景 4：无头 Linux 服务器 / 远程容器自动化
```text
我们在远程 Linux 容器里运行，请按 ttapi 两阶段 Device Flow 发起授权，把短码和网址发给我批准，不要阻塞超时；批准后再帮我查余额并跑任务。
```

## Agent 执行时的内置安全保障

接入官方托管 Skill 后，Agent 会严格遵循以下防护策略：
1. **绝不盲目扣费**：所有付费动作（导演、生图、生视频、TTS、声纹、BGM）提交前都会先跑零扣费 `quote` / `--dry-run` 向你确认总价。
2. **绝不乱猜模型参数**：每次按需查 `ttapi capabilities --module <name> --compact --json`，严格以实时画幅、时长和售价为准。
3. **绝不重复扣费**：提交超时或遇 `poll_only` 时只按原 ID 轮询，严禁换幂等键重提。
4. **绝不泄露凭据**：严禁读取或打印 `credentials.json` 与 `ttapi_at_*` 令牌，且所有文件下载统一走 `ttapi ... download`。
