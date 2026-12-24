#!/bin/sh
# Starts Acorn in the container. Without a working sandbox a bot could read all
# data of the server, so it does not start then.
set -eu
mkdir -p "$HOME"
if [ "${ACORN_SANDBOX:-bwrap}" != off ] && ! bwrap --ro-bind / / --dev /dev --unshare-pid --proc /proc --tmpfs /tmp true 2>/tmp/bwrap.log; then
  cat /tmp/bwrap.log >&2
  echo "The sandbox for bots does not work in this container. Start it with compose.yaml from the" >&2
  echo "Acorn release, which gives the container the rights for it. On Ubuntu 24.04 and newer the" >&2
  echo "machine also needs the AppArmor profile from docs/SELF-HOSTING.md. ACORN_SANDBOX=off starts" >&2
  echo "without a sandbox; bots can then read everything Acorn stores." >&2
  exit 1
fi
[ -f "$ACORN_DATA/master.key" ] || acorn setup --no-pair-code >/dev/null
exec acorn serve
