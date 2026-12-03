# 工作台 AI 接入指南与标准媒体 API

用户入口是生图/生视频工作台列表顶栏中的紧凑按钮「接入 AI」，不单独占用顶部整行高度。打开弹窗后分两步：
1. **快捷准备普通 API Key（不写入下方指南）**：弹窗自动识别当前用户可用的「生图聚合分组 / 生视频聚合分组」并默认选中，支持一键调用标准 `POST /api/v1/keys` 创建普通 API Key（`sk-...`，与 `/keys` 页面完全互通管理）或直接复用该分组已有活跃 Key，独立提供「复制 `.env` 行」与「仅复制 Key」按钮，明确提示不要把明文密钥直接发到 AI 聊天框；
2. **复制不含密钥的指南给 AI**：下方只读预览与复制/下载按钮仅包含标准协议 Markdown 与环境变量占位符，不含任何明文密钥。文件源：[生图](../../frontend/src/features/studio-ui/guides/image.md)、[生视频](../../frontend/src/features/studio-ui/guides/video.md)。

## 接口收敛与云盘隔离策略

- **对外统一采用标准协议，不额外造套娃接口**：
  - **生图（单次实时）**：标准 OpenAI 协议 `POST /v1/images/generations`、`POST /v1/images/edits`（支持所有生图平台，2K/4K 自动走统一超分调度）。
  - **生图（批量异步）**：全平台通用批量接口 `GET /v1/images/batches/models`、`POST /v1/images/batches`、`GET /v1/images/batches/{id}`、`GET /v1/images/batches/{id}/items`、`GET .../items/{custom_id}/content` / `result-files`。支持 Gemini、Vertex、GPT Image 2.6/2.5/2、万相、Seedream、Muse、WorkBuddy 全平台，按 `model` 自动路由；当选择 2K/4K 时等待整组图片全部超分完成后统一置为 `completed` 交付。
  - **生视频**：标准视频协议 `GET /v1/models`、`POST /v1/videos`、`GET /v1/videos/{id}`、`GET /v1/videos/{id}/content`。
- **网页工作台与 API 调用默认隔离（不刷屏、不占个人云盘）**：
  - 个人云盘配额统计、会员保留期（默认 3–30 天）、COS 归档与超容 FIFO 淘汰，仅针对网页工作台创作的作品（`api_key_id = 0`）。
  - 网页生图画廊（钱包模式）与网页视频列表（`scope=wallet`）默认只展示网页工作台自己的作品，不会被外部 API Key 的高频调用刷屏；批量 API 交付产物使用独立短期交付保留期（默认 24h）自动清理。
- **向后兼容**：后端仍保留既有 `/v1/media/{image|video}/*` 与 `/api/v1/studio-agent/*` 路由，确保已接入该接口的存量调用方或 `stm1.` 密钥平稳运行，但文档不再作为主推接口暴露。

## 验收测试

```sh
cd backend
CI=true go test -count=1 -tags=integration -run 'Test(StudioAgent|VideoStudio|MediaCloud|Membership)' ./internal/repository
cd ../frontend
pnpm exec vitest run src/features/studio-ui src/features/video-studio src/features/image-studio
pnpm run build
cd ..
python3 tools/test_studio_video_guide.py
```
