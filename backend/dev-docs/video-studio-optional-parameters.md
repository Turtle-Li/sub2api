# Video Studio optional parameters — frontend handoff

## Additive JSON contract

| API shape | New JSON fields | Meaning |
| --- | --- | --- |
| `GET /api/v1/video-studio/models` → `data.items[]` (`VideoStudioModel`) | `supports_audio: boolean`, `supports_watermark: boolean`, `supports_prompt_extend: boolean` | All three are `true` for `wan/wan3.0-video` and `false` for the other models. Render each control only when its capability is explicitly `true`; a legacy catalogue may omit the fields. |
| `POST /api/v1/video-studio/jobs` (`VideoSubmission`) | Top-level `audio?: boolean`, `watermark?: boolean`, `prompt_extend?: boolean` | Omit a switch to use the provider default. Explicit `false` is not omission. Unsupported switches, `null`, strings and non-boolean values are rejected with HTTP 400 on an otherwise valid submission. Clear and omit unsupported switches when changing models. |
| `VideoJob.parameters` (submit, list and detail) | `audio?: boolean`, `watermark?: boolean`, `prompt_extend?: boolean` | Only explicit submitted values are stored and returned, including `false`. Missing means unspecified or historical, not off. Do not infer output audio/watermark from these intent fields. |

The Studio now sends the switches through the existing Wan parser to GoodPut. `audio` requests an output
soundtrack, `watermark` requests a visible provider watermark, and
`prompt_extend` controls prompt rewriting. GoodPut documents defaults of
`true`, `false`, and `true`, respectively; the backend does not fill them in.
None changes `quote_id` or the amount for a selected `size` and `seconds`.
Changing any submitted switch changes request identity: use a fresh
`request_id` for a new generation, not for a retry of an uncertain one.

## Model matrix

For selectable models, submit `seconds` explicitly; `default_seconds` is a UI
starting value. `native_size`, `resolution`, `timeout` and `extra` remain Muse-only.

| Model | Supported in Video Studio | Not exposed, and why |
| --- | --- | --- |
| Wan 3.0 (`wan/wan3.0-video`) | `seconds` 2–30 (catalogue default 5); `size` from 480p/720p/1080p canvases (omitted = `1280x720`); `seed` 0–2147483647; text or `first_frame` with optional `last_frame`; `audio`, `watermark`, `prompt_extend`. | No generic references, reference video, automatic duration or separate resolution/ratio fields. Reference video adds billable input seconds; this route remains text/frame-only. With frames, the input can determine the actual aspect, but `size_quotes[size][seconds]` still selects the wallet quote; unchanged settlement requires the matching tier and verified billable seconds. |
| H3 (`minimax/h3`) | `seconds` 4–15 (default 5); six advertised `size` canvases; text, first/optional last frame, **or** up to 10 image/video/audio `references`. Only compatible text/frame sizes or shapes use the preferred WorkBuddy relay. | No `audio`, `watermark`, `prompt_extend`, `seed` or standalone aspect/resolution/sound controls. GoodPut H3 does not offer the switches and WorkBuddy uses fixed `768P`, `enable_audio: true`, `watermark: true`. Exposing a relay-only setting would not be equivalent on GoodPut fallback. H3 still settles only verified billed seconds within its quote. H3 Fast is not a new Studio entry. |
| Kling 3.0 (`kling-video-v3`) | `seconds` 5–15 (default 5); text canvas via `size` (`1280x720` / `720x1280` / `720x720`, mapped to `16:9` / `9:16` / `1:1`); first frame with optional last frame (no separate aspect is sent when a first frame is present). | No toggles, seed, generic references, free-form aspect or resolution, or arbitrary relay extras. The independent Kling price card bills confirmed seconds for the fixed `720P`, audio-on, watermark-on route. The pinned relay can encode alternate booleans, but its body-mapping tests do not establish a verified Kling output/cost contract for those variants. No GoodPut fallback. |
| Muse (`muse-video`) | `seconds` 4–30 (default 6; omitting `seconds` stays compatible and defaults to 6); 6 aspect ratios (`16:9` / `9:16` / `1:1` / `4:3` / `3:4` / `21:9`) **or** `native_size`; `resolution` as text intent; `timeout` 1–600, `extra`, `video_mode` (`edit` / `extend` with a reference video), and up to 10 ordered image/video/audio/PDF `references`. Supports both group `per_request` and `per_second` billing. | No distinct audio-output, watermark, prompt-extend, seed or structured `first_frame` / `last_frame` locks (first reference image guides the opening frame; use `video_mode: "extend"` with a reference video for tail-frame continuation). Audio references are inputs, not an output switch. Native size and resolution are instructions, not metered quality tiers. |

The existing private JSONB column stores the safe switch values; no migration,
backfill, raw prompt, `extra` text, media bytes/URLs, or native receipt is added.
No pricing, authorization, public video API, provider routing or fallback rules
change. Wan's existing provider cost checks and hold ceiling still apply.

## Reference contracts

- [GoodPut Videos API](https://goodputai.cn/zh-CN/docs/video-generation) parameter and billing tables, [Wan model card](https://goodputai.cn/zh-CN/models/wan/wan3.0-video), and [Sub2 Wan rules](../../docs/goodput-wan-video.md).
- [Sub2 H3 rules](../../docs/goodput-h3-video.md) and [WorkBuddy routing policy](../../docs/features/WORKBUDDY_VIDEO_ROUTING_20261122.md). At WorkBuddy2API `e2d0eb6a4039438f7ef50d2325ea80457a45d83c`, [videoUpstreamBody](https://github.com/misakano7545/workbuddy2api-panel/blob/e2d0eb6a4039438f7ef50d2325ea80457a45d83c/internal/server/videos.go#L564-L592) and its [wire tests](https://github.com/misakano7545/workbuddy2api-panel/blob/e2d0eb6a4039438f7ef50d2325ea80457a45d83c/internal/server/videos_test.go#L107-L155) show mapping, not alternate-mode pricing. The [native receipt contract](https://github.com/misakano7545/workbuddy2api-panel/blob/e2d0eb6a4039438f7ef50d2325ea80457a45d83c/internal/upstream/videos.go#L6-L31) reports measured seconds and credits after completion.
- [Muse native `VideoRequest`](https://github.com/czg86389-hub/muse2api/blob/b60f474977f125210eb7c71b0fc6668b2f1dd700/app.py#L455-L470) and [Studio wallet controls](../../docs/features/VIDEO_STUDIO_WALLET_CONTROLS.md). No upstream implementation code is incorporated.

## Verification

Offline race tests passed for Studio, GoodPut, WorkBuddy video, and Muse video
across service, handler, repository, and routes. They cover literal booleans,
model gating before dispatch, omission vs. explicit values on the GoodPut wire,
unchanged Wan tier holds, request identity, and safe JSONB round-trip. No live
provider calls or frontend changes.
