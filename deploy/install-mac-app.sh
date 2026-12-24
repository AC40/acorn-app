#!/usr/bin/env bash
# Installs or updates the Acorn app on a Mac.
#
#   curl -fsSL https://github.com/AC40/acorn-app/releases/latest/download/install-mac-app.sh | bash
#
# It downloads the app, compares its checksum, and puts it into Applications.
# macOS asks about apps that a browser downloaded; this way it does not.
[ -n "${BASH_VERSION:-}" ] || { echo "Run this with bash: … | bash" >&2; exit 1; }
set -euo pipefail
main() {
fail() { printf '\n  ✗ %s\n' "$1" >&2; [ -z "${2:-}" ] || printf '    %s\n' "$2" >&2; exit 1; }
[ "$(uname -s)" = Darwin ] || fail "This is the app for the Mac." "The server for Linux: install.sh"
os=$(sw_vers -productVersion)
[ "${os%%.*}" -ge 26 ] || fail "Acorn needs macOS 26. This Mac has $os." "System Settings > General > Software Update"
from=${ACORN_RELEASE_URL:-https://github.com/AC40/acorn-app/releases/latest/download}; from=${from%/}
to=/Applications; [ -w "$to" ] || { to=$HOME/Applications; mkdir -p "$to"; }
to=${ACORN_APP_FOLDER:-$to}
tmp=$(mktemp -d); trap 'rm -rf "$tmp"' EXIT
echo "Downloading Acorn…"
curl -fsSL --retry 3 "$from/SHA256SUMS" -o "$tmp/sums" && curl -fL --retry 3 --progress-bar "$from/Acorn-mac.zip" -o "$tmp/Acorn-mac.zip" \
  || fail "Could not download Acorn from $from" "Check the internet connection of this Mac."
want=$(awk '$2 == "Acorn-mac.zip" || $2 == "*Acorn-mac.zip" { print $1; exit }' "$tmp/sums")
[ -n "$want" ] && [ "$(shasum -a 256 "$tmp/Acorn-mac.zip" | cut -d' ' -f1)" = "$want" ] || fail "The download is damaged." "Run this again."
ditto -x -k "$tmp/Acorn-mac.zip" "$tmp/new"
codesign --verify --deep --strict "$tmp/new/Acorn.app" || fail "The signature of the app is broken." "Run this again."
if pgrep -f "$to/Acorn.app/Contents/MacOS/Acorn" >/dev/null; then
  osascript -e 'tell application id "app.acorn.mac" to quit' >/dev/null 2>&1 || true
  for _ in $(seq 20); do pgrep -f "$to/Acorn.app/Contents/MacOS/Acorn" >/dev/null || break; sleep 0.5; done
fi
rm -rf "$to/.Acorn-old.app"; [ ! -d "$to/Acorn.app" ] || mv "$to/Acorn.app" "$to/.Acorn-old.app"
if ! ditto "$tmp/new/Acorn.app" "$to/Acorn.app"; then
  rm -rf "$to/Acorn.app"; [ ! -d "$to/.Acorn-old.app" ] || mv "$to/.Acorn-old.app" "$to/Acorn.app"
  fail "Acorn could not be copied to $to."
fi
rm -rf "$to/.Acorn-old.app"
echo "  ✓ Acorn $(plutil -extract CFBundleShortVersionString raw "$to/Acorn.app/Contents/Info.plist") is in $to"
[ -n "${ACORN_NO_OPEN:-}" ] || open "$to/Acorn.app"
}
main "$@"
