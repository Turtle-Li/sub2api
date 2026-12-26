# ModelTrace upstream evidence

This document records the fixed upstream sources inspected for the ModelTrace
integration. It is research for the target port; it does not authorize copying
the upstream account, usage, or platform behavior without the differences in
`MODELTRACE.md`.

## Active Detector Pin: 2026-12-26 (`sdk/go/v0.4.0` + bank `fec1f13a4a`)

- Repository: https://github.com/Ikaleio/dubias (renamed from
  `Ikaleio/lm-detector` in `560411ac9f33`).
  - Go SDK module: unmodified `github.com/Ikaleio/dubias/sdk/go` upgraded to
    tag `sdk/go/v0.4.0` (`103600fbfaab6fc03487810d52a11ab918a3ee0b`) with
    `go.sum` checksums. Compared to `v0.2.2`, `v0.3.0` added shortlist
    reranking on complete 3-sample groups and `v0.4.0` added equal per-model
    reference weighting, sequence transition features (lagged pairs,
    consecutive triples, step reversals), and native pure-Go reranking
    (`rerank.go`, `rerank_context.go`, `rerank_sequence.go`). Between
    `103600fbfa` and `fec1f13a4a`, `sdk/go/` has zero code changes.
  - Reference bank data: updated to upstream `main` revision
    `fec1f13a4a747eddbe6b787dd07d4d70a6eb5c08` (latest `data/` revision
    `18aa67f4e0`, bank built `2026-12-22T07:32:45.044Z`).
- Source and contract: `sdk/go/lmfpd.go` (`GenerateChallenges`, `Analyze`),
  `sdk/go/challenge.go`, `sdk/go/templates.json`, `sdk/go/analysis.go`,
  `sdk/go/features.go`, `sdk/go/ranker.go`, `sdk/go/rerank*.go`,
  `sdk/go/data.go` (single local-directory `Load`).
  Parity runner: `sdk/go/cmd/conformance/main.go`, verified against
  `sdk/conformance/analyze.json` (SHA-256
  `4b57e92bc81c729d19425ae1e177fbeb959f44cfef25b079c867aefe32a549d3`) using the
  bundled `backend/internal/pkg/lmdetector/data/` directory
  (`ok analyze=14 parse=11 requests=49 streams=13`).
- Bundled data in `backend/internal/pkg/lmdetector/data/`: `shared_detector.bin`
  is copied unchanged (13,127,708 bytes), SHA-256
  `3910a6041914fdcee18b55bbd7e210a1d59164087365d81e934023549a8b0a82`.
  Upstream `data/unified_bank.json` SHA-256 is
  `1968cc40427d4f6b437c7630975fe60e58eb010bd53ae15e325bf34eaaae7899`;
  the bundled JSON (10,647 bytes, SHA-256
  `ea115b990f72a76b352e7be2204df6b7b84944e074ae56f35d03116a4469cb9d`) keeps only
  `built_at` and each model's `id`, `display_name`, `family`, `family_name`,
  and `response_count`, in upstream order. The SDK validates the build ID,
  model order, and reference counts against the binary.
- Adoption: upstream prompts, number parsing, validity diagnostics, shortlist
  reranking, and calibration. Local differences: continue to use Sub2API's
  selected account transport, manual queue, cron, and history; keep stored/UI
  detector key `"lm-detector"` for backward compatibility; never call SDK
  `Detect` or remote data sources; global `reasoning_effort` now accepts `low`,
  `medium`, `high`, `xhigh`, and `max` (default remains `low`), with legacy
  GPT-5 models downgrading `max` → `xhigh` and GPT-4-era models omitting
  reasoning effort. The legacy pin and policy remain for rollback, not as a
  second probe or an automatic fallback.
- Limits: bank built `2026-12-22T07:32:45.044Z`, 89 labels (expanded from 84:
  added `deepseek-v4.1-flash-1214`, `gemini-helium`, `claude-opus-5.6`,
  `claude-sonnet-5.6`, `mistral-5-flash`, `mistral-5-nano`, `kimi-k3.2-flash`;
  retired `openpangu-2.0-pro` and `openpangu-2.0-flash`; still does not include
  `gpt-6.1-sol`). `gpt-6-astra` (72 → 216), `gpt-6.2-sol` (36 → 108),
  `gpt-6.2-astra` (36 → 108), and `gpt-6.3-astra` (36 → 108) now include
  `xhigh` and `max` reasoning effort reference batches alongside `low`.
  Offline evaluation on upstream `gpt-6.3-astra` triples showed the old
  `v0.2.2 + dbd87fdc` pin dropped to 6/12 (50%) on both `xhigh` and `max`
  (misclassifying samples as `gpt-4o`, `gpt-6.2-sol`, or `gpt-6.2-astra`),
  whereas `v0.4.0 + fec1f13a4a` scores 12/12 across `low`, `xhigh`, and `max`.
  Calibrated probabilities remain closed-set statistical evidence, not proof of
  routing across providers.
- License: MIT, Copyright (c) 2026 xqy2006. Preserve the upstream notice in
  source and redistributions. The original `LICENSE` (SHA-256
  `238afb57e498990742f84b9ce6167b4e256ac06104a9938ce953bc41c14bea51`) accompanies
  the bundled data and is embedded with it in the binary.

## Update check: 2026-10-21

- The original `xqy2006/ModelTrace` main branch still resolves to
  `6cd4a8ff0f3f4e49d6d6969dd2fbadfa1569fde2` (2026-10-09), verified with
  GitHub API, `git ls-remote` and a fresh clone. There is no newer algorithm or
  bank revision to import. The embedded bank hash below is unchanged.
- `ZvonimirSun/sub2api` now returns HTTP 404 from repository/API/raw URLs.
  Its current branch head cannot be verified. The pinned integration commit
  `3fc21a61ebd18ac3508e3f8f9cfc6d064c4884d2` was recovered from the existing
  local clone and its source and classifier parity test were inspected.
  This does not establish whether the inaccessible repository has new commits.
- The bank includes `gpt-5.6-luna`, `gpt-6-astra` and `gpt-6-sol`, but no
  `gpt-6.1-sol`. The latter must use an explicit allowed relation; it must not
  be silently normalized to `gpt-6-sol`.
- The pinned original guard's
  [`state.mjs`](https://github.com/xqy2006/ModelTrace/blob/6cd4a8ff0f3f4e49d6d6969dd2fbadfa1569fde2/codex-plugin/modeltrace-guard/scripts/state.mjs)
  excludes unknown expected models from mismatch decisions. Its repeated
  confirmation and Codex task halt are specific to its plugin workflow. The
  local extension evaluates a completed account probe and optionally pauses
  that account through the existing scheduler boundary, with actions off by
  default. No classifier, calibration, bank or original license was changed.
- Recovered integration classifier parity passed. The original guard's Node
  suite had 169/171 passing tests under Node 26.10.0; failures concerned
  transport-cache teardown (`ECONNRESET`) and the modified-bank doctor exit
  code. These are upstream observations, not a claim that its suite is green.

The local alert policy and intentional differences are in
`MODELTRACE_ALERTS_20261021.md`. Existing MIT attribution for the algorithm and
LGPL-3.0 obligations of the integration source remain applicable.

## Fixed sources

- Integration branch: `ZvonimirSun/sub2api`, remote branch `custom`, revision
  `3fc21a61ebd18ac3508e3f8f9cfc6d064c4884d2`.
  [Branch](https://github.com/ZvonimirSun/sub2api/tree/custom)
- Feature commit: `735f0ae51a5634a5c2f4203cb8f797f0b111ee28`,
  `feat(modeltrace): integrate and harden monitoring`.
- Hardening commit: `4744a514355a6359539b86639613b0e751529b63`,
  `fix(modeltrace): remove probe deadline and correct dark theme colors`.
- Latest UI follow-up: `3fc21a61ebd18ac3508e3f8f9cfc6d064c4884d2`,
  `fix(modeltrace): expand request details below history rows`.
- Classifier source: `xqy2006/ModelTrace`, `main` at
  `6cd4a8ff0f3f4e49d6d6969dd2fbadfa1569fde2`. The SHA was checked both from
  the cloned repository and `git ls-remote`.
  [Repository](https://github.com/xqy2006/ModelTrace/tree/6cd4a8ff0f3f4e49d6d6969dd2fbadfa1569fde2)
- Classifier license: MIT, Copyright (c) 2026 xqy2006, from the upstream
  `LICENSE` file. The integration embeds the upstream bank and should retain
  this attribution and license notice.
- Embedded bank integrity: SHA-256
  `f267d0513aa06981d024ec5394746fceddf44e4e8a75fa6bf8304255f4b32d6d`.
  The hash matches the integration bank and both upstream copies under
  `data/unified_bank.json` and
  `codex-plugin/modeltrace-guard/assets/unified_bank.json`.

The bank was built at `2026-10-09T06:24:27.469312+00:00` and contains 18
listed GPT and Claude models, with `recommended_queries=3`, a minimum of 80
valid numbers, and calibration entries for one, two, and three valid samples.

## Classifier contract

The Go port is in
`backend/internal/pkg/modeltrace/modeltrace.go`; `unified_bank.json` is
embedded beside it. The parity fixture and test are
`backend/internal/pkg/modeltrace/testdata/python_parity.json` and
`modeltrace_test.go`.

- `GenerateChallenges(count)` creates three challenges by default. Challenge
  lengths are sampled without replacement from 292 through 332, using a
  cryptographic random source. Each prompt asks the model to emit integers in
  the inclusive range 1 through 355 with clear separators and includes a
  unique probe ID. The prompts prohibit tools and counting/rule shortcuts.
- `ParseNumbers` extracts Unicode decimal digit runs, splits on alphabetic
  separators, selects the longest run, and retains only values from 1 through
  355. Values outside that range are ignored.
- Per completion, the classifier combines a smoothed nuisance-adjusted
  Hellinger feature score with an ordered-block score. The ordered block has
  weight `0.25`; the remaining marginal score has weight `0.75`. Scores are
  averaged across valid completions.
- A completion is valid when it has at least
  `max(80, ceil(expected_count * 0.55))` retained numbers. If no completion
  meets that threshold, analysis returns
  `modeltrace: no valid completion outputs met number threshold`.
- The averaged model scores are calibrated with the bank beta for one, two, or
  three valid completions (fallback beta 12), then converted to a uniform-prior
  softmax. Family probabilities are sums of member probabilities. Results are
  sorted by probability and include the top model, family, score, and
  probability.
- This is a closed-set statistical attribution result. A probability is not a
  capability score, a proof of identity, or a quality guarantee. An unlisted
  model is assigned to the nearest listed candidate. System prompts, wrappers,
  transport changes, and model drift can change the distribution.

The parity test passes at the pinned integration revision with:

```text
cd backend && GOCACHE=/tmp/sub2api-modeltrace-gocache go test ./internal/pkg/modeltrace
ok   .../backend/internal/pkg/modeltrace
```

The fixture assertion includes `claude-opus-5-5` as the top result with a
probability near `0.880595` and score near `1.724617`; the test also checks
parser output and all model scores/probabilities to `1e-10`.

## Upstream integration behavior

The main service is
`backend/internal/service/modeltrace_service.go`. The account binding is
through `AccountTestService.RunModelTraceProbe`, implemented in
`backend/internal/service/account_test_service.go`:

- The probe sets an observation-only context flag, calls the normal per-account
  test pipeline, and parses captured SSE `content` events into the completion
  text. It therefore reuses account-specific authorization, mapped models,
  headers, proxy, TLS/client fingerprint, and provider endpoint selection.
- OAuth and API-key OpenAI paths use the account's mapped model and configured
  endpoint. The upstream branch also routes other providers, credential
  shadows, and Agent Identity; those are broader than the target requirement.
- Observation mode suppresses availability side effects such as setting an
  account error, marking rate limiting, clearing credentials, or updating
  provider-specific account extras. The corresponding tests are in
  `backend/internal/service/account_test_modeltrace_test.go`.
- A configured `(account ID, model ID)` has one in-memory account lock and one
  queued/running task. Accepted asynchronous tasks survive the initiating HTTP
  request cancellation and stop on service shutdown.
- The scheduler scans explicitly monitored active accounts, runs models
  sequentially within an account, and runs different accounts concurrently.
  The account configuration and the latest record are stored as JSON under
  `account.Extra["modeltrace"]`; history is capped at five records per model.

The admin HTTP surface is
`backend/internal/handler/admin/modeltrace_handler.go`, registered in
`backend/internal/server/routes/admin.go`. It exposes monitor listing, global
configuration, per-account model configuration, removal, and an asynchronous
manual run. The frontend API and view are
`frontend/src/api/admin/modeltrace.ts` and
`frontend/src/views/admin/ModelTraceView.vue`. Error fields are interpolated
by Vue (escaped), including request-level endpoint, timing, token, and error
details.

## Error and security behavior

The upstream service records every attempted request in the model's history,
including failed requests and invalid samples. It records the valid sample
count, endpoint path, latency, first-token latency, input/output token counts,
and error text. A probe with at least one valid completion can still be
classified even when it did not reach the requested number of valid
completions. The upstream hardening commit removed the probe deadline.

The request error can include a raw upstream response body (for example,
`API returned %d: %s`) before being persisted in
`Extra["modeltrace"]` and returned to the admin UI. A port should sanitize,
redact, and bound stored/displayed errors so response bodies cannot carry
tokens, cookies, authorization material, or oversized provider diagnostics.
Do not persist prompt text or raw SSE payloads.

The upstream branch also adds `account_probe_usage.go` and migration
`backend/migrations/243_system_probe_usage.sql`. That migration relaxes
`usage_logs.user_id` and `api_key_id` nullability and records internal probe
usage against the account/quota/outbox. This is a separate accounting contract;
the target intentionally does not port it unless product requirements change.

## Port guidance and known differences

The smallest target seam is the existing direct per-account test path: expose
an observation-only OpenAI OAuth/API-key call that returns the captured
completion text, then keep the classifier and monitor orchestration behind a
dedicated service. Preserve the classifier bank, parity fixture, and MIT
notice as one pinned unit.

The target plan in `MODELTRACE.md` intentionally differs from the upstream
branch in these ways:

- accept ordinary OpenAI OAuth and API-key accounts only;
- enforce bounded concurrency and a probe deadline (the upstream hardening
  commit removed its deadline);
- treat an incomplete valid set as an error rather than publishing a partial
  attribution;
- keep request/token details in feature history without introducing the
  system-probe usage migration.

Additional validation is advisable at the target boundary: ensure a monitored
model is an allowed OpenAI/GPT mapping, map service errors to appropriate
client status codes instead of returning every failure as an internal error,
and make the bank revision/hash visible in diagnostics so stale calibration
data can be identified. The upstream bank is a closed-set artifact and should
be refreshed only with a new pinned source and parity evidence.
