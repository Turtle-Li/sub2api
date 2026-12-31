# ModelTrace account checks

Task: MODELTRACE-20261013 (feature). Source baseline: Turtle-Li/sub2api
`57d741cfaa61bc270e25e71fcd9c887ad6eea30d`.

## Requirements and acceptance

- MT-1: An administrator can add individual OpenAI GPT accounts and select
  models, manually run fingerprint checks, and compare attribution probabilities
  and bounded recent history across accounts.
- MT-2: Every challenge uses the selected account's authentication, model
  mapping, proxy, outbound identity and TLS profile. No scheduler fallback to
  another account and no credentials sent to a ModelTrace website.
- MT-3: Errors and insufficient samples are reported separately from model
  attribution. LM Detector entry points evaluate calibrated 3/3 mismatches
  against the mismatch policy (Feishu notification / optional pause), and send
  notify-only Feishu alerts when probes fail or produce uncalibrated unexpected
  fingerprints for two consecutive rounds. Probes do not repair turn states,
  change provider availability, or debit customer balances.
- MT-4: Periodic checks are opt-in (disabled by default). Manual tasks survive
  the submitting browser request and have bounded concurrency and execution time.
- MT-5: Only administrators can use the endpoints/page. Scores describe
  statistical fingerprint similarity, not verified model identity or a direct
  capability/quality measurement.

## Fixed upstream references

- Integration: https://github.com/ZvonimirSun/sub2api, branch `custom`, revision
  `3fc21a61ebd18ac3508e3f8f9cfc6d064c4884d2`.
  Sources: `backend/internal/pkg/modeltrace/`,
  `backend/internal/service/modeltrace_service.go`,
  `backend/internal/service/modeltrace_usage.go`,
  `backend/internal/handler/admin/modeltrace_handler.go`,
  `frontend/src/views/admin/ModelTraceView.vue`.
  Tests: package `modeltrace_test.go` and `testdata/python_parity.json`,
  `modeltrace_service_test.go`, `account_test_modeltrace_test.go`,
  `ModelTraceView.spec.ts`.
- Original algorithm: https://github.com/xqy2006/ModelTrace, revision
  `6cd4a8ff0f3f4e49d6d6969dd2fbadfa1569fde2` (integration's parity reference).
  Verify fingerprint implementation, embedded bank and license before edits.
  Adopt the challenge generation, integer parsing, robust statistical classifier
  and fixed fingerprint bank; do not replace them with invented quality scores.
- Manual and scheduled probes: `Ikaleio/dubias` (formerly `Ikaleio/lm-detector`),
  using the unmodified upstream Go SDK (`github.com/Ikaleio/dubias/sdk/go v0.4.0`,
  `103600fbfaab6fc03487810d52a11ab918a3ee0b`) and the frozen 89-model reference
  data from `fec1f13a4a747eddbe6b787dd07d4d70a6eb5c08` (bank built
  `2026-12-22T07:32:45.044Z`, including `gpt-6.3-astra` / `gpt-6.2-sol` /
  `gpt-6.2-astra` / `gpt-6-astra` `low` + `xhigh` + `max` samples, plus
  `claude-opus-5.6`, `claude-sonnet-5.6`, `gemini-helium`,
  `deepseek-v4.1-flash-1214`, `kimi-k3.2-flash`, `mistral-5-flash`, and
  `mistral-5-nano`).
  See `MODELTRACE_UPSTREAM.md` for source/test paths, asset hashes, and license.
  The legacy detector is retained for rollback, not run as a fallback in either
  entry point.

## Design and task DAG

No usable project logic index was present: Loaded blocks: none;
Index health: fallback-search. Authority: existing AccountTestService,
HTTPUpstream transport profiles, AccountRepository.UpdateExtra and admin route
middleware. Existing turn-state probes remain a separate path.

1. MT-T1 (root, read-only): inspect pinned integration and original algorithm,
   tests and licensing; decide reuse seams and local differences.
2. MT-T2 (root; depends T1): port classifier, service, account-test observation
   context, per-account transport and admin endpoints. Use existing account
   `extra.modeltrace` and settings storage; no database migration.
3. MT-T3 (root; depends T2): port existing Vue administration screen, API,
   navigation and both locales. Reuse existing UI primitives.
4. MT-T4 (independent QA/Review; depends T2/T3): classifier parity, exact-account
   requests, mapping/prompt/effort, error isolation, cancellation, task limits,
   defaults, history/config preservation, admin routing, UI and build checks.

The root owns integration and final verification. Stop implementation when
MT-1..5 and scoped checks pass; route defects back to the writer. Rollback:
remove this additive feature from an unreleased source candidate; retained
`extra.modeltrace`/settings are inert. No production operations are authorized
by local implementation.

## Intentional local differences

- Limit new monitoring to ordinary OpenAI OAuth/API-key accounts. Other
  platforms, synthetic accounts, credential shadows and Agent Identity are
  outside this request.
- Require an account-supported text model and reject mappings to common
  non-GPT provider families before saving a monitor. Manual probe model IDs
  travel in a query parameter so compatible IDs containing `/` remain
  addressable.
- Keep request token/timing details in ModelTrace history rather than adding
  upstream's system-probe usage-log schema and changing customer usage queries.
- Bound concurrent probes and task duration; incomplete probe sets are errors.
  A probe stops at the first 400/401/402/403/404/422/429 instead of spending
  its retry budget, and scheduled checks skip accounts inside a rate-limit,
  temporary-unschedulable or overload window.
- `extra.modeltrace` is server-owned: account edits keep the stored value,
  account DTOs omit it, and duplicates drop it. Saving monitoring data does not
  rebuild the scheduler; the optional mismatch pause uses the existing
  `SetSchedulable(false)` path. Global `reasoning_effort` accepts `low`,
  `medium`, `high`, `xhigh`, and `max` (default `low`): GPT-4-era mapped models
  are probed without a reasoning effort, and legacy GPT-5 models that reject
  `max` automatically downgrade `max` to `xhigh` via
  `normalizeOpenAIReasoningEffortForModel`.
- Do not reproduce upstream's removal of probe deadlines.
- Observational probes bypass the optional OpenAI plugin transport because its
  current protocol has no TLS-profile or probe-pool fields. They use the
  account-aware HTTPUpstream path so configured proxy/TLS isolation is
  preserved; a plugin-only OAuth transport may surface a probe error instead
  of producing an attribution.

## Use and limitations

Each account card also has an independent monitoring switch. Turning it off
retains models and history, blocks manual/queued checks and skips scheduled
checks. Requests already dispatched may finish, but subsequent samples stop;
late results cannot trigger mismatch actions while paused. Re-enable the same
account to reuse its configuration. Existing monitors default to enabled. This
switch is stored in `extra.modeltrace.enabled` and does not change business-call
scheduling. Config updates preserve omitted fields; explicit `models: []`
still clears the model list. No database migration is required.

Admin navigation → ModelTrace → add an account → configure GPT model names →
run a check. Both “立即检测” and scheduled checks send the configured number
of challenges, up to three, without extra retries. They use the selected
account and reasoning effort, and consume that account's upstream quota. Three
valid samples are required for a calibrated ranking (`reference_calibrated`).
An exact calibrated candidate (or an explicit `allowed_detections` rule) is a
fingerprint match (`match`); a calibrated candidate outside the expected model
and `allowed_detections` is a `mismatch`; an expected model absent from both
the ranked bank and `allowed_detections` is reported as “缺少参考关系”
(`uncovered`). Partial or failed rounds stay `inconclusive` (never auto-paused),
but two consecutive failed or uncalibrated unexpected-model rounds trigger a
notify-only Feishu alert when `notify_on_mismatch` is enabled.

The periodic switch, cron, cooldown skips, account locking and per-model
deadlines are unchanged. The latest result plus five previous checks per
configured model are retained; LM Detector results are marked in history.
Use the same model and reasoning effort when comparing accounts. Scores from
different detectors are not directly comparable.

When `notify_on_mismatch` / `pause_on_mismatch` are enabled in global settings,
LM Detector probes evaluate the shared mismatch policy (using the 89-model
bundled bank plus `allowed_detections`). Only unexpected `gpt-5.6-luna`
detections (calibrated 3/3 `mismatch` or single-round partial suspected
degradation) trigger `pause_on_mismatch`; all other non-`gpt-5.6-luna` drifts
(e.g. `gpt-6-astra`, `gpt-6.2-astra`) and consecutive probe failures send
notify-only Feishu alerts without pausing active accounts. Switching detectors
does not resume accounts already paused. See `MODELTRACE_ALERTS_20261021.md`
for the policy and cooldown details.

## External / local probe API

Administrators may use the external probe endpoints to fetch up to three LM
Detector challenges, submit sanitized completion outputs, and inspect or delete
bounded per-target history. The admin ModelTrace page (`ModelTraceView.vue`)
also displays persisted external / local direct monitor records (including
`account_label`, `source_host`, `target_id`, latest verdict, bounded history,
and record removal) alongside site-managed accounts.

- `GET /api/v1/admin/modeltrace/external/challenges`
- `POST /api/v1/admin/modeltrace/external/analyze`
- `GET /api/v1/admin/modeltrace/external/monitors`
- `DELETE /api/v1/admin/modeltrace/external/monitors/:target_key`

Analysis never stores raw completion text. Persistent submissions use the existing Feishu transport
and the same calibrated mismatch, unhealthy-streak, cooldown, and recovery
policy as local ModelTrace probes. `notify: false` is a dry run and does not
write monitor state or send notifications. Storage is capped at 100 targets,
10 expected models per target, and five historical records per model.

Scoped administrator API keys require the global permission
`modeltrace.external_probe` (`外部/本地账号模型指纹挑战获取与分析上报`) for
these four routes. The permission does not grant the existing account-based
ModelTrace monitor or global-config routes.

Submission and deployment are separate from implementation. No live account
probe or production deployment is part of local validation.
