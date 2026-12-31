# Sub2API Deployment Files

## Image 2.5 upscale dependency

Image 2.5 2K/4K uses the private Office Mini asynchronous upscale gateway and
a dedicated memory-only Vault agent. Read
`docs/operations/IMAGE_25_UPSCALE_20260928.md` before activation or rollback.
The raw bearer must never enter `.env`, Docker inspect, release logs, or
`config.yaml`; only the exact Vault reference and read-only Unix socket mount
are allowed. The sidecar must be loaded and healthy before the blue-green
release enables `IMAGE_UPSCALE_ENABLED=true`. For the separate paid Aliyun
failover profile and its staged one-line activation, see
`docs/operations/IMAGE_UPSCALE_ALIYUN_FALLBACK.md`.
Only the canonical `docker-compose.yml` declares the stable socket volume. It
is empty and harmless while the feature is disabled, preserving the normal
Compose quick start. The hardened helper must initialize it and start the
memory-only sidecar before activation. Production blue-green releases treat it
as an externally verified runtime dependency. The `dev`, `local`, and
`standalone` topologies explicitly force the feature off because they do not
provide that sidecar.

This directory contains files for deploying Sub2API on Linux servers and Apple-silicon Macs.

## Deployment Methods

| Method | Best For | Setup Wizard |
|--------|----------|--------------|
| **Docker Compose** | Quick setup, all-in-one | Not needed (auto-setup) |
| **Apple container** | Native local stack on macOS 26 | Not needed (auto-setup) |
| **Binary Install** | Production servers, systemd | Web-based wizard |

## Explicit Production Releases (Dedicated Server)

For single-host memory telemetry, the optional release headroom gate and its
separate host installation, see [Memory Pressure Safeguards](MEMORY_PRESSURE_RUNBOOK.md).

Backend CI runs on pushes to `main` and on pull requests, and can also be
dispatched manually. Production deployment remains explicitly dispatched.
The production workflow checks out the exact fork `main` commit on a
GitHub-hosted runner, builds one `linux/amd64` Docker image, and streams a
zstd-compressed Docker archive through the restricted deploy SSH key.
Publishing the reviewed AWS Caddy template is a separate, opt-in step.
The runner hashes the exact compressed archive before upload, and production
verifies that digest before loading it. Docker/containerd may assign different
local image and config IDs both during `docker save` and again during
`docker load`, so those daemon-local IDs are recorded for diagnostics but are
not treated as cross-host transport identities. Production separately verifies
the loaded image's platform plus source, revision, and version labels.

The production host does not check out source, download build dependencies, or
compile the application in the normal path. Its receiver enforces a compressed
upload size limit, verifies the archive digest and tag, the `linux/amd64`
platform, and OCI source/revision/version labels, then passes the verified local
image to the existing blue-green release helper. After a successful image
switch, a separate digest-bound receiver projects and verifies the Caddy
template against the active slot. Forward releases normalize and verify the
Server, Gateway, and client Responses WebSocket ingress limits before Caddy can
activate the matching edge policy. A failed identity check,
health check, or traffic switch never replaces the active color.

For new **non-secret** settings, use an explicit comma-separated list in
`/etc/sub2api-autodeploy.env`. For example:

```sh
SUB2API_RELEASE_PASSTHROUGH_ENV_KEYS=FEATURE_ROLLOUT,GATEWAY_EXPERIMENT
FEATURE_ROLLOUT=canary
GATEWAY_EXPERIMENT=true
```

Only non-secret application namespaces (`FEATURE_*`, `APP_FEATURE_*`,
`SUB2API_FEATURE_*`, `GATEWAY_*`, `SERVER_*`, `DIGITAL_HUMAN_*`,
`VIDEO_STUDIO_*`, `CC_VIDEO_*`, `MEDIA_*`, `CANVAS_*`, `CLI_*`,
`BATCH_IMAGE_*`, `BILLING_*`, `CONCURRENCY_*`, `RATE_LIMIT_*`, `PRICING_*`,
`DASHBOARD_*`, `OPS_*`, `LOG_*`, `GEMINI_*`, `IDEMPOTENCY_*`,
`USAGE_CLEANUP_*`, `LIBRARY_*`) are eligible. Never list credentials, host controls, or
separately managed profiles (`BATCH_IMAGE_DELIVERY_*`, `BATCH_IMAGE_SHANGHAI_*`,
`LIBRARY_LOCAL_DIR`, Vault references, sockets, etc.), which retain their own validation.
Missing, empty, multiline, duplicate or forbidden entries abort release. Listed
values replace inherited values and must match on reuse. Removing a name stops
overriding it, not inheriting it: explicitly disable a feature before delisting.

Set `SERVER_MAX_REQUEST_BODY_SIZE`, `GATEWAY_MAX_BODY_SIZE` and
`GATEWAY_OPENAI_WS_CLIENT_READ_LIMIT_BYTES` directly, **not** in the list.
Each uses its release value, then the source slot value, with a 134217728-byte
minimum/default. This does not change edge limits: the separate Caddy template
receiver still requires all three active values to equal 134217728. The only
300 MB (300000000 bytes) exception is `PUT /api/v1/digital-human/upload/*`
on the two AWS API sites, not a change to any of those values. Update the
reviewed receiver before opting into publication of this template. Install the shared
`sub2api-runtime-mount-contract.sh` alongside both helpers via the installer;
never deploy a standalone copy of just the guard or blue-green script.

### Gateway and Worker connection budgets

On the shared 2C/1.9G PostgreSQL host, `max_connections=100` and three
superuser reservations leave 97 ordinary connections. With both Gateway
slots present, **blue + green + worker = 24+24+8=56**. The remaining 41
also serve `codex_proxy_green`, maintenance and any additional draining
processes. Count every live pool, including older slots with larger limits.

Set the following keys directly in the protected release environment
(`/etc/sub2api-autodeploy.env`). Keep them out of
`SUB2API_RELEASE_PASSTHROUGH_ENV_KEYS` and the external dependency file.
**Never edit `/etc/sub2api-candidate-app.env` by hand.**

| Gateway key | Compose value | Worker release key | Worker default |
| --- | ---: | --- | ---: |
| `DATABASE_MAX_OPEN_CONNS` | 24 | `SUB2API_WORKER_DATABASE_MAX_OPEN_CONNS` | 8 |
| `DATABASE_MAX_IDLE_CONNS` | 6 | `SUB2API_WORKER_DATABASE_MAX_IDLE_CONNS` | 2 |
| `DATABASE_CONN_MAX_LIFETIME_MINUTES` | 30 | `SUB2API_WORKER_DATABASE_CONN_MAX_LIFETIME_MINUTES` | 30 |
| `DATABASE_CONN_MAX_IDLE_TIME_MINUTES` | 5 | `SUB2API_WORKER_DATABASE_CONN_MAX_IDLE_TIME_MINUTES` | 5 |
| `REDIS_POOL_SIZE` | 128 | `SUB2API_WORKER_REDIS_POOL_SIZE` | 16 |
| `REDIS_MIN_IDLE_CONNS` | 10 | `SUB2API_WORKER_REDIS_MIN_IDLE_CONNS` | 2 |

Install `sub2api-pool-contract.sh` with both release helpers via
`install-autodeploy.sh`. The installer preserves existing release settings.
A forward Gateway release takes each explicit value first, then the source
container's environment. Missing keys stay absent. Set all six Gateway
values to adopt this budget on an existing host. A stale or duplicate
value blocks candidate reuse. Rebuild the inactive candidate through the
normal release procedure. Historical recovery uses the target's own values.
Worker `--sync` discards all six inherited keys, applies its own budget and
verifies exactly one matching entry per key before start.

Use decimal integers. Gateway PG and Redis sizes allow 1–256 and 1–4096
respectively, Worker sizes 1–32 and 1–128. Idle counts allow zero up to
their corresponding pool sizes. Both PG durations allow 1–1440 minutes
with idle time at most the lifetime. These per-process checks do not
guarantee headroom on the shared server.

Check startup logs by `process_mode` for the effective PG and Redis values.
PG limits above 16 for Worker or 64 for Gateway/all trigger a budget warning.
Every 60 seconds the `database connection pool stats` log reports
`sql.DBStats` occupancy, total and interval wait counts and durations (ms),
and idle/lifetime closures. It rises from INFO to WARN on any increase in
`wait_count` or at least 80% utilization. Compare `wait_count_delta` and
`wait_duration_delta_ms` across slots with database headroom before resizing.

### Production release installation

Official upstream changes are deliberately merged into fork `main` by a
maintainer first. The release server does not poll or merge the official
upstream itself.

Install the root-owned receiver, release service, and runtime recovery guard on
the production host:

```bash
sudo deploy/install-autodeploy.sh \
  --production-branch main \
  --production-repo https://github.com/Turtle-Li/sub2api.git

/opt/sub2api/scripts/sub2api-autodeploy.sh --check
journalctl -u sub2api-autodeploy.service -n 100 --no-pager
systemctl status sub2api-runtime-guard.timer --no-pager
```

Wait for the latest `CI` (`backend-ci.yml`) run on the reviewed `main` SHA
to complete successfully, then explicitly dispatch `.github/workflows/sub2api-production-deploy.yml` from
`main`. The workflow builds the dispatch commit, rather than the branch tip
when the runner starts. Pass `expected_commit` with the reviewed full SHA to
fail before building if the dispatch captured a different commit. The workflow
refuses other refs, requires successful CI for that same SHA, and aborts if
`main` advances while the image is building.
It requires the repository secrets
`SUB2API_DEPLOY_SSH_KEY`, `SUB2API_DEPLOY_HOST`,
`SUB2API_DEPLOY_PORT`, `SUB2API_DEPLOY_USER`, and
`SUB2API_DEPLOY_KNOWN_HOSTS`. The live configuration is
`/etc/sub2api-autodeploy.env`, and server logs are stored in
`/var/log/sub2api-release/`. Build cache remains on GitHub Actions; no image
registry credentials are needed because the archive is transferred directly.

For a DNS-only multi-origin API, install each node with
`--health-resolve api.turtleligpt.com:443:NODE_PUBLIC_IPV4`. This makes release
and runtime-recovery health checks verify the local origin with the production
hostname and certificate instead of following a DNS answer to a peer.

The installer also places `verify_image_route_contract.py` beside the
root-owned release and runtime scripts. Blue-green releases and the runtime
guard run it against both the adapted startup JSON and the active Caddy Admin
API JSON. It proves that `api.turtleligpt.com` reaches the Sub2API application
for the supported root and `/v1` image routes before a Caddy mutation is
committed. The transport verifier sends empty unauthenticated requests to the
same routes and expects `401`; repeated probes can receive `429` from the
invalid-auth abuse limiter, which is logged as rate-limited reachability
evidence rather than treated as a route failure. This checks edge reachability
without creating a paid image task. The external-certificate template keeps the entire gateway
surface (including Codex, Antigravity, media, voice, and search aliases) in an
explicit allowlist, while the web/panel `/api/v1/*` tree remains on its own web
origin. `/v1/images/batches` is the canonical batch route, including its list
and item operations; a root batch alias is intentionally not part of the
contract.

For production releases, set `SUB2API_RELEASE_REAL_REQUEST_PROBE_ENABLED=true`
only after provisioning the dedicated probe API key through Vault into the
root-owned, mode-`0600` file configured by
`SUB2API_RELEASE_REAL_REQUEST_PROBE_KEY_FILE`. The blue-green helper then runs
an authenticated `/v1/models` check and one non-streaming `/responses` request
against the candidate container before changing Caddy. The probe executes on
the release server itself, so it exercises that server's real upstream egress;
any non-2xx response or malformed JSON leaves the old generation serving and
retains the candidate for diagnosis. Rollback explicitly disables this gate.

If a rollback is needed after Caddy may have reached the candidate, the
canonical server release first changes the shared traffic-state file to
`draining` in place, waits for candidate in-flight requests to reach zero, and
calls the candidate's monitor-token-protected
`GET /internal/refund-rollback-readiness` endpoint. Only a `2xx` response containing a JSON object with `ready: true` and integer
`entitlement_reserved_reviewed_pending_count: 0` allows the previous generation
to take over. HTML, empty/malformed JSON, missing fields and nonzero counts
fail closed even when the HTTP status is 200. Immediately before its live
`caddy reload`, a server-coordinated helper atomically records
`RECOVERY_OWNER=server-wrapper` and `LIVE_RELOAD_ATTEMPTED=true` in the
Caddy transaction. This covers a reload that applies and still returns an
error, or a process interruption immediately after the call. The helper then
retains the transaction, target, and local release state instead of restoring
Caddy itself.

For that retained transaction, the wrapper matches its recorded old/candidate
upstreams before trusting any Caddy view. It always runs the drain and
readiness gate, including when host, startup, and Admin views already point to
old. An invalid, non-`2xx` or unreachable readiness response retains all evidence; old or
ambiguous views remain `draining`, while a conclusively candidate-only view can
return to its prior admission state. Do not run the blue-green helper directly,
delete either transaction, or make direct Caddy/container changes. After the
candidate has reconciled, resume only through:

```bash
sudo /opt/sub2api/scripts/sub2api-server-release.sh --recover-retained-caddy-exposure
```

That command reacquires the canonical maintenance lock, repeats the gate, then
explicitly restores and verifies all three Caddy views to old, finalizes
`abort-local` (which restores admission), and removes the retained target. A
normal helper invocation refuses a wrapper-owned live-reload transaction, so it
cannot bypass this gate. If the guarded restoration completed but the process
ended before local finalization, leave Caddy untouched and use
`sudo systemctl start sub2api-runtime-guard.service` to run the existing
`recover-local` finalizer against the verified Caddy-selected generation.
If readiness has passed but a later restoration step fails, admission is
restored only while every Caddy view still points to the candidate; an old or
ambiguous Caddy direction remains fenced for the same recovery transaction.

`PAYMENT_REVIEWED_REFUNDS_ENABLED` is private rollout state for reviewed refund
reservations and provider creation. It must be absent or `false` during this
first compatibility release from `ec7`. Only after the candidate release is
committed and every old `ec7` request process has stopped may the authorized
operator use the gate's compare-and-swap transition to set it to `true`. A
known provider refund ID remains queryable while the gate is off, so money that
may already have moved can still converge safely.

Before a planned rollback to a binary without this refund contract, first set
request admission to draining and wait for request in-flight count zero. Keep
the refund gate enabled while existing durable refund attempts finish; require
refund rollback readiness zero, then compare-and-swap the gate to `false`
immediately before restoring the old binary. With admission still drained, no
new reservation can enter between those steps. Do not expose this switch in
public application configuration or treat Caddy traffic selection alone as
permission to enable it.

### Guarded reviewed-refund enable/disable

The installer places `sub2api-reviewed-refunds-rollout.sh` alongside the other
root-owned helpers. Invoke it only with the exact reviewed full commit and
Caddy-selected application container:

```bash
# First activation: expected setting is absent. Use false if it was disabled.
sudo /opt/sub2api/scripts/sub2api-reviewed-refunds-rollout.sh FULL_COMMIT sub2api-green absent
# Planned incompatible rollback: expected setting is true.
sudo /opt/sub2api/scripts/sub2api-reviewed-refunds-rollout.sh FULL_COMMIT sub2api-green true
```

The third argument is the **expected current state**, never a blind desired
value: `absent` or `false` enables, and `true` disables. A stale CAS fails.
The helper acquires the canonical maintenance lock, rejects retained release
transactions, validates the immutable image/source/revision and target health,
requires host/startup/Admin Caddy JSON to select only that target, and rejects
other canonical or source-labeled Sub2API application writers. The two
known Vault agents are exempt only after their command, isolated network,
filesystem, privileges and socket mounts match the documented sidecar contract;
a container name alone is not an exemption. It repeats those proofs immediately before the in-container monitor-authenticated CAS.
The token remains inside the target namespace. No database credential is
required on the application host.

Enable requires accepting/active state and zero reserved reviewed refunds.
Disable uses the existing node-state drain (preserving the traffic file's
bind-mounted inode and putting background claims in standby), waits for zero
in-flight requests and zero reserved refunds, then invokes the CAS. Generic
readyz deliberately fails during draining and is not a disable prerequisite.
Durable refund reconciliation remains allowed in standby. A failure or CAS
conflict leaves the node drained; resolve the reported financial/operational
state before retrying. Successful disable also leaves it drained for the
planned rollback. Do not reopen admission between disable and old-code
restoration.

This helper proves the documented single-origin Docker topology. Retired
remote writers must remain excluded by the existing database/Redis allowlist;
a multi-origin change needs an explicit cross-host inventory/fence first.
An intentionally removed candidate in a retained-Caddy transaction cannot be
replaced by an old-generation readiness guess: preserve the transaction and
reconstruct the exact compatible candidate under the maintenance boundary
before retrying guarded recovery.

The production helper recognizes `sub2api-blue`, `sub2api-green`, and the
legacy `sub2api` application name. Long-lived Responses WebSocket connections
can keep an old color draining after a release, so the helper resolves the
active color from Caddy and selects only an absent or stopped target. A later
release fails closed while any inactive application container is still
running, because every application container also consumes shared background
queues even when Caddy sends it no HTTP traffic. Let the drain monitor stop the
old color, or verify that it has zero active connections before stopping it.
After the switch passes all rollback gates, the release helper launches that
monitor as an independent transient systemd unit. This is required because the
automatic release service is `Type=oneshot`: a plain `nohup` child is still
killed with the service cgroup when the release command exits. The unit name is
recorded in the release log directory as `drain-unit.name`, and its output is
written to `drain-monitor.log`.
`SUB2API_RELEASE_ALLOW_PREEXISTING_DRAINING_CONTAINER=true` is an emergency
override for deployments where background queues are disabled or the operator
has separately fenced their consumers; it should not be enabled on normal
Sub2API production hosts.

For already-authorized sequential releases, the owner explicitly requires old
connections to drain naturally (2026-11-08). If an inactive generation remains,
verify its exact generation-state environment/bind mount, read-only mount and
`standby` contents both on host and inside the container. With a free third
slot, use the existing retained-drain option for that one coordinator process;
do not persistently change the root configuration default. The normal
maintenance lock, candidate/rollback gates and background ownership handoff
remain required. Reattach monitors for any older retained generation to the
new active slot, because its previous active-slot expectation is now obsolete.
The digest-bound Caddy receiver supports blue, green and legacy `sub2api`;
mixed/unknown application upstreams remain rejected and its input stays
blue-only. It retains host-managed exact-path proxy blocks from the verified
live-file backup, not from the uploaded template. The supported shape is a
leading `handle /literal-path` containing a single plain `reverse_proxy`
to an independent upstream on the API site. The template must keep its
`# sub2api: preserve host-managed exact-path proxies` insertion point.
Mixed backend pools, unsupported routing layouts, or any change to those
routes' adapted scope, order or target fail before writing or reloading.

The Caddy receiver allows up to 118 seconds of strictly verified, loopback-pinned
HTTPS readiness after configuration convergence, because first ACME issuance
continues asynchronously after reload. Exhaustion still forces rollback.
For its own retained `.sub2api-caddy-config-release-transaction.env` only, a
root operator may run the receiver with `--acknowledge-rollback COMMIT DIGEST`
and the original complete template on stdin. This does not reload or change
Caddy/application state: it requires the exact recorded source and protected
backup/candidate hashes, matching active image revision, no other pending
transaction, all three views restored to the recorded old configuration, and
successful HTTPS health. It then moves the fence to the backup's
`.rolled-back.env` evidence file. Any ambiguity remains fenced; do not remove
the transaction by hand. This mode is not exposed by the forced-command
GitHub account and does not recover blue-green or other transaction formats.

On a dual-node rollback or canary origin that must continue serving requests
without consuming shared background work, set
`SUB2API_RELEASE_BACKGROUND_MODE=preserve-standby` for the audited release
invocation. The helper requires the current generation to be
`traffic=accepting ... background=standby`, records that final state in the
durable local transaction, and keeps the selected generation standby on
commit, rollback, and crash recovery. The default `activate` mode retains the
normal single-owner transfer behavior. Before intentionally transferring
background ownership to this node, restore `activate` and use the coordinated
cross-node ownership runbook; do not leave `preserve-standby` as an accidental
permanent override.

For the fixed-egress cache migration only,
`SUB2API_RELEASE_FIXED_EGRESS_COMPATIBILITY_MODE` controls the application
environment written into the new blue-green generation. Valid values are
`preserve` (ordinary default), `true` (Phase A: old-writer-compatible, no
account retirement fences), and `false` (normal-final: strict fixed-egress
validation and permanent fences enabled). Prepared-target validation rejects a
container created for the opposite explicit mode or for a mode different from
the active source when `preserve` is used; an absent preserve source is rejected.
The Phase-A application also rejects proxy CAS at both service and repository
boundaries. Use the same immutable image for both stages and follow the ordered
inventory/fence/CAS gates in
`../docs/operations/SUB2_DUAL_NODE_RUNTIME_CERT_EGRESS.md`.

### Release the application with the current Caddy routes

For an ordinary app release, use `deployment_target=aws-candidate` with
`deploy_caddy=false` (the default). On production, verify the first attachment
of the private release router before an ordinary release. The same image
receiver then gradually switches new traffic without reloading Caddy. The
legacy direct path still reloads Caddy; do not use it as a fallback without
separate approval for the connection interruption.
See the [connection-safe cutover runbook](CONNECTION_SAFE_CUTOVER_RUNBOOK.md)
for installation, emergency force cutover, recovery, and verification.

Set `deploy_caddy=true` only for an approved edge configuration change. The
production receiver is installed separately from the app image: verify its
trusted revision and route-retention support before using this option.
The workflow reports the image switch and the Caddy publication separately.
If the image switch succeeds and Caddy fails, the run still fails; verify live
application and Caddy state before retrying either part. See the
[host-managed proxy incident](CADDY_HOST_MANAGED_PROXY_20261129.md).

### Build an image without updating the old origin

Dispatch `.github/workflows/sub2api-production-deploy.yml` from `main` with
`build_only=true` to build and retain a verified image artifact without
setting up deployment SSH credentials or contacting either application host.
The default remains the existing production blue-green release. Both modes
use the same serialized workflow, exact source/OCI label and compressed archive
checks, and reject a build if `main` advances before publication.

Build-only output is `sub2api-image-<full-commit>` with one-day retention. It
contains the zstd Docker archive and `sub2api-image-metadata.json` recording the
revision, version, image tag, source, platform, archive SHA-256/byte count and
GitHub run ID. Verify those fields against the approved commit and completed
GitHub build, then verify the actual archive hash and size before transfer.

For an authorized Azure standby release, feed that archive to the installed
`sub2api-github-image-release.sh COMMIT VERSION ARCHIVE_DIGEST` receiver with
`SUB2API_RELEASE_BACKGROUND_MODE=preserve-standby`. The receiver and normal
blue-green helper retain their identity checks, maintenance locking, local
health probes and rollback. Recheck the candidate's current state and inactive
slot first. This route obtains a candidate image without replacing the old
origin's rollback version; it does not transfer background ownership or DNS.

### GCP Taiwan Premium transport ingress

The retained GCP Taiwan Premium address now runs the approved HAProxy
transport-only ingress for isolated explicit-IP canaries. It is not an
application, database, worker, or OAuth-egress node, and production DNS remains
on the old origin. Its exact resource identity, three-carrier evidence,
versioned configuration, live validation, rollback, and remaining cutover
gates are recorded in
[`gcp-taiwan-line/README.md`](gcp-taiwan-line/README.md). Do not install another
line protocol, release the tested address, add runtime credentials, or change
traffic/DNS as part of an ordinary application release.

### Runtime recovery and historical fallback

`install-autodeploy.sh` enables `sub2api-runtime-guard.timer` by default. The
timer arms its first check when the timer is activated and schedules later
checks 30 seconds after each completed run; systemd may add up to five seconds
of randomized delay. Installation explicitly restarts an already-active timer
so an elapsed unit receives a fresh schedule. It does not build, pull, or
create application containers. Every run acquires the same
`/run/sub2api-maintenance/sub2api-maintenance.lock` used by production releases,
then:

1. starts and verifies PostgreSQL, Redis, and Caddy, restarting a dependency
   once if it remains unhealthy;
2. resolves the active application from the host Caddyfile and requires the
   host file, Caddy startup file, and live Admin API to agree;
3. starts or restarts that active container and verifies its internal and
   public health endpoints;
4. before an active candidate can be replaced by a stopped historical slot, or
   by the single healthy old slot already draining, requires the dual-node
   runtime admission contract, drains new requests in the shared traffic-state
   inode, waits for zero candidate in-flight requests, and calls the
   monitor-token-protected `GET /internal/refund-rollback-readiness` endpoint;
   only a `2xx` result with valid ready/zero-pending JSON permits the active slot to be stopped;
5. delegates the traffic change to the audited blue-green helper, then verifies
   Docker health, the three Caddy views, and the public health endpoint.

The failed active and historical fallback are never intentionally kept running
as two healthy queue consumers. Ambiguous Caddy state, multiple running old
slots, a missing historical container, OOM/non-zero historical exits, or lock
contention all fail closed. Lock contention is a successful no-op because a
release or other planned maintenance owns the runtime at that moment.
An unavailable, non-`2xx` or invalid-JSON refund-readiness endpoint restores the pre-gate
traffic state in place (normally `accepting`), leaves Caddy on the candidate,
and does not start or promote the historical binary. A runtime guard cannot
make this historical fallback in a legacy runtime that lacks the dual-node
traffic file and health-token mounts. After the candidate has reconciled its
reservations, use `sudo systemctl start sub2api-runtime-guard.service`; the
service owns the maintenance lock and invokes `sub2api-node-state.sh recover-local`
to finalize a retained local-release transaction against the verified
Caddy-selected generation. Do not rerun the server release script,
delete the transaction, or alter Caddy/container state by hand. The drain
monitor also takes this lock around its final Caddy revalidation and
`docker stop`, so it cannot stop an old slot while the guard is promoting it.

A retained `.sub2api-blue-green-caddy-transaction.env` is intentionally not a
timer no-op: the runtime guard fails visibly on every scheduled run and makes
no lifecycle change until the transaction is resolved. A legacy/helper-owned
transaction can use its existing helper recovery procedure. If it contains
`RECOVERY_OWNER=server-wrapper` and `LIVE_RELOAD_ATTEMPTED=true`, do **not**
run the helper directly: use
`sudo /opt/sub2api/scripts/sub2api-server-release.sh --recover-retained-caddy-exposure`
so the refund-readiness gate runs before Caddy changes. Never delete the
transaction file by hand or suppress the repeated service failure.

The certificate receiver and drain monitor are intentionally not Caddyfile
transaction writers. The receiver validates and reloads a rendered stream
without modifying the bound startup file; the drain monitor only revalidates
the selected generation and stops an inactive container under the maintenance
lock. Their lack of the three Caddy transaction fences is therefore an audited
exemption, not an alternate mutation path.

Use the guard for emergency recovery instead of guessing a Compose service or
container color:

```bash
sudo systemctl start sub2api-runtime-guard.service
sudo journalctl -u sub2api-runtime-guard.service -n 100 --no-pager
```

Any manual database cutover or application/Caddy lifecycle command must also
hold `/run/sub2api-maintenance/sub2api-maintenance.lock`. A production release
acquires it internally. Do not wrap the release command in a second `flock`
invocation.

### Shared maintenance-lock safety

The installer and every lock consumer create the `/run/sub2api-maintenance`
parent as `root:root` mode `0700`, then create the shared lock as a one-link
`root:root` mode `0600` regular file. Symlinks, non-regular files, unexpected
owners, permissive modes, and hard links fail closed before `flock`; a valid
already-held lock retains the caller's documented busy/no-op behavior. Shell
redirection has no native `O_NOFOLLOW`, so the implementation checks the
private parent and lock metadata both before and after opening, and confirms
the pathname matches the open descriptor inode. This prevents unprivileged
replacement races; root remains trusted. Existing configurations that still
name `/run/lock/sub2api-maintenance.lock` must be migrated with
`install-autodeploy.sh --replace-config`: before it writes configuration,
scripts, or systemd units, the installer non-blockingly holds both that exact
legacy inode and the canonical private lock through exit. A held legacy lock
therefore fails without changing deployment state. Production accepts no
`SUB2API_MAINTENANCE_LOCK_FILE` override; the caller-owned alternate-path
switch is restricted to hermetic deployment tests. A short-lived supervisor,
rather than `install` or `systemctl` descendants, owns the fence descriptors,
so a persistent child cannot keep either lock busy after installation exits.

GitHub workflow concurrency serializes production runs. The receiver also holds
an exclusive upload/release lock and fails closed if another release is in
progress. The archive defaults to a 1 GiB compressed size limit, configurable
with `SUB2API_GITHUB_IMAGE_MAX_BYTES`.

Install the dedicated forced-command account before adding the key to GitHub:

```bash
sudo deploy/install-github-deploy-trigger.sh \
  --public-key-file /path/to/sub2api-github-deploy.pub
```

The account has no interactive shell access. Its key accepts only the validated
`deploy-image COMMIT VERSION ARCHIVE_DIGEST` and
`deploy-caddy COMMIT CONFIG_DIGEST` protocols. The first performs the verified
blue-green image release; the second applies the reviewed AWS Caddy template
under the same host-wide maintenance lock with validation and rollback. Neither
protocol can start the legacy source-build service or run arbitrary commands.

`sub2api-autodeploy.timer` is disabled by default. It can be explicitly used
by a root operator as a source-build recovery fallback with
`sudo deploy/install-autodeploy.sh --enable-timer`, but it is not part of the
normal production path.

## Files

| File | Description |
|------|-------------|
| `docker-compose.yml` | Docker Compose configuration (named volumes) |
| `docker-compose.local.yml` | Docker Compose configuration (local directories, easy migration) |
| `docker-deploy.sh` | **One-click Docker deployment script (recommended)** |
| `install-github-deploy-trigger.sh` | Installs the restricted GitHub Actions deploy-key account |
| `sub2api-github-deploy-trigger.sh` | Forced SSH command that validates the deploy protocol |
| `sub2api-github-image-release.sh` | Validates and loads a GitHub-built image before blue-green release |
| `sub2api-caddy-config-release.sh` | Validates, projects, activates, and verifies the AWS Caddy template with rollback |
| `sub2api-server-release.sh` | Runs preflight, blue-green switch, verification, rollback, and draining |
| `sub2api-drain-monitor.sh` | Waits for a drained slot to become idle and stops it under the maintenance lock |
| `sub2api-maintenance-lock.sh` | Validates and opens the private shared maintenance lock for root-owned helpers |
| `sub2api-image-upscale-config.sh` | Atomically installs or toggles the fixed non-secret image-upscale release block |
| `sub2api-image-upscale-vault-container.sh` | Prepares and verifies the networkless image-upscale Vault sidecar without loading secrets |
| `sub2api-runtime-guard.sh` | Recovers dependencies/active slot and safely falls back to a historical slot |
| `sub2api-runtime-guard.service` | Root-owned one-shot runtime recovery service |
| `sub2api-runtime-guard.timer` | Runs the runtime guard every 30 seconds |
| `sub2api-autodeploy.sh` | Legacy source-preparation recovery controller |
| `apple-container.sh` | Native Apple `container` lifecycle script |
| `APPLE_CONTAINER.md` | Apple `container` deployment and operations guide |
| `.env.example` | Container environment variables template |
| `DOCKER.md` | Docker Hub documentation |
| `install.sh` | One-click binary installation script |
| `install-datamanagementd.sh` | datamanagementd 一键安装脚本 |
| `sub2api.service` | Systemd service unit file |
| `sub2api-datamanagementd.service` | datamanagementd systemd service unit file |
| `DATAMANAGEMENTD_CN.md` | datamanagementd 部署与联动说明（中文） |
| `config.example.yaml` | Example configuration file |
| `EDGE_SECURITY.md` | Reverse proxy, CDN/WAF, trusted proxy, and ingress hardening guide |

---

## Apple container Deployment

Apple-silicon Macs running macOS 26 can run the complete Sub2API, PostgreSQL, and Redis stack with Apple `container` 1.1.0 or newer:

```bash
./apple-container.sh init
./apple-container.sh up
./apple-container.sh status
./apple-container.sh logs app -f
```

The script uses Apple named volumes, starts dependencies in order, and performs live readiness checks. The application container supervises the Sub2API process so the Web UI's update-and-restart flow can relaunch an updated binary. It does not provide host-level automatic startup; run `./apple-container.sh up` after a host reboot. Docker Compose remains the recommended production deployment path.

See [APPLE_CONTAINER.md](./APPLE_CONTAINER.md) for configuration, upgrades, persistence, networking behavior, and limitations.

---

## Docker Deployment (Recommended)

### Method 1: One-Click Deployment (Recommended)

Use the automated preparation script for the easiest setup:

```bash
# Download and run the preparation script
curl -sSL https://raw.githubusercontent.com/Wei-Shaw/sub2api/main/deploy/docker-deploy.sh | bash

# Or download first, then run
curl -sSL https://raw.githubusercontent.com/Wei-Shaw/sub2api/main/deploy/docker-deploy.sh -o docker-deploy.sh
chmod +x docker-deploy.sh
./docker-deploy.sh
```

**What the script does:**
- Downloads `docker-compose.local.yml` and `.env.example`
- Automatically generates secure secrets (JWT_SECRET, TOTP_ENCRYPTION_KEY, POSTGRES_PASSWORD)
- Creates `.env` file with generated secrets
- Creates necessary data directories (data/, postgres_data/, redis_data/)
- **Displays generated credentials** (POSTGRES_PASSWORD, JWT_SECRET, etc.)

**After running the script:**
```bash
# Start services
docker compose -f docker-compose.local.yml up -d

# View logs
docker compose -f docker-compose.local.yml logs -f sub2api

# If admin email/password were auto-generated, find them in logs:
docker compose -f docker-compose.local.yml logs sub2api | grep "Generated admin"

# Access Web UI
# http://localhost:8080
```

### Method 2: Manual Deployment

If you prefer manual control:

```bash
# Clone repository
git clone https://github.com/Wei-Shaw/sub2api.git
cd sub2api/deploy

# Configure environment
cp .env.example .env
chmod 600 .env
nano .env  # Set POSTGRES_PASSWORD and other required variables

# Generate secure secrets (recommended)
JWT_SECRET=$(openssl rand -hex 32)
TOTP_ENCRYPTION_KEY=$(openssl rand -hex 32)
echo "JWT_SECRET=${JWT_SECRET}" >> .env
echo "TOTP_ENCRYPTION_KEY=${TOTP_ENCRYPTION_KEY}" >> .env

# Create data directories
mkdir -p data postgres_data redis_data

# Start all services using local directory version
docker compose -f docker-compose.local.yml up -d

# View logs (check for auto-generated admin email and password)
docker compose -f docker-compose.local.yml logs -f sub2api

# Access Web UI
# http://localhost:8080
```

### Deployment Version Comparison

| Version | Data Storage | Migration | Best For |
|---------|-------------|-----------|----------|
| **docker-compose.local.yml** | Local directories (./data, ./postgres_data, ./redis_data) | ✅ Easy (tar entire directory) | Production, need frequent backups/migration |
| **docker-compose.yml** | Named volumes (/var/lib/docker/volumes/) | ⚠️ Requires docker commands | Simple setup, don't need migration |

**Recommendation:** Use `docker-compose.local.yml` (deployed by `docker-deploy.sh`) for easier data management and migration.

### How Auto-Setup Works

When using Docker Compose with `AUTO_SETUP=true`:

1. On first run, the system automatically:
   - Connects to PostgreSQL and Redis
   - Applies database migrations (SQL files in `backend/migrations/*.sql`) and records them in `schema_migrations`
   - Generates JWT secret (if not provided)
   - Creates admin account (email and password auto-generated if not provided; a provided password must be 8-72 bytes)
   - Writes config.yaml

2. No manual Setup Wizard needed - just configure `.env` and start

3. If `ADMIN_EMAIL` / `ADMIN_PASSWORD` are not set, check logs for the generated admin email (login username) and password:
   ```bash
   docker compose logs sub2api | grep "Generated admin"
   ```

### Startup and Database Recovery

Sub2API applies database migrations during application startup. PostgreSQL can
remain in its recovery/startup phase briefly after a host or Docker daemon
restart. The application retries transient PostgreSQL startup and connection
errors with bounded exponential backoff, then starts automatically when the
database becomes ready. Authentication errors, migration checksum mismatches,
SQL errors, and other permanent configuration or data errors fail immediately.

The Compose example also uses a PostgreSQL health check that verifies both
server readiness and a simple SQL query. `depends_on: condition: service_healthy`
controls dependency ordering for a fresh Compose start, but it is not a
replacement for application-level retries when Docker restores existing
containers after a host restart.

For systemd deployments, keep `Restart=always` and `RestartSec` configured in
`sub2api.service`; the application retry covers transient database startup,
while systemd remains the supervisor for permanent process exits. For
Kubernetes, use a PostgreSQL readiness probe and retain the Sub2API startup
retry behavior; configure the application liveness probe separately so a
database recovery period is not treated as a permanent process failure.

### Database Migration Notes (PostgreSQL)

- Migrations are applied in lexicographic order (e.g. `001_...sql`, `002_...sql`).
- `schema_migrations` tracks applied migrations (filename + checksum).
- Migrations are forward-only; rollback requires a DB backup restore or a manual compensating SQL script.

**Verify `users.allowed_groups` → `user_allowed_groups` backfill**

During the incremental GORM→Ent migration, `users.allowed_groups` (legacy `BIGINT[]`) is being replaced by a normalized join table `user_allowed_groups(user_id, group_id)`.

Run this query to compare the legacy data vs the join table:

```sql
WITH old_pairs AS (
  SELECT DISTINCT u.id AS user_id, x.group_id
  FROM users u
  CROSS JOIN LATERAL unnest(u.allowed_groups) AS x(group_id)
  WHERE u.allowed_groups IS NOT NULL
)
SELECT
  (SELECT COUNT(*) FROM old_pairs)           AS old_pair_count,
  (SELECT COUNT(*) FROM user_allowed_groups) AS new_pair_count;
```

### datamanagementd（数据管理）联动

如需启用管理后台“数据管理”功能，请额外部署宿主机 `datamanagementd`：

- 主进程固定探测 `/tmp/sub2api-datamanagement.sock`
- Docker 场景下需把宿主机 Socket 挂载到容器内同路径
- 详细步骤见：`deploy/DATAMANAGEMENTD_CN.md`

### Commands

For **local directory version** (docker-compose.local.yml):

```bash
# Start services
docker compose -f docker-compose.local.yml up -d

# Stop services
docker compose -f docker-compose.local.yml down

# View logs
docker compose -f docker-compose.local.yml logs -f sub2api

# Restart Sub2API only
docker compose -f docker-compose.local.yml restart sub2api

# Update to latest version
docker compose -f docker-compose.local.yml pull
docker compose -f docker-compose.local.yml up -d

# Remove all data (caution!)
docker compose -f docker-compose.local.yml down
rm -rf data/ postgres_data/ redis_data/
```

For **named volumes version** (docker-compose.yml):

```bash
# Start services
docker compose up -d

# Stop services
docker compose down

# View logs
docker compose logs -f sub2api

# Restart Sub2API only
docker compose restart sub2api

# Update to latest version
docker compose pull
docker compose up -d

# Remove all data (caution!)
docker compose down -v
```

### Environment Variables

| Variable | Required | Default | Description |
|----------|----------|---------|-------------|
| `POSTGRES_PASSWORD` | **Yes** | - | PostgreSQL password |
| `JWT_SECRET` | **Recommended** | *(auto-generated)* | JWT secret (fixed for persistent sessions) |
| `TOTP_ENCRYPTION_KEY` | **Recommended** | *(auto-generated)* | TOTP encryption key (fixed for persistent 2FA) |
| `SERVER_PORT` | No | `8080` | Server port |
| `ADMIN_EMAIL` | No | *(auto-generated)* | Admin email (login username) |
| `ADMIN_PASSWORD` | No | *(auto-generated)* | Admin password (8-72 bytes) |
| `TZ` | No | `Asia/Shanghai` | Timezone |
| `UPDATE_GITHUB_TOKEN` | No | *(empty)* | Token for `api.github.com` release checks only; asset downloads remain anonymous. |
| `GEMINI_OAUTH_CLIENT_ID` | No | *(builtin)* | Google OAuth client ID (Gemini OAuth). Leave empty to use the built-in Gemini CLI client. |
| `GEMINI_OAUTH_CLIENT_SECRET` | No | *(builtin)* | Google OAuth client secret (Gemini OAuth). Leave empty to use the built-in Gemini CLI client. |
| `GEMINI_OAUTH_SCOPES` | No | *(default)* | OAuth scopes (Gemini OAuth) |
| `GEMINI_QUOTA_POLICY` | No | *(empty)* | JSON overrides for Gemini local quota simulation (Code Assist only). |

See `.env.example` for all available options.

> **Note:** The `docker-deploy.sh` script automatically generates `JWT_SECRET`, `TOTP_ENCRYPTION_KEY`, and `POSTGRES_PASSWORD` for you.

### Easy Migration (Local Directory Version)

When using `docker-compose.local.yml`, all data is stored in local directories, making migration simple:

```bash
# On source server: Stop services and create archive
cd /path/to/deployment
docker compose -f docker-compose.local.yml down
cd ..
tar czf sub2api-complete.tar.gz deployment/

# Transfer to new server
scp sub2api-complete.tar.gz user@new-server:/path/to/destination/

# On new server: Extract and start
tar xzf sub2api-complete.tar.gz
cd deployment/
docker compose -f docker-compose.local.yml up -d
```

Your entire deployment (configuration + data) is migrated!

---

## Gemini OAuth Configuration

Sub2API supports three methods to connect to Gemini:

### Method 1: Code Assist OAuth (Recommended for GCP Users)

**No configuration needed** - always uses the built-in Gemini CLI OAuth client (public).

1. Leave `GEMINI_OAUTH_CLIENT_ID` and `GEMINI_OAUTH_CLIENT_SECRET` empty
2. In the Admin UI, create a Gemini OAuth account and select **"Code Assist"** type
3. Complete the OAuth flow in your browser

> Note: Even if you configure `GEMINI_OAUTH_CLIENT_ID` / `GEMINI_OAUTH_CLIENT_SECRET` for AI Studio OAuth,
> Code Assist OAuth will still use the built-in Gemini CLI client.

**Requirements:**
- Google account with access to Google Cloud Platform
- A GCP project (auto-detected or manually specified)

**How to get Project ID (if auto-detection fails):**
1. Go to [Google Cloud Console](https://console.cloud.google.com/)
2. Click the project dropdown at the top of the page
3. Copy the Project ID (not the project name) from the list
4. Common formats: `my-project-123456` or `cloud-ai-companion-xxxxx`

### Method 2: AI Studio OAuth (For Regular Google Accounts)

Requires your own OAuth client credentials.

**Step 1: Create OAuth Client in Google Cloud Console**

1. Go to [Google Cloud Console - Credentials](https://console.cloud.google.com/apis/credentials)
2. Create a new project or select an existing one
3. **Enable the Generative Language API:**
   - Go to "APIs & Services" → "Library"
   - Search for "Generative Language API"
   - Click "Enable"
4. **Configure OAuth Consent Screen** (if not done):
   - Go to "APIs & Services" → "OAuth consent screen"
   - Choose "External" user type
   - Fill in app name, user support email, developer contact
   - Add scopes: `https://www.googleapis.com/auth/generative-language.retriever` (and optionally `https://www.googleapis.com/auth/cloud-platform`)
   - Add test users (your Google account email)
5. **Create OAuth 2.0 credentials:**
   - Go to "APIs & Services" → "Credentials"
   - Click "Create Credentials" → "OAuth client ID"
   - Application type: **Web application** (or **Desktop app**)
   - Name: e.g., "Sub2API Gemini"
   - Authorized redirect URIs: Add `http://localhost:1455/auth/callback`
6. Copy the **Client ID** and **Client Secret**
7. **⚠️ Publish to Production (IMPORTANT):**
   - Go to "APIs & Services" → "OAuth consent screen"
   - Click "PUBLISH APP" to move from Testing to Production
   - **Testing mode limitations:**
     - Only manually added test users can authenticate (max 100 users)
     - Refresh tokens expire after 7 days
     - Users must be re-added periodically
   - **Production mode:** Any Google user can authenticate, tokens don't expire
   - Note: For sensitive scopes, Google may require verification (demo video, privacy policy)

**Step 2: Configure Environment Variables**

```bash
GEMINI_OAUTH_CLIENT_ID=your-client-id.apps.googleusercontent.com
GEMINI_OAUTH_CLIENT_SECRET=GOCSPX-your-client-secret

# 可选：如需使用 Gemini CLI 内置 OAuth Client（Code Assist / Google One）
# 安全说明：本仓库不会内置该 client_secret，请在运行环境通过环境变量注入。
# GEMINI_CLI_OAUTH_CLIENT_SECRET=GOCSPX-your-built-in-secret
```

**Step 3: Create Account in Admin UI**

1. Create a Gemini OAuth account and select **"AI Studio"** type
2. Complete the OAuth flow
   - After consent, your browser will be redirected to `http://localhost:1455/auth/callback?code=...&state=...`
   - Copy the full callback URL (recommended) or just the `code` and paste it back into the Admin UI

### Method 3: API Key (Simplest)

1. Go to [Google AI Studio](https://aistudio.google.com/app/apikey)
2. Click "Create API key"
3. In Admin UI, create a Gemini **API Key** account
4. Paste your API key (starts with `AIza...`)

### Comparison Table

| Feature | Code Assist OAuth | AI Studio OAuth | API Key |
|---------|-------------------|-----------------|---------|
| Setup Complexity | Easy (no config) | Medium (OAuth client) | Easy |
| GCP Project Required | Yes | No | No |
| Custom OAuth Client | No (built-in) | Yes (required) | N/A |
| Rate Limits | GCP quota | Standard | Standard |
| Best For | GCP developers | Regular users needing OAuth | Quick testing |

---

## Binary Installation

For production servers using systemd.

### One-Line Installation

```bash
curl -sSL https://raw.githubusercontent.com/Wei-Shaw/sub2api/main/deploy/install.sh | sudo bash
```

### Manual Installation

1. Download the latest release from [GitHub Releases](https://github.com/Wei-Shaw/sub2api/releases)
2. Extract and copy the binary to `/opt/sub2api/`
3. Copy `sub2api.service` to `/etc/systemd/system/`
4. Run:
   ```bash
   sudo systemctl daemon-reload
   sudo systemctl enable sub2api
   sudo systemctl start sub2api
   ```
5. Open the Setup Wizard in your browser to complete configuration

### Commands

```bash
# Install
sudo ./install.sh

# Upgrade
sudo ./install.sh upgrade

# Uninstall
sudo ./install.sh uninstall
```

### Service Management

```bash
# Start the service
sudo systemctl start sub2api

# Stop the service
sudo systemctl stop sub2api

# Restart the service
sudo systemctl restart sub2api

# Check status
sudo systemctl status sub2api

# View logs
sudo journalctl -u sub2api -f

# Enable auto-start on boot
sudo systemctl enable sub2api
```

### Configuration

#### Server Address and Port

During installation, you will be prompted to configure the server listen address and port. These settings are stored in the systemd service file as environment variables.

To change after installation:

1. Edit the systemd service:
   ```bash
   sudo systemctl edit sub2api
   ```

2. Add or modify:
   ```ini
   [Service]
   Environment=SERVER_HOST=0.0.0.0
   Environment=SERVER_PORT=3000
   ```

3. Reload and restart:
   ```bash
   sudo systemctl daemon-reload
   sudo systemctl restart sub2api
   ```

#### Gemini OAuth Configuration

If you need to use AI Studio OAuth for Gemini accounts, add the OAuth client credentials to the systemd service file:

1. Edit the service file:
   ```bash
   sudo nano /etc/systemd/system/sub2api.service
   ```

2. Add your OAuth credentials in the `[Service]` section (after the existing `Environment=` lines):
   ```ini
   Environment=GEMINI_OAUTH_CLIENT_ID=your-client-id.apps.googleusercontent.com
   Environment=GEMINI_OAUTH_CLIENT_SECRET=GOCSPX-your-client-secret
   ```

   如需使用“内置 Gemini CLI OAuth Client”（Code Assist / Google One），还需要注入：
   ```ini
   Environment=GEMINI_CLI_OAUTH_CLIENT_SECRET=GOCSPX-your-built-in-secret
   ```

3. Reload and restart:
   ```bash
   sudo systemctl daemon-reload
   sudo systemctl restart sub2api
   ```

> **Note:** Code Assist OAuth does not require any configuration - it uses the built-in Gemini CLI client.
> See the [Gemini OAuth Configuration](#gemini-oauth-configuration) section above for detailed setup instructions.

#### Application Configuration

The main config file is at `/etc/sub2api/config.yaml` (created by Setup Wizard).

### Prerequisites

- Linux server (Ubuntu 20.04+, Debian 11+, CentOS 8+, etc.)
- PostgreSQL 14+
- Redis 6+
- systemd

### Directory Structure

```
/opt/sub2api/
├── sub2api              # Main binary
├── sub2api.backup       # Backup (after upgrade)
└── data/                # Runtime data

/etc/sub2api/
└── config.yaml          # Configuration file
```

---

## Troubleshooting

### Docker

For **local directory version**:

```bash
# Check container status
docker compose -f docker-compose.local.yml ps

# View detailed logs
docker compose -f docker-compose.local.yml logs --tail=100 sub2api

# Check database connection
docker compose -f docker-compose.local.yml exec postgres pg_isready

# Check Redis connection
docker compose -f docker-compose.local.yml exec redis redis-cli ping

# Restart all services
docker compose -f docker-compose.local.yml restart

# Check data directories
ls -la data/ postgres_data/ redis_data/
```

For **named volumes version**:

```bash
# Check container status
docker compose ps

# View detailed logs
docker compose logs --tail=100 sub2api

# Check database connection
docker compose exec postgres pg_isready

# Check Redis connection
docker compose exec redis redis-cli ping

# Restart all services
docker compose restart
```

### Binary Install

```bash
# Check service status
sudo systemctl status sub2api

# View recent logs
sudo journalctl -u sub2api -n 50

# Check config file
sudo cat /etc/sub2api/config.yaml

# Check PostgreSQL
sudo systemctl status postgresql

# Check Redis
sudo systemctl status redis
```

### Common Issues

1. **Port already in use**: Change `SERVER_PORT` in `.env` or systemd config
2. **Database connection failed**: Check PostgreSQL is running and credentials are correct
3. **Redis connection failed**: Check Redis is running and password is correct
4. **Permission denied**: Ensure proper file ownership for binary install

---

## TLS Fingerprint Configuration

Sub2API supports TLS fingerprint simulation to make requests appear as if they come from the official Claude CLI (Node.js client).

> **💡 Tip:** Visit **[tls.sub2api.org](https://tls.sub2api.org/)** to get TLS fingerprint information for different devices and browsers.

### Default Behavior

- Built-in `claude_cli_v2` profile simulates Node.js 20.x + OpenSSL 3.x
- JA3 Hash: `1a28e69016765d92e3b381168d68922c`
- JA4: `t13d5911h1_a33745022dd6_1f22a2ca17c4`
- Profile selection: `accountID % profileCount`

### Configuration

```yaml
gateway:
  tls_fingerprint:
    enabled: true  # Global switch
    profiles:
      # Simple profile (uses default cipher suites)
      profile_1:
        name: "Profile 1"

      # Profile with custom cipher suites (use compact array format)
      profile_2:
        name: "Profile 2"
        cipher_suites: [4866, 4867, 4865, 49199, 49195, 49200, 49196]
        curves: [29, 23, 24]
        point_formats: 0

      # Another custom profile
      profile_3:
        name: "Profile 3"
        cipher_suites: [4865, 4866, 4867, 49199, 49200]
        curves: [29, 23, 24, 25]
```

### Profile Fields

| Field | Type | Description |
|-------|------|-------------|
| `name` | string | Display name (required) |
| `cipher_suites` | []uint16 | Cipher suites in decimal. Empty = default |
| `curves` | []uint16 | Elliptic curves in decimal. Empty = default |
| `point_formats` | []uint8 | EC point formats. Empty = default |

### Common Values Reference

**Cipher Suites (TLS 1.3):** `4865` (AES_128_GCM), `4866` (AES_256_GCM), `4867` (CHACHA20)

**Cipher Suites (TLS 1.2):** `49195`, `49196`, `49199`, `49200` (ECDHE variants)

**Curves:** `29` (X25519), `23` (P-256), `24` (P-384), `25` (P-521)

### 2026-09-10 paid fulfillment recovery release plan

Owner requested robust automatic retry after payment fulfillment failures. Release source branch codex/payment-fulfillment-reliability is isolated from fork/main7f8b274b7d5f4b67d86b701061a30f256ddffff0. Only bounded durable-order recovery, two DB-error ACK fixes and timestamp lease ownership validation change; no database migration or payment configuration change. Final independent QA/review and exact commit/image evidence will be appended before reporting completion.

2026-09-09 18:02 UTC preflight: sub2api-candidate reports traffic=accepting active_container=sub2api-blue background=active; sub2api-new reports traffic=accepting active_container=sub2api-blue background=standby. Installed --check confirms fork/main7f8b274b baseline. Preserve those roles and memory agents. Build the reviewed fork/main commit using workflow_dispatch build_only=true, verify artifact metadata/digest, then use each installed lock-owning receiver with the same archive; Azure activate, old origin preserve-standby. Do not use default workflow deployment that could activate the old origin. Existing Caddy/health/real-request/drain gates remain in force. No public purchase enablement, DNS changes, new real charges/refunds or state injection. Rollback uses retained prior7f8b274b image through canonical helper, preserving current background ownership and all financial data.

Release completed: reviewed runtime c82e5df699575a7b4f2faa76253b7d96208ab2a7, GitHub build-only run34390838357, identical image19b7c12a530b2f4475048e7d115bc5904f79d2bd4c49d566fcb05f0acec789ba on both green generations. Azure remains background active, old origin standby; health and canonical rollback gates passed, agents preserved, payment_enabled=false, two existing paid orders remain REFUNDED with one grant/refund audit each. Full final evidence and rollback boundary: `docs/operations/PAYMENT_FULFILLMENT_RELIABILITY_20260910.md`.

### Reset-card purchase compatibility (2026-09-19)

The existing internal rollback-readiness endpoint also fences unfinished reset-card
orders with a non-v1 product snapshot. `unsettled_reset_card_purchase_count` is
omitted at zero; a nonzero count produces `ready: false` and HTTP503. Old runtimes
cannot honor quantity/auto-use promises. Keep the maintenance lock, drain and
readiness sequence; let a compatible runtime fulfill or authoritatively close
these orders, or forward-fix it. Never force an old-generation takeover or rewrite
orders to bypass the count. Details: `docs/operations/PAYMENT_RECOVERY_RESET_CARDS_20260919.md`.

### Restrictive forward-upgrade refund pause (P19)

The ordinary `true -> false` helper remains the incompatible-rollback path:
its full request drain is intentional. P19 forward rollout may instead pause
only new reviewed refunds while ordinary HTTP/WS traffic stays accepting.
This requires a migration/protocol compatibility review of old writers; a
closed refund flag alone does not prove old fulfillment writers are safe.

The authorized coordinator starts the same root-owned host helper with
`EXPECTED_COMMIT ACTIVE_CONTAINER true --forward-pause-guard` and keeps stdin
open. The helper owns the shared maintenance lock, checks the exact immutable
active image and all Caddy views, excludes other writers, and verifies zero
reviewed reservations. It prints `FORWARD_PAUSE_GUARD_READY` without changing
request admission or the setting.

Only while that guard is held, run the reviewed
`deploy/sub2api-reviewed-refunds-forward-pause.sql` through the dedicated
project database host's existing secure injection. The SQL takes the same
PostgreSQL advisory lock as refund admission, rechecks reservations (including
benefit holds when the new table exists), and CASes only
`PAYMENT_REVIEWED_REFUNDS_ENABLED=true` to `false`. `ON_ERROR_STOP` and a
post-commit acknowledgement prevent a failed transaction from looking like a
successful pause. It cannot enable refunds or change financial records.

After confirmed commit, the coordinator sends `DB_CAS_FALSE_CONFIRMED` to the
held guard. The guard rechecks topology/readiness and exits, releasing the
host lock. EOF, wrong acknowledgement or the 120-second timeout only releases
the guard; it never changes ordinary traffic. On an uncertain DB outcome,
inspect and resolve the flag before any later operation; do not automatically
re-enable it.

Then use the installed canonical image receiver for blue-green release. Let
its drain monitor retire the old writer naturally; never force-close active
WebSockets. After all old request processes have exited and the new strict
concurrency fence is reconciled, the existing enable helper verifies the new
exact image/topology and CASes `false -> true`. This guard is not a substitute
for the old drain/readiness sequence when rolling back to incompatible code.

Hermetic host-guard tests and
`deploy/tests/reviewed-refunds-forward-pause-pg-test.sh` cover live requests,
coordinator loss, pending reservations, replay refusal and the shared/exclusive
advisory-lock race. Their fixtures are local and disposable, never production.

### Unified payment webhook key rotation and readiness gate (2027-01)

`UNIFIED_PAYMENT_WEBHOOK_PUBLIC_KEYS_JSON` in the root-owned managed block now
accepts a compact single-line JSON object with **1–5** entries (active plus
retiring keys during a rotation), e.g.
`{"sub2.webhook.live.v2":"<base64>","sub2.webhook.live.v1":"<base64>"}`.
Both `sub2api-unified-payment-config.sh` and `sub2api-blue-green-release.sh`
source the shared helper `deploy/sub2api-unified-payment-contract.sh` (installed
alongside them by `deploy/install-autodeploy.sh`; hosts running the new release
scripts must also have this helper installed). Key IDs must match
`sub2.webhook.<environment>.v<1-999>` with no leading zeros, duplicates,
whitespace, or escapes, and values must be canonical 44-character Ed25519 Base64
keys with valid trailing padding bits.

An existing managed block may update **only** the
`UNIFIED_PAYMENT_WEBHOOK_PUBLIC_KEYS_JSON` line in a single rotation run (the
live `UNIFIED_PAYMENT_ENABLED` `false -> true` transition keeps its separate
exact-match rule, and rotating keys in the same run as flipping the enable flag
is rejected).

#### Candidate readiness gate

When `UNIFIED_PAYMENT_ENABLED=true`, `sub2api-blue-green-release.sh` probes the
candidate container over direct loopback via `docker exec` at
`http://127.0.0.1:<port>/internal/unified-payment-readiness` after `/health`
passes and before the real-request probe or `ROUTER_PREPARE_ONLY` exit:

- `SUB2API_RELEASE_UNIFIED_PAYMENT_READINESS`: `enforce` (default for forward
  releases) or `warn`. Forward releases abort before touching Caddy or
  `route.map` unless JSON strictly reports `enabled=true`, `ready=true`, and
  `state="ready"` within `SUB2API_RELEASE_UNIFIED_PAYMENT_READINESS_ATTEMPTS`
  (default `20`) × `SUB2API_RELEASE_UNIFIED_PAYMENT_READINESS_INTERVAL_SECONDS`
  (default `3`).
- Operators may explicitly pass `SUB2API_RELEASE_UNIFIED_PAYMENT_READINESS=warn`
  for emergency non-payment (LLM) hotfixes during a payment Vault outage.
- Rollback and recovery paths (`sub2api-server-release.sh` rollback,
  `ALLOW_ISOLATED_OLD_CONTAINER=true`, `ROUTE_CONTRACT_WARN_ONLY=true`, and
  `sub2api-router-release-lifecycle.sh` recovery) run in `warn` mode (one probe,
  tolerating HTTP `404` on older generations).
- The readiness probe is intentionally **not** wired into `/health`,
  `/internal/readyz`, `sub2api-runtime-guard.sh`, or
  `sub2api-worker-release.sh`, so a payment Vault outage never triggers
  `runtime-guard` to restart or roll back a healthy LLM gateway.

#### Key rotation order and rollback boundary

1. Add the new webhook signing key (`v(N+1)`) in the payment center while
   keeping the endpoint on `vN` (`vN` remains `retiring`/`active`).
2. Sync the binding in Sub2 admin (applies live on the active slot without
   restart) or rotate `UNIFIED_PAYMENT_WEBHOOK_PUBLIC_KEYS_JSON` in manual mode.
3. Confirm every active slot and every rollback-candidate generation recognizes
   the new key before switching the central endpoint `signing_key_id` to
   `v(N+1)`, because older Sub2 binaries return HTTP `400` on unknown key IDs
   (which the payment center treats as permanent `DEAD`).
4. Older `sub2api-blue-green-release.sh` / `sub2api-unified-payment-config.sh`
   accept only a single `.v1` key. If rolling back to old scripts while the
   payment center still retains `v1`, restore only the
   `UNIFIED_PAYMENT_WEBHOOK_PUBLIC_KEYS_JSON` line to the single `v1` entry
   first; if the center signs exclusively with a newer key ID, roll forward
   rather than rolling back.
