# Sub2API · 原始分项约束与历史账本

> 2026-12-13 从本工作树 [AGENTS.md](../AGENTS.md) 原文归档，以下路径相对仓库根。按主题追溯原约束，先核当前项目文档与更严格红线。历史状态、旧授权和命令不是新操作依据；遇冲突先停下核实。

---

# Sub2API project operations

## Project architecture, branches, and decoupling ledger

- **LIVE PRODUCTION SPLIT (Phase 3 Core slimming completed)**: `echo`, `rewards` (checkin / farm / lottery / minigames / 75-card collection), `channel_monitor_v3`, and `shop` (products / SKUs / fulfillments / notifications / Daypass actions) run exclusively on the standalone Silicon Valley microservice **`services/sub2-ext/`** (`ykkk-sv`), fronted by Tokyo Core's `ext_bridge` over TLS 1.3 mTLS. Retired Core local implementations, `CardCollectionService`, `ShopNotificationService`, `backend/internal/shopaction/`, and the 4 `shop_*` Ent schemas have been **removed** from `backend/` (non-`ext` routes fail closed with `503 MODULE_MOVED_TO_EXT`). Tokyo Core retains only SPA UI, authoritative payments/refunds/bonus-credit ledger/prober, `/internal/v1/*` narrow APIs, Core→Ext callbacks, and `ext_bridge` routing.
- Before starting work on `shop`, `rewards`, `channel_monitor_v3`, `services/sub2-ext`, `ext_bridge`, architecture, branches, or any production deployment, read `docs/operations/PROJECT_ARCHITECTURE_AND_BRANCHES.md` — especially **§4 Module Ledger** and **§6 Developer Change Routing & Dual-Host Release SOP** (exact directory ownership, `git archive` build for `ykkk-sv`, and GitHub Actions blue-green deploy for Tokyo).
- **Production release branch iron law (MANDATORY)**: **NEVER deploy any development, feature, or worktree branch directly to production. ONLY `main` (`fork/main`) is allowed as the production release branch.** Before pushing to `fork/main` or triggering any production deployment (Tokyo Core `sub2api-production-deploy.yml` or Silicon Valley `sub2-ext`), ALWAYS check the local `main` branch (e.g. `/Users/lijiayu/auto_work/sub2 api/sub2api-src`) and merge **all** committed tasks on local `main` into `main` / `fork/main` first — never release only your own task while leaving other committed `main` tasks behind.
- **Mandatory update rule**: After completing every milestone, branch/commit batch, migration verification, or production cutover, update `docs/operations/PROJECT_ARCHITECTURE_AND_BRANCHES.md` (§3 commits/branches, §4 module status table, and §1/§5/§6 if scope changed) so future conversations immediately see accurate live state.
- **Slimming gate**: Never remove remaining Core narrow internal APIs, authoritative billing/payment/ledger/prober services, or historical SQL migrations in `backend/migrations/`.

## Membership titles

- See `docs/features/MEMBERSHIP_LEVELS.md` for the versioned admin tier catalog, approved initial thresholds, historical recharge basis and manual precedence. The self endpoint and member UI reveal only the current tier and next open goal; keep the full catalog admin-only. Reference concurrency is descriptive: never copy it into account limits.
- Claude owns the membership center's visual design. The owner assigned the low-key daily shell (one badge on the avatar, neutral sidebar and dashboard) to Gemini Neon. Keep Codex's role to business contracts, integration and verification against the actual app shell.

## Shop product catalog and SKU

- **Live microservice ownership**: Production `shop` business logic (product/SKU CRUD, fulfillments, encryption, notifications, automatic actions, Daypass receiver client, and the 4 `shop_*` tables) runs exclusively in **`services/sub2-ext/internal/shop/` + `services/sub2-ext/internal/shopaction/`** on Silicon Valley (`ykkk-sv`). Core's retired local shop implementation, `ShopNotificationService`, and 4 `shop_*` Ent schemas have been removed in Phase 3; Tokyo Core (`backend/` + `frontend/`) owns only the SPA UI, `payment_orders` / payment gateways / refunds, `POST /api/v1/shop/orders` checkout bridge, auth/Step-Up middleware, `ext_bridge` proxying, and `/internal/v1/shop/*` narrow APIs. Before editing or releasing any shop change, check `docs/operations/PROJECT_ARCHITECTURE_AND_BRANCHES.md` §6.
- Read `docs/features/SHOP_UNIFIED_SKU_20261108.md` before changing shop product
  configuration, SKU selection/pricing or automatic delivery. It records pinned
  references, migration 274 and the paired DeepSeek receiver protocol. Preserve
  historical snapshots and version-zero binding digests. Configured checkouts
  require a server-resolved SKU ID; prices and entitlements come from the catalog.
- For order delivery layout, inline guides and manual account-copy options, also
  read `docs/features/SHOP_ORDER_DELIVERY_PRESENTATION_20261108.md`. Individual
  copy is explicit, default-off and purchase-snapshotted; automatic keys use raw copy.
  This is live with receiver guard.5.3 and app `fafcdfb1a`; product3 has saved
  SKUs. Recovery must understand explicit SKU bindings and retain all data.
  Both automatic recovery slots now use that compatible image; never promote
  a pre-SKU binary or restore an old database.

## Model availability status

- **Live microservice ownership**: Production `channel_monitor_v3` status/incident APIs, 3 config/category/component tables, and snapshot aggregation run in **`services/sub2-ext/internal/monitorv3/`** on Silicon Valley (`ykkk-sv`); Tokyo Core retains `group_probes` execution, `/mode`, Redis snapshot serving, and `/internal/v1/monitor/v3/*` sync endpoints. See `docs/operations/PROJECT_ARCHITECTURE_AND_BRANCHES.md` §6 before changing or deploying.
- Before changing public/model availability, component history, incidents or
  monitor mode V3, read `docs/features/MODEL_AVAILABILITY_STATUS.md` for pinned
  source/test references and local privacy, authorization and statistics rules.
  Anonymous publication is opt-in; no samples or stale data must remain unknown.
  Publish only explicitly added public groups; the public catalog is the admin
  candidate list. Preserve removed model/name choices with checks paused.
- For the independent status module, homepage status section and scheduled checks,
  also read `docs/features/MODEL_AVAILABILITY_GROUPS.md`. Keep synthetic checks
  separate from user traffic and preserve exact group admission and slot claims.
  Shared checks require the same nonempty public account pool and an independent
  enabled source; followers remain disabled for execution. Preserve own request
  failures and never inherit cache or timing measurements. Public cards omit
  check frequency and source identities; these details belong in the admin editor.
  Public OpenAI cards score final account/gateway/upstream faults, not caller or
  download errors or slow TTFT. Do not change the diagnostic ignore list to tune them.

## WorkBuddy Hunyuan image batches

- Read `docs/features/WORKBUDDY_IMAGE_PROVIDER_20261107.md` and its pinned
  upstream before changing the adapter. Preserve exact realm/model identities,
  explicit readiness modes (verified single attempt or accepted native retry),
  no Sub2 unknown-attempt replay and existing account egress, concurrency and
  settlement. Official-runtime mode preserves automatic gateway updates and
  explicitly accepts possible extra upstream quota consumption.

## Native Wan and Seedream image batches

- Read `image-provider-bridge/README.md` and `SOURCE_MANIFEST.json` before changing
  the native adapters. They reuse VSO revision `4edef85ab3716fd43989b4a49561a148ba500d93`.
  Preserve original HTTP/policy cores, exact catalog mappings, shared account
  admission, stdin-only secrets and no replay after uncertain submission.
  The optional Python runtime defaults disabled; installation is separate from activation.

## Muse video and batch images

- Before changing public `muse-video` or `muse-image`, read
  `docs/features/MUSE_PUBLIC_VIDEO.md` for the pinned native contract, task
  ownership, media URL boundary and settlement policy. A Muse key must not
  inherit another provider's models through the Image Studio catalogue.
  Dedicated Muse keys and native Muse accounts are media-only; never route
  their prompts through Chat, Responses, Messages or Codex WebSockets.
  Its Model Plaza display provider is independent of the OpenAI API platform;
  retain group visibility and distinguish per-request, per-image and per-second prices.

- Before changing `muse_images` / `muse-image`, read
  `docs/features/MUSE_BATCH_PROVIDER_20261107.md` for the pinned native Muse task
  contract, exact mapping, one-reference limit, resumable receipt and billing rules.
  Reuse the original sequential batch lifecycle; never retry an ambiguous POST.

## GoodPut H3 video

- Read `docs/goodput-h3-video.md` before changing the H3 adapter or
  provisioning a GoodPut account. Scope public submissions to the approved
  dedicated H3 wallet group. Keep exact model IDs, same-key task ownership,
  background settlement and the verified cost ceiling. Never replay an
  ambiguous paid request.

## HiAPI Seedance video

- Read `docs/hiapi-seedance-video.md` before changing routing, scope or billing.
  Keep the exact Mini model and exclusive wallet group isolated from Ark and
  H3. Settle successful tasks independently of reads and never replay an
  uncertain paid submission. Drain HiAPI holds before rollback.

## Session video workspace

- For video model/price reads, prewarming after edits, live grants and paid quote rechecks, see `docs/features/VIDEO_STUDIO_PRICE_DIRECTORY.md`. Share base cards only, not a user's final quote or access.

- For the unified image/video directory, right-hand policy and price editors and optional WorkBuddy/Wan routing, read `docs/features/MEDIA_STUDIO_MANAGEMENT_20261122.md`, `docs/features/WORKBUDDY_VIDEO_ROUTING_20261122.md` and `docs/goodput-wan-video.md`. A deployment does not authorize changing any group, price or provider.
- For both workspaces' copyable Markdown guides, multi-channel media keys, job ownership and posted prices, read `docs/features/STUDIO_AGENT_API.md`. A panel-only sharing grant is never an Agent API grant.
- Read `docs/features/VIDEO_STUDIO_20261120.md` and `docs/features/VIDEO_STUDIO_GALLERY_20261121.md` (real output frames, private cache and submitted parameters) before changing the session catalogue, receipt index, image handoff or video UI. The newer `docs/features/VIDEO_STUDIO_WALLET_CONTROLS.md` owns group-paid zero-key sessions, the parameter matrix, picker and video details. Keep explicit workspace-only sharing separate from public keys, never replay a paid POST or poll providers while listing history. Historical bearer work keeps its original binding. The owner assigns frontend design and implementation to an external client, not Codex.

## Creative canvas

- Read `docs/features/CREATIVE_CANVAS_INTEGRATION.md` for the opt-in private board API, revision/ownership checks, and offline tests; `docs/features/CREATIVE_CANVAS_OPEN_SOURCE_20261121.md` pins the upstream sources, tests and licenses. Preserve Gemini's design (`docs/features/CREATIVE_CANVAS_20261121.md`), original studio media access, and explicit group-paid submissions. For chained shots, pinned take inputs, legacy-client protection and offline UI acceptance, see `docs/features/CREATIVE_CANVAS_CONTINUATIONS.md`. Never send a paid request from a board read, save, restore or edge. No deployment is implied by a merge.

## Image Studio integration

- For the isolated Shanghai delivery node on the former image-site 4C8G host,
  read `deploy/shanghai-image-delivery/README.md`. Preserve old-site and
  Daypass workloads, private scope, stable COS receipt and write fence, and
  the AWS task/ledger authority. The worker is not a release or video origin.
- For group-based image administration, read
  `docs/features/IMAGE_STUDIO_ADMIN_20261107.md`. Reuse group/account updates,
  preserve shared non-image allowlist rules, and distinguish configuration
  availability from a real provider probe. WorkBuddy policy is an atomic
  account-extra update; never modify its official updater or verified flag.
- For the session-authenticated image workspace, read
  `docs/features/IMAGE_STUDIO_SESSION_API_20261107.md` and
  `frontend/src/features/image-studio/UPSTREAM.md` before editing. The latter
  pins the UI reference, executed source modules and intentional host adapters.
  Preserve server-owned tasks, per-key ownership and the existing single ledger.
  Catalogue prices, item-level gallery paging and thumbnail cache limits are in
  `docs/features/IMAGE_STUDIO_GALLERY_OPTIMIZATION_20261108.md`; keep originals
  explicit and recheck owner/key/output lifecycle before serving cached previews.
  Persistent previews and historical backfill additionally follow
  `docs/features/IMAGE_STUDIO_PERSISTENT_THUMBNAILS_20261108.md`: reuse existing
  job/item rows, fence writes before deletion, and never replay generation.
  Entry metadata cache, incremental reads, equivalent Gemini aliases and restored
  group-priced Image admission follow
  `docs/features/IMAGE_STUDIO_CATALOGUE_CACHE_20261109.md`; cached display never
  authorizes generation and conditional reads must recheck current admission.
  The Gemini 4 card/picker refinement and corrected native Antigravity invocation
  are recorded in `docs/features/IMAGE_STUDIO_GEMINI4_UI_20261109.md`.
  For eligible-key loading, Gemini output-token conversion and native per-model
  CNY tariffs/activation, read
  `docs/features/IMAGE_STUDIO_LOAD_AND_NATIVE_PRICES_20261108.md`.
  For paid results awaiting delivery or settlement, read
  `docs/operations/IMAGE_STUDIO_DELIVERY_RECOVERY_20261121.md`. Repair the
  existing delivery, not generation; preserve staged bytes, holds and claims
  until the original deadline and ledger rules can be applied.

## Codex Responses billing errors

- Before changing Codex balance or subscription errors, read
  `docs/operations/CODEX_BILLING_ERROR_COMPAT_20260913.md`. Preserve the
  Chinese HTTP error and pre-upgrade, billing-only WebSocket fallback.

## Codex OAuth relay Fast compatibility

- Before changing CPR relay billing declarations or usage-list Fast badges, read
  `docs/features/CPR_FAST_COMPAT_20261105.md` for the pinned upstream contract,
  opt-in scope, public API downgrade protection and Free Fast accounting.

## Gemini omitted output limits

- Gemini compatibility requests must preserve an omitted output limit through
  the intermediate Anthropic shape. Read
  `docs/bugs/backend/BUG-20261104-gemini-implicit-output-limit.md`; retain real
  Claude defaults and explicit client limits. Do not lower thinking to work
  around this bug.

## Upstream release integration

- Read `docs/operations/UPSTREAM_V0229_20261212.md` for the v0.2.29 integration.
  Preserve `extra.openai_codex_oauth_relay` alongside upstream's custom-URL
  `extra.openai_ignore_default_service_tier_downgrade`, keep CPR API-key
  `auto_reset_credit` eligibility and 5h/7d trigger controls in both backend and
  `EditAccountModal`, enforce GPT-6.3 persistent ceiling across explicit Compact
  fallbacks, validate active `configuration_update` effort values, and keep
  Core Go `1.27.5` + `wire` `go.sum` checksums intact.

- Read `docs/operations/UPSTREAM_V0228_20261208.md` for the v0.2.28 integration.
  Preserve Wave 1 settlement and strict WS replay, Team-aware admission and
  funding, opt-in Composite pools and compression, and the fork's local-first
  payment cancellation. Keep all three `243_*` migration files unchanged.

- Preserve the opt-in OpenAI secondary account restriction, forwarding guards,
  isolated affinity, and restricted startup flags during upstream merges. See
  `deploy/standby/README.md`; never install an unrestricted upstream image on
  a configured secondary or bypass its post-primary release checks.

- Read `docs/operations/UPSTREAM_V0227_20261202.md` for the v0.2.27 update.
  Keep retirement-fence Lua writes and standby pool isolation alongside MGET
  diff-skip cache writes; preserve synchronous Muse/async-image/Attachment
  Gateway externalize moderation, post-selection batch-image/Gemini moderation
  hooks, admin `FullPrompt` evidence, paid-fallback HTTP/2 reset-retry exclusion
  and WS replay boundaries, and admin Excel currency alignment.

- Read `docs/operations/UPSTREAM_V0224_20261120.md` for the v0.2.24 update.
  Retain media body limits before ingress parsing, fixed-egress metadata-only
  snapshots, and explicit client/account cache TTL precedence.
  For pooled Responses WS, end a CPR-generated `upstream_unavailable` only on
  verified terminal evidence; preserve delayed usage and never replay a visible failure.

- Read `docs/operations/UPSTREAM_V0223_20261118.md` for the v0.2.23 update.
  Keep the channel Ultra Fast multiplier independent from currency and time
  bands, and carry Anthropic 5m/1h usage without collapsing the OpenAI
  30m/12h buckets or the actual versus billable image usage split.

- Read `docs/operations/UPSTREAM_V0222_20261117.md` for the v0.2.22 merge,
  migrations and AWS release path. Preserve gateway-owned paid reserves,
  settlement currency and media contracts when changing cache TTL billing.
  Current auth snapshots use version 29. MCP and group UltraFast are opt-in.

- Read `docs/operations/UPSTREAM_V0219_20261029.md` for the pinned upstream
  source, additive migrations and merge contracts. Preserve transaction-owned
  cache publication, local image delivery/billing caps, paid-reserve markers,
  fixed egress and explicit AWS releases. Auth snapshots use version 26 because
  local and upstream version 25 have different layouts. Regenerate Ent/Wire
  after schema merges instead of accepting merged positional generated code.

## Account daily request quotas

- Before changing account daily call limits, read
  `docs/features/ACCOUNT_DAILY_REQUEST_LIMIT.md`. Keep counters independent of
  money, reuse billing deduplication and daily reset settings, and preserve
  upstream failover and ambiguous batch submission protections.

## Account idle keep-alive

- Before changing idle account retention tests, read
  `docs/features/ACCOUNT_IDLE_KEEPALIVE.md`. Reuse scheduled tests, opt in per
  account (default 48 idle hours), preserve shared admission and durable claims,
  and keep synthetic successes separate from customer billing. Disable idle plans
  before rolling back to a binary that does not understand their inactivity gate.

## Channel model pricing

- For all-platform channel display sync, group allowlist candidates and GPT
  image pricing, read `docs/features/OPENAI_CHANNEL_CATALOG.md`. Discover from
  bound accounts only, honoring the mapped model family; do not seed global
  defaults. Only a saved preview reconciles manual display rows. Preserve
  skipped groups, legacy GPT snapshots, routing, prices and account bindings.
- For authored-currency defaults, native Kimi CNY quotes and group-rate previews,
  read `docs/features/CHANNEL_PRICING_AUTOFILL_20261025.md`. Preserve strict model
  identification, in-flight manual edits and group-card priority. Live K3.1 Pass
  configuration and reversal are in `deploy/KIMI_K31_CHANNEL_20261025.md`.

## Upstream v0.2.18 integration

- For the October 23 merge, read `docs/operations/UPSTREAM_V0218_20261023.md`.
  Keep scheduler memo invalidation compatible with atomic protected/deleted
  account retirement, compatibility-stream draining with local usage dispatch,
  account quota denomination, and existing image/upscale/batch capabilities.

## Paid fallback accounts

- Before changing paid reserve selection, forwarding admission, usage attribution,
  or controlled tests, read `docs/features/PAID_FALLBACK_PHASE1_20261022.md`.
  HTTP and WebSocket share one policy. Keep reserves excluded from ordinary
  scheduling when disabled. Policy applies to all authenticated users in selected
  groups, with no API-key allowlist. Ordinary recovery overrides reserve affinity;
  provider-owned continuations must reconnect instead of extending paid use.
  Disable the policy to stop spending, rather than clearing account tags.
  Preserve tags and usage history on rollback; older binaries cannot isolate
  tagged reserves. Live tests use exclusive test groups, keys and accounts.
  Latest release and completed DeepSeek acceptance are recorded in
  `docs/operations/PAID_FALLBACK_MANAGEMENT_RELEASE_20261022.md`.

## Multi-model provider accounts

- For OpenCode / Command Code / Cline binding to model-provider groups, read
  `docs/operations/MULTI_MODEL_ACCOUNT_GROUPS_20261009.md`. Preserve mapped-model
  family checks, native forwarding identity, group billing/quota attribution,
  and the separate Google-native Gemini account pool.

## Image 2.5 upscale

- Before changing Image 2.5 2K/4K generation, batch result storage, the Office
  Mini upscale client, or its Vault/runtime mounts, read
  `docs/operations/IMAGE_25_UPSCALE_20260928.md`. For paid Mini failover, read
  `docs/operations/IMAGE_UPSCALE_ALIYUN_FALLBACK.md` (pinned VSO/SDK sources,
  exact Vault profile, one-shot processing and rollout gate). Preserve the 1K bypass,
  requested-tier billing, shared bounded limiter, per-item batch failure and
  memory-only bearer contract.

## Payment catalog and reset-card purchases

- For settings first-open, purchase-entry save receipts, account-list rows/columns and latency verification, read `docs/operations/ADMIN_PANEL_LATENCY_20261201.md` before adding work to these paths.

- For local-first user cancellation, late-payment refunds and existing-order checkout recovery, read `docs/operations/PAYMENT_LOCAL_CANCELLATION_20260922.md`. This owner-requested contract supersedes the September 19 wait-for-provider user-cancellation rule; preserve trusted payment facts and independent review fences.

- Current September 20 payment/coupon/invoice follow-up checklist and progress: `docs/operations/PAYMENT_FIX_CHECKLIST_20260920.md`. Update each item with evidence; preserve paid-order and invoice/refund boundaries.

- For authenticated checkout recovery, cancellation-pending presentation,
  historical missing-binding recovery and reset-card quantity/auto-use, read
  `docs/operations/PAYMENT_RECOVERY_RESET_CARDS_20260919.md`.

- For payment discount coupons (separate from registration gifts), read
  `docs/PAYMENT_DISCOUNT_COUPONS_20260919.md`. Preserve order-bound reservations,
  discounted refund/affiliate principal, paid manual-review fences and audit history.

- For the September 19 compact recharge cards, monthly Plus default and
  USD subscription quota presentation, read
  `docs/operations/RECHARGE_COMPACT_CARDS_20260919.md`. The dollar label is
  display-only; the local example catalog is not a production grant change.

- Read `docs/PAYMENT_ORDER_CATALOG_RESET_CARD_DESIGN_20260914.md` before
  changing order/invoice entry points, refund reasons, the unified admin
  product façade, reset-card tier compatibility, or monthly reset-card
  delivery. It records the fixed upstream revisions, local differences,
  fail-closed historical refund rule, immutable tier snapshots, and rollout
  gates.

- For the owner-only direct-link payment test, read
  `docs/operations/PAYMENT_DIRECT_TEST_ENTRY_20260912.md`. The independent
  `payment_entry_enabled` hides discovery only; server-side card audiences
  enforce purchase access. Enable payment last after restricted cards are ready,
  and disable payment before removing the last enabled recharge preset.

- Latest recharge-card refinement and closed-checkout release: read
  `docs/operations/RECHARGE_UI_LOCAL_REVIEW_20260912.md`. Keep ordinary
  purchasing closed until owner authorization; the September 19 request now
  authorizes restoring the normal catalog and visible purchase entry. See
  `docs/operations/PAYMENT_OPENING_20260919.md` for the current release state.

- Recharge UI follows the subscription-card visual system; read
  `docs/operations/RECHARGE_CARD_STYLE_20260912.md` for the current layout,
  accessible content and completed single-origin release.

- Read `docs/operations/PAYMENT_CARD_ELIGIBILITY_20260912.md` for configurable
  card audiences, net paid recharge prerequisites and monotonic concurrency
  benefits. Public DTOs must omit private rules; order admission is server-owned.

- Read `docs/operations/PAYMENT_CATALOG_REFINEMENT_20260912.md` for the later
  GPT-only checkout/reset policy, configurable reset prices and revised bonuses.

- Read `docs/operations/PAYMENT_CATALOG_RELEASE_20260911.md` for the owner-approved
  Plus/5X Pro products, integer recharge bonuses, reset-card wallet purchases,
  and the September 11–12 customer-checkout release. Its explicit enablement
  replaces the older test-only checkout restriction below after release gates.
- Recharge stays fixed to six catalog amounts; do not impose its 599 ceiling
  on subscription method limits. Preserve purchase idempotency and financial
  records; group multipliers remain owner-managed.

## Order operations and invoices

- For configurable payment actions and HTTP fulfillment hooks, read
  `docs/SHOP_PAYMENT_ACTIONS.md` first. The implementation uses immutable
  snapshots, a transactional one-task outbox, idempotent adapters, persisted
  compensation and encrypted buyer delivery. Detailed local Claude review/QA:
  `docs/operations/SHOP_PAYMENT_HOOKS_IMPLEMENTATION_20261105.md`. Production
  native-adapter release: `deploy/SHOP_PAYMENT_ACTIONS_RELEASE_20261105.md`.
  Generic HTTP activation still requires its separate approved agent/mount and
  receiver acceptance; the payment/Feishu agents must not hold its credentials.
- For DeepSeek API key shop delivery, read
  `docs/operations/DAYPASS_WEEKLY_SKU_20261106.md` for the day/week SKU,
  receiver readiness, rollout and rollback boundaries. The paid clock is
  based on the original `paid_at`. For multi-card checkout and the paired v4
  receiver, also read `docs/features/SHOP_DEEPSEEK_KEY_RENEWAL.md`. Renew only
  the selected card under the bound buyer; preserve paid windows and refunds
  per order, and continue to replay older snapshots with their original version.
- For the original DeepSeek day-pass rollout, read
  `docs/operations/DAYPASS_CONCURRENCY_TIERS_20261105.md` for the two approved
  shop tiers (default2/CNY6, max3/CNY8), immutable purchased params and ordered
  activation. From the first tier3 checkout, all running/rollback app images
  must understand both tiers; the receiver floor is guard.5.1. Then read
  `deploy/SHOP_PAYMENT_ACTIONS_RELEASE_20261105.md` and local detail
  `docs/operations/DEEPSEEK_DAYPASS_20261105.md`. Product3 is live at6yuan/24h:
  one paid order/key, original paid_at expiry, exact SKU, existing money/review
  fences, encrypted buyer-only delivery and separate memory-only machine agent.
  Preserve the original paid clock, native receipts/tombstones and the documented
  production boundary. Do not restore an older DB or promote an unaware binary
  after automatic delivery has been enabled. Pause new work while retaining
  exact revocation and manual approved refunds for aftersales.

- For the configurable shop and manual top-up/account delivery, read
  `docs/SHOP_MANUAL_FULFILLMENT.md`. Use its dedicated `manual_shop` flow and
  payment-to-fulfillment lock order. Never auto-grant API credits/subscriptions,
  log Session/account secrets, or route shop refunds through balance recovery.
- For order display, purchase snapshots and manual invoice requests, read
  `docs/ORDER_OPERATIONS_20260910.md` and `docs/INVOICING.md`. Payment and
  entitlement delivery are independent persisted facts; never rewrite financial
  states to change a badge. Preserve historical snapshots and invoice evidence.
- Keep customer order history and invoice processing accessible when new
  checkout is disabled. Reuse existing SMTP and Feishu credential injection;
  never expose tax identifiers, email recipients or PDFs in bot notifications.

## Internal credit denomination

- Internal balances, quotas, subscription entitlements and usage charges are
  generic credit units; the product domain does not assign them a USD or CNY
  denomination. The `$` shown on usage screens is a uniform reference-price
  marker, not a wallet currency.
  Numerically, `$1` of reference price starts from 1 internal base unit, while
  `¥1` actually paid credits 1 wallet unit before configured recharge bonuses.
  Group, user and media multipliers adjust the resulting debit and purchasing
  power.
- Read `docs/PRICING_CURRENCY_20260912.md` before changing this numeric basis or
  model/group pricing. The September 12 cutover mechanically rescaled existing
  wallet values by 6.75 with matching debit conversion. Billing-side persisted
  `USD`/`CNY` values, including `settlement_currency` and usage currency, are
  compatibility, migration or source-price basis markers; they are not customer
  wallet or subscription denominations. Keep them for existing code, audit and
  rollback compatibility.
  This completed rescaling supersedes the zero-change decision in
  `docs/CREDIT_PARITY_MIGRATION_20260910.md`. A settings save does not migrate
  data. Follow
  `deploy/currency-migration/ONLINE_CUTOVER_20260912.md` for cache bypass,
  obsolete-writer exclusion, verified backups and the online transaction.
  The live numeric rescaling completed on September 12; read
  `docs/operations/CNY_WALLET_CUTOVER_20260912.md` for the manifest, probes and
  compatible fallback. Do not rerun migration SQL or restore the pre-migration
  database.

- Real currency semantics remain at external boundaries: paid order amounts,
  payment-provider transactions, refunds, invoices, authored source prices and
  upstream provider-cost records retain their declared currency. Once normalized
  into internal billing, they must not denominate balances or entitlements.
- Later owner correction: standard OpenAI/Codex metered billing uses the
  original USD reference-price number directly times the existing multiplier;
  rate 0.25 means 1 reference unit debits 0.25 internal units, so a `¥500`
  recharge credits 500 units and buys 2000 reference units before bonuses. No
  extra FX or new setting. Standard Anthropic/Claude groups follow the same
  direct rule since 2026-10-07.
  Read the correction in `docs/PRICING_CURRENCY_20260912.md`; subscription groups
  and other platforms retain the initial rules. Deploy compatible code and
  drain old binaries before raising the group rate; rollback must preserve this
  code/rate pairing. Never rescale existing wallet values again.
  Live activation, exact debit proof and compatible fallback are recorded in
  `docs/operations/CODEX_DIRECT_RATE_20260912.md`.
- Consumption displays retain the historical dollar marker and raw numeric
  amounts; restore rough reference totals per the later screenshot clarification
  in `docs/PRICING_CURRENCY_20260912.md`. This does not change internal debits,
  compatibility markers or real payment records.

## Unified payment integration

- For automatic refund recovery of gifted reset cards and concurrency, read
  `docs/PAYMENT_BENEFIT_REFUNDS_20260920.md`; preserve actual grant provenance,
  replayable concurrency source history, pending holds and cache/rollout fences.

- One order permits at most one successful refund, including a partial refund.
  Preserve pending-attempt recovery and callback idempotency. See the September 19
  policy in `docs/PAYMENT_REFUND_ACCOUNTING_20260914.md`; admin auto-refresh must
  read only explicitly operated orders, never periodically reload all orders.

- Reviewed refunds are enabled on the September 14 release; read
  `docs/operations/PAYMENT_REVIEWED_REFUNDS_RELEASE_20260914.md` and
  `docs/PAYMENT_REFUND_ACCOUNTING_20260914.md` before refund or rollback work.
  Purchase-entry state is recorded in the September 19 opening report. Preserve
  grant/audit records and use the
  guarded drain/readiness/CAS sequence for an incompatible rollback.

- Read `docs/UNIFIED_PAYMENT_INTEGRATION.md` before changing unified payment
  routing, signing, callbacks or refunds; its fixed central-service source blobs
  are the contract reference. The detailed local continuation plan is in
  `docs/UNIFIED_PAYMENT_IMPLEMENTATION_PLAN.md`.
- Product signing keys stay in Vault and the memory agent. The settings UI only
  selects routes and reads server capabilities. The owner authorized controlled
  live WeChat/Alipay 1–2 fen tests and deployment on 2026-09-09; ordinary
  customer purchasing was initially disabled; the September 19 opening request
  supersedes that restriction. Local tests do not establish live readiness.
- Unified refunds persist one active attempt per order and recover balance only
  after a trusted success. Retain refund history and manual-review fences during
  rollback; never remove financial tables to undo an application release.

## Production host

- API automatic certificate management uses Caddy ACME; read
  `deploy/API_CERT_AUTORENEW_20261108.md` before changing its TLS ownership.
  Preserve persistent Caddy data and verify a newly served certificate.
  The proxied API alias shares the same API site; read
  `deploy/API_PROXY_INGRESS_20261108.md` before changing its hostnames or routing.

- The AWS Lightsail production host is documented in
  `deploy/AWS_CANDIDATE_20260923.md`; use `deploy/AWS_MIGRATION_RUNBOOK.md`
  for deployment, recovery and retirement evidence. It is the public API/www
  origin and sole background owner. The historical GitHub Environment remains
  named `aws-candidate`, but the production workflow exposes it as the only
  deployment target and the host release mode is `activate`.
- Use the configured SSH alias `sub2api-aws-candidate` for current web/API
  releases. The Azure `sub2api-candidate` host and all resources in both Azure
  subscriptions were deleted on 2026-09-25 and are not a fallback.
  `sub2api-new` expired on 2026-09-12 and is also not a release target. Recheck
  node state before lifecycle changes and do not copy a raw host, port or key
  into scripts. Do not confuse the operator SSH path with the restricted
  `sub2api-github-deploy` forced-command account used by GitHub Actions.
- Read `docs/operations/WWW_ORIGIN_RECOVERY_20260912.md` before release or Caddy
  work. Preserve the live www site, automatic HTTP-01 certificate and static
  files; never replace the live Caddyfile with the API-only example template.
- The `sub2api-new` server is shared only with Turtle's GPT. Sub2API owns `/opt/sub2api`,
  its `sub2api*` containers, volumes, images, release logs, and loopback ports;
  do not inspect, modify, restart, prune, or reuse Turtle's GPT resources from
  a Sub2API task. Keep both projects' deployment directories, Compose projects,
  containers, volumes, ports, reverse-proxy sites, backups, and rollback paths
  isolated.
- Before any remote action, read `deploy/README.md` and inspect the root-owned
  release configuration read-only. Do not assume the production branch or
  active container from local state.

## GCP Taiwan line candidate

- Read `deploy/gcp-taiwan-line/README.md` before operating the retained Taiwan
  Premium candidate. Its exact static IP is the tested network identity.
- The candidate runs the documented HAProxy transport-only ingress on exact
  public TCP `80/443`; production API DNS points to this transport ingress. It
  has no project SSH identity, service account, runtime credential, app, data
  service, worker, or OAuth-egress role. Do not add another line protocol,
  widen ingress, release its address, or change DNS without satisfying the
  documented cutover gates and the matching Vault/registry workflow.

## Windows desktop test client

- Connect only through the configured SSH alias `turtle-windows`; do not copy
  its address, port, credentials, or relay details into repository files.
- This host is an authorized real-client canary source for Sub2API HTTP/WS and
  attachment tests. Keep work inside a dedicated temporary test directory and
  do not install, remove, or change unrelated desktop software or user files.
- Never print or copy Codex/API credentials. Use the desktop's existing client
  configuration and report only numeric Sub2 IDs plus privacy-safe byte/count,
  cache, timing, status, and transport metrics.

## Release boundary

- For same-host connection-safe routing, read
  `deploy/CONNECTION_SAFE_CUTOVER_RUNBOOK.md` before preparing, promoting, or
  recovering a release. Default to gradual new-request/WS-handshake traffic
  and drain existing connections. Only an evidenced critical incident may
  use one-shot `--force-cutover INC-…`; an ordinary failure or low memory
  never implies permission to disconnect users. First Caddy attachment is
  a separate, explicitly scheduled edge change. Before changing live routing,
  verify a rollback operator/control path that remains usable if the current
  agent loses its Sub2API connection. Do not fall back to a
  connection-breaking direct release without separate approval.

- Before changing or re-enabling the production runtime guard, read
  `docs/bugs/deployment/BUG-20260917-runtime-guard-vault-mount-contract.md`.
  Keep approved Vault mount validation aligned with the canonical blue-green
  helper and keep unknown mounts fail-closed.

- The documented production path is the explicitly dispatched blue-green
  release in `deploy/README.md`; ordinary pushes and tags must not start
  GitHub Actions. GitHub Actions builds and packages the exact `main` commit;
  production may only validate and load that image before the blue-green
  switch, not fetch source or compile it. Application state lives under
  `/opt/sub2api`, release configuration under
  `/etc/sub2api-autodeploy.env`, and logs under `/var/log/sub2api-release/`.
- A local test, build, or report does not authorize an SSH session, push,
  release, production configuration change, Caddy change, or cache deletion.
- Before a release, resolve the configured production repository and branch,
  confirm the current active container is healthy, and retain the documented
  automatic rollback path.
- Every planned database cutover, application-container lifecycle change, and
  Caddy upstream change must hold the shared production maintenance lock
  documented in `deploy/README.md`. Do not issue a raw `docker stop`,
  `docker restart`, or Compose lifecycle command against production application
  containers outside that boundary. Emergency recovery goes through
  `sub2api-runtime-guard.service`.
- Production may temporarily use `sub2api-blue`, `sub2api-green`, and the
  legacy `sub2api` name at the same time. Long-lived Responses WebSockets can
  keep an old color draining across a later release. Resolve the active color
  from Caddy and select only an absent or stopped target; never assume a fixed
  two-name toggle or stop a running drain container to free a name.
- For an already-authorized release overlapping an older drain, the owner
  explicitly requires retaining old connections (2026-11-08). Verify each
  retained generation's read-only standby fence and an available third slot,
  then use the documented one-process retained-drain option. Keep the stored
  default fail-closed and refresh retained monitors to the new active slot;
  do not ask the owner to interrupt old connections for this routine flow.
- Attachment Gateway releases must keep the feature disabled by default. Any
  canary enablement must be scoped to explicitly approved API-key, user, or
  group IDs; `allow_unscoped` stays `false` and Caddy limits are a separate
  change.

## Upstream update scope

- For Claude web SSE compatibility and Cherry Studio, read
  `docs/operations/CLAUDE_WEB_SSE_COMPAT_20261021.md`. Preserve complete-frame
  Chat conversion and native `message_limit` suppression, including passthrough
  usage drain and keepalive boundaries.

- For account-test instructions, read
  `docs/operations/ACCOUNT_TEST_INSTRUCTIONS_20261021.md`. API Key Responses
  probes omit synthetic Codex instructions; ChatGPT OAuth probes select them
  using the normalized upstream model. Preserve this local fix across merges.

- For v0.2.17, read `docs/operations/UPSTREAM_V0217_20261017.md`. Preserve
  local collection/reset-card fulfillment, stable refund references, reviewed
  refund accounting and fixed-egress discovery while adopting upstream fixes.

- For v0.2.16 and ModelTrace, read `docs/operations/UPSTREAM_V0216_20261013.md`.
  The GPT-6.1 Sol subscription long-context exemption follows upstream for
  customer billing (owner decision); the fork hidden multiplier still applies.
  ModelTrace contracts and pinned sources are in `docs/features/MODELTRACE.md`
  and `MODELTRACE_UPSTREAM.md`. Both manual and scheduled checks use LM Detector
  for evidence only. Preserve legacy mismatch settings, including the default
  `gpt-6.1-sol` → `gpt-6-astra` relation and opt-in action switches, for rollback
  as documented in `docs/features/MODELTRACE_ALERTS_20261021.md`.

- For v0.2.14/v0.2.15, read `docs/operations/UPSTREAM_V0215_20261009.md`.
  Preserve profile-aware protocol routing plus legacy OpenCode URL/eligibility
  support, collection/no-credit and COMPLETED-only payment success, fixed
  egress and internal-credit billing. Billing probes honor long Retry-After;
  OpenCode usage refresh retains its separate 24-hour ceiling. Migration 242
  removes only platform membership CHECKs; application validators remain required.

- For the v0.2.9 and v0.2.10 merge, read
  `docs/operations/UPSTREAM_V0210_20260930.md`. Preserve the fork's payment and
  CNY settlement contracts, fixed egress and Grok relay policy, exact-N
  image behavior, OpenCode union, and manual release controls. Risk-control
  allowlisted requests are log-only but still retain `FullPrompt` audit
  evidence; preserve CC Switch's WebSocket settings and URL normalization.
  The editable OpenAI/Codex import default and its upstream references are in
  `docs/features/CC_SWITCH_CODEX_IMPORT_DEFAULT.md`.

- Read `docs/operations/OPENAI_PROXY_TIMEZONE_REWRITE_20260916.md` before
  changing proxy exit geolocation, OpenAI/Codex developer context rewriting,
  or the HTTP/WS account-selected forwarding seams. Preserve the user-role
  exclusion and stale-probe identity guard.

- For the v0.2.8 merge, read `docs/operations/UPSTREAM_V028_20260923.md`. Both
  sides had implemented OpenCode Go usage windows independently; the merged
  eligibility rule is the union of upstream's `opencode_go` platform branch plus
  mount whitelist and the fork's relay keyword/`upstream`-type support, mirrored
  between `service.IsOpenCodeGoUsageAccount` and
  `repository.opencodeGoUsageEligibleSQLFor`. Change both sides together, and
  keep the OpenCode CASE branch ahead of the Ollama branch. Upstream migration
  239 replaces `max_reasoning_effort_multiplier` with a
  `reasoning_effort_multipliers` map alongside the fork's `currency` column.

- For the v0.2.5 OpenCode, site billing-mode, subscription bulk-action,
  proxy-credential, Images, WebSocket, and migration merge, read
  `docs/operations/UPSTREAM_V025_20260915.md`. Preserve the fork's independent
  purchase-entry gate, refund-hold invariants, fixed egress, and exact-N image
  behavior at their shared boundaries.

- For Codex-visible subscription and wallet billing errors, read
  `docs/operations/CODEX_BILLING_ERROR_COMPAT_20260913.md` before changing
  Responses status codes, response bodies, or compatibility headers. An
  ordinary HTTP 429 causes Codex to discard the Sub2 message and report its own
  retry-limit error.

- For v0.2.3 migration 236, read `docs/operations/UPSTREAM_V023_20260908.md`.
  Preserve canonical `models_list_config` data even when an alternate upstream
  column exists; do not rename the fork physical storage during routine merges.

- For v0.2.2 model allowlists and rolling upgrades, read
  `docs/operations/UPSTREAM_V022_ALLOWLIST_20260907.md`. Preserve the Ent
  legacy storage key and disabled production allowlists; upstream migration
  235 must not rename a column still used by draining/rollback binaries.

- For native Responses image-tool account admission, read
  `docs/operations/RESPONSES_IMAGE_ACCOUNT_ROUTING_20260907.md` for the fixed
  upstream reference, local behavior contract, and regression scope.

- Classify upstream updates against enabled production configuration, existing
  traffic, and locally owned behavior before expanding feature review. An
  upstream capability that is not enabled or used in production, and cannot
  alter an existing path through migrations, defaults, shared serialization,
  or cache materialization, should pass the normal merge, build, migration,
  and release gates without local feature repairs.
- Add compatibility work only when a change reaches an enabled production path
  or a locally owned optimization, or when repository evidence shows that an
  otherwise unused feature changes existing behavior through a shared boundary.
  Record the existing path that justifies the added work.

## Admin custom collection

- Admin custom collection (`collection`, no entitlement credit): read `docs/ADMIN_CUSTOM_COLLECTION.md` before changing its creation, callback, refund or invoice behavior.
