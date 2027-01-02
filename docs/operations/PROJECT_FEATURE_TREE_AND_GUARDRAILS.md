# Sub2API 项目结构、功能分支树与防踩坑守卫手册

> **权威定位（强制必读）**：本文档是 `sub2api-src` 的**唯一功能导航树与跨层限制防踩坑手册**，与 [PROJECT_ARCHITECTURE_AND_BRANCHES.md](./PROJECT_ARCHITECTURE_AND_BRANCHES.md)（分支/提交台账、微服务解耦进度、发布 SOP）及 [AGENTS.md](../../AGENTS.md) 配套维护。
> **核心目的**：让任何新对话/开发者在 **10 秒内定位任意功能的全栈代码与部署节点**，并在动手前看清**所有前人留下的白名单、透传门禁、跨端依赖与错误映射**，杜绝“后面开发不知道前面做了限制导致上线静默失效”。
> **最后全仓核验与审计日期**：`2026-12-24`（基线提交 `075cddb7d4`）

---

## 一、多节点生产拓扑速览

```text
用户 / CLI / Agent
  ├─► 台湾 HAProxy 入口 (deploy/gcp-taiwan-line) ──► 仅 TCP 80/443 透传，零应用/零凭据
  └─► 东京 Core 主节点 (sub2api-aws-candidate / 54.248.123.174)
        ├── 宿主机 Caddy + sub2api-release-proxy（蓝绿平滑切流，Caddyfile / compose.proxy.yml 冻结）
        ├── sub2api-{blue|green} (gateway 模式，主数据面 + 计费/支付/鉴权/编排)
        ├── sub2api-worker (worker 模式，回环 :18089，7 项共享后台任务)
        ├── 4 个只读内存 Vault Agent 边车（payment / upscale / feishu / daypass）
        ├── ──► 东京独立 DB/Redis (srv-jp-sub2api-db，严禁对硅谷开放 5432/6379)
        ├── ──► sub2-int-bridge (172.20.0.250) ══ TLS 1.3 mTLS ══► 硅谷节点 (ykkk-sv / 43.153.113.100)
        │         ├── :18090 ──► sub2-ext + sub2-ext-pg（echo / rewards / channel_monitor_v3 / shop）
        │         └── :18092 ──► sub2-media-render（无状态 FFmpeg 轻合成 + /analyze-audio，零 DB/Redis）
        ├── ──► Tailnet :18486 ──► 上海中继节点 (srv-image-124222154203 / 100.70.222.94)
        │                          └── sub2api-image-delivery（COS 内网上传中继 + 视频直拉归档）
        ├── ──► HTTPS (pay-v1 Ed25519) ──► 统一支付独立节点 (totools-pay-live / https://pay.totools.cn)
        │                                   └── payment.allowed_return_urls（多域名白名单权威源，微信/支付宝收单与 Webhook 回调）
        └── ◄── /api/v1/admin/dispatch/* (HMAC + Lease) ── 独立模型调度中心 (services/model-dispatch-center)
```

---

## 二、项目功能分支树（按业务域快速定位）

```text
sub2api-src/
├── [1] 核心 API 网关与治理（部署：东京 Core）
│   ├── 1a. 多协议代理转发（OpenAI/Codex/WS、Anthropic、Gemini、Bedrock、Grok、Ollama、Composite、虚拟集合分组）
│   │     ├── 路由/中间件：backend/internal/server/routes/gateway.go, middleware/{api_key_auth*,virtual_bundle,group_model_allowlist,request_body_*,muse_media_policy}.go
│   │     ├── Handler：backend/internal/handler/{gateway_handler*,openai_gateway*,openai_chat_completions,openai_live,gemini_v1beta_handler,composite_platform,failover_loop,ws_drain_fork}.go
│   │     ├── Service：backend/internal/service/{gateway_*,openai_*,openai_ws_*,openai_ws_v2/*,anthropic_*,antigravity_*,gemini_*,grok_*,ollama_*,composite_*,virtual_bundle_*,attachment_gateway/*}.go
│   │     ├── 协议包：backend/internal/pkg/{openai,openai_compat,claude,anthropicfp,gemini,antigravity,xai,requestmodel,tlsfingerprint}/
│   │     └── 前端：frontend/src/views/user/{KeysView,AvailableChannelsView}.vue, views/admin/{VirtualBundlesView,GroupsView,ChannelsView}.vue
│   └── 1b. 内容审核、Prompt 风控审计、Playground（AI 实验室）、Management MCP、桌面控制台与插件
│         ├── 后端：backend/internal/{securityaudit/,managementmcp/,server/routes/{playground,mcp}.go,handler/{content_moderation*,security_audit_*,playground_*,canvas_director_wallet.go,mcp_oauth_handler,admin/{desktop_console,plugin}_handler}.go,service/{canvas_director_{catalog,wallet},playground_direct_channels}.go}（平台级免 Key 网页直连端点 `GET /api/v1/playground/wallet/catalog`、`POST /api/v1/playground/wallet/v1/responses`、`POST /api/v1/playground/wallet/v1/messages` 与 `POST /api/v1/playground/wallet/v1beta/models/*modelAction`，暴露 OpenAI GPT、Google Gemini 及隔离的 Anthropic Claude 网页纯对话直连渠道；严格排除 Codex/Gemini OAuth 订阅账号；`playground_web_chat_only` Claude 账号仅允许经网页直连上下文调起，在选号层与 `GatewayService.Forward` 层双重拦截非网页流量及任何 `tools`/`tool_choice`/`mcp_servers`/`tool_use`/`tool_result` 载荷并清洗 CLI/Agent 请求头，复用 `DirectorWalletIdentity` 永久余额扣费；各渠道目录默认按最新旗舰世代降序 `SortPlaygroundModelsLatestFirst`）
│         └── 前端：frontend/src/features/{playground,prompt-audit}/, views/user/{PlaygroundView,MCPView}.vue, views/admin/{RiskControlView,PluginsView}.vue（AI 实验室平台级直连选择器展示 OpenAI GPT / Google Gemini / Anthropic Claude（默认 `claude-sonnet-5-6`）并隐藏底层业务分组名；内置灵感库在线试跑、零外联 HTML/SVG/JSON 实时沙箱与 `100vw×100dvh` 全屏预览及下游工坊接力；导航位于「聚合工坊 → 效率工具」，模型广场保留轻量 `实测 ↗` 深链并自动映射对应直连平台）
│
├── [2] 账号调度、模型控制面与质量监控（部署：东京 Core + 独立调度中心）
│   ├── 2a. 账号池、代理固定出口、加权随机调度、定时测试与 Paid Fallback
│   │     ├── 后端：backend/internal/handler/admin/{account_*,account_pool,group,channel,proxy_*,paid_fallback,scheduled_test}_handler.go, service/{account_*,scheduler_*,paid_fallback*,proxy_*,token_refresh*}.go, repository/fixed_egress_proxy_guard.go
│   │     └── 前端：frontend/src/views/admin/{AccountsView,GroupsView,ChannelsView,ProxiesView}.vue
│   ├── 2b. ModelTrace（LM Detector 指纹检测、外部/本地探针、仅 gpt-5.6-luna 严重降智自动暂停与冷却二次复核恢复）
│   │     ├── 后端：backend/internal/pkg/{lmdetector/,modeltrace/}, handler/admin/modeltrace_handler.go, service/modeltrace_*.go（仅非预期 `gpt-5.6-luna` 触发自动暂停，其余偏移与探测失败仅提醒不暂停；外部探针四路由受 `modeltrace.external_probe` 全局 scoped key 权限保护，持久化键 `modeltrace_external_monitors`，上限 100 target / target 内 10 model / 每模型 5 条历史）
│   │     └── 前端：frontend/src/views/admin/ModelTraceView.vue（同页展示站点监控账号与本地/外部直连上报账号及其账号名称、历史明细与记录清理）
│   └── 2c. 模型调度中心 & 独立公开模型广场（/api/v1/catalog & /api/v1/model-plaza & /model-plaza/series/:slug）
│         ├── Core 侧：backend/internal/server/routes/fork_routes.go, middleware/dispatch.go, handler/{dispatch,media_publish_fork,fork_model_catalog,model_plaza*,admin/ops_dispatch_handler}.go, service/{dispatch_*,ops_dispatch_service,model_plaza_*}.go
│         ├── 独立服务：services/model-dispatch-center/{cmd/dispatch-center/,internal/{config,kernel,mainclient,plugin,plugins/{llm,mediaprice,videocc},pricewatch,feishu,store}/}（SQLite + Litestream）
│         ├── 核心表：video_model_registry_{models,revisions,pointer}, dispatch_{price_changes,publications,price_observations,leases,idempotency,probe_ledger}
│         └── 前端：frontend/src/features/model-catalog/{api.ts,series.ts,ModelCatalogView.vue,ModelCatalogContent.vue,ModelSeriesDetailView.vue}, views/{HomeView,ModelPlazaView,admin/DispatchMonitorView}.vue（14 大模型系列详情页支持按分辨率/时长实时试算与 60s 目录缓存；首页与系列素材支持 `VITE_HOME_SHOWCASE_CDN_BASE` / `VITE_MEDIA_CDN_BASE` 可选 R2 CDN 注入与 `scripts/fork/sync-home-showcase-r2.sh` 同步，零硬编码生产域名）
│
├── [3] 鉴权、账务、支付、订阅与团队空间（部署：东京 Core）
│   ├── 3a. 登录/OAuth/Passkey/TOTP、合规 Step-Up、细粒度管理员密钥（adm_sc_*）与审计
│   │     ├── 后端：backend/internal/server/routes/{auth,user,admin,custom_admin_keys}.go, middleware/{jwt_auth,admin_auth,step_up,admin_compliance,audit_log}.go, pkg/{adminaccess,useraccess}/
│   │     └── 前端：frontend/src/views/{auth/,user/ProfileView.vue,admin/{UsersView,AuditLogView,SettingsView}.vue}
│   ├── 3b. CNY 钱包、冻结余额、统一支付（支付宝/微信/Stripe/Airwallex/易支付）、退款、订阅/重置卡/优惠券/会员/返佣
│   │     ├── 逐笔冻结构成（P1-07）由 backend/internal/repository/wallet_hold_components.go 管理，退款复核见 service/payment_refund_accounting{,_store}.go。核心表为 wallet_hold_components、wallet_hold_component_rollout、payment_wallet_fundings。
│   │     ├── 邀请返利自动入账与 7 天未使用自助退款：service/{affiliate_service,affiliate_accrual,affiliate_settlement_service,payment_self_refund}.go、repository/{affiliate_repo,affiliate_credit,affiliate_settlement}.go、migrations/fork_202701020300_affiliate_auto_credit_and_team.sql。
│   │     ├── 后端：backend/internal/{payment/,bonusbalance/,server/routes/payment.go,handler/{payment_*,subscription_*,redeem_*,membership_*,admin/{payment_*,finance_ledger,claude_reset,promo,affiliate}_*}.go,service/{billing_*,usage_billing*,pricing_*,finance_ledger,payment_*,setting_unified_payment,admin_user_frozen_holds,membership,affiliate_*}.go}
│   │     ├── Vault 工具：backend/cmd/sub2api-{vault-agent,payment-vault-request,payment-vault-activate}/
│   │     ├── 外部权威依赖：统一支付服务（https://pay.totools.cn，payment.allowed_return_urls 为多域名返回地址权威源，经 settings.payment_unified_public_binding_v1 同步至 Core）
│   │     ├── 核心表：payment_orders, payment_audit_logs, user_bonus_balances, user_frozen_holds, finance_daily_ledger, unified_payment_webhook_inbox, subscription_reset_cards
│   │     ├── 管理端用量列表（usage_logs）：backend/internal/{handler/admin/usage_handler.go,service/usage_service.go,pkg/usagestats/usage_log_types.go,repository/usage_log_repo_query.go}
│   │     └── 前端：frontend/src/views/user/{Payment*,UserOrders,Subscriptions,Redeem,Membership,Affiliate,Usage}View.vue, components/payment/{paymentFlow.ts,UnifiedPaymentBinding.vue}
│   └── 3c. Team Workspace（单团队约束、席位订阅、TM-兑换码、统一团队 Key 钱包策略、团队并发/存储/声纹共享）
│         ├── 后端：backend/internal/server/routes/team_workspace.go, middleware/team_auth.go, handler/team_*.go, service/{team_*,payment_team,cli_team_billing}.go, repository/{team_*,cli_team_*,usage_log_wallet_scope_filter}.go
│         ├── 核心表：teams, team_members, team_keys, api_key_wallet_policies, team_wallets, team_wallet_transactions, team_usage_attributions, team_budget_counters, team_wallet_ledger, cli_team_budget_holds, team_voice_{quota,capacity}_requests
│         └── 前端：frontend/src/features/team-workspace/, views/{user/TeamWorkspaceView,admin/TeamsAdminView}.vue
│
├── [4] 创意媒体套件（部署：东京 Core + 上海中继 + 硅谷 media-render）
│   ├── 4a. Image Studio（生图/批量生图/异步图任务/2K4K 超分/COS+上海交付）
│   │     ├── Core：backend/internal/server/routes/image_studio.go, handler/{batch_image_*,image_studio_*,image_task_handler,openai_images*,muse_image}.go, service/{batch_image*,image_*,muse_image,goodput_wan_image}.go, repository/{image_*,batch_image*,s3_client}.go
│   │     ├── 上海中继：backend/cmd/image-delivery/main.go, backend/internal/pkg/shanghaidelivery/{protocol,server,fetch,fetch_source}.go, deploy/shanghai-image-delivery/
│   │     ├── 多图清理：service/{batch_image_direct_delivery,batch_image_shanghai_cleanup,batch_image_worker_runtime}.go → repository/batch_image_shanghai_cleanup.go → shanghai_slot_cleanup_tasks
│   │     ├── 原生桥：image-provider-bridge/（Python，stdin 传密钥）
│   │     └── 前端/CLI：frontend/src/features/image-studio/, views/admin/ImageModelsView.vue, cli/internal/commands/{write,image_download}.go
│   ├── 4b. Video Studio（5 通道视频：CC/Seedance/Kling4.5/HappyWan/Wan 混合采购、HiAPI、GoodPut、WorkBuddy、Muse）
│   │     ├── Core：backend/internal/server/routes/video_studio.go, handler/{video_studio*,video_failure,cc_video,seedance,hiapi_video,goodput_video,workbuddy_video,muse_video}.go, service/{video_studio*,video_billing*,cc_video*,hiapi_video*,goodput_video*,workbuddy_video*,muse_video}.go, repository/{video_studio*,cc_video_shanghai,ops_repo_*video*}.go
│   │     ├── 视频归档：service/{cc_video_shanghai,cc_video_jobs,digital_human_video,media_cloud}.go → repository/batch_image_delivery_cos.go，尝试键仅存入 cc_video_jobs / digital_human_video_jobs
│   │     ├── 核心表：video_studio_jobs, cc_video_jobs, cc_video_health_signals, hiapi_video_jobs, goodput_video_jobs, workbuddy_video_jobs, muse_studio_video_jobs
│   │     └── 前端/CLI：frontend/src/features/video-studio/, cli/internal/commands/{video_catalog,video_media}.go
│   ├── 4c. 数字人（echo → pulse（默认推荐）→ aura → nova → aria；Nova 仅单图 + 音频，Aria 支持单图或动画/虚拟角色参考视频（不支持真人视频，422 `realistic_human_reference_not_allowed` 映射为 `REALISTIC_HUMAN_VIDEO_NOT_ALLOWED` 自动退费），两者均 5–180s 原生单段；A1/B1 长片仍拼接）
│   │     ├── Core：backend/internal/config/digital_human.go, handler/digital_human_video.go, service/digital_human_{types,dispatcher,execution,video,reconciler,stitcher,media,http,302ai,runninghub,ppio,modal,colab,failure,ingest}.go, repository/digital_human_{video_jobs,upload}.go
│   │     ├── 官方 Vidu S3：service/digital_human_vidu.go；DIGITAL_HUMAN_VIDU_ENABLED=false，受管凭据 DIGITAL_HUMAN_VIDU_API_KEY；C1 只走 vidu，不允许其他双引擎 worker 接单
│   │     ├── HeyGen v3：service/digital_human_heygen.go；d1_heygen_avatar6 仅走 heygen，DIGITAL_HUMAN_HEYGEN_ENABLED=false，受管凭据 DIGITAL_HUMAN_HEYGEN_API_KEY
│   │     ├── 上传与归档：server/{routes/gateway,middleware/digital_human_upload}.go, service/media_cloud.go, repository/batch_image_delivery_cos.go, pkg/shanghaidelivery/, deploy/sub2api-blue-green-release.sh
│   │     ├── 核心表：digital_human_video_jobs, digital_human_video_segments, digital_human_upload_receipts（迁移至 fork_202612260230_digital_human_codename_ids.sql，复用 video_studio_jobs + MediaCloud 3h 每尝试隔离 staging）
│   │     ├── 观测：service/digital_human_{trace,observability}.go → repository/media_activity_digital_human.go → 管理员 MediaActivityPanel / DigitalHumanDispatch.vue
│   │     ├── 前端：frontend/src/features/video-studio/{api,digitalHumanPolicy,digitalHumanAudio,catalogueCache}.ts → 工作台 / creative-canvas / model-catalog / modelPlaza；能力 false 可能省略，按模型兜底。Nova、Aria 默认 1080p，倍率 1 不得回退 1.25；其余仅对超出阈值秒数加价。管理预设见 views/admin/groupsVideoModelPricing.ts（540p 使用 480p 价键）。
│   │     └── CLI 2.2.11：cli/internal/commands/video_{catalog,media}.go、cli/skills/ttapi-creative/topics/{digital_human,media}.md 与后端专题字节一致；文档：docs-site/docs/{studio/digital-human,models/video}.md、docs/features/DIGITAL_HUMAN_DISPATCH.md
│   ├── 4d. Audio Studio（独立 Web 工坊 `/audio-studio`）、统一多平台 TTS、自定义音色克隆（Web JWT + CLI 共用单账本/DashScope 1000 槽位）与 AI 写歌 / 纯音乐 BGM（Kie.ai Suno V6.1；上游账号“所有模型允许”时默认仅暴露主力 `suno-v6.1`，自动隐藏旧版 `suno-v6` 与无单独差价的 `suno-v6-mini`，支持分组 `ModelAllowlist` 与后台 `audio_studio_wallet.bgm_allowed_models` 双层白名单；CLI 2.2.16 不再硬编码 `suno-v6`，空 `--model` 实时解析最新默认模型）
│   │     ├── Core：backend/internal/server/routes/{audio_studio,user}.go, handler/{audio_studio,audio_wallet_admin,openai_audio_speech,custom_voice_handler,cli_audio*,cli_tts,cli_bgm}.go, service/{audio_*,bgm_*,custom_voice,voice_enrollment,gemini_tts_interactions}.go
│   │     ├── 核心表：user_custom_voices, canvas_audio_assets, canvas_bgm_spare_pool, team_voice_{quota,capacity}_requests, idempotency_records（Web 声纹克隆按 `web:voice:enroll:<userID>` 隔离幂等）
│   │     └── 前端/CLI：frontend/src/{views/user/AudioStudioView.vue,features/audio-studio/,views/admin/imageModels/AudioVoiceSlotPanel.vue}, cli/internal/commands/{audio,bgm}.go
│   ├── 4e. Creative Canvas（无限画布 V4）、AI 导演、Prompt 润色与识图反推（`/api/v1/studio-prompt/*`）与硅谷独立 FFmpeg 轻合成渲染（sub2-media-render）
│   │     ├── Core：backend/internal/server/routes/creative_canvas.go, handler/{creative_canvas*,canvas_director_*,studio_prompt,canvas_export,cli_director}.go, service/{creative_canvas*,canvas_director_*,canvas_export,director_ledger}.go
│   │     ├── 漫剧 / 竖屏短剧（阶段 1）：导演 `script_breakdown` 接受 12,000 字剧本，默认 6 镜，最多 12 角色、12 场景、8 场。仅 storyboard 支持 apply，沿用永久余额和原幂等账本。视频节点可选 shot_size / camera_move / keyframe_prompt / speaker（32 / 64 / 4000 / 64 字），不升级图版本。
│   │     ├── 漫剧 / 竖屏短剧（阶段 2 Web 制片）：AI 导演小说拆解（角色一键入库、场景锚点落画布、场次预填分镜）、多角色自动匹配专属声纹配音（speaker > characters[0] > 默认音色）、两阶段先首帧定帧图后图生视频（复用 Image Studio 报价确认门禁 + `skipAuthReplay` 防重放、128 MiB 角色参考图预算、先保存确认可用再替换唯一 `first_frame` 连线）、画布/分镜表双视图双向同步，以及零算力本地导出 TT Cut v1.0 `project.json`（严格对齐 `ttcut-core` Rust Schema、零凭据/零签名外链）与 `.srt` 字幕。
│   │     ├── 硅谷渲染器：backend/cmd/media-render/, backend/internal/canvasrender/{protocol,ffmpeg,subtitles,analyze,analyze_mp3}.go, deploy/media-render/
│   │     ├── 核心表：creative_canvases, canvas_audio_assets, canvas_export_jobs, canvas_overlay_assets
│   │     └── 前端/CLI：frontend/src/{features/creative-canvas/,api/studioPrompt.ts,features/studio-ui/PromptAssistantBar.{tsx,vue},features/video-studio/CameraPresetPicker.vue}, cli/internal/commands/{director,canvas_audio,canvas_export*}.go
│   ├── 4g. 免费媒体工具箱（Free Media Tools，含「高清修复」2x/4x 独立超分接口 `POST /api/v1/media-tools/upscale`）：handler/media_tools.go、service/media_tools{,_quota,_upscale}.go，共用每分钟限流与独立日配额（`MEDIA_TOOLS_UPSCALE_DAILY_LIMIT=10`），独立于付费调度和钱包
│   │     └── Web：frontend/src/views/user/MediaToolsView.vue、api/mediaTools.ts、features/media-tools/；生图详情和画布检查器共用单一分层菜单（`upscale` 按 `quota.upscale.enabled` 动态显隐）和原地弹窗，支持高清修复前后滑块对比
│   │     └── CLI 2.2.11：cli/internal/commands/tools.go、ttapi guide --topic tools，在线与离线 Skill revision 10 同步
│   ├── 4h. 灵感与实测库（Inspiration Library，/library）：登录可见的视觉实测画廊（Skills / Ads / ASO / Playbooks / Directions）
│   │     ├── Core：backend/internal/{config/config.go(LibraryConfig),service/library.go,handler/library.go,server/routes/{user,cli}.go}（Web JWT /api/v1/library/* 与 CLI OAuth /api/v1/cli/v1/library/* 只读，AccountRead 权限，无 DB 迁移）
│   │     ├── Web：frontend/src/{api/library.ts,views/user/LibraryView.vue,features/library/{formatters.ts,handoff.ts,favorites.ts,LibraryMedia.vue,LibraryLiveTile.vue,LibraryDetailModal.vue,LibraryHandoffBanner.vue}}，顶栏一级「灵感库 NEW」+ 精简公开首页实景橱窗（HomeLibraryShowcase.vue）+ 仪表盘动态橱窗（DashboardLibraryShowcase.vue）+ 三大工坊「找灵感」入口与提示词直灌
│   │     └── CLI 2.2.13：cli/internal/commands/library.go（meta/search/show/install/fetch）、cli/skills/ttapi-creative/topics/library.md 与后端 cli_skill_topics/library.md 字节一致（Skill revision 12）
│   ├── 4i. 视频拆解与爆款复刻（Video Breakdown & Viral Clone）
│   │     ├── Core：backend/internal/{config/video_breakdown.go,service/video_breakdown_*.go,handler/video_breakdown.go,server/routes/{video_breakdown,cli}.go}；独立计算 Worker，不新增 DB 迁移
│   │     └── CLI 2.2.14：cli/internal/commands/breakdown.go，ttapi guide --topic breakdown（在线/离线 Skill revision 13）
│   ├── 4k. 公开画廊（Gallery，/gallery），契约见 docs/features/PUBLIC_GALLERY_V1.md
│   │     ├── Core 入口在 backend/internal/server/routes/{fork_routes,user,admin,cli}.go（含 `GET /api/v1/gallery/items/:public_id/download` 同源附件直下，校验 `PublicBaseURL` 且禁跟随重定向；含 `POST /api/v1/gallery/items/:public_id/view` 详情有效浏览上报），业务实现见 backend/internal/{handler,service,repository}/gallery*.go（含异步发布调度 Worker `gallery_worker.go`、官方白名单自动题材分类器 `gallery_classifier.go`、短标题提炼 `prompt_title.go` 与多维加权排序），迁移见 backend/migrations/fork_202612292200_public_gallery.sql、fork_202612301630_gallery_seed_likes.sql、fork_202612311730_gallery_async_publish.sql 与 fork_202701010150_gallery_engagement_metrics.sql
│   │     ├── 内部自动点赞冷启动：最小细粒度权限 `gallery.auto_like`（`backend/internal/pkg/adminaccess/catalog.go`）+ 独立定时调度脚本 `deploy/gallery-auto-like/`（L1 过滤 + L2 VLM 视觉评分 + 幂律拟人滴灌）
│   │     ├── 公开副本由 backend/internal/canvasrender/gallery.go（720×960 轻量 WebP 封面 + 动态双层水印）和 backend/cmd/media-render/gallery.go 异步处理并附 `Cache-Control: immutable` 上传 R2；Web 顶栏一级「画廊 NEW」与「灵感库」并列，支持宽屏自适应跨列瀑布流、首屏 16 张封面积极加载、无闪跳续播、分镜提示词自动换行、系统自动题材归类与一键直下
│   │     └── CLI 2.4.0 在 cli/internal/commands/gallery.go 提供 ttapi gallery list / publish / withdraw，在线与内置 Skill 同步到 revision 16
│   └── 4f. Digital Assets 资产库（`asset://`）与统一 IP 角色卡（`character_card`，`da_cc_`）、MediaCloud 留存清理与媒体活动观测；全站三大创作工作台（生图/视频/数字人）统一升级 Studio V2 视觉规范（见 `DESIGN.md` 与 `frontend/src/styles/studio-workbench.css`）
│         ├── Core：backend/internal/server/routes/{team_workspace,cli,gateway,image_studio,video_studio,audio_studio,creative_canvas}.go（三端统一 `/characters`、`/characters/resolve`、`/:public_id/character-bundle`、`ExpandCharacters` 服务端角色展开 + 1 跳透明 `asset://` 穿透二次鉴权 + 稳定逻辑指纹）, handler/{digital_asset*,character_generation,character_media,media_activity_handler,cli_activity_middleware,studio_agent_*}.go, service/{digital_asset,digital_asset_character_card,character_resolve,creative_canvas_character,media_cloud,media_activity,media_contract}.go, repository/{digital_asset*,creative_canvas,media_cloud,media_activity_repo}.go（画布版本升至 `CanvasCharacterVersion = 5`，兼容 v1–v4）
│         ├── 核心表：digital_assets（含 `character_card` 类型与 `idx_digital_assets_character_card_handle` 索引，迁移 `fork_202612272330_character_cards.sql`）, digital_asset_items, digital_asset_shares, user_digital_asset_policies, media_activity_logs（按月分区）, media_activity_hourly
│         └── 前端/CLI 2.3.0：frontend/src/{views/user/DigitalAssetsView.vue,views/admin/DigitalAssetsAdminView.vue,features/character-cards/{CharacterCastStudio.vue,CharacterCardDrawer.vue,CharacterMentionPicker.{vue,tsx},handoff.ts,characterStudio.css}}（六大工作台全链路闭环：视频多图零上传参考、数字人一键出镜+专属声纹两步口播、画布 v5 角色锚点便签+AI 导演演员表+批量渲染注入、爆款复刻选角换主角、生图批量锁角、音色克隆反绑）, cli/internal/commands/{assets,characters}.go + 全媒体命令 `--character` / `breakdown clone --character-card` + 双端 Skill `characters.md`（revision 14）与 `capabilities --module characters`
│
├── [5] TTAPI CLI、内置 Skill 与文档知识库（部署：东京 Core 托管分发 + docs-site/weknora）
│   ├── 5a. TTAPI CLI 客户端（独立 Go Module）与服务端 OAuth/分发
│   │     ├── CLI 源码：cli/{VERSION,check-version-bump.sh,cmd/ttapi/,internal/{auth,client,commands,skill}/,skills/ttapi-creative/}
│   │     ├── CLI 2.3.2 / Skill 15：`director breakdown` 的 UTF-8 文件最大 64 KiB；`canvas export-ttcut` 根据 [TT Cut v1.0](../features/AI_VIDEO_EDITING_SPEC_V1.md) 只读编译 240,000 ticks/s 工程，推断顺序须复核。只从资源 ID 构建受控下载路径，禁止透传媒体 URL、凭据和未筛选的元数据；原片完整落盘后才可标 portable。云端合成 16 镜上限不限制本地快照。
│   │     ├── Core 后端：backend/internal/server/routes/cli.go, middleware/cli_oauth.go, handler/{cli_oauth*,cli_release,cli_skill*,cli_paid,cli_billing_context,cli_audio*,cli_bgm,cli_tts,cli_director}.go
│   │     ├── 授权与刷新：backend/internal/{service,repository}/cli_oauth{,_device}.go；cli/internal/auth/{oauth,device,store}.go
│   │     ├── 核心表：cli_oauth_{grants,codes,credentials,device_authorizations}, cli_team_budget_holds
│   │     └── 前端：frontend/src/views/{auth/CLIOAuth*,user/CLIConnectionsView}.vue
│   └── 5b. 文档站、WeKnora KB 引擎与客服知识缺口收集
│         ├── 文档站：docs-site/{docs/,kb-engine/,functions/,deploy/{docs-site,weknora-lite,kb-wiki-maintainer}/}
│         └── Core 收集：backend/internal/server/routes/support_kb_gap.go, handler/service/repository/support_kb_gap.go, views/admin/SupportKBGapsView.vue（表：support_kb_gaps）
│
├── [6] 硅谷独立微服务 services/sub2-ext/（部署：硅谷 ykkk-sv，Core 仅留 ext_bridge + 窄内部接口）
│   ├── 6a. 共享底座：services/sub2-ext/internal/{config,hmacauth,assertion,coreclient,dblock,outbox,metrics,echo,migrations}/ + Core internal/server/middleware/{internal_hmac,ext_bridge_proxy,ext_assertion}.go
│   ├── 6b. 互动奖励与 75 卡藏卡（rewards）：services/sub2-ext/internal/rewards/（12 表） + Core routes/rewards.go, handler/rewards_internal.go, service/rewards_ext_*.go + 前端 views/user/{Rewards,GamesHub,GamePlay,CardCollection}View.vue
│   ├── 6c. 渠道监控 V3（channel_monitor_v3）：services/sub2-ext/internal/monitorv3/（3+ 表） + Core routes/channel_monitor_v3.go, handler/channel_monitor_v3_internal.go + 前端 features/channel-monitor-v3/
│   └── 6d. 自营商城（shop）：services/sub2-ext/internal/{shop/,shopaction/}（4+ 表，含 `006_shop_product_whitelist.sql` 商品级 `allowed_user_ids` 买家白名单隐藏与下单拦截） + Core routes/{shop,internal_shop}.go, handler/internal_shop_handler.go, service/{payment_shop,shop_ext_*}.go + 前端 views/shop/
│
└── [7] 基础设施、进程拆分、蓝绿发布与 Fork 治理（部署：东京/硅谷/上海/台湾）
    ├── 7a. Core 进程模式（all/gateway/worker）与优雅排空：backend/cmd/server/{main,wire,fork_providers,worker_runtime,worker_wire,worker_health,shutdown_cleanup_fork}.go, internal/forkext/, internal/server/{http,health,traffic_admission,drain/,graceful/}, repository/standby_fence.go
    ├── 7b. 发布与自愈脚本：deploy/{sub2api-blue-green-release.sh,sub2api-server-release.sh,sub2api-worker-release.sh,sub2api-runtime-guard.sh,sub2api-maintenance-lock.sh,sub2api-release-router.*,verify_image_route_contract.py}
    │   └── 连接池预算和观测：deploy/{sub2api-pool-contract.sh,install-autodeploy.sh}、backend/internal/repository/{db_pool,redis}.go、backend/cmd/server/main.go
    └── 7c. Fork 治理与迁移守卫：scripts/fork/{check_fork_migrations.py,pre-push-fast-check.sh,merge_conflict_kpi.py,migrate_sub2ext_*.py}, frontend/src/locales/fork/
```

---

### 4g. 免费媒体工具箱契约

- 登录用户从 `/media-tools`、生图详情、画布节点进入。Web 只读 `/quota` 的开启状态、剩余次数及每文件字节限制；处理超时 130 秒，取消不保证退额，结束后重新查额度，禁止自动重放。原图走原工作台定位及用户校验；转写优先读取绑定旁白，否则读取可用成片（草稿取当前已完成版本）。个人资产为 `reference_media/reference_image`，不是画布的生图定位，不能把对象 URL、个人资产 ID 当作可持久化画布节点。
- 网关转写可传至多两个 `timestamp_granularities[]`（`word` 或 `segment`，包含 `word` 即请求逐词）。JWT/CLI 只用 `word_timestamps`。新增容器品牌 `qt  `、`M4P `、`mp4a` 和 `3gp4/5/6`，仅识别格式，不保证解码。模型名允许空格、命名空间斜线、版本号与括号，拒绝控制字符、路径穿越、URL、嵌入 IPv4 和私密字段。
- JWT `/api/v1/media-tools`、CLI OAuth `/api/v1/cli/v1/media-tools`：`GET /quota` 和 multipart `POST /remove-bg`（image）、`/inpaint`（image、mask）、`/face-restore`（image、weight 0–1，默认 0.75）、`/transcribe`（file、engine、language、word_timestamps）。`ttapi tools quota|remove-bg|inpaint|face-restore|transcribe` 同名；CLI 分别复用 AccountRead、ImageCreate、AudioTTS 权限，写操作不向只读授权开放。图片返回 PNG 与 `X-Media-Tools-*` 元数据；转写返回标准 data 和本次预占后的 quota。CLI 本地缓冲单文件保护上限 128 MiB，不改变服务端配额。
- `POST /v1/audio/transcriptions` 只允许有效 API Key 和已获准的模型（默认 `whisper-turbo-free`，另有 `sensevoice-free`），支持 json/text/srt/verbose_json。仅该 POST 跳过钱包与订阅，不绕过 Key 过期、额度、IP 或分组策略。无付费回退。禁止把上游地址、凭据、异常或原始响应头转给客户端。
- `MEDIA_TOOLS_ENABLED=false` 默认关闭；`MEDIA_TOOLS_BASE_URL` 仅指向可信服务，`MEDIA_TOOLS_API_KEY_FILE` 优先于 `MEDIA_TOOLS_API_KEY`，禁止将密钥类配置加入发布透传列表。`MEDIA_TOOLS_REQUEST_TIMEOUT_SECONDS=120`、`MEDIA_TOOLS_MAX_CONCURRENT=1`、`MEDIA_TOOLS_MAX_QUEUE=6` 为单进程保护，多副本不能视为同一个信号量。`MEDIA_TOOLS_MAX_IMAGE_BYTES=16777216`（每个图片/蒙版）、`MEDIA_TOOLS_MAX_AUDIO_BYTES=26214400`。关闭开关即可停止新处理。
- `MEDIA_TOOLS_IMAGE_DAILY_LIMIT=20`（三种图片合计）、`MEDIA_TOOLS_STT_DAILY_LIMIT=10`，`MEDIA_TOOLS_PER_MINUTE_LIMIT=6` 跨工具共享。按用户在 Redis 原子预占 `media_tools:quota:{image|stt}:用户:YYYYMMDD` 和 `media_tools:rl:min:用户:Unix分钟`，北京时间零点重置，日键额外保留一小时，分钟键 90 秒。先验参再排队，满队列不预占；上游传输失败、5xx 退原日键，不退分钟计数。Redis 故障拒绝，只有未注入 Redis 的本地环境用进程内计数。

### 4h. 灵感与实测库（`/library`）契约

- 频道切换使用 `features/library/listCache.ts` 会话内存缓存，按用户、频道、筛选、排序和每页条数分区，最多 40 条，45 秒后静默重验，180 秒失效。追加页合并去重，首屏重验未变时保留已加载页。用户独立的 `meta` 同样保存 180 秒，返回页面时后台刷新。不缓存 AI 推荐结果。
- `mediaCache.ts` 只记住最近 800 个成功加载的直链地址，共享最多 120 个按用户和路径分区的鉴权静态图 ObjectURL。账号变化、登出和跨标签页会话失效都清空列表和图片缓存，驱逐和清空时回收图片，视频随组件分离回收。仅本地 `LibraryHandler.Media` 的 jpg、jpeg、png、webp、avif、gif、mp4、webm、m4a、mp3 可用 `private, max-age=300` 且按 Authorization 区分，其他文件仍为 `private, no-store`，全部保留 sandbox 与 nosniff。

- 强制登录门禁与公开预览白名单：Web 路由 `/library/:tab(skills|ads|aso|playbooks|directions)?`（`meta.requiresAuth: true`）与后端 `GET /api/v1/library/{meta,items,items/:id}`、`POST /api/v1/library/recommend`（每用户 12 次/分钟滑动窗口、8 KiB 请求体上限）均要求用户 JWT；CLI 路由 `GET /api/v1/cli/v1/library/{meta,items,items/:id}` 仅要求 `useraccess.AccountRead` 只读权限，绝不触发计费/钱包写操作。公开首页展示通过 `GET /api/v1/library/preview`（IP 限流 + `public, max-age=120, stale-while-revalidate=600` + 启动异步预热与 SWR 快照无阻塞刷新）每频道最多返回 4 张严格白名单预览卡（仅公开 CDN 缩略图与精简摘要，严禁暴露 `handoff`、安装命令、完整报告或本地受保护媒体路径）；并配套同源无广告词白名单缩略图缓存端点 `GET /api/v1/library/showcase-thumb/:token`（确定性 16 位 hex token、上限 64 条、单图 512 KiB、仅放行 `image/*`、禁止跟随重定向、`immutable` 缓存），为每张公开预览卡下发 `safe_thumb_url` / `safe_thumb_urls` 以规避 `/ads/` 路径被浏览器广告拦截器误杀并加速首屏展示。
- 零硬编码存储域名：`LIBRARY_ENABLED=false` 默认关闭；通过 `LIBRARY_CATALOG_BASE_URL`、`LIBRARY_MEDIA_BASE_URL`、`LIBRARY_LOCAL_DIR`、`LIBRARY_CACHE_TTL_SECONDS`（默认 300）、`LIBRARY_HTTP_TIMEOUT_SEC`（默认 15）及可选 AI 重排项 `LIBRARY_RECOMMEND_API_URL` / `LIBRARY_RECOMMEND_API_KEY`（`json:"-"`，不入日志/透传）/ `LIBRARY_RECOMMEND_MODEL` 注入。严禁在源码、默认值或测试中硬编码生产 R2 域名或桶名（受 `TestArchitectureGuardNoHardcodedProdStorageHosts` 守卫）。生产蓝绿发布通过 `SUB2API_RELEASE_PASSTHROUGH_ENV_KEYS` 放行 `LIBRARY_*` 非敏感命名空间，但明确禁止透传 `LIBRARY_LOCAL_DIR` 或任何密钥变量。仅本地目录模式暴露鉴权只读媒体预览 `/api/v1/library/media/*filepath`（严格防路径穿越与符号链接逃逸，响应附加 `Content-Security-Policy: sandbox`）。
- 请求、搜索、推荐与缓存边界：规范 ID 严格匹配 `^(skill|ad|aso|guide|dir):[A-Za-z0-9._-]{1,128}$`；`/meta` 返回各频道 `facets`、`facet_counts`（12 类分面计数，按计数降序 + 字典序）及用户只读 `ai_search` 状态（`MetaWithDirector` 浅拷贝不污染缓存、不触发扣费）；`/items` 支持跨字段中英文多词 AND 搜索（标点/空格分词）与筛选/排序参数（`category`、`badge`、`verdict`、`tier`、`kind`、`style_tier`、`platform`、`track`、`tone`、`fit_tag`、`grade`、`domain_tag`、`has_video`、`q`、`sort=stars|plays|days|rev|dl|rat|video_first`），排序仅操作私有拷贝切片、严禁污染缓存原序；`POST /api/v1/library/recommend` 支持全部 10 个结构化筛选参数并在评分/召回前先过滤候选集（筛选子集 0 命中时直接返回空结果与提示，绝不查钱包、不调 AI、零扣费），默认 `use_ai=false` 走免费本地匹配，仅在用户显式传 `use_ai=true` 时经 `RecommendWithDirector` 复用 AI 导演 `canvas_director_wallet` 专用内部 API-Key 账号池（优先 `gpt-6-luna → gpt-6.1-terra → luna/terra → mini → sol → 默认模型`，永久余额单账本扣费、不允许多渠道重复扣费重试、余额不足或上游失败自动返回 HTTP 200 免费匹配与脱敏中文提示）；目录单响应上限 16 MiB、Markdown 正文上限 1 MiB；缓存击穿由 singleflight 防护；错误响应不泄露上游诊断信息。
- CLI 安全执行边界：`ttapi library install` 默认仅放行白名单 `^npx skills(?:@latest)? add <owner>/<repo>(?: --skill <name>)?$`，通过 `exec.CommandContext("npx", argv...)` 无 shell 参数数组执行，其余命令严格拒绝并引导 `--zero-prompt`；`ttapi library fetch` 仅允许下载与 `media_base_url` 同源的公开 HTTPS 媒体，拒绝重定向、路径穿越和携带 OAuth 凭据，默认跳过视频且不覆盖已有文件。
- 前端体验、转化入口与工作台直灌：`LibraryView.vue` 采用 `1320px` 居中画廊布局，分离一级频道下划线导航与二级吸顶玻璃控制坞（频道分类计数、多维筛选浮层、排序、云端收藏与合集抽屉 `LibraryCollectionsDrawer.vue`、社区 Skill 独立专区 `LibraryCommunitySection.vue`、以及搜索框内嵌 24px 细描边 `AI` 微胶囊：首次开启弹出居中永久余额确认框且不暴露底层模型名，未按回车前保持零额外占位，回车后自动携带全部生效筛选参数与硬约束并在主画廊区域直接用原生大卡片呈现匹配结果，顶部仅留单行摘要与「返回全部 / 重置」控制），使用 `IntersectionObserver` 自动无限加载、请求序号防并发竞态，由 `LibraryLiveTile.vue` 统一调度视口内动态 MP4 循环预览；全站入口覆盖精简版公开首页真卡橱窗 `HomeLibraryShowcase.vue`（去计数与解锁噪音、3 频道可切、未登录点击安静路由 `/login?redirect=/library/...`）、顶栏一级「灵感库 NEW」、仪表盘实时动图橱窗 `DashboardLibraryShowcase.vue`（`LIBRARY_ENABLED=false` 自动隐藏，并与焕新后的 `cli-showcase/` 编辑风工坊海报视觉统一）及生图/视频/画布页头「找灵感」按钮；点击「送入工作台」写入一次性 `sessionStorage['ttapi:library-handoff:v1']` 并自动预填生图/视频左侧空输入框（不自动扣费、不覆盖已有草稿），同时由 `LibraryHandoffBanner` 提供一键重新填入与参考图链接复制。
- 官方卡包选型、避坑劝退与对比看板（2026-12-29 模块 B / CLI v2.3.3）：`LibraryService` 读取并缓存 `catalog_skills_excluded.json`（缺失时降级为空切片，不阻塞目录），新增 `GET /api/v1/library/items/batch`（上限 12 条，支持 `?pick=id1,id2,...` 对比看板 `LibraryCompareBoard.vue`）、`GET /api/v1/library/excluded`（官方踩坑排除清单）及 CLI 端同路径接口 + `POST /api/v1/cli/v1/library/recommend`（免费本地匹配仅需 `account:read`；`use_ai=true` 付费精排需 `canvas:director`，缺失时保持 404 契约）；`ListItems` 与 `RecommendWithReranker` 融合官方卡包字段（`card_tier`/`stack`/`flags`/`keywords`/`card_summary`/`card_best_for`/`card_avoid`），兼容生产 CDN 中文风险标记（`需自备 API`、`需付费生成素材`、`image-gen-api`、`需本地 Blender/GPU`、`限 macOS`、`web-any`），在本地 IDF 召回和付费 AI 精排中执行硬约束淘汰，并自动输出 `excluded_warnings`（附替代条目）、`applied_constraints` 与 `compare_url`。CLI 同步升级至 `2.3.3`（新增 `ttapi library recommend` / `excluded` 与双端 `library.md`）。
- 云端收藏合集与社区 Skill 审核托管（2026-12-29 模块 C）：前向迁移 `backend/migrations/fork_202612291430_library_community_and_collections.sql` 新增 5 张独立表（`library_user_favorites`、`library_collections`、`library_collection_items`、`library_community_skills`、`library_community_skill_files`）；`favorites.ts` 升级为 PostgreSQL 云同步并支持旧 `localStorage` 一键迁移（单用户上限 300 条）；合集支持私密/仅链接/公开只读分享页 `/library/collections/:code`（`PanelRateLimiter.PublicIP()` 限流）、一键克隆与 `?pick=` 对比。社区 Skill 严格与官方 `skill:` 隔离，仅允许 `cskill:gh-<10位>`（社区推荐 · GitHub · 非官方实测，每用户最多 10 个）与 `cskill:orig-<10位>`（用户原创 · TTAPI 托管，每用户最多 5 个、含正文与最多 10 个白名单附件合计 ≤ 5 MiB，DB `BYTEA` 约束 + 魔数校验 + 沙箱 CSP 响应头）；默认 `pending_review` 经管理后台 `/admin/library-community`（乐观锁 `revision`）审核通过后公开，本人可通过私密预览链接 `/library/community/preview/:token` 提前预览，已通过条目被修改或变更附件自动回退待审。GitHub 投稿采用双库强去重：规范化 `canonical_repo` + `canonical_skill_key` 并按严格白名单构造 `npx skills add` 命令，提交前同时校验官方实测库、官方排除清单（返回 `source: "official_excluded"` 与劝退建议）及 PG 部分唯一索引 `uq_library_community_skills_active_github_repo`。

### 4i. 视频拆解与爆款复刻（Video Breakdown & Viral Clone）

- 2026-12-28 本地整合：Web / CLI 原片流式写入 0600 临时文件并计算 SHA-256，上传和排队共用每进程 512 MiB 实际字节预算。单文件超限返回 413，盘预算不足返回 503。幂等复用、拒收、失败及预处理结束均释放文件和配额。仅预处理明确返回 429 时重开文件，最多退避重试三次（1、2、4 秒加抖动），共用 3 分钟截止时间。

- JWT `/api/v1/video-breakdown` 与 CLI OAuth `/api/v1/cli/v1/video-breakdown` 共用处理器。`GET /capabilities` 返回 `models[]` 与顶层限制；`POST /quote` 接收 `duration_seconds,model`，统一复用按秒线性扣费口径 `breakdownChargeCredits` 返回 `estimated_credits_min/max`（4 位小数精度，收费档不足 1 分钟按实际时长折算且最低 0.01 点起，单一费率单值对齐）`,estimated_seconds,adapter_tier,resolved_provider_id,daily_remaining,charged:false`。`GET /jobs` 仅返回本人最近 50 条 `items` 摘要（含 `title,thumbnail_b64,shot_count,source_meta`），`GET /jobs/:id`、`GET /jobs/:id/markdown` 同样限本人（以上 CLI 需 AccountRead）。他人或过期任务统一 404。
- `POST /jobs`（VideoCreate）仅 multipart `file`，可选 `model=auto`、`detector=histogram|content`、`transcribe`、`idempotency_key`（也支持同值请求头）。只接受 MP4/MOV/WebM 魔数，不收 URL。收费模型（`estimated_credits_per_min > 0`）强制走单账本永久余额计费（fail-closed：未接线 `UserRepository`/`UsageBillingRepository` 拒绝放行）：入口按 10 秒起步价预检余额不足返回 `402 insufficient_balance`，预处理产出拼图、320×180 `cover_thumb_b64` 与精确 `duration_ms` 后在调用上游模型前再次按真实时长核验余额（不足立即中止，0 上游消耗），分析成功后按实际成功供应商单价通过 `UsageBillingRepository.Apply`（`DisallowBonusBalance: true`, `RequestID: "video_breakdown:"+job_id`）原子扣减永久余额、失效 `BillingCacheService` 缓存并写入 `charged`/`charged_credits`；失败或扣费异常不吐结果且 0 扣费。先预处理，再按需复用 MediaTools SenseVoice 及其独立配额，最后分析（模型同步产出 10–18 字 `global_profile.title` 回填任务标题）。`video_breakdown.v1` 的毫秒时间轴必须逐镜匹配 Worker；`video_md,timeline_md,shot_markdowns,contact_sheet_b64` 仅详情携带，Markdown 接口不传拼图。不要重放状态不明的提交。
- `VIDEO_BREAKDOWN_` 前缀：`ENABLED=false` 默认关闭，`PREPROCESS_URL` 指向可信 Worker 根地址，`PREPROCESS_API_KEY_FILE` 优先于 `PREPROCESS_API_KEY`。`PROVIDERS_FILE` 优先于 `PROVIDERS_JSON`，内容为 JSON 数组，逐项配置 `id,label,enabled,driver,adapter_tier,account_id,model,base_url,api_key_file|api_key_env,auth_mode,priority,fallback_to,supports_audio,media_resolution(low|medium|high),max_duration_seconds,timeout_seconds,estimated_credits_per_min,tags,notes`。支持 `account_id` 运行时从数据库激活 `accounts` 直连读取 `api_key`、`base_url` 与 `model_mapping`（无需重复落盘明文密钥或额外建 Vault 条目），静态密钥文件优先于指定环境变量再优先于内联值，禁止将含密钥的配置、地址或原始异常回显或加入部署透传。`local_mlx` 默认同 Worker，独立地址须另配授权；`gemini_native` 根地址自动拼 `/v1beta/models/...:generateContent`（配置 `media_resolution` 时透传 `MEDIA_RESOLUTION_*`），官方默认 x-goog-api-key，其余默认 bearer。两者用 `native_av`。`openai_compat` 的 URL 需包含版本前缀，拼 `/chat/completions`，选 `native_video_frames`（最多 24 帧）或 `contact_sheet`（1 张）。`auto` 按可用时长、priority 升序选首项；仅 429、5xx、超时与账号不可用按显式 `fallback_to` 依序去重降级，授权需覆盖所有潜在接收方。禁跟随重定向。
- 同前缀默认 `MAX_VIDEO_BYTES=104857600`、`MAX_DURATION_SECONDS=180`、`MAX_CONCURRENT=2`、`MAX_QUEUE=8`（进程内）、`USE_MEDIA_TOOLS_ASR=true`、`DAILY_LIMIT=0`（默认不限每日次数，仍支持配置正数上限按北京时间零点重置）、`PER_MINUTE_LIMIT=4`、`JOB_TTL_MINUTES=43200`（30 天留存，与单次后台任务 30 分钟执行超时上限解耦）。`video_breakdown:` Redis 键按用户隔离，原子预占、失败只退日额度（仅启用日上限时）；无 Redis 客户端时才走进程内存，Redis 故障不绕过配额。队列不持久化；滚动更新前排空任务。CLI 本地上传上限 128 MiB；`analyze --dry-run` 不上传，`--out` 隐含等待。
- `POST /jobs/:id/clone-plan`（CanvasDirector）按 `faithful|organic|paid` 与当前用户可见视频目录给出参考建议，不生成、不提交扣费。`POST /jobs/:id/to-canvas`（CanvasWrite）要求画布开关开启；可选 `board_id,title,clone_plan` 或 `shots`。复用 graph_version=4 分镜编译器，按每组最多 8 镜分组，一次 Create 或带 revision 的 Save。时长、画幅与首帧、视频指令写入草稿 prompt，旁白独立；不绑定未经校验的媒体。仍受画布 160 节点、512 KiB、提示词 4000 字、旁白 600 字等限制。

### 4j. 前端持久布局与导航

`frontend/src/App.vue` 按 `composables/useAppShellHost.ts` 选择布局。已登录的显式认证路由与内嵌模型广场复用 `components/layout/PersistentAppShell.vue`。公开页、独立授权及支付页、团队加入页和桌面控制台自行管理布局。视图保留原有 `AppLayout`，有宿主时仅同步 `compact` 并渲染插槽。用户壳层在 `html[data-active-shell='user']` 统一锁定 `scrollbar-gutter: stable` 与同色底色以消除跨工作台切换时的顶栏水平抖动；路由切换采用同帧挂载轻入场、跨路径瞬时滚动复位（`behavior: 'instant'`）、核心工作台路由互预加载，以及按 `owner + studioSessionGeneration()` 隔离的 SWR 列表会话缓存。首页、聚合工作台、顶部导航下拉与 CLI 引导页通过 `features/model-catalog/flagships.ts` 消费 `GET /api/v1/catalog` 自动解析各家族最新在线旗舰版本与实时起步价（受 `model_plaza_enabled`、`model_plaza_require_auth`、`backend_mode` 与 `skipAuthReplay` 门禁保护，并由 `flagships.spec.ts` 静态守卫防止硬编码旧版本号回潮）。

### 4k. 公开画廊（`/gallery`）

- `/api/v1/gallery` 的公开列表、详情、媒体、浏览（`POST /items/:public_id/view`）、下载与复刻计数使用 PublicIP 限流与可选 JWT，浏览/下载/复刻均按同用户或同 IP + 同作品实施 10 分钟内存冷却防刷；排序提供 `recommended`（默认推荐：`(12 + view*1 + like*6 + download*10 + remix*16 + featured*36 + official*18) / (age_days + 2)^1.15`）、`popular`（最热：`view*1 + like*6 + download*10 + remix*16`）与 `latest`（最新），相关字段由迁移 `fork_202701010150_gallery_engagement_metrics.sql` 新增。游客只能看到已发布作品。首次加载补齐 14 个官方案例，保留同一 public_id 的已有记录。用户登录后可查发布资格和本人作品，发布、撤回、点赞或举报。管理员通过 `/api/v1/admin/gallery` 管理作品状态与发布封禁。用户和管理员路由的请求体上限为 16 KiB。
- CLI 在 `/api/v1/cli/v1/gallery` 下用 AccountRead 读取列表，用 CanvasWrite 发布和撤回，写请求体上限为 16 KiB。发布前须确认用户同意公开，默认公开提示词，`--hide-prompt` 可隐藏。首次接受当前版本准则后才能发布。不同用户的举报数达到阈值后自动隐藏作品。
- 仅发布本人已生成的 `video_job`、`image_job`、`canvas_export` 和可追溯生成来源的个人 `digital_asset`。批量图片支持 `<batch_id>:<custom_id>:<index>` 精确选图，序号从 0 开始。撤回和下架只清理社区副本，保留私有原片与官方素材。
- `GALLERY_ENABLED` 默认开启，准则版本为 `v1`，举报阈值为 3，水印模式为 `dynamic_dual`。默认公开地址为 `https://gallery-cdn.ttapi.cloud`，独立 R2 桶为 `ttapi-gallery`。通过运行环境配置 R2 账户或端点及访问凭据，两项凭据均禁止输出到 JSON。单机开发完全不配置 R2 时使用本机用户缓存目录下的 `ttapi/gallery`。配置不全或转码失败时拒绝发布。
- 内部冷启动种子点赞通过 `gallery_items.seed_like_count` 与 `gallery_bot_like_events`（迁移 `fork_202612301630_gallery_seed_likes.sql`）同真实用户表 `gallery_likes` 完全隔离，公开接口不泄露种子计数；细粒度密钥权限 `gallery.auto_like` 仅放行 `/api/v1/admin/gallery/auto-like/{candidates,summary}` 与 `/api/v1/admin/gallery/items/:public_id/seed-like`（POST 幂等增量 `delta ∈ [1,3]`，DELETE 单品回滚清零），服务端强制执行 `GALLERY_SEED_LIKE_ENABLED`（默认 `true`）、`GALLERY_SEED_LIKE_DAILY_CAP`（默认 `120`，按北京时间日切）与 `GALLERY_SEED_LIKE_PER_ITEM_CAP`（默认 `45`）三道熔断。
- 复用 `gateway.canvas_export` 的渲染配置。远端 `POST /gallery?kind=video|image` 用 HMAC 校验时间、媒体类型和内容摘要，只传媒体字节。视频主水印固定，副水印每 5 秒换位，图片只加主水印；视频封面限制在 `720×960`（WebP 质量 75），R2 上传带 `Cache-Control: public, max-age=31536000, immutable`。发布接口改为秒级落库 `status='processing'` 并由 `GalleryPublishWorker`（经 `AppLifecycle` 优雅停机）按 `FOR UPDATE SKIP LOCKED` 异步压制、自动分类题材标签（11 个官方白名单，宁缺毋滥）并指数退避重试（最多 5 次，永久失败或超限转 `failed`）；公开链路禁止返回私有原片、对象键或预签名 URL。

## 三、「改什么必须同步检查什么」防踩坑联动矩阵

每次准备改代码、加新功能或做发布前，按改动类型对照下表逐项核对，避免撞上隐藏限制：

| 你正在做的改动 | 必须同步检查的联动点 / 隐藏限制 | 典型踩坑后果 |
| --- | --- | --- |
| 前端路由与顶栏 | 新增独立认证页面时核对 `shouldUsePersistentAppShell`。工坊分组与 `tab.children` 须同步，预加载只加载组件与语言包。 | 双层导航、提醒计数遗漏或预加载触发业务逻辑 |
| 管理端用量列表与索引 | `GET /api/v1/admin/usage` 的游标必须匹配降序键。ID 排序只传正数 `before_id`，时间排序还须传 RFC3339 或 RFC3339Nano 的 `before_created_at`。游标与 `page > 1`、升序或其他排序互斥。Gateway 迁移后须立即以同镜像发布 Worker，见[索引恢复手册](USAGE_LOGS_INDEX_TRIM_20261228.md)。 | 同一时间戳跨页漏行，或 Worker 在迁移集校验时拒绝启动。 |
| Gateway / Worker 池预算 | 蓝绿、Worker 和 `sub2api-pool-contract.sh` 通过安装器一起更新。六个受管键直接配置，禁止进入 passthrough 或外部依赖文件。生产严禁手改 `/etc/sub2api-candidate-app.env`。核对所有存活槽的实际值和每分钟 DBStats。 | Worker 误继承大池、复用过期候选或叠加排空槽耗尽共享 PG 连接。 |
| 上海批图与视频归档 | **先编译部署并验证上海 `image-delivery`，再蓝绿发布东京 Core 并同步发布 Worker**。仅 Gateway 的 `BatchImageWorkerRuntime` 在共享工作门控下认领清理。视频租约持有者先落尝试键，再查 HEAD 和魔数。 | 旧版 404/405 被误认成删除成功、抢删在途图或重复拉取成片。 |
| 团队充值退款 | 按 `team_payment_orders` 确认主体。预占按订单、团队、用户、资金来源顺序加锁，按余额扣除业务冻结、有效订阅钱包预留和 Redis 在途，净额最低为零并限制可退本金。已经移出余额的退款冻结不再扣减。Redis 读取失败拒绝自动退款。 | 毛余额超退或重复扣除退款预占。 |
| 个人、团队冻结及管理端处置（P1-07） | 业务行 → 团队 hold（如有）→ users → wallet_hold_components。个人按每笔冻结先消耗实付、按原构成退差，超额从可用实付优先扣。批图赠金只作快照，过期和撤销仍归赠金桶。团队业务冻结属于毛余额，始终不携带实付。 | 显式写入须在同一条 UPDATE 递增 wallet_component_version，即使实付变化为零也不能回落到旧触发器推算。禁止事务级显式标志。 |
| 跨媒体数据库暂存 | 图片检查点、CC 交付字节和可选重试输入共用 1 GiB 逻辑字节上限。事务锁后重新统计，再写入并提交。图片保留私有暂存，CC 归档按 `db_capacity_exceeded` 重试，重试输入装不下仍保存回执。 | 并发写穿容量或丢失付费回执。 |
| 免费工具新增入口、格式或模型 | 联查 `safeModel`、`mediaExtension`、multipart 参数、三入口共享额度、Web 菜单和 CLI 展示。 | 上游成功但被模型名过滤，或显示与实际剩余次数不一致。 |
| **灵感与实测库（`/library`）频道、字段或存储配置** | ① 核对后端 `service/library.go`、`frontend/src/api/library.ts`、`features/library/formatters.ts` 与 CLI `commands/library.go` 四端契约一致；② 严禁在业务代码中硬编码 R2 生产桶名或域名；③ 改 CLI 同步过 `check-version-bump.sh` 与 `cli_skill_sync_test.go`；④ 线上启用时需确认 `LIBRARY_*` 非敏感变量已随发布配置正确注入容器（不混用已备案国内域名） | 卡片指标空显示、架构守卫阻断、CLI 路由失配或线上配置未透传导致页面显示“尚未开启” |
| **团队扣费或新增媒体结算入口** | 核对冻结捕获、即时直扣、人工确认及网关专用归因；联查成员预算、钱包流水、总览 Top 5、报表和 CSV。新增 `ref_type` 要核对计费模式、任务元数据、去重键及历史投影范围。 | 只记账不归因会漏统；网关重复投影会双算。 |
| 数字人活动 / 算力 | CLI 与 Web 首次认领、终态、补偿、筛选及 UTC 小时统计使用 `digital_human=7`；蓝绿兼容旧视频 2。只有管理员详情可以单次 GET Colab status，列表只读库；用户不查调度表且剥离整个 `digital_human_dispatch`。 | 混算视频、重复记账、列表触发 N 次探测或向用户泄露渠道与机器 |
| **CLI OAuth 刷新** | 先上 `fork_202612241930_cli_oauth_refresh_recovery.sql` 和 Core，再分发 CLI 2.2.8。Metadata 声明 `refresh_recovery_supported`；`refresh_attempt_id` 仅刷新表单可传（16–128 位 ASCII 字母、数字、点、下划线、短横线）。Access 12 小时，提前 5 分钟刷新；成功刷新续 30 天，不超过授权创建后 180 天。 | 旧 Core 不识别恢复，重试会触发整族吊销；普通 API 请求只更新使用时间，不续期。 |
| **1. 新增视频 / 数字人 / 生图模型或新家族** | ① `backend/internal/service/cc_video_registry.go`（`validCCFamilyV1`、`cc_happywan_v1` 协议适配器、Capability v5 门禁：`happywan` 家族需全实例具备 v5 能力）& `cc_video_catalog.go`（结构化单位校验与异常证据隔离）<br>② `backend/internal/service/video_studio_unified_group.go`（`VideoStudioUnknownVideoPattern`）& `backend/internal/service/{video_studio.go,cc_video_registry.go,cc_video_request.go}`（参考图上限家族隔离：HappyWan 50 图、Seedance 维持 30 图，且 HappyWan 仅允许固定源站 `https://api.meaicc.com`）<br>③ PostgreSQL 函数 `video_studio_directory_card` 及表级 `CHECK (model IN ...)` 约束（已注册模型走注册表分支，但未注册模型通配仍待统一）<br>④ `backend/internal/server/routes/gateway.go` 与 `handler/video_studio.go` 的车道分发 `switch`<br>⑤ `cli/internal/commands/{video_catalog,video_media}.go` 硬编码模型兜底表<br>⑥ `services/model-dispatch-center/internal/plugins/videocc/` 家族策略、GPT 自愈护栏（仅可收缩能力/生成 L2 提案，严禁绕过原始 L3 屏障、禁止直接改价或越权托管未破地板/无明确时长变化证据的人工价卡） | 价格目录返回 NULL 导致模型不可见、Unified Group 整组失效、DB 插入报 `23514`、旧节点拒认 Capability v5、参考图限额串扰、或采购异常被旧快照掩盖导致亏损 |
| **2. 新增对象存储 / COS 媒体目录或 MIME** | ① 新对象 key 必须统一放在 `cfg.BatchImage.DeliveryCOSPrefix`（`sub2-batch-image/prod/`）之下（CDN 签名器与上海中继按此根前缀隔离）<br>② 上海中继二级子目录与 MIME 静态白名单已于 `075cddb7d4` 移除，**单对象体积上限 `MaxObjectBytes = 300_000_000` 字节**（`shanghaidelivery/protocol.go`），与数字人中转 PUT 对齐<br>③ 核对 `media_cloud.go` 配额统计与 300MB 归档上限是否覆盖新目录/新车道<br>④ 核对上传报错是否单独映射为 `503`（严禁复用 `422 video_input_unavailable` 吞掉底层错误） | 大文件静默跨海直传 COS 触发超时、配额漏计、或报错被覆写成“仅支持纯文本生成” |
| **3. 新增环境变量、配置文件项或 Vault 卷挂载** | ① **蓝绿脚本受管变量与宿主机脚本同步**：`deploy/sub2api-blue-green-release.sh` 支持 `SUB2API_RELEASE_PASSTHROUGH_ENV_KEYS`（非敏感业务变量）与受管凭据白名单（含 `DIGITAL_HUMAN_{COLAB_TOKEN,MODAL_TOKEN,RUNNINGHUB_API_KEY,PPIO_API_KEY,AI302_API_KEY,VIDU_API_KEY,HEYGEN_API_KEY}`，在 `resolve_release_overrides` 中统一计算全 7 个渠道凭据与 3 个东京中转键的规范期望集合并在容器复用前逐一核验覆盖键、继承 sibling 键与 `SUB2API_DIGITAL_HUMAN_REVOKE_KEYS` 撤销键，拒绝 CR/LF 且历史回滚独立于正向覆盖/吊销）；**注意生产 workflow 执行的是宿主机 `/opt/sub2api/scripts/sub2api-blue-green-release.sh`**，修改蓝绿脚本必须同步安装到东京宿主机并核对 sha256<br>② **请求体限制保留**：蓝绿脚本按“发布值 > 源容器值 > 128MiB 下限”保留请求体限制<br>③ **挂载计数强校验**：`sub2api-blue-green-release.sh` 与 `sub2api-runtime-guard.sh` 共用 `deploy/sub2api-runtime-mount-contract.sh` 精确挂载契约<br>④ **Worker 节点**：`sub2api-worker-release.sh` 剥离 Gateway 专用 Vault 凭据，但**刻意保留 `DIGITAL_HUMAN_*`** 以支持 `StartDigitalHumanReconciler` 后台只读对账（RunningHub/Modal）<br>⑤ 检查东京生产 `/var/lib/docker/volumes/sub2api-candidate-data/_data/config.yaml` 是否显式写死了旧默认值 | 线上配置改了却不生效、宿主机运行旧版蓝绿脚本导致凭据丢失、继承键漂移被误复用、蓝绿切换/自愈被门禁拒止、或 Worker 启动缺少对账凭据 |
| 签到挑战与代理来源 | `deploy/aws-candidate/Caddyfile` 仅信任 Cloudflare [IPv4](https://www.cloudflare.com/ips-v4) 和 [IPv6](https://www.cloudflare.com/ips-v6) 网段的 `CF-Connecting-IP`，严格解析后以 `{client_ip}` 重写 XFF，删除原始来源头。网段变更同步 `deploy/tests/test_internal_caddy_isolation.py`，8079 继续按 `remote_ip` 隔离。 | 代理出口轮换会导致挑战 IP 不一致，扩大信任范围会允许伪造来源。 |
| **4. 新增对外网关路由、CLI 接口或修改 Caddy** | ① `deploy/aws-candidate/Caddyfile` 冻结（默认 `deploy_caddy=false`），图片路由由 `deploy/verify_image_route_contract.py` 检查。两组 API 域名仅 `PUT /api/v1/digital-human/upload/*` 允许 `300MB`（`300000000` 字节），其他请求仍限 `128MiB`（`134217728` 字节），详见 M-01<br>② `backend/internal/server/routes/cli.go` 与 `cli/` 命令请求路径需逐条对齐（如 `/video/models`）<br>③ 确认大文件上传路径不要走 `gateway.go:44-50` 的纯文本小上限 | 公网 404/413、或发布 Caddy 校验失败 |
| **5. 修改跨节点微服务或共享协议** | ① **`services/sub2-ext/`**：硅谷独立部署（必须用 `git archive`，严禁 macOS `tar`）；先升硅谷再发东京 Core；模型白名单勿与 Core 漂移<br>② **`backend/internal/canvasrender/` & `cmd/media-render/`**：改协议需同步重建硅谷 `sub2-media-render`<br>③ **`backend/internal/pkg/shanghaidelivery/` & `cmd/image-delivery/`**：**必须同步编译升级上海节点 `/opt/sub2api-image-delivery/image-delivery`**，再发东京 Core<br>④ **`services/model-dispatch-center/`**：先升东京 Core 全实例注册表能力，再升独立调度中心 | 两端协议错位导致静默回退、跨海超时或 400/502 |
| **6. 修改 `cli/`、数据库迁移或 Ent/Wire** | ① **CLI 必升门禁**：改 `cli/{cmd,internal,skills,go.mod}` 必须同步递增 `cli/VERSION`、`cli/internal/commands/root.go`、`backend/internal/handler/cli_release.go` 并过 `bash cli/check-version-bump.sh`<br>② **Fork 迁移命名**：必须 `backend/migrations/fork_YYYYMMDDHHMM_*.sql`，严禁改历史迁移，跑 `scripts/fork/check_fork_migrations.py`<br>③ **Ent/Wire**：严禁手改 `ent/` 生成文件，必须跑 `make regen-check`<br>④ **发布分支铁律**：仅 `main -> fork/main` 上生产，推送前跑 `bash scripts/fork/pre-push-fast-check.sh` | CI 门禁失败、CLI 同版本覆盖无法触发升级、或数据库迁移 checksum 冲突 |
| **7. 新增/切换前端 Web 域名、品牌域名或变更统一支付接入** | ① **统一支付权威白名单**：先在统一支付服务库 `totools-pay-live` 的 `payment.allowed_return_urls` 为对应 `app_id`（生产 `app.sub2.live`）新增 `status='ACTIVE'` 的精确 `https://<domain>/payment/result`（中央下单实时查库，无需重启支付容器）<br>② **Core 绑定同步与热生效**：同步 `sub2api-db` 中的 `payment_unified_public_binding_v1`（及匹配的 `payment_unified_public_binding_revision_v1` 原子 CAS，推荐在管理端「绑定与配置同步」触发同步）；**2027-01 精简加固（本地待发布）起，单活动槽提交成功后已自动从 DB 原子热生效（含多回跳域名与 1–5 把验签公钥，免重启）**，蓝绿双槽由状态查询 / 未知 key 限频 DB 刷新 / readiness 探针收敛；手工模式另可配 `UNIFIED_PAYMENT_ALLOWED_RETURN_URLS`（逗号分隔）；**切勿私改部署锚点 `UNIFIED_PAYMENT_RETURN_URL` 导致蓝绿脚本校验或旧槽回滚失败**<br>③ **全下单入口一致性**：核对个人充值/订阅/团队充值（`payment_order.go`）、重置卡（`payment_reset_card_dispatch.go`）、商城（`payment_shop.go`）与管理员实测（`payment_owner_test_order.go`）均通过同源校验 + `unifiedPayment.AllowsReturnURL` 精确白名单校验与统一 `RemoteReady` fail-closed 拦截（不可用时建单前返回 `503 UNIFIED_PAYMENT_UNAVAILABLE`，不静默切旧渠道）<br>④ **边缘、脚本与前端核验**：核对宿主机 Caddyfile 站点与 `www` 301 重定向、宿主机同步安装 `deploy/sub2api-unified-payment-contract.sh` 与新版发布/配置脚本、前端 `paymentFlow.ts` 拼装 `origin + /payment/result`，**上线后必须用新域名实测个人充值（微信+支付宝）与商城下单** | 新域名下微信/支付宝充值、订阅、团队充值、重置卡与商城下单 100% 报 `HTTP 400 INVALID_RETURN_URL`，或宿主机缺 `sub2api-unified-payment-contract.sh` / 蓝绿 readiness 门禁失败 |

---

## 四、全仓已知隐形限制与待治理暗雷台账（2026-12-24 全面审计）

**P1-07 逐笔冻结（Batch 6B，本地，未发布）**。前向迁移 `fork_202612281400_wallet_hold_components.sql` 默认关闭新增快照。所有蓝绿槽、Worker 和其他钱包写入进程均切换到新镜像且旧槽排空后，才可按[分支台账第四节](PROJECT_ARCHITECTURE_AND_BRANCHES.md#四业务模块归属与解耦进度台账)另行授权开启。关闭期间仍结清已有快照，团队和孤儿保护始终生效。

- 批图按 `batch_image:<batch>`、五张视频表按 `video:<table>:<id>`、数字人按 `digital_human:<id>`、画布 BGM 按 `bgm:<asset>` 定位个人账本。备用池命中为直扣。管理端视频和 BGM 采用业务行的规范 ID，批图与数字人继续由各自状态机处置。
- 历史冻结只分配超出退款预占实付与已跟踪冻结实付之和的部分，流水标记为 `legacy_hold_settle`。孤儿计算从冻结总额中扣除业务冻结与 `max(退款预占总额, 冻结实付 − 已跟踪冻结实付)`，释放不增加可用实付。
- 历史结算即使没有命中用户行也要清空事务内流水标记。已建表却缺少开关单例时返回配置错误。钱包版本仅随真实金额变化或显式标记递增。退款预占、捕获和释放必须在同一条 SQL 显式递增版本，防止纯赠金变动被按实付优先重算。
- 退款预占实付缺口转 `WALLET_FROZEN_PAID_DEFICIT`。个人冻结不足以覆盖已知现金、未知实付超出未跟踪现金或开关关闭时仍有未跟踪现金，转 `UNATTRIBUTED_FROZEN_HOLD_REVIEW`。比较容差为 0.00000001，团队继续按净可用余额复核。

- **P1-22（2026-12-28，本地）** 多图暂存先记意图。发布成功走原 DELETE，回退上传确认后才取消。取消遇 412 重读槽位一次，遇 404/405 告警并保留任务，遇忙锁或存储故障退避。上海按分片锁清理过期空槽、已发布旧槽和遗留写文件。未发布 Mini / 云图必须有精确 COS 证明，禁止按时间清图。详见[取消与回收](../../deploy/shanghai-image-delivery/README.md#image-slot-cancellation-and-local-recovery)。
  - 云端接管或 Mini 失败的空槽，目录超过 30 分钟未修改才回收。无票据空目录按 10 分钟计，普通票据从过期后算起 10 分钟。取消请求中 COS 证明不符返回 409，传输故障或 5xx 返回 503。批次锁忙或槽位无效时按租约和版本推迟一分钟重试。已在 COS 的条目仅在符合上海准入时补登记，写入失败告警并保留交付结果。
- **P2-05b（2026-12-28，本地）** 仅采纳当前任务已持久化且前缀合法的键，HEAD 200、12–300,000,000 字节、MP4 / QuickTime / WebM 类型、64 位小写十六进制摘要、前 12–512 字节容器匹配须同时成立。404 同键条件写入，脏对象在租约内换键，权限、上游或网络故障只重试。丢租约、核验失败及 Studio 并发保存均须保留稳定键。

- **✅ 2c / 4b 视频目录排序、推荐与缓存**。公开目录、分组广场、工作室及能力目录沿用 `video_model_ordering.go`，按家族、数字版本降序、同代主版优先排列。每份可用列表只推荐最新 Seedance 旗舰，暂不可用及下架公告不参与。数字人保持原顺序。调度中心 `videocc` 按版本和变体分配 `DisplayPriority`，禁止从旧模板减一。历史优先级只在展示时统一，`seedRegistryLegacyOrder` 和 capability-2 引导载荷哈希必须保持不变。媒体发布提交及注册表刷新同步失效两个广场缓存，`/api/v1/catalog` 另按注册表 ID、指针版本与失效次数隔离并发构建。视频选择器按短边 ≥ 2000 标注 4K。

- **免费工具（已修复）**：旧的模型名正则会吞掉 BiRefNet 的命名空间或拒绝 Whisper/SenseVoice 的展示名。保留 `TestMediaToolsModelNames` 正反例；模型名不得原样透传私有地址和令牌。
- **数字人计费与观测隔离（2026-12-25）**：`active_provider` 仅用于展示；观测不得将未受理的 Modal 尝试写入 `provider/native_id`。业务提交栅栏可在无回执时写入 `provider` 预留风险敞口，不代表已有受理回执。观测写入也不碰 `updated_at/next_poll_at`，避免续租或延误恢复；预估超时只提示，不能退款、重放或改状态。见[调度说明](../features/DIGITAL_HUMAN_DISPATCH.md)。
- **数字人运行信息边界**：同一跳后续空回执不能清掉已知 Worker 或冷启动标记，下一跳不继承。相同任务的不同活动记录独立保存调度快照和轨迹，详情探测不得改动其他记录。A1 即使同为 L4 也须区分 Modal 预装容器与 Colab 卡池，避免延误超时提示。

> 说明：凡**已彻底清理**的项标记为 `✅ 已清理`；凡**待后续排期重构/修复**的真暗雷按 `High / Medium / Low` 登记精确 `file:line`，供后续立项逐个拔除；凡属于**有意保留的安全护栏**则标注“保留为文档检查项”。

### 本地整合（2026-12-28，未发布）

- **统一支付精简加固（2027-01-01，已提交本地 `main`，未推送/未发布；旧参考分支 `sub2-payment-hardening-20261009` 保持不动）**：拆分为 `Configured` / `PublicReady` / `RemoteReady` 三态，Vault/绑定启动故障不再 `log.Fatalf` 拖垮 Gateway（私钥 5s–5m 指数退避单飞懒加载，并发 ≤3s），Webhook 调整为先验签后判 ±300s 窗口并将未知 `key_id`（限频 ≤1/min 仅重读 DB，零出站 HTTP）与验签后超窗改为 `503`（不写 inbox），`Gateway` 以 `atomic.Pointer` 热更新完整公共配置（含 H-08 多回跳域名与 1–5 把公钥），全下单入口 fail-closed 返回 `503 UNIFIED_PAYMENT_UNAVAILABLE` 且新退款预留前拦截、`NOT_SENT` 去重审计；新增直连回环无转发头 `GET /internal/unified-payment-readiness` 接入蓝绿/Router 发布门禁（正向 `enforce`、回滚/恢复 `warn`，不接入 `runtime-guard` 与 `worker`），部署脚本同步放开 1–5 把公钥单行轮换（依赖新增共享脚本 `deploy/sub2api-unified-payment-contract.sh`，已纳入 `deploy/install-autodeploy.sh`）；现有 `payment_visible_method_*_enabled` 继续不参与路由。详见 [统一支付接入文档](../UNIFIED_PAYMENT_INTEGRATION.md)。

- 生视频真实帧归 `VideoGallery` 管理，切换筛选仅释放组件引用。列表批量查询 Redis 长度上限为 600ms。未检出封面时仅沿用同一任务尚有效的已验证帧，禁止延长读取期限。仅更新时间不打断在途读取，刷新时保留旧帧，状态失效、到期、解码失败和封面接口返回 401/403/404/410 立即撤图，画廊卸载统一回收。视频私有封面接口仍为 `private, no-store`。

- 前端导航 Batch 1 维持灵感库频道共用 `Library` 实例，查询参数变化保留滚动位置，历史位置优先。筛选栏位于页头下方 8px，层级依次为筛选栏 20、页头 40、移动遮罩 44、侧栏 45、全屏弹窗 50 以上。

- **P1-11a 用量日志**。无游标时保留页码、精确计数和原有快速分页策略。管理端省略 `sort_by` 时沿用 `created_at DESC, id DESC`，单传 `before_id` 时选用 `id DESC`。显式 `sort_by=` 或 `sort_by=id` 只接受 ID，显式 `sort_by=created_at` 续查必须成对传参。非法组合返回 400。只在可续查且有下一页时返回末条记录的 `next_cursor`，沿用筛选和排序，续查省略页码或传 1。游标模式即使传 `exact_total=true` 也仅取 `LIMIT + 1`，跳过计数和偏移，`total` 表示游标之后的匹配数，有下一页时用 `total_is_lower_bound=true` 标记下界。用户端、统计和趋势接口不接收该游标。
- `fork_202612281330` 仅并发删除 [6 个指定索引](USAGE_LOGS_INDEX_TRIM_20261228.md)，保留 `idx_usage_logs_effective_upstream_model_created` 和 `idx_usage_logs_subscription_id`。校验器按命令前缀区分建索引与删索引，合并上游时须保留对名称含 `created` 的删除语句的回归覆盖。
- **P1-12 连接池预算**。2C/1.9G 共享 PG 的 `max_connections=100`，扣除超级用户保留的 3 条，普通连接上限 97。基线为 blue + green + worker = `24+24+8=56`。其余 41 条由 `codex_proxy_green`、维护和额外排空进程共享。旧槽可能保持原值，切换期按各进程实际上限相加。
  - 蓝绿受管键为 `DATABASE_MAX_OPEN_CONNS`、`DATABASE_MAX_IDLE_CONNS`、`DATABASE_CONN_MAX_LIFETIME_MINUTES`、`DATABASE_CONN_MAX_IDLE_TIME_MINUTES`、`REDIS_POOL_SIZE`、`REDIS_MIN_IDLE_CONNS`。Compose 依次为 `24/6/30/5/128/10`。前向发布优先取显式值，其次取源容器，双方缺失就省略。值漂移或重复拒绝复用。历史回退只用目标槽原值。
  - Worker 先过滤上述六键，再从 `SUB2API_WORKER_DATABASE_MAX_OPEN_CONNS`、`SUB2API_WORKER_DATABASE_MAX_IDLE_CONNS`、`SUB2API_WORKER_DATABASE_CONN_MAX_LIFETIME_MINUTES`、`SUB2API_WORKER_DATABASE_CONN_MAX_IDLE_TIME_MINUTES`、`SUB2API_WORKER_REDIS_POOL_SIZE`、`SUB2API_WORKER_REDIS_MIN_IDLE_CONNS` 取值，默认 `8/2/30/5/16/2`。启动前逐键验唯一值。PG/Redis 池大小下限 1，Gateway 上限 256/4096，Worker 上限 32/128。空闲数允许 0 且不超过各自容量，两项时间在 1–1440 分钟内且空闲时间不超过存活时间。
  - 保留 Go 内置默认值。初始化按 `process_mode` 记录实际池配置，Worker 的 PG 上限大于 16 或 all/gateway 大于 64 时告警。每 60 秒记录 `sql.DBStats` 占用、等待次数和时长的累计值及增量、空闲与寿命回收数。新增等待或占用达到 80% 升为 WARN。先查 `wait_count_delta`、`wait_duration_delta_ms` 与共享库余量，再按[发布手册](../../deploy/README.md#gateway-and-worker-connection-budgets)调参。
- 超分直接交付和旧索引均按完成顺序串行写 `final_image`，再按原顺序持写栅栏发布。恢复优先读已提交的检查点，冲突只认已落库的内容。
- Core 清理总预算 35 秒。入口排空后在生产者阶段等待 Live 观察器，子截止时间最多 10 秒，失败保留结算和基础设施栅栏。Worker 容器停止窗口 45 秒。
- OpenAI 网关未启用流式首输出期限时，响应头等待上限只约束收到响应头之前的阶段。客户端断开后仍可在排空预算内读取用量，响应体关闭即释放本次请求上下文。
- Ext 和 Core 按 MonitorV3 状态快照 JSON 字节数在 80% 告警，达到 512 KiB 即拒绝发布。CLI 2.3.1 使用可重建的流式 multipart 和有界轮询。
- Ext 商城 `Prepare` 在事务外检查交付、续卡就绪和买家卡片。事务内优先核对已有幂等记录，锁商品后复查版本、白名单、SKU 与历史卡归属证明。
- **4b Muse 网页续拍上传边界（40/60）**：Web Video Studio（`routes/video_studio.go`）与 Studio Agent（`routes/studio_agent.go`）的 `/jobs` 路由上限放宽至 `VideoStudioMuseBodyLimit = 60 MiB`，但 `PrepareVideoStudioSubmit` / `decodeStudioSubmissionMode` 仅对 `muse-video` 放行 `24–60 MiB`，所有非 Muse 模型超 `VideoStudioBodyLimit`（24 MiB）仍严格返回 `413`；`validateStudioReferenceForModel` 仅对 `muse-video` 的参考视频（MP4/WebM/QuickTime MOV）放宽至 `studioMuseVideoRefLimit = 40 MiB`，图片/音频/PDF 及其他模型仍严格 8 MiB；`studioReferenceKind` 与 `validateMuseOptions` 同步放行 `ResolveAssetReferenceMiddleware` 签发的 `asset://` 预签名视频用于 `video_mode: "edit" | "extend"`（拒绝客户端自填 URL）。`routes/cli.go` 经 `CLIPaidGate`（4×）与 `PrepareVideoStudioSubmit`（6×）叠加预算，保持 24 MiB 不动。前端 `video-studio/{api.ts,VideoMaterials.vue,VideoComposer.vue}` 同步对齐 40/60 限额、`.mov` 与切模型超限拦截。

### 已清理（2026-12-24）
- ✅ **上海中继二级子目录与窄 MIME 静态白名单**（提交 `075cddb7d4`）：已从 `backend/internal/pkg/shanghaidelivery/{protocol.go,fetch.go}` 移除 `allowedObjectSubprefixes` 与硬编码 MIME 枚举；`digital-human-staging/`、`digital-assets/` 及未来新目录/合法 MIME 全部自动走上海中继（上线需先更新上海节点 `image-delivery` 再发东京 Core）。
- **4c 数字人后端可靠性（本地，未发布）**：回执 API、工作台与用户活动提示不得透出内部渠道错误码；管理员保留原始枚举。受理后禁止跨渠道重放；仅无上传证据的明确失败可退费，单段超时 `handoff_poll` 每分钟续查，孤儿须以心跳和提交栅栏区分未派发与可能已付费。Modal 按持久化在途预留守门，账本不可用拒绝准入。分段只停新段，部分成功或不确定保留全单与暂存。
- **数字人 v2 契约**：仅 Modal 接收 `deadline_sec`，Colab 两种模式均禁止。Modal `output_uploaded:true` 优先于失败、丢失和过期判定；以本单私有暂存核验交付，未能归档则冻结并告警。新增阶段和错误码须同时核 `digital_human_failure.go` / `digital_human_http.go` 的脱敏白名单和分类，禁止透传原文。
- **活动日志漏事件纠偏**：open(1/4) 与 review(5) 分开扫描；复用 `idx_media_activity_failures` 有界轮扫近 30 天操作 1/2/4/7，权威业务表未结案不得改写。5→2/3 必须锁定前值，在同一事务按原创建小时冲销旧分类和状态的全部计数、金额、时长，再计入新桶。
- **4c 数字人模型 ID（2026-12-26）**：目录、广场、工作台与能力列表统一 `echo → pulse → aura → nova → aria`，展示顺序与默认推荐 `pulse` 分离。仅在模型字段精确匹配，禁止按子串识别或改变同名 TTS 音色。`CanonicalDigitalHumanModel` 兼容五个历史 `dh-*` 别名；分组授权、价卡和历史轮询双读，新 ID 优先，公开列表去重、新任务只写新 ID。`fork_202612260230` 扩展 CHECK 和 `video_studio_directory_card`，须同步 `videoStudioLegacySQL`、活动 2/7 补偿和原生长片结算围栏；不改历史任务与分组配置。详见 [数字人调度](../features/DIGITAL_HUMAN_DISPATCH.md)。
- **4c Aria（HeyGen）**：`aria` 仅单张正面人像 + 驱动音频，1080p、none，0.68 CNY/秒。标准账号真人视频底片会被拒，禁止发送；提交 422 明确无回执时按 BAD_REQUEST 退款，有回执仍先落库。C1/D1 均为 5–180 秒线性计费（阈值 180、倍率 1）；报价、参考金额、广场、用量计费统一走 `digitalHumanPricingParams`。`repository/digital_human_video_jobs.go` 的非分段 >60s 完成门仅放行 C1/D1，其他模型不得跳过合片。回执优先、对账只查不重放，余额预警独立。`DIGITAL_HUMAN_HEYGEN_*` 和联调前协议差异见[调度说明](../features/DIGITAL_HUMAN_DISPATCH.md)。
- **4c Nova（Vidu）**：`nova` 仅单张正面人像 + 驱动音频，540p / 720p / 默认 1080p 分别 0.24 / 0.36 / 0.48 CNY/秒，540p 映射 480p 计费档。新模型需同步工作台 legacy 目录、分组白名单、价卡函数和时长约束。受理先记回执；对账先查归档后只读 GET，ID 冲突、失败带成片或不确定提交均保留冻结，绝不重放。详见[调度与联调](../features/DIGITAL_HUMAN_DISPATCH.md)。
- **4c 上传边界**：仅 `PUT /api/v1/digital-human/upload/:ticket` 独立限长并用 HMAC 鉴权，跨实例防重复提交；不得记录票据、修改普通路由上限或开启 COS 全球加速。上海中继客户端总预算 300s（响应头 270s）。单段同桶 Copy + HEAD 必须保留 SigV4 的 `x-amz-*` 头；源缺失透传，其他复制失败仅回退私有 staging 流式校验，不因归档落库错误重传。合片本地一次归档，RunningHub 复用上海 fetch 开关。启用前另批边缘限额与日志验证；见[调度契约](../features/DIGITAL_HUMAN_DISPATCH.md)。
- ✅ **数字人素材上传吞错伪装 422**（提交 `075cddb7d4`）：`backend/internal/service/digital_human_video.go`、`handler/{digital_human_video,video_studio}.go` 已拆分“未配置 COS（422）”与“暂存上传失败/超时（记 `digital_human.input_stage_failed` 日志 + 可重试 503）”。
- ✅ **H-01 / H-04 / H-05 / H-07 / M-04 / M-05（视频通道、动态 COS 主机、错误处理与配额修补）**（提交 `f95e808ea0`）：
  - 补齐 `GET /api/v1/cli/v1/video/models`（返回动态视频/数字人模型限制，对齐 CLI `items` 协议）；
  - 移除 `batch_image_download.go`、`cmd/image-delivery/main.go` 硬编码生产桶名/上海端点/CDN 域名，改为按配置生成精确 HTTPS host allowlist；
  - 统一 `cc_video` 与数字人上传失败 503 + 脱敏日志 + 保留失败 receipt + 区分 409 归档中 / 410 对象永久缺失 / 503 读取故障，并仅透传受审本地错误文案；
  - Gateway 新增 `dh-*` 数字人路由，未知视频通道显式返回 400 `unsupported_video_lane`（不再静默回退 Muse）；
  - COS Vault secret 放宽允许额外 metadata 字段（仅严查必需 AK/SK）；`media_cloud.go` 保留仓库计算的 `UsedBytes`。
- ✅ **H-02 / H-03（蓝绿声明式透传、请求体下限保留、共享挂载契约与 Worker 剥离 Gateway Vault）**（提交 `4d87f803fe` + `2b51c16b62`）：
  - 新增 `SUB2API_RELEASE_PASSTHROUGH_ENV_KEYS` 声明式非敏感业务 env 透传（支持 `FEATURE_*`、`GATEWAY_*`、`SERVER_*`、`DIGITAL_HUMAN_*`、`VIDEO_STUDIO_*`、`CC_VIDEO_*`、`MEDIA_*`、`CANVAS_*`、`CLI_*`、`BATCH_IMAGE_*`、`BILLING_*` 等，严格拦截密钥/Token/Key/Socket/Vault 与受管变量）；
  - 三项请求体限制改为“发布值 > 源容器值 > 128 MiB 下限”（不强降级；独立 Caddy 模板发布器仍核验三项均为 134217728，数字人 PUT 不通过全局变量扩容）；
  - 蓝绿与 `runtime-guard` 共用 `deploy/sub2api-runtime-mount-contract.sh` 精确挂载契约；Worker 剥离 Gateway 专用 Vault env 并启动前拒绝回注。
- ✅ **H-08（统一支付多域名返回地址精确白名单、商城同源推导与失败告警日志）**（2026-12-24 修复）：
  - `config.UnifiedPaymentConfig` 新增 `AllowedReturnURLs`，`unifiedpay.StoredIntegration.Apply` 自动将中央同步的 `return_urls` 列表透传至 `Gateway`，`Gateway.AllowsReturnURL` + `CreatePayment` 按精确白名单校验并原样透传匹配域名（保持旧部署锚点 `UNIFIED_PAYMENT_RETURN_URL` 与回滚槽 100% 兼容）；
  - `payment_order.go`、`payment_reset_card_dispatch.go` 改为白名单校验，并在建单后调用失败标 `FAILED` 时写入脱敏 `slog.Warn`；`payment_shop.go` 改为按请求/订单来源推导同源白名单返回地址（修复新域名商城下单同源 400）；管理端 `UnifiedPaymentBinding.vue` 展示全部已同步返回地址。

### High 优先级（建议优先逐项拔除）

| ID | 暗雷描述 | 精确位置 | 影响与建议动作 | 状态 |
| --- | --- | --- | --- | --- |
| **H-01** | CLI `GET /api/v1/cli/v1/video/models` 必 404，静默回退到过时的硬编码 `ccCLIModelLimits` | `cli/internal/commands/video_catalog.go`、`backend/internal/server/routes/cli.go`、`backend/internal/handler/video_studio.go` | 已注册 `GET /api/v1/cli/v1/video/models` 返回动态模型限制（`items`），与 CLI 缓存协议对齐。 | ✅ 已清理（`f95e808ea0`） |
| **H-02** | 蓝绿与 Runtime Guard 静态 `*_ENV_KEYS`、强覆写 `128MiB` 请求体与重复挂载计数 | `deploy/sub2api-blue-green-release.sh`、`deploy/sub2api-runtime-guard.sh`、`deploy/sub2api-runtime-mount-contract.sh` | 已改为 `SUB2API_RELEASE_PASSTHROUGH_ENV_KEYS` 声明式非敏感透传 + 请求体下限保留 + 共享精确挂载契约（Caddy 默认 128 MiB 不变，窄例外见 M-01）。 | ✅ 已清理（`4d87f803fe` + `2b51c16b62`） |
| **H-03** | Worker 发布脚本复制全部 Gateway Vault 环境变量但未挂载 Vault socket 卷 | `deploy/sub2api-worker-release.sh`、`deploy/sub2-worker/README.md` | 已核实 Worker 不依赖 Gateway Vault socket，剥离 Gateway 专用配置并拒绝镜像回注。 | ✅ 已清理（`4d87f803fe`） |
| **H-04** | COS/CDN 浏览器直连预签名硬编码具体桶名 `image-1309919944`、上海地域与域名 `img.totools.cn` | `backend/internal/service/batch_image_download.go`、`backend/cmd/image-delivery/main.go` | 已移除硬编码桶名/地域/CDN 域名，改为按运行时配置推导精确 HTTPS host 允许列表。 | ✅ 已清理（`f95e808ea0`） |
| **H-05** | `cc_video` 将上传故障吞成 422；`video_studio.go` 丢弃文案；COS 丢失误报 409；数字人兜底 503 无日志 | `backend/internal/service/cc_video.go`、`handler/{cc_video,video_studio,digital_human_video,video_failure}.go` | 已拆分 422/503、补齐脱敏日志、保留失败 receipt、区分 409/410/503 并仅透传受审本地错误文案。 | ✅ 已清理（`f95e808ea0`） |
| **H-06** | 动态视频注册表 5 处硬编码模型/家族白名单，且 SQL 未注册通配与 Go 存在漂移（`happywan` 已补齐 Go 注册表 Capability v5、`cc_happywan_v1` 适配器与调度中心支持；已注册模型走数据库注册表分支，但 SQL `video_studio_directory_card` 未注册通配仍缺 `happywan`/`dh-*`） | `backend/internal/service/{cc_video_registry.go, cc_video_catalog.go, video_studio_unified_group.go}`、`migrations/fork_202612220100_digital_human_video_jobs.sql:14-15, 67-73`、`services/model-dispatch-center/internal/plugins/videocc/{video.go, family_policy.go}` | 新增第四家族或未注册 `dh-*` 仍可能多处联动遗漏；待当前 HappyWan 并发改动合入后再统一重构，由注册表能力字段驱动。 | 待重构 |
| **H-07** | Gateway 视频路由分发遗漏 `dh-*` 且未匹配车道静默 fallback 到 Muse | `backend/internal/server/routes/gateway.go`、`backend/internal/handler/{video_studio,digital_human_video}.go`、`middleware/muse_media_policy.go` | 已补齐 `dh-*` create/status/content 路由，未知视频通道显式报错 `400 unsupported_video_lane`（不再回退 Muse）。 | ✅ 已清理（`f95e808ea0`） |
| **H-08** | 统一支付仅校验单个 `UNIFIED_PAYMENT_RETURN_URL` 且商城强覆写旧域名，导致新主力域名（如 `ttapi.cloud`）全通道充值/订阅/团队/重置卡/商城下单全部 400 失败 | `backend/internal/payment/unifiedpay/{gateway.go,integration_config.go,types.go}`、`backend/internal/config/config.go`、`backend/internal/service/{payment_order.go,payment_reset_card_dispatch.go,payment_shop.go,setting_unified_payment.go}` | 已改造为由统一支付服务 `payment.allowed_return_urls` → `payment_unified_public_binding_v1`（及可选 `UNIFIED_PAYMENT_ALLOWED_RETURN_URLS`）驱动的多返回地址精确白名单，原样透传匹配域名并修复商城同源推导；新增任何 Web 域名须同步按 §3 第 7 项登记白名单。 | ✅ 已清理（2026-12-24） |
| **H-09** | 签到挑战因代理出口变化、并发预取覆盖或交互超时失效 | `frontend/src/utils/rewardChallengeCache.ts`、`services/sub2-ext/internal/rewards/challenge.go`、AWS Caddy 模板 | Ext 每用户每动作仅保留一个挑战。页头和奖励页共用预取，静默签到仅对 `INVALID_CHALLENGE` 换新重试一次。交互验证提交前检查有效期，禁止重放验证码。 | 已合并 `main`，待统一发布 |

### Medium 优先级（演进场景易踩坑）

| ID | 暗雷描述 | 精确位置 | 影响与建议动作 | 状态 |
| --- | --- | --- | --- | --- |
| **M-01** | 数字人中转 PUT 与普通数字资产上传不可混用限额 | `deploy/aws-candidate/Caddyfile`、`deploy/sub2api-caddy-config-release.sh`、`deploy/tests/test_internal_caddy_isolation.py` | `ttapi.cloud`、`turtleligpt.com` 各自的 api / api-proxy 同站。先拒绝 `/internal/v1/*`，数字人 PUT 的 300MB 预检与流式限制须在默认 413 之前，禁止原始票据访问日志。发布器校验模板和生效 JSON，Responses、`/v1/images/batches`、非 PUT 和默认路径均保持 128MiB；普通数字资产 128–200MiB 直传仍可能 413。 | 数字人模板已对齐；边缘发布须独立审批 |
| **M-02** | 蓝绿脚本硬编码旧域名、固定支付 ID、带日期 Upscale Vault 路径，且开启 COS/上海中继强绑 Upscale 开关 | `deploy/sub2api-blue-green-release.sh:238, 407-444, 561-579, 675`、`deploy/sub2api-runtime-guard.sh:722-724`、`deploy/sub2api-server-release.sh:119` | 轮换密钥名、独立用 COS/上海中继或下线旧域名/旧探针模型会卡发布。建议解耦并参数化。 | 待优化 |
| **M-03** | 上海中继单对象上限与数字人上传须按十进制字节对齐 | `backend/internal/pkg/shanghaidelivery/protocol.go`、`backend/internal/service/digital_human_ingest.go` | `DigitalHumanUploadMaxBytes = shanghaidelivery.MaxObjectBytes = 300_000_000`，不是 `300MiB`。`fetch-objects` 仍仅服务视频直拉，保留容器魔数和 443 端口护栏。 | 与 M-01 对齐 |
| **M-04** | COS Vault Agent 硬编码 socket 路径且要求 JSON 恰好 2 字段；CDN 签名器强绑 `DeliveryCOSPrefix/` | `backend/internal/repository/{batch_image_delivery_cos.go, batch_image_cdn_signer.go}` | 已放宽 Vault secret 允许额外 metadata 字段（仅严查必需 AK/SK）；`DeliveryCOSPrefix/` 作为统一存储规范保留。 | ✅ 已清理（`f95e808ea0`） |
| **M-05** | `media_cloud.go` 覆写 `UsedBytes` 丢失数字资产配额占用；300MB 归档上限仅放行 CC/DigitalHuman；Canvas 缺 COS 时静默写 `/tmp` | `backend/internal/service/media_cloud.go`、`repository/{canvas_audio_assets.go:303-389, canvas_export.go:350-374}` | `UsedBytes` 覆写问题已在 `f95e808ea0` 修复；Canvas 缺 COS 写 `/tmp` 与 300MB 通道判断留作后续优化。 | 部分已清理（`UsedBytes` 见 `f95e808ea0`） |
| **M-06** | `sub2-ext` 中 `monitorv3/allowlist_openai.go` 为手工拷贝快照（停在 `gpt-6.2-*`），已与 Core（`gpt-6.3-astra`）漂移；`ext_bridge.modules` 枚举 4 模块 | `services/sub2-ext/internal/monitorv3/{allowlist_openai.go:1,45-180, allowlist.go:79-90}`、`backend/internal/config/ext_bridge.go:47-50` | 新模型在状态页规范化漏匹配。建议改为 Core 下发或共享常量；`ext_bridge.modules` 保留为文档检查项。 | 待修复 |
| **M-07** | CLI 内联媒体 `8MiB` / MIME 校验（缺 `mov`/`m4a`/`ogg`/`flac`/`gif`）与后端 `digital_asset.go`、`media_cloud.go` 不对齐；`asset_type` 需 Go + SQL 双改 | `cli/internal/commands/video_media.go:132-178`、`backend/internal/service/digital_asset.go:16-22`、`migrations/fork_202612202355_*.sql:12` | CLI 与 Web/后端支持格式不一致。建议 CLI 大素材优先走资产上传并对齐 MIME 校验。 | 待优化 |

### Low / 保留为显式文档检查项
- **邀请返利自动直充、团队归因与 7 天未使用自助退款契约（2027-01-02）**：`backend/internal/service/{affiliate_service,affiliate_accrual,affiliate_settlement_service,payment_self_refund}.go`、`repository/{affiliate_credit,affiliate_settlement,team_wallet,finance_ledger}.go` 与 `migrations/fork_202701020300_affiliate_auto_credit_and_team.sql`。返利不可提现、已下线手动划转（`400 AFFILIATE_TRANSFER_DISABLED`）与线下提现（`400 AFFILIATE_WITHDRAW_DISABLED`）；默认冻结 168 小时（0 表示即时），由 `AffiliateSettlementService`（`forkext.StageParallel`，leader lock）每分钟自动结算并配合读时兜底充入邀请人**个人余额**（设 `sub2api.wallet_event_kind='affiliate_auto_credit'`，**严禁增加 `wallet_available_paid` 与 `total_recharged`**）。网页个人充值/订阅、团队在线充值、兑换码、管理员个人充值及管理员正向团队调账均触发返利（个人转团队 `personal_transfer_in` 与幂等重放不触发）；团队通道按 `teams.owner_user_id` 归因，严格排除本人、充值发起人及该团队活跃成员（`same_team_member`）。用户自助退款默认 `user_refund_window_days=7`（0 不限）且要求余额未使用（校验 `payment_wallet_fundings` 完整留存、无完成后 `usage_logs.actual_cost > 0` 与 `team_wallet_ledger.personal_transfer_in`）；纯冻结返利订单放行正常退款审查，退款成功在 `finishRefundTx` 同事务按现金实退比例 `clawback` 冻结返利并计入财务日报净额；退款中订单暂停自动解冻。
- **团队扣费全链路统一归因契约**：`backend/internal/repository/cli_team_wallet_tx.go` 在团队正额扣费写入预算与流水后，同事务写 `team_usage_attributions`；已结算、释放及零扣费不重复归因。批量生图、视频（含数字人）、BGM、TTS/声纹人工确认使用 `ref_type:ref_id`，超过 128 字节改用类型前缀加完整标识的 SHA-256 十六进制摘要。`cli_gateway` 仅由 `usage_billing_repo.go` 专用路径写入，有密钥保留原键，无密钥正额使用 `cli_gateway:` 命名空间。`api_key_id=0` 只代表无密钥，按 Key 汇总归入未归属，CSV 留空；API 与 CLI 统一统计。`team_wallet.go` 仅向有权读取流水的管理者补充操作人，退款事件不虚构成员。历史回填只写报表投影，不重新扣款、重算预算或改写流水。
- **CLI 刷新防重放**：先锁授权，再锁 RT；数据库只存摘要。首次消费后 10 分钟内，同一 attempt、父 RT 未过期、子 RT 未消费且无其他活跃分支，才可替换孤儿凭据（服务端最多恢复 3 次）；否则提交整族吊销。CLI 每次命令只发一次，连续 3 次结果不明即停；未写出和 429 不计数。登录或轮换成功后只清理安全旧目录里的同名 profile，不在状态输出中暴露 attempt 或 Token。
- **Body 读取错误统一报 `413`**：`backend/internal/handler/{cli_paid.go:138-140, video_studio.go:261-263}` 未区分 `http.MaxBytesError` 与客户端断连。
- **视频目录未命中统一报 `409/403`**：`backend/internal/handler/video_studio.go:448-456`（CC 报报价变化、CLI 报不可委派），无法区分拼写错与策略暂停。
- **1b Playground / AI 实验室平台直连池与零外联沙箱契约（2026-12-30）**：`GET /api/v1/playground/wallet/catalog`、`POST /api/v1/playground/wallet/v1/responses`、`POST /api/v1/playground/wallet/v1/messages` 与 `POST /api/v1/playground/wallet/v1beta/models/*modelAction` 严格受 `PlaygroundEnabledGuard`、`jwtAuth`、`BackendModeUserGuard`、限流、并发守卫及 `PlaygroundGeminiActionAndAntigravityGuard` 保护；暴露 **OpenAI GPT**、**Google Gemini** 与 **Anthropic Claude**（`extra.playground_web_chat_only=true` 专属隔离网页池，默认 `claude-sonnet-5-6`）三个平台级直连渠道，严格排除 Codex OAuth、Gemini OAuth/Antigravity 及 CLI-only 中转账号。凡标记 `playground_web_chat_only=true` 的 Claude 账号在普通选号（`isAccountAllowedForPlatform`）与转发入口（`GatewayService.Forward`）双重硬拦截非网页上下文与任何携带 `tools`/`tool_choice`/`mcp_servers`/`container`/`tool_use`/`tool_result` 的请求，并经 `stripAnthropicWebChatHeaders` 清洗 CLI/Agent 请求头，严防 Agent 工具调用导致网页号封禁；统一经 `DirectorWalletIdentity` + `WithPermanentMediaFunding` 强制 `DisallowBonusBalance` 仅扣永久余额，OpenAI 自动执行 `stripDirectorCodexHeaders`。平台直连模式生效时前端隐藏底层业务分组名。前后端（`canvas_director_catalog.go` / `modelRanking.ts`）统一按最新世代降序选型（GPT `6.3` > `6.2` > `5.5` > `5.4`、Gemini `4-neon` > `4-carbon` > `3.1-pro`、Claude `5-6` > `4-6`）。前端 `PlaygroundArtifactPreview.vue`（分屏与 `<Teleport to="body">` 全屏弹层）强制保持 `sandbox="allow-scripts"`（严禁 `allow-same-origin`）、`referrerpolicy="no-referrer"` 与零外联 CSP。
- **AI 导演模型过滤与思考前缀判断**：`backend/internal/service/{canvas_director_wallet.go:211-255, canvas_director_catalog.go:261-284}`（接入新推理模型家族时需核对）。
- **会员等级 1..6 配额表双处硬编码**：`backend/internal/repository/media_cloud.go:221-238` 与 `service/digital_asset.go:74-90`（调整等级数时需同步）。
- **Gateway 纯文本小上限路由表 & Dispatch PriceWatch / `media.price` 白名单**：`backend/internal/server/routes/gateway.go:44-50`、`backend/internal/service/dispatch_media_price.go:44-54`（`media.price` L2 调价 11 模型写边界白名单 + `dispatch.apply.media_price` 权限）、`services/model-dispatch-center/internal/pricewatch/{watcher,quotes}.go`（`wan/*` 清单、Kie 详情页精确解析与 `Variants`/外围起价止噪）及 `services/model-dispatch-center/internal/plugins/mediaprice/`（环境变量 `MEDIA_PRICE_DISPATCH_ENABLED`、`GOODPUT_WATCH_ENABLED`；上线须先升 Core 并增授 `dispatch.apply.media_price` 再升调度中心）。
- **GPT Image 双车道与冻结款**（[配置和恢复契约](../BATCH_IMAGE_MVP.md#explicit-openai-lanes)）：`ttapi image quote/generate --lane economy` 或显式 `provider=openai_batch` 仅进官方 API Key 白名单，禁止默认选入或无号回退。1K 默认 500 张，2K/4K 保留原限额并独立限制超分并发。用户倍率默认 1，账号配额按 0.5，超分不加价。上传后先存输入 ID，建批不确定时保留冻结，按环境与批次 ID 分页对账后认领或确认未建批再释放。停新提交必须保留在途轮询、结算与清理。过期或取消但有结果时按成功项收费，终态再清理双文件和 COS。禁止重放不确定付费调用。
- **GPT Image 批图画幅、参数与交付**（[完整契约](../BATCH_IMAGE_MVP.md)）：`batch_image_bridge_public.go` 的能力列表保持 PNG 首位。9:16、16:9、21:9 源图长边超过 1024，报价、选账号、重选及转发按 2K 源档过滤，计费保留请求档位。原生参数只入请求指纹和 COS manifest，两个 worker 共用读取逻辑。2.6 的 GIF/SVG 仅限 1K 无参考图，禁止进入超分、上海位图处理或缩略图补写。下载据实识别格式，SVG 强制经附件接口并带 nosniff。新增输出格式须同步对象键、ZIP、清理枚举和 CLI，不能扩大参考图白名单。Nano Banana 3 每项最多 14 张参考图，通用提示词上限按 Unicode 码点计算。
- **OpenAI Image 同步/批量共用防重放与安全拒绝护栏（有意保留的安全护栏）**：`backend/internal/service/{openai_gateway_upstream_errors.go,openai_images.go,openai_images_responses.go,batch_image_provider_openai.go}` 与 `handler/openai_images.go`（同步 `/v1/images/*` 与批量生图共用 `shouldFailoverOpenAIImageHTTPResponse` + `IsOpenAIImageFailoverAllowed`；中英文安全审核拒绝与含 `data`/`output`/`task_id` 响应永不切换重放；官方按张计费 API Key 的模糊 502/524、截断超长错误体、Admin passthrough 改写状态码与请求发出后的 `io.ErrUnexpectedEOF` 严禁自动重放防双扣费；仅明确第三方中转/公益站完整网关错或 OAuth 订阅流显式无图错误帧允许切号）。
- **万相混合采购与素材守卫（Capability v6）**：
  - `video.cc` 定价见 [调度中心契约 §4.2](../features/MODEL_DISPATCH_CENTER_CONTRACTS.md)。纯按次的 `VIDEO_REQUEST_BASE_MARKUP` 默认 +50%，按秒和混合起步保留 +80%，满时长目标 +180%，按次虚高线 +260%。显式价格带、最低倍率地板及 `step × 最短秒数 ≤ base` 仍生效。顾问仅在纯阶梯模式下接收双目标，除可选降价、阶梯联动抬价外，多时长步长至少为基线七成向下取分与 0.05 的较大值，受凹性上限约束。
  - `video.cc` [每日价格审核](../features/MODEL_DISPATCH_CENTER_CONTRACTS.md#44-每日全量视频价格审核) 默认上海时间 09:00，开关和小时由 `VIDEO_DAILY_AUDIT_ENABLED`、`VIDEO_DAILY_AUDIT_HOUR` 配置。`kernel/daily_audit.go` → `videocc/audit.go` → SQLite 按模型入队 → 飞书 L2。逐秒检查曲线、地板、倒挂、虚高、按秒恢复与按次失衡。严禁日审清空其他审批或修改人工、锁定卡。Core 只对原档倒挂或严格超过 3.60 倍且修后全卡满足地板、上限和阶梯的异常修复新增冷却豁免。单纯调步长不豁免。
  - `video.cc` 全通道缺失见 [契约 §5.3](../features/MODEL_DISPATCH_CENTER_CONTRACTS.md)。`kernel/watcher.go` 对目录读取和上游抓取分别最多尝试 3 次，瞬断恢复不清零计数。单模型连续缺失 3 次按模型发飞书预警，恢复时解除并通知，已下架只解除。多模型缺失仍走 L3。Core `cc_video_catalog.go` 仅对在售模型记录首次缺档、转为缺档和恢复，禁止每轮重复告警。
  - `video.cc` 冷却与阶梯保护见 [调度中心契约 §4.3](../features/MODEL_DISPATCH_CENTER_CONTRACTS.md)。`videocc/tariff_patch.go` 按分组逐秒核验历史按次价回落、归档恢复和高档联动抬价，顾问只读其他档位。SQLite 按档汇总原因，Core `dispatch_plan.go` / `dispatch_guards.go` 独立复算可售区间和目标 SKU 地板。受管未锁定在售档的破地板修复、必要的扩档与恢复阶梯回落，以及独立复算通过的现网倒挂或严重虚高修复可免 24h/7d 冷却，强制 L2。普通调价及已归档档位自身改价仍检查冷却。
  - `video.cc` 通道回归与暴涨保护：`dispatch_archive.go` 仅对正在恢复的归档档位放行合法时长、素材刷新；`videocc` 的 `disabled` 回归、归档恢复及 ≥50% 暴涨均须稳定 ≥6 次且 ≥1h，恢复/重定价强制 L2，仍校验覆盖与 ≥30% 加价地板。归档按秒档恢复不算退化后回归；回归未触发重定价时仍检查升本与高价。`kernel/gates.go`、`store/spike.go` 按隔离决定自身的经济与规格指纹匹配，不依赖最新轮询列；无规格指纹的旧决定仅匹配经济指纹。整单隔离不得夹带规格或 SKU 编辑，合法时静默 `due=0`；混合单仅 Verified 后落库，规格或价格变化再评估，暴涨消退解封。详见 [调度中心契约 §4](../features/MODEL_DISPATCH_CENTER_CONTRACTS.md)。
  - `cc_video_registry.go` / `dispatch_plan.go` / `videocc`：`cc_wan_v1` 的 `wan-3.0` 用 `hybrid_target_model` 绑定 `wan/wan3.0-video`，不单独展示或授权，只读 `hybrid_video_prices`，不改零售价。结构化计费单位缺失或冲突立即隔离；按分组最低有效倍率检查每个 SKU 有盈利窗口，运行时仍逐秒执行 30% 成本加价地板。主站（`dispatch_plan.go`）与调度中心（`watcher.go` / `store.go` / `queue.go`）均已移除每日新增模型 2 项数量上限，新增逻辑模型仍保持稳定窗口与强制 L2 人工审批（SQLite `daily_models` 表结构保留零迁移兼容）。
  - `video_studio.go` / `cc_video_jobs.go`：公开模型与报价保持不变，CC 仅在可用且同价时优先；仅有明确未发证明且无回执、无审核、无 CC 流水时才可原子换车道。`ccv_` / `gpv_` 查询下载、归档、退款不可混用，502 和未确认请求禁止重放。
  - `goodput_wan_video.go` / `goodput_video.go`：`wan/wan2.7-r2v` 含视频 2–10 秒，仅图 2–15 秒。内联 MP4、WebM、QuickTime 校验类型及 8 MiB 上限后暂存私有 COS `<prefix>/goodput-inputs/<id>/<idx>`，签发 1 小时 HTTPS URL；未发或明确拒单时限时清理，未确认不删。不得信任客户端自填的签名 URL。失败信息脱敏并限制 200 字符，外部只显示通用失败文案。
- **HappyWan 能力边界、GPT 自愈权限与 CC 采购目录旧快照隔离护栏（有意保留的安全护栏）**：
  - **HappyWan Capability v5 & 50 图家族隔离**：`backend/internal/service/cc_video_registry.go`（协议适配器 `cc_happywan_v1` + Capability v5，要求先升级东京 Core 全实例再发调度中心）、`backend/internal/service/{video_studio.go,cc_video_registry.go,cc_video_request.go}`（HappyWan 限 50 张参考图、Seedance 维持 30 张；仅允许 `https://api.meaicc.com` 固定源站）。
  - **GPT 自愈边界与原始 L3 硬阻断**：`services/model-dispatch-center/internal/plugins/videocc/{remediator.go,compiler.go,normalize.go}` & `internal/kernel/{gates.go,publisher.go}`（存在模型级原始 L3 时零次调用 AI 直接生成 L3 阻断；自愈仅可收缩能力/按严格方向判断停用退化 SKU/发起 L2 审批提案，不可直接修改零售价；`adopt_manual_card` 仅允许托管已解锁、CNY、视频计费且有客观破地板/时长变化证据的人工价卡，Apply 侧在 `dispatch_apply.go` 校验版本哈希且不误回滚未改价的纯托管动作）。
  - **CC 采购目录异常证据与旧快照隔离**：`backend/internal/service/cc_video_catalog.go` 与 `services/model-dispatch-center/internal/plugins/videocc/normalize.go`（30% 成本加价地板 ≈ 23.08% 销售毛利率；HappyWan 强制要求结构化计费单位；`group_ratio`/`data`/单行逐字段解码，严格区分字段缺失与显式 `group_ratio: null` / `"default": null`；在目录解析报错、无效价格（含 `null`/缺失/0/负价）、半残旧快照保留、注册前 `Discovered` 及 `archived` 恢复窗口内，均对已确认的 `default` 倍率上涨、单 SKU 涨价、单位漂移、描述冲突与 `"0视频"` 参考视频退化立即写入 `Conflicts` 隔离，无异常证据的畸形响应仍保持原快照指针不变）。

---

## 五、同步更新协议（强制执行）

任何开发者或 AI Agent 完成以下变更时，**必须在同一批次提交中同步更新本文档**（与 `PROJECT_ARCHITECTURE_AND_BRANCHES.md` 分工协同）：
1. **新增功能域 / 子模块 / 独立微服务 / 核心表**：在 **§2 功能分支树** 对应树干下追加精确路径、核心表与部署目标。
2. **新增任何白名单、硬编码校验、环境变量门禁、跨节点依赖或容量上限**：必须写入 **§3 防踩坑联动矩阵** 与 **§4 台账**（优先通过配置/能力注册表泛化，**禁止再私下加未登记的硬编码业务白名单**）。
3. **修复 §4 中的任意暗雷项**：将其移入“已清理”或把状态改为 `✅ 已清理（提交 SHA）`，保持台账与真实代码 100% 一致。
