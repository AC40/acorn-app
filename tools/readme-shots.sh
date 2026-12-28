#!/usr/bin/env bash
set -euo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
outdir="${1:-$root/assets/screenshots}"
port="${ACORN_README_SHOTS_PORT:-7859}"
data="$HOME/.acorn-test/srv-$port"
cd "$root"

tmp="$(mktemp -d)"
cleanup() {
  tools/testserver.sh wipe "$port" >/dev/null 2>&1 || true
  rm -rf "$tmp"
}
trap cleanup EXIT

tools/testserver.sh wipe "$port" >/dev/null
ACORN_TEST_AGENTS=none tools/testserver.sh start "$port" >/dev/null
python3 tools/breakui/seed.py "$port" demo
hide_host_name() {
  python3 - "$data/acorn.db" <<'PY'
import sqlite3, sys
db = sqlite3.connect(sys.argv[1])
db.execute("INSERT OR REPLACE INTO settings (key, value) VALUES ('server_name', 'Home')")
db.commit()
PY
  local shown; shown="$(curl -fsS "http://127.0.0.1:$port/api/info" | python3 -c 'import json, sys; print(json.load(sys.stdin)["name"])')"
  [ "$shown" = Home ] || { echo "The pictures are public, and the server is still called $shown." >&2; exit 1; }
}
hide_host_name

cat >"$tmp/shots.jsonl" <<'EOF'
{"theme":"acorn","scheme":"light"}
{"select":"bot:Pip","inspector":true}
{"wait":2000}
{"shot":"hero-light"}
{"scheme":"dark"}
{"wait":1200}
{"shot":"hero-dark"}
{"scheme":"light"}
{"botSettings":"Pip"}
{"wait":700}
{"shot":"tangrams","window":"sheet"}
{"botSettings":""}
{"wait":200}
{"settings":"access"}
{"wait":700}
{"shot":"access","window":"settings"}
{"settings":"appearance"}
{"wait":700}
{"shot":"themes","window":"settings"}
{"settings":"rules"}
{"wait":1200}
{"shot":"approvals","window":"settings"}
EOF

mkdir -p "$outdir"
ACORN_TEST_PORT="$port" ACORN_REMOTE_DIR="acorn-build/apps-readme-shots" \
  apple/Tools/macshots.sh "$tmp/shots.jsonl" "$outdir"
echo "Updated screenshots in $outdir"
