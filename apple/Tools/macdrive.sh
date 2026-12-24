#!/bin/zsh
# Sends commands to the test driver inside a debug build of the Mac app
# (Apps/macOS/UIDriver.swift). One JSON command per line on stdin, or as
# arguments. {"cmd":"sleep","ms":300} waits between commands.
#
#   Tools/macdrive.sh start [path/to/Acorn.app]   # launch with the driver on
#   Tools/macdrive.sh '{"cmd":"tree"}' '{"cmd":"shot","path":"~/acorn-build/shots/a.png"}'
#   Tools/macdrive.sh stop
set -u
d="${ACORN_DRIVER_DIR:-$HOME/acorn-build/driver}"
mkdir -p "$d"
send() {
  local c="$1"
  if [[ "$c" == *'"cmd":"sleep"'* ]]; then
    local ms=$(print -r -- "$c" | sed -E 's/.*"ms":([0-9]+).*/\1/')
    sleep $(( ms / 1000.0 )); return
  fi
  rm -f "$d/out.txt"
  print -r -- "$c" > "$d/cmd.tmp" && mv "$d/cmd.tmp" "$d/cmd.json"
  for i in {1..400}; do
    if [ -f "$d/out.txt" ]; then cat "$d/out.txt"; echo; rm -f "$d/out.txt"; return; fi
    sleep 0.025
  done
  echo "ERROR timeout (is the app running with ACORN_DRIVER_DIR=$d?)"
}
case "${1:-}" in
  start)
    app="${2:-$HOME/acorn-build/apps-main/build/dd-dbg/Build/Products/Debug/Acorn.app}"
    # Only one driven instance: two would both answer the same command file.
    pkill -f "Acorn.app/Contents/MacOS/Acorn" 2>/dev/null && sleep 1
    rm -f "$d/cmd.json" "$d/out.txt" "$d/pid"
    open -n "$app" --env ACORN_DRIVER_DIR="$d" ${=ACORN_OPEN_ARGS:-}
    for i in {1..200}; do [ -f "$d/pid" ] && break; sleep 0.05; done
    [ -f "$d/pid" ] && echo "started pid $(cat $d/pid)" || echo "ERROR the app did not start the driver"
    ;;
  stop) send '{"cmd":"quit"}' ;;
  "") while IFS= read -r l; do [ -n "$l" ] && send "$l"; done ;;
  *) for c in "$@"; do send "$c"; done ;;
esac
