# 工作台 AI 接入指南与标准媒体 API

用户入口是生图/生视频工作台列表顶栏中的紧凑按钮「接入 AI」，不单独占用顶部整行高度。打开弹窗后采用紧凑两步卡片（不展示冗长 Markdown 原文，不要求用户操作命令行或 `.env`）：
1. **准备 API Key（独立复制，绝不写入 Skill 指南）**：弹窗使用工作台同源玻璃下拉组件 `LiquidSelect` 自动识别当前用户可用的「生图 / 生视频」聚合分组并默认选中，支持一键调用标准 `POST /api/v1/keys` 创建普通 API Key（`sk-...`，与 `/keys` 页面完全互通管理）或直接复用该分组已有活跃 Key，提供单一清爽的「复制 Key」与显隐按钮，用户可按需发给 AI 或填入客户端；
2. **发送 Skill 给 AI**：提供「复制 Skill 指南」主按钮与「下载 .md」（`turtle-image-skill.md` / `turtle-video-skill.md`）按钮，内容为纯标准协议 Turtle Skill Markdown，不含任何明文密钥与内部项目名。内置默认文件源：[生图](../../frontend/src/features/studio-ui/guides/image.md)、[生视频](../../frontend/src/features/studio-ui/guides/video.md)。全权管理员可在后台「生图与视频管理」页点击 **「编辑 AI 指南」** 直接在线修改或恢复默认（`GET/PUT /api/v1/admin/media-studio/agent-guide`，存 `settings` 表 `studio_agent_guide_{image|video}`，带 `expected_revision` 乐观锁），无需重新发版；弹窗打开时通过现有 `GET /api/v1/studio-agent/:kind/settings` 随 `guide_markdown` 字段按需下发并替换 `{{GATEWAY_V1}}`，未配置或读取失败时回退内置默认模板。

## 接口收敛与云盘隔离策略

- **对外统一采用标准协议，不额外造套娃接口**：
  - **生图（方式 A 推荐，全平台批量异步）**：`GET /v1/images/batches/models`、`POST /v1/images/batches`、`GET /v1/images/batches/{id}`、`GET /v1/images/batches/{id}/items`、`GET .../items/{custom_id}/download-url` / `result-files`。支持 GPT Image 2.6/2.5/2、Gemini、万相、即梦 Seedream、Muse、混元全平台，按 `model` 自动路由；当选择 2K/4K 时等待整组图片全部超分完成后统一置为 `completed` 交付。
  - **生图（方式 B，单次实时 OpenAI 协议）**：标准 OpenAI 协议 `POST /v1/images/generations`、`POST /v1/images/edits`（兼容 OpenAI SDK，2K/4K 自动走统一超分调度）。
  - **生视频**：标准视频协议 `GET /v1/models`、`POST /v1/videos`、`GET /v1/videos/{id}`、`GET /v1/videos/{id}/content`（支持 Muse、MiniMax H3、可灵 3.0、万相 3.0 / 3.0 高速版 / 2.7 文生·图生·参考生）。
- **网页工作台与 API 调用默认隔离（不刷屏、不占个人云盘）**：
  - 个人云盘配额统计、会员保留期（默认 3–30 天）、COS 归档与超容 FIFO 淘汰，仅针对网页工作台创作的作品（`api_key_id = 0`）。
  - 网页生图画廊（钱包模式）与网页视频列表（`scope=wallet`）默认只展示网页工作台自己的作品，不会被外部 API Key 的高频调用刷屏；批量 API 交付产物使用独立短期交付保留期（默认 24h）自动清理。
- **向后兼容**：后端仍保留既有 `/v1/media/{image|video}/*` 与 `/api/v1/studio-agent/*` 路由，确保已接入该接口的存量调用方或 `stm1.` 密钥平稳运行，但文档不再作为主推接口暴露。

## 验收测试

```sh
cd backend
CI=true go test -count=1 -tags=integration -run 'Test(StudioAgent|VideoStudio|MediaCloud|Membership)' ./internal/repository
cd ../frontend
npx vitest run src/features/studio-ui src/features/video-studio src/features/image-studio
npm run build
cd ..
python3 tools/test_studio_video_guide.py
```
