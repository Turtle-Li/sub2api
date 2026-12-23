---
id: models-audio
title: 配音 TTS、声纹克隆与 AI BGM
category: 模型与计费
module: models
summary: 详解 TTAPI 统一多平台语音合成（千问 vs Gemini 字符计费规则）、个人/团队共享声纹克隆配额，以及 AI 纯音乐配乐与备胎池机制。
keywords:
  - TTS
  - 配音
  - 语音合成
  - 声纹克隆
  - 自定义音色
  - AI BGM
  - 配乐
  - qwen_han2_no_ssml
  - unicode_rune
audience: all
updated_at: 2026-12-19
ai_kb: true
faq_pairs:
  - q: 千问 TTS 和 Gemini TTS 的字符计费有什么区别？
    a: 千问等采用 qwen_han2_no_ssml 规则的音色按每个汉字 2 字符计费，不计 SSML 标签；Gemini 等采用 unicode_rune 规则的模型按每个 Unicode 码点 1 字符计费，不按 UTF-8 字节数计。
---

# 配音 TTS、声纹克隆与 AI BGM

TTAPI Audio Studio 统一封装了多平台配音、多租户自定义声纹克隆与 AI 纯音乐配乐，既可在 [无限画布](/studio/creative-canvas) 中直接逐镜绑定，也可通过 [TTAPI CLI](/cli/commands) 独立调用。

::: warning 资金范围提醒
配音（`audio_tts`）、声纹克隆（`voice_enroll`）与 AI 配乐（`audio_bgm`）均**仅支持永久余额**，不可使用赠金抵扣。
:::

## 配音 TTS 目录

<LiveCatalogTable category="tts" />

## TTS 字符计费规则

不同语音模型的计费字符统计口径不同，调用前（尤其是长文旁白）建议先用 `ttapi tts quote` 或网页端实时预估确认费用：

| 规则标识 | 典型模型 | 字符统计方式 |
| :--- | :--- | :--- |
| **`qwen_han2_no_ssml`** | 千问 TTS 及兼容自定义声纹 | **每个汉字按 2 字符**计费，SSML 标签不计入计费字符 |
| **`unicode_rune`** | Gemini TTS | **每个 Unicode 码点按 1 字符**计费（汉字与英文均计 1 字符，不按 UTF-8 字节数） |

::: tip CLI 首次合成务必传 `--out`
通过 CLI 执行 `ttapi tts generate` 时请务必同时指定 `--out ./narration.wav`（可叠加 `--board-id <canvas_id>` 直存画布），因为幂等重放不会重新回传音频二进制字节。
:::

## 自定义声纹克隆

你可以上传获得合法授权的人声样本，复刻专属音色并用于后续旁白配音：

1. **合规授权前提**：仅可使用你本人或已取得明确书面授权的声音样本进行克隆。
2. **按个实时计费**：声纹创建按个扣费且仅支持永久余额（具体单价见上方实时目录或模型广场）。通过 CLI 克隆前，建议先运行 `ttapi voice quote --model <target_model> --scope auto --json` 核对实时创建费用（`enrollment_price` / `estimated_cost`）与配额状态。
3. **个人与团队声纹配额**：
   - 个人账号与团队均设有明确声纹名额上限（`max_voices` / `used_voices` / `remaining_voices`）。
   - **团队共享声纹**：团队管理员申请并获批团队声纹配额后，克隆出的声纹全员可直接选用，极大提升品牌统一口播效率。
4. **删除与槽位回收**：
   - 可在网页端或通过 `ttapi voice delete <voice_id>` 删除**自己的个人声纹**，系统会自动同步释放对应声纹额度。
   - 为防误删影响协作成员，**团队共享声纹不支持通过 CLI 删除**，请由团队管理员在控制台统一管理。

## AI BGM 与备胎池

<LiveCatalogTable category="bgm" />

TTAPI 集成了纯音乐 AI 配乐能力（内置 **14 种中文场景情绪标签**与自动归类），专为短视频与概念片成片打造：

- **默认交付一首独享纯音乐**：采用统一单曲价。后台维护静默备胎池，当命中高质量预备池时会**显著加速交付**，且 `estimated_cost` 与标准价保持一致、不因加速而加价。
- **显式双版生成**：若需要一次产出两个不同编曲版本挑稿，可在工作台选择双版或在 CLI 报价与生成时同时加上 `--mode custom_dual`。
- **30 天资产有效期**：生成的 BGM 音频资产默认保留 30 天，重要成片或原曲请及时下载到本地归档。
- **画布音频协同**：挂载到无限画布时默认从 `0:00` 自然起播、结尾 2 秒柔和渐弱（`fade_out_ms: 2000`），并支持 **旁白自动压低（`ducking: true`）** 与 **高潮镜头精准对齐**。
