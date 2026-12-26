#!/usr/bin/env bash
# Installs or updates the Acorn app on a Mac.
#
#   curl -fsSL https://github.com/AC40/acorn-app/releases/latest/download/install-mac-app.sh | bash
#
# It downloads the app, checks who made it, and puts it into Applications.
# macOS asks about apps that a browser downloaded; this way it does not.
[ -n "${BASH_VERSION:-}" ] || { echo "Run this with bash: … | bash" >&2; exit 1; }
set -euo pipefail
main() {
fail() { printf '\n  ✗ %s\n' "$1" >&2; [ -z "${2:-}" ] || printf '    %s\n' "$2" >&2; exit 1; }
# >>> release (the same lines are in install.sh and install-mac-app.sh; a test compares them)
# The public keys that sign releases, with spaces between them.
KEYS="O8KqWtTdfbPvlsO2VOd2oFW9FP56+AJmfh3C1iwGeHg="
sha() { if command -v sha256sum >/dev/null; then sha256sum "$1"; else shasum -a 256 "$1"; fi | cut -d' ' -f1; }
sum_of() { awk -v n="$2" '$2 == n || $2 == "*" n { print $1; exit }' "$1"; }
older() { awk -v a="$1" -v b="$2" 'BEGIN { split(a, x, /[.-]/); split(b, y, /[.-]/); for (i = 1; i <= 3; i++) if (x[i]+0 != y[i]+0) exit (x[i]+0 > y[i]+0); exit 1 }'; }
# OpenSSL 3 can check the signature, and OpenSSH from 8.1 on. The openssl of a Mac cannot.
verifier() {
  case "$(openssl pkeyutl -help 2>&1 </dev/null)" in *rawin*) echo openssl; return ;; esac
  case "$(ssh-keygen '-?' 2>&1 </dev/null)" in *"-Y verify"*) echo ssh ;; *) return 1 ;; esac
}
# signed <file> <keys>: one of the keys made <file>.sig and <file>.sshsig
signed() {
  local key with; with=$(verifier) || return 1
  for key in $2; do
    if [ "$with" = openssl ]; then
      printf -- '-----BEGIN PUBLIC KEY-----\nMCowBQYDK2VwAyEA%s\n-----END PUBLIC KEY-----\n' "$key" > "$1.key"
      openssl pkeyutl -verify -pubin -inkey "$1.key" -rawin -in "$1" -sigfile "$1.sig" >/dev/null 2>&1 && return 0
    else
      printf 'acorn ssh-ed25519 %s\n' "$({ printf '\000\000\000\013ssh-ed25519\000\000\000\040'; printf %s "$key" | base64 -d; } | base64 | tr -d '\n')" > "$1.key"
      ssh-keygen -Y verify -f "$1.key" -I acorn -n acorn-release -s "$1.sshsig" < "$1" >/dev/null 2>&1 && return 0
    fi
  done
  return 1
}
# release <address> <folder> <installed version>: puts the checked files "sums" and "version" into the folder
release() {
  local keys=${ACORN_RELEASE_KEY:-$KEYS} f rc
  [ "$1" != "$OFFICIAL" ] || keys=$KEYS
  for f in SHA256SUMS:sums VERSION:version; do
    curl -fsSL --retry 3 --connect-timeout 20 "$1/${f%:*}" -o "$2/${f#*:}" || fail "Could not download Acorn from $1" "Check the internet connection of this machine."
  done
  if [ "$keys" != none ]; then
    verifier >/dev/null || fail "Nothing on this machine can check the signature of Acorn." "Install OpenSSL 3, or OpenSSH 8.1 or newer, then run this again."
    for f in sig sshsig; do
      rc=0; curl -fsSL --retry 3 --connect-timeout 20 "$1/SHA256SUMS.$f" -o "$2/sums.$f" || rc=$?
      [ $rc != 22 ] || fail "This release is not signed, so it was not installed." "Report this if it comes from the page of Acorn. For releases of your own, set ACORN_RELEASE_KEY (docs/SELF-HOSTING.md)."
      [ $rc = 0 ] || fail "Could not download Acorn from $1" "Check the internet connection of this machine."
    done
    signed "$2/sums" "$keys" || fail "The signature of this release is wrong, so it was not installed." "Somebody may have changed it. Try again later, and report it if this stays."
  fi
  [ "$(sha "$2/version")" = "$(sum_of "$2/sums" VERSION)" ] || fail "The version of this release does not belong to its files." "Try again later."
  ! older "$(cat "$2/version")" "${3:-0}" || fail "This release ($(cat "$2/version")) is older than what is installed ($3), so nothing was changed." "To go back on purpose, remove Acorn first. Your data stays."
}
# <<< release
[ "$(uname -s)" = Darwin ] || fail "This is the app for the Mac." "The server for Linux: install.sh"
os=$(sw_vers -productVersion)
[ "${os%%.*}" -ge 26 ] || fail "Acorn needs macOS 26. This Mac has $os." "System Settings > General > Software Update"
OFFICIAL=https://github.com/AC40/acorn-app/releases/latest/download
from=${ACORN_RELEASE_URL:-$OFFICIAL}; from=${from%/}
to=/Applications; [ -w "$to" ] || { to=$HOME/Applications; mkdir -p "$to"; }
to=${ACORN_APP_FOLDER:-$to}
tmp=$(mktemp -d); trap 'rm -rf "$tmp"' EXIT
echo "Downloading Acorn…"
release "$from" "$tmp" "$(plutil -extract CFBundleShortVersionString raw "$to/Acorn.app/Contents/Info.plist" 2>/dev/null || true)"
curl -fL --retry 3 --progress-bar "$from/Acorn-mac.zip" -o "$tmp/Acorn-mac.zip" || fail "Could not download Acorn from $from" "Check the internet connection of this Mac."
[ "$(sha "$tmp/Acorn-mac.zip")" = "$(sum_of "$tmp/sums" Acorn-mac.zip)" ] || fail "The download is damaged." "Run this again."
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
