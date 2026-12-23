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
│   └── 1b. 内容审核、Prompt 风控审计、Playground、Management MCP、桌面控制台与插件
│         ├── 后端：backend/internal/{securityaudit/,managementmcp/,server/routes/{playground,mcp}.go,handler/{content_moderation*,security_audit_*,playground_*,mcp_oauth_handler,admin/{desktop_console,plugin}_handler}.go}
│         └── 前端：frontend/src/features/{playground,prompt-audit}/, views/user/{PlaygroundView,MCPView}.vue, views/admin/{RiskControlView,PluginsView}.vue
│
├── [2] 账号调度、模型控制面与质量监控（部署：东京 Core + 独立调度中心）
│   ├── 2a. 账号池、代理固定出口、加权随机调度、定时测试与 Paid Fallback
│   │     ├── 后端：backend/internal/handler/admin/{account_*,account_pool,group,channel,proxy_*,paid_fallback,scheduled_test}_handler.go, service/{account_*,scheduler_*,paid_fallback*,proxy_*,token_refresh*}.go, repository/fixed_egress_proxy_guard.go
│   │     └── 前端：frontend/src/views/admin/{AccountsView,GroupsView,ChannelsView,ProxiesView}.vue
│   ├── 2b. ModelTrace（LM Detector 指纹检测、严重偏移自动暂停与冷却二次复核恢复）
│   │     ├── 后端：backend/internal/pkg/{lmdetector/,modeltrace/}, handler/admin/modeltrace_handler.go, service/modeltrace_*.go
│   │     └── 前端：frontend/src/views/admin/ModelTraceView.vue
│   └── 2c. 模型调度中心 & 独立公开模型广场（/api/v1/catalog & /api/v1/model-plaza）
│         ├── Core 侧：backend/internal/server/routes/fork_routes.go, middleware/dispatch.go, handler/{dispatch,media_publish_fork,fork_model_catalog,model_plaza*,admin/ops_dispatch_handler}.go, service/{dispatch_*,ops_dispatch_service,model_plaza_*}.go
│         ├── 独立服务：services/model-dispatch-center/{cmd/dispatch-center/,internal/{config,kernel,mainclient,plugin,plugins/{llm,videocc},pricewatch,feishu,store}/}（SQLite + Litestream）
│         ├── 核心表：video_model_registry_{models,revisions,pointer}, dispatch_{price_changes,publications,price_observations,leases,idempotency,probe_ledger}
│         └── 前端：frontend/src/features/model-catalog/, views/{ModelPlazaView,admin/DispatchMonitorView}.vue
│
├── [3] 鉴权、账务、支付、订阅与团队空间（部署：东京 Core）
│   ├── 3a. 登录/OAuth/Passkey/TOTP、合规 Step-Up、细粒度管理员密钥（adm_sc_*）与审计
│   │     ├── 后端：backend/internal/server/routes/{auth,user,admin,custom_admin_keys}.go, middleware/{jwt_auth,admin_auth,step_up,admin_compliance,audit_log}.go, pkg/{adminaccess,useraccess}/
│   │     └── 前端：frontend/src/views/{auth/,user/ProfileView.vue,admin/{UsersView,AuditLogView,SettingsView}.vue}
│   ├── 3b. CNY 钱包、冻结余额、统一支付（支付宝/微信/Stripe/Airwallex/易支付）、退款、订阅/重置卡/优惠券/会员/返佣
│   │     ├── 后端：backend/internal/{payment/,bonusbalance/,server/routes/payment.go,handler/{payment_*,subscription_*,redeem_*,membership_*,admin/{payment_*,finance_ledger,claude_reset,promo,affiliate}_*}.go,service/{billing_*,usage_billing*,pricing_*,finance_ledger,payment_*,admin_user_frozen_holds,membership,affiliate_service}.go}
│   │     ├── Vault 工具：backend/cmd/sub2api-{vault-agent,payment-vault-request,payment-vault-activate}/
│   │     ├── 核心表：payment_orders, payment_audit_logs, user_bonus_balances, user_frozen_holds, finance_daily_ledger, unified_payment_webhook_inbox, subscription_reset_cards
│   │     └── 前端：frontend/src/views/user/{Payment*,UserOrders,Subscriptions,Redeem,Membership,Affiliate,Usage}View.vue
│   └── 3c. Team Workspace（单团队约束、席位订阅、TM-兑换码、统一团队 Key 钱包策略、团队并发/存储/声纹共享）
│         ├── 后端：backend/internal/server/routes/team_workspace.go, middleware/team_auth.go, handler/team_*.go, service/{team_*,payment_team,cli_team_billing}.go, repository/{team_*,cli_team_*,usage_log_wallet_scope_filter}.go
│         ├── 核心表：teams, team_members, team_keys, api_key_wallet_policies, team_wallets, team_wallet_transactions, cli_team_budget_holds, team_voice_{quota,capacity}_requests
│         └── 前端：frontend/src/features/team-workspace/, views/{user/TeamWorkspaceView,admin/TeamsAdminView}.vue
│
├── [4] 创意媒体套件（部署：东京 Core + 上海中继 + 硅谷 media-render）
│   ├── 4a. Image Studio（生图/批量生图/异步图任务/2K4K 超分/COS+上海交付）
│   │     ├── Core：backend/internal/server/routes/image_studio.go, handler/{batch_image_*,image_studio_*,image_task_handler,openai_images*,muse_image}.go, service/{batch_image*,image_*,muse_image,goodput_wan_image}.go, repository/{image_*,batch_image*,s3_client}.go
│   │     ├── 上海中继：backend/cmd/image-delivery/main.go, backend/internal/pkg/shanghaidelivery/{protocol,server,fetch,fetch_source}.go, deploy/shanghai-image-delivery/
│   │     ├── 原生桥：image-provider-bridge/（Python，stdin 传密钥）
│   │     └── 前端/CLI：frontend/src/features/image-studio/, views/admin/ImageModelsView.vue, cli/internal/commands/image_download.go
│   ├── 4b. Video Studio（5 通道视频：CC/Seedance/Kling4.5/HappyWan、HiAPI、GoodPut、WorkBuddy、Muse）
│   │     ├── Core：backend/internal/server/routes/video_studio.go, handler/{video_studio*,video_failure,cc_video,seedance,hiapi_video,goodput_video,workbuddy_video,muse_video}.go, service/{video_studio*,video_billing*,cc_video*,hiapi_video*,goodput_video*,workbuddy_video*,muse_video}.go, repository/{video_studio*,cc_video_shanghai,ops_repo_*video*}.go
│   │     ├── 核心表：video_studio_jobs, cc_video_jobs, cc_video_health_signals, hiapi_video_jobs, goodput_video_jobs, workbuddy_video_jobs, muse_studio_video_jobs
│   │     └── 前端/CLI：frontend/src/features/video-studio/, cli/internal/commands/{video_catalog,video_media}.go
│   ├── 4c. 数字人（3 档矩阵 dh-latentsync-lite / dh-infinitetalk-fast / dh-infinitetalk-pro + 跨云调度 + 61-180s 分段拼接）
│   │     ├── Core：backend/internal/config/digital_human.go, handler/digital_human_video.go, service/digital_human_{types,dispatcher,execution,video,reconciler,stitcher,media,http,302ai,runninghub,ppio,modal,colab}.go, repository/digital_human_video_jobs.go
│   │     ├── 核心表：digital_human_video_jobs, digital_human_video_segments（复用 video_studio_jobs + MediaCloud 2h staging）
│   │     └── 前端/CLI/文档：frontend/src/features/{video-studio,creative-canvas}/, cli/skills/ttapi-creative/topics/digital_human.md, docs-site/docs/studio/digital-human.md
│   ├── 4d. Audio Studio、统一多平台 TTS、自定义音色克隆（DashScope 1000 槽位）与 AI BGM（Kie.ai Suno）
│   │     ├── Core：backend/internal/server/routes/audio_studio.go, handler/{audio_studio,audio_wallet_admin,openai_audio_speech,custom_voice_handler,cli_audio*,cli_tts,cli_bgm}.go, service/{audio_*,bgm_*,custom_voice,voice_enrollment,gemini_tts_interactions}.go
│   │     ├── 核心表：user_custom_voices, canvas_audio_assets, canvas_bgm_spare_pool, team_voice_{quota,capacity}_requests
│   │     └── 前端/CLI：frontend/src/views/admin/imageModels/AudioVoiceSlotPanel.vue, cli/internal/commands/{audio,bgm}.go
│   ├── 4e. Creative Canvas（无限画布 V4）、AI 导演与硅谷独立 FFmpeg 轻合成渲染（sub2-media-render）
│   │     ├── Core：backend/internal/server/routes/creative_canvas.go, handler/{creative_canvas*,canvas_director_*,canvas_export,cli_director}.go, service/{creative_canvas*,canvas_director_*,canvas_export,director_ledger}.go
│   │     ├── 硅谷渲染器：backend/cmd/media-render/, backend/internal/canvasrender/{protocol,ffmpeg,subtitles,analyze,analyze_mp3}.go, deploy/media-render/
│   │     ├── 核心表：creative_canvases, canvas_audio_assets, canvas_export_jobs, canvas_overlay_assets
│   │     └── 前端/CLI：frontend/src/features/creative-canvas/, cli/internal/commands/{director,canvas_audio,canvas_export*}.go
│   └── 4f. Digital Assets 资产库（asset://）、MediaCloud 留存清理与媒体活动观测
│         ├── Core：backend/internal/server/routes/team_workspace.go（/api/v1/assets/*）, gateway.go（/v1/digital-assets/*）, handler/{digital_asset*,media_activity_handler,cli_activity_middleware,studio_agent_*}.go, service/{digital_asset,media_cloud,media_activity,media_contract}.go, repository/{digital_asset*,media_cloud,media_activity_repo}.go
│         ├── 核心表：digital_assets, digital_asset_items, digital_asset_shares, user_digital_asset_policies, media_activity_logs（按月分区）, media_activity_hourly
│         └── 前端/CLI：frontend/src/views/{user/DigitalAssetsView,admin/DigitalAssetsAdminView}.vue, cli/internal/commands/assets.go
│
├── [5] TTAPI CLI、内置 Skill 与文档知识库（部署：东京 Core 托管分发 + docs-site/weknora）
│   ├── 5a. TTAPI CLI 客户端（独立 Go Module）与服务端 OAuth/分发
│   │     ├── CLI 源码：cli/{VERSION,check-version-bump.sh,cmd/ttapi/,internal/{auth,client,commands,skill}/,skills/ttapi-creative/}
│   │     ├── Core 后端：backend/internal/server/routes/cli.go, middleware/cli_oauth.go, handler/{cli_oauth*,cli_release,cli_skill*,cli_paid,cli_billing_context,cli_audio*,cli_bgm,cli_tts,cli_director}.go
│   │     ├── 核心表：cli_oauth_{clients,tokens,device_authorizations}, cli_team_budget_holds
│   │     └── 前端：frontend/src/views/{auth/CLIOAuth*,user/CLIConnectionsView}.vue
│   └── 5b. 文档站、WeKnora KB 引擎与客服知识缺口收集
│         ├── 文档站：docs-site/{docs/,kb-engine/,functions/,deploy/{docs-site,weknora-lite}/}
│         └── Core 收集：backend/internal/server/routes/support_kb_gap.go, handler/service/repository/support_kb_gap.go, views/admin/SupportKBGapsView.vue（表：support_kb_gaps）
│
├── [6] 硅谷独立微服务 services/sub2-ext/（部署：硅谷 ykkk-sv，Core 仅留 ext_bridge + 窄内部接口）
│   ├── 6a. 共享底座：services/sub2-ext/internal/{config,hmacauth,assertion,coreclient,dblock,outbox,metrics,echo,migrations}/ + Core internal/server/middleware/{internal_hmac,ext_bridge_proxy,ext_assertion}.go
│   ├── 6b. 互动奖励与 75 卡藏卡（rewards）：services/sub2-ext/internal/rewards/（12 表） + Core routes/rewards.go, handler/rewards_internal.go, service/rewards_ext_*.go + 前端 views/user/{Rewards,GamesHub,GamePlay,CardCollection}View.vue
│   ├── 6c. 渠道监控 V3（channel_monitor_v3）：services/sub2-ext/internal/monitorv3/（3+ 表） + Core routes/channel_monitor_v3.go, handler/channel_monitor_v3_internal.go + 前端 features/channel-monitor-v3/
│   └── 6d. 自营商城（shop）：services/sub2-ext/internal/{shop/,shopaction/}（4+ 表） + Core routes/{shop,internal_shop}.go, handler/internal_shop_handler.go, service/{payment_shop,shop_ext_*}.go + 前端 views/shop/
│
└── [7] 基础设施、进程拆分、蓝绿发布与 Fork 治理（部署：东京/硅谷/上海/台湾）
    ├── 7a. Core 进程模式（all/gateway/worker）与优雅排空：backend/cmd/server/{main,wire,fork_providers,worker_runtime,worker_wire,worker_health,shutdown_cleanup_fork}.go, internal/forkext/, internal/server/{http,health,traffic_admission,drain/,graceful/}, repository/standby_fence.go
    ├── 7b. 发布与自愈脚本：deploy/{sub2api-blue-green-release.sh,sub2api-server-release.sh,sub2api-worker-release.sh,sub2api-runtime-guard.sh,sub2api-maintenance-lock.sh,sub2api-release-router.*,verify_image_route_contract.py}
    └── 7c. Fork 治理与迁移守卫：scripts/fork/{check_fork_migrations.py,pre-push-fast-check.sh,merge_conflict_kpi.py,migrate_sub2ext_*.py}, frontend/src/locales/fork/
```

---

## 三、「改什么必须同步检查什么」防踩坑联动矩阵

每次准备改代码、加新功能或做发布前，按改动类型对照下表逐项核对，避免撞上隐藏限制：

| 你正在做的改动 | 必须同步检查的联动点 / 隐藏限制 | 典型踩坑后果 |
| --- | --- | --- |
| **1. 新增视频 / 数字人 / 生图模型或新家族** | ① `backend/internal/service/cc_video_registry.go`（`validCCFamilyV1`）& `cc_video_catalog.go`<br>② `backend/internal/service/video_studio_unified_group.go`（`VideoStudioUnknownVideoPattern`）<br>③ PostgreSQL 函数 `video_studio_directory_card` 及表级 `CHECK (model IN ...)` 约束<br>④ `backend/internal/server/routes/gateway.go` 与 `handler/video_studio.go` 的车道分发 `switch`<br>⑤ `cli/internal/commands/{video_catalog,video_media}.go` 硬编码模型兜底表<br>⑥ `services/model-dispatch-center/internal/plugins/videocc/` 家族策略 | 价格目录返回 NULL 导致模型不可见、Unified Group 整组失效、DB 插入报 `23514`、或请求被静默路由到 Muse 上游 |
| **2. 新增对象存储 / COS 媒体目录或 MIME** | ① 新对象 key 必须统一放在 `cfg.BatchImage.DeliveryCOSPrefix`（`sub2-batch-image/prod/`）之下（CDN 签名器与上海中继按此根前缀隔离）<br>② 上海中继二级子目录与 MIME 静态白名单已于 `075cddb7d4` 移除，但**单对象体积上限 `MaxObjectBytes = 100MB`**（`shanghaidelivery/protocol.go`），超过 100MB 会自动回退直连 COS 分片上传<br>③ 核对 `media_cloud.go` 配额统计与 300MB 归档上限是否覆盖新目录/新车道<br>④ 核对上传报错是否单独映射为 `503`（严禁复用 `422 video_input_unavailable` 吞掉底层错误） | 大文件静默跨海直传 COS 触发超时、配额漏计、或报错被覆写成“仅支持纯文本生成” |
| **3. 新增环境变量、配置文件项或 Vault 卷挂载** | ① **蓝绿脚本静态 env 白名单**：`deploy/sub2api-blue-green-release.sh` 仅透传硬编码在 `*_ENV_KEYS` 列表中的宿主机变量，其余变量写进 `/etc/sub2api-autodeploy.env` 会被蓝绿静默丢弃<br>② **请求体限制覆盖**：蓝绿脚本当前会强制覆写 `SERVER_MAX_REQUEST_BODY_SIZE` / `GATEWAY_MAX_BODY_SIZE` 为 `128MiB`<br>③ **挂载计数强校验**：`sub2api-blue-green-release.sh` 与 `sub2api-runtime-guard.sh` 均校验精确挂载卷数，新增卷须同步更新<br>④ **Worker 节点**：`sub2api-worker-release.sh` 不挂载 Vault socket 卷，Worker 若需消费 COS/Feishu 需特别核对<br>⑤ 检查东京生产 `/var/lib/docker/volumes/sub2api-candidate-data/_data/config.yaml` 是否显式写死了旧默认值 | 线上配置改了却不生效、蓝绿切换/自愈被门禁拒止、或 Worker 启动找不到 Vault socket |
| **4. 新增对外网关路由、CLI 接口或修改 Caddy** | ① `deploy/aws-candidate/Caddyfile` 冻结（默认 `deploy_caddy=false`），外部 API 路由受 allowlist 与 `deploy/verify_image_route_contract.py` 约束，且全 API 入口有 `128MiB` body 硬限<br>② `backend/internal/server/routes/cli.go` 与 `cli/` 命令请求路径需逐条对齐（如 `/video/models`）<br>③ 确认大文件上传路径不要走 `gateway.go:44-50` 的纯文本小上限 | 公网 404/413、或发布 Caddy 校验失败 |
| **5. 修改跨节点微服务或共享协议** | ① **`services/sub2-ext/`**：硅谷独立部署（必须用 `git archive`，严禁 macOS `tar`）；先升硅谷再发东京 Core；模型白名单勿与 Core 漂移<br>② **`backend/internal/canvasrender/` & `cmd/media-render/`**：改协议需同步重建硅谷 `sub2-media-render`<br>③ **`backend/internal/pkg/shanghaidelivery/` & `cmd/image-delivery/`**：**必须同步编译升级上海节点 `/opt/sub2api-image-delivery/image-delivery`**，再发东京 Core<br>④ **`services/model-dispatch-center/`**：先升东京 Core 全实例注册表能力，再升独立调度中心 | 两端协议错位导致静默回退、跨海超时或 400/502 |
| **6. 修改 `cli/`、数据库迁移或 Ent/Wire** | ① **CLI 必升门禁**：改 `cli/{cmd,internal,skills,go.mod}` 必须同步递增 `cli/VERSION`、`cli/internal/commands/root.go`、`backend/internal/handler/cli_release.go` 并过 `bash cli/check-version-bump.sh`<br>② **Fork 迁移命名**：必须 `backend/migrations/fork_YYYYMMDDHHMM_*.sql`，严禁改历史迁移，跑 `scripts/fork/check_fork_migrations.py`<br>③ **Ent/Wire**：严禁手改 `ent/` 生成文件，必须跑 `make regen-check`<br>④ **发布分支铁律**：仅 `main -> fork/main` 上生产，推送前跑 `bash scripts/fork/pre-push-fast-check.sh` | CI 门禁失败、CLI 同版本覆盖无法触发升级、或数据库迁移 checksum 冲突 |

---

## 四、全仓已知隐形限制与待治理暗雷台账（2026-12-24 全面审计）

> 说明：凡**已彻底清理**的项标记为 `✅ 已清理`；凡**待后续排期重构/修复**的真暗雷按 `High / Medium / Low` 登记精确 `file:line`，供后续立项逐个拔除；凡属于**有意保留的安全护栏**则标注“保留为文档检查项”。

### 已清理（2026-12-24）
- ✅ **上海中继二级子目录与窄 MIME 静态白名单**（提交 `075cddb7d4`）：已从 `backend/internal/pkg/shanghaidelivery/{protocol.go,fetch.go}` 移除 `allowedObjectSubprefixes` 与硬编码 MIME 枚举；`digital-human-staging/`、`digital-assets/` 及未来新目录/合法 MIME 全部自动走上海中继（上线需先更新上海节点 `image-delivery` 再发东京 Core）。
- ✅ **数字人素材上传吞错伪装 422**（提交 `075cddb7d4`）：`backend/internal/service/digital_human_video.go`、`handler/{digital_human_video,video_studio}.go` 已拆分“未配置 COS（422）”与“暂存上传失败/超时（记 `digital_human.input_stage_failed` 日志 + 可重试 503）”。

### High 优先级（建议优先逐项拔除）

| ID | 暗雷描述 | 精确位置 | 影响与建议动作 | 状态 |
| --- | --- | --- | --- | --- |
| **H-01** | CLI `GET /api/v1/cli/v1/video/models` 必 404，静默回退到过时的硬编码 `ccCLIModelLimits`（仅 8 模型，缺 `happywan-*` 等新模型） | `cli/internal/commands/video_catalog.go:215-244`、`video_media.go:35-44`、`backend/internal/server/routes/cli.go:142-194` | 新动态视频模型在 CLI 携参考素材会被客户端误拦截。建议在 `routes/cli.go` 补齐 `GET /video/models`（或让 CLI 改读 `/capabilities`）并去除静默吞错。 | 待修复 |
| **H-02** | 蓝绿与 Runtime Guard 存在静态 `*_ENV_KEYS` 白名单、强覆写 `128MiB` 请求体限制，以及硬编码精确 `expected_mount_count` | `deploy/sub2api-blue-green-release.sh:153-243, 1261-1387, 1427-1433`、`deploy/sub2api-runtime-guard.sh:681-793`、`deploy/sub2api-external-runtime-contract.sh:9-40` | 新功能新增 env 写进 `/etc/sub2api-autodeploy.env` 会被蓝绿静默丢弃；调大 body 上限会被发布重置；新增卷会导致自愈拒启。建议改声明式托管 env 文件 + 黑名单拦截明文凭据。 | 待重构 |
| **H-03** | Worker 发布脚本复制全部 Vault 环境变量但未挂载任何 Vault socket 卷 | `deploy/sub2api-worker-release.sh:387-434` | Worker 一旦承担需 COS/Feishu/Upscale 的后台任务会因缺失 socket 失败。建议按需挂只读 Vault 卷或剔除无关 Vault env。 | 待修复 |
| **H-04** | COS/CDN 浏览器直连预签名硬编码具体桶名 `image-1309919944`、上海地域与域名 `img.totools.cn` | `backend/internal/service/batch_image_download.go:40-41, 59-95`、`backend/cmd/image-delivery/main.go:44` | 换桶、换地域或切 CDN 域名会导致音视频直连签名静默报 `ErrMediaCloudUnavailable`、`image-delivery` 拒绝启动。建议改为从配置动态推导。 | 待修复 |
| **H-05** | `cc_video` 仍将 COS 上传/签名故障吞成 `422 video_input_unavailable`；`video_studio.go` 丢弃具体错误文案；`OpenCCVideo`/数字人将 COS 丢失统一报 `409` 归档中；`handler/digital_human_video.go:41-42` 兜底 503 无日志 | `backend/internal/service/cc_video.go:221-235`、`handler/cc_video.go:51-52, 128-133`、`handler/video_studio.go:686-722, 961-974`、`handler/digital_human_video.go:41-42` | 排查误导、客户端 409 死循环轮询。建议对齐数字人拆分 503 上传失败、透传脱敏文案、区分 409 归档中与 410/503 异常。 | 待修复 |
| **H-06** | 动态视频注册表 5 处硬编码模型/家族白名单且 Go 与 PG SQL 已发生漂移 | `backend/internal/service/{cc_video_registry.go:247-293, cc_video_catalog.go:209-220, video_studio_unified_group.go:38-39}`、`migrations/fork_202612220100_digital_human_video_jobs.sql:14-15, 67-73`、`services/model-dispatch-center/internal/plugins/videocc/{video.go:45, family_policy.go:27}` | PG `video_studio_directory_card` 已缺 `happywan` 与 `dh-*` 通配；新增第四家族或新 `dh-*` 会在 5 处连环报错。建议由注册表能力字段驱动，放宽 DB `CHECK`。 | 待重构 |
| **H-07** | Gateway 视频路由分发遗漏 `dh-*` 且未匹配车道静默 fallback 到 Muse | `backend/internal/server/routes/gateway.go:192-227, 244-305`、`backend/internal/handler/video_studio.go:82, 570-592, 653-665, 747-764` | 新视频车道漏写 `switch` 时会把请求错误转发给 Muse 上游。建议改为车道注册表分发，未知车道 fail-closed 报错。 | 待修复 |

### Medium 优先级（演进场景易踩坑）

| ID | 暗雷描述 | 精确位置 | 影响与建议动作 | 状态 |
| --- | --- | --- | --- | --- |
| **M-01** | Caddy `128MiB` 硬限低于数字资产 `200MiB` 视频上限；`verify_image_route_contract.py` 与 Caddy 发布脚本强绑旧域名 `api.turtleligpt.com` 与窄 matcher | `deploy/aws-candidate/Caddyfile:36-91`、`deploy/verify_image_route_contract.py:21-87, 150-229`、`deploy/sub2api-caddy-config-release.sh:240-242` | 128–200MiB 视频直传边缘 413；域名迁移或加路由规则会被脚本拦截。建议大文件改直传预签名并泛化校验器域名配置。 | 待优化 |
| **M-02** | 蓝绿脚本硬编码旧域名、固定支付 ID、带日期 Upscale Vault 路径，且开启 COS/上海中继强绑 Upscale 开关 | `deploy/sub2api-blue-green-release.sh:238, 407-444, 561-579, 675`、`deploy/sub2api-runtime-guard.sh:722-724`、`deploy/sub2api-server-release.sh:119` | 轮换密钥名、独立用 COS/上海中继或下线旧域名/旧探针模型会卡发布。建议解耦并参数化。 | 待优化 |
| **M-03** | 上海中继单对象上限 `100MB` 低于视频归档 `300MB` / 数字资产 `200MiB`；`fetch-objects` 仅允许 3 种视频容器与 443 端口 | `backend/internal/pkg/shanghaidelivery/{protocol.go:19, fetch.go:41,277-294, fetch_source.go:132,171}` | >100MB 对象静默回退海外直传 COS；`fetch-objects` 仅服务视频直拉。建议按需上调 `MaxObjectBytes`，视频魔数与 443 保留为安全护栏。 | 视需求调整 |
| **M-04** | COS Vault Agent 硬编码 socket 路径且要求 JSON 恰好 2 字段；CDN 签名器强绑 `DeliveryCOSPrefix/` | `backend/internal/repository/{batch_image_delivery_cos.go:36,221,259-260, batch_image_cdn_signer.go:65,131}` | Vault 条目多加任意字段会导致 COS 初始化失败。建议去掉 `len != 2`；`DeliveryCOSPrefix/` 作为统一存储规范保留。 | 待修复 |
| **M-05** | `media_cloud.go:507` 覆写 `UsedBytes` 丢失数字资产配额占用；300MB 归档上限硬编码仅放行 CC/DigitalHuman；Canvas 缺 COS 时静默写 `/tmp` | `backend/internal/service/media_cloud.go:507, 541-544`、`repository/{canvas_audio_assets.go:303-389, canvas_export.go:350-374}` | 配额统计失真；新车道超 100MB 归档失败；多节点下 `/tmp` 落盘会 404。建议修复 507 行覆写并消除静默 `/tmp` 回退。 | 待修复 |
| **M-06** | `sub2-ext` 中 `monitorv3/allowlist_openai.go` 为手工拷贝快照（停在 `gpt-6.2-*`），已与 Core（`gpt-6.3-astra`）漂移；`ext_bridge.modules` 枚举 4 模块 | `services/sub2-ext/internal/monitorv3/{allowlist_openai.go:1,45-180, allowlist.go:79-90}`、`backend/internal/config/ext_bridge.go:47-50` | 新模型在状态页规范化漏匹配。建议改为 Core 下发或共享常量；`ext_bridge.modules` 保留为文档检查项。 | 待修复 |
| **M-07** | CLI 内联媒体 `8MiB` / MIME 校验（缺 `mov`/`m4a`/`ogg`/`flac`/`gif`）与后端 `digital_asset.go`、`media_cloud.go` 不对齐；`asset_type` 需 Go + SQL 双改 | `cli/internal/commands/video_media.go:132-178`、`backend/internal/service/digital_asset.go:16-22`、`migrations/fork_202612202355_*.sql:12` | CLI 与 Web/后端支持格式不一致。建议 CLI 大素材优先走资产上传并对齐 MIME 校验。 | 待优化 |

### Low / 保留为显式文档检查项
- **Body 读取错误统一报 `413`**：`backend/internal/handler/{cli_paid.go:138-140, video_studio.go:261-263}` 未区分 `http.MaxBytesError` 与客户端断连。
- **视频目录未命中统一报 `409/403`**：`backend/internal/handler/video_studio.go:448-456`（CC 报报价变化、CLI 报不可委派），无法区分拼写错与策略暂停。
- **AI 导演模型过滤与思考前缀判断**：`backend/internal/service/{canvas_director_wallet.go:211-255, canvas_director_catalog.go:261-284}`（接入新推理模型家族时需核对）。
- **会员等级 1..6 配额表双处硬编码**：`backend/internal/repository/media_cloud.go:221-238` 与 `service/digital_asset.go:74-90`（调整等级数时需同步）。
- **Gateway 纯文本小上限路由表 & Dispatch PriceWatch `wan/*` 清单**：`backend/internal/server/routes/gateway.go:44-50`、`services/model-dispatch-center/internal/pricewatch/watcher.go:36-70`。

---

## 五、同步更新协议（强制执行）

任何开发者或 AI Agent 完成以下变更时，**必须在同一批次提交中同步更新本文档**（与 `PROJECT_ARCHITECTURE_AND_BRANCHES.md` 分工协同）：
1. **新增功能域 / 子模块 / 独立微服务 / 核心表**：在 **§2 功能分支树** 对应树干下追加精确路径、核心表与部署目标。
2. **新增任何白名单、硬编码校验、环境变量门禁、跨节点依赖或容量上限**：必须写入 **§3 防踩坑联动矩阵** 与 **§4 台账**（优先通过配置/能力注册表泛化，**禁止再私下加未登记的硬编码业务白名单**）。
3. **修复 §4 中的任意暗雷项**：将其移入“已清理”或把状态改为 `✅ 已清理（提交 SHA）`，保持台账与真实代码 100% 一致。
