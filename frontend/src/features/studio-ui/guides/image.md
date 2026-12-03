# 生图 API 接入指南（复制给 AI）

你替用户通过标准 API 生成与保存图片。**使用用户在「API 密钥」页面创建、绑定目标生图分组的普通 API Key（`sk-...`）。** 不使用网页 Cookie 或面板 JWT，不把密钥发给模型供应商。

> **独立交付说明**：通过 API 生成的图片默认**不会出现在网页生图工作台列表中，也不会占用网页个人云盘空间**，请直接由客户端或脚本保存到本地或指定存储。无论单次实时接口还是批量异步接口，请求 `2K` / `4K` 均自动走网关统一的超分调度系统，无需另行发起超分单。

## 1. 准备一次 API Key 与网关地址

请引导用户在工作台「接入 AI」弹窗第 1 步里**一键创建 1 把绑定「生图聚合分组」（全平台生图分组）的普通 API Key（`sk-...`）**，或前往面板左侧「API 密钥」页面创建——一把 Key 即可覆盖 GPT Image 2.6 / 2.5 / 2、Gemini、万相、即梦 Seedream、Muse 等全部生图平台，无需为每个平台分别建 Key（如用户只需调用单一平台，也可按需绑定对应独立生图分组）。

**重要安全提示**：请提醒用户**切勿把明文 Key 直接粘贴到聊天框**，而是点击弹窗的「复制 `.env` 行」或「仅复制 Key」，由用户自己写入本地环境变量或项目根目录 `.env` 文件（例如 `SUB2_IMAGE_API_KEY=sk-...`；请确保 `.env` 已加入 `.gitignore`）。下列 `$API` 是唯一接收密钥的网关：

```sh
API='{{GATEWAY_V1}}'
: "${SUB2_IMAGE_API_KEY:?请先在环境变量或 .env 中设置 SUB2_IMAGE_API_KEY}"
curl --fail-with-body -sS "$API/models" -H "Authorization: Bearer $SUB2_IMAGE_API_KEY"
```

根据场景在下面 **两种标准接口** 中选择即可：
- **绑定「生图聚合分组」跨全平台出图 / 多张批量出图 / 批量 2K·4K 出图 / Gemini Batch**：优先用 **方式 B（全平台批量异步接口 `/images/batches`）**，支持只提交 1 张或一次提交多张，自动按 `model` 跨全部生图平台路由，并等整组全部超分完成后统一交付，避免长耗时请求超时。
- **单张 / 少量实时出图或改图**：用 **方式 A（标准 OpenAI 协议 `/images/generations` & `/images/edits`）**，请求完成后直接返回图片（适合 OpenAI 兼容模型或对应独立分组的单张即时出图）。

## 2. 方式 A：单次实时生图 / 改图（标准 OpenAI 协议）

兼容所有生图平台模型（如 `gpt-image-2.6-sunburst`、`gpt-image-2.6-flare`、Gemini、万相等，以 `$API/models` 返回的精确 ID 为准）。仅在用户确认模型、规格与价格后提交：

```sh
# 1) 文生图（标准 OpenAI 协议）
: "${MODEL:?填写模型 id}" "${PROMPT:?填写提示词}"
jq -n --arg m "$MODEL" --arg p "$PROMPT" \
  '{model:$m, prompt:$p, n:1, size:"1024x1024", response_format:"b64_json"}' |
  curl --fail-with-body -sS "$API/images/generations" \
    -H "Authorization: Bearer $SUB2_IMAGE_API_KEY" \
    -H 'Content-Type: application/json' --data-binary @-
```

```sh
# 2) 图生图 / 改图（multipart 上传原图）
: "${MODEL:?填写模型 id}" "${PROMPT:?填写修改要求}" "${IMAGE_FILE:?填写本地图片路径}"
curl --fail-with-body -sS "$API/images/edits" \
  -H "Authorization: Bearer $SUB2_IMAGE_API_KEY" \
  -F "model=$MODEL" \
  -F "prompt=$PROMPT" \
  -F "image=@$IMAGE_FILE"
```

- 直接从返回 JSON 的 `data[].b64_json` 解码落盘（或按返回的 `url` 下载）；不要把 JSON 错误体保存为图片。
- 若请求 `2K` / `4K` 规格，网关会自动完成超分后一并返回最终高清图。

## 3. 方式 B：批量异步生图（全平台通用，整组超分后统一交付）

批量接口**不仅支持 Gemini / Vertex，也同样支持 GPT Image 2.6 / 2.5 / 2、万相、Seedream、Muse 等所有平台**。你只需传入目标 `model` 和多条 `items[]`，网关会自动按模型路由到对应平台并发执行、汇总整组结果；如果选择了 `2K` / `4K`，网关会**等待整组图片全部超分完成**后再把任务置为 `completed` 统一交付。

```sh
# 1) 查询当前 Key 支持批量生图的模型、可用规格与实时报价（免费）
curl --fail-with-body -sS "$API/images/batches/models" \
  -H "Authorization: Bearer $SUB2_IMAGE_API_KEY"
```

```sh
# 2) 提交一笔批量任务（仅在用户确认模型、规格、张数与价格后提交，保留唯一 REQUEST_ID 防重）
: "${MODEL:?填写批量目录中的模型 id}" "${REQUEST_ID:?请保存本单唯一标识}"
jq -n --arg m "$MODEL" '{
  model: $m,
  image_size: "2K",
  aspect_ratio: "1:1",
  items: [
    {custom_id: "shot-01", prompt: "第一张画面描述", output_count: 1},
    {custom_id: "shot-02", prompt: "第二张画面描述", output_count: 1}
  ]
}' |
  curl --fail-with-body -sS "$API/images/batches" \
    -H "Authorization: Bearer $SUB2_IMAGE_API_KEY" \
    -H 'Content-Type: application/json' \
    -H "Idempotency-Key: $REQUEST_ID" --data-binary @-
```

- `provider` 可省略（网关按 `model` 自动匹配对应平台），也可显式传入目录返回的 `provider`。
- 图生图可在单个 item 中传 `reference_images:[{"id":"ref1","mime_type":"image/png","data":"<纯 Base64>"}]`；多条共用参考图时放顶层 `shared_reference_images`，item 内用 `{"shared_reference_id":"ref1"}` 引用（不要传本地路径或 `data:` 前缀）。
- 提交后保存返回的 **`id`（`imgbatch_…`）+ 原 `REQUEST_ID`**，轮询状态直至 `completed` 后及时下载（批量 API 产物默认短期交付保留，不占网页云盘，到期自动清理）：

```sh
# 3) 轮询进度、查看明细、下载成图
curl --fail-with-body -sS "$API/images/batches/$JOB" -H "Authorization: Bearer $SUB2_IMAGE_API_KEY"
curl --fail-with-body -sS "$API/images/batches/$JOB/items" -H "Authorization: Bearer $SUB2_IMAGE_API_KEY"
# 逐张下载成图：
curl --fail -sS "$API/images/batches/$JOB/items/shot-01/content" \
  -H "Authorization: Bearer $SUB2_IMAGE_API_KEY" -o "shot-01.png"
# 或获取归档下载链接（签名 URL 请用无认证头的独立 GET 下载）：
curl --fail-with-body -sS "$API/images/batches/$JOB/result-files" \
  -H "Authorization: Bearer $SUB2_IMAGE_API_KEY"
```

## 4. 费用核对与异常处理

- 提交前先确认模型、尺寸、张数与计价；不要根据显示名猜模型，2K/4K 不可用时不得降为 1K 冒充。
- 批量单中 `estimated_cost` 是估算、`hold_amount` 是预留、`actual_cost` 是最终实扣；面板「用量」页可按对应 API Key 名称查明细账单。
- 超时、限流或回执不明时先查询原任务状态并退避，切勿更换 `Idempotency-Key`、换模型或换 Key 自动补单。401/403 时请检查 Key 是否绑定了有效的生图分组、是否启用及额度状态，不要向用户索取网页登录信息。
