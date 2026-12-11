# Sub2API 独立媒体渲染服务（`sub2-media-render`）部署指南

## 架构定位
为了避免 FFmpeg 1080p 视频合成占用东京主网关（2C2G AWS Lightsail）的 CPU 积分与内存，M3 合成渲染默认解耦到独立的无状态容器 **`sub2-media-render`** 运行：
- **零数据库 / 零对象存储密钥**：Core 在东京完成用户权限校验后，通过单向 HMAC-SHA256 签名将本任务所需素材与渲染配方一次性推送给 `sub2-media-render`，渲染完成后直接返回 MP4 成片并自动清理临时盘。
- **BGM 混音与高潮对齐**：FFmpeg 使用 `qsin` 淡入 / 淡出，零淡入按原曲起播。Core 的高潮对齐配方可选传输 `alignment.energy_curve`，新版渲染器用它在目标入点附近寻找能量低谷；旧配方未带曲线时保留原高潮入点。
- **硬资源隔离**：容器内置 `cpus: 1.5`、`mem_limit: 1280m`、`pids_limit: 128` 与 `768m tmpfs`，即使出现极端输入也绝不影响主网关或同机其他服务。
- **即插即换**：当前优先部署在空闲的硅谷 2C4G（`ykkk-sv`）；后续如导出并发增长，可将本容器迁移至任意 4C8G 节点，Core 仅修改 `gateway.canvas_export.remote_url` 即可平滑切换。

## 构建镜像（在仓库根目录执行）
```bash
docker build -f deploy/media-render/Dockerfile -t sub2-media-render:latest .
```

## 硅谷 2C4G (`ykkk-sv`) 启动示例
1. 生成 32 字节共享密钥写入 `.env`（`MEDIA_RENDER_SECRET=...`，与东京 Core `gateway.canvas_export.remote_secret` 一致）；
2. 启动服务：`docker compose -f deploy/media-render/docker-compose.yml up -d`；
3. 验证健康状态：`curl -s http://127.0.0.1:18092/healthz`（确认 `ffmpeg=true`、`ffprobe=true`、`font_dir=true`）；
4. 通过现有东京 ↔ 硅谷 TLS 1.3 mTLS 隧道暴露该回环端口给东京 Core，并在 Core `config.yaml` 配置：
```yaml
gateway:
  creative_canvas_enabled: true
  canvas_export:
    enabled: true
    mode: "remote"
    remote_url: "http://127.0.0.1:18092" # 实际指向 mTLS 转发本地端口或独立渲染机内网地址
    remote_secret: "<32-byte-shared-secret>"
    max_concurrency: 1
    timeout_seconds: 180
    retention_days: 7
```

## V4 音频分析与 BGM 入点

- `POST /analyze-audio` 与 `/render` 共用渲染密钥和时间窗，HMAC 按 `canvasrender.SignPayload` 计算；签名内容是 **原始音频字节**，不是 multipart 包装。签名通过 `X-Sub2-Render-Timestamp` 和 `X-Sub2-Render-Signature` 传递。仅内网/现有 mTLS 隧道开放。
- 接收原始音频或首个 multipart `file` 部分，上限 32 MiB；和渲染共用并发槽。返回 `duration_ms`、96 点 `energy_curve`、`intro_ms`、`build_ms`、`climax_ms`。旧渲染器不支持分析时 Core 会回退到本地；旧渲染器不能兑现 BGM 入点/高潮对齐，因此上线验收必须同步重建渲染端。
- 排查时只执行本地、隔离的 HMAC 故障/成功和 FFmpeg 合成测试，不将签名密钥或实际用户音频写入日志。
