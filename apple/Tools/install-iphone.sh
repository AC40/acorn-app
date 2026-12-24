#!/usr/bin/env bash
# Builds a signed Release of the committed HEAD on the Mac and installs it on
# the paired iPhone (over USB or the same network). Uncommitted work in the
# checkout is not part of the build. The packages (LiveKit, 2.4 GB) are in
# build/packages, which install-mac.sh uses too.
#
#   apple/Tools/install-iphone.sh
#
# Env: ACORN_MAC (ssh name of a Mac with Xcode), ACORN_IPHONE (device identifier; default:
# the only paired iPhone).
set -euo pipefail
# shellcheck source=/dev/null
[ ! -f "$(dirname "$0")/../../tools/dev.env" ] || . "$(dirname "$0")/../../tools/dev.env"
# install-mac.sh and install-iphone.sh share a folder on the Mac: one at a time.
if [ -z "${ACORN_INSTALL_LOCK:-}" ] && command -v flock >/dev/null; then
  export ACORN_INSTALL_LOCK=1
  exec flock --close "${XDG_RUNTIME_DIR:-/tmp}/acorn-install.lock" "$0" "$@"
fi
[ -n "${ACORN_MAC_SLOT:-}" ] || exec "$(dirname "$0")/mac-slot.sh" "$0" "$@"
here="$(cd "$(dirname "$0")/.." && pwd)"
repo="$(git -C "$here" rev-parse --show-toplevel)"
mac="${ACORN_MAC:?Set ACORN_MAC to the ssh name of a Mac with Xcode}"
rev="$(git -C "$repo" rev-parse --short HEAD)"
remote="acorn-build/apps-install" # shared with install-mac.sh

phone="${ACORN_IPHONE:-}"
if [ -z "$phone" ]; then
  found="$(ssh "$mac" "xcrun devicectl list devices 2>/dev/null" | grep -E "iPhone" | grep -wE "available|connected" | grep -oE '[0-9A-F]{8}(-[0-9A-F]{4}){3}-[0-9A-F]{12}' || true)"
  [ "$(printf '%s\n' "$found" | grep -c .)" = 1 ] || { echo "Need exactly one reachable iPhone; set ACORN_IPHONE. Found: ${found:-none}" >&2; exit 1; }
  phone="$found"
fi
free="$(ssh "$mac" "df -m ~ | tail -1" | awk '{print $4}')"
[ "$free" -gt 3000 ] || { echo "Only $free MB are free on the Mac; the build needs about 3000." >&2; exit 1; }

echo "Building $rev for the iPhone"
ssh "$mac" "rm -rf ~/$remote.src && mkdir -p ~/$remote.src"
git -C "$repo" archive HEAD apple | ssh "$mac" "tar -x -C ~/$remote.src"
ssh "$mac" "mkdir -p ~/$remote && rsync -a --delete --exclude build/ ~/$remote.src/apple/ ~/$remote/ && rm -rf ~/$remote.src"

# $1: with the share sheet and the widgets (YES) or without them (NO).
build() {
  ssh "$mac" "export PATH=/opt/homebrew/bin:\$PATH ACORN_IOS_EXTENSIONS=$1; cd ~/$remote && xcodegen generate --quiet"
  ssh "$mac" "cd ~/$remote && Tools/gui-run.sh 'xcodebuild -project Acorn.xcodeproj -scheme Acorn-iOS -configuration Release \
    -derivedDataPath build/dd-ios-rel -clonedSourcePackagesDirPath build/packages -destination generic/platform=iOS -allowProvisioningUpdates ACORN_TELEMETRY_APP=${ACORN_TELEMETRY_APP:-} ACORN_TELEMETRY_NAMESPACE=${ACORN_TELEMETRY_NAMESPACE:-} build 2>&1 | grep -E \"error:|BUILD (SUCCEEDED|FAILED)\"'" || true
}
out="$(build YES | tee /dev/stderr)"
if ! grep -q "BUILD SUCCEEDED" <<<"$out"; then
  # Only a missing profile may lead to a build without them; a real error must stop here.
  grep -qE "No Accounts|No profiles for|Provisioning profile|requires a provisioning profile" <<<"$out" || exit 1
  echo
  echo "Apple does not know the share sheet and the widgets of the iPhone yet, so this build has none."
  echo "To get them, once: on the Mac open Xcode > Settings > Accounts, press +, sign in with the Apple"
  echo "account of the team in project.yml, and run this script again."
  echo
  build NO | tee /dev/stderr | grep -q "BUILD SUCCEEDED"
fi
ssh "$mac" "set -e
  # The phone sometimes refuses the first connection.
  for try in 1 2 3; do
    if xcrun devicectl device install app --device $phone ~/$remote/build/dd-ios-rel/Build/Products/Release-iphoneos/Acorn.app; then break; fi
    if [ \$try = 3 ]; then echo 'The iPhone could not be reached. Unlock it, keep it on Wi-Fi, and run this again.' >&2; exit 1; fi
    sleep 8
  done
  echo '$rev' > ~/acorn-build/installed-iphone.txt
  echo 'installed $rev on the iPhone'"
