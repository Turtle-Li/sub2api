# `sub2-ext` Phase 1a templates

These templates do not alter the Tokyo Caddy configuration or publish TCP 8079.
They are not deployment authorization. The existing Core release procedure in
[`../README.md`](../README.md) still applies.

## Local smoke check

From this directory, `docker compose -f docker-compose.local.yml up --build`
builds both services and starts two separate PostgreSQL instances and Redis.
Core is on loopback port 18080, extension on loopback port 18090 (overridable).
The named fixture credentials in the local manifest must never be used outside
this disposable stack. For the automated race/real-DB gate, from the repository
root run `services/sub2-ext/integration_test/run-local.sh`. It builds both
processes, starts loopback-only PostgreSQL/Redis containers, injects failures at
one local HTTP hop, saves evidence in `output/phase1a/logs/`, then removes the
fixture containers. It does not use production images, configuration or secrets.

## Private cross-site topology

- Silicon Valley: bind the published extension port only to the approved
  `SV_TUNNEL_IP`. Do not publish the PostgreSQL port or route `/metrics` through
  any public ingress. Use the approved application image digest. The credential
  directory must be mounted **as a directory**, readable by container UID 10001;
  atomically rename replacement files inside it. Inject the dedicated DB DSN and
  DB password file through approved local secret handling; do not commit them.
- Tokyo: give the separate HAProxy container an approved unused
  `BRIDGE_STATIC_IP` inside the pre-existing `sub2api-candidate-network` and
  bind only `TOKYO_TUNNEL_IP:18079`. HAProxy forwards TCP to the existing internal
  Caddy listener. Set Core's `internal_api.allowed_cidrs` to the bridge's `/32`
  only after checking the Caddy/peer path. Keep HMAC verification enabled: the
  transport source constraint is not authentication. Configure host clocks to
  synchronize before enabling traffic and monitor tunnel availability.
- Core's outbound `ext_bridge` signs as `core-bridge`. The extension's inbound
  production configuration uses separate `core-bridge.json` and
  `core-webhook.json` files, each with `secret`, optional `previous_secret`,
  and explicit `scopes`. The combined inbound-table file is an alternative,
  mutually exclusive input for local/test setups. Give
  `core-bridge` scope `echo:proxy`, and do not reuse either key for the outbound
  `sub2-ext` direction. The extension's outbound credential file is an object
  with `secret` and optional `previous_secret`; Core should grant `sub2-ext`
  only `auth:introspect` for this phase. During rotation update receivers to
  accept both keys before switching senders; outbound always signs with the
  current key and never retries with the previous key.
- `backup-ext-pg.sh` writes a private, compressed `pg_dump` in custom format.
  Schedule it only after a separate authorization, give it a private backup
  destination, verify retention and stage a restore elsewhere before relying on
  it. It has no SSH or Core database behavior.

## Phase boundary

`echo` is disabled by default in Core and has no production local handler. In
`frozen`, its read and write handlers report maintenance. For the echo-only
introspection smoke check, send `POST /api/v1/ext-echo/user?call_core_introspect=true`
with the same JWT in `Authorization: Bearer …` and a JSON `{"token":"…"}` payload;
only the explicit body token goes to the extension. The extension must see the
same verified user from Core before returning the narrow introspection result.
Do not capture auth request bodies in proxies or logs.

Generic Outbox replay and compensation are operator recovery actions after ledger
reconciliation. Only a signed full-admin assertion with `outbox:admin` may use
`/ext-internal/v1/outbox/:id/replay` or `/compensate`, and `ledger_checked: true`
is required. The local CLI requires `--ledger-checked`. Neither route is exposed
via the Core public bridge. No delivery or compensation handler for rewards or
channel monitoring is registered in Phase 1a; unknown job kinds do not execute
or invent compensation. Future senders must preserve the job's operation key for
remote idempotency and honor their bounded request context.
