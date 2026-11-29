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
- The example floors are **768 MiB before start / 400 MiB before switch**. They
  reserve 368 MiB for candidate startup and an initial 400 MiB host cushion;
  validate the difference with the target host's workload before use. Either
  sample falling below the floor, PSI `some avg10 >= 5%` or `full avg10 >= 1%`,
  or at least 128 combined swap pages/s refuses a switch. Residual swap
  occupancy alone is not a refusal. Missing/unreadable evidence fails closed.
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
