import type { PlaygroundPreset } from './types'

/**
 * Long architectural specification (~1,400 tokens) designed to exceed Anthropic/OpenAI
 * minimum prompt cache threshold (1,024 tokens) so users can verify real Prompt Cache
 * writes on turn 1 and cache hits + savings on turn 2.
 */
const LONG_CACHE_SPEC_CONTEXT = `You are a Principal Systems Architect reviewing the following distributed API gateway specification. Answer concisely and cite exact section numbers.

=== DISTRIBUTED AI GATEWAY SPECIFICATION v4.2 ===

Section 1. Ingress & Identity Layer
1.1 Every inbound request passes through L7 TLS termination with HTTP/2 multiplexing, strict request-body memory budgeting (per-request hard cap plus process-wide memory gate), and deterministic correlation ID injection (X-Client-Request-ID generated server-side as UUIDv4; client-supplied correlation headers are never trusted for billing deduplication).
1.2 Authentication resolves API credentials against a two-tier lookup: Redis hot cache with negative-cache abuse throttling and PostgreSQL authoritative fallback. Session-based studio requests never transmit raw secret credentials; instead, they bind a verified JWT subject to an owned numeric key identifier and run the exact same admission pipeline (IP CIDR allowlist/denylist, expiry, quota, subscription window maintenance, and balance verification).
1.3 Conflicting duplicate JSON keys (e.g., duplicate "model", "service_tier", or "reasoning.effort" keys) are rejected prior to route resolution to eliminate parser-differential billing or routing mismatches.

Section 2. Multi-Protocol Routing & Scheduler
2.1 Composite routing groups aggregate heterogeneous upstream accounts across OpenAI, Anthropic, Gemini, and multi-model relay providers. Route resolution selects the concrete target platform and optional upstream model alias before account scheduling.
2.2 Account scheduling evaluates concurrency lease capacity (Redis ZSET with timestamped TTL leases so crashed workers never permanently leak slots), health scores, rate-limit cooldowns, sticky session affinity for prompt-cache locality, and optional paid-fallback reserve pools when primary pools saturate.
2.3 Prompt cache locality is preserved by hashing normalized conversation prefixes + user/key identity into a sticky session token so consecutive turns land on the same upstream account whenever healthy.

Section 3. Streaming Transport & Observability
3.1 SSE streams flush immediately with zero proxy buffering. Upstream request IDs, first-token latency (TTFT), total duration, and token breakdowns (input, output, reasoning/thinking, cache_creation 5m/1h, cache_read) are captured passively from the wire stream without altering semantic deltas.
3.2 Client disconnects do not abort billing accounting on upstream providers that still settle full completion usage; background stream draining captures final usage frames and releases concurrency leases cleanly once upstream completes.
3.3 All usage records are persisted asynchronously via a bounded worker pool with idempotent deduplication keys (request_id, api_key_id) and atomic wallet/subscription ledger updates.

Section 4. Pricing, Prompt Caching & Multipliers
4.1 Token billing applies model-tier pricing (including optional long-context marginal or whole-request tiers), time-of-day peak multipliers, group multipliers, and user-specific rate overrides.
4.2 Prompt Cache accounting passes upstream cache_read_tokens and cache_creation_tokens (5m/1h/12h buckets) transparently into the ledger without inflating cached reads to full input price.
4.3 Savings transparency reports actual cached-read discount using the real settled input unit cost minus cached-read cost multiplied by the effective group/user multiplier.

Section 5. Security, Content Moderation & Audit
5.1 Every generative POST route executes pre-dispatch content moderation and risk-control checks prior to acquiring upstream concurrency slots.
5.2 Administrative mutations write structured audit logs, whereas interactive chat prompts are isolated from management audit tables to protect tenant privacy and prevent audit table bloat.
5.3 Frontend workspaces sanitize all model-generated Markdown and reasoning traces strictly, disabling raw HTML execution and blocking automatic remote image fetches to prevent prompt-injection data exfiltration.

Section 6. Reliability & Cutover Discipline
6.1 Blue-green deployments drain existing HTTP/SSE and WebSocket streams gracefully using connection-safe reverse-proxy cutovers while gating new features behind explicit configuration switches.
6.2 Degradation modes isolate Redis outages (falling back to local bounded leases and fail-safe admission checks) while preserving authoritative PostgreSQL financial invariants.`

export const PLAYGROUND_PRESETS: readonly PlaygroundPreset[] = [
  {
    id: 'coding-refactor',
    titleKey: 'playground.presets.codingRefactor.title',
    descKey: 'playground.presets.codingRefactor.desc',
    badgeKey: 'playground.presets.badges.coding',
    recommendedMode: 'single',
    systemPrompt:
      'You are a staff TypeScript & Go engineer. Give production-grade, concise code with edge-case handling and Big-O analysis.',
    prompt:
      '请帮我用 TypeScript 实现一个支持「最大并发数限制 + 单个任务超时取消（AbortSignal）+ 失败指数退避重试」的异步任务队列 `AsyncPool`，要求类型完整、零外部依赖，并给出关键边界测试点。',
  },
  {
    id: 'prompt-cache-verify',
    titleKey: 'playground.presets.promptCache.title',
    descKey: 'playground.presets.promptCache.desc',
    badgeKey: 'playground.presets.badges.cache',
    recommendedMode: 'single',
    recommendedCache: true,
    systemPrompt: LONG_CACHE_SPEC_CONTEXT,
    prompt:
      '第 1 轮（触发缓存写入）：基于上面的网关架构规范，用 4 个要点总结「为什么系统禁止信任客户端传入的 X-Client-Request-ID 做计费去重，以及如何维持 Prompt Cache 命中率」。',
    followUpPrompt:
      '第 2 轮（验证缓存命中省钱）：继续基于同一份架构规范，列出 Section 4 与 Section 5 中与「透明计费和前端防外泄」相关的 3 条强制安全要求。',
  },
  {
    id: 'ab-coding-battle',
    titleKey: 'playground.presets.abCompare.title',
    descKey: 'playground.presets.abCompare.desc',
    badgeKey: 'playground.presets.badges.compare',
    recommendedMode: 'compare',
    systemPrompt:
      'You are a senior systems engineer. Be precise, structured, and provide runnable code.',
    prompt:
      '我们有一个 Go HTTP 流式代理服务，客户端断开后上游仍需继续读完最后几个 SSE usage 帧完成计费。请写出一个简洁、无 goroutine 泄漏、带上下文超时兜底的 Go 代码片段，并解释关键并发陷阱。',
  },
  {
    id: 'deep-reasoning',
    titleKey: 'playground.presets.deepReasoning.title',
    descKey: 'playground.presets.deepReasoning.desc',
    badgeKey: 'playground.presets.badges.reasoning',
    recommendedMode: 'single',
    systemPrompt:
      'Think step-by-step carefully before answering. Verify edge cases and invariants.',
    prompt:
      '设计一个支持多租户限流 + 租约防泄漏的分布式并发槽位方案（基于 Redis ZSET），分析在「时钟轻微偏移、worker 进程 OOM 崩溃、同一用户双标签页同时请求」三种故障场景下的正确性与恢复策略。',
  },
]
