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
# shellcheck source=lib.sh
. "$(dirname "$0")/lib.sh"
take_install_lock "$@"
take_slot "$@"
rev="$(git -C "$repo" rev-parse --short HEAD)"
remote="acorn-build/apps-install" # shared with install-mac.sh

phone="${ACORN_IPHONE:-}"
if [ -z "$phone" ]; then
  found="$(ssh "$mac" "xcrun devicectl list devices 2>/dev/null" | grep -E "iPhone" | grep -wE "available|connected" | grep -oE '[0-9A-F]{8}(-[0-9A-F]{4}){3}-[0-9A-F]{12}' || true)"
  [ "$(printf '%s\n' "$found" | grep -c .)" = 1 ] || { echo "Need exactly one reachable iPhone; set ACORN_IPHONE. Found: ${found:-none}" >&2; exit 1; }
  phone="$found"
fi
need_space 3

echo "Building $rev for the iPhone"
send_head "$remote"
drop_old_modules "$remote/build/dd-ios-rel/Build/Products/Release-iphoneos"

# $1: with the share sheet and the widgets (YES) or without them (NO).
build() {
  ssh "$mac" "export PATH=/opt/homebrew/bin:\$PATH ACORN_IOS_EXTENSIONS=$1; cd ~/$remote && xcodegen generate --quiet"
  ssh "$mac" "cd ~/$remote && Tools/gui-run.sh 'xcodebuild -project Acorn.xcodeproj -scheme Acorn-iOS -configuration Release \
    -derivedDataPath build/dd-ios-rel -clonedSourcePackagesDirPath build/packages -destination generic/platform=iOS -allowProvisioningUpdates ACORN_TELEMETRY_APP=${ACORN_TELEMETRY_APP:-} ACORN_TELEMETRY_NAMESPACE=${ACORN_TELEMETRY_NAMESPACE:-} build 2>&1 | grep -E \"error:|BUILD (SUCCEEDED|FAILED)\"'" || true
}
out="$(build YES | tee /dev/stderr)"
if ! grep "BUILD SUCCEEDED" >/dev/null <<<"$out"; then
  # Only a missing profile may lead to a build without them; a real error must stop here.
  grep -qE "No Accounts|No profiles for|Provisioning profile|requires a provisioning profile" <<<"$out" || exit 1
  echo
  echo "Apple does not know the share sheet and the widgets of the iPhone yet, so this build has none."
  echo "To get them, once: on the Mac open Xcode > Settings > Accounts, press +, sign in with the Apple"
  echo "account of the team in project.yml, and run this script again."
  echo
  build NO | tee /dev/stderr | grep "BUILD SUCCEEDED" >/dev/null
fi
# A copy without what only a debugger or a compiler needs, signed again with the same rights.
ssh "$mac" "cd ~/$remote && Tools/gui-run.sh 'rm -rf build/slim-ios && mkdir -p build/slim-ios && ditto build/dd-ios-rel/Build/Products/Release-iphoneos/Acorn.app build/slim-ios/Acorn.app \
  && Tools/slim-app.sh build/slim-ios/Acorn.app && Tools/slim-app.sh --sign \"Apple Development\" build/slim-ios/Acorn.app'"
ssh "$mac" "set -e
  # The phone sometimes refuses the first connection.
  for try in 1 2 3; do
    if xcrun devicectl device install app --device $phone ~/$remote/build/slim-ios/Acorn.app; then break; fi
    if [ \$try = 3 ]; then echo 'The iPhone could not be reached. Unlock it, keep it on Wi-Fi, and run this again.' >&2; exit 1; fi
    sleep 8
  done
  echo '$rev' > ~/acorn-build/installed-iphone.txt
  echo 'installed $rev on the iPhone'"
