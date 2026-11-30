# Connection-safe blue/green release and emergency cutover

## Scope and default

Caddy continues to own TLS, public ingress, routing, request limits and
forwarded client headers. A same-host private HAProxy HTTP hop only selects
`sub2api-blue` or `sub2api-green`. This is the same separation as a weighted
NGINX upstream, not another public origin. It does not update DNS, the GCP
Taiwan transport relay, PostgreSQL/Redis, or application body-admission
settings. Do not install a second permanent application instance.

- **Normal release — no flag:** candidate receives 5% → 25% → 50% → 100%
  of **new HTTP requests and new WS handshakes**, not a percentage of
  existing connections or individual users. Even consecutive HTTP requests
  on one keep-alive may choose different slots. An already-started HTTP
  request, SSE stream or WS remains with its assigned slot. Normal promotion
  does not reload Caddy or HAProxy, restart the source, move a live socket, or
  retry requests across versions.
- HAProxy health/counter checks and pinned origin smoke gate the stages. Each
  partial share has three checks over 15 seconds; these are a minimum pause,
  not a claim that sparse traffic exercised every route. Capture the stage,
  /health, counters and host headroom. A failed check halts progression;
  the **last converged share can still receive requests** until guarded
  recovery. Do not leave a failed canary unresolved. An unexposed candidate
  refused by the first switch memory gate is discarded when its identity and
  non-exposure are proven, rather than occupying RAM indefinitely.
- A single application background owner is fenced independently of traffic.
  The candidate is standby while sharing traffic; transfer ownership only
  after a verified 100% switch. The two versions must be compatible while
  sharing schema, billing state and background jobs. Normal retirement waits
  for both HAProxy sessions/queue and the old app's established TCP count to reach zero;
  recheck under the lock against its exact container ID before stopping it.
  A drain timer expiring is not permission to kill sessions. The next
  release waits for a usable inactive slot.

The listener is only on the existing private Docker app network, with no
published ports or management TCP listener. The root-only Unix socket
applies the runtime map; the durable map survives proxy restart. Health
failure is not implicit failover to a historical slot. Keep the proxy cap
and idle timeouts visible: 1,024 concurrent connections, 2 h HTTP I/O
inactivity and 24 h tunnel inactivity in the checked-in config. Application,
client and upstream deadlines still apply. Compare the limits and actual
proxy memory with observed peak production traffic before attachment.

## First installation and rollback of the proxy wiring

This is a separate, low-traffic maintenance change. **The first Caddy reload
can interrupt existing WebSocket connections.** The old config determines
what happens to its sockets on unload. Attachment changes only the upstream
dial; it does not add a stream close delay. Do not combine it with a new app
image, a body admission setting, or edge/template redesign. Ordinary Git
pushes, CI, and building the app image do not install the host helpers or
attach Caddy.
Until attachment and smoke pass, the legacy direct path is not a slow-switch
fallback for a routine release; keep it on hold unless an operator has
separately approved the expected interruption.

**Independent rollback gate:** A successful SSH check from the deploying
session does not establish recovery. For first attachment, the root systemd
service below owns the complete receiver transaction and its original
snapshot. It has no interactive input, agent or SSH dependency. Verify this
control path and `ExecStopPost` in a disposable environment before use. A
separate operator/control path must also be able to read the host journal and
recover if the host-local path itself fails. If either is not ready, hold.

1. Follow [the production runbook](README.md), the AWS host record and the
   shared maintenance lock. Confirm the exact healthy serving color/OCI SHA,
   local pinned origin, no transaction in progress, no unexpected draining
   instance, single ownership, external runtime, real-request probe settings,
   and headroom gate. Inspect live/staged source IP/trusted-proxy handling,
   HTTP/WS limits, both API hosts, www, TLS and host-managed routes. Do not
   broaden trusted proxies to work around an IP regression. Stop if the
   live app/network/config contract is not the reviewed one.
2. From an approved, hash-verified release of **host helpers**, cap the scope
   to the files in this change and their actual installation paths. Under
   the existing maintenance lock, back up installed helpers, config and
   Caddy host/startup bytes, modes and digests. For any live helper drift
   (including Feishu and Vault mounts), compare and reconcile the exact
   differences; never overwrite a host-customized helper blindly. The
   canonical installer provisions the helper files; do not replace the
   live env or re-enable timers as a side effect of installing files. Install
   the router controller/libraries beside the release, Caddy, node-state and
   drain callers, and the guard's copy beside the runtime guard. Executables
   are `root:root` `0750`. Include the updated image route verifier and
   [host memory sampler/policy](MEMORY_PRESSURE_RUNBOOK.md).
3. Stage the reviewed `release-router/{compose.yml,haproxy.cfg}` as root.
   The host directory `/etc/sub2api-release-router` and `admin/` must be
   `root:root` `0700`; use the repository config at
   `/etc/sub2api-release-router/haproxy.cfg`. With the shared lock on FD 8,
   run the installed `sub2api-release-router.py init <current-direct-slot>`
   to create `route.map` (`0600`). Do not reinitialize an existing map or
   hand-edit it. Select an approved Linux/amd64 HAProxy 3.0 image by digest
   in `SUB2API_RELEASE_ROUTER_IMAGE`. Validate the config with that image
   (`haproxy -c`), the exact external app network, one private service named
   `sub2api-release-proxy`, no host port, and no Docker socket or application
   secret mounts. Start only this separate Compose project under the lock
   after `before-start` passes. Verify socket ownership/mode, both sides of
   the map, match HAProxy's selected address to the current app container's
   private IP, and check health from the Caddy namespace while Caddy is
   still direct. Sample the additional proxy memory. If any check fails,
   leave Caddy direct.
4. Release the outer lock before submitting the receiver — it acquires the
   same lock itself. Keep the **exact current** Caddyfile in a root-owned
   `0700` directory as a `0600` regular file; its absolute path must contain
   only simple path characters (no whitespace, `%`, `$` or shell syntax).
   Pin the **running** app's SHA and the snapshot digest, not the new app
   candidate's SHA. The receiver changes only the app dial. It retains other
   routes, verifies the 128 MiB ingress contract and the host/startup/Admin
   API views, and rechecks RAM immediately before mutating Caddy.

```bash
# From the documented root operator context. Never add --pty, --pipe,
# --scope or --user. $caddy_snapshot and $active_sha were verified in step 4.
receiver=/opt/sub2api/scripts/sub2api-caddy-config-release.sh
digest="sha256:$(sha256sum -- "$caddy_snapshot" | awk '{print $1}')"
unit="sub2api-edge-attach-$(tr -d '-' </proc/sys/kernel/random/uuid).service"
systemd-run --unit="$unit" --property=Type=exec \
  --property="StandardInput=file:$caddy_snapshot" \
  --property="ExecStopPost=$receiver --recover-router-attachment $active_sha $digest" \
  --property=RuntimeMaxSec=120s --property=TimeoutStopSec=45s \
  --setenv="SUB2API_EDGE_ATTACHMENT_UNIT=$unit" \
  "$receiver" --attach-release-router "$active_sha" "$digest"
# Optional follow only; dropping this terminal does not stop the service.
journalctl -u "$unit" --no-pager
```

The origin guard requires HTTPS `/health` 200 with the expected JSON and an
authenticated HTTP/1.1 `/v1/responses` upgrade (101 with a valid WebSocket
accept header) on the pinned origin. It uses only the existing protected
release-probe key. No model turn, customer stream or paid POST is replayed.
The same probes must pass on the direct route before any write. The receiver
then probes immediately after reload and every two seconds for at least 60
seconds. An isolated failed sample is retried once after one second; two
failures restore the exact original direct config without asking the failed
router for health or direction. The same systemd invocation's `ExecStopPost`
can recover an interrupted transaction by checking the locked journal,
exact source/container, host inode and allowed config snapshots. It does not
touch a transaction it does not own or clear the evidence of a rollback.

Wait for `CADDY_CONFIG_RELEASED` from this invocation and verify the public
API host, alias and www from outside the origin. A successful pinned-origin
check is not proof of CDN/transport, upstream model response, or recovery
from a dead AWS host. Begin these external checks during the observation
window. If they uncover an attachment regression while this exact unit is
still observing, stop **that** unit through the verified direct/Tailnet
operator path and look for `CADDY_ATTACHMENT_DIRECT_VERIFIED` in its journal.
If success has already committed, use the guarded detach procedure below;
stopping a completed unit is not a rollback. Automatic direct rollback covers
only the first attachment window with the original app still serving
exclusively; do not keep a stale watchdog that could later overwrite an app
rollout or newer config. After an undo, confirm HTTP/WS and use the normal rollback
acknowledgement procedure before attempting another change.

To return Caddy to direct mode, use the same receiver with
`--detach-release-router`, a fresh exact Caddyfile snapshot/digest and the
current selected app's OCI SHA. Detach uses the **currently committed slot**,
not whichever color initially served; it also reloads Caddy. A stopped
proxy can use this path if the exclusive durable direction and that same
slot's Docker health, accepting state, and background ownership are verified
and no intent is pending. Ambiguity, a live split or a pending intent blocks
detachment. Confirm direct routing/readbacks before disabling the private
proxy or restoring any old helpers. Restore backed-up proxy wiring only in
lock order and never restore an old app dial from memory. If the Caddy
receiver leaves a failed transaction, keep the evidence and follow the
[receiver rollback/acknowledgement procedure](README.md); don't remove the
transaction or edit the live Caddyfile to bypass it.

## When emergency cutover is appropriate

Within the authorized release/incident scope, use the one-shot flag only for
an owner-requested emergency or a verified **active, material incident** (e.g. wrong billing,
data integrity or credential exposure, or broad unavailability from a
clearly identified defective version) and preserving that slot's existing
connections would continue the harm. An alarm alone, occasional 5xx, routine
bug/feature/optimization, failed canary, uncertain cause, or a failed memory
gate is **not** such evidence. If evidence or target compatibility is unclear,
do not use the flag; contain the affected operation and escalate. Record the
incident ID, observed symptoms, affected revision/scope, why waiting is worse,
target attestation (including schema/billing compatibility), expected customer
impact and operator decision before issuing it. Keep requests/keys out of logs.

```bash
# Only on the authorized host, for an already verified prebuilt release image.
# Load the existing protected /etc/sub2api-autodeploy.env into this root
# process using the ordinary release environment; never print its contents.
# $incident_id is a recorded incident identifier such as INC-20261130-01.
/opt/sub2api/scripts/sub2api-server-release.sh \
  --force-cutover "$incident_id" --prebuilt "$verified_release_image" "$approved_sha" \
  "$reviewed_version" "$origin_health_url" "$run_id"

# Or feed an approved CI archive through the existing digest-bound receiver.
/opt/sub2api/scripts/sub2api-github-image-release.sh \
  --force-cutover "$incident_id" "$approved_sha" "$reviewed_version" "$archive_digest" < "$archive"

# If precisely that reviewed target is already prepared in a pending release:
/opt/sub2api/scripts/sub2api-server-release.sh \
  --force-cutover "$incident_id" --recover-release-router finish "$approved_sha"
```

The flag is not persisted as a release default and is not exposed through the
restricted GitHub SSH command. The incident is saved in the active recovery
intent and named in the release log. Escalating or finishing an interrupted
emergency cutover requires the complete, reviewed SHA; once recorded, the
incident ID must match as well. Plain `finish` never disconnects emergency
sessions. The exact image, readiness, origin, maintenance lock and memory
gates still apply. Force skips the holds and
routes **all new requests/handshakes** to the target. Only after exclusive
routing, local origin health and background ownership are verified does it
actively close the source's sessions, disable its Docker restart and stop it.
Interrupted WS/SSE clients may have to reconnect; never replay a paid POST or
infer that a disconnected operation did not complete. Force cannot create a
healthy target instantly, cannot overwrite the last drain under load, and
cannot fix a shared DB, Caddy, proxy or whole-host failure. If both slots are
occupied and the existing intent is not for the reviewed fix, resolve the
pending transaction or free a verified unused slot first; do not overwrite it
or select an incompatible old image to save time. No automatic historical
fallback: after router attachment the runtime guard only repairs the selected
slot in place, and refuses to take over a pending router transaction.

## Recovery and lightweight checkout

Run operator recovery in the same protected production environment as the
coordinator, with the canonical local-origin health URL/resolve and reviewed
image source. Check `/var/log/sub2api-release/`, the router `status`/`intent`,
node state and container versions before choosing a direction. Use no raw
Runtime API `set map`, `docker rm`, `docker stop`, or Caddy reload to get past a
gate. Do not lower memory thresholds merely to get a promotion through.

The first-attachment watchdog is not an application rollback controller.
Do not increase live app weights if automatic rollback is a requirement
and you have not separately rehearsed the authorized `abort` path from an
independent control point, including the in-flight and refund gates. A
candidate failure currently pauses with its intent retained; it does not
guarantee instant backshift. Do not apply a stale Caddy snapshot to bypass
these protections.

- `--recover-release-router finish` revalidates the retained target, reconciles
  a split disk/runtime write, and continues or finishes ownership/drain. If a
  canary failed, inspect and address that failure first. Once the incident
  target might have received traffic, never abort to the excluded source:
  use the explicit force recovery command above for the same verified target,
  or coordinate a separate, compatible forward fix with the incident owner.
  A failure after the map changes is not proof that the new slot did not
  serve requests.
- `--recover-release-router abort` discards a never-exposed candidate only
  after checking the serving direction, identity and zero candidate sessions.
  Before an exposed **normal** release commits ownership, it can return new
  traffic to the verified original through the existing in-flight/refund
  readiness gate. The readiness check may temporarily reject new gateway
  work; it does not forcibly terminate existing streams. If the gate refuses,
  do not bypass it. After ownership commit, `finish` completes cleanup; a
  different direction is a new reviewed release, not an automatic abort.
- `--recover-release-router drain` relaunches a lost monitor after proxy or
  host restart only when the route and ownership are exclusive and no release
  intent is pending. It never shuts down a live session. No-op if the retired
  slot is stopped. Check the named systemd monitor and container ID in logs.

Before and after a planned activation: sample host MemAvailable, PSI and
swap **activity**, both app cgroups and proxy memory. Run a short bounded
smoke for API and www, pinned-origin health, authenticated model listing and
the configured single test request. Confirm no edge/config change on an
app-only release; verify that new HTTP/WS reaches only the committed revision,
one existing controlled WS and one SSE survive each normal stage, and API
source-IP/ACLs and responses still behave as intended. Use at most a few
test connections, no paid image generation or pressure tests. For a force
incident, verify only source sessions were terminated, the source restarts
are disabled, and confirm after a sampled interval that new errors, leases
and billing symptoms have subsided. Report what was observed and any test not
run. If dual-load headroom is repeatedly insufficient, defer the rollout;
increase headroom on the existing node rather than bypassing the gate.

## Reference and offline verification

- HAProxy 3.0.30 release (`47d806b`) HTTP routing contract: upstream
  `doc/configuration.txt` (`map_str_int`, `rand`, `timeout tunnel`, keep-alive)
  and `doc/management.txt` (`show stat`, `set map`, `shutdown sessions server`).
  Caddy v2.11.4 uses upstream `modules/caddyhttp/reverseproxy/streaming.go` for
  WS upgrade/config unload. We use those interfaces, not copied source.
  Preserve upstream licenses in their distributions (HAProxy GPLv2, Caddy
  Apache-2.0). The pinned GCP HAProxy TCP transport config is intentionally
  separate and unchanged.
- `bash deploy/tests/router-release-lifecycle-test.sh` covers timing/gating,
  memory, candidate identity/health, canary refusal, refund-blocked backshift,
  emergency ordering and interrupted ownership/drain launch. The disposable
  `python3 deploy/tests/rehearse_release_router.py` exercises real Caddy and
  HAProxy with local fake backends; it does not test AWS capacity or authorize
  production activation. Use reviewed images for any additional rehearsal.
- `deploy/tests/rehearse_origin_guard.py` verifies the real HTTPS/WS probes
  through Caddy and a running proxy that returns synthetic failures. Before
  live attachment, also rehearse the exact receiver in a disposable systemd
  environment with real Caddy and HAProxy. Exit the launcher, fail HTTP and
  WS separately, then kill the receiver after the reload in another run.
  Require the original host/startup bytes, working HTTP/WS and the journal's
  rollback marker without relying on a second reload command from the launcher.
