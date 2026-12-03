# 生视频 API 接入指南（复制给 AI）

你替用户通过标准视频 API 生成、轮询和下载视频。**使用用户在「API 密钥」页面创建、绑定目标生视频分组的普通 API Key（`sk-...`）。** 不使用网页 Cookie 或面板 JWT，也不直接提交到供应商原生地址。

> **独立交付说明**：通过 API 生成的视频默认**不会出现在网页视频工作台列表中，也不会占用网页个人云盘空间**。成片有上游短期下载有效期，请在任务完成后及时下载保存到本地或指定存储。

## 1. 准备一次 API Key，确认可用模型

请引导用户在工作台「接入 AI」弹窗第 1 步里**一键创建 1 把绑定「生视频聚合分组」（全平台视频分组）的普通 API Key（`sk-...`）**，或前往面板左侧「API 密钥」页面创建——一把 Key 即可直接通过 `POST /v1/videos` 覆盖 Muse、H3、可灵 3.0、万相 3.0 等全部视频模型，无需为每个视频平台分别建 Key（如用户只需调用单一视频模型，也可按需绑定对应独立视频分组）。

**重要安全提示**：请提醒用户**切勿把明文 Key 直接粘贴到聊天框**，而是点击弹窗的「复制 `.env` 行」或「仅复制 Key」，由用户自己写入本地环境变量或项目根目录 `.env` 文件（例如 `SUB2_VIDEO_API_KEY=sk-...`；请确保 `.env` 已加入 `.gitignore`）。下列 `$API` 是唯一接收密钥的网关：

```sh
API='{{GATEWAY_V1}}'
: "${SUB2_VIDEO_API_KEY:?请先在环境变量或 .env 中设置 SUB2_VIDEO_API_KEY}"
CATALOG=$(curl --fail-with-body -sS "$API/models" -H "Authorization: Bearer $SUB2_VIDEO_API_KEY") || exit 1
printf '%s\n' "$CATALOG" | jq '.data[].id'
```

只使用当前 Key 绑定分组实际返回的模型 ID，提交前先与用户确认模型、画幅、时长与对应分组价格（可在面板「模型广场」核对各分组计价），不要擅自换模型或延长时长：

| 模型 ID | 时长与画幅参数 | 参考素材与可选参数 |
| --- | --- | --- |
| `muse-video` | 渠道自动决定时长，**省略 `seconds`**；画幅传 `aspect_ratio`（如 `16:9` / `9:16` / `1:1`）或原生 `size`，可选 `resolution` | 参考素材传 `images: ["data:<MIME>;base64,..."]`（最多 10 个，支持图片/视频/音频/PDF；整个请求 ≤ 24 MiB）；可选 `extra`、`timeout`（1–600） |
| `minimax/h3` | `seconds`（4–15 整数；纯文 `1344x768` 仅选 5–15）、`size`（如 `1344x768` / `768x1344` / `768x768`） | 可传 `media: [{"type":"first_frame"|"last_frame"|"reference_image"|"reference_video"|"reference_audio","url":"data:..."}]`（首尾帧与参考素材不混用；整个请求 ≤ 8 MiB） |
| `kling-video-v3`（可灵 3.0） | `seconds`（5–15 整数）、`size`（`1280x720` / `720x1280` / `720x720`） | 可传首尾帧 `media: [{"type":"first_frame","url":"data:..."}, {"type":"last_frame","url":"data:..."}]`（整个请求 ≤ 4 MiB） |
| `wan/wan3.0-video`（万相 3.0） | `seconds`（2–30 整数）、`size`（对应分辨率档位尺寸） | 可传首尾帧 `media`，可选 `seed` 与布尔开关 `audio`、`watermark`、`prompt_extend`（整个请求 ≤ 8 MiB） |

- 参考素材统一使用 `data:<MIME>;base64,<本地文件 Base64>`，不要填本机路径、网盘地址或上游 URL；单个素材不超过 8 MiB，`last_frame` 必须与 `first_frame` 配对。

## 2. 确认后提交一单（`POST /v1/videos`）

以下为纯文字生视频示例（需 `jq`）。提交前确认 `MODEL` 在 `$CATALOG` 中可用；`muse-video` 留空 `VIDEO_SECONDS`，其他可选时长模型填写已确认的整数秒数：

```sh
: "${CATALOG:?请先读取模型列表}" "${MODEL:?填写模型 id}" "${SIZE:?填写画幅或尺寸}" "${PROMPT:?填写画面描述}"
BODY=$(printf '%s\n' "$CATALOG" | jq -ce --arg m "$MODEL" --arg size "$SIZE" --arg sec "${VIDEO_SECONDS:-}" --arg p "$PROMPT" '
  first(.data[] | select(.id == $m))
  | if $m == "muse-video" then
      select($sec == "")
      | {model:$m, prompt:$p, aspect_ratio:$size}
    else
      select($sec | test("^[1-9][0-9]*$"))
      | ($sec | tonumber) as $n
      | select($m != "minimax/h3" or $size != "1344x768" or $n != 4)
      | {model:$m, prompt:$p, size:$size, seconds:$n}
    end
') || { printf '%s\n' '模型或参数校验未通过；未下单。' >&2; exit 1; }
printf '%s' "$BODY" | curl --fail-with-body -sS "$API/videos" \
  -H "Authorization: Bearer $SUB2_VIDEO_API_KEY" \
  -H 'Content-Type: application/json' --data-binary @-
```

- 保存返回 JSON 中的任务 ID（`id`，作为下文 `$JOB`）。
- 即使创建请求较慢，也不要重复发起第二次 `POST`；超时或网络抖动时先排查状态，不得换 Key 或换模型自动补单。

## 3. 轮询状态与下载成片

```sh
# 1) 轮询任务状态（退避间隔查询，直至 status 变为 completed 或 failed）
curl --fail-with-body -sS "$API/videos/$JOB" \
  -H "Authorization: Bearer $SUB2_VIDEO_API_KEY"

# 2) 仅当 status 为 completed 后下载成片到本地新文件：
curl --fail -sS "$API/videos/$JOB/content" \
  -H "Authorization: Bearer $SUB2_VIDEO_API_KEY" -o "video-$JOB.mp4"
```

- `queued`、`processing`、`in_progress`、`running` 都表示进行中，不是失败；下载后校验文件大小与可解码性，切勿把 JSON 错误响应保存为 `.mp4`。
- 成片仅在短期有效期内可下载，请在完成后尽快取回。账单可在面板「用量」页按对应 API Key 名称核对；401/403 时请核对 Key 是否绑定了有效的视频分组、是否启用及额度状态，不要向用户索取网页登录信息。
