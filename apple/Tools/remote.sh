#!/usr/bin/env bash
# Sync apple/ to the Mac and run a command there.
#
#   apple/Tools/remote.sh 'xcodebuild ...'
#
# Env: ACORN_MAC (ssh name of a Mac with Xcode), ACORN_REMOTE_DIR (default ~/acorn-build/apps-<branch>),
# ACORN_IOS_EXTENSIONS (default YES: the iPhone's share sheet and widgets, see project.yml).
set -euo pipefail
# shellcheck source=/dev/null
[ ! -f "$(dirname "$0")/../../tools/dev.env" ] || . "$(dirname "$0")/../../tools/dev.env"
[ -n "${ACORN_MAC_SLOT:-}" ] || exec "$(dirname "$0")/mac-slot.sh" "$0" "$@"
here="$(cd "$(dirname "$0")/.." && pwd)"
mac="${ACORN_MAC:?Set ACORN_MAC to the ssh name of a Mac with Xcode}"
branch="$(git -C "$here" rev-parse --abbrev-ref HEAD | tr '/' '-')"
remote="${ACORN_REMOTE_DIR:-acorn-build/apps-$branch}"
# A full disk breaks builds halfway with confusing errors: stop early instead.
free="$(ssh "$mac" "mkdir -p ~/$remote; df -g ~ | awk 'NR==2 {print \$4}'")"
if [ "${free:-0}" -lt "${ACORN_MAC_MIN_FREE_GB:-5}" ]; then
  echo "The Mac has only ${free} GB free. Delete build/ and .build/ in your own ~/$remote folder, or wait for other builds." >&2
  exit 1
fi
rsync -az --delete \
  --exclude '.build/' --exclude 'build/' --exclude 'DerivedData/' --exclude '*.xcodeproj/' \
  --exclude 'Screenshots/' --exclude '.swiftpm/' \
  "$here/" "$mac:$remote/"
# The sync deletes files XcodeGen generates (Info.plist, entitlements), so regenerate.
ssh "$mac" "export PATH=/opt/homebrew/bin:\$PATH; export ACORN_IOS_EXTENSIONS=${ACORN_IOS_EXTENSIONS:-YES}; cd ~/$remote && xcodegen generate --quiet"
if [ $# -gt 0 ]; then
  ssh "$mac" "export PATH=/opt/homebrew/bin:\$PATH; cd ~/$remote && $*"
fi
