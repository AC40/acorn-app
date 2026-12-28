#!/usr/bin/env bash
set -euo pipefail
# shellcheck source=lib.sh
. "$(dirname "$0")/lib.sh"
udid="${1:-${ACORN_SIMULATOR:?Name a simulator of the Mac (xcrun simctl list devices)}}"
export ACORN_REMOTE_DIR="${ACORN_REMOTE_DIR:-acorn-build/apps-sim}"
"$here/Tools/remote.sh" "set -o pipefail; xcodebuild -project Acorn.xcodeproj -scheme Acorn-iOS -configuration Debug \
  -destination 'id=$udid' -derivedDataPath build/dd-sim CODE_SIGN_IDENTITY=- CODE_SIGN_STYLE=Manual DEVELOPMENT_TEAM= build 2>&1 \
  | grep -E 'error:|warning: unre|BUILD (SUCCEEDED|FAILED)' | grep -v '^ld: warning' | head -60 \
  && xcrun simctl install $udid build/dd-sim/Build/Products/Debug-iphonesimulator/Acorn.app && echo INSTALLED"
