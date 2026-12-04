#!/usr/bin/env bash
set -euo pipefail

base="$1"
current="$2"
other="$3"
path="$4"
marker_size="$5"
generated_header='^// Code generated .* DO NOT EDIT\.$'

if ! grep -Eq "$generated_header" "$current" || ! grep -Eq "$generated_header" "$other"; then
    exec git merge-file -L "current" -L "base" -L "incoming" --marker-size="$marker_size" "$current" "$base" "$other"
fi
if cmp -s "$current" "$other"; then
    exit 0
fi
marker_file="$(git rev-parse --git-path fork-generated-needs-regen)"
printf '%s\n' "$path" >> "$marker_file"
printf 'Generated merge needs make regen before staging: %s\n' "$path" >&2
exit 1
