---
name: ttai-creative
description: 使用本机 ttai CLI 登录 TTAI 创作工作台、动态拉取实时模型/价格/策略、调用 AI 导演与全链路生图/生视频/配音/声纹/配乐与成片剪辑。
metadata:
  skill_revision: "4"
  min_cli_version: "2.2.0"
---

# TTAI Creative CLI Agent Skill

每次创作先查 `ttai capabilities --json`，阅读 `skill.agent_policy` 和目标模块。
模型、渠道、价格、画幅、分辨率、并发与额度以实时返回为唯一真源。查不到就停下核实，不凭记忆补参数。

## 1. 检查环境与安装

先运行 `command -v ttai`，非交互环境也检查 `$HOME/.local/bin/ttai`。
仅在用户自己的可信环境中安装。先确认官方站点地址；若仍显示占位符，替换后再执行。
未安装时按系统选 **一种** 方式：

```sh
# macOS / Linux：curl
(f="$(mktemp)" && trap 'rm -f "$f"' EXIT && curl -fsSL "<TTAI_BASE_URL>/cli/install.sh" -o "$f" && sh "$f")
# 仅有 wget 的 Linux
(f="$(mktemp)" && trap 'rm -f "$f"' EXIT && wget -qO "$f" "<TTAI_BASE_URL>/cli/install.sh" && sh "$f")
```

```powershell
# Windows PowerShell
irm "<TTAI_BASE_URL>/cli/install.ps1" | iex
```

安装器校验 SHA-256 并打印路径。无 HOME 时设置 `TTAI_INSTALL_DIR` 和绝对路径 `TTAI_CONFIG_DIR`。
本机旧版授权会自动沿用，必要时按提示重新授权。先运行：

```sh
ttai doctor --json
ttai auth status --json
```

## 2. 由用户本人授权

`logged_in: true`、`refresh_uncertain: false` 且 `access_valid` 或 `can_refresh` 为真时直接继续。
未登录或刷新状态不明时，按运行环境登录。默认 `--preset full` 包含创作与删除自己的画布/个人声纹权限（删除前须先向用户确认；团队声纹不可经 CLI 删除）；限制删除用 `--preset create`，只读用 `--preset read`。

**本机桌面**：运行 `ttai login --base-url "<TTAI_BASE_URL>"`，由用户在本机浏览器确认。

**远程 Linux、SSH、容器、云端 Agent**：必须使用两阶段非阻塞设备码流。

1. 发起授权：
   ```sh
   ttai login --base-url "<TTAI_BASE_URL>" --device --no-wait --json
   ```
2. 仅向用户私下转达 `verification_uri`、`user_code`、设备名、权限和有效期。
   **停止本轮，等待用户亲自核对站点、输入短码并批准。** 不代操作浏览器，禁止读取或输出 `device_code`。
3. 用户明确告知已批准后，在同一环境、同一 `TTAI_CONFIG_DIR` 下领取：
   ```sh
   ttai login --complete --login-id "<login_id>" --json
   ```
   `authorization_pending` 时按 `retry_after` 等待；只有 `authenticated` 后才继续。

## 3. 首次接入托管 Skill

按自身宿主选一个名称替换尖括号内容，执行一次：

```sh
ttai skill install --host <claude-code|codex|cursor|openclaw|antigravity|agents> --adopt --json
```

自定义位置改用 `ttai skill install --path <dir> --adopt --json`。新会话可自动命中并同步，无需再贴 URL。
用 `ttai skill status --json` 检查托管和重复副本；发现本地修改先询问用户，不擅自 `--force` 覆盖。

## 4. 三层选型与报价

```sh
ttai capabilities --json
ttai capabilities --module video --compact --json
ttai me --json
```

推荐 `--module <name> --compact` 按需实时查询最新模型与售价，避免截断。检查 `enabled`、`delegable`、`funding_policy` 和币种。

1. **用户明确指定**：核实模型与渠道可用，按指定参数报价；不可用时说明原因，不静默换档。
2. **常规单次、未指定**：结合 `default_model`、`recommended`、`tags`、`best_for` 和实时售价，优先推荐同系列最新版本（例如价格相同时优先 2.6 而非 2.5），说明理由、报价及可切换选项。
3. **高价、批量或档位差异大**：先列 2–3 档对比（优先展示最新主力版本），写清渠道、特点、实时单价和预计总价。用户选定后精确报价。

## 5. 安全与资金红线

- 禁止读取、打印、上传或复制 `credentials.json`、`device-pending.json` 和 `ttai_at_*` / `ttai_rt_*` / `ttai_dc_*` 令牌。
- 不公开登录短码，不用 API Key 或网页 JWT 替代 CLI OAuth。凭据不进镜像、不跨实例共享；各实例独立授权。
- 下载用 CLI 的 `download` 命令；严禁向 COS 或任何外部签名 URL 转发 `Authorization` 或 Bearer 令牌。
- 仅 `llm` 和 `image` 支持赠金。`director`、`video`、`audio_tts`、`audio_bgm`、`voice_enroll` 仅用永久余额（`permanent_balance_only`）。
- 核对 `permanent_balance`、`bonus_balance`、`currency`。每次付费前以相同参数和素材执行零扣费 `quote`（或支持的 `--dry-run`），向用户确认费用后才提交；改参数须重新报价确认。
- 遇 `retry_policy: "poll_only"`、提交超时或结果不明，严禁更换 `Idempotency-Key` 或 `request_id` 重提。保留原 ID，只查询或请用户核对。

## 6. 按任务查阅指南

参数先查 `ttai <cmd> --help`。用 `ttai guide --topic <director|media|audio|canvas>` 联网获取最新指南；`--offline` 读取内置副本。

| 主题 | 命令与用途 |
| --- | --- |
| `director` | `ttai director storyboard` 规划分镜，`optimize` 优化提示词，`assist` 诊断画布 |
| `media` | `ttai image generate` 生图、`ttai video generate` 生视频、查任务与下载 |
| `audio` | `ttai tts generate` 配音、`ttai voice clone` 授权声纹、`ttai bgm generate` 配乐 |
| `canvas` | `ttai canvas create` 建画布、编排与导出，含 `storyboard.json`、`export.json` 最小模板 |

留意 `meta.notices`、`capabilities.skill` 与 `cli_release`。遇 `CLI_UPDATE_*` 提示运行 `ttai update`，必需升级时先升级再继续。
遇 `SKILL_UPDATED` / `SKILL_BREAKING` 按 `action` 查阅最新指南；需批准的变更先征得用户同意，再用 `ttai skill sync --json`。
