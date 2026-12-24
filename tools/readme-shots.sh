#!/usr/bin/env bash
# Capture clean README screenshots against a fresh synthetic `demo` scratch
# server (invented bots Pip, Scout, Juniper, Mabel — never the live server).
#
#   tools/readme-shots.sh [outdir]
#
# Requires a reachable Mac with Xcode configured via ACORN_MAC and ACORN_DEV_URL
# (see apple/Tools/macshots.sh).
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
mkdir -p "$data/agents"
tools/testserver.sh start "$port" >/dev/null
python3 tools/breakui/seed.py "$port" demo
# Never display the build host's name in public screenshots.
python3 - "$data/acorn.db" <<'PY'
import sqlite3, sys
db = sqlite3.connect(sys.argv[1])
db.execute("INSERT OR REPLACE INTO settings (key, value) VALUES ('server_name', 'Home')")
db.commit()
PY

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
