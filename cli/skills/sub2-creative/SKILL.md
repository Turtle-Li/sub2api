---
name: sub2-creative
description: Use the local `sub2` CLI to install/self-update, sign in via browser OAuth, discover live creative capabilities & site pricing, choose channels smartly, clone custom voices, synthesize AI speech (TTS), generate images/videos/BGM with quotes and idempotency, and compose/export creative canvases.
---

# Sub2 Creative CLI Skill (v1.2 · Live Capabilities & Self-Update)

Use the local `sub2` binary to operate the user's Sub2 creative workspace from natural-language requests. Always pass `--json` so structured envelopes go to `stdout` while status, browser prompts, and update notices stay on `stderr`.

> **Golden Rule**: Available models, channels, prices, and quotas evolve dynamically on the server. **Never hardcode or guess model IDs or prices**—always treat `sub2 capabilities --json` (prefer `--module <name> --compact` to keep responses concise) as the single live source of truth.

## 1. Install, Self-Update & Live Guide

1. **Check or install `sub2`** (zero Go toolchain required; SHA-256 verified):
   - macOS / Linux:
     ```sh
     curl -fsSL "<SUB2_BASE_URL>/cli/install.sh" | sh
     ```
   - Windows (PowerShell):
     ```powershell
     irm "<SUB2_BASE_URL>/cli/install.ps1" | iex
     ```
2. **Authenticate**:
   ```sh
   sub2 auth status --json
   # If logged_in is false (or access_valid is false AND can_refresh is false):
   sub2 login --base-url "<SUB2_BASE_URL>"
   ```
   - When `access_valid: false` but `can_refresh: true`, `sub2` automatically refreshes the access token on the next API call—no re-login needed.
3. **Discover live capabilities, pricing, quotas & release version**:
   ```sh
   sub2 capabilities --json
   # Recommended: scope by module and compact pricing grids to avoid context truncation:
   sub2 capabilities --module video --compact --json
   sub2 capabilities --module image --compact --json
   sub2 capabilities --module audio_tts,voice_clone --compact --json
   sub2 me --json
   ```
   - Every command and subcommand supports `-h` / `--help` with exit code 0 (e.g., `sub2 video --help`, `sub2 video quote --help`).
   - If `cli_release.update_available` is `true` (or stderr announces a newer release), inform the user and offer to run `sub2 update` (run `sub2 update` first if `cli_release.update_required` is `true`).
   - To fetch the latest server-hosted guide whenever `skill.version` changes, run `sub2 guide` (or `sub2 guide --out ./SKILL.md`).

## 2. Three-Tier Multi-Channel Selection & Transparent Quoting Policy

`sub2 capabilities --json` (supports `--module <image|video|audio_tts|voice_clone|bgm|canvas>` and `--compact`) returns live metadata for every module, including `default_model`, per-model `label`, `provider`, `recommended`, `tags`, `best_for`, `delegable`, `audio_tts.system_voices`, `voice_clone.{max_voices,used_voices,remaining_voices}`, and actual site pricing (`site_prices`, `video_quotes`, `video_size_quotes`, `reference_video_size_quotes`, `unit_price`, `price_unit`, `currency`).

Follow this 3-tier policy instead of dumping raw model IDs on the user:

1. **Tier 1 — User explicitly names a channel/model** (e.g., "use Seedance 2.5", "use GPT Image 2.6", "use Muse", "use H3"):
   - Match that available model directly, run `quote` with exact parameters, display real cost + funding requirement, and submit once confirmed.
2. **Tier 2 — Routine single task with no channel specified** (e.g., "generate a 1K illustration", "Chinese voiceover", "create a BGM"):
   - Automatically pick the best fit using `default_model`, `recommended`, `tags`, `best_for`, and live prices (e.g., Chinese poster/text typography -> GPT Image 2.6 Flare; fast daily images -> `default_model`; Chinese TTS/voice clone -> `qwen-audio-3.1-tts-plus`; low-cost multilingual TTS -> Gemini Flash TTS; daily short video -> `default_model`).
   - Run `quote`, clearly state **chosen model + brief rationale + exact real price + note that alternatives exist**, and submit once confirmed.
3. **Tier 3 — Expensive, batch, or high-variance tasks** (e.g., long/reference videos, multi-image batches, full multi-shot films):
   - Do **not** decide silently. Present **2–3 concise tiers** (e.g., Budget / Recommended / Flagship) with live unit prices, estimated total cost, and key tradeoffs from `capabilities`, let the user pick, then run exact `quote` and execute.

## 3. Mandatory Security & Billing Rules

- **Never** read, print, commit, or echo `~/.config/sub2/credentials.json` or any `s2cli_at_*` / `s2cli_rt_*` token.
- **Never** forward Sub2 Bearer tokens to signed external download URLs (COS); always use `sub2 image download` / `sub2 video download` / `sub2 bgm download` / `sub2 canvas export-download`.
- **Funding policy**: Bonus balance is allowed **only** for `llm` and `image`. `video`, `audio_tts`, `audio_bgm`, and `voice_enroll` require **permanent balance** (`permanent_balance_only`). `sub2 me --json` returns `permanent_balance`, `bonus_balance`, and `currency`.
- **Quote before paid actions**: Run `quote` (or `--dry-run`) before submitting any paid job so the user confirms cost and remaining quotas (zero-charge `/quote` routes are excluded from the paid rate-limit bucket so multi-model price comparison works freely).
- **Never blindly retry uncertain paid actions**: On `retry_policy: "poll_only"` or HTTP 503/network ambiguity after submission, **do not** generate a new `Idempotency-Key` or `request_id`; keep original IDs and poll or reconcile.
- **Voice & TTS specifics**:
  - Run `sub2 tts voices --json` to inspect built-in system voices and your custom voices.
  - Check `modules.voice_clone.{max_voices,used_voices,remaining_voices}` (Lv.0 standard tier defaults to 0; Lv.1–Lv.6 default to 1–6 unless admin-overridden).
  - **Character billing rules**: DashScope Qwen 3.1 TTS (`qwen-audio-3.1-tts-plus`) counts **each Chinese Han character as 2 billable chars** (`qwen_han2_no_ssml`), whereas Gemini / generic TTS counts **1 char per Unicode rune** (`unicode_rune`).
  - Always pass `--out <file>` on the first `sub2 tts generate` call (`audio_replayable: false` on idempotent replay).

## 4. Command Reference

### Images & Videos

> **Video size note**: Supported `sizes` vary per model (e.g., MiniMax H3 uses `1344x768`, Muse uses `16:9`, Seedance 2.5 supports multiple `WxH` presets). **Check the model's `sizes` in `sub2 capabilities --module video --compact --json` before passing `--size`**, or omit `--size` to use the server's default landscape resolution automatically.

```sh
sub2 image quote --model "$image_model" --prompt "..." --size 1K --json
sub2 image generate --model "$image_model" --prompt "..." --ref ./hero.png --size 1K --wait --json
sub2 image items "$job_id" --json
sub2 image download "$job_id" --item img_001 --out ./shot_01.png --json

# Omit --size for the model's default landscape frame, or pick an allowed WxH|RATIO from capabilities:
sub2 video quote --model "$video_model" --prompt "..." --seconds 5 --json
sub2 video generate --model "$video_model" --prompt "..." --seconds 5 --wait --out ./clip_01.mp4 --json
# Explicitly disable generated audio on dialogue-free shots when supported:
sub2 video quote --model "$video_model" --prompt "..." --seconds 5 --audio=false --json
sub2 video quote --model seedance-2.5 --prompt "Orbit the vase" --seconds 8 --size 1280x720 --first-frame ./start.jpg --ref-image ./vase.png --ref-audio ./beat.wav --ref-video ./motion.mp4 --json
sub2 video generate --model seedance-2.5 --prompt "Orbit the vase" --seconds 8 --size 1280x720 --first-frame ./start.jpg --ref-image ./vase.png --ref-audio ./beat.wav --ref-video ./motion.mp4 --quote-id "$pricing_revision" --wait --out ./clip_01.mp4 --json
```

For `seedance-2.5` and `seedance-2.5-portrait`: 5–30 whole seconds, up to 15,000 Unicode chars, combinable first/last frame + up to 30 images, 10 audios, 10 videos (local files <= 8 MiB each or public HTTP(S) URLs; full JSON < 24 MiB). Reference videos select reference-video pricing—always quote with the exact materials and pass `--quote-id <pricing_revision>`.

### Custom Voices & AI TTS

```sh
sub2 tts voices --json
sub2 tts quote --model "$tts_model" --voice "$voice_id" --text "欢迎来到未来之城" --json
sub2 tts generate --model "$tts_model" --voice "$voice_id" --text "欢迎来到未来之城" --out ./narration.wav --json

sub2 voice quote --model "$voice_model" --json
sub2 voice clone --model "$voice_model" --file ./my_voice.wav --name "Narrator" --language zh --json
sub2 voice list --json
sub2 voice get "$voice_id" --json
sub2 voice update "$voice_id" --name "ZH Narrator" --json
sub2 voice delete "$voice_id" --json
```

### AI BGM, Creative Canvases & Climax-Aligned Export

```sh
sub2 canvas list --json
sub2 canvas create --title "Product Promo Storyboard" --json
sub2 canvas get "$canvas_id" --json
sub2 canvas storyboard "$canvas_id" --file ./storyboard.json --json
sub2 canvas patch "$canvas_id" --file ./patch.json --json
sub2 canvas bind "$canvas_id" --node "$node_id" --request-id "$req_id" --revision "$rev" --json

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

**Production recipe**:
1. Request **natural ambience and dialogue only, no background music** in every shot prompt (and pass `--audio=false` on dialogue-free shots when supported).
2. Generate per-shot TTS and bind to each shot rather than stretching one long voiceover across all shots.
3. Mount one instrumental BGM track (`0:00` natural start, `2.0s` fade-out, source video muted by default without muting TTS; override with `--video-volume 0.25` or `--keep-video-audio`). `--climax-shot` is 0-based on `assembly.clips` and mutually exclusive with `--bgm-start-offset-ms`.
