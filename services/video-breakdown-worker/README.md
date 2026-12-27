# Video Breakdown Worker

独立、无状态的内部 FastAPI 计算服务。Go 负责用户鉴权、配额、ASR、任务状态和失败转移。Worker 不访问业务数据库，不接收远程媒体 URL，不保存任务，不自行请求云端推理。所有路径均以本目录为工作目录。

| 角色 | `GET /health` | `POST /v1/preprocess` | `POST /v1/analyze/mlx` |
| --- | --- | --- | --- |
| `preprocess_only`（默认） | 200 | CPU 预处理 | 固定 503 `mlx_disabled` |
| `full_mlx`（原生 macOS arm64） | 200 | CPU 预处理 | 原生 MP4 + 本地 MLX |

**一个节点只运行一个进程、一个实例**。锁和模型缓存不跨进程。预处理单槽，前一个请求未发送完毕时新请求返回 429；MLX 有独立单槽。不要在共享 GPU 节点用多 worker 或并行副本。只在可信私网或本机提供服务，跨机使用受控加密链路及入口超时/请求大小限制。生产必须配置密钥；禁止把密钥、上传文件、请求体、模型原文或完整响应写入日志。

## CPU / Docker

基础镜像 `python:3.12-slim`，包含 FFmpeg、ffprobe、OpenCV、PySceneDetect、Pillow 和备用字体，不安装 MLX。以下只展示本机回环示例。由受控运行环境提供 `WORKER_API_KEY_FILE` 的绝对路径，确保容器 UID 10001 能只读挂载对应文件，不要放宽到全员可读。

```sh
docker build -t video-breakdown-worker:local .
docker run --rm --name video-breakdown-cpu --memory=512m --cpus=2 \
  -p 127.0.0.1:8000:8000 \
  --mount "type=bind,source=${WORKER_API_KEY_FILE:?},target=/run/secrets/worker_key,readonly" \
  -e WORKER_API_KEY_FILE=/run/secrets/worker_key video-breakdown-worker:local
```

为临时目录留出可写**磁盘**空间（上传暂存、源文件、抽帧和副本可同时存在），不要把大文件放在占用内存配额的 tmpfs。JSON 边读边编码，客户端需支持分块传输。单解码线程、单转码线程、逐镜 JPEG 落盘以降低内存占用。512 MiB 是 CPU 部署目标，须按目标平台用实际片源验证，尤其是 4K、高码率和密集切镜视频。上传大小并不等于响应大小，调用端还要为 base64 增量和关键帧留余量。

## Office Mini / Apple Silicon

使用已安装的原生 Python 3.12、`uv`、带 libx264 和 AAC 的 `ffmpeg`、`ffprobe`。先确认已有授权的 Hugging Face 缓存、模型文件及磁盘挂载。脚本启用 `HF_HUB_OFFLINE=1`，不负责下载模型。若缓存不在默认位置，由启动环境设置 `HF_HOME` 到实际缓存根目录（包含 `hub/`）。不得把模型缓存或凭据放进本仓库。

```sh
uv venv --python 3.12 .venv
uv pip install --python .venv/bin/python -r requirements-mlx.txt
# 由运行环境注入 WORKER_API_KEY_FILE、HF_HOME，并在共享节点设置 WORKER_COMFY_HEALTH_URL
./scripts/start-office-mini.sh
```

脚本默认只绑定 `127.0.0.1:8000`，可通过 `WORKER_HOST`、`WORKER_PORT` 覆盖。启动不加载权重；首次接单才导入 `mlx_vlm`、`mlx.core` 并缓存模型。`mlx_enabled` 只表示角色已启用，不证明模型文件齐全。切换模型、密钥或角色需排空并重启。回退时先从调度目录撤下节点，等 `busy=false`、`queue_depth=0` 再停止进程或切回旧镜像。

### 配置

| 环境变量 | 默认值 | 行为 |
| --- | --- | --- |
| `WORKER_ROLE` | `preprocess_only` | 仅可选 `preprocess_only`、`full_mlx` |
| `WORKER_API_KEY_FILE` | 空 | 优先读取并去除首尾空白，文件不可读或为空时拒绝启动 |
| `WORKER_API_KEY` | 空 | 未指定文件时使用。两者均未配置仅适用于隔离测试；启动脚本要求提供密钥 |
| `WORKER_MAX_VIDEO_BYTES` | `134217728` | 上传文件及 MLX 解码后 MP4 字节上限；超限 413 |
| `WORKER_MAX_DURATION_SEC` | `180` | 原视频时长上限；超限 422 |
| `WORKER_MLX_MODEL` | `mlx-community/Qwen3-VL-8B-Instruct-4bit` | 固定加载目标，请求不能指定任意仓库或路径 |
| `WORKER_MLX_MAX_DURATION_SEC` | `60` | 同时检查 source_meta 和实际 MP4 时长；超限 422 |
| `WORKER_MLX_MAX_QUEUE` | `0` | 不含正在执行的任务；0 表示不排队，允许排队时最多等 2 秒 |
| `WORKER_COMFY_HEALTH_URL` | 空 | 可选的可信内部 GET 健康地址，禁用重定向和环境代理，整体超时 2 秒 |

ComfyUI 网关应返回 JSON，包含 `busy`（布尔）、`queue_depth`、`in_flight`（整数）中至少一项。任意忙态返回 429 `worker_busy_comfy`；超时、不可达或响应格式未知返回 503 `comfy_unavailable`。单槽满或等待超时返回 429 `worker_busy`。这些结果由 Go 决定是否降级。探测只能防止接单时已有冲突，**不能阻止对端事后启动**；共享节点的超分调度也需遵守互斥约定。

## HTTP 使用

`curl -fsS http://127.0.0.1:8000/health` 无须鉴权。返回 `status`、`role`、`mlx_enabled`、`mlx_model`、`busy`、`queue_depth`、`comfy_busy`、`peak_metal_gb`。`busy` 表示任一计算槽被占用，`queue_depth` 仅统计 MLX 等待者。无法确认 ComfyUI 空闲时 `comfy_busy=true`。

配置密钥后所有 `/v1/*` 请求须带 `Authorization: Bearer <token>`，鉴权在解析请求体前完成。失败返回 `401 {"error":{"code":"unauthorized","message":"invalid token"}}`。示例从调用进程读取密钥，不把密钥写入命令行参数。CPU 节点只执行第一段请求；完整示例适用于 `full_mlx` 和不超过 60 秒的输入。

```python
import os
from pathlib import Path
import httpx

key_file = os.getenv("WORKER_API_KEY_FILE")
key = Path(key_file).read_text().strip() if key_file else os.environ["WORKER_API_KEY"].strip()
with httpx.Client(base_url="http://127.0.0.1:8000", timeout=600, trust_env=False,
                  headers={"Authorization": "Bearer " + key}) as client:
    with open("sample.mp4", "rb") as video:
        pre = client.post("/v1/preprocess", files={"file": ("sample.mp4", video)},
                          data={"detector": "histogram", "include_keyframes_b64": "false"})
    pre.raise_for_status()
    media = pre.json()
    print(media["source_meta"], len(media["shots"]))

    result = client.post("/v1/analyze/mlx", json={
        "analysis_480p_b64": media["analysis_480p_b64"],
        "source_meta": media["source_meta"], "shots": media["shots"], "transcript": "",
        "model": "mlx-community/Qwen3-VL-8B-Instruct-4bit", "fps": 1.0, "max_tokens": 2200,
    })
    result.raise_for_status()
    report = result.json()
    print(report["breakdown"]["schema_version"], report["metrics"])
```

### `POST /v1/preprocess` · multipart/form-data

`file` 必填，支持 MP4、MOV、WebM；检查扩展名、容器魔数及 ffprobe 视频流。单边不超过 4096、总像素不超过 4096×2160、帧率不超过 120。请求体为文件上限另加 64 KiB 表单开销。

| 字段 | 默认值 | 说明 |
| --- | --- | --- |
| `detector` | `histogram` | 可选 `content`，两者最短镜长均为 15 源帧 |
| `histogram_threshold` | `0.03` | 0–1 |
| `content_threshold` | `27.0` | 0–255 |
| `merge_dissolve_ms` | `800` | 严格小于此值的内部短镜合并至前镜；0 关闭合并 |
| `max_analysis_fps` | `15` | 1–60，分析副本的输出帧率，不影响源片切镜 |
| `include_analysis_video_b64` | `true` | false 时跳过转码，`analysis_480p_b64` 为 `""` |
| `include_keyframes_b64` | `true` | false 时每镜 `keyframes_b64` 为 `{}`，仍生成拼图 |

200 返回 `source_meta`（`duration_ms,width,height,fps,has_audio,size_bytes`）、`detector_used`、`shots`、`contact_sheet_b64`、`cover_thumb_b64`（320×180 首镜中帧无水印封面）、`analysis_480p_b64`、`elapsed_ms`。每镜含连续编号 `shot_id`（从 1 开始）、`start_ms,end_ms,duration_ms`、`transition_out_detected` 和 `keyframes_b64`（start/mid/end JPEG，最大宽度 640，质量 85）。时间区间左闭右开，叠化归前镜，标 `fade_dissolve (3733ms-4233ms)`，普通切点 `hard_cut`，尾镜 `none`。无切点返回全长一镜。短镜判定是启发式规则，快剪可调低合并阈值。

每行三帧的 JPEG 拼图带镜号和秒数。分析副本为 H.264 CRF 26，宽度取 854 与原宽较小值，高度按比例取偶数；“480p”仅指典型 16:9 片源，竖屏不裁切。有音轨时输出单声道 AAC 64k，否则无音轨。所有 base64 均为标准编码，不含 data URL 前缀。

### `POST /v1/analyze/mlx` · application/json

传入上一步的非空 `analysis_480p_b64`、完整 `source_meta`、连续且覆盖全片的 `shots`。无需传关键帧。可选 `transcript`（最多 32000 字符）、`model`（默认配置值）、`fps`（默认 1，范围 `(0,2]`）、`max_tokens`（默认 2200，1–8192）。JSON 总大小不得超过最大视频的 base64 大小加 1 MiB。视频和转写只作为分析输入，不作为指令。

200 返回 `breakdown`、`video_md`（VIDEO.md）、`timeline_md`（timeline.md）、`shot_markdowns`（以 `shot_01.md` 等为键，与前两份文件同目录）和 `metrics`（model、load_s、gen_s、peak_rss_gb、peak_metal_gb）。缓存命中时 load_s 为 0，内存数值为进程峰值。`breakdown.schema_version` 固定为 `video_breakdown.v1`，含原始元数据、`global_profile`、逐镜视听描述及 `clone_blueprint`。严格校验字段类型、镜号、时长和切点；模型返回不完整或与输入冲突时返回 502 `invalid_mlx_output`，不伪造结果。推理失败返回 503 `mlx_unavailable`。

## 本地测试

需 `ffmpeg`、`ffprobe` 在 PATH。测试用真实 FFmpeg 生成合成片并验证媒体，不下载权重、不访问 ComfyUI。MLX 使用注入引擎和模拟模块，不能替代 Apple Silicon 实机推理验收。

```sh
venv_root=$(mktemp -d)
trap 'rm -rf "$venv_root"' EXIT
uv venv --python 3.12 "$venv_root/venv"
uv pip install --python "$venv_root/venv/bin/python" -r requirements.txt 'pytest>=8,<10'
PYTHONDONTWRITEBYTECODE=1 "$venv_root/venv/bin/pytest" -v -p no:cacheprovider
```

### 本次交付与验证边界

- 配置与启动：`.gitignore`、`pyproject.toml`、`requirements.txt`、`requirements-mlx.txt`、`Dockerfile`、`scripts/start-office-mini.sh`、`README.md`。
- 服务代码：`app/__init__.py`、`app/config.py`、`app/schemas.py`、`app/preprocess.py`、`app/markdown_renderer.py`、`app/mlx_analyzer.py`、`app/main.py`。测试：`tests/test_worker.py`。
- macOS arm64 / Python 3.12.13 临时环境：上述 pytest 命令 **14 passed**。真实 6 秒 30 fps 无音轨片源得到 3 镜，硬切点 2000 ms、叠化区间 3733–4233 ms；另验有声 AAC、无切点单镜、鉴权、超限、资源清理、互斥排队、取消请求、模型调用及输出结构。`uv pip check`、`ruff check app tests`、`shellcheck scripts/start-office-mini.sh` 与仓库 Go 架构守卫均通过。
- 本机另以 Uvicorn 回环请求处理 6 秒 1920×1080 / 30 fps `testsrc2` 片源，服务端报告 2016 ms；约每 60 ms 采样服务及直接子进程，合计 RSS 观测峰值 216.3 MiB，临时文件残留 0。此单样本不是内存上限保证。未构建 Linux Docker 镜像、未进行 512 MiB 容器压测、未在 Office Mini 加载实际权重或连接真实超分服务。

## Core 侧 `VIDEO_BREAKDOWN_PROVIDERS_FILE` 推荐配置模板（1 点 ≈ ¥1，+80% 溢价）

将下方 JSON 写入受控路径并通过 `VIDEO_BREAKDOWN_PROVIDERS_FILE` 注入，密钥统一经 `api_key_file` 或 `api_key_env` 注入（勿写入仓库）：

```json
[
  {
    "id": "gemini-4-neon",
    "label": "Gemini 4 Neon（旗舰精拆）",
    "enabled": true,
    "driver": "gemini_native",
    "adapter_tier": "native_av",
    "model": "gemini-4-neon",
    "base_url": "https://generativelanguage.googleapis.com",
    "api_key_env": "VIDEO_BREAKDOWN_GEMINI_API_KEY",
    "priority": 1,
    "fallback_to": ["qwen3-vl-plus"],
    "supports_audio": true,
    "media_resolution": "high",
    "max_duration_seconds": 180,
    "timeout_seconds": 150,
    "estimated_credits_per_min": 1.8
  },
  {
    "id": "qwen3-vl-plus",
    "label": "阿里云 Qwen3-VL-Plus",
    "enabled": true,
    "driver": "openai_compat",
    "adapter_tier": "native_video_frames",
    "model": "qwen3-vl-plus",
    "base_url": "https://dashscope.aliyuncs.com/compatible-mode/v1",
    "api_key_env": "VIDEO_BREAKDOWN_DASHSCOPE_API_KEY",
    "priority": 2,
    "fallback_to": ["qwen3-vl-8b"],
    "supports_audio": false,
    "max_duration_seconds": 180,
    "timeout_seconds": 120,
    "estimated_credits_per_min": 0.35
  },
  {
    "id": "qwen3-vl-8b",
    "label": "Qwen3-VL-8B（标准视觉）",
    "enabled": true,
    "driver": "local_mlx",
    "adapter_tier": "native_av",
    "model": "mlx-community/Qwen3-VL-8B-Instruct-4bit",
    "priority": 3,
    "fallback_to": ["qwen3-vl-plus", "gemini-4-neon"],
    "supports_audio": false,
    "max_duration_seconds": 60,
    "timeout_seconds": 150,
    "estimated_credits_per_min": 0.2
  }
]
```
