---
name: sub2-creative
description: Use the local `sub2` CLI to sign in via browser OAuth, discover live creative capabilities, clone custom voices, synthesize AI speech (TTS), generate images and videos with dry-run quotes and idempotency, and compose creative canvases.
---

# Sub2 Creative CLI Skill (v1.0)

Use the local `sub2` binary to operate the user's Sub2 creative workspace from natural-language requests. Always pass `--json` so structured envelopes go to `stdout` while status/browser prompts stay on `stderr`.

## Mandatory Security & Billing Rules

- **Never** read, print, commit, or echo `~/.config/sub2/credentials.json` or any `s2cli_at_*` / `s2cli_rt_*` token.
- **Never** forward Sub2 Bearer tokens to signed external download URLs (COS); always use `sub2 image download` / `sub2 video download`.
- **Funding policy**: Bonus balance is allowed **only** for `llm` and `image`. `video`, `audio_tts`, and `voice_enroll` require **permanent balance** (`permanent_balance_only`).
- **Quote before paid actions**: Run `quote` (or `--dry-run`) before submitting expensive video, batch image, or voice-enrollment jobs so the user can review cost and remaining voice quota.
- **Never blindly retry uncertain paid actions**: On `retry_policy: "poll_only"` (e.g., `IDEMPOTENCY_IN_PROGRESS`, `VOICE_ENROLL_PENDING_RECONCILE`, `AUDIO_TTS_PENDING_RECONCILE`, or HTTP 503 after submission), **do not** generate a new `Idempotency-Key` or `request_id`; keep `operation_id` / `resource_id` / `voice_public_id` and poll or ask the user to reconcile.
- **Audio & voice handling**: Always save the first `sub2 tts generate --out <file>` response locally (idempotent replays return metadata with `audio_replayable: false` and do not resend audio bytes). Custom voices are pinned to their enrolled upstream account (`CUSTOM_VOICE_ACCOUNT_UNAVAILABLE` means that upstream account is paused/removed—do not silently re-enroll).

## End-to-End Agent Workflow

1. **Authenticate**:
   ```bash
   sub2 auth status --json
   # If logged_in is false:
   sub2 login --base-url "<SUB2_BASE_URL>"
   ```

2. **Discover live capabilities, models, quotas & funding rules**:
   ```bash
   sub2 capabilities --json
   sub2 me --json
   ```

3. **Clone a custom voice & synthesize AI speech**:
   ```bash
   sub2 voice quote --model <target_model> --json
   sub2 voice clone --model <target_model> --file ./my_voice.wav --name "Narrator" --language zh --json
   sub2 voice list --json
   sub2 tts quote --model <tts_model> --voice <voice_id> --text "欢迎来到未来之城" --json
   sub2 tts generate --model <tts_model> --voice <voice_id> --text "欢迎来到未来之城" --out ./narration.mp3 --json
   ```

4. **Quote, generate & download images**:
   ```bash
   sub2 image quote --model <image_model> --prompt "..." --size 1K --json
   sub2 image generate --model <image_model> --prompt "..." --ref ./hero.png --size 1K --wait --json
   sub2 image items <job_id> --json
   sub2 image download <job_id> --item img_001 --out ./shot_01.png --json
   ```

5. **Quote, generate & download videos**:
   ```bash
   sub2 video quote --model <video_model> --prompt "..." --seconds 5 --json
   sub2 video generate --model <video_model> --prompt "..." --seconds 5 --wait --out ./clip_01.mp4 --json
   ```

6. **Create and orchestrate creative canvases** (never triggers paid generation):
   ```bash
   sub2 canvas create --title "Product Promo Storyboard" --json
   sub2 canvas storyboard <canvas_id> --file ./storyboard.json --json
   sub2 canvas patch <canvas_id> --file ./patch.json --json
   sub2 canvas bind <canvas_id> --node <node_id> --request-id <req_id> --revision <rev> --json
   ```
   On HTTP 409 `CANVAS_REVISION_CONFLICT`, re-fetch `sub2 canvas get <canvas_id> --json` and retry with the updated `revision`.

## AI BGM and climax-aligned canvas export

Use `canvas:read` for canvas discovery, the BGM catalog/assets/download, and export status/download; `media:audio:bgm` for the paid quote/generate pair; and `canvas:write` to create an export. BGM uses permanent balance only. Show the quote before submitting. `estimated_cost` equals `pool_miss_cost`; pool stock affects delivery speed, not price. The default delivers one exclusive track. Recognized instrumental prompts can reuse a matching spare, while unclassified prompts and vocals stay private. Only explicit `--mode custom_dual` requests two takes; when available, B is linked from `metadata.sibling_asset_id` on A. Never resubmit uncertain results with a fresh key.

### Seedance / 即梦 + TTS + BGM production recipe

1. In every shot prompt, request **natural ambience and dialogue only, no background music**. For a promo without dialogue, set `audio: false` on channels that support the switch.
2. Generate independent TTS narration one shot at a time and bind it to the matching shot instead of forcing one long narration track across the whole cut.
3. Mount one instrumental track for the whole cut. Start at the original `0:00` by default, without auto-trimming the opening, and fade out over `2.0s`. A positive manual start defaults to a `1.2s` fade-in; `--fade-in-ms` / `--fade-out-ms` override the defaults. Mounting BGM mutes source video audio by default to avoid clashing with baked-in music, but leaves the independent narration intact. Use `--video-volume 0.25` for a little ambience or `--keep-video-audio` for full source audio.
4. Export directly from the canvas without a JSON file. Saved clip lists keep their authored selection and order; otherwise the CLI uses completed shots. `--wait --out final.mp4` renders and downloads the final audio/video MP4.

```bash
sub2 bgm catalog --json
sub2 bgm quote --preset-tag tech-launch --json
sub2 bgm generate --preset-tag tech-launch --board-id "$canvas_id" --idempotency-key "$approved_key" --wait --out ./bgm.mp3 --json
sub2 bgm get "$asset_id" --json
sub2 bgm download "$asset_id" --out ./bgm.mp3 --json
sub2 canvas export "$canvas_id" --bgm-asset-id "$asset_id" --wait --out final.mp4 --json
sub2 canvas export "$canvas_id" --file ./export.json --bgm-asset-id "$asset_id" --climax-shot 2 --align-climax --json
sub2 canvas exports "$canvas_id" --json
sub2 canvas export-get "$canvas_id" "$export_id" --json
sub2 canvas export-download "$canvas_id" "$export_id" --out ./finished.mp4 --json
```

`--climax-shot` indexes the zero-based `assembly.clips` array; the chosen clip must be enabled. The renderer uses probed source lengths, trims, transition overlap and the outro when deriving the offset. For a manual edit, omit `--align-climax` and use `--bgm-start-offset-ms`.
