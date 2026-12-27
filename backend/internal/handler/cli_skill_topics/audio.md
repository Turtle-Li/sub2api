# TTAPI 配音、声纹与配乐

配音可用 --character @标识 提供声纹，显式 --voice 优先。使用前查看角色的 ready_for.tts。

`audio_tts`、`voice_enroll`、`audio_bgm` 均仅用永久余额。先查 `skill.agent_policy`、`unit_price`、`price_unit`、`currency` 和 `ttapi me --json`（团队模式下个人余额为 0 属正常，以 `billing_context` 与 `quote.billing` 为准）。
以下各项独立操作。每笔先按相同参数零扣费报价，确认费用、`billing.sufficient` 状态和授权后再执行，不要整段运行。

## TTS：先核对计费字符与音色

```sh
ttapi capabilities --module audio_tts,voice_clone --compact --json
ttapi tts voices --json
ttapi tts quote --model "$tts_model" --voice "$voice_id" --text "$text" --json
```

核对 `audio_tts.system_voices`、自定义声纹与目标模型的兼容性。字符费用按模型返回的规则计算：

- `qwen_han2_no_ssml`：千问等采用该规则的音色每个汉字按 **2 字符**计费，不计 SSML 标签。
- `unicode_rune`：Gemini 等采用该规则的模型每个 Unicode 码点按 **1 字符**计费，不按 UTF-8 字节数计。

首次 `tts generate` **务必传 `--out`**，幂等重放不重传音频字节。可同时传 `--board-id <canvas_id>` 直存画布，保留 JSON 返回的 `audio_asset_id` 用于逐镜旁白。

```sh
ttapi tts generate --model "$tts_model" --voice "$voice_id" --text "$text" --out ./narration.wav --board-id "$canvas_id" --json
```

## 自定义声纹

自定义声纹克隆按个计费且仅用永久余额。克隆前必须先查 `ttapi capabilities --module voice_clone --json` 与 `ttapi voice quote --model "$voice_model" --scope auto --json`，核对返回的 `enrollment_price` / `estimated_cost` / `unit_price`（`per_voice`）、`currency` 与 `billing.sufficient`，明确向用户报出单次声纹创建费用和将使用的配额池后再执行 `ttapi voice clone`。
先查 `quotas.personal`（个人会员额度，Lv.0 为 0 个）与 `quotas.team`（所在团队共享池及个人已获批许可），不要仅看个人 `remaining_voices`。克隆支持显式 `--scope auto|team|personal`（默认 `auto`）：`team` 仅占团队配额、扣团队永久余额、全员共享；`personal` 仅占个人配额、扣个人永久余额、私密持有。CLI 支持用 `ttapi voice delete` 删除自己的个人声纹并同步请求上游清理槽位（团队声纹仅可由团队管理员在团队工作区删除）。无剩余额度时先停止并告知用户，不自动删除已有声纹。
仅在用户明确确认拥有声音样本使用及克隆授权后，按目标模型的样本要求操作。

```sh
ttapi capabilities --module voice_clone --json
ttapi voice list --json
ttapi voice quote --model "$voice_model" --scope auto --json
# 授权和费用均已确认后（可显式传 --scope team 或 --scope personal）
ttapi voice clone --model "$voice_model" --file ./sample.wav --name '旁白' --language zh --scope auto --json
ttapi voice get "$voice_id" --json
ttapi voice update "$voice_id" --name '中文旁白' --json
# 仅在用户明确确认删除对象并具备删除权限后
ttapi voice delete "$voice_id" --json
```

## BGM：一首独享纯音乐或显式双版

默认交付一首独享纯音乐，`estimated_cost == pool_miss_cost`，备胎池命中仅加速交付，不改价。
用户要求双版时，报价和生成均加 `--mode custom_dual`，按该模式帮助补齐参数。预设从实时目录选择。

```sh
ttapi capabilities --module bgm --compact --json
ttapi bgm catalog --json
ttapi bgm quote --preset-tag "$preset_tag" --json
# 用户批准后使用本次操作的固定幂等键
ttapi bgm generate --preset-tag "$preset_tag" --idempotency-key "$approved_key" --wait --out ./music.mp3 --json
ttapi bgm get "$asset_id" --json
ttapi bgm download "$asset_id" --out ./music.mp3 --json
```

看到 `poll_only` 或提交结果不明时保留原 ID 查询，不换键重提。全片配乐、旁白避让和高潮对齐见 `ttapi guide --topic canvas`。
