# TTAPI 公开「画廊」第一期设计契约（PUBLIC_GALLERY_V1）

## 1. 产品定位与核心原则
- **统一命名**：全站导航、路由标题与按钮统一称为 **「画廊」**（英文：`Gallery`），前端路由 `/gallery`（游客免登录可浏览）。
- **仅限本平台真实生成作品**：不开放任意本地文件上传，仅支持从 TTAPI 工作台（视频工坊、生图工坊、无限画布、数字资产库）或 TTAPI CLI 将当前用户真实生成的作品一键发布到画廊。
- **先放后管（免每日人工初审）+ 后台异步发布队列**：因为站内生成已过上游模型安全门禁，作品经后台异步压制与水印处理完成后立即公开（`status='published'`）；同时配备三道零日常维护成本的底线护栏：
  1. **首次确认发布准则**：默认折叠为一行可展开勾选；首次发布必须同意并落库 `gallery_guideline_acceptances(user_id, version='v1')`；后续再次发布免弹窗/免强制勾选。
  2. **举报阈值自动隐藏**：作品详情页提供举报入口，同一作品被 `>= 3` 个不同账号举报时，事务内自动隐藏（`status='hidden_reported'`）。
  3. **管理员一键处置**：支持后台一键下架（`status='removed'`）、设为/取消精选、修正频道与题材标签、封禁/解封恶意用户的画廊发布权限。
- **播放 = 下载（统一带动态品牌水印与快速封面）**：
  - 用户工作台/CLI 下载的个人原片始终无水印；
  - 发布到画廊的公开副本由后台异步 Worker 自动经 FFmpeg 压制为 Web 秒开轻量版（30fps / H.264 CRF 27 / AAC 96k / `+faststart`）、生成轻量化 WebP 封面（限制在 `720×960` 边界盒、质量 75，对齐官方案例 ~15–45 KB 体积）并烧录**双层品牌水印**：
    1. 右下角主水印：`[TTAPI 银白立方体真实图标] TTAPI` + `ttapi.cloud`（**不含“AI 生成”字样**），素材路径 `backend/internal/canvasrender/assets/ttapi_gallery_wm_main.png`；
    2. 动态防裁切副水印：半透明 `TTAPI · ttapi.cloud`（`ttapi_gallery_wm_ghost.png`），视频播放期间每 5 秒温和换位（左上 → 中下 → 右上 → 中上循环），防固定裁剪白嫖。
  - 对象托管在独立 Cloudflare R2 桶 `ttapi-gallery`（`https://gallery-cdn.ttapi.cloud`），目录规范：`case-library/`（官方首页/精选案例）、`community/public/`（用户公开发布作品），上传附带 `Cache-Control: public, max-age=31536000, immutable` 以启用边缘强缓存。前端用户文案不暴露 R2/CDN 等技术词。

## 2. 即梦式两层分类契约
- **一级频道 `channel`**（数据库存储值）：
  - `video`（视频）
  - `image`（图片）
  - `drama`（漫剧 · 短剧）
  - `digital_human`（数字人）
  - `canvas`（工作流画布）
  - *(查询专用聚合频道：`featured` = 精选推荐，返回全部公开作品按官方/精选/热度与最新综合排序)*
- **二级题材标签 `tags`**（每件作品 0–2 个，由系统自动归类，单个 ≤ 16 字符；防用户乱选与选择困难）：
  - 官方规范白名单：`国风仙侠`、`动漫二次元`、`影视短剧`、`电商产品`、`商业广告`、`人像摄影`、`3D 潮玩`、`自媒体爆款`、`治愈风景`、`科幻赛博`、`海报设计`
  - 用户发布表单不再开放手动多选题材标签，由服务端分类器结合标题、说明、提示词与频道自动匹配高置信度题材（泛化测试视频留空 `[]`，干净归入「全部题材」）；管理员可通过管理接口人工修正。
- **自动短标题**：视频工坊与生图工坊生成内容时自动从提示词提炼简短标题（视频落库至 `video_studio_jobs.parameters.title`，并保留私有列 `prompt_summary` 专供画廊发布/自动归类使用），列表卡片直接展示并在发布画廊时默认复用。

## 3. 数据库迁移契约
文件：`backend/migrations/fork_202612292200_public_gallery.sql`
- `gallery_items`：保存公开画廊作品元数据、来源追溯（`source_type`: `video_job` | `image_job` | `canvas_export` | `digital_asset` | `official`；`source_id`）、媒体与封面 URL、水印状态、分类/标签、脱敏作者名、点赞/复刻/举报计数；建立部分唯一索引 `(user_id, source_type, source_id)` WHERE `status IN ('processing', 'published', 'hidden_reported')` 防重复发布。
- `gallery_guideline_acceptances`：记录 `(user_id PRIMARY KEY, version, accepted_at)`。
- `gallery_likes`：记录 `(item_id, user_id, created_at)` 联合主键。
- `gallery_reports`：记录 `(id, item_id, reporter_user_id, reason, detail, created_at)`，唯一约束 `(item_id, reporter_user_id)`。
- `gallery_user_bans`：记录 `(user_id PRIMARY KEY, reason, banned_by, created_at)`。

补充迁移：`backend/migrations/fork_202612301630_gallery_seed_likes.sql`
- `gallery_items.seed_like_count`（`BIGINT NOT NULL DEFAULT 0 CHECK (seed_like_count >= 0)`）：独立记录内部冷启动种子点赞，与真实用户点赞表 `gallery_likes` 隔离；真实用户切换点赞时重算为 `like_count = seed_like_count + (SELECT count(*) FROM gallery_likes WHERE item_id=$1)`，公开接口绝不返回 `seed_like_count`。
补充迁移：`backend/migrations/fork_202612311730_gallery_async_publish.sql`
- `gallery_items`：`status` 约束扩展 `'failed'`，新增异步调度列 `publish_attempts`、`publish_max_attempts`（默认 5）、`publish_next_attempt_at`、`publish_lease_until`、`publish_last_error`、`publish_completed_at` 及部分索引 `gallery_items_processing_due_idx`；`failed` 不占活跃防重唯一索引，允许彻底失败后重新发布。
- `video_studio_jobs`：新增私有列 `prompt_summary TEXT NOT NULL DEFAULT ''`（不随列表接口下发，专供画廊发布与自动题材归类读取）。

## 4. HTTP & CLI 接口契约
### 公开接口（`/api/v1/gallery`，游客可读，可选识别登录态）
- `GET /api/v1/gallery/items`
  - Query: `channel` (`featured|all|video|image|drama|digital_human|canvas`), `tag`, `ratio` (`16:9|9:16|3:4|1:1`), `q`, `sort` (`featured|latest|popular`), `limit` (default 24, max 60), `offset`
  - Response `{ code: 0, data: { items: GalleryItemDTO[], total: number, has_more: boolean, guideline_version: "v1" } }`
  - 注：内置 14 条官方精选种子案例（指向 `https://gallery-cdn.ttapi.cloud/case-library/...`），与数据库社区作品合并呈现（数据库已有同 `public_id` 时以数据库记录为准），确保开箱即有丰富画廊内容。
- `GET /api/v1/gallery/items/:public_id`
- `GET /api/v1/gallery/items/:public_id/download`（同源附件直下，校验 `PublicBaseURL` 或本地托管来源、禁重定向，返回 `Content-Disposition: attachment` 与 `X-Content-Type-Options: nosniff`）
- `POST /api/v1/gallery/items/:public_id/remix`（递增 `remix_count`）

### 用户鉴权接口（`/api/v1/gallery`，需用户 JWT）
- `GET /api/v1/gallery/me/status` → `{ guideline_accepted, accepted_version, current_version: "v1", banned, published_count }`
- `GET /api/v1/gallery/me/items` → 当前用户已发布/已撤回/被隐藏的画廊作品列表
- `POST /api/v1/gallery/publish`
  - Body: `{ source_type, source_id, title, subtitle?, channel, tags?, prompt_public, accept_guidelines? }`
  - 行为（异步入队，毫秒级返回）：校验用户未被禁言 → 校验准则已同意（若未同意且 `accept_guidelines=true` 则落库 `v1`，否则返回 `400 GALLERY_GUIDELINES_REQUIRED`）→ 校验源资产属于当前 `user_id` 且已完成生成 → 规整媒体类型与频道一致性并由服务端自动归类题材标签 → 写入 `gallery_items`（`status='processing'`）并唤醒后台 `GalleryPublishWorker` → 立即返回 `GalleryItemDTO`；后台 Worker 通过 PostgreSQL `FOR UPDATE SKIP LOCKED` 原子租约抢占并受并发槽位限流完成拉片、FFmpeg 压制/水印、720×960 WebP 封面生成、带 `Cache-Control: immutable` 上传 R2 并原子置 `status='published'`；瞬时错误按指数退避自动重试（15s / 45s / 2m / 5m），永久源错或超限落入 `status='failed'`，处理中若用户撤回/被封禁则立即清理已上传对象。
- `DELETE /api/v1/gallery/items/:public_id`（仅作者本人，支持撤回 `processing`/`published`/`failed`，置 `status='withdrawn'`）
- `POST /api/v1/gallery/items/:public_id/like`（切换点赞，返回 `{ liked: bool, like_count: int }`）
- `POST /api/v1/gallery/items/:public_id/report`（Body `{ reason, detail? }`，满 3 人自动置 `hidden_reported`，返回 `{ reported: true, hidden: bool }`）

### 管理员接口（`/api/v1/admin/gallery`）
- `GET /api/v1/admin/gallery/items`（支持 `status` 筛选）
- `POST /api/v1/admin/gallery/items/:public_id/status`（`{ status?: "published"|"removed", is_featured?: bool, channel?: string, tags?: string[] }`）
- `POST /api/v1/admin/gallery/users/:user_id/ban` & `DELETE /api/v1/admin/gallery/users/:user_id/ban`
- **内部自动点赞窄接口（最小细粒度权限 `gallery.auto_like`，不授予上下架或封禁权限）**：
  - `GET /api/v1/admin/gallery/auto-like/candidates`（仅返回 `status='published' AND report_count=0` 的脱敏候选、不可逆 `author_key`、今日种子/真实点赞计数与硬顶配置，非公开 Prompt 始终隐藏）
  - `POST /api/v1/admin/gallery/items/:public_id/seed-like`（幂等增量加赞：`delta ∈ [1, 3]`，事务内校验 `GALLERY_SEED_LIKE_ENABLED`、单作品硬顶与北京时间每日全局硬顶）
  - `DELETE /api/v1/admin/gallery/items/:public_id/seed-like`（单作品一键清零种子赞并写负值审计事件，完整保留真实用户点赞）
  - `GET /api/v1/admin/gallery/auto-like/summary`（今日/7日种子赞与真实赞汇总及最近事件）
  - 独立定时调度脚本与 `systemd timer`/`cron` 模板位于 `deploy/gallery-auto-like/`。

### CLI 路由与命令（`/api/v1/cli/v1/gallery` & `ttapi gallery`）
- `GET /api/v1/cli/v1/gallery/items`（`AccountRead`）
- `POST /api/v1/cli/v1/gallery/publish`（`CanvasWrite` / 或 `VideoCreate|ImageCreate` 对应权限，复用 `GalleryHandler.Publish`）
- `DELETE /api/v1/cli/v1/gallery/items/:public_id`（撤回）
- CLI 命令：`ttapi gallery list`、`ttapi gallery publish --source <type>:<id> --title ... --channel ... [--tag ...] [--hide-prompt] [--accept-guidelines]`、`ttapi gallery withdraw <public_id>`
- 按 `AGENTS.md` 门禁：同步升级 CLI 版本号并通过 `bash cli/check-version-bump.sh` 与 `TestArchitectureGuard`。
