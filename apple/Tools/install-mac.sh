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
# shellcheck source=lib.sh
. "$(dirname "$0")/lib.sh"
take_install_lock "$@"
take_slot "$@"
rev="$(git -C "$repo" rev-parse --short HEAD)"
remote="acorn-build/apps-install"
archs="$(ssh "$mac" uname -m)"
chip="$archs"
[ -z "${ACORN_ALL_CHIPS:-}" ] || { archs="arm64 x86_64"; chip=""; }
need_space 3

echo "Building $rev for $mac ($archs)"
send_head "$remote"
drop_old_modules "$remote/build/dd-rel/Build/Products/Release"
ssh "$mac" "export PATH=/opt/homebrew/bin:\$PATH && cd ~/$remote && xcodegen generate --quiet"

# Signing needs the login keychain, which only the GUI session can reach.
ssh "$mac" "cd ~/$remote && Tools/gui-run.sh 'xcodebuild -project Acorn.xcodeproj -scheme Acorn-macOS -configuration Release \
  -derivedDataPath build/dd-rel -clonedSourcePackagesDirPath build/packages -destination generic/platform=macOS \
  \"ARCHS=$archs\" ACORN_TELEMETRY_APP=${ACORN_TELEMETRY_APP:-} ACORN_TELEMETRY_NAMESPACE=${ACORN_TELEMETRY_NAMESPACE:-} build 2>&1 | grep -E \"error:|BUILD (SUCCEEDED|FAILED)\"'" \
  | tee /dev/stderr | grep "BUILD SUCCEEDED" >/dev/null

# A copy without what only a debugger or a compiler needs; the build folder stays as it is.
ssh "$mac" "cd ~/$remote && Tools/gui-run.sh 'rm -rf build/slim && mkdir -p build/slim && ditto build/dd-rel/Build/Products/Release/Acorn.app build/slim/Acorn.app \
  && Tools/slim-app.sh build/slim/Acorn.app $chip && Tools/slim-app.sh --sign \"Apple Development\" build/slim/Acorn.app'"

ssh "$mac" "set -e
  built=~/$remote/build/dd-rel/Build/Products/Release/Acorn.app
  app=~/$remote/build/slim/Acorn.app
  codesign --verify --deep --strict \"\$app\"
  # The copy can fail (a full disk), so the old app stays until it is complete.
  new=/Applications/.Acorn-new.app
  rm -rf \"\$new\"
  ditto \"\$app\" \"\$new\" || { rm -rf \"\$new\"; echo 'The new app could not be copied to /Applications.' >&2; exit 1; }
  running=0
  if pgrep -f '/Applications/Acorn.app/Contents/MacOS/Acorn' >/dev/null; then
    running=1
    osascript -e 'tell application id \"app.acorn.mac\" to quit' 2>/dev/null || pkill -f '/Applications/Acorn.app/Contents/MacOS/Acorn' || true
    for i in \$(seq 1 20); do pgrep -f '/Applications/Acorn.app/Contents/MacOS/Acorn' >/dev/null || break; sleep 0.5; done
    pkill -f '/Applications/Acorn.app/Contents/MacOS/Acorn' || true
  fi
  rm -rf ~/acorn-build/Acorn-previous.app
  [ ! -d /Applications/Acorn.app ] || mv /Applications/Acorn.app ~/acorn-build/Acorn-previous.app
  mv \"\$new\" /Applications/Acorn.app
  # The share sheet and the widgets come from the installed app only. The
  # system also finds those in the build folder and in the app that was
  # replaced, and would offer Acorn twice.
  lsreg=/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister
  for old in \"\$built\" \"\$app\" ~/acorn-build/Acorn-previous.app; do
    find \"\$old/Contents/PlugIns\" -maxdepth 1 -name '*.appex' -exec pluginkit -r {} \; 2>/dev/null || true
    \$lsreg -u \"\$old\" 2>/dev/null || true
  done
  \$lsreg -f /Applications/Acorn.app || true
  echo '$rev' > ~/acorn-build/installed-mac.txt
  if [ \$running = 1 ]; then open -g /Applications/Acorn.app; fi
  echo \"installed $rev (was running: \$running)\""
