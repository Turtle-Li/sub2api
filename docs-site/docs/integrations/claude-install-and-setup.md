---
id: integrations-claude-install-and-setup
title: Claude 安装与桌面端配置
category: 客户端与 API 接入
module: integrations
summary: 覆盖 Claude Code 与 Claude 桌面端（Claude Desktop）在地区受限环境下的安装方式（主推让 Codex 协助安装并提供可复制提示词，另附官方直链/包管理器自装路线）、CC Switch 中 Claude 桌面端的独立配置步骤，以及上游仅限 Claude Code 导致探测连不上但实际正常使用的排障说明。
keywords:
  - Claude 安装
  - Claude 桌面端
  - Claude Desktop
  - Claude Code 安装
  - 地区不可用
  - App unavailable in region
  - Codex 协助安装
  - downloads.claude.ai
  - CC Switch Claude Desktop
  - 探测连不上
  - claude_code_only
audience: all
updated_at: 2026-12-20
ai_kb: true
faq_pairs:
  - q: 地区不在 Claude 可用范围，一直安装失败怎么装 Claude Code 和 Claude 桌面端？
    a: 最省心的方法是直接让已装好的 Codex 帮你自动安装（可复制本文档提供的提示词）。如需手动安装，请避开容易触发地区拦截的 claude.ai 网页，改走官方二进制源 downloads.claude.ai 或系统包管理器：macOS 用 brew install --cask claude 和 brew install --cask claude-code（或直读 downloads.claude.ai 清单），Windows 用 winget install Anthropic.Claude / Microsoft Store 与 winget install Anthropic.ClaudeCode，Claude Code 也可通过 npm 国内镜像安装。
  - q: 为什么 TTAPI 后台点击“导入到 CCS”只导入了 Claude Code，Claude 桌面端没有配置？
    a: 控制台“导入到 CCS”目前只会把 Anthropic 分组密钥写入 CC Switch 的 Claude（Claude Code）页签，不会自动写入 Claude Desktop（Claude 桌面端）页签。请打开 CC Switch，切换到左侧的 Claude Desktop 面板（如未显示，先到设置 → 通用 → 应用可见性开启），点击“将 Claude Code 中已有的供应商导入”或手动新增 TTAPI 供应商并启用，然后完全退出并重启 Claude 桌面端即可。
  - q: 用 Claude 桌面端时，连接探测、测速或拉取模型列表失败/报 403，是不是配置坏了？
    a: 不一定是配置坏了。由于 TTAPI 的 Claude 专属上游不允许非 Claude Code 客户端调用（claude_code_only），CC Switch 测速、连接探测或桌面端拉取 /v1/models 等不带完整 Claude Code 身份特征的探针请求会被拦截并提示连不上；但只要配置启用并完全重启 Claude 桌面端，实际在 Code 会话中发起真实对话是正常可用的。
---

# Claude 安装与桌面端配置

很多用户在安装 **Claude Code** 和 **Claude 桌面端（Claude Desktop）** 时会反复卡在「当前地区不可用（App unavailable in region / 403）」或下载页打不开；安装完成后，也常遇到 **TTAPI 后台一键导入只配好了 Claude Code、桌面端还没生效**，或者 **探测连不上但实际能用** 的困惑。

本页按 **「安装 → CC Switch 配置 → 常见现象与排障」** 三个阶段一次讲透。

::: info 先分清两个客户端
- **Claude Code（CLI 命令行）**：在终端或 IDE 里运行 `claude`，配置文件位于 `~/.claude/settings.json`，支持 TTAPI 控制台 **「导入到 CCS」** 一键写入。
- **Claude 桌面端（Claude Desktop）**：独立的 macOS / Windows 图形化桌面应用，内部同时包含桌面外壳与内置 Claude Code 运行时，使用独立的 3P（第三方）配置目录。
- **建议两个一起安装**：日常既可在终端跑 Claude Code，也能在桌面端图形界面里使用。
:::

---

## 一、安装 Claude Code 与 Claude 桌面端

### 方案 A（最推荐）：直接让 Codex 帮你自动安装

如果你电脑上已经装好了 **Codex**（命令行或桌面端），最省事的办法就是**直接让 Codex 识别你的系统并帮你把 Claude Code 和 Claude 桌面端都装好**——它会自动避开容易弹地区限制的官网网页，直接通过官方二进制源或包管理器安装，并帮你验好版本。

直接复制下面整段提示词发给 Codex 即可：

```text
请帮我在当前这台电脑上同时安装最新官方正版的 Claude Code（CLI）和 Claude 桌面端（Claude Desktop）。

要求与约束：
1. 先检查我当前的操作系统（macOS / Windows / Linux）、CPU 架构（arm64 / x64），以及本机是否已安装 brew / winget / npm / curl / git，再决定最稳妥的安装方式。
2. 我所在网络直接打开 claude.ai 网页可能会触发地区限制或 403，请优先避开 claude.ai 网页下载页，改用 Anthropic 官方分发源或系统官方包管理器安装：
   - macOS：
     * Claude 桌面端：优先 `brew install --cask claude`；若没有 Homebrew，请从官方发布清单 `https://downloads.claude.ai/releases/darwin/universal/RELEASES.json` 读取最新 `updateTo.url` 下载官方原版 zip 并解压安装到 `/Applications/Claude.app`。
     * Claude Code：优先 `brew install --cask claude-code`；若没有 Homebrew，请从 `https://downloads.claude.ai/claude-code-releases/stable` 读取最新版本号，直接下载 `https://downloads.claude.ai/claude-code-releases/<版本号>/darwin-<arm64|x64>/claude` 安装到 `~/.local/bin/claude` 并配置 PATH（或用 `npm install -g @anthropic-ai/claude-code --registry=https://registry.npmmirror.com` 兜底）。
   - Windows：
     * Claude 桌面端：优先 `winget install Anthropic.Claude`（或 Microsoft Store 包 ID `9P6K58THS811`）；如果 WinGet/商店受区域限制，请一步步指导我临时切换系统区域后安装。
     * Claude Code：优先 `winget install Anthropic.ClaudeCode` 或从 `https://downloads.claude.ai/claude-code-releases/stable` 读取版本号直接下载 `https://downloads.claude.ai/claude-code-releases/<版本号>/win32-<x64|arm64>/claude.exe` 并加入 PATH（或用 `npm install -g @anthropic-ai/claude-code --registry=https://registry.npmmirror.com` 兜底，并检查 Git for Windows / Git Bash 是否已安装）。
3. 严禁下载来历不明的第三方打包站或网盘文件，只能使用官方源（downloads.claude.ai / Homebrew / WinGet / Microsoft Store / npm 官方包）。
4. 安装过程中不要修改、清空或覆盖我现有的 `~/.claude/settings.json`、`~/.codex/` 或 CC Switch 里的任何 API Key 配置。
5. 安装完成后执行验证（确认 `claude --version` 正常输出、确认 Claude 桌面端已安装到位），并简洁告诉我安装路径和下一步该做什么。
```

::: tip 为什么推荐让 Codex 装？
不同电脑的芯片架构（Intel / Apple Silicon / Windows x64 / ARM64）、环境变量 `PATH`、Homebrew / WinGet / Git Bash 缺失情况各不相同。让 Codex 根据本机环境实时报错实时修，通常 1～3 分钟就能全部搞定。
:::

---

### 方案 B：手动绕过官网地区页自行安装

如果你想自己动手安装，核心思路是：**不要在浏览器里死磕 `claude.ai/download` 网页**（该域名带 Cloudflare 校验和严格地区拦截，容易直接报 `App unavailable in region` 或 `403`），而是改走 **Anthropic 官方静态分发源 `downloads.claude.ai`**、**系统包管理器（Homebrew / WinGet / Microsoft Store）** 或 **npm 国内镜像** 直接把官方原版安装包拿到本机。

#### 1. 安装 Claude 桌面端（Claude Desktop）

::: code-group
```bash [macOS · Homebrew（推荐）]
# 底层直接从 downloads.claude.ai 拉取官方原版 Claude.app（同时支持 M 系列与 Intel）
brew install --cask claude
```

```bash [macOS · 无 Homebrew 直下官方包]
# 直接读取官方发布清单 downloads.claude.ai，自动下载最新原版 zip 并安装到 /Applications
URL=$(curl -fsSL "https://downloads.claude.ai/releases/darwin/universal/RELEASES.json" \
  | python3 -c 'import sys,json; print(json.load(sys.stdin)["releases"][0]["updateTo"]["url"])')
curl -fL "$URL" -o /tmp/Claude-latest.zip
unzip -qo /tmp/Claude-latest.zip -d /tmp/claude-unpack
rm -rf /Applications/Claude.app && mv /tmp/claude-unpack/Claude.app /Applications/
rm -rf /tmp/Claude-latest.zip /tmp/claude-unpack
```

```powershell [Windows · WinGet / 商店（推荐）]
# 方式 1：使用 Windows 官方包管理器 WinGet 安装
winget install Anthropic.Claude

# 方式 2：直接按 Microsoft Store 产品 ID 安装
winget install --id 9P6K58THS811
```
:::

::: info Windows 商店 / WinGet 搜不到或提示不可用？
1. 打开 **Windows 设置 → 时间和语言 → 语言和区域**，将 **「国家或地区」** 临时切换为 **美国** 或 **新加坡**（仅切换地区，不用改显示语言）。
2. 完全关闭后重新打开 **Microsoft Store**，搜索 **`Claude`**（认准发布者 **`Anthropic, PBC`**）点击获取安装；或者回到 PowerShell 重跑 `winget install Anthropic.Claude`。
3. 安装完成后，可随时把 Windows 地区设置切回原地区，不影响已装好的应用。
:::

::: details 已有可用地区代理节点？也可使用官方直链下载器
如果你的浏览器当前出口本身就在 Claude 支持的地区（如美国 / 日本 / 新加坡等），也可以直接访问官方重定向链接下载安装包：
- **macOS（Universal DMG）**：`https://claude.ai/api/desktop/darwin/universal/dmg/latest/redirect`
- **Windows x64 安装包**：`https://claude.ai/api/desktop/win32/x64/setup/latest/redirect`
- **Windows ARM64 安装包**：`https://claude.ai/api/desktop/win32/arm64/setup/latest/redirect`

> 若浏览器提示地区不可用或 403，请直接改用上方 `downloads.claude.ai` / Homebrew / WinGet 方式，无需反复刷新该链接。
:::

#### 2. 安装 Claude Code（命令行 CLI）

::: code-group
```bash [macOS · Homebrew（推荐）]
brew install --cask claude-code
claude --version
```

```bash [macOS / Linux · 直连官方源 downloads.claude.ai]
# 不经过 claude.ai/install.sh，直接从官方二进制源拉取最新稳定版
VER=$(curl -fsSL "https://downloads.claude.ai/claude-code-releases/stable")
OS=$(uname -s | tr '[:upper:]' '[:lower:]')
ARCH=$(uname -m)
[ "$ARCH" = "x86_64" ] && ARCH="x64"
[ "$ARCH" = "aarch64" ] && ARCH="arm64"

mkdir -p "$HOME/.local/bin"
curl -fL "https://downloads.claude.ai/claude-code-releases/${VER}/${OS}-${ARCH}/claude" -o "$HOME/.local/bin/claude"
chmod +x "$HOME/.local/bin/claude"
export PATH="$HOME/.local/bin:$PATH"
claude --version
```

```powershell [Windows · WinGet 或直连官方源]
# 方式 1：WinGet 一键安装
winget install Anthropic.ClaudeCode

# 方式 2：PowerShell 直接从 downloads.claude.ai 拉取最新稳定版 claude.exe
$ver = (Invoke-RestMethod "https://downloads.claude.ai/claude-code-releases/stable").Trim()
$arch = if ($env:PROCESSOR_ARCHITECTURE -eq "ARM64") { "arm64" } else { "x64" }
$dir = Join-Path $env:LOCALAPPDATA "Programs\claude-code"
New-Item -ItemType Directory -Force -Path $dir | Out-Null
Invoke-WebRequest "https://downloads.claude.ai/claude-code-releases/$ver/win32-$arch/claude.exe" -OutFile (Join-Path $dir "claude.exe")
[Environment]::SetEnvironmentVariable("Path", "$env:Path;$dir", "User")
# 重新打开一个 PowerShell 窗口后执行：
claude --version
```

```bash [跨平台兜底 · npm 国内镜像（无海外网络可用）]
# 要求本机已安装 Node.js >= 18（Windows 需同时安装 Git for Windows）
npm install -g @anthropic-ai/claude-code --registry=https://registry.npmmirror.com
claude --version
```
:::

::: warning Windows 安装 Claude Code 必看
- Claude Code 在 Windows 上运行依赖 **Git Bash**，如果尚未安装请先安装 [Git for Windows](https://git-scm.com/downloads/win)。
- 安装完毕后**请重新打开一个新的终端窗口**，再运行 `claude --version` 验证 `PATH` 是否生效。
:::

---

## 二、在 CC Switch 中配置 Claude Code 与 Claude 桌面端

::: warning 重要差异：后台「导入到 CCS」不会自动导入 Claude 桌面端
TTAPI 控制台 [API 密钥管理](https://ttapi.cloud/keys) 中的 **「导入到 CCS」** 按钮，目前只会把 Anthropic 分组配置导入到 CC Switch 的 **Claude（Claude Code）** 页签，**不会自动写入 Claude Desktop（Claude 桌面端）页签**。

如果你同时使用 Claude 桌面端，请按下面步骤在 CC Switch 的 **Claude Desktop** 面板里补齐一次配置（只需操作一次）。
:::

### 第一步：安装最新版 CC Switch 并先导入 Claude Code

1. 下载并安装最新版 [CC Switch](https://ccswitch.io/zh/)（[GitHub Releases](https://github.com/farion1231/cc-switch/releases/latest)），确保版本支持 **Claude Desktop** 面板。
2. 安装后手动打开一次 CC Switch。
3. 登录 [TTAPI API 密钥管理](https://ttapi.cloud/keys)，找到绑定 **Anthropic 分组** 的密钥，点击操作栏中的 **「导入到 CCS」**，在 CC Switch 确认导入并**启用**。
   - 至此，命令行版 **Claude Code** 已经配置完毕（重启终端运行 `claude` 即可使用）。

### 第二步：切换到 CC Switch 的 `Claude Desktop` 面板

在 CC Switch 左侧应用切换器中，点击 **Claude Desktop**（注意它与 `Claude` 是两个独立入口，图标右下角带有区分小图标）。

- 如果左侧看不到 **Claude Desktop**，请前往 CC Switch：**设置 → 通用 → 应用可见性**，将 **Claude Desktop** 开关打开。

### 第三步：导入或手动添加 TTAPI 供应商（二选一）

#### 方式 1（最省事，推荐）：直接从 Claude Code 一键同步过来

首次进入 **Claude Desktop** 面板且列表为空时，直接点击界面中的 **「将 Claude Code 中已有的供应商导入」**：
- CC Switch 会自动把刚才从 TTAPI 控制台导入到 Claude Code 的接口地址与 API Key 同步到 Claude Desktop 面板，无需再手动复制粘贴。
- 导入后核对一下该条配置：
  - **接口地址（Base URL）**：`https://api.ttapi.cloud`（**末尾不要带 `/v1`**）
  - **API Key**：为你绑定 Anthropic 分组的 `sk-...` 密钥
  - **工作模式**：TTAPI 原生 Anthropic 分组保持 **「需要模型映射」关闭（直连模式）** 即可。

#### 方式 2：在 Claude Desktop 面板手动新增供应商

如果界面没有出现一键导入提示，或想单独配置另一把密钥：

1. 在 **Claude Desktop** 面板点击右上角 **`+`** 添加供应商，选择 **自定义供应商**。
2. 按下表填写核心配置：

| 配置项 | 填写内容 | 注意事项 |
| :--- | :--- | :--- |
| **供应商名称** | `TTAPI`（可自定义） | 仅用于界面识别 |
| **接口地址（Base URL）** | `https://api.ttapi.cloud` | **不要在末尾加 `/v1`**；若直连波动可改用 `https://api-proxy.ttapi.cloud` |
| **API Key** | 你的 TTAPI `sk-...` 密钥 | 需绑定 **Anthropic 分组**（或包含 Claude 的复合分组） |
| **需要模型映射** | **保持关闭（直连模式）** | 仅当你想在 Claude Desktop 里接 DeepSeek / Kimi / OpenAI 等非 Claude 模型时，才需要开启并同时打开 CC Switch 本地路由 |

3. 点击 **保存 / 添加**。

::: details 高级说明：什么时候才需要「模型映射」或「手动指定模型列表」？
- **常规调用 TTAPI 的 Claude 模型**：保持「需要模型映射」**关闭（直连模式）** 即可，配置启用后甚至不需要让 CC Switch 一直在后台跑本地路由。
- **若直连模式下 Claude 桌面端下拉菜单没刷出模型**：这是因为上游拦截了非 Claude Code 的 `/v1/models` 探测请求（见下文说明）。你可以在编辑供应商时展开 **「手动指定 Claude Desktop 模型列表」**，按 [模型广场](https://ttapi.cloud/model-plaza) 中你分组支持的最新 Claude 角色模型 ID（格式需为 `claude-sonnet-*` / `claude-opus-*` / `claude-haiku-*`）手动填入，保存并重新启用即可。
- **想在 Claude 桌面端里跑非 Claude 模型（如 DeepSeek / OpenAI / Gemini）**：勾选 **「需要模型映射」**，在 CC Switch **设置 → 路由 → 本地路由** 打开 **「在主页面显示本地路由开关」**，回到 Claude Desktop 面板打开右上角本地路由开关并保持 CC Switch 后台运行。
:::

### 第四步：启用配置并彻底重启 Claude 桌面端

1. 在 CC Switch 的 **Claude Desktop** 面板中，找到刚添加的 **TTAPI** 卡片，点击 **「启用」**。
2. **彻底退出并重新打开 Claude 桌面端**（关键一步）：
   - **macOS**：按 `Cmd + Q` 完全退出（不要只点左上角红叉），再重新打开 `Claude`。
   - **Windows**：右键右下角系统托盘里的 Claude 图标选择退出（或任务管理器结束 `Claude` 进程），再重新打开。

::: danger 切换供应商后必须彻底重启 Claude 桌面端
Claude Desktop 只在启动时读取 3P 配置文件，**不会热重载**。如果只是最小化窗口或切回界面，它仍然在跑旧配置（或官方登录页）。
:::

---

## 三、常见问题与正常现象说明

### 1. 为什么在 Claude 桌面端 / CC Switch 里做连接探测、测速或拉模型列表会连不上，但实际使用是正常的？

**这是完全正常的现象，不需要担心，也不代表你的配置或密钥坏了。**

- **核心原因**：TTAPI 的 Claude 专属上游通道不允许非 **Claude Code** 客户端调用（服务端开启了 `claude_code_only` 客户端校验，会核验 `User-Agent` 是否为官方 `claude-cli/x.x.x` 以及完整的 Claude Code 协议特征）。
- **哪些请求会被拦截**：
  - 在 CC Switch 中点击「测试连接 / 测速 / 获取模型列表」发出的探测请求；
  - Claude 桌面端外壳启动时自动发出的部分健康探测、状态检测或 `GET /v1/models` 请求；
  - 任何非 Claude Code 运行时发出的轻量探针请求。
  这些请求都会被上游网关直接拒绝，因此你可能会在探测页看到 **连不上、连接失败、超时红叉或 `403`**。
- **为什么实际使用是正常的**：当你在 **Claude 桌面端（内置 Claude Code / Code 会话）** 或终端 `claude` 中**真正发送一条编程/对话消息**时，请求由官方 Claude Code 运行时发出，携带完整的官方身份特征，能够顺利通过上游校验。
- **正确的验证方式**：**请忽略测速/探测按钮的失败提示**，直接完成启用并彻底重启 Claude 桌面端，发起一条真实对话（如 `你好，确认一下当前连接`），只要模型正常回复且在 [TTAPI 使用记录](https://ttapi.cloud/usage) 中能看到本次请求，就说明已经完全接通！

::: tip 如果你需要在非 Claude Code 的通用聊天场景调 Claude
请到控制台创建绑定**不带 `claude_code_only` 限制的标准按量 Anthropic 分组**的 API 密钥，再配置到通用聊天客户端（如 Cherry Studio 等）。详见 [客户端接入与 `claude_code_only` 说明](/faq/client-and-network#为什么提示-claude-code-only-或拒绝非-claude-code-请求)。
:::

### 2. 打开 Claude 桌面端仍然跳官方登录页、或提示“App unavailable in region”？

按以下 3 步排查：
1. 打开 CC Switch → 左侧切到 **Claude Desktop** 面板 → 确认当前激活的是你配置的 **TTAPI**（而不是 `Claude Desktop Official`），且面板顶部没有「配置需要检查」的红色警告。
2. 确认已**彻底退出并重新启动** Claude 桌面端（macOS 用 `Cmd + Q`，Windows 退出系统托盘常驻进程）。
3. 如果之前登录过官方账号残留了旧 OAuth 登录态，可在终端运行一次：
   ```bash
   claude auth logout
   ```
   然后重新在 CC Switch 点击一次 **启用 TTAPI**，再重启 Claude 桌面端。

### 3. 安装后在终端输入 `claude` 提示 `command not found` 或「不是内部或外部命令」？

- **原因**：新安装的可执行文件目录尚未加载到当前终端的 `PATH` 中。
- **处理**：
  - 先关闭旧终端窗口，**新开一个终端窗口**再试 `claude --version`。
  - macOS / Linux 若是用 `downloads.claude.ai` 装到 `~/.local/bin/claude`，将下面一行追加到 `~/.zshrc`（或 `~/.bashrc`）并执行 `source ~/.zshrc`：
    ```bash
    export PATH="$HOME/.local/bin:$PATH"
    ```
  - Windows 若用 PowerShell 直装，检查「系统环境变量 → 用户变量 `Path`」是否包含 `%LOCALAPPDATA%\Programs\claude-code`，保存后重开 PowerShell。

### 4. 配置都按步骤做了，发消息还是报 `401` / `403` / `404`？

1. **报 `404`**：检查 CC Switch 里填写的 Base URL 是不是多写了 `/v1`——Anthropic 协议必须填 `https://api.ttapi.cloud`（**不带 `/v1`**）。
2. **报 `401`**：检查 API Key 是否复制完整、是否在控制台被禁用，以及本地终端是否被 `~/.zshrc` / `~/.bashrc` / `.env` 里的旧 `ANTHROPIC_AUTH_TOKEN` 或 `ANTHROPIC_BASE_URL` 环境变量覆盖（运行 `env | grep -E "ANTHROPIC|CLAUDE"` 自查）。
3. **报 `403`**：核对密钥绑定的分组是否为 Anthropic / 支持 Claude 的分组，以及账户余额或对应订阅分组是否在有效期内。
4. **国内网络直连抖动**：可将 CC Switch 中的 Base URL 临时切换为官方备用入口 `https://api-proxy.ttapi.cloud`（同样不带 `/v1`）测试。详见 [客户端接入与网络排障 FAQ](/faq/client-and-network)。

---

## 下一步参考

- [CC Switch 一键导入完整说明](/integrations/cc-switch)
- [主流编程客户端手动配置（Codex / Claude Code / Gemini CLI）](/integrations/coding-clients)
- [对话与编程工具日常使用常见问题](/faq/coding-and-chat-daily)
- 如按以上步骤仍有卡点，可将报错截图与系统版本发给客服微信 **`Turtle_Li`** 协助排查（详见 [人工客服与排障模板](/faq/support)）。
