#!/usr/bin/env bash
# The accepted pictures of the shared parts and main screens
# (AcornKit/Tests/AcornUISnapshotTests/Accepted).
#
#   apple/Tools/pictures.sh          compare them with what the app draws now
#   apple/Tools/pictures.sh accept   take what the app draws now as right
#
# For each picture that differs, build/snapshots/macos/differences has a file with
# accepted, new and difference side by side, also after "accept": look at them
# before you commit. On Linux the work is done on the Mac (remote.sh), and the
# pictures come back.
set -euo pipefail
apple="$(cd "$(dirname "$0")/.." && pwd)"
job="${1:-check}"
case "$job" in check|accept) ;; *) sed -n '2,13s/^# \{0,1\}//p' "$0"; exit 2;; esac
accepted=AcornKit/Tests/AcornUISnapshotTests/Accepted
seen=build/snapshots/macos/differences

if [ "$(uname)" != Darwin ]; then
  # shellcheck source=/dev/null
  [ ! -f "$apple/../tools/dev.env" ] || . "$apple/../tools/dev.env"
  export ACORN_REMOTE_DIR="${ACORN_REMOTE_DIR:-acorn-build/apps-$(git -C "$apple" rev-parse --abbrev-ref HEAD | tr '/' '-')}"
  status=0
  "$apple/Tools/remote.sh" "Tools/pictures.sh $job" || status=$?
  mkdir -p "$apple/$seen"
  rsync -a --delete "${ACORN_MAC:?Set ACORN_MAC to the ssh name of a Mac with Xcode}:$ACORN_REMOTE_DIR/$seen/" "$apple/$seen/" 2>/dev/null || true
  if [ "$job" = accept ] && [ "$status" = 0 ]; then rsync -a --delete "$ACORN_MAC:$ACORN_REMOTE_DIR/$accepted/" "$apple/$accepted/"; fi
  exit "$status"
fi

cd "$apple/AcornKit"
mkdir -p "$apple/$seen"
swift build --build-tests 2>&1 | tail -3
# One time zone, so that the times in the pictures are the same everywhere.
TZ=Europe/Berlin ACORN_ALONE=1 ACORN_PICTURES="$job" ACORN_SNAPSHOT_DIR="${ACORN_SNAPSHOT_DIR:-$apple/build/snapshots}" \
  swift test --skip-build --disable-keychain --filter 'AcceptedPictures/' 2>&1 | grep -vE '^(◇|✔|Test Suite|\[|.*Executed 0 tests)'
