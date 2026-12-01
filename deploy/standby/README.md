# Restricted secondary releases

This secondary uses the same source and binary as the primary, not a patch to
an installed binary. The primary has no `openai_standby` allowance by default.
The secondary restricts the normal OpenAI scheduler **after** group and model
authorization; the forwarding paths also reject an unlisted, non-API-key or
paid-fallback account. Its session-key namespace is separate. A retryable
pre-acceptance failure can select the other allowed account. This is not
permission to replay an uncertain or already-billed request.

The restricted node never reads or fills the primary's `sched:*` Redis
snapshots: publishing its partial group on a cache miss would also restrict
the primary. It uses the existing bounded database scheduler fallback, with
normal group authorization. Shared billing and per-request concurrency are
not moved into private caches.

Restricted nodes verify the primary's complete migration manifest in one
read-only repeatable-read snapshot (including a nonempty Atlas baseline).
Missing, extra, duplicate or changed SQL entries stop startup; a secondary
never takes the primary's migration lock, sends DDL or seeds a new session
signing key. It uses the existing shared signing key and the usual synchronous
billing path. Do not grant schema CREATE or security-secret write permissions.
The secondary compares the primary's published refund/concurrency projections
against durable state without withdrawing global readiness or sweeping shared
slots. If Redis lost the primary's fence it must be rebuilt by the primary;
never open admission by manually synthesizing the ready marker.

`Deploy Sub2API production` exports the executable from the **actual image**
only after the AWS image switch and any requested Caddy update succeeded.
A separate job runs config, scheduling and forwarding tests (it checks their
names so an accidentally removed suite is not a green empty run), verifies the
executable with synthetic enabled/disabled/wrong-list configurations, then
publishes `standby-verified-<commit>-<attempt>`. A push, tag, build-only run,
failed release or failed candidate check does not deliver a new verified
bundle. Neither the packaging job nor the verification job can activate GCP.

## Receiver contract

On the **trusted operator host**:

```sh
bash deploy/standby/receive-release.sh RUN_ID AWS_SERVING_COMMIT AWS_BINARY_SHA256 [PRIVATE_INBOX]
```

Observe the full revision and `/app/sub2api` SHA-256 on the actual healthy,
routed primary slot; do not take either from the artifact or `main`. With no
inbox this checks only authenticated run/job/artifact metadata. With an existing
operator-owned `0700` inbox it also checks GitHub's archive digest, both inner
checksums and the independent primary binary identity before staging one
non-executable binary without overwriting a different file. Requires `gh` with
read access to the owner's Actions, `jq`, Bash and Python 3.11+. No GitHub token
is sent to a secondary. A build-only run, failed primary, mismatched rerun or
expired artifact does not qualify. Missing or incomplete evidence defers
handoff; take a fresh primary/selector reading at promotion. An operator receipt
neither installs nor restarts a service, grants billing access or changes DNS.

- Accept only the authenticated, successful owner-repository workflow run for
  the exact AWS serving revision and a verified artifact from that run. Never
  treat a sibling checksum, filename or arbitrary download as provenance.
  On a retry-only GitHub job, use the original build's input artifact; do not
  substitute another run, attempt or newer branch head.
- Keep version directories immutable and **not writable by the app**. Keep
  the receiver, its trusted release identity, the absolute config path and
  allowed account IDs under separate operator ownership; an unpacked bundle
  must not replace any of them. Use an unprivileged service user.
- `python3 guard.py check BINARY EXPECTED_COMMIT EXPECTED_SHA256 CONFIG EXPECTED_IDS`
  checks file bytes, effective account set and actual binary capability before
  any active pointer or service is touched. IDs are comma-separated. Production
  IDs/credentials do not belong in this repository. For the daemon use `run`
  with the same arguments and environment: the guard uses the resolved binary
  and always starts it with `-require-openai-standby`, never the setup wizard.
  Merely setting an environment variable that an old executable ignores is
  **not** an activation guard. If a test fails, leave the old process alone.
- AWS owns global background processing. The secondary disables those claims
  inside the process, even if the AWS slot's runtime file says `active`.
  Synchronous request accounting still needs the production DB and Redis.
- **Staging is not activation.** The deployment controller must verify that
  AWS is again serving, withdraw the secondary from admission and observe
  zero in-flight streams/requests under the same traffic lock before changing
  the single active version. Missing/stale selector evidence means defer.
  Keep the prior verified binary and config and test dependency readiness before
  re-admitting it. Do not place credentials or control of the DNS selector in
  this workflow. The receiver/traffic-controller integration requires separate
  installation; there is no offline-aware automatic GCP restart in this repo.
