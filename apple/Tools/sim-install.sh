#!/usr/bin/env bash
# Build the iOS app for the simulator on the Mac and install it on a booted
# simulator. No signing, no window, no input on the Mac.
#
#   apple/Tools/sim-install.sh [simulator-udid]
#
# Env: ACORN_REMOTE_DIR (default acorn-build/apps-sim). Launch and drive the
# app with the T3 device tools afterwards.
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
udid="${1:-BCA038D9-8575-4B3B-9DD0-43DC0EB2F934}"
export ACORN_REMOTE_DIR="${ACORN_REMOTE_DIR:-acorn-build/apps-sim}"
"$here/remote.sh" "set -o pipefail; xcodebuild -project Acorn.xcodeproj -scheme Acorn-iOS -configuration Debug \
  -destination 'id=$udid' -derivedDataPath build/dd-sim CODE_SIGN_IDENTITY=- CODE_SIGN_STYLE=Manual DEVELOPMENT_TEAM= build 2>&1 \
  | grep -E 'error:|warning: unre|BUILD (SUCCEEDED|FAILED)' | grep -v '^ld: warning' | head -60 \
  && xcrun simctl install $udid build/dd-sim/Build/Products/Debug-iphonesimulator/Acorn.app && echo INSTALLED"
