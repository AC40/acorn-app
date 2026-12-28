#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
names=(demo worst empty one huge fresh office)
port() { local i; for i in "${!names[@]}"; do [ "${names[$i]}" != "$1" ] || { echo $((7841 + i)); return; }; done; echo "one of: ${names[*]}" >&2; exit 2; }
front="$HOME/.acorn-test/breakui"
seed() {
  local p; p="$(port "$1")"
  tools/testserver.sh wipe "$p"
  ACORN_TEST_AGENTS=none tools/testserver.sh start "$p" >/dev/null
  python3 tools/breakui/seed.py "$p" "$1"
}
stop_front() { [ ! -f "$front/pid" ] || { kill "$(cat "$front/pid")" 2>/dev/null || true; rm -f "$front/pid"; }; }
start_front() {
  stop_front; mkdir -p "$front"
  local n pairs=(); for n in "${names[@]}"; do pairs+=("$n:$(port "$n")"); done
  setsid nohup python3 tools/breakui/serve.py "${pairs[@]}" >"$front/log" 2>&1 </dev/null & echo $! >"$front/pid"
  for _ in $(seq 50); do grep -q ready "$front/log" && break; sleep 0.1; done; cat "$front/log"
}
usage() {
  echo "tools/breakui.sh up            seven scratch servers, one for each dataset, and the switch in front of them"
  echo "tools/breakui.sh seed <name>   make one dataset again (${names[*]})"
  echo "tools/breakui.sh use <name>    switch what the apps see now, as the switch page does"
  echo "tools/breakui.sh down          stop all (data stays); \`wipe\` deletes the data too"
}
case "${1:-}" in
  up) for n in "${names[@]}"; do seed "$n"; done; start_front ;;
  seed) seed "$2"; start_front ;;
  front) start_front ;;
  use) port "$2" >/dev/null; curl -fsS -X POST -H "Authorization: Bearer $(cat "$front/token")" "http://127.0.0.1:7850/__data/$2"; echo ;;
  down) stop_front; for n in "${names[@]}"; do tools/testserver.sh stop "$(port "$n")"; done ;;
  wipe) stop_front; for n in "${names[@]}"; do tools/testserver.sh wipe "$(port "$n")"; done; rm -rf "$front" ;;
  *) usage >&2; exit 2 ;;
esac
