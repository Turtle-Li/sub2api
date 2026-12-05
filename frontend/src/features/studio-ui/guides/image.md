# Turtle 生图 API 使用指南（AI Skill）

你可以通过 Turtle 标准 HTTP API 替用户调用全部生图模型（GPT Image、Gemini、万相 Wan、即梦 Seedream、Muse、混元等），支持 **全平台批量异步出图 / 2K·4K 自动超分** 与 **单张实时出图**。

- **主接口地址（推荐）**：`{{GATEWAY_V1}}`
- **备用代理地址**：`https://api-proxy.turtleligpt.com/v1`
- **鉴权方式**：请求头携带 `Authorization: Bearer <API Key>`

> **使用说明**
> - **独立交付、不占网页云盘**：通过 API 生成的图片默认**不会出现在网页「生图工作台」列表里，也不会占用个人云盘空间**，请直接由你的脚本或工具保存成图并交付给用户。
> - **2K / 4K 自动超分**：支持超分的模型请求 `2K` / `4K` 规格时，网关会自动完成超分后交付，无需额外调用超分接口。

---

## 一、获取 API Key（只需 1 把 Key 覆盖全部生图模型）

如果当前还没有用户的 API Key，请直接引导用户完成以下两步，然后把 Key 提供给你：

1. 在 Turtle 面板「生图工作台」顶栏点击 **「接入 AI」**，直接点击复制 API Key（尚未创建时会自动创建一把绑定 **`生图` 聚合分组** 的通用 API Key，一把 Key 即可调用所有生图平台模型；也可在左侧 **「API 密钥」** 页面管理）。
2. 让用户按自己习惯的方式提供 Key（直接发在对话框里、填入工具配置或通过环境变量读取均可，无需强迫用户手动操作命令行）。

> **安全约定**：用户的 API Key 仅用于向上述 Turtle 网关地址发起请求；切勿把 Key 写入代码仓库、公开文档或转发给第三方服务，也不要向用户索取网页登录密码或 Cookie。以下示例用 `$TURTLE_API_BASE` 和 `$TURTLE_IMAGE_API_KEY` 表示网关地址与密钥，实际调用时直接带入即可。

---

## 二、支持的生图模型（`生图` 分组）

无论是单次实时接口（`/v1/images/generations`、`/v1/images/edits`）还是批量异步接口（`/v1/images/batches`），**均支持 `生图` 分组内的全部 15 个模型**。具体可用规格（1K / 2K / 4K）、画幅比例与实时单价，可通过 `GET /v1/models` 或 `GET /v1/images/batches/models` 查询：

| 系列 | 模型 ID（精确传值） |
| --- | --- |
| **GPT Image** | `gpt-image-2.6-sunburst`、`gpt-image-2.6-flare`、`gpt-image-2.5-sunburst`、`gpt-image-2.5-flare`、`gpt-image-2` |
| **Gemini** | `gemini-3-pro-image`、`gemini-3.1-flash-image`、`gemini-3.1-flash-lite-image`、`gemini-2.5-flash-image` |
| **万相 Wan** | `wan2.7-image-pro`、`wan2.7-image` |
| **即梦 Seedream** | `doubao-seedream-5-0-pro-260628`、`doubao-seedream-5-0-lite-260128` |
| **Muse / 混元** | `muse-image`、`cn:hunyuan-image-alpha` |

> 提交前请先向用户确认模型、规格、张数与计价；不要根据展示名猜模型 ID，2K/4K 不可用时不要静默降级为 1K。
>
> **协议入口提醒**：绑定 `生图` 聚合分组的 API Key，调用表内全部模型（包括 Gemini 系列）时，**统一使用 `/v1/images/generations`、`/v1/images/edits` 或 `/v1/images/batches`**，由网关按 `model` 自动路由；**切勿**拿 `生图` 分组 Key 调用 Gemini 原生路径 `/v1beta/models/{model}:generateContent`（否则会报 `400 API key group platform is not gemini`）。

---

## 三、方式 A（推荐）：全平台通用 / 批量异步生图接口

适合场景：**使用 `生图` 聚合分组跨全平台出图（1 张或多张皆可）、多图批量并发、2K/4K 批量超分、Gemini Batch**。网关会自动按 `model` 路由到对应平台，并等待整组图片全部超分完成后统一交付，不会因耗时较长而超时断连。

### 1. 查询可用模型、规格与实时报价（免费）

```sh
TURTLE_API_BASE='{{GATEWAY_V1}}'
: "${TURTLE_IMAGE_API_KEY:?请先提供 Turtle 生图 API Key}"

curl --fail-with-body -sS "$TURTLE_API_BASE/images/batches/models" \
  -H "Authorization: Bearer $TURTLE_IMAGE_API_KEY"
```

### 2. 提交生图任务（支持 1 张或多张）

```sh
REQUEST_ID="req-$(date +%s)-001"

curl --fail-with-body -sS "$TURTLE_API_BASE/images/batches" \
  -H "Authorization: Bearer $TURTLE_IMAGE_API_KEY" \
  -H "Content-Type: application/json" \
  -H "Idempotency-Key: $REQUEST_ID" \
  -d '{
    "model": "gpt-image-2.6-sunburst",
    "image_size": "2K",
    "aspect_ratio": "1:1",
    "items": [
      {
        "custom_id": "shot-01",
        "prompt": "阳光洒在极简原木书桌上的拿铁咖啡，电影级质感，浅景深",
        "output_count": 1
      },
      {
        "custom_id": "shot-02",
        "prompt": "同一张原木书桌的俯拍视角，旁边放着打开的笔记本和钢笔",
        "output_count": 1
      }
    ]
  }'
```

**常用字段说明**：
- `model`：必填，见上方模型 ID 表（`provider` 可省略，网关按模型自动路由）。
- `image_size`：画质规格，如 `"1K"`、`"2K"`、`"4K"`（以 `/images/batches/models` 返回的该模型支持列表为准）。
- `aspect_ratio`：画面比例，如 `"1:1"`、`"16:9"`、`"9:16"`、`"3:4"`、`"4:3"` 等。
- `items`：任务条目数组，只生 1 张时传 1 条即可；每条自定义唯一的 `custom_id`、`prompt`、`output_count`。
- **图生图 / 参考图**：
  - 单条参考图：在对应 `item` 中传入 `reference_images: [{"id": "ref1", "mime_type": "image/png", "data": "<纯 Base64，不含 data: 前缀>"}]`。
  - 多条共用参考图：在请求顶层传 `shared_reference_images: [{"id": "ref1", "mime_type": "image/png", "data": "<纯 Base64>"}]`，在 `item.reference_images` 中用 `{"shared_reference_id": "ref1"}` 引用，可省去重复上传体积。
- `Idempotency-Key`：强烈建议每笔任务传入唯一 ID，网络抖动重试时可防止重复扣费和重复下单。

提交成功后会返回任务 ID（`id`，形如 `imgbatch_...`）。

### 3. 轮询状态与下载成图

```sh
JOB_ID="imgbatch_替换为返回的ID"

# 1) 查询任务进度（等待 status 变为 completed）
curl --fail-with-body -sS "$TURTLE_API_BASE/images/batches/$JOB_ID" \
  -H "Authorization: Bearer $TURTLE_IMAGE_API_KEY"

# 2) 查看每张图的明细与状态
curl --fail-with-body -sS "$TURTLE_API_BASE/images/batches/$JOB_ID/items" \
  -H "Authorization: Bearer $TURTLE_IMAGE_API_KEY"

# 3) 获取单图直连下载链接并下载到本地（当 /items 中条目 status 为 "succeeded" 时使用）
DOWNLOAD_URL=$(curl --fail-with-body -sS "$TURTLE_API_BASE/images/batches/$JOB_ID/items/shot-01/download-url" \
  -H "Authorization: Bearer $TURTLE_IMAGE_API_KEY" \
  | python3 -c 'import json,sys; d=json.load(sys.stdin); print(d.get("url",""))')

# 切勿给对象存储直链携带 Authorization 请求头，直接下载到本地（国内直连）
curl --fail -sS "$DOWNLOAD_URL" -o shot-01.png

# 4) 获取归档结果文件链接（当 /items 中条目 status 为 "result_available"，或 /download-url 返回 409 BATCH_IMAGE_ARCHIVE_CLIENT_REQUIRED 时必须使用）
curl --fail-with-body -sS "$TURTLE_API_BASE/images/batches/$JOB_ID/result-files" \
  -H "Authorization: Bearer $TURTLE_IMAGE_API_KEY"
```

#### 结果下载的两种模式（务必按条目 `status` 区分）

先查看 `GET /images/batches/$JOB_ID/items` 返回的条目 `status`：

1. **`status == "succeeded"`**（如 GPT Image、万相、即梦、Muse、混元等任务）：
   - 调用 `GET /images/batches/$JOB_ID/items/{custom_id}/download-url`（带 `Authorization: Bearer ...`），取得返回 JSON 中的短时效直连下载地址 `url`（如链接过期可重新调用该接口刷新，切勿将签名链接打印到公开日志）。
   - **不要携带 `Authorization` 请求头**，直接 `GET` 下载 `url` 即得到高清原图二进制文件（国内直连对象存储，不经网关中转）。
2. **`status == "result_available"`**（常见于 Gemini 批量任务），或请求 `/items/{custom_id}/download-url` 返回 **`409 BATCH_IMAGE_ARCHIVE_CLIENT_REQUIRED`** 时：
   - 说明该批量任务的结果以 **JSONL 归档文件** 托管在对象存储中，网关不代解单图或打包 ZIP，**不要重跑任务**，按以下三步直接取图：
     1. 调用 `GET /images/batches/$JOB_ID/result-files`（带 `Authorization: Bearer ...`），取 `data[].url`（短时效签名链接，过期可重新请求该接口刷新；勿将签名链接打印到公开日志）。
     2. **不要携带 `Authorization` 请求头**，直接 `GET` 下载 `data[].url` 得到 `.jsonl` 文件。
     3. 逐行解析 JSONL，按 `key`（或 `custom_id`）匹配对应条目，从 `response.candidates[].content.parts[]`（或顶层 `candidates`）提取非思考草图（跳过 `"thought": true`）的 `inlineData`（或 `inline_data`），将 `data` 做 Base64 解码并按 `mimeType` 保存为图片：

```python
import base64, json, pathlib, urllib.request

# 1. 下载签名 URL（切勿带 Authorization 头）
with urllib.request.urlopen(signed_url) as resp:
    raw_lines = resp.read().decode("utf-8").splitlines()

ext_map = {"image/png": "png", "image/jpeg": "jpg", "image/webp": "webp", "image/gif": "gif"}
for line in raw_lines:
    if not line.strip():
        continue
    row = json.loads(line)
    cid = row.get("key") or row.get("custom_id") or "output"
    candidates = (row.get("response") or {}).get("candidates") or row.get("candidates") or []
    idx = 0
    for cand in candidates:
        for part in (cand.get("content") or {}).get("parts") or []:
            if part.get("thought") is True:
                continue
            inline = part.get("inlineData") or part.get("inline_data")
            if not isinstance(inline, dict) or not inline.get("data"):
                continue
            mime = (inline.get("mimeType") or inline.get("mime_type") or "image/png").split(";")[0].lower()
            ext = ext_map.get(mime, "png")
            idx += 1
            pathlib.Path(f"{cid}_{idx}.{ext}").write_bytes(base64.b64decode(inline["data"]))
```

> 批量 API 产物默认短期保留（24 小时）供下载，请任务完成后及时拉取到本地。单据中的 `estimated_cost` 为估算、`hold_amount` 为预留、`actual_cost` 为最终实扣。

---

## 四、方式 B：单次实时生图 / 改图（标准 OpenAI 协议）

同样支持 `生图` 分组内**全部 15 个模型**（GPT Image、Gemini、万相、即梦、Muse、混元均可直接传值），适合需要**兼容 OpenAI SDK / 单张实时同步返回**的场景。

### 1. 文生图：`POST /v1/images/generations`

```sh
curl --fail-with-body -sS "$TURTLE_API_BASE/images/generations" \
  -H "Authorization: Bearer $TURTLE_IMAGE_API_KEY" \
  -H "Content-Type: application/json" \
  -d '{
    "model": "gpt-image-2.6-sunburst",
    "prompt": "赛博朋克雨夜东京街头的一家拉面馆，霓虹倒影",
    "n": 1,
    "size": "1024x1024",
    "response_format": "b64_json"
  }'
```

### 2. 图生图 / 改图：`POST /v1/images/edits`

支持单张或**多张参考图（按传入顺序生效）**，并支持通过 `image_size`（`"1K"` / `"2K"` / `"4K"`）和 `aspect_ratio`（如 `"1:1"`、`"3:4"`、`"16:9"`）显式指定输出规格。Gemini 生图模型（如 `gemini-3-pro-image`）调用此接口会**实时同步返回 `b64_json`**（无需等待批量队列与解包 JSONL）：

```sh
curl --fail-with-body -sS "$TURTLE_API_BASE/images/edits" \
  -H "Authorization: Bearer $TURTLE_IMAGE_API_KEY" \
  -F "model=gemini-3-pro-image" \
  -F "prompt=结合图 1 主体与图 2 风格进行精修，保持主体细节不变" \
  -F "image=@./ref1.png" \
  -F "image=@./ref2.png" \
  -F "image_size=2K" \
  -F "aspect_ratio=3:4"
```

> 如偏好 JSON 请求体，也可传 `images: [{"image_url": "data:image/png;base64,..."}, ...]` 按顺序携带多张参考图。

### 3. Python（OpenAI 官方 SDK 示例）

```python
import base64
import os
from openai import OpenAI

client = OpenAI(
    base_url="{{GATEWAY_V1}}",
    api_key=os.environ["TURTLE_IMAGE_API_KEY"],
)

resp = client.images.generate(
    model="gpt-image-2.6-sunburst",
    prompt="极简白色陶瓷花瓶里插着一枝樱花，柔和自然光",
    size="1024x1024",
    n=1,
)

with open("output.png", "wb") as f:
    f.write(base64.b64decode(resp.data[0].b64_json))
```

> **提示**：两种方式均支持分组内全部模型。单张即时返回优先用 `/v1/images/generations`（或 `/edits`）；需要一次并发多张、或追求 2K·4K 超分防超时交付时，推荐用 `/v1/images/batches`。

---

## 五、常见问题排查

| 现象 / 状态码 | 常见原因与处理方式 |
| --- | --- |
| `401 Unauthorized` | 检查 `Authorization: Bearer sk-...` 格式是否正确、Key 是否被禁用或过期。 |
| `403 Forbidden` | 检查该 Key 绑定的分组是否为 `生图`（或对应生图分组），以及账号余额 / Key 配额是否充足。若报 `Error 1010`（Cloudflare UA 拦截），请改用 `curl` / `OpenAI SDK` / `requests` 或在自定义 Python 脚本中设置常规 `User-Agent`；下载 `/download-url` 或 `/result-files` 签出的对象存储链接时切勿携带 `Authorization` 头。 |
| `400 Bad Request` | 检查 `model` 名称是否与 `/v1/images/batches/models` 返回一致，以及 `image_size` / `aspect_ratio` 是否在该模型支持范围内。若报 `API key group platform is not gemini`，说明拿 `生图` 聚合分组 Key 调了 `/v1beta/models/...:generateContent`，改用 `/v1/images/edits`、`/v1/images/generations` 或 `/v1/images/batches` 即可。 |
| `409 BATCH_IMAGE_ARCHIVE_CLIENT_REQUIRED` | 任务已完成且结果以 JSONL 归档在对象存储（条目 `status` 为 `result_available`），**无需重跑**；改调 `GET /v1/images/batches/{id}/result-files` 获取签名链接，无 `Authorization` 头下载 `.jsonl` 后按上文示例 Base64 解码即可。 |
| 批量单超时或网络中断 | **不要换 `Idempotency-Key` 重新下单**，先调用 `GET /v1/images/batches/{id}` 查询原任务进度即可。 |
| 面板查账单 | 登录 Turtle 面板「用量」页，可按创建的 API Key 名称查看每笔明细扣费。 |
