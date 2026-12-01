# 生图 API 调用指南（复制给 AI）

你替用户通过 API 生图、查历史和保存原图。**一把生图 Key，可以调用创建时勾选的多个授权渠道；不能生视频。** 不使用网页 Cookie、JWT 或视频 Key，不把密钥发给模型供应商。

## 1. 准备一次，免费查目录

用户在「生图工作台 → AI 调用指南 → 管理生图 Key」选择可用渠道，创建一次，把只显示一次的 Key 保存到 Agent 密钥配置 `SUB2_IMAGE_API_KEY`，不要粘贴到聊天或本指南。下列 `$BASE` 是唯一接收密钥的网关。

```sh
BASE='{{GATEWAY_V1}}/media/image'
: "${SUB2_IMAGE_API_KEY:?请先在 Agent 密钥配置设置生图 Key}"
curl --fail-with-body -sS "$BASE/channels" -H "Authorization: Bearer $SUB2_IMAGE_API_KEY"
```

从 `data[]` 读取每个渠道的数值 `id`、`name`，把待查的 `id` 设为 `CHANNEL`，**同一把 Key 不变**：

```sh
: "${CHANNEL:?填写目录返回的渠道 ID}"
case "$CHANNEL" in ''|*[!0-9]*) exit 1;; esac
API="$BASE/channels/$CHANNEL"
curl --fail-with-body -sS "$API/models" -H "Authorization: Bearer $SUB2_IMAGE_API_KEY"
```

可以只读比较各个渠道的 `data[].id`、`provider`、`prices` 和 `capabilities`。Image 2.6 Flare / Sunburst 的 ID 分别是 `gpt-image-2.6-flare` / `gpt-image-2.6-sunburst`；Gemini 使用目录中的精确 ID 与 `vertex` / `gemini_api`。其他模型（例如 `muse-image`）也只使用目录中实际提供的项。不要根据显示名猜模型，不将网页钱包价格套到 API Key。先确认渠道、尺寸、张数、计价单位与费用；若目录没有给出价格，去模型广场核对相应分组，不把缺失当免费。

## 2. 仅在用户同意后提交一单

下面是 1 张 1K 方图示例，需 `jq`。把用户选择的模型、同一目录项的 provider 与提示词写入变量。为一笔创作生成并保留唯一 `REQUEST_ID`；不要用密钥当作任务编号。

```sh
: "${MODEL:?填写目录中的 id}" "${PROVIDER:?填写该条目的 provider}" "${PROMPT:?填写提示词}" "${REQUEST_ID:?请保存本单唯一标识}"
jq -n --arg m "$MODEL" --arg p "$PROVIDER" --arg text "$PROMPT" \
  '{model:$m,provider:$p,image_size:"1K",aspect_ratio:"1:1",items:[{custom_id:"shot-01",prompt:$text,output_count:1}]}' |
  curl --fail-with-body -sS "$API/jobs" -H "Authorization: Bearer $SUB2_IMAGE_API_KEY" \
    -H 'Content-Type: application/json' -H "Idempotency-Key: $REQUEST_ID" --data-binary @-
```

- `image_size`（如 1K/2K/4K）、`aspect_ratio`、`response_mime_type` 由当前渠道/模型决定；只选可用规格。2K 如不可用，不得降为 1K 冒充，也不要另下超分单。
- `items[]` 中每行使用唯一 `custom_id`；每个 `prompt` 可单独指定 `output_count`（默认 1）。`task_name` 可供搜索历史。张数影响费用。
- 图生图：对应 item 可加 `reference_images:[{"id":"ref1","mime_type":"image/png","data":"<原图字节的纯 Base64>"}]`。不要填本地路径、预览链接或 `data:` 前缀；数量和格式以该模型能力为准。
- 多行共用参考图时，在顶层 `shared_reference_images` 放 `{"shared_reference_id":"ref1","mime_type":"image/png","data":"<纯 Base64>"}`，在每个需要它的 item 的 `reference_images` 中以 `{"shared_reference_id":"ref1"}` 引用。`parent_batch_id` 可关联本 Key 的原任务；`metadata` 是可选的字符串键值，不放密钥或私人资料。

## 3. 查历史、取回原图、对账

撤销或更换 Key 前，先下载仍要保留的作品。新 Key 不会接管旧 Key 的任务；撤销不是取消已受理的订单，其原始计费记录仍保留。

提交后保存**渠道 ID + 返回的 `id`（`imgbatch_…`）+ 原请求标识**，使用同一 Key 和渠道。以下 `$JOB` 是任务 ID：

```sh
curl --fail-with-body -sS "$API/jobs/$JOB" -H "Authorization: Bearer $SUB2_IMAGE_API_KEY"
curl --fail-with-body -sS "$API/jobs/$JOB/items" -H "Authorization: Bearer $SUB2_IMAGE_API_KEY"
curl --fail-with-body -sS "$API/jobs?limit=20" -H "Authorization: Bearer $SUB2_IMAGE_API_KEY"
curl --fail-with-body -sS "$API/usage" -H "Authorization: Bearer $SUB2_IMAGE_API_KEY"
```

检查 `success_count`、`fail_count` 和每个 item 的状态。直接交付用 `GET jobs/{id}/items/{custom_id}/content` 保存二进制；归档交付用 `GET jobs/{id}/result-files` 取 `data[].url`，在 `expires_at` 前用**无认证头、无 Cookie 的独立 GET** 下载。JSONL 是清单，不是 PNG：按行匹配任务标识、解码图片 Base64、核对 MIME 和实际尺寸。签名过期重新获取链接，不重下单、不公开签名 URL。

`estimated_cost` 是估算、`hold_amount` 是预留、`actual_cost` 是最终结算；`null` 不是零。`GET /usage` 返回当前 Key **在这个渠道近 30 天已入账**的 `data.items[]`，按 `model` 和 `currency` 分开，`requests` 是记录数，`charged_amount` 是该组实扣合计。没有记录不代表任务免费。面板「用量」也可按 `AI 生图 #… · 渠道名` 查账。读历史不触发生成。超时、限流或回执不明时先查原任务/历史并退避；不得用新幂等键、换模型或换渠道自动补单。401/403 时核对密钥、撤销状态和渠道授权，不向用户索取网页登录信息。
