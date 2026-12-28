#!/usr/bin/env bash
set -euo pipefail
if [ -n "${ACORN_MAC_SLOT:-}" ]; then exec "$@"; fi
if ! command -v flock >/dev/null; then ACORN_MAC_SLOT=none exec "$@"; fi
dir="${XDG_RUNTIME_DIR:-/tmp}/acorn-mac-slots"
mkdir -p "$dir"
told=0
while :; do
  for i in $(seq "${ACORN_MAC_SLOTS:-2}"); do
    exec 9>"$dir/$i"
    if flock -n 9; then export ACORN_MAC_SLOT="$i"; "$@" 9>&-; exit $?; fi
  done
  [ $told = 1 ] || { echo "Waiting for a free Mac build slot…" >&2; told=1; }
  sleep 3
done
