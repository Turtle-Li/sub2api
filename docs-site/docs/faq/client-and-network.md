---
id: faq-client-and-network
title: 客户端接入、网络与环境排障 FAQ
category: 常见问题
module: faq
summary: 集中解答客户端接入中最常见的 10 个实战坑点：Base URL 重复 /v1、Shell 环境变量覆盖、claude_code_only 提示、Cursor/Cherry Studio 拉不到模型、PowerShell 拦截与代理证书报错。
keywords:
  - 客户端报错
  - Base URL
  - 404 Not Found
  - claude_code_only
  - Claude 桌面端
  - Claude Desktop
  - 探测连不上
  - 环境变量覆盖
  - PowerShell 拦截
  - 网络代理
  - 流式中断
  - 拉不到模型
audience: developer
updated_at: 2026-12-20
ai_kb: true
---

# 客户端接入、网络与环境排障 FAQ

本页收录开发者与客户端用户反馈最多的真实环境排障问题，每一条都可以直接照步骤自查定位。

## 为什么请求报 `404 Not Found` 或路径错误？

最常见原因是 **Base URL 多写了或少写了 `/v1`**：
- **OpenAI 兼容客户端（Codex / Cursor / Cherry Studio / OpenAI SDK）**：Base URL 填 `https://api.ttapi.cloud/v1`；如果客户端底层会自动补 `/v1`，拼出 `/v1/v1/chat/completions` 就会 404，此时改为填 `https://api.ttapi.cloud` 即可。
- **Anthropic（Claude Code / Cline Anthropic 模式）**：Base URL 填 `https://api.ttapi.cloud`（**不要带 `/v1`**）。
- **Gemini 原生协议**：Base URL 填 `https://api.ttapi.cloud`。

## 明明在 CC Switch 里导入并启用了，为什么终端还在连旧地址？

大概率是被**本地 Shell 环境变量或项目 `.env` 覆盖**了。请在终端运行以下命令自查：

```bash
env | grep -E "OPENAI|ANTHROPIC|GEMINI|TTAPI"
```

如果输出里依然残留着旧服务商的 `OPENAI_BASE_URL` / `ANTHROPIC_BASE_URL` / `OPENAI_API_KEY`，请检查 `~/.zshrc`、`~/.bashrc`、`~/.profile` 或当前项目根目录下的 `.env`，清理旧变量后**重新打开终端窗口**再试。

## 为什么提示 `claude_code_only` 或拒绝非 Claude Code 请求？

部分专属或订阅类 Anthropic 分组开启了 **`claude_code_only`** 限制，仅接受标准 **Claude Code** 客户端请求：

- **使用 Claude 桌面端（Claude Desktop）+ CC Switch 时**：CC Switch 里的连接探测/测速、桌面端外壳启动探针或拉取 `/v1/models` 模型列表等非 Claude Code 请求会被该策略拦截（表现为探测连不上或 `403`），属于**正常现象**；只要在 CC Switch 的 **Claude Desktop** 面板启用配置并完全退出重启 Claude 桌面端，实际发起对话和写代码是正常可用的。详情见 [Claude 安装与桌面端配置](/integrations/claude-install-and-setup)。
- **使用 Cherry Studio / 网页 Playground / 自研脚本时**：请改用不带 `claude_code_only` 限制的标准按量 Anthropic 分组密钥。

## 在 Cherry Studio / Cursor 里点击“获取模型列表”为空或失败？

1. 先用最简单的 `curl` 测试你的 Key 和网络是否通畅：
   ```bash
   curl -sS https://api.ttapi.cloud/v1/models -H "Authorization: Bearer sk-your-key"
   ```
2. 若 `curl` 返回正常 JSON 而客户端拉不到，通常是客户端的 Base URL 路径拼错或勾选了不匹配的协议类型。
3. 也可以跳过自动拉取，直接去 [模型广场](https://ttapi.cloud/model-plaza) 复制你密钥所在分组的精确 Model ID，在客户端里**手动添加模型名**使用。

## 为什么长代码生成到一半突然断掉或报超时？

1. 确认客户端开启了 **流式输出（`stream: true`）**，避免非流式等待整段输出导致中间网关/代理超过 60 秒空闲断连。
2. 若开启了本地代理软件（如 Clash / Surge / V2Ray），检查代理节点本身是否不稳定或存在短超时规则；建议将 `api.ttapi.cloud` 切到稳定低延迟线路或直连测试对比。
3. 如使用 Codex WebSocket 长连接遇到偶发断连，更新到最新版客户端并避免同一账号同时开启过多重型并发任务。

## 为什么传带图片或多文件的大上下文时收到 `413` 中文提示？

TTAPI 网关为保护链路稳定性，单次请求体上限为 **128 MiB**，超限会直接拦截返回 `413` 提示“请求体过大”。请压缩高清原图分辨率（例如转成 1080p JPEG/WebP）或清理不必要的历史图片附件后再发送。

## Windows 执行 `install.ps1` 安装 TTAPI CLI 提示脚本执行策略受限？

在 PowerShell 中为当前进程临时放行脚本执行策略，再运行安装命令：

```powershell
Set-ExecutionPolicy -Scope Process -ExecutionPolicy Bypass
irm "https://ttapi.cloud/cli/install.ps1" | iex
```

## Linux 容器里没有 `HOME` 目录或没有 `curl`，怎么装 TTAPI CLI？

- 没有 `curl` 时使用 `wget` 版本一键安装命令（见 [TTAPI CLI 安装页](/cli/)）。
- 没有 `HOME` 目录时，安装与运行前显式导出绝对路径环境变量：
  ```bash
  export TTAPI_INSTALL_DIR="/opt/bin"
  export TTAPI_CONFIG_DIR="/var/lib/ttapi-cli"
  ```
- 远程无界面服务器务必使用两阶段非阻塞设备码登录：`ttapi login --base-url "https://ttapi.cloud" --device --no-wait --json`。

## 调用时遇到 `SSL certificate` 或公司内网代理拦截报错怎么办？

部分企业内网或透明代理会替换 HTTPS 证书导致 Node / Python / CLI 校验失败。请确认系统时间准确、尝试切到手机热点或关闭中间人抓包代理排查；在 Python / Node 环境可检查是否误设置了过期的 `HTTPS_PROXY` 或 `NODE_EXTRA_CA_CERTS` 环境变量。

## 国内直连 `api.ttapi.cloud` 偶发波动、或联通/移动连备用线路也失败怎么办？

如果本地网络直连主入口 `https://api.ttapi.cloud` 出现阶段性抖动、超时或 Codex 反复 `Reconnecting...`，可先在客户端将 Base URL 临时切换至官方 **Cloudflare 备用入口**（无需更换 API 密钥）：
- OpenAI 兼容协议：`https://api-proxy.ttapi.cloud/v1`
- Anthropic / Gemini 协议：`https://api-proxy.ttapi.cloud`

如果所在地区的 **联通或移动网络** 连备用入口也出现丢包或无法连通，建议配合你本地常用的稳定网络代理环境访问（终端工具需确保开启 TUN 模式或正确配置 `HTTPS_PROXY`）。平台本身不提供也不销售任何网络代理服务；如对本地网络排查或接入方案不确定，欢迎添加客服微信 **`Turtle_Li`** 沟通协助。更多说明见 [模型维护、临时下线与服务波动应对指南](/faq/service-incidents-and-daily-issues)。
