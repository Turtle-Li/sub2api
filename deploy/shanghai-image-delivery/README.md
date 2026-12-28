# Shanghai Image Studio delivery

This is a data-plane service, not an Image Studio origin. The authorized host
is the Shanghai 4C8G former image site, Registry `srv-image-124222154203`. Use
the already-pinned operator identity in the Registry and the former site's
`deploy/tencent-cloud-image-migration.md`. AWS remains the application and sole
task/billing authority. Do not use a different CVM or the game server. Do not
restart or reconfigure the colocated VSO, Daypass, database, tracking, or Nginx
services. The owner-approved video extension is limited to controlled CC
fetch-and-put. Hosting the video workspace or retaining source URLs is forbidden.

## Required rollout order for slot cancellation and video recovery

1. **Build, deploy and verify Shanghai `image-delivery` first.** On the approved
   private control path verify peer rejection, the legacy DELETE and a cancel of
   a fresh absent test slot (204). Check a disposable test checkpoint with a
   stale digest (412), then the correct digest (204). Do not probe customer slots.
2. **Only then blue/green Tokyo Core and release Worker in sync.** Use the same
   approved main revision and the forward migration
   `fork_202612281430_shanghai_slot_cleanup_and_archive_attempt_key.sql`.
   Gateway owns the cleanup loop. Check pending counts, retry age, acknowledgements
   and a lost video receipt before draining the previous generation.

For rollback stop new admissions, preserve the database additions, spool and
pending intents, and drain in-flight writes. Keep the compatible Shanghai binary
until every Core using cancel has drained. A 404 or 405 from an older relay
leaves the task pending with an upgrade warning. Never infer deletion from it.

## Runtime boundary

- Independent service `sub2api-image-delivery.service`, binary at
  `/opt/sub2api-image-delivery/image-delivery`, mode-0600 deployment config at
  `/etc/sub2api-image-delivery.conf`, private state under systemd
  `StateDirectory=sub2api-image-delivery`. No long-lived object-store, Mini,
  application, or database credentials are installed. New uploads record only
  the hash of a short-lived one-slot token. AWS signs exact COS object URLs
  using its existing Vault-backed credentials. Signed URLs stay in memory
  during the write and are never retained or logged.
- Port `18486` binds only to the CVM's existing Tailnet IPv4 address and
  accepts only the AWS peer's actual source IP. No ACL or public ingress
  change is required for a control-only smoke. For Mini, an optional
  separate, private Tailscale HTTPS Serve listener can proxy port `18488`
  to loopback `18487` only. Do not configure Funnel or attach this service to
  a public origin. Check the Mini's existing authorized route before enabling.
- Private spool is bounded to 48 MiB per image, 2 GiB total in flight, and
  4,096 slots. Incoming images must have a supported MIME and bounded
  dimensions. The Mini direct grant binds the exact slot and expected
  dimensions. The Mini direct-upload source contract is pinned at private
  Registry revision `aaaee866b147598026fb5fc6351d3e1857b5c9c9`, under
  `deploy/office-mini-upscale-api`. Do not infer the deployed version from this
  reference: verify the running gateway's source checksum and capabilities.
  Only a staged result and a
  verified exact COS object count as delivered. The Mini keeps the existing
  upload fields and never receives broad COS credentials.
- Temp bytes are synced and renamed before acknowledging receipt. A failed
  COS operation leaves the same local image for retry. Before a COS PUT the
  node checks the exact target with signed HEAD. Matching size, MIME and
  SHA-256 metadata reconciles a lost acknowledgement without another PUT.
  Mismatched objects are not overwritten. The COS request is synchronous with
  a 30-second outbound budget; there is no detached upload or retry queue on
  the node, and AWS must hold its existing indexing write permit while issuing
  a publish. Pending bytes must not be manually deleted or recycled on timeout.

## Image slot cancellation and local recovery

Only the AWS peer on the control listener can POST `/v1/slots/{id}/cancel`.
The original DELETE contract remains in force for ACK and old clients. Tokyo
records a durable intent before PUT. Use `fallback_cos_verified` only after
a successful fallback or confirmed object, `direct_batch_aborted` on a stopped
wave, `stage_failed` for a failed stage and `stale_cleanup` for abandoned work.
The request may include `expected_sha256`, `expected_bytes` and a freshly
signed `head_url`. Do not log or persist the URL.

- Missing or published slots return 204. A checkpoint-backed image requires
  a matching digest and any supplied positive byte count. A Mini or cloud
  image also requires a scoped HEAD proving matching length, MIME and SHA-256.
- Live empty tickets and busy shards return 423. A failed, expired or claimed
  empty ticket may be cancelled. Missing or mismatched proof returns 409,
  stale digests 412 and storage failures 503. The latter include HEAD transport
  errors, timeouts, throttling and 5xx responses. Refresh CAS once on 412.
  Only 204 retires the intent.
- The image sweeper takes the slot writer lock. Empty slots marked
  `cloud_claimed` or `mini_failed` are retained until the directory has been
  idle for over 30 minutes, even if the original ticket already expired.
  Other empty slots require over 10 minutes since ticket expiry or, without
  a ticket, over 10 minutes since the directory was last modified.
  Published slots expire after 24 hours and abandoned `image.writing` files
  after 30 minutes.
  Unpublished images are retained. Investigate stale Mini/cloud warnings
  against the Tokyo ledger before any manual recovery.
- A busy batch lock or invalid slot defers cleanup by one minute and releases
  the SQL lease. For an object already in COS, Tokyo only records cleanup
  when the job qualifies for Shanghai delivery. A failed ledger write there
  raises a warning and leaves the existing delivery intact.

## Private object PUT (Tokyo to Shanghai)

`/v1/objects/{id}` accepts up to 300,000,000 bytes per object. The outbound
COS PUT budget stays at 90 seconds through 100,000,000 bytes, then grows
linearly to 180 seconds. The relay streams to disk under the existing 2 GiB
spool and 4,096-slot limits; the 48 MiB image path and systemd MemoryMax=256M
are unchanged. Upgrade the relay before enabling large Tokyo uploads. Older
relays may reject large objects; the Core retains its existing fallback.
This does not widen public ingress, enable global acceleration or turn on fetch.

## CC video fetch-and-put (independent, default off)

Only the configured AWS Tailnet peer on the control listener may call these
routes. Never expose them via Mini ingress. Enable the routes in the local
mode-0600 config with `IMAGE_DELIVERY_FETCH_ENABLED=true` (recommended) and
leave `IMAGE_DELIVERY_FETCH_ALLOWED_HOSTS=` empty so changing upstream video
CDNs do not fall back to slow cross-border transfers. Security is enforced
without a static CDN allowlist by:

- Tailnet peer pinning (`IMAGE_DELIVERY_AWS_TAILNET_IP` only, never Mini ingress);
- HTTPS port 443 only with valid FQDN (no raw IP, userinfo, or internal/reserved
  suffixes such as `.internal`, `.local`, `.localhost`, `.ts.net`, `.arpa`);
- Per-hop public-only DNS verification (rejecting private, loopback, link-local,
  CGNAT/Tailnet, reserved, documentation, and NAT64 IP ranges) with pinned-IP
  dialing and at most three redirects;
- Video container magic-byte sniffing (`video/mp4`, `video/quicktime`,
  `video/webm`), 300 MB per-file cap, 3 concurrent fetches, and 1 GiB spool cap.

`IMAGE_DELIVERY_FETCH_ALLOWED_HOSTS` remains an optional extra host restriction
for backward compatibility (comma-separated exact DNS names or leading-dot
subdomains; invalid entries fail startup). Setting
`IMAGE_DELIVERY_FETCH_ENABLED=false` explicitly disables the routes (404) even
if a host list is present. The controller cannot change these settings.

1. `POST /v1/fetch-objects/{id}` receives `source_url` and `max_bytes` only.
   SHA-256 of the exact COS key identifies the slot. Each HTTPS hop (443,
   at most three redirects) requires a non-internal FQDN (and optional host
   restriction when configured) plus all-public DNS answers;
   a separate proxy-free transport dials a checked IP. Only a complete HTTP 200
   video is streamed to `fetch/<id>` and synced. No signed URL is persisted.
   Budget: 240 s total, 45 s idle, 300,000,000 bytes per file, three concurrent
   fetches, 1 GiB video and 2 GiB combined spool. Keep `MemoryMax=256M`.
2. Only after the receipt does AWS issue 180 s PUT and HEAD signatures for
   the same private object key under the configured prefix. `POST /v1/fetch-objects/{id}/publish` accepts `put_url` and `head_url`.
   HEAD reconciles an existing object; only a 404 permits a single no-overwrite
   PUT with Content-MD5 and SHA-256 metadata. HEAD must match size, type and
   digest, including after a lost acknowledgement. Publishing is bounded to 180 s.
3. AWS verifies private reads and keeps sole responsibility for receipt and
   settlement. `DELETE /v1/fetch-objects/{id}` is idempotent. A minute timer
   removes idle video directories after 30 minutes, never image slots.

CC and direct digital-human video transfers bind an attempt key under the
job lease before fetching. A retry uses only that job's scoped key. HEAD 200
must have 12–300,000,000 bytes, a supported video type, 64 lowercase hex
digits in `x-cos-meta-sub2-sha256` or `x-amz-meta-sub2-sha256`, and matching
container bytes in the first 512 bytes. Reuse a missing key with conditional
create, rotate inconsistent objects without deleting them, and retry transient
errors on the same key. ACK follows the durable receipt.

AWS `/etc/sub2api-autodeploy.env` uses the existing
`BATCH_IMAGE_SHANGHAI_DELIVERY_URL=http://<verified-Shanghai-Tailnet-IPv4>:18486`.
Start with `BATCH_IMAGE_SHANGHAI_VIDEO_FETCH_ENABLED=false` and
`BATCH_IMAGE_SHANGHAI_VIDEO_FETCH_CANARY_USER_ID=0`. For a canary use false
and one approved positive ID; for all users use true and 0. These are not
the image admission flags. Before enabling, verify the blue/green release
allowlist, validation and container forwarding include both new names; editing
the env file alone is insufficient. Keep existing Mini/Aliyun and COS prerequisites.
After approval, check the canary's private read, single settlement, notification
delivery and spool cleanup without logging URLs. Roll back to false/0 first,
drain in-flight requests, then clear the local allowlist. Do not delete pending
objects or change image admission. See `docs/features/CC_VIDEO_DELIVERY.md`.

## Image admission contract

- The Shanghai lane is for a session-wallet job with one image, exact Image
  2.6 Flare or Sunburst, and 2K. Admission is off by default. An approved
  single-user smoke or the all-users switch selects only jobs of this shape.
  The persisted output marker pins the route before Mini or COS work. Indexing
  then does not require the original account or a merged base64 JSONL object.
  This lane does not apply to API-key jobs, Gemini/Vertex, other
  tiers/providers, or video.
- Normally Mini uploads directly to Shanghai over the isolated Tailnet HTTPS
  listener. Shanghai writes the original to COS and creates the standard
  480-edge JPEG from the local spool. AWS persists only the small preview via
  its existing thumbnail fence. Preview failure does not block delivery of a
  verified original; the existing bounded backfill can still repair it.
- The compatible Mini companion is the **not yet deployed** Registry revision
  `0169abe976f3251e6ff9f3ac7c66fa3dd4ae2390` (`deploy/office-mini-upscale-api`).
  It adds `direct_upload_recovery` to `/health` and permits authenticated GET of
  the same job's pixels after a failed direct upload. Only this Mini recovery
  path pulls those pixels back through AWS, checkpointing them before staging
  to Shanghai. Already-2K sources and completed Aliyun bytes also use the final
  checkpoint.
- Local queue overflow, a Mini outage (including a 401/403 on the health GET
  before any submission), explicit submit rejection (429 or the pinned Mini's
  native 401 `missing bearer token` / `invalid bearer token`), or a recorded
  failed Mini job with no output can trigger Aliyun. In the pinned companion
  `0169abe976f3251e6ff9f3ac7c66fa3dd4ae2390`, `upscale_api/app.py` authenticates
  before creating the job (`tests/test_app.py` covers failed authentication).
  A generic submit challenge, 403, redirect, lost receipt or authentication
  failure while polling an accepted job is not proof of rejection. Do not
  follow submit redirects. Keep the shared limiter and persist the one-shot claim immediately
  before the paid request. A failed direct upload with output, ticket expiry,
  missing Mini job status, or an ambiguous paid response does not authorize
  new work. Keep any recoverable result with retries and Feishu alerts. If a
  receipt is missing, reconcile the actual outcome before an operator acts.
- After exact COS verification and item indexing, the existing wallet ledger
  settles once. Access remains 360h from settlement. Only then does the active
  worker acknowledge and remove the Shanghai slot. The DB marker stays pending
  until the idempotent ACK and its DB confirmation both succeed. Monitor
  spool age, occupancy, retries, and the Mini/Aliyun queues. Global user
  admission does not widen the job shape or raise those limits.

## Install and validate without customer traffic

1. Verify the active AWS identity and the CVM/registry assignment read-only.
   Verify that ports `18486`, `18487`, `18488` and the three dedicated paths
   above are unclaimed. Record current service health and disk space. Make no
   changes outside this service.
2. From the reviewed checkout, run `go test -race ./internal/pkg/shanghaidelivery`
   under `backend`, then build `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build
   -trimpath -o <local-temp>/image-delivery ./cmd/image-delivery`. Compare the
   local/remote SHA-256 before installing. Install the binary and service unit
   root-owned, then validate the unit with `systemd-analyze verify`.
3. Configure these non-secret values in the dedicated service's mode-0600 file:

   ```text
   IMAGE_DELIVERY_LOCAL_TAILNET_IP=<verified CVM peer>
   IMAGE_DELIVERY_AWS_TAILNET_IP=<verified AWS peer>
   IMAGE_DELIVERY_COS_HOST=<current private bucket virtual-host name>
   IMAGE_DELIVERY_COS_PREFIX=<current prefix without leading or trailing slash>
   IMAGE_DELIVERY_INGRESS_URL=
   IMAGE_DELIVERY_FETCH_ENABLED=false
   IMAGE_DELIVERY_FETCH_ALLOWED_HOSTS=
   ```

4. Start the service without enabling it on boot. Confirm the isolated
   listener, AWS `/health` returns `204`, other peers cannot use the controller,
   and neither the application nor the old site's listeners are altered. Send
   only a synthetic image with a random QA ID under the allowed COS prefix.
   Use the existing Vault agent to issue the short-lived exact PUT and HEAD;
   do not display the URLs or broadly copy credentials. Restart the dedicated
   service before publish, re-read the receipt, publish, and repeat publish
   on the same key. Compare an end-to-end checksum and remove only the scoped
   smoke object and acknowledged local slot after verification.
5. Before production routing, also verify Mini private HTTPS and result
   recovery, exact AWS build/config, gallery output and one idempotent wallet
   settlement. Verify app retention remains 360h and obtain the existing
   AWS blue-green gates. A listening service or a successful COS test by itself
   does not enable Image Studio on AWS.
6. Install the compatible Mini and Shanghai builds before enabling the
   application flag. Keep `BATCH_IMAGE_SHANGHAI_DELIVERY_URL` unset by default.
   Require `ready-aliyun-auto` from the approved memory-only fallback profile
   before setting the controller URL; the legacy Mini/COS agent alone is not
   enough. For the separate AWS host credential, use the documented
   [Aliyun profile](../../docs/operations/IMAGE_UPSCALE_ALIYUN_FALLBACK.md#aws-host-owned-credential-profile).
   Pass the URL, user ID, and all-users switch together through the root-owned
   release environment. The blue-green helper validates the complete private
   profile and checks that the activated container has those exact values.
   For a single test, set the URL to the verified Tailnet control origin and
   `BATCH_IMAGE_SHANGHAI_DELIVERY_CANARY_USER_ID` to the approved user. After
   the live check passes, set the user ID to `0` and set
   `BATCH_IMAGE_SHANGHAI_DELIVERY_ALL_USERS=true` in one config change, then
   activate it through the guarded blue-green release. These two admission
   modes are mutually exclusive. To stop new admission, set the ID to `0` and
   all-users to `false` while retaining the URL. Reconcile the pinned jobs and
   ACKs before removing the URL, changing the prefix, or activating an
   incompatible rollback image.

### Historical control-only smoke — 2026-11-21 Pacific time

The dedicated systemd unit was running in control-only mode, not enabled at
boot, and no app traffic was routed to it. A synthetic 5,153,193-byte image
staged from AWS in 0.846 s. The service restart preserved the exact digest
and byte count. The first publish including HEAD verification completed in
0.616 s; repeating the publish against the already confirmed object took
0.195 s. The exact-object AWS HEAD matched the checksum metadata and length
without reading the image. The QA object and staged file were cleaned up.

The AWS host had six successful direct Tailnet pings (80–82 ms) and six
successful private health requests (162–244 ms); the active app container
also reached health. The CVM resolved the COS endpoint to a non-public
address. These samples establish functional connectivity, not a long-term
SLA or comparison to a dedicated public HTTPS ingress. Watch the actual
Tailnet path (direct vs. relay), timeouts, pending spool age and throughput
before production routing. Mini ingress and application cutover are not
enabled by this test.

Local application and PostgreSQL checks cover the same Mini job after failed
direct upload, a lost COS PUT acknowledgement across worker restart, rejection
and one-shot cloud admission, one wallet capture, and ACK after durable
settlement. These tests do not exercise a live paid upstream or Feishu webhook.

The current private route is not proof that the public or private option will
always be more stable. Compare the same payloads, errors, and tail latencies
before changing the cross-region control path. Keep the same-region COS leg
internal unless measurements justify a change there too.

### Production cutover — 2026-11-21 UTC

- The Shanghai worker and dedicated private HTTPS ingress are enabled. The
  Mini gateway reports `direct_upload_recovery=true`. The separate Aliyun
  host credential agent passed restart and mounted-socket readiness. Its
  real SDK smoke upscaled a synthetic 512×512 source to 1024×1024. Mini
  failure-to-Aliyun routing is covered by integration tests; no production
  Mini outage was induced.
- GitHub Actions `44941485173` activated revision `21dc2cbed5a38e2a1ae91f16f2ee750d8b02f7f2`
  for the owner-only smoke. The separate optional Caddy template upload was
  rejected; the already-active application release was verified independently
  against the host, startup, and live Caddy configuration.
- A fresh session-authenticated Image 2.6 Sunburst **single 2K** job was
  submitted in the workbench. The job had `api_key_id=0`, one item, and no
  user grant to the routing/price group. Its 3072×2048 COS original and preview
  opened in the gallery; the Shanghai ACK was recorded after the only wallet
  capture (0.20 credits). The retention deadline was exactly 360 hours after
  settlement. That was not the standalone Aliyun credential probe.
- `shanghai-all-20261121T195011Z-21dc2cbe` reused that verified image through
  the AWS server release wrapper. The Caddy-active `sub2api-blue` was healthy,
  with the controller reachable and Aliyun fallback enabled. Its running
  environment had `BATCH_IMAGE_SHANGHAI_DELIVERY_CANARY_USER_ID=0` and
  `BATCH_IMAGE_SHANGHAI_DELIVERY_ALL_USERS=true`. Only the user restriction
  was removed: sign-in and sufficient wallet balance still apply, and the
  Shanghai lane remains scoped to the wallet's single Image 2.6 Flare and
  Sunburst 2K outputs. No live generation was replayed for cutover.

## Stop or recover

For a control-only smoke with no application jobs pinned to Shanghai, only
stop `sub2api-image-delivery.service` and remove its exact private Serve
listener, if installed. Do not reset Tailnet Serve or Funnel globally. Retain
private state. For an active production lane, first stop new admissions while
keeping the URL and agents available, then reconcile staged outputs and ACKs
before disabling services or promoting an incompatible AWS application. An
ambiguous remote result is not authorization to rerun generation or remove a
slot.
