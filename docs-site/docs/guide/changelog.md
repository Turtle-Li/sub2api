---
id: guide-changelog
title: 平台重要能力更新日志
category: 快速开始
module: guide
summary: 按时间线汇总 TTAPI 近期核心升级：品牌统一与 CLI v2.2.2、Seedance 6 模型与可灵 4.5、团队统一 Key 钱包与 50 并发池、无限画布 V4 与新版模型广场。
keywords:
  - 更新日志
  - 新功能
  - 新模型
  - 版本发布
  - TTAPI 更新
  - CLI v2.2.2
audience: all
updated_at: 2026-12-19
ai_kb: true
---

# 平台重要能力更新日志

本页记录 TTAPI 近期面向用户的重大模型上架、产品体验升级与 CLI 版本里程碑。具体模型实时价格请以 [模型广场](https://ttapi.cloud/model-plaza) 为准。

## 2026 年 12 月

### 2026-12-19 · 全新独立官方文档中心上线规划
- 推出独立全屏文档站 `docs.ttapi.cloud`，彻底告别旧版窄窗口嵌入帮助页。
- 完整覆盖快速接入、客户端与高阶 API、全线模型与计费、创意工作台、TTAPI CLI、团队钱包与排障百科，并内置结构化知识库管道（`kb-chunks.json` / `kb-faq.json` / `llms.txt`）为后续 AI 客服奠基。

### 2026-12-18 · 团队统一 API Key 钱包、Muse Video 2 增强与 CLI v2.2.2
- **团队统一 API Key 钱包路由**：同一把 API Key 支持在个人钱包（`personal`）、团队钱包（`team`）与优先团队后回退个人（`team_then_personal`）间热切换，无需换 Key，并开放最高 **50 并发共享池**。
- **视频高速归档与交付加固**：全量开启上海受控直拉归档链路，Web Studio 支持最高 **300 MB** 高清成片下载，统一覆盖 5 视频通道异常识别与自动解冻退款。
- **Muse Video 2 全面升级**：支持 **4–30 秒**时长、6 种画幅比例、`video_mode` 与按次/按秒透明计费。
- **TTAPI 品牌统一与 CLI `v2.2.2`**：CLI 正式更名为 `ttapi` 并对旧版 `ttai` 保持无感兼容与平滑升级。

### 2026-12-17 · 全新公开模型广场、模型状态页重构与可灵 4.5 上线
- **独立公开模型广场（`/model-plaza`）**：对话、生图、生视频（含时长试算器）、TTS（含声纹克隆）、AI BGM 五大能力一级平权展示。
- **模型状态页（`/status`）重构**：与模型广场共用软炭黑壳，新增厂商/状态筛选、异常分组自动置顶与抗抖动健康评分。
- **可灵 Kling 4.5 全线上线**：接入 `kling-4.5`（4–45s 纯按秒）与 `kling-4.5-ref`（4–45s 多图参考），同步加强长卡单超时自动退款机制。
- **团队声纹共享与用量明细重构**：支持团队申请共享声纹配额全员使用；新版「使用记录」支持个人/团队钱包筛选与分项计价展开。

### 2026-12-16 · CLI v2.0 Linux Device Flow 与 Seedance 6 模型家族
- **Seedance 扩充至 6 款模型**：覆盖 `seedance-2.5`、`seedance-2.5-portrait`（真人人脸免审）、`seedance-2.5-flash` 以及 `seedance-2.0` / `fast` / `mini`，支持按秒线性与基础+步进透明计费。
- **TTAPI CLI Linux 无头设备码登录**：支持 RFC 8628 Device Flow 两阶段非阻塞授权、`--preset read|create|full` 权限预设、`ttapi doctor --check-storage` 与纯静态二进制一键安装。
- **全新软炭黑用户工作台 UI**：升级品牌双栏视频选择器与深浅色舒适阅读壳。

### 2026-12-11 · 无限画布 V4（AI 导演 + 旁白 + AI BGM + 云端轻合成）
- 无限画布推出 **一键全部生成**（支持暂停/续跑/仅重试失败）、**Audio Studio**（零 Key TTS 逐镜旁白 + 6 首内置情绪 BGM + 14 场景 AI 纯音乐与旁白避让）、以及 **云端轻合成导出**（中文字幕、透明 Logo 贴片、片尾卡与高潮镜头对齐）。
- 同步上线企业按席位包月团队订阅与 `TM-` 团队兑换码。
