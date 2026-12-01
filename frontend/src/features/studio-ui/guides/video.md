# 生视频 API 调用指南（复制给 AI）

你替用户通过 API 生成、查询和下载视频。**一把生视频 Key，可以使用用户勾选的多个视频渠道；不能生图。** 不使用网页 Cookie 或面板 JWT，也不提交到供应商的原生地址。

## 1. 准备一次，先读模型和报价

用户在「生视频工作台 → AI 调用指南 → 管理生视频 Key」选择有权调用的渠道，创建 Key，保存在 Agent 密钥配置 `SUB2_VIDEO_API_KEY`。不要把真实 Key 写入聊天、Markdown 或日志。只向原网关发送认证头。

```sh
BASE='{{GATEWAY_V1}}/media/video'
: "${SUB2_VIDEO_API_KEY:?请先在 Agent 密钥配置设置视频 Key}"
curl --fail-with-body -sS "$BASE/channels" -H "Authorization: Bearer $SUB2_VIDEO_API_KEY"
```

`data[]` 返回渠道 `id` 与名称。将选中的数值 ID 设为 `CHANNEL`；可以只读查看各渠道支持哪些模型，同一把 Key 不变：

```sh
: "${CHANNEL:?填写目录返回的渠道 ID}"
case "$CHANNEL" in ''|*[!0-9]*) exit 1;; esac
API="$BASE/channels/$CHANNEL"
curl --fail-with-body -sS "$API/models" -H "Authorization: Bearer $SUB2_VIDEO_API_KEY"
```

从 **`data.items[]`** 选精确 `id`，读取 `currency`、`quotes`（默认尺寸：秒数 → 金额）、`size_quotes`（如有，显式尺寸必须使用该尺寸及秒数的报价；缺项即不提交）、`quote_id`、`sizes`、`reference_kinds`、`supports_frames`、`supports_seed`。只报价当前用户实际可用的模型；目录出现不保证上游当时能生成。先让用户确认模型、规格和价格。不要擅自换便宜/昂贵模型或延长时长。

| 模型 | 时长和尺寸 | 素材及可选参数 |
| --- | --- | --- |
| `muse-video` | 渠道自动时长；**省略 `seconds`**。按目录 `default_seconds` 对应的 `quotes` 项报价，不承诺成片实长。`size` 使用目录画幅，或用 `native_size` 描述画幅（不同时给两者）；`resolution` 为画质意图 | `references` 支持图片/视频/音频/PDF，有序，最多 10 个；可选 `extra`、`timeout`（1–600 秒）。不支持强制首尾帧或 `seed`。|
| `minimax/h3` | `seconds` 整数 4–15。**显式 1344×768 的纯文字单仅选 5–15 秒**。`size` 可选目录中的横版、竖版、方形等尺寸 | 可用 `first_frame` + `last_frame` 或 `references`（图片/视频/音频）；不传 `seed`。|
| `minimax/h3-fast` | 整数 5–14 秒；横版 1344×768 或竖版 768×1344 | 同类素材规则，可选整数 `seed`（0–2147483647）。它是独立模型，不是自动兜底。|

若目录实际提供：`kling-video-v3`（可灵 3.0）支持 5–15 秒，使用 `sizes` 中的画幅，可用首帧及配对尾帧，不传 `references`、`seed` 或万相选项。`wan/wan3.0-video`（万相 3.0）支持 2–30 秒，按所选画幅的 `size_quotes[size][seconds]` 报价，可用首尾帧；仅在目录能力允许时传 `seed`、`audio`、`watermark`、`prompt_extend`，这三个开关是 JSON 布尔值。模型未列出就不能调用，不用其他渠道代下单。

参考素材使用 `data:<MIME>;base64,<本地文件的 Base64>`，不是本机路径、网盘地址或上游 URL。`last_frame` 必须与 `first_frame` 配对，首尾帧不和 `references` 混用。单个素材至多 8 MiB；Muse 的请求总计不超过 24 MiB，H3 整个请求不超过 8 MiB（含 Base64 开销）。

## 2. 确认后只提交一单

设置 `MODEL`、`QUOTE`（该模型刚返回的 `quote_id`）、`PROMPT`、本单新建并**先保存**的 `REQUEST_ID`（UUID）。以下需 `jq`。下例只用于 H3 或 Muse：H3 选 5 秒横版，Muse 省略时长。其他模型请先选该模型目录中的尺寸和时长。先核对对应报价。

```sh
: "${MODEL:?填写模型 id}" "${QUOTE:?填写 quote_id}" "${PROMPT:?填写描述}" "${REQUEST_ID:?生成持久保存的 UUID}"
jq -n --arg model "$MODEL" --arg q "$QUOTE" --arg p "$PROMPT" --arg id "$REQUEST_ID" \
  '{request_id:$id,model:$model,quote_id:$q,prompt:$p} + (if $model=="muse-video" then {size:"16:9"} elif ($model=="minimax/h3" or $model=="minimax/h3-fast") then {seconds:5,size:"1344x768"} else error("choose the model-specific size and duration") end)' |
  curl --fail-with-body -sS "$API/jobs" -H "Authorization: Bearer $SUB2_VIDEO_API_KEY" \
    -H 'Content-Type: application/json' --data-binary @-
```

保存 `data.id`、渠道、模型、币种与确认价。报价变化会被拒绝：刷新目录并重新向用户确认。网络中断时先用已保存的 UUID 查原任务；同一任务标识不能改请求内容，不能改投其他渠道。受理或返回 202 **不是** 成片、交付或最终扣费证明。

## 3. 查历史、下载、核对实扣

撤销或更换 Key 前，先下载仍要保留的成片。新 Key 不会接管旧 Key 的任务；撤销不是取消已受理的订单，其原始计费记录仍保留。

```sh
JOB="$REQUEST_ID"
curl --fail-with-body -sS "$API/jobs/$JOB" -H "Authorization: Bearer $SUB2_VIDEO_API_KEY"
curl --fail-with-body -sS "$API/jobs" -H "Authorization: Bearer $SUB2_VIDEO_API_KEY"
curl --fail-with-body -sS "$API/usage" -H "Authorization: Bearer $SUB2_VIDEO_API_KEY"
# 仅当 data.status 为 completed 后，保存到新文件名：
curl --fail -sS "$API/jobs/$JOB/content" -H "Authorization: Bearer $SUB2_VIDEO_API_KEY" -o "video-$JOB.mp4"
```

列表 `data.items[]` / `data.next_cursor` 只查本 Key 在本渠道的任务，翻页传 `?cursor=...`，不会因列表读取生成新片。查询原任务时带退避；Muse 应查询到终态。检查下载字节、时长、可解码性，勿把 JSON 错误保存为 MP4。成片有保留期，请尽快取回。

`charged_amount` / `charged_currency` 是任务已记录的金额/币种；缺失表示未确认。`GET /usage` 返回当前 Key **在这个渠道近 30 天已入账**的 `data.items[]`，按 `model` 和 `currency` 分开，`requests` 是记录数，`charged_amount` 是该组实扣合计。没有记录不代表任务免费。面板「用量 → AI 生视频 #… · 渠道名」也可对账。H3 在提交时预留、按核实的计费时长最终结算；明确失败释放预留。不得按成片播放器的时长自行推算实扣。回执不明、结算待核对、限流、余额不足或登录异常，保留原 ID，不自动重试付费 POST，不索取用户 Cookie，不换 Key、渠道或模型试单。
