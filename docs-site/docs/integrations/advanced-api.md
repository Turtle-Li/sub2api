---
id: integrations-advanced-api
title: API 高阶实践：缓存、推理与批量生图
category: 客户端与 API 接入
module: integrations
summary: 面向生产级开发者的 TTAPI 高阶接入手册：Prompt Caching 降本技巧、推理强度调节、Gemini 批量生图 API（/v1/images/batches）规范与重试容错实践。
keywords:
  - Prompt Caching
  - 缓存省钱
  - reasoning_effort
  - 批量生图 API
  - /v1/images/batches
  - shared_reference_images
  - 流式 SSE
  - 退避重试
audience: developer
updated_at: 2026-12-19
ai_kb: true
---

# API 高阶实践：缓存、推理与批量生图

本页汇总生产环境中最能显著**降低成本、提升稳定性**的四大 API 实战技巧，并详解 Gemini 异步批量生图接口规范。

## 一、Prompt Caching 省钱实战

在代码库分析、长系统提示词、多轮 Agent 工具调用场景中，合理利用 Prompt Cache 可大幅降低重复输入 Token 费用。

### 1. Anthropic Claude 显式缓存（`5m` vs `1h`）
- 在不变的长段 System Prompt、工具定义或参考文档末尾添加 `cache_control: { "type": "ephemeral" }`。
- **TTL 选择策略**：
  - **默认 `5m`（5 分钟）**：写入成本更低，适合高频连续对话与单次代码会话。
  - **长效 `1h`（1 小时）**：适合每隔 10–40 分钟就会再次复用的固定知识库/规则前缀。
- **保持前缀稳定**：任何处于缓存断点之前的动态内容（如实时时间戳、随机 UUID）都会导致缓存失效，请把动态变量统一放到消息末尾。

### 2. OpenAI / Gemini 自动前缀缓存
- 只要前导上下文超过模型最小缓存门槛且保持逐字节一致，连续多轮请求会自动命中缓存，无需额外声明。
- 在控制台 [使用记录](https://ttapi.cloud/usage) 中展开请求详情，即可核对「缓存写入 / 缓存读取」Token 数量与节省比例。

## 二、推理强度（`reasoning_effort`）调节

对于支持深度思考的 OpenAI Responses 模型，按任务难度动态调整 `reasoning_effort` 既省钱又提速：

```json
{
  "model": "gpt-5.4",
  "reasoning": { "effort": "medium" },
  "input": "分析这段并发锁代码的潜在死锁路径"
}
```

| 档位 | 速度与费用 | 适用场景 |
| :--- | :--- | :--- |
| **`low`** | 最快、思考 Token 最少 | 文本改写、格式提取、常规问答 |
| **`medium`** | 均衡默认档 | 日常代码开发、接口联调、常规排障 |
| **`high` / `xhigh`** | 深度推理、耗时与思考 Token 较高 | 复杂架构审查、并发竞态定位、算法证明 |

::: info 分组推理倍率
部分分组会按 `reasoning_effort` 档位配置差异化倍率（可在模型广场与使用记录中核对），批量自动化流水线切忌一刀切全部开最高档。
:::

## 三、Gemini 批量生图 API（`/v1/images/batches`）

面向需要一次性异步产出数十至上百张图片（如电商 SKU 批量出图、游戏素材、多场景分镜探索）的开发者，TTAPI 提供标准异步批量生图接口。

### 1. 前置权限与认证
- 仅限绑定已开启 **`allow_batch_image_generation`** 的 **Gemini 分组** API 密钥（非该分组会返回 `403 BATCH_IMAGE_GROUP_DISABLED`）。
- 认证头兼容三种写法（值均为 TTAPI 发放的 API 密钥）：`Authorization: Bearer <KEY>`、`x-api-key: <KEY>`、`x-goog-api-key: <KEY>`。

### 2. 核心接口一览

| 方法与路径 | 用途 |
| :--- | :--- |
| `GET /v1/images/batches/models` | 查询当前分组允许调用的批量生图模型列表 |
| `POST /v1/images/batches` | 提交异步批量作业（强烈建议携带 `Idempotency-Key` 请求头） |
| `GET /v1/images/batches/{id}` | 轮询任务整体状态、成功/失败计数与最终结算金额 |
| `GET /v1/images/batches/{id}/items?limit=500` | 查看各 `custom_id` 子项状态 |
| `GET /v1/images/batches/{id}/result-files` | 完成后获取受控短时结果归档读取能力 |
| `POST /v1/images/batches/{id}/cancel` | 取消尚未完成的批次（已产出的成功项仍计费，剩余冻结额度自动释放） |

### 3. 提交请求体示例与限制

```bash
curl -sS https://api.ttapi.cloud/v1/images/batches \
  -H "Authorization: Bearer $TTAPI_API_KEY" \
  -H "Idempotency-Key: batch-product-20261219-001" \
  -H "Content-Type: application/json" \
  -d '{
    "model": "gemini-2.5-flash-image",
    "task_name": "product-batch-001",
    "image_size": "1K",
    "response_mime_type": "image/png",
    "items": [
      { "custom_id": "img_001", "prompt": "极简哑光白陶瓷咖啡杯，浅灰桌面，柔光商业摄影", "output_count": 1 },
      { "custom_id": "img_002", "prompt": "极简哑光黑金属保温杯，深灰岩板台面，侧逆光摄影", "output_count": 1 }
    ]
  }'
```

- **单批数量上限**：单次作业总预期出图数（`sum(output_count)`）不得超过 **200 张**，每项 `output_count` 为 `1–4`；超过请拆批提交。
- **共享参考图池（`shared_reference_images`）**：如果多个子项复用同一张参考图，可将其放入顶层 `shared_reference_images` 并通过 `shared_reference_id` 引用，大幅压缩 HTTP 上传体积（总请求体须 ≤ **128 MiB**，单张内联参考图 ≤ **10 MiB**）。
- **单向结算**：提交时预冻结额度，作业终态后**只按实际成功生成且可下载的图片张数实扣**，失败或取消部分自动解冻退还。

## 四、生产级稳定性与重试原则

1. **长输出务必开 `stream: true`**：流式 SSE 持续吐出分片与心跳，能有效防止代理或客户端 60s 静默读取超时。
2. **仅对瞬时错误做指数退避重试**：仅在收到 `429`、`502`、`503` 或连接重置时做带抖动的指数退避（例如 `1s → 2s → 4s`，最多 3 次）；遇到 `400`、`401`、`403` 切勿死循环重试。
3. **付费异步任务严禁换键重提**：对批量生图、视频生成、BGM 等写任务提交超时时，先按原 `Idempotency-Key` 或任务列表查询是否已创建，避免产生双份计费。
