# Single-host memory pressure safeguards

The 2026-11-29 Beijing-time incident had host-wide swap pressure and no
container OOM. Sustained swapping was observed; the process or request that
first drove it was not established. PostgreSQL and Redis are on the data
node. Treat table retention and vacuuming as separate data operations.

## What changes

- The host-only `sub2api-memory-pressure.timer` logs a numeric sample to the
  journal every 30 seconds. It reads Linux `MemAvailable` and memory PSI,
  measures swap-in/out page deltas, and labels cgroup-v2 memory for Sub2API,
  its ingress proxies and known Sub2API sidecars. The 64 MiB systemd limit
  applies only to the sampler, not to the gateway or proxies. Container cgroup
  memory is not process RSS. Missing counters are not interpreted as zero.
  Warning-priority entries are journal
  signals, not a paging integration. There are no probes to upstream models,
  no credential reads, no new ports, and no restarts or limit adjustments.
- A root-owned `0640` `.sub2api-release-memory.json` in the app directory opts
  forward blue-green releases in. `before-start` is checked under the shared
  release maintenance lock, before starting an extra slot. `before-switch` is
  checked after the candidate is healthy and before the first live Caddy write
  or publication of a switch transaction. Failure leaves existing traffic on
  the old upstream; canonical cleanup owns the inactive candidate. Validation,
  stopped precreation and the audited emergency recovery paths remain usable.
- The example floors are **600 MiB before start / 400 MiB before switch**
  (and **256 MiB** anti-OOM floor via `advance-switch` once the candidate is
  already exposed and healthy in the canary pool so promotion can drain the
  old slot instead of trapping both slots in memory). They reserve 200 MiB for
  candidate startup (validated on production candidates at 44–120 MiB) and an
  initial 400 MiB host cushion; validate the difference with the target host's
  workload before use. Either sample falling below the stage floor, PSI
  `some avg10 >= 5%` or `full avg10 >= 1%`, `swap_out >= 128 pages/s`, or
  heavy `swap_in >= 512 pages/s` refuses a check (exit code `1`), which the
  release coordinator retries with bounded backoff while re-verifying target
  health and zero new 5xx errors. Residual swap occupancy or modest cold-page
  swap-in alone is not a refusal. Missing/unreadable evidence fails closed
  immediately (exit code `2`, never retried).
- No application quotas, single-request size, Go GC settings, background task
  ownership or live retry paths change. This prevents release overlap under
  known pressure, not every possible traffic-driven memory spike. Use future
  aligned request/Go metrics to size admission or GC changes rather than
  treating the example numbers as workload limits.

## Install without changing traffic

The app image is not the installer for host scripts or units. Use the
project-approved production SSH identity and an explicitly approved commit;
stage only this helper, service, timer, example policy and reviewed hook patch
in a root-owned scratch directory. Verify byte checksums against that commit.

1. Take the existing shared maintenance lock using
   `sub2api-maintenance-lock.sh`. Assert serving color/revision and absence of
   in-progress release transactions. Back up any replaced files with their
   modes and hashes. Compare the installed blue-green helper to the reviewed
   baseline. If the host has differences, **do not overwrite it**: apply only
   the reviewed hook hunks with no fuzzy matching, verify that the staged diff
   contains only those hunks, or stop.
2. Install the sampler script as root:root `0750` under the app's `scripts/`
   directory and its service and timer as root:root `0644` in the systemd unit
   directory. Verify units, reload the systemd unit definitions (not Caddy),
   enable only `sub2api-memory-pressure.timer`, and check the journal for fresh
   successful samples. Do not enable/reconfigure the app recovery timer.
3. Validate the staged blue-green helper with `bash -n` and the example policy
   via the staged script. Publish both using same-directory rename, publishing
   the policy last to opt in. Record the live helper and policy digests. Check
   both stages explicitly from the host. On a refusal, do not rerun the release
   with smaller thresholds just to force it through.

```bash
journalctl -u sub2api-memory-pressure.service --since '15 minutes ago' -o cat --no-pager
/usr/bin/python3 -I -B /opt/sub2api/scripts/sub2api-memory-pressure.py \
  check before-start /opt/sub2api/.sub2api-release-memory.json
```

Run a fresh headroom check before dispatch; image upload/load may occur before
the locked startup check. An existing old app slot does not protect an open
WebSocket from an ingress reload. Verify the serving Caddy JSON and a same-version
stream rehearsal separately; do not switch on active sessions if the serving
config would forcibly close them. App-only release skips the optional Caddy
template, **not** the normal upstream reload.

To roll back just this safeguard, hold the shared maintenance lock, remove
only the opt-in policy, restore the exact backed-up blue-green helper, then
disable/stop only the sampler timer if needed. This does not roll back the
app, transfer traffic or modify the data node.

## Opt-in protection for large buffered HTTP uploads

This is separate from the host sampler and release policy. The gateway
classifies by **request-body bytes**, not by token count, image format, or the
host's current free memory. The lane is local to each app container. Text or
media at or below the threshold do not join the lane; WebSocket upgrades and
frames do not join it. Existing SSE, upload-idle, WebSocket and retry
deadlines stay unchanged. The gateway does not rescale or re-encode images.
The separate content-derived sticky-key optimization hashes the same canonical
seed in parts instead of copying it into another large string; it preserves
the current and legacy hashes and leaves prompt-audit behavior intact.

These are **rehearsal settings, not a production recommendation**. The shipped
threshold is `0` (off). Both the per-route size caps and the existing shared
request-body byte budget remain independent and unchanged.

```yaml
gateway:
  large_request_body_threshold_bytes: 16777216 # strictly over 16 MiB joins the lane
  large_request_body_max_in_flight: 1
  large_request_body_max_waiters: 2
  large_request_body_wait_ms: 3000
```

- The first buffering read after API-key authentication admits a declared
  large body. Eligible clients can wait briefly **without a buffered request
  body in the app**. For chunked input or a body that only crosses the threshold
  during decode or normalization, attempt the lane without waiting in memory.
  Busy requests return `503` with `Retry-After: 10` and a protocol-appropriate
  error before forwarding or creating a billable task. A known wire-size
  violation still returns `413`, even when the lane is full.
- A slot is held while the handler or detached async work still owns its
  buffered body. A slow sender or long large-body stream can hold a slot beyond
  the queue wait. Ordinary requests continue independently of this lane,
  subject to the pre-existing byte budget and service limits. Use clean client
  backoff; the gateway does not resubmit busy requests on the client's behalf.
- One maximum-size request can still be expensive. Many requests below the
  threshold, persistent WS/SSE, and another container can also exhaust host
  headroom. Do not treat the lane as a process or host memory cap. Use a
  measured distribution of body sizes (lengths/counts only, no payloads),
  host `MemAvailable`, PSI, swapping, and app/proxy/sidecar cgroup memory to
  validate any enablement. Where access logs are available, aggregate numeric
  size fields without exporting headers, IPs, raw URLs, or payloads. Compare
  wire sizes separately from actual decoded sizes. Watch busy counts by route,
  text success rate, SSE terminal events, WS closures and first-byte latency.
  If representative peak replay still lacks the 400 MiB host cushion, keep the
  feature off pending a workload-specific limit or an instance resize; do not
  add a hard memory kill limit to the gateway as a substitute.
- Test each actual ingress before opting in. In the Caddy 2.11.4 rehearsal,
  some HTTP/1.1 uploaders without `Expect: 100-continue` could not receive the
  early `503` promptly through the existing proxy configuration. Caddy's
  `enable_full_duplex` improved this in the lab; it changes HTTP/1.1 handling
  at the listener and is **not** part of this app change. Some older clients
  do not interleave request writes and response reads. A separate Caddy change
  needs its own client checks and planned WS-safe rollout. App-only blue-green
  still normally reloads Caddy; this feature does not protect in-flight sockets
  from that reload.

Rollback for admission is to explicitly set
`GATEWAY_LARGE_REQUEST_BODY_THRESHOLD_BYTES=0` (or the equivalent gateway
config value, with no overriding env) in a guarded app rollout, and verify the
new active config. This does not change the body-size caps, DB, or Caddy.

### Offline rehearsal (2026-11-30)

Same candidate build with the threshold off and on, Linux arm64, 2 CPU and
1,906 MiB limit for the **app cgroup**, with swap disabled for that cgroup.
Caddy 2.11.4, fake upstream, Redis, and PostgreSQL were outside that cgroup
on a disposable network. This is not an AWS host capacity result. All rows
started with 12 text SSE requests and 6 WS sessions per wave. Each text
request completed; each WS turn completed and remained responsive to a ping
after 15 seconds of idle time. A gzip wire case only exercises HTTP decoding,
not image recompression.

| Additional load | Threshold | App cgroup peak | HTTP admission result |
| --- | ---: | ---: | --- |
| Four ~60 MiB decoded inline bodies (two gzipped on the wire) | Off | 1,038 MiB | All four forwarded |
| Same workload, three waves and one retry | 16 MiB | 648 MiB | One forwarded per wave, three busy; retry forwarded after release |
| One 128 MiB synthetic inline request at the configured size cap | 16 MiB | 903 MiB | Forwarded |
| Sixteen inline requests just below 16 MiB | 16 MiB | 1,300 MiB | All forwarded; this threshold has a coverage gap |
| Same sixteen requests | 8 MiB | 244 MiB | One forwarded, fifteen busy |
| Sixteen inline requests just below 8 MiB | 8 MiB | 596 MiB | All forwarded; below-threshold work still has a cumulative cost |

Counts at the fake upstream matched the number of accepted requests; no busy
request reached it. Direct Caddy and a local HAProxy TCP/PROXY-v2 relay both
rehearsed TLS HTTP/2: an early busy response did not close the original SSE or
block a small request on the same connection. With full duplex enabled on the
lab Caddy, slow HTTP/1.1 uploads through the TLS relay also received `503` with
`Retry-After` before finishing upload; known wire-cap violations returned
`413`. This does not cover a Caddy reload, upstream paid models, or every
production client. Rehearse 8 MiB if the observed customer request mix can
tolerate it; neither threshold is approved by this table alone.
