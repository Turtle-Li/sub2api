# TTAPI 官方文档中心（`docs.ttapi.cloud`）

本目录是 TTAPI 独立全屏文档中心与结构化知识库单一真源（Docs-as-Knowledge-Base），基于 VitePress + Vue 3 构建，完全独立于上游 `frontend/` 与 `backend/` 目录。

## 核心特性

- **独立全屏大视野阅读**：彻底告别旧控制台 iframe 嵌入与乱码 URL，采用语义化干净路由（`cleanUrls: true`）。
- **即梦 + Mintlify 高定双主题**：软炭黑深色 + 纯净浅色双主题、门户大搜索框（`⌘K`）、6 大模块 Bento 卡片、悬停预览多模态案例画廊、点击图片放大灯箱与「复制本页给 AI」按钮。
- **活数据无 CORS 架构**：通过 `functions/live-api/[[path]].ts`（Cloudflare Pages Functions）同源代理并边缘缓存 `/api/v1/catalog`、`/api/v1/model-status`、`/cli/manifest.json`，零改动东京 Core 后端 CORS 配置与生产 Caddyfile；本地/离线预览自动优雅降级。
- **Docs-as-KB 知识库自动产出**：每次 `pnpm run docs:build` 自动校验全部文档 Frontmatter 契约并导出：
  - `docs/.vitepress/dist/kb-chunks.json`（按 H2/H3 语义切片，含锚点 URL 与 `content_hash`，供二期 AI 客服增量入向量库）
  - `docs/.vitepress/dist/kb-faq.json`（结构化高频 Q&A 问答对）
  - `docs/.vitepress/dist/llms.txt` 与 `docs/.vitepress/dist/llms-full.txt`（符合 llmstxt.org 规范）

## 二期 AI 客服与可复用多知识库引擎（零新增服务器）

本工程内置可多项目复用的轻量边缘知识库引擎 `kb-engine/`，运行在 Cloudflare Pages Functions 上，**零新开服务器、零固定月租**：

- **混合检索内核**（`kb-engine/retriever.ts`）：L1 结构化 FAQ 直击 + L2 中英文 CJK Bigram BM25 + 领域同义词扩展 + L3 可选稠密向量 RRF 融合（实测 20 题高频口语评测 `Hit@1 = 100%`，单次检索 `< 1 ms`）。
- **实时事实防幻觉**（`kb-engine/prompt.ts`）：自动识别价格/模型列表/服务状态/CLI 版本意图，实时拉取线上 `/api/v1/catalog`、`/api/v1/model-status`、`/cli/manifest.json` 注入系统上下文。
- **边缘 API**：
  - `POST /api/support/chat`：流式 SSE 问答（直连 TTAPI 自有 OpenAI 兼容模型，未配置密钥时优雅降级为权威文档直出）
  - `GET /api/support/search?q=...`：独立只读混合检索 API，可供其他系统、控制台搜索或 MCP 复用

### Cloudflare Pages 环境变量（启用全自动流式大模型推理）

在 Cloudflare Pages → Settings → Environment variables 中配置以下变量（`TTAPI_SUPPORT_API_KEY` 设为 Encrypted Secret）：

| 变量名 | 示例值 | 说明 |
| :--- | :--- | :--- |
| `TTAPI_SUPPORT_API_KEY` | `sk-...` | 专用限额 API Key（推荐单 Key 设消费上限与限速） |
| `TTAPI_SUPPORT_API_URL` | `https://api.ttapi.cloud/v1/chat/completions` | 默认已指向 TTAPI 主站 |
| `TTAPI_SUPPORT_MODEL` | `gpt-5.4-mini`（或 `gemini-2.5-flash` / `deepseek-chat`） | 响应快、成本低的主力客服模型 |
| `TTAPI_ORIGIN` | `https://ttapi.cloud` | 实时目录与状态页源站地址 |

> 未配置 `TTAPI_SUPPORT_API_KEY` 时，客服抽屉仍 100% 可用，会自动以「毫秒级本地知识库模式」精准召回官方文档摘要与跳转锚点。

### 5 分钟复用到下一个新知识库项目

1. 复制 `kb-engine/` 与 `scripts/export-kb.mjs` 到新项目（或将 `kb-engine/` 抽成共享包）；
2. 在 `kb-engine/profiles/` 新增一份 `project-b.ts`（定义品牌名、同义词表、客服联系方式与实时接口钩子）；
3. 将新项目的 Markdown 文档按 Frontmatter 契约整理后运行 `pnpm run kb:export` 与 `pnpm run kb:eval`，即可零服务器部署上线新一套 AI 客服。

## 本地开发、评测与构建

```bash
cd docs-site
pnpm install

# 本地实时预览（自动同步资产与生成运行期知识包）
pnpm run docs:dev

# 完整生产构建 + 校验并导出全部知识库产物
pnpm run docs:build

# 运行 20 题高频真实用户提问召回率评测
pnpm run kb:eval

# 仅校验文档 Frontmatter 知识库契约
pnpm run kb:validate

# （可选）离线预计算稠密向量包启用 BM25 + 向量 RRF 双路融合
TTAPI_EMBEDDING_API_KEY=sk-... pnpm run kb:embed
```

## 部署至 Cloudflare Pages（绑定 `docs.ttapi.cloud`）

1. 在 Cloudflare Pages 创建项目并关联当前仓库（或通过 Wrangler 直接发布 `docs/.vitepress/dist`）。
2. 构建配置：
   - **Root directory**：`docs-site`
   - **Build command**：`pnpm run docs:build`
   - **Build output directory**：`docs/.vitepress/dist`
   - **Node version**：`>= 20`（建议 `NODE_VERSION=22`）
   - 可选环境变量：`TTAPI_ORIGIN=https://ttapi.cloud`（用于 `functions/live-api/[[path]].ts` 边缘代理目标）
3. 自定义域名绑定 `docs.ttapi.cloud`（Cloudflare DNS 自动添加 CNAME 与 HTTPS 证书，**无需修改东京生产 Caddyfile**）。

## 控制台入口切换建议（上线 `docs.ttapi.cloud` 后）

1. 登录 TTAPI 管理后台「站点设置」，将 **文档链接（`doc_url`）** 设置为 `https://docs.ttapi.cloud`（控制台顶栏、首页与 Key Usage 页将自动跳转至新文档站）。
2. 在后台「自定义菜单」中移除或隐藏原先指向 `/helpcenter` 的窄窗口 iframe 菜单项，彻底消除嵌入割裂感。
3. 如需让历史书签 `/helpcenter` 也自动跳往新站，可按运维变更流程在后续审批窗口中将原 `/helpcenter` 静态页改为引导跳转至 `https://docs.ttapi.cloud/guide/quickstart`。
