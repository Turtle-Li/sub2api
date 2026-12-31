# ModelTrace mismatch actions

Date: 2026-10-21. Source baseline: `0251c1c198a61af0740c5a1a465a1f4c0ae8b357`.
Implemented and validated locally on 2026-10-21; production release was
authorized and verified on 2026-10-22 (Asia/Shanghai), as recorded below.
Live fingerprint classification and Feishu delivery are outside validation.

Since 2026-12-11, LM Detector checks also evaluate the policy below:
calibrated 3/3 mismatches can send Feishu alerts and optionally pause
scheduling (using the 89-model bundled bank plus `allowed_detections`), and
two consecutive probe failures or uncalibrated partial unexpected-model rounds
send notify-only Feishu alerts (without pausing scheduling) when
`notify_on_mismatch` is enabled. Accounts already paused stay paused.

Since 2026-12-19, per owner requirement:
- Feishu alerts include the sanitized account name alongside the numeric account ID (`账号：<name>（ID：<id>）`), while still excluding credentials, prompts, provider responses and webhook URLs.
- Calibrated mismatches are classified into `minor` (adjacent minor-version drift within the same family, major version and tier, e.g. `gpt-6.3-astra → gpt-6.2-astra`, notify-only without pausing) and `severe` (cross-generation, cross-tier, or multi-minor degradation, e.g. `gpt-6.3-astra → gpt-5.6-luna`).
- When `pause_on_mismatch` is enabled and a `severe` mismatch occurs, both business scheduling (`SetSchedulable(false)`) and regular ModelTrace probing are paused via `extra.modeltrace.auto_pause`.
- When `auto_recover_paused_account` is also enabled, the scheduler runs a verification probe after `auto_recovery_cooldown_hours` (default `24`, range `1–168`, e.g. 24h or 36h): a repeated `severe` result extends another cooldown cycle; an `inconclusive` probe retries after 1 hour without resuming traffic. Manual admin resumption clears `auto_pause` automatically.

Since 2026-12-22, per owner requirement (multi-check recovery confirmation):
- A single healthy (`match` or `minor`) probe on an auto-paused account — whether from scheduled cooldown expiry or manual "立即测试" — no longer resumes business scheduling immediately, avoiding false recovery on long-idle accounts that degrade again on subsequent requests.
- Instead, the first healthy probe enters a confirmation stage (`recovery_confirmations = 1/3`) and schedules 2 automatic follow-up checks at 15-minute intervals (`next_probe_at = tested_at + 15m`, evaluated every minute by the scheduler when `auto_recover_paused_account` is enabled).
- Only after both 15-minute follow-up checks also pass (3 consecutive healthy checks spanning 30 minutes) does ModelTrace call `SetSchedulable(true)`, clear `auto_pause`, restore regular 30-minute monitoring, and send the Feishu recovery notice.
- Rapid manual probes submitted before the 15-minute interval elapses do not advance confirmation progress. Any `severe` mismatch during confirmation immediately resets confirmation progress, restarts the full cooldown, and sends a Feishu relapse alert; any non-canceled `inconclusive` probe resets confirmation progress and retries after 1 hour.

Since 2026-12-31, per owner requirement (treat probe/uncalibrated failures as abnormal, Option A) and subsequent tightening (`gpt-5.6-luna`-only auto-pause):
- **Auto-paused accounts (`extra.modeltrace.auto_pause.active`)**: any non-canceled `inconclusive` result during cooldown-expiry reprobe or the 15-minute confirmation stage (e.g. `stream_incomplete`, upstream error, or uncalibrated partial samples) is treated as an abnormal recovery attempt: it resets confirmation progress, increments `retry_count`, keeps scheduling paused, sends a Feishu alert when `notify_on_mismatch` is enabled, and restarts the full `auto_recovery_cooldown_hours` cooldown (default `24h`) instead of retrying every hour. Process-shutdown `context.Canceled` still preserves confirmation progress. Database write errors on the final `SetSchedulable(true)` after 3/3 healthy checks retain a 1-hour write-retry delay.
- **Active accounts (`pause_on_mismatch` enabled — `gpt-5.6-luna` only)**:
  - `modelTraceMismatchSeverity` classifies **only** unexpected `gpt-5.6-luna` detections (`detected == "gpt-5.6-luna"` and `expected != "gpt-5.6-luna"`) as `severe`. Both calibrated 3/3 `gpt-5.6-luna` mismatches and single-round uncalibrated partial samples pointing to `gpt-5.6-luna` pause scheduling (`SetSchedulable(false)`), activate `auto_pause` for the full cooldown, and alert when `notify_on_mismatch` is enabled.
  - All other non-`gpt-5.6-luna` drifts (e.g. `gpt-6.3-astra → gpt-6-astra`, `gpt-6.3-astra → gpt-6.2-astra`, `gpt-6.3-astra → gpt-6.2-sol`) are classified as `minor` (notify-only without pausing) so transient fingerprint fluctuations do not halt healthy accounts.
  - Pure probe failures (`probe_error`) and uncalibrated non-`gpt-5.6-luna` partial drifts remain notify-only after **2 consecutive rounds** (excluding `context.Canceled`) and never pause active accounts.
  - Pausing works independently of `notify_on_mismatch`, and `hasOtherSevereModel` prevents an unrelated healthy model from auto-resuming an account while another model remains paused.

## Legacy Behavior

Legacy probes record their mapped expected model, verdict and action outcomes
alongside the existing bounded history. Matching model IDs pass.
Explicit allowed relations also pass; `gpt-6.1-sol` → `gpt-6-astra` is the
default relation. A `gpt-5.6-luna` result for that expected model is a mismatch.
An actual request for `gpt-5.6-luna` that detects itself passes.

Probe failures, incomplete samples, unknown detected fingerprints, unsupported
accounts, changed model mapping and expected models missing both bank coverage
and an allowed relation cannot trigger actions. The expected model is frozen
before probing and compared with the current account mapping before acting.
Removed monitors/models discard late results. No fuzzy aliases or invented
capability scores are used.

An opted-in mismatch can send a Feishu message, pause account scheduling, or
both. A complete successful probe is enough; there is no extra confirmation
count or confidence threshold. Operators should choose policy with the bank's
closed-set statistical limits in mind.

Pause uses `AccountRepository.SetSchedulable(false)`, which updates the existing
scheduler snapshot/outbox and database recheck boundary. It stops new business
calls for every model on that account; it does not cancel active streams or
stop ModelTrace rechecks. Restore scheduling manually in Accounts after review.
A matching probe clears notification deduplication state, but never resumes
business traffic automatically.

## Legacy Policy Settings

Stored in the existing ModelTrace settings JSON without migration or new
credentials. The legacy settings are not applied to LM Detector checks.

| Field | Default | Contract |
| --- | --- | --- |
| `notify_on_mismatch` | `false` | Send through the existing Vault-backed Feishu text transport. |
| `pause_on_mismatch` | `false` | Pause the anomalous account's new business calls. |
| `notification_cooldown_minutes` | `60` | 1–1440 minutes for the same account/model and expected/detected pair; omitted/zero uses 60. |
| `allowed_detections` | `{"gpt-6.1-sol":["gpt-6-astra"]}` | At most 50 exact expected-model rules; each has 1–10 known bank fingerprints. Trimmed and case-normalized; no wildcards. An explicit empty object clears all extra relations. |

The panel edits allowed relations as one `expected = detected, detected` line
per model. Duplicate or malformed lines block saving. Missing bank coverage is
shown as “缺少参考关系”; configure a justified relation before enabling actions
for an expected model absent from the bank. The original bank and parity
fixture remain pinned as documented in `MODELTRACE_UPSTREAM.md`.

## Persistence and notifications

The result is saved before any external action. If this save fails, actions
do not run. Action outcomes are saved separately, including pause success,
notification sent/failed/cooldown and a bounded generic action error.
Messages contain numeric account ID, expected/detected model, attribution
probability, time and action outcome; no account name, credentials, prompt,
provider response or webhook URL is included.

Cooldown state is persisted per monitored model only after successful delivery.
Failed delivery retries on the next mismatch probe; a repeated mismatch during
cooldown still enforces the pause. A matching result clears that state, so a
later incident can notify immediately. An inconclusive probe does not clear it.
No retry timer is introduced: another probe is required.

The transport and outcome write are bounded independently of the browser
request. There is no distributed delivery transaction or new outbox: a process
failure after sending but before persisting the outcome can produce a duplicate
notification. The existing ModelTrace account locks are process-local; this
extension retains the project's single scheduler process assumption.

## Validation

- Pinned original/integration sources, bank hash, classifier parity and license
  obligations inspected before extension; upstream check recorded separately.
- Service tests cover the Sol/Astra exception, Luna mismatch, exact Luna match,
  unknown/error cases, each action combination, persisted cooldown, failed-send
  retry, recovery, pause failure, save failure, removed monitors and mapping
  changes. A unit-tagged full probe uses synthetic SSE through the actual
  account test path and classifier.
- Real Gin HTTP global-configuration PUT/GET tests cover persistence and invalid
  input. Existing ModelTrace admin route authorization tests are included.
- Targeted service/admin/routes tests pass with `-race -tags unit -shuffle=on`;
  `go vet`, classifier tests and backend server build pass.
- Frontend view/locale tests (14), type check, changed-file ESLint and production
  build pass. Existing bundler size and mixed-import warnings remain.

- Browser validation passed against the actual Vue page and Gin settings
  handler with synthetic localhost accounts: 1440×900, 1920×1080 and iPhone
  390×844 (DPR 3, mobile UA and touch), each in light/dark mode. List,
  settings, history, horizontal scrolling and expanded request details were
  captured. No page overflow or captured runtime exceptions occurred.
- English at 1024 pixels fits the header after shortening its description;
  the measured gap between title and controls is 8 pixels. New history status
  cells retain readable width: rows measure 45 pixels on desktop and 59 on
  phone. Global parameters round-trip through the real HTTP handler; duplicate
  rules show an error without closing the dialog. Escape closes dialogs in
  normal and reduced-motion modes.
- Independent final code review: CLEAR / APPROVE, no remaining findings.
  The reviewer independently ran policy/probe/HTTP tests with race detection
  and shuffled order, and reviewed the final presentation changes.

Task-local evidence: `.omo/evidence/modeltrace/results.json`, paired PNGs and
accessibility snapshots in that directory, and
`.omo/evidence/modeltrace-alerts-code-review.md`. Preview fixtures and captures
use only synthetic localhost accounts and never load production credentials or
send a webhook. Existing bundler/browser-data warnings are not expanded into
unrelated dependency updates. Live fingerprint classification and Feishu
delivery remain unverified.

## Production release — 2026-10-22

The owner explicitly requested commit, merge and release. The feature was
fast-forwarded directly to `Turtle-Li/sub2api:main` as
`6911947637d18634cbc723de089c3a0fea5237b7`, after the checks and independent
review above. The release used the existing `aws-candidate` production
environment, restricted image receiver and canonical blue-green/Caddy
transaction; no deployment helper, credential, schema or policy setting was
changed.

- Workflow: [39639123498](https://github.com/Turtle-Li/sub2api/actions/runs/39639123498),
  completed successfully. Image deployment and Caddy configuration both passed;
  the latter completed at `2026-10-21T17:03:15Z` (01:03:15 on October 22 CST).
- Target: `srv-aws-sub2api-candidate`, SSH alias `sub2api-aws-candidate`,
  application root `/opt/sub2api`. Project deployment documents remain the
  authority for operations and guarded rollback.
- Active slot: `sub2api-blue`, version `0.2.17`, image
  `sub2api:auto-20261021-100224-69119476`, exact source label matching the
  feature commit. Image ID:
  `sha256:f066f6a5ad52d7dab144ddfcdba59eb60bd6798bfaeeca7bd380a917f188cdc5`.
- Verified image archive: 87,126,644 bytes, SHA-256
  `62fac915de96d8ece93f97aaa5ce6373ad636acc6e8691324267c46d40bbec9a`.
- Independent check at `2026-10-21T17:03:53Z`: container healthy, zero
  restarts/OOM; host, startup and active Admin Caddy views all select blue;
  traffic accepting and background active; no retained release transaction.
  Authenticated liveness/readiness passed, including database/Redis readiness
  and refund rollback readiness with zero pending reserved entitlements.
- The release's authenticated real-request probe for `gpt-5.6-sol` returned
  HTTP 200 for both Models and Responses. This is an ordinary forwarding
  smoke, not a production fingerprint classification test.
- Direct origin API/www health, homepage and login returned HTTP 200. Public
  API/www health and www homepage/login also returned 200; anonymous Models
  and ModelTrace global-configuration requests returned the expected 401.
- Release audit: app 5xx, app fatal and Caddy 5xx counts all zero. Independent
  startup log audit also found zero app 5xx/panic lines. Prior green exited
  normally with code 0; its `0251c1c1` image remains available for the
  canonical guarded rollback. No rollback was performed.
- Host evidence:
  `/var/log/sub2api-release/gha-20261021-100224-69119476-3941221`;
  authenticated request results are in `switch.log`.

Notification and scheduling-pause defaults remain off. Operators can configure
the new global parameters after release. No live alert was sent or account
paused for validation. The subsequent documentation-only commit records this
deployment; it does not change the running feature commit above.

## Scheduling badge correction — 2026-10-22

The optimized `ListModelTraceAccounts` query omitted `schedulable` from both
its selected columns and the service-account projection. The new monitor DTO
therefore received Go's default `false` for every account and displayed
“调用已暂停” even when the stored account was schedulable. This was a monitor
display defect; no scheduling or policy write is part of this correction.

The query now selects and projects the stored field. The PostgreSQL integration
test `TestModelTraceMonitorsPreserveStoredSchedulingState` creates one enabled
and one paused account, then exercises the actual repository and
`ModelTraceService.ListMonitors`. It failed before the correction with both
accounts reported as paused and passed afterward with their distinct states.

Validation: the regression passed with `CI=true`, `-race`, shuffled order and
the `integration unit` tags. ModelTrace service/admin/routes tests with race
detection and shuffled order, repository `go vet`, server build, all 11
ModelTrace view tests and `git diff --check` passed. Existing frontend
Browserslist/localStorage warnings remain. Root review found no additional
defect in this change; a separate QA agent could not run because its fixed
model conflicts with the owner's requested verification model.

Before release, a read-only production query found four monitored accounts:
three schedulable and one paused. The signed-in live page showed four paused
badges. Notification was enabled and automatic pausing disabled; these settings
and the accounts' stored scheduling flags are preserved.

The owner-authorized fix was fast-forwarded to `main` as
`cc4f3ab31c603fb0246ba9d905a8b24a56e7b87b` and deployed by successful workflow
[39656362996](https://github.com/Turtle-Li/sub2api/actions/runs/39656362996).
Image deployment and Caddy configuration both passed; Caddy completed at
`2026-10-21T19:00:58Z` (03:00:58 on October 22 CST).

- Active slot: `sub2api-green`, image
  `sub2api:auto-20261021-120011-cc4f3ab3`, version `0.2.17`; exact source
  revision matches the fix. Image ID:
  `sha256:9f398694ee8787d207fc5918277ced07f1c7519662849bf91eb4d75282e0962a`.
- At `2026-10-21T19:02:36Z`, the container was healthy with zero restarts/OOM,
  all three Caddy views selected green, traffic was accepting, background was
  active and no release transaction remained. Authenticated liveness,
  database/Redis readiness and refund rollback readiness passed; pending
  reserved reviewed entitlements were zero. Startup app 5xx/panic counts were
  zero.
- The canonical authenticated `gpt-5.6-sol` Models/Responses smoke returned
  200/200. Public API/www health, homepage and login returned 200; anonymous
  Models and ModelTrace global configuration returned the expected 401.
- After the signed-in monitor page finished reloading, it displayed four
  account cards and exactly one paused badge, matching the read-only database
  aggregate of three schedulable/one paused. The initial page-loading state
  was excluded from this assertion. Global policy remained enabled with
  notification on and automatic pause off.
- Prior blue exited normally with code 0; its `69119476` image remains
  available for canonical guarded rollback. Host evidence:
  `/var/log/sub2api-release/gha-20261021-120011-cc4f3ab3-4048124`.

No production fingerprint test, notification send, scheduling update or policy
update was performed for this validation. The following documentation-only
commit records the hotfix release without changing its running source.
