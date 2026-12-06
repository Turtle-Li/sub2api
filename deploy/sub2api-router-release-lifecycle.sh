#!/usr/bin/env bash
# Sourced only by the server-release coordinator under both release locks.

router_reviewed_image_id() {
  local image="$1" revision="$2" source metadata id
  source="${SUB2API_GITHUB_IMAGE_SOURCE:-${SUB2API_AUTODEPLOY_PRODUCTION_REPO_URL:-}}"
  source="${source%.git}"
  [[ "$revision" =~ ^[0-9a-f]{40}$ ]] && [[ "$source" == https://github.com/* ]] || return 1
  metadata="$(docker image inspect "$image" --format '{{.Id}} {{.Os}} {{.Architecture}} {{index .Config.Labels "org.opencontainers.image.source"}} {{index .Config.Labels "org.opencontainers.image.revision"}}')" || return 1
  id="${metadata%% *}"
  [[ "$id" =~ ^sha256:[0-9a-f]{64}$ ]] && [ "$metadata" = "$id linux amd64 $source $revision" ] \
    || return 1
  printf '%s\n' "$id"
}

router_healthy_slot() {
  local slot="$1" network="${SUB2API_RUNTIME_GUARD_NETWORK:-sub2api_default}" ip health
  health="$(docker inspect "$slot" --format '{{.State.Running}} {{if .State.Health}}{{.State.Health.Status}}{{end}}')" \
    && [ "$health" = 'true healthy' ] || return 1
  ip="$(docker inspect "$slot" --format "{{with index .NetworkSettings.Networks \"$network\"}}{{.IPAddress}}{{end}}")" \
    && [[ "$ip" =~ ^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$ ]] || return 1
  sub2api_router ready "$slot" --address "$ip"
}

router_target_ok() {
  local container_image
  container_image="$(docker inspect "$NEW_CONTAINER" --format '{{.Image}}')" \
    && [ "$container_image" = "$ROUTER_IMAGE_ID" ] \
    && router_healthy_slot "$NEW_CONTAINER"
}

router_wait_target_ready() {
  local attempt
  for attempt in 1 2 3 4 5 6; do
    if router_target_ok; then
      return 0
    fi
    [ "$attempt" -eq 6 ] || sleep 2
  done
  return 1
}

router_origin_ok() {
  local status
  status="$(curl --noproxy '*' --max-time 6 --resolve "$PUBLIC_HEALTH_RESOLVE" \
    -fsS -o /dev/null -w '%{http_code}' "$PUBLIC_HEALTH_URL")" && [ "$status" = 200 ]
}

router_verify_views() {
  sub2api_router_verify_caddy "${APP_DIR}/Caddyfile" "$CADDY_CONTAINER" "$DRAIN_CADDY_CONFIG_PATH" \
    && verify_image_route_contract_views
}

router_start_drain() {
  local retiring="$1" serving="$2" unit="sub2api-drain-${1}-${RUN_ID}" retiring_id
  retiring_id="$(docker ps --no-trunc --filter "name=^/${retiring}$" --format '{{.ID}}')" \
    || die "could not check the retiring container; resume the drain under the release lock"
  if [ -z "$retiring_id" ]; then
    log "${retiring} is already stopped; no router drain required"
    return 0
  fi
  [[ "$retiring_id" =~ ^[0-9a-f]{64}$ ]] || die "retiring container identity is ambiguous"
  systemd-run --quiet --unit="$unit" --collect --property=Type=exec --property=Nice=10 \
    --setenv="APP_DIR=${APP_DIR}" \
    --setenv="DRAIN_CONTAINER=${retiring}" \
    --setenv="ROUTER_DRAIN_CONTAINER_ID=${retiring_id}" \
    --setenv="ACTIVE_CONTAINER=${serving}" \
    --setenv="REQUIRED_CADDY_UPSTREAM=${serving}:8080" \
    --setenv="FORBIDDEN_CADDY_UPSTREAM=${retiring}:8080" \
    --setenv="CADDY_CONTAINER=${CADDY_CONTAINER}" \
    --setenv="CADDY_ACTIVE_CONFIG_PATH=${DRAIN_CADDY_CONFIG_PATH}" \
    --setenv="SUB2API_MAINTENANCE_LOCK_FILE=${MAINTENANCE_LOCK_FILE}" \
    --setenv="INTERVAL_SECONDS=${DRAIN_INTERVAL_SECONDS}" \
    --setenv="ACTIVE_WINDOW_SECONDS=${DRAIN_ACTIVE_WINDOW_SECONDS}" \
    --setenv="RETRY_DELAY_SECONDS=${DRAIN_RETRY_DELAY_SECONDS}" \
    --setenv="MAX_RUNTIME_SECONDS=${DRAIN_MAX_RUNTIME_SECONDS}" \
    --setenv="STOP_DRAIN_CONTAINER=true" \
    --setenv="LOG_FILE=${LOG_DIR}/drain-monitor.log" \
    --setenv="LOCK_FILE=/run/sub2api-drain-router-${retiring_id}.lock" \
    --setenv="PID_FILE=/run/${unit}.pid" \
    "$DRAIN_MONITOR_SCRIPT" >"${LOG_DIR}/drain-unit-launch.log" 2>&1 \
    || die "could not launch router drain; ${retiring} retained and intent left for recovery"
  printf '%s\n' "$unit" >"${LOG_DIR}/drain-unit.name"
}

router_resume_drain() {
  local serving retiring background
  sub2api_router idle && [ ! -e "$LOCAL_RELEASE_STATE_FILE_HOST" ] && [ ! -L "$LOCAL_RELEASE_STATE_FILE_HOST" ] \
    || die "resolve the pending release transaction before resuming its drain"
  serving="$(sub2api_router selected)" || die "no exclusive serving slot; drain not started"
  case "$serving" in
    sub2api-blue) retiring=sub2api-green ;;
    sub2api-green) retiring=sub2api-blue ;;
    *) die "unsupported serving slot" ;;
  esac
  background="${SUB2API_BACKGROUND_STATE_DIR_HOST:-${NODE_STATE_DIR}/background}/${retiring}"
  router_healthy_slot "$serving" && router_verify_views && router_origin_ok \
    && [ "$(run_node_state status)" = "traffic=accepting active_container=${serving} background=active" ] \
    && [ -f "$background" ] && [ ! -L "$background" ] \
    && [ "$(stat -c '%u:%g:%a' -- "$background")" = '0:0:644' ] \
    && [ "$(cat "$background")" = standby ] \
    || die "serving direction or retiring-slot background fence unverified; drain not started"
  router_start_drain "$retiring" "$serving"
}

router_read_intent() {
  local fields
  fields="$(sub2api_router intent)" || die "missing or invalid release-router intent"
  read -r OLD_CONTAINER NEW_CONTAINER ROUTER_REVISION ROUTER_IMAGE_ID CUTOVER_INCIDENT ROUTER_PREPARED ROUTER_EXPOSED <<<"$fields"
  # shellcheck disable=SC2034 # Consumed by shared refund and cleanup helpers.
  OLD_UPSTREAM="${OLD_CONTAINER}:8080"
  # shellcheck disable=SC2034 # Consumed by shared refund and cleanup helpers.
  NEW_UPSTREAM="${NEW_CONTAINER}:8080"
}

router_check_local_transaction() {
  ROUTER_LOCAL_PENDING=false
  if [ -e "$LOCAL_RELEASE_STATE_FILE_HOST" ] || [ -L "$LOCAL_RELEASE_STATE_FILE_HOST" ]; then
    load_retained_local_release_identity \
      && [ "$RETAINED_LOCAL_PREVIOUS" = "$OLD_CONTAINER" ] \
      && [ "$RETAINED_LOCAL_CANDIDATE" = "$NEW_CONTAINER" ] \
      && [ "$(retained_transaction_value "$LOCAL_RELEASE_STATE_FILE_HOST" final_background)" = active ] \
      || die "router intent and local background transaction disagree"
    ROUTER_LOCAL_PENDING=true
  fi
}

router_finalize_target() {
  router_target_ok && router_verify_views && router_origin_ok \
    && [ "$(sub2api_router selected)" = "$NEW_CONTAINER" ] \
    && [ "$(read_runtime_traffic_state)" = accepting ] \
    || die "target failed final serving checks; retained both slots and the router intent"
  if [ "$ROUTER_LOCAL_PENDING" = true ]; then
    run_node_state commit-local >>"${LOG_DIR}/node-state.log" \
      || die "target owns new traffic, but background handover failed; recover the release-router intent"
  fi
  [ "$(run_node_state status)" = "traffic=accepting active_container=${NEW_CONTAINER} background=active" ] \
    || die "target background ownership is not verified; retained both slots"

  if [ "$CUTOVER_INCIDENT" = none ]; then
    router_start_drain "$OLD_CONTAINER" "$NEW_CONTAINER"
  else
    # Do not kill an old session if the new slot fails after the ownership
    # handover. The emergency intent is sticky; retry 'finish', not fallback.
    if ! router_target_ok || ! router_origin_ok || ! sub2api_router shutdown-source; then
      die "emergency source not disconnected: target health or exclusive route could not be proven"
    fi
    log "emergency source streams interrupted: incident=${CUTOVER_INCIDENT} source=${OLD_CONTAINER} target=${NEW_CONTAINER} revision=${ROUTER_REVISION}"
    docker update --restart=no "$OLD_CONTAINER" >/dev/null \
      && docker stop "$OLD_CONTAINER" >/dev/null \
      && [ "$(docker inspect "$OLD_CONTAINER" --format '{{.State.Running}}')" = false ] \
      || die "source isolation incomplete; route remains on target and emergency intent is retained"
  fi
  sub2api_router clear-intent || die "release routed successfully but its intent could not be cleared"
  log "router release verified: source=${OLD_CONTAINER} target=${NEW_CONTAINER} revision=${ROUTER_REVISION} incident=${CUTOVER_INCIDENT}"
  if [ "${RELEASE_WORKER_SYNC_ENABLED:-false}" = true ]; then
    sync_worker_after_release "$NEW_CONTAINER" "$ROUTER_IMAGE_ID" || exit 1
  fi
}

router_promote() {
  local reconcile="$1" current end share green stage observed baseline reconcile_flag=""
  local -a stages=(5 25 50 100)
  if [ "$CUTOVER_INCIDENT" != none ]; then
    stages=(100)
  fi
  if [ "$reconcile" = true ]; then
    reconcile_flag=--reconcile
    current="$(sub2api_router live)" || die "cannot read current router direction for recovery"
  else
    current="$(sub2api_router status)" || die "router direction is not converged"
  fi
  end="$(sub2api_router_percent "$NEW_CONTAINER")" || die "invalid candidate slot"
  share="$current"
  [ "$end" -eq 100 ] || share=$((100 - current))
  baseline="$(sub2api_router errors "$NEW_CONTAINER")" || die "missing HAProxy canary error baseline"

  for stage in "${stages[@]}"; do
    if [ "$stage" -le "$share" ]; then
      continue
    fi
    green="$stage"
    [ "$end" -eq 100 ] || green=$((100 - stage))
    if [ "$stage" -ne 100 ]; then
      router_healthy_slot "$OLD_CONTAINER" || die "source unhealthy during gradual routing; do not force automatically"
    fi
    if ! router_target_ok || ! router_verify_views; then
      die "target/edge check refused this stage; retained the last approved direction"
    fi
    if ! sub2api_router_memory_gate "$APP_DIR" before-switch; then
      router_read_intent
      if [ "$ROUTER_EXPOSED" = false ]; then
        # Do not leave a warm second process competing for memory if it was
        # never in the traffic pool. Abort uses the same lock and checks.
        recover_router_release abort
        die "headroom gate refused first exposure; unexposed candidate discarded"
      fi
      die "headroom gate refused this stage; retained the last approved direction"
    fi
    sub2api_router change "$current" "$green" ${reconcile_flag:+"$reconcile_flag"} \
      || die "route update incomplete; retain both slots and use guarded router recovery"
    log "router stage target=${NEW_CONTAINER} new_request_percent=${stage} incident=${CUTOVER_INCIDENT}"
    current="$green"
    if [ "$stage" -ne 100 ]; then
      # A small, time-bounded observation, not generated pressure. Three
      # checks also catch restarts and a healthy /health with real 5xxs.
      for _ in 1 2 3; do
        sleep 5
        observed="$(sub2api_router errors "$NEW_CONTAINER")" || die "HAProxy canary stats unavailable"
        if [ "$observed" != "$baseline" ] || [ "$(sub2api_router status)" != "$green" ] \
          || ! router_target_ok || ! router_origin_ok; then
          die "canary did not pass; no further exposure or connection shutdown; recover the retained intent"
        fi
      done
    fi
  done
  # During explicit recovery, the live side may already be at the final
  # direction while disk is stale. Reconcile it only after revalidating gates.
  if [ "$reconcile" = true ] && [ "$share" -eq 100 ] \
    && [ "$(sub2api_router status 2>/dev/null || true)" != "$end" ]; then
    if ! router_target_ok || ! router_verify_views || ! sub2api_router_memory_gate "$APP_DIR" before-switch \
      || ! sub2api_router change "$end" "$end" --reconcile; then
      die "could not reconcile the current target direction"
    fi
  fi
  router_finalize_target
}

run_router_release() {
  ROUTER_REVISION="$COMMIT"
  # shellcheck disable=SC2153 # IMAGE is supplied by the sourcing coordinator.
  ROUTER_IMAGE_ID="$(router_reviewed_image_id "$IMAGE" "$COMMIT")" || die "reviewed image identity changed"
  sub2api_router begin "$OLD_CONTAINER" "$NEW_CONTAINER" "$ROUTER_REVISION" "$ROUTER_IMAGE_ID" "$CUTOVER_INCIDENT" \
    || die "could not retain the release-router intent"
  log "router release requested: source=${OLD_CONTAINER} target=${NEW_CONTAINER} revision=${ROUTER_REVISION} incident=${CUTOVER_INCIDENT}"
  run_node_state local-standby "$NEW_CONTAINER" >>"${LOG_DIR}/node-state.log" \
    || die "could not prepare the standby fence; intent retained for recovery"
  if ! run_blue_green \
    OLD_CONTAINER="$OLD_CONTAINER" NEW_CONTAINER="$NEW_CONTAINER" NEW_IMAGE="$ROUTER_IMAGE_ID" \
    PULL_IMAGE=false RUN_BACKUP=false SUB2API_ROUTER_PREPARE_ONLY=true \
    SUB2API_SERVER_WRAPPER_OWNS_CADDY_RECOVERY=true SUB2API_DUAL_NODE_RUNTIME_ENABLED=true \
    bash "$BLUE_GREEN_SCRIPT" >"$SWITCH_LOG" 2>&1; then
    tail -80 "$SWITCH_LOG" >&2 || true
    die "standby preparation failed before any exposure; run --recover-release-router abort"
  fi
  if ! router_wait_target_ready || ! sub2api_router prepared; then
    die "prepared image did not become healthy in HAProxy; run --recover-release-router abort"
  fi
  router_check_local_transaction
  [ "$ROUTER_LOCAL_PENDING" = true ] || die "missing local standby transaction"
  router_promote false
}

recover_router_release() {
  local action="$1" expected_sha="${2:-}" current source_percent requested_incident="$CUTOVER_INCIDENT" candidate
  router_read_intent
  router_check_local_transaction
  log "router recovery action=${action} source=${OLD_CONTAINER} target=${NEW_CONTAINER} revision=${ROUTER_REVISION} incident=${CUTOVER_INCIDENT}"
  if [ "$action" = finish ]; then
    if [ "$CUTOVER_INCIDENT" != none ] && [ "$requested_incident" != "$CUTOVER_INCIDENT" ]; then
      die "finishing an emergency cutover requires --force-cutover with the recorded incident ID and exact reviewed SHA"
    fi
    if [ "$requested_incident" != none ] && [ "$expected_sha" != "$ROUTER_REVISION" ]; then
      die "prepared revision does not match the explicit emergency target; no routing or shutdown attempted"
    fi
    if [ "$ROUTER_PREPARED" != true ] || [ "$(read_runtime_traffic_state)" != accepting ] \
      || [ "$(router_reviewed_image_id "$ROUTER_IMAGE_ID" "$ROUTER_REVISION")" != "$ROUTER_IMAGE_ID" ] \
      || ! router_wait_target_ready; then
      die "unfinished release target is not prepared, healthy, or the exact approved image"
    fi
    if [ "$ROUTER_LOCAL_PENDING" = false ]; then
      [ "$(sub2api_router selected)" = "$NEW_CONTAINER" ] \
        || die "missing local transaction and target is not the committed slot"
    elif [ "$REAL_REQUEST_PROBE_ENABLED" = true ]; then
      "$REAL_REQUEST_PROBE_SCRIPT" "$NEW_CONTAINER" "$REAL_REQUEST_PROBE_KEY_FILE" "$REAL_REQUEST_PROBE_MODEL" \
        || die "candidate failed the configured real-request probe during recovery"
    fi
    if [ "$requested_incident" != none ] && [ "$CUTOVER_INCIDENT" = none ]; then
      if ! router_verify_views || ! sub2api_router_memory_gate "$APP_DIR" before-switch \
        || ! sub2api_router escalate "$requested_incident"; then
        die "emergency escalation was not approved; retained the original intent"
      fi
      CUTOVER_INCIDENT="$requested_incident"
      log "router intent escalated: incident=${CUTOVER_INCIDENT} source=${OLD_CONTAINER} target=${NEW_CONTAINER} revision=${ROUTER_REVISION}"
    fi
    router_promote true
    return
  fi

  [ "$CUTOVER_INCIDENT" = none ] || [ "$ROUTER_EXPOSED" = false ] \
    || die "cannot restore an exposed emergency source; finish or escalate using a reviewed forward fix"
  source_percent="$(sub2api_router_percent "$OLD_CONTAINER")" || die "invalid original slot"
  if [ "$ROUTER_EXPOSED" = true ] && [ "$ROUTER_LOCAL_PENDING" = true ]; then
    if ! router_verify_views || ! router_healthy_slot "$OLD_CONTAINER"; then
      die "original slot is not a healthy recovery target"
    fi
    [ "$(docker inspect "$NEW_CONTAINER" --format '{{.Image}}')" = "$ROUTER_IMAGE_ID" ] \
      || die "cannot verify refund readiness against the exposed candidate"
    # Reuse the existing shared-admission and refund readiness gate. It can
    # briefly reject new gateway work; it never kills an existing stream.
    # If router disk/live views diverged, a failed refund check must not
    # reopen admission on an unverified direction.
    if ! sub2api_router status >/dev/null; then
      # shellcheck disable=SC2034 # Shared rollback gate in the coordinator reads this.
      RETAINED_CADDY_EXPOSURE_RECOVERY=true
    fi
    gate_post_switch_rollback_on_refund_readiness \
      || die "refunding/active work blocks rollback; no backend switches or sessions killed"
    if ! current="$(sub2api_router live)" || ! sub2api_router change "$current" "$source_percent" --reconcile; then
      die "rollback direction was not verified; admission remains fenced for guarded recovery"
    fi
  fi
  [ "$(sub2api_router selected)" = "$OLD_CONTAINER" ] \
    || die "source direction is not verified; cannot abort a committed or ambiguous release"
  if [ "$ROUTER_LOCAL_PENDING" = true ]; then
    run_node_state abort-local >>"${LOG_DIR}/node-state.log" \
      || die "could not restore original background ownership"
  fi
  [ "$(run_node_state status)" = "traffic=accepting active_container=${OLD_CONTAINER} background=active" ] \
    || die "original slot background ownership is not verified"
  if [ "$ROUTER_EXPOSED" = true ]; then
    router_origin_ok || die "source is selected but local origin health is unverified"
    router_start_drain "$NEW_CONTAINER" "$OLD_CONTAINER"
  else
    router_verify_views || die "edge wiring is ambiguous; candidate retained"
    candidate="$(docker ps -a --no-trunc --filter "name=^/${NEW_CONTAINER}$" --format '{{.ID}}')" \
      || die "could not locate the unexposed candidate"
    if [ -n "$candidate" ]; then
      if ! [[ "$candidate" =~ ^[0-9a-f]{64}$ ]] \
        || [ "$(docker inspect "$candidate" --format '{{.Image}}')" != "$ROUTER_IMAGE_ID" ] \
        || ! sub2api_router empty "$NEW_CONTAINER" \
        || ! docker rm -f "$candidate" >>"${LOG_DIR}/failed-target-cleanup.log" 2>&1; then
        die "unexposed target identity/sessions/removal not verified; candidate retained"
      fi
    fi
  fi
  sub2api_router clear-intent || die "could not finalize router recovery"
}
