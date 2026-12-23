# Backend Handler & Video/Media Guardrails

本目录承载 HTTP/Gateway/Studio/CLI 请求入口，是跨通道暗雷最高发边界。

## 红线规则
1. **视频车道显式分发，严禁静默回退 Muse**：新增视频或数字人模型车道时，必须在 `routes/gateway.go`、`handler/video_studio.go`（`studioCreateEndpoint` / `studioReadEndpoints`）和 `middleware/muse_media_policy.go` 显式注册；未知车道必须 fail-closed 返回 `400 unsupported_video_lane`。
2. **错误码与文案脱敏红线**：
   - 区分“私有 COS 未配置”（`422 video_input_unavailable`）与“素材上传/预签名故障”（`503 video_input_upload_failed` + 脱敏诊断日志）；
   - 区分“归档中”（`409`）、“对象永久缺失/已过期或任务失败”（`410`）与“COS 读取临时故障”（`503`）；
   - `studioFailureMessage` 仅透传受审本地错误文案，严禁将原始上游错误串、内网 URL、Token 或 Prompt 直接返回客户端；
   - 确认失败但已拿回执的 CC 任务必须保留 receipt，不可抹成不可追踪态。
3. **禁止硬编码生产存储/域名**：严禁在业务代码中写死 COS 桶名（如 `image-1309919944`）、固定地域 Endpoint 或生产 CDN 域名（如 `img.totools.cn`），全部由运行时配置推导（受 `architecture_guard_test.go` 机械校验）。
4. **同步台账**：新增路由契约、限制或白名单时，同一提交同步更新 `docs/operations/PROJECT_FEATURE_TREE_AND_GUARDRAILS.md`。

## 改动后必跑校验
```bash
cd backend
go test -race -tags=unit -count=1 ./internal/handler -run 'Test(DigitalHuman|CCVideo|VideoStudio)'
go test -race -count=1 ./internal/server/routes -run 'Test(ArchitectureGuard|GatewayDigitalHuman|CLI)'
```
