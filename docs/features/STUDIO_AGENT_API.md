# 两个工作台的 AI 接入指南与媒体 API

用户入口是工作台列表顶栏中的紧凑按钮「接入 AI」，不单独占用顶部整行高度，也不要求用户认识 “Skill”。弹窗提供前往「API 密钥」页的说明、Markdown 原文预览、「复制给 AI」和「下载 .md」，只替换本部署的公开网关地址；不会创建密钥或发起任务。文件源：[生图](../../frontend/src/features/studio-ui/guides/image.md)、[生视频](../../frontend/src/features/studio-ui/guides/video.md)。

## 授权与接口

- **推荐方式（普通 API Key 直连）**：用户在「API 密钥」页面（`/keys`）创建绑定目标生图分组或生视频分组的普通 API Key（`sk-...`），写入本地环境变量或 `.env` 文件（如 `SUB2_IMAGE_API_KEY` / `SUB2_VIDEO_API_KEY`）。直接请求 `/v1/media/{image|video}/models|jobs|jobs/{id}|...|usage`，使用 `Authorization: Bearer <API Key>`；后端自动按该 Key 绑定的分组校验媒体类型（生图 Key 不可生视频、生视频 Key 不可生图）、分组绑定权限、IP 限制、有效期与额度，无需传渠道 ID。
- **向后兼容（存量专用 Key）**：后端仍保留 `/api/v1/studio-agent/{image|video}` 及 `/v1/media/{image|video}/channels`、`/v1/media/{image|video}/channels/{数值ID}/...` 路由，以便历史签发的 `stm1.` 多渠道密钥继续平稳运行或撤销；普通 API Key 亦可访问 `/channels`（返回自身绑定的单个分组）和匹配自身分组 ID 的 `/channels/{id}/...`。不接受面板 JWT、错误媒体类型的 Key 或只给网页的共享授权。没有经由此路由的任意网关转发。
- 普通用户只可绑定**本来就有权绑定**的分组。生图需要 OpenAI/Gemini 批量生图分组；生视频需要配置允许的 Muse、H3、万相 3.0、可灵 3.0 分组。公开视频组不需要逐人授权；限制公开组的用户仍须有相应授权。网页钱包不要求先建 Key。选到分组不等于已有可用报价：以该分组 `GET /models` 的规格、`quote_id` 和售价为准；Wan 有 `size_quotes` 时按尺寸与时长取价，不能拿默认价替代。

| 操作 | 生图 | 生视频 |
| --- | --- | --- |
| 发现和报价 | `GET /models`，`data[]` 中的精确模型、provider、价格和能力 | `GET /models`，`data.items[]` 的模型、规格、`quotes` 和 `quote_id` |
| 提交 | `POST /jobs`，为同一创作保留 `Idempotency-Key` | `POST /jobs`，保存同一 `request_id`（UUID）和报价；首次受理 `202`，相同意图重读 `200` |
| 列表、原任务 | `GET /jobs`、`GET /jobs/{id}`、`GET /jobs/{id}/items` | `GET /jobs`（`next_cursor`）、`GET /jobs/{id}`；列表仅读本地索引 |
| 文件 | `GET /jobs/{id}/items/{custom_id}/content` 或 `/jobs/{id}/result-files`；外部临时签名地址**不带认证头** | `GET /jobs/{id}/content` 返回原成片字节 |
| 对账 | 两者分别 `GET /usage`：本 Key、本渠道近 30 天已入账的 `data.items[]`，按 `model`、`currency` 分开；无整钱包余额，无跨 Key 汇总。`requests` 为入账记录数。 | 同左 |

每个渠道有一个独立的正数计费身份，不是可在网络使用的密钥。报价、预留、失败释放、按原回执结算仍走既有媒体服务。API 文件和任务只供原绑定读取；网页保留既有会话授权检查。生图面板可查已发生的 Agent 订单，但不会把其内部身份选为网页新单渠道。视频面板列表、详情和画布回显从同一原始回执读实扣，未入账为空而非 0。撤销后旧专用 Key 立即失效，新 Key 不继承旧任务；已受理订单仍由原身份完成对账，历史账本不删除。切换模型、Key 或渠道不是对未知结果的重试办法。

## 维护与发布

生视频指南里的纯文字示例以该 Key 的 `GET /models` 结果构造请求：可选时长传用户确认值，自动时长不传 `seconds`；有分尺寸价表时不得降级使用默认报价。原生历史模型 H3 Fast 不作为专用 Key 的新建选项。`python3 tools/test_studio_video_guide.py` 会用本机 `sh`、`jq` 及假的 `curl` 执行指南原文，不使用真实 Key 或网络。

专用生成和模型目录也遵守媒体管理的停用策略。目录可用进程内展示缓存，同进程配置保存立即失效；其他实例最多一分钟。所有付费提交重新读取当前策略、授权和报价，不从展示缓存扣费。

迁移 `294_studio_agent_keys.sql` 是增量表和索引。升级先按 `deploy/README.md` 对精确制品走既有蓝绿流程；回退应用时保留表、计费身份、使用记录及未完成的 worker，不删账本，不重复调用。目录、管理接口和两个已登录工作台应在同一制品中验收；网页已上线不等于专用 API 已上线。

```sh
cd backend
CI=true go test -count=1 -tags=integration -run 'Test(StudioAgent|VideoStudio|CreativeCanvas|ImageStudioKeys|ImageStudio.*Directory)' ./internal/repository
cd ../frontend
pnpm exec vitest run src/features/studio-ui src/features/video-studio src/features/image-studio src/features/creative-canvas
pnpm run build
```

集成测试使用独立 PostgreSQL/Redis、真实普通用户 JWT、受理和账本，仅生成供应商和返回的媒体是测试替身；不能替代真实 Muse 登录、真实成片或真实阿里超分的生产证据。
