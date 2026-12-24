#!/usr/bin/env bash
# Builds a signed Release of the committed HEAD and installs it as
# /Applications/Acorn.app on the Mac. Uncommitted work in the checkout (also
# other sessions' work in progress) is not part of the build.
#
#   apple/Tools/install-mac.sh
#
# The running app is quit and the new one opened in the background (no
# window comes to the front, focus stays where it is). The app it replaces
# is kept as ~/acorn-build/Acorn-previous.app.
#
# Built only for the kind of chip that Mac has: half the build and half the
# space. ACORN_ALL_CHIPS=1 builds for Apple and Intel chips. The release for
# other people (release-apps.sh) always has both.
#
# Env: ACORN_MAC (ssh name of a Mac with Xcode), ACORN_ALL_CHIPS.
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
remote="acorn-build/apps-install"
archs="$(ssh "$mac" uname -m)"
[ -z "${ACORN_ALL_CHIPS:-}" ] || archs="arm64 x86_64"

echo "Building $rev for $mac ($archs)"
ssh "$mac" "rm -rf ~/$remote.src && mkdir -p ~/$remote.src"
git -C "$repo" archive HEAD apple | ssh "$mac" "tar -x -C ~/$remote.src"
ssh "$mac" "mkdir -p ~/$remote && rsync -a --delete --exclude build/ ~/$remote.src/apple/ ~/$remote/ && rm -rf ~/$remote.src \
  && export PATH=/opt/homebrew/bin:\$PATH && cd ~/$remote && xcodegen generate --quiet"

# Signing needs the login keychain, which only the GUI session can reach.
ssh "$mac" "cd ~/$remote && Tools/gui-run.sh 'xcodebuild -project Acorn.xcodeproj -scheme Acorn-macOS -configuration Release \
  -derivedDataPath build/dd-rel -clonedSourcePackagesDirPath build/packages -destination generic/platform=macOS \
  \"ARCHS=$archs\" ACORN_TELEMETRY_APP=${ACORN_TELEMETRY_APP:-} ACORN_TELEMETRY_NAMESPACE=${ACORN_TELEMETRY_NAMESPACE:-} build 2>&1 | grep -E \"error:|BUILD (SUCCEEDED|FAILED)\"'" \
  | tee /dev/stderr | grep -q "BUILD SUCCEEDED"

ssh "$mac" "set -e
  app=~/$remote/build/dd-rel/Build/Products/Release/Acorn.app
  codesign --verify --deep --strict \"\$app\"
  running=0
  if pgrep -f '/Applications/Acorn.app/Contents/MacOS/Acorn' >/dev/null; then
    running=1
    osascript -e 'tell application id \"app.acorn.mac\" to quit' 2>/dev/null || pkill -f '/Applications/Acorn.app/Contents/MacOS/Acorn' || true
    for i in \$(seq 1 20); do pgrep -f '/Applications/Acorn.app/Contents/MacOS/Acorn' >/dev/null || break; sleep 0.5; done
    pkill -f '/Applications/Acorn.app/Contents/MacOS/Acorn' || true
  fi
  rm -rf ~/acorn-build/Acorn-previous.app
  [ -d /Applications/Acorn.app ] && mv /Applications/Acorn.app ~/acorn-build/Acorn-previous.app
  ditto \"\$app\" /Applications/Acorn.app
  # The share sheet and the widgets come from the installed app only. The
  # system also finds those in the build folder and in the app that was
  # replaced, and would offer Acorn twice.
  lsreg=/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister
  for old in \"\$app\" ~/acorn-build/Acorn-previous.app; do
    find \"\$old/Contents/PlugIns\" -maxdepth 1 -name '*.appex' -exec pluginkit -r {} \; 2>/dev/null || true
    \$lsreg -u \"\$old\" 2>/dev/null || true
  done
  \$lsreg -f /Applications/Acorn.app || true
  echo '$rev' > ~/acorn-build/installed-mac.txt
  if [ \$running = 1 ]; then open -g /Applications/Acorn.app; fi
  echo \"installed $rev (was running: \$running)\""
