#!/usr/bin/env bash
# A scratch Acorn server built from this checkout, for real-run checks. It has
# its own data folder; the live server (port 7777, ~/.acorn) is never touched.
# Brains are real: agents are copied from ~/.acorn/agents and use this user's
# sign-ins.
#
#   tools/testserver.sh start <port>    build, start (or restart), pair; prints URL and token file
#   tools/testserver.sh stop <port>
#   tools/testserver.sh token <port>    device token
#   tools/testserver.sh wipe <port>     stop and delete its data
#
# Ports 7801-7899. Voice is off unless ACORN_VOICE=on is set.
set -euo pipefail
cmd="${1:?start|stop|token|wipe}"; port="${2:?port}"
[[ "$port" =~ ^78[0-9][0-9]$ && "$port" != 7800 ]] || { echo "use a port from 7801 to 7899" >&2; exit 2; }
root="$(cd "$(dirname "$0")/.." && pwd)"
data="$HOME/.acorn-test/srv-$port"
host="$(tailscale status --json 2>/dev/null | python3 -c 'import json,sys; print(json.load(sys.stdin)["Self"]["DNSName"].rstrip("."))' 2>/dev/null || hostname)"
stop() {
  if [ -f "$data/pid" ]; then
    pid="$(cat "$data/pid")"
    if [ "$(readlink "/proc/$pid/exe" 2>/dev/null | sed 's/ (deleted)$//')" = "$data/acorn-bin" ]; then
      kill "$pid"
      for i in $(seq 350); do
        kill -0 "$pid" 2>/dev/null || break
        [ "$i" != 300 ] || kill -9 "$pid"
        sleep 0.1
      done
    fi
    rm -f "$data/pid"
  fi
}
case "$cmd" in
  stop) stop ;;
  wipe) stop; rm -rf "$data" ;;
  token) cat "$data/token" ;;
  start)
    mkdir -p "$data"; chmod 700 "$data"
    (cd "$root/server" && go build -o "$data/acorn-new" ./cmd/acorn)
    stop
    # Its answers would be taken for those of the new server.
    ! (exec 3<>"/dev/tcp/127.0.0.1/$port") 2>/dev/null || { echo "another program uses port $port" >&2; exit 1; }
    mv "$data/acorn-new" "$data/acorn-bin"
    [ -d "$data/agents" ] || cp -al "$HOME/.acorn/agents" "$data/agents" 2>/dev/null || cp -a "$HOME/.acorn/agents" "$data/agents"
    # Hard links share content with the live agents: every small file a server or
    # an agent may write gets a copy of its own; installed packages stay linked.
    find "$data/agents" -name node_modules -prune -o -type f -links +1 -size -1024k -print0 |
      while IFS= read -r -d '' f; do cp -p "$f" "$f.own" && mv -f "$f.own" "$f"; done
    # install.json names the live folder, which the bots' sandbox hides.
    for f in "$data"/agents/*/install.json; do
      [ ! -f "$f" ] || sed -i "s|$HOME/.acorn/agents/|$data/agents/|g" "$f"
    done
    export ACORN_VOICE="${ACORN_VOICE:-off}" ACORN_PUBLIC_URL="http://$host:$port"
    [ -f "$data/master.key" ] || "$data/acorn-bin" setup --data "$data" --addr ":$port" --no-pair-code >"$data/setup.log" 2>&1 </dev/null
    # Close inherited files: the server would keep the lock of a `heavy` slot.
    (
      for fd in /proc/self/fd/*; do fd="${fd##*/}"; [ "$fd" -le 2 ] || eval "exec $fd>&-"; done 2>/dev/null
      exec setsid nohup "$data/acorn-bin" serve --data "$data" --addr ":$port" >>"$data/server.log" 2>&1 </dev/null
    ) &
    echo $! > "$data/pid"
    for _ in $(seq 100); do curl -fs "http://127.0.0.1:$port/api/info" >/dev/null && break; kill -0 "$(cat "$data/pid")" 2>/dev/null || break; sleep 0.1; done
    curl -fs "http://127.0.0.1:$port/api/info" >/dev/null || { tail -20 "$data/server.log" >&2; exit 1; }
    if [ ! -s "$data/token" ]; then
      code="$("$data/acorn-bin" pair --data "$data" 2>&1 | grep -oE '\b[0-9]{3} ?[0-9]{3}\b' | head -1 | tr -d ' ')"
      (umask 077; curl -fs "http://127.0.0.1:$port/api/pair" -H 'Content-Type: application/json' \
        -d "{\"code\":\"$code\",\"deviceName\":\"Test client\",\"platform\":\"cli\"}" \
        | python3 -c 'import json,sys; print(json.load(sys.stdin)["token"])' > "$data/token")
    fi
    echo "http://$host:$port  token: $data/token  log: $data/server.log" ;;
  *) echo "start|stop|token|wipe" >&2; exit 2 ;;
esac
