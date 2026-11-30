# Codex billing error compatibility

## Problem and local contract

Sub2 rejects a request before forwarding when a subscription window is
exhausted (`USAGE_LIMIT_EXCEEDED`) or a pay-as-you-go wallet has insufficient
balance (`INSUFFICIENT_BALANCE`). The localized Sub2 message must remain in the
response body, and recognized Codex-engine clients must show an actionable
Sub2 prompt instead of
`exceeded retry limit, last status: 429 Too Many Requests`.

For a strictly recognized official Codex client, or an exact
production-observed compatible client listed below, a normal Responses HTTP
request receives HTTP 400 with a UTF-8 `text/plain` body containing the existing
Chinese message verbatim. Subscription exhaustion must use the message
produced by `SubscriptionUsageLimitMessage`, including the current reset-card
count when that lookup succeeds. For example:

```text
订阅每周额度已用完。你当前还有 2 次可用重置次数，请前往「订阅」页面使用后再试。
```

The response also carries `X-Sub2-Error-Code` with `USAGE_LIMIT_EXCEEDED` or
`INSUFFICIENT_BALANCE`. The ops error logger restores its business
classification from this header because the client-facing body is plain text.

Non-Codex clients keep the existing Sub2 response status and top-level
`code`/`message` shape. RPM, concurrency, upstream capacity, API-key quota, and
other 429 paths are outside this adapter.

### Production-observed compatible clients

On 2026-09-14 at 16:30 CST, production rejected an exhausted subscription on
`/responses` with the correct Chinese message and one available reset, but the
request identified itself with the User-Agent prefix `claudian/`. Claudian uses
the Codex retry behavior that discards an ordinary 429 body, so the user still
saw the generic retry-limit error even though the server body was correct.

The billing-only matcher therefore requires the full observed Codex-style
identity shape: a leading `claudian/` product token with a valid three-part
version, a final `(claudian; version)` trailer, and either no `originator` or the
exact value `claudian`. It does not add Claudian to the official Codex identity
set and does not change OAuth, passthrough, client allowlist, or any non-billing
behavior. Embedded tokens such as `Mozilla/5.0 claudian/0.153.4`, lookalikes
such as `claudian_evil/`, malformed versions, missing/mismatched trailers, and
conflicting originators remain excluded.

Codex streaming requests must not commit an SSE heartbeat before the
post-queue billing check. Compact keepalive starts only after that check. The
Responses WebSocket path checks subscription or wallet funding before ingress
admission and once more immediately before `coderws.Accept`; after upgrade it
checks only platform quota, API-key windows, and RPM. This keeps funding
rejections before upgrade even when funding changes between API-key middleware
and the WebSocket handshake.

### WebSocket handshake fallback (2026-11-30)

Read-only production evidence from revision `6edd05806231ac1f286c3353ecd90d10e8b1de75`
at 2026-11-30 09:48 UTC: 16 Responses wallet denials from Desktop engine
`0.171.0-alpha.13.2` returned HTTP 400 with Chinese guidance. Of the 13 request
IDs found in the bounded access log, all 13 were `GET` against the Responses
WebSocket route; three could not be correlated. Different failures can also
produce an exclamation mark; this evidence covers the wallet rejection path.

Loopback tests with the bundled Desktop engine and CLI `0.172.0` both yielded an
empty terminal error when a failed WebSocket handshake's headers arrived 50 ms
before its UTF-8 400 body. Writing them together preserved the message. Returning
426 on the handshake instead produced one authenticated HTTP POST and the full
Chinese terminal `error.message`, without a model call. This establishes the
transport failure, not which release first introduced it.

Pre-merge acceptance on the `5610f1fdb` main base used the patched Sub2 API-key
middleware and an in-memory zero-balance fixture, with no upstream configured.
Each client made one `GET 426` and one authenticated `POST 400`. The Desktop
app-server emitted one terminal error with the original Chinese text and
`willRetry=false`; CLI `0.172.0` printed that text in its normal terminal output.
The Desktop GUI and production edge were not tested.

For official Codex identities only, a `GET` Responses WebSocket handshake
rejected by one of the four allowlisted billing codes now returns HTTP 426,
retaining the same body and `X-Sub2-Error-Code` for diagnostics. The client needs
only the status to fall back, not any part of the handshake body. The ordinary
POST re-runs admission and returns the original 400 advice if still ineligible.
No WebSocket is accepted, no turn was forwarded by the rejected handshake, and
Sub2 does not replay anything. A Codex session that falls back can stay on HTTP
for the rest of that session. Healthy WebSockets, already-upgraded streams,
Claudian, other clients, and non-billing errors retain their previous behavior.

## Fixed upstream reference

- Repository: <https://github.com/openai/codex>
- Revision: `25af12f7e61572b0bc18ddb1008be543b91519b0`
- Tag: `rust-v0.145.0`
- License: Apache-2.0
- Relevant source:
  - `codex-rs/codex-api/src/api_bridge.rs`
  - `codex-rs/codex-api/src/rate_limits.rs`
  - `codex-rs/protocol/src/error.rs`
- Relevant upstream test:
  - `codex-rs/codex-api/src/api_bridge_tests.rs`, test
    `map_api_error_keeps_unknown_400_errors_generic`
  - `codex-rs/core/tests/suite/client.rs`, test
    `usage_limit_error_emits_rate_limit_event`

At this revision, `api_bridge.rs` maps an HTTP 429 to the Codex
`UsageLimitReached` path only when `error.type` is `usage_limit_reached`.
Otherwise it creates `RetryLimitReachedError`, whose display contains only the
status and request ID. `rate_limits.rs` reads `x-codex-promo-message`, and
`UsageLimitReachedError` uses that value in its displayed guidance. Header
values are parsed with `HeaderValue::to_str`, so that promo path cannot carry
the required Chinese text. By contrast, an otherwise unknown HTTP 400 becomes
a non-retryable `InvalidRequest` containing the response body verbatim.

Sub2 therefore uses the narrow plain-text 400 adapter only for recognized
official Codex Responses requests and the two local billing states. This is an
intentional HTTP classification difference made to preserve the requested
Chinese product copy and stop futile retries. No upstream code is copied. A
local runtime probe with Codex Desktop `0.154.0-alpha.6.2` on 2026-09-13
displayed both Chinese messages verbatim, including a two-card subscription
count.

The handshake fallback also uses the official `rust-v0.172.0` reference at
`3d86e43b075adeba2193ec5c22ac92f55afd82e6` (Apache-2.0):

- `codex-rs/core/src/client.rs`: HTTP 426 from WebSocket connection setup
  triggers HTTP fallback, both at preconnect and when opening a turn stream.
  The September revision above also has a 426 fallback.
- `codex-rs/core/tests/suite/client.rs`:
  `provider_auth_command_refreshes_during_websocket_preconnect` exercises a
  426 handshake response followed by an authenticated HTTP stream.
- `codex-rs/codex-api/src/endpoint/responses_websocket.rs`: `map_ws_error`
  maps the handshake response body only when bytes are present and valid UTF-8.
- `codex-rs/codex-api/src/api_bridge_tests.rs`:
  `map_api_error_keeps_other_400_errors_generic` preserves the whole 400 body;
  `map_api_error_distinguishes_http_quota_errors_from_rate_limits` checks
  separate 429 error classifications, not verbatim message display.

## Regression scope

Keep coverage for the pre-forward billing writers and protocol boundaries:

- API-key authentication middleware
- Anthropic-backed Responses handler
- OpenAI Responses handler
- OpenAI Responses WebSocket before protocol upgrade
- streamed Responses queue and compact keepalive before billing recheck

Each must cover subscription exhaustion and insufficient balance, preserve the
non-Codex contract, and assert the Codex status (426 on a rejected official
WebSocket handshake, 400 on HTTP), UTF-8 content type, exact Chinese body,
and `X-Sub2-Error-Code` header. Client recognition must use the
strict official matcher or a documented exact billing-only client prefix or
originator. Embedded tokens in a browser User-Agent must not activate the
adapter. Ops coverage must ensure the header restores the original billing
classification.

## Subscription expiry guidance (2026-09-19)

The adapter also accepts `SUBSCRIPTION_NOT_FOUND` and `SUBSCRIPTION_EXPIRED`.
Authentication uses the former when its active-only subscription query finds no
record, including expired subscriptions. It deliberately does not claim a
confirmed expiry in that case and performs no extra history query:

> 当前分组没有有效订阅，订阅可能已到期或尚未开通，请续费或切换至其他有效订阅分组后重试。

When a loaded authorization snapshot is explicitly expired or has reached its
expiry time, authentication returns `SUBSCRIPTION_EXPIRED` with:

> 订阅已到期，请续费或切换至其他有效订阅分组后重试。

Recognized Codex Responses clients receive the terminal plain-text 400 on HTTP
and business-code header, with the same official-handshake fallback above.
Other clients retain 403 and their JSON
response shape; Gemini uses the same guidance in its native error envelope.
Unexpected subscription lookup failures return 500 `SUBSCRIPTION_LOOKUP_FAILED`
(native numeric code for Gemini) rather than incorrectly asking users to renew.
Usage/billing introspection exemptions remain unchanged. Ops classifies expiry
as a local subscription business limit, including native Gemini Chinese errors.

The fixed Codex revision and test above were rechecked for this extension;
unknown 400 bodies are still preserved as `InvalidRequest`. No upstream code
was copied. This extends the earlier two-state local compatibility contract.
