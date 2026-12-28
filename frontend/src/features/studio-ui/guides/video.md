# TTAPI 生视频 API 使用指南（AI Skill）

你可以通过 TTAPI 标准视频 HTTP API 替用户生成、轮询并下载全部主流视频模型（Muse、MiniMax H3、可灵 3.0、万相 3.0 / 2.7 等）。

- **主接口地址（推荐）**：`{{GATEWAY_V1}}`
- **备用代理地址**：`https://api-proxy.ttapi.cloud/v1`
- **鉴权方式**：请求头携带 `Authorization: Bearer <API Key>`

> **使用说明**
> - **独立交付、不占网页云盘**：通过 API 生成的视频默认**不会出现在网页「视频工作台」列表里，也不会占用个人云盘空间**。成片有短期下载有效期，请在任务完成后及时下载保存到本地并交付给用户。

---

## 一、获取 API Key（只需 1 把 Key 覆盖全部视频模型）

如果当前还没有用户的 API Key，请直接引导用户完成以下两步，然后把 Key 提供给你：

1. 在 TTAPI 面板「视频工作台」顶栏点击 **「接入 AI」**，直接点击复制 API Key（尚未创建时会自动创建一把绑定 **`生视频` 聚合分组** 的通用 API Key，一把 Key 即可调用 Muse、MiniMax H3、可灵 3.0、万相 3.0 / 2.7 等全部视频模型；也可在左侧 **「API 密钥」** 页面管理）。
2. 让用户按自己习惯的方式提供 Key（直接发在对话框里、填入工具配置或通过环境变量读取均可，无需强迫用户手动操作命令行）。

> **安全约定**：用户的 API Key 仅用于向上述 TTAPI 网关地址发起请求；切勿把 Key 写入代码仓库、公开文档或转发给第三方服务，也不要向用户索取网页登录密码或 Cookie。

---

## 二、查询可用模型与参数规格

以下示例用 `$TTAPI_API_BASE` 和 `$TTAPI_VIDEO_API_KEY` 表示网关地址与密钥，实际调用时直接带入即可：

```sh
TTAPI_API_BASE='{{GATEWAY_V1}}'
: "${TTAPI_VIDEO_API_KEY:?请先提供 TTAPI 生视频 API Key}"
CATALOG=$(curl --fail-with-body -sS "$TTAPI_API_BASE/models" -H "Authorization: Bearer $TTAPI_VIDEO_API_KEY") || exit 1
printf '%s\n' "$CATALOG" | jq '.data[].id'
```

只使用当前 Key 绑定分组实际返回的模型 ID；下单前先与用户确认模型、画幅、时长与对应分组计价（可在 TTAPI 面板「模型广场」核对各模型价格），不要擅自更换模型或延长时长：

以下为常用模型示例。模型规格、计费档位、素材上限及首尾帧互斥规则以服务端实时目录为准；同协议新模型可动态加入，不限于表内 ID。

| 模型 ID | 时长与画幅参数 | 参考素材与可选参数 |
| --- | --- | --- |
| `muse-video` | `seconds`/`duration`（4–30 整数，默认 6）；画幅传 `aspect_ratio`（`16:9` / `9:16` / `1:1` / `4:3` / `3:4` / `21:9`）或原生 `size`，可选 `resolution`；支持按次或按秒计费（以分组价卡为准） | 参考素材传 `images: ["data:<MIME>;base64,..."]`（最多 10 个，支持图片/视频/音频/PDF，单图/首图作起始帧引导，提示词可用 `@Image1` / `@Video1` / `@Audio1`；网页工作台参考视频单个 ≤ 40 MiB、整次请求 ≤ 60 MiB，公开 API 单文件 ≤ 40 MiB、总素材 ≤ 100 MiB）；上传参考视频时支持 `video_mode: "edit" \| "extend"`（编辑不续拍 / 接尾帧续拍），可选 `extra`、`timeout`（1–600） |
| `minimax/h3` | `seconds`（4–15 整数；纯文 `1344x768` 仅选 5–15）、`size`（如 `1344x768` / `768x1344` / `768x768`） | 可传 `media: [{"type":"first_frame"|"last_frame"|"reference_image"|"reference_video"|"reference_audio","url":"data:..."}]`（首尾帧与参考素材不混用；整个请求 ≤ 8 MiB） |
| `kling-video-v3`（可灵 3.0） | `seconds`（5–15 整数）、`size`（`1280x720` / `720x1280` / `720x720`） | 可传首尾帧 `media: [{"type":"first_frame","url":"data:..."}, {"type":"last_frame","url":"data:..."}]`（整个请求 ≤ 4 MiB） |
| `wan/wan3.0-video`（万相 3.0） | `seconds`（2–30 整数）、`size`（480P / 720P / 1080P 对应尺寸） | 可传首尾帧 `media`，可选 `seed` 与布尔开关 `audio`、`watermark`、`prompt_extend`（整个请求 ≤ 8 MiB） |
| `wan/wan3.0-video-prime`（万相 3.0 高速版） | `seconds`（2–30 整数）、`size`（480P / 720P / 1080P 对应尺寸） | 同万相 3.0，支持文生 / 首帧 / 首尾帧与声音开关 |
| `wan/wan2.7-t2v`（万相 2.7 文生） | `seconds`（2–15 整数）、`size`（720P / 1080P 对应尺寸） | 纯文生视频，不支持参考图/首尾帧 |
| `wan/wan2.7-i2v`（万相 2.7 图生） | `seconds`（2–15 整数）、`size`（720P / 1080P 对应尺寸） | 必传首帧（可选尾帧）`media` |
| `wan/wan2.7-r2v`（万相 2.7 参考生） | `seconds`（2–15 整数）、`size`（720P / 1080P 对应尺寸） | 传参考图 / 参考视频 `media`（最多 5 项） |
| `seedance-2.5`（Seedance 2.5） | `seconds`/`duration`（5–30 整数）、`size`（480P / 720P / 1080P / 4K 六种画幅，实际开放档位以实时目录为准）或 `resolution`+`ratio`/`aspect_ratio`（省略默认 `1280x720`）；按分辨率每秒单价计费 | 旗舰满血全参多模态：首尾帧或参考素材二选一。参考上限为 30 图 + 10 音频 + 10 视频，提示词最高 15,000 字，支持公网 `http(s)://` URL 或 Base64；如需上传真人人脸参考图建议改选 `seedance-2.5-portrait` 或 `seedance-2.5-flash`；4K 档位目前生成失败概率相对较高，失败自动全额退还预扣额度，不产生费用 |
| `seedance-2.5-portrait`（Seedance 2.5（真人人脸免审）） | `seconds`/`duration`（5–30 整数）、`size`（480P / 720P 六种画幅）或 `resolution`+`ratio`/`aspect_ratio`（省略默认 `1280x720`）；按分辨率每秒单价计费 | 真人照片/人脸参考免审核拦截：首尾帧或参考素材二选一。参考上限为 30 图 + 10 音频 + 10 视频（其中参考视频仅支持 720P），提示词最高 15,000 字、公网 URL 与 CC/OpenAI 兼容格式 |
| `seedance-2.5-flash`（Seedance 2.5 Flash） | `seconds`/`duration`（5–30 整数）、`size`（480P / 720P 六种画幅）；按分辨率每秒单价计费 | 2.5 极速高性价比版，原生真人不卡脸：首尾帧或参考素材二选一。参考上限为 10 图 + 5 音频 + 5 视频（其中参考视频仅支持 480P），提示词最高 15,000 字 |
| `seedance-2.0`（Seedance 2.0） | `seconds`/`duration`（4–15 整数）、`size`（720P 六种画幅）；按秒计费 | 经典 2.0 满血版，原生真人不卡脸：首尾帧或参考素材二选一。参考上限为 9 图 + 3 音频 + 3 视频，提示词最高 15,000 字 |
| `seedance-2.0-fast`（Seedance 2.0 Fast） | `seconds`/`duration`（4–15 整数）、`size`（720P 六种画幅）；按秒计费 | 2.0 快速版，原生真人不卡脸：首尾帧或参考素材二选一。参考上限为 9 图 + 3 音频 + 3 视频，提示词最高 15,000 字 |
| `seedance-2.0-mini`（Seedance 2.0 Mini） | `seconds`/`duration`（4–15 整数）、`size`（480P / 720P 六种画幅）；起步价（含 4 秒）+ 续秒加价 | 2.0 轻量入门版，原生真人不卡脸：首尾帧或参考素材二选一。参考上限为 9 图 + 3 音频（不含参考视频），提示词最高 15,000 字 |
| `kling-4.5`（可灵 4.5） | `seconds`/`duration`（4–45 整数）、`size`（480P / 1080P 六种画幅）或 `resolution`+`ratio`/`aspect_ratio`（省略默认 `832x480`）；按分辨率每秒单价计费 | 新一代可灵 4.5：支持文生与首尾帧（最多 2 张图，`first_frame`/`last_frame` 或 1–2 张 `reference_image`，不支持音频/视频参考），支持公网 `http(s)://` URL 或 Base64 |
| `kling-4.5-ref`（可灵 4.5 多图参考） | `seconds`/`duration`（4–45 整数）、`size`（480P / 1080P 六种画幅，省略默认 `832x480`）；起步价（含 4 秒）+ 续秒加价 | 可灵 4.5 多图参考专版：支持上传最多 6 张有序 `reference_image` 锁定角色与场景一致性（不支持首尾帧、音频或视频参考），支持公网 `http(s)://` URL 或 Base64 |

- **即梦 / Seedance 2.0、2.5 全系列：首尾帧与参考素材互斥。** 锁定首尾画面和机位时只传 `first_frame` 和可选的 `last_frame`。多图或音视频参考只传模型支持的 `reference_image`、`reference_voice`、`reference_video`，可在提示词中用「图1作为开场画面」弱引导，不保证锁帧。扁平字段、`media` 和 `input.media` 均遵守此规则；混用返回 HTTP 400，不冻结、不扣费。
- **4K 分辨率提示**：4K 分辨率目前生成失败概率相对较高；若任务生成失败，系统会自动全额退还预扣额度，不产生任何费用。
- 本地素材使用 `data:<MIME>;base64,<本地文件 Base64>`，不要填本机路径或网盘地址；单个素材不超过 8 MiB，`last_frame` 必须与 `first_frame` 配对。

---

## 三、提交视频生成任务（`POST /v1/videos`）

以下为纯文字生视频示例（需 `jq`）。下单前确认 `MODEL` 在 `$CATALOG` 中可用；`muse-video` 可填写 `4–30` 整数秒数（留空默认 6 秒），其他可选时长模型填写已确认的整数秒数：

```sh
: "${CATALOG:?请先读取模型列表}" "${MODEL:?填写模型 id}" "${SIZE:?填写画幅或尺寸}" "${PROMPT:?填写画面描述}"
BODY=$(printf '%s\n' "$CATALOG" | jq -ce --arg m "$MODEL" --arg size "$SIZE" --arg sec "${VIDEO_SECONDS:-}" --arg p "$PROMPT" '
  first(.data[] | select(.id == $m))
  | if $m == "muse-video" then
      select($sec == "" or ($sec | test("^[1-9][0-9]*$")))
      | (if $sec == "" then 6 else ($sec | tonumber) end) as $n
      | select($n >= 4 and $n <= 30)
      | {model:$m, prompt:$p, aspect_ratio:$size, duration:$n}
    else
      select($sec | test("^[1-9][0-9]*$"))
      | ($sec | tonumber) as $n
      | select($m != "minimax/h3" or $size != "1344x768" or $n != 4)
      | {model:$m, prompt:$p, size:$size, seconds:$n}
    end
') || { printf '%s\n' '模型或参数校验未通过；未下单。' >&2; exit 1; }
printf '%s' "$BODY" | curl --fail-with-body -sS "$TTAPI_API_BASE/videos" \
  -H "Authorization: Bearer $TTAPI_VIDEO_API_KEY" \
  -H 'Content-Type: application/json' --data-binary @-
```

- 保存返回 JSON 中的任务 ID（`id`，作为下文 `$JOB`）。
- 即使创建请求较慢，也不要重复发起第二次 `POST`；超时或网络抖动时先排查状态，不得换 Key 或换模型自动补单。

---

## 四、轮询状态与下载成片

```sh
# 1) 轮询任务状态（退避间隔查询，直至 status 变为 completed 或 failed）
curl --fail-with-body -sS "$TTAPI_API_BASE/videos/$JOB" \
  -H "Authorization: Bearer $TTAPI_VIDEO_API_KEY"

# 2) 仅当 status 为 completed 后下载成片到本地新文件
curl --fail -sS "$TTAPI_API_BASE/videos/$JOB/content" \
  -H "Authorization: Bearer $TTAPI_VIDEO_API_KEY" -o "video-$JOB.mp4"
```

- `queued`、`processing`、`in_progress`、`running` 都表示进行中，不是失败；下载后校验文件大小与可解码性，切勿把 JSON 错误响应保存为 `.mp4`。
- 成片仅在短期有效期内可下载，请在完成后尽快取回。账单可在 TTAPI 面板「用量」页按对应 API Key 名称核对；401/403 时请核对 Key 是否绑定了有效的视频分组、是否启用及额度状态。
