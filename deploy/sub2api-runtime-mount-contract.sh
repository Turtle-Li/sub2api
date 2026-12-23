#!/usr/bin/env bash

# Sourced by both release and recovery. Only inspected feature flags (guard)
# or validated release profiles (blue-green) may select these socket volumes.
CONTAINER_UNIFIED_PAYMENT_VAULT_PATH=/run/sub2api-payment-vault
CONTAINER_IMAGE_UPSCALE_VAULT_PATH=/run/sub2api-upscale-vault
CONTAINER_FEISHU_VAULT_PATH=/run/sub2api-feishu-vault
CONTAINER_DAYPASS_VAULT_PATH=/run/sub2api-daypass-vault
APPROVED_UNIFIED_PAYMENT_VAULT_VOLUME=sub2api_unified_payment_vault
APPROVED_IMAGE_UPSCALE_VAULT_VOLUME=sub2api_image_upscale_vault
FEISHU_VAULT_VOLUME=sub2api_feishu_vault
DAYPASS_VAULT_VOLUME=sub2api_daypass_vault

# Read Docker's type|name-or-source|target|RW rows on stdin. Consume each
# exact row once: no extra, duplicate, missing, renamed or writable sockets.
runtime_mounts_match() {
  local data="$1" background="$2" payment="$3" upscale="$4" feishu="$5" daypass="$6"
  local row i flag
  local -a expected=("volume|$data|/app/data|true")
  for flag in "$DUAL_NODE_RUNTIME_ENABLED" "$payment" "$upscale" "$feishu" "$daypass"; do
    case "$flag" in true|false) ;; *) return 1 ;; esac
  done
  case "$DEPENDENCY_MODE" in
    external)
      expected+=("bind|$EXTERNAL_CA_FILE|$CONTAINER_PG_CA_PATH|false"
                 "bind|$EXTERNAL_CA_FILE|$CONTAINER_REDIS_CA_PATH|false") ;;
    local) ;;
    *) return 1 ;;
  esac
  if [ "$DUAL_NODE_RUNTIME_ENABLED" = true ]; then
    expected+=("bind|$TRAFFIC_STATE_FILE|$CONTAINER_TRAFFIC_STATE_PATH|false"
               "bind|$background|$CONTAINER_BACKGROUND_STATE_PATH|false"
               "bind|$HEALTH_TOKEN_FILE|$CONTAINER_HEALTH_TOKEN_PATH|false")
  fi
  local payment_row="volume|$APPROVED_UNIFIED_PAYMENT_VAULT_VOLUME|$CONTAINER_UNIFIED_PAYMENT_VAULT_PATH|false"
  local upscale_row="volume|$APPROVED_IMAGE_UPSCALE_VAULT_VOLUME|$CONTAINER_IMAGE_UPSCALE_VAULT_PATH|false"
  [ "$payment" != true ] || expected+=("$payment_row")
  [ "$upscale" != true ] || expected+=("$upscale_row")
  [ "$feishu" != true ] || expected+=("volume|$FEISHU_VAULT_VOLUME|$CONTAINER_FEISHU_VAULT_PATH|false")
  [ "$daypass" != true ] || expected+=("volume|$DAYPASS_VAULT_VOLUME|$CONTAINER_DAYPASS_VAULT_PATH|false")

  while IFS= read -r row || [ -n "$row" ]; do
    [ -n "$row" ] || continue
    for i in "${!expected[@]}"; do
      if [ "$row" = "${expected[i]}" ]; then
        expected[i]=''
        continue 2
      fi
    done
    # Default non-dual local Compose can retain one dormant public volume
    # for each of payment and upscale, but never for Feishu or day-pass.
    if [ "$DEPENDENCY_MODE" = local ] && [ "$DUAL_NODE_RUNTIME_ENABLED" = false ]; then
      if [ "$payment" = false ] && [ "$row" = "$payment_row" ]; then payment_row=''; continue; fi
      if [ "$upscale" = false ] && [ "$row" = "$upscale_row" ]; then upscale_row=''; continue; fi
    fi
    return 1
  done
  for row in "${expected[@]}"; do
    [ -z "$row" ] || return 1
  done
}
