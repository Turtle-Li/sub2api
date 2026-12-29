---
name: ttapi-creative
description: 使用本机 ttapi CLI 登录 TTAPI 创作工作台、动态拉取实时模型/价格/策略、调用 AI 导演与全链路生图/生视频/配音/声纹/配乐与成片剪辑。
metadata:
  skill_revision: "16"
  min_cli_version: "2.2.3"
---

# TTAPI Creative CLI Agent Skill

每次创作先查 `ttapi capabilities --json`，阅读 `skill.agent_policy` 和目标模块。
模型、渠道、价格、画幅、分辨率、并发与额度以实时返回为唯一真源。查不到就停下核实，不凭记忆补参数。

## 1. 检查环境与安装

先运行 `command -v ttapi`，非交互环境也检查 `$HOME/.local/bin/ttapi`。
仅在用户自己的可信环境中安装。先确认官方站点地址；若仍显示占位符，替换后再执行。
未安装时按系统选 **一种** 方式：

```sh
# macOS / Linux：curl
(f="$(mktemp)" && trap 'rm -f "$f"' EXIT && curl -fsSL "<TTAPI_BASE_URL>/cli/install.sh" -o "$f" && sh "$f")
# 仅有 wget 的 Linux
(f="$(mktemp)" && trap 'rm -f "$f"' EXIT && wget -qO "$f" "<TTAPI_BASE_URL>/cli/install.sh" && sh "$f")
```

```powershell
# Windows PowerShell
irm "<TTAPI_BASE_URL>/cli/install.ps1" | iex
```

安装器校验 SHA-256 并打印路径。无 HOME 时设置 `TTAPI_INSTALL_DIR` 和绝对路径 `TTAPI_CONFIG_DIR`。
本机旧版授权会自动沿用，必要时按提示重新授权。先运行：

```sh
ttapi doctor --json
ttapi auth status --json
```

## 2. 由用户本人授权

`logged_in: true`、`refresh_uncertain: false` 且 `access_valid` 或 `can_refresh` 为真时直接继续。
未登录或刷新状态不明时，按运行环境登录。默认 `--preset full` 包含创作与删除自己的画布/个人声纹权限（删除前须先向用户确认；团队声纹不可经 CLI 删除）；限制删除用 `--preset create`，只读用 `--preset read`。

**本机桌面**：运行 `ttapi login --base-url "<TTAPI_BASE_URL>"`，由用户在本机浏览器确认。

**远程 Linux、SSH、容器、云端 Agent**：必须使用两阶段非阻塞设备码流。

1. 发起授权：
   ```sh
   ttapi login --base-url "<TTAPI_BASE_URL>" --device --no-wait --json
   ```
2. 仅向用户私下转达 `verification_uri`、`user_code`、设备名、权限和有效期。
   **停止本轮，等待用户亲自核对站点、输入短码并批准。** 不代操作浏览器，禁止读取或输出 `device_code`。
3. 用户明确告知已批准后，在同一环境、同一 `TTAPI_CONFIG_DIR` 下领取：
   ```sh
   ttapi login --complete --login-id "<login_id>" --json
   ```
   `authorization_pending` 时按 `retry_after` 等待；只有 `authenticated` 后才继续。

## 3. 首次接入托管 Skill

按自身宿主选一个名称替换尖括号内容，执行一次：

```sh
ttapi skill install --host <claude-code|codex|cursor|openclaw|antigravity|agents> --adopt --json
```

自定义位置改用 `ttapi skill install --path <dir> --adopt --json`。新会话可自动命中并同步，无需再贴 URL。
用 `ttapi skill status --json` 检查托管和重复副本；发现本地修改先询问用户，不擅自 `--force` 覆盖。

## 4. 三层选型与报价

```sh
ttapi capabilities --json
ttapi capabilities --module video --compact --json
ttapi me --json
```

推荐 `--module <name> --compact` 按需实时查询最新模型与售价，避免截断。检查 `enabled`、`delegable`、`funding_policy` 和币种。

1. **用户明确指定**：核实模型与渠道可用，按指定参数报价；不可用时说明原因，不静默换档。
2. **常规单次、未指定**：结合 `default_model`、`recommended`、`tags`、`best_for` 和实时售价，优先推荐同系列最新版本（例如价格相同时优先 2.6 而非 2.5），说明理由、报价及可切换选项。
3. **高价、批量或档位差异大**：先列 2–3 档对比（优先展示最新主力版本），写清渠道、特点、实时单价和预计总价。用户选定后精确报价。

## 5. 安全与资金红线

- 禁止读取、打印、上传或复制 `credentials.json`、`device-pending.json` 和 `ttapi_at_*` / `ttapi_rt_*` / `ttapi_dc_*`（及旧 `ttai_*`） 令牌。
- 不公开登录短码，不用 API Key 或网页 JWT 替代 CLI OAuth。凭据不进镜像、不跨实例共享；各实例独立授权。
- 下载用 CLI 的 `download` 命令；严禁向 COS 或任何外部签名 URL 转发 `Authorization` 或 Bearer 令牌。
- 仅 `llm` 和 `image` 支持赠金。`director`、`video`、`audio_tts`、`audio_bgm`、`voice_enroll` 仅用永久余额（`permanent_balance_only`）。
- 核对 `ttapi me --json` 时先看 `billing_mode` 与 `billing_context`：当 `billing_mode: "team"` 时，`permanent_balance` / `bonus_balance` 仅代表个人余额（`balance_scope: "personal"`），为 `0` 属正常现象，**严禁据此判定余额不足**；团队公账可用状态看 `billing_context.team_wallet_status`（`available` / `empty`）与个人成员配额 `member_budget`。
- 每次付费前以相同参数和素材执行零扣费 `quote`（或支持的 `--dry-run`），以返回的估算费用、`billing.payer` 与 `billing.sufficient` 为准向用户确认后再提交；若 `billing.sufficient: false` 或遇 `TEAM_BALANCE_INSUFFICIENT` / `TEAM_BUDGET_EXCEEDED` / `TEAM_MODEL_FORBIDDEN` / `INSUFFICIENT_BALANCE`，直接展示估算费用并转达 `billing.message` 或错误提示（如联系团队管理员充值/调整预算或开启个人回退）；改参数须重新报价确认。
- 遇 `retry_policy: "poll_only"`、提交超时或结果不明，严禁更换 `Idempotency-Key` 或 `request_id` 重提。保留原 ID，只查询或请用户核对。

## 6. 按任务查阅指南

参数先查 `ttapi <cmd> --help`。用 `ttapi guide --topic <director|media|digital_human|audio|canvas|tools|library|breakdown|characters>` 联网获取最新指南；`--offline` 读取内置副本。

| 主题 | 命令与用途 |
| --- | --- |
| `director` | `ttapi director breakdown` 拆剧本，`storyboard` 规划分镜，`optimize` 优化提示词，`assist` 诊断画布 |
| `media` | `ttapi image generate` 生图、`ttapi video generate` 生视频、查任务与下载 |
| `digital_human` | 数字人口播对口型（`echo` / `pulse` / `aura` / `nova` / `aria`）、万能视频底片、单图直出与 Aria 动画参考视频流程 |
| `audio` | `ttapi tts generate` 配音、`ttapi voice clone` 授权声纹、`ttapi bgm generate` 配乐 |
| `canvas` | `ttapi canvas create` 建画布、编排，`export-ttcut` 导出可编辑工程，含 `storyboard.json`、`export.json` 最小模板 |
| `tools` | CLI 2.2.11 起：先查 `ttapi tools quota --json`，免费抠图、局部修补、人脸修复和语音转写不扣余额或积分 |
| `gallery` | CLI 2.4.0 起，`ttapi gallery list --channel featured` 浏览画廊，`ttapi gallery withdraw <public_id>` 撤回自己的作品。 |
| 发布画廊 | 仅在用户明确同意公开后执行 `ttapi gallery publish --source video_job:<id> --title 标题 --channel video --tag 国风仙侠`。也支持 `image_job:<batch_id>:<custom_id>:<index>`、`canvas_export`、`digital_asset`。默认公开提示词，隐藏用 `--hide-prompt`。首次须本人确认准则后加 `--accept-guidelines`。 |
| `library` | CLI 2.2.13 起：`ttapi library search` 搜索灵感与实测库，`show` 查看拆解，`fetch` 保存参考。第三方 Skill 先 `install --dry-run`，获准后再装 |
| `characters` | `ttapi characters list` 查角色，`resolve` 核对授权与图序，生成时可重复传 `--character` |
| `breakdown` | CLI 2.2.14 起：视频拆解与爆款复刻，先 `ttapi breakdown models`、`quote`，获准后 `analyze`，`clone` 预览分镜，确认后写画布 |

留意 `meta.notices`、`capabilities.skill` 与 `cli_release`。遇 `CLI_UPDATE_REQUIRED` / `CLI_UPDATE_AVAILABLE` 或 `cli_release.update_available: true` 时，先直接替用户执行 `ttapi update --json` 完成升级再继续（仅在无写权限或升级失败时提示用户手动处理）。
遇 `SKILL_UPDATED` / `SKILL_BREAKING` 按 `action` 查阅最新指南；需批准的变更先征得用户同意，再用 `ttapi skill sync --json`。
