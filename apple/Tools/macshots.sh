#!/usr/bin/env bash
# Off-screen pictures of the real Mac UI against the live server (no input on
# the user's screen, no pointer, no focus change). See AcornKit/Tools/MacShots.
#
#   apple/Tools/macshots.sh script.jsonl local-outdir
#
# ACORN_TEST_PORT=78xx uses the scratch server of tools/testserver.sh instead.
#
# ACORN_FLAT=1 draws the main window without the system's sidebar and toolbar:
# for a Mac whose screen is locked, where those come out black.
#
# Other files in the script's folder (pictures to paste or drop) go along with
# ACORN_SHOT_FILES="a.png b.txt". ACORN_KEEP=1 keeps unsent messages for the
# next run.
#
# Needs ~/acorn-build/uicheck.token on the Mac (a paired "UI check" device).
set -euo pipefail
# shellcheck source=/dev/null
[ ! -f "$(dirname "$0")/../../tools/dev.env" ] || . "$(dirname "$0")/../../tools/dev.env"
[ -n "${ACORN_MAC_SLOT:-}" ] || exec "$(dirname "$0")/mac-slot.sh" "$0" "$@"
here="$(cd "$(dirname "$0")/.." && pwd)"
script="$1"; out="$2"
remote="${ACORN_REMOTE_DIR:-acorn-build/apps-shots}"
mac="${ACORN_MAC:?Set ACORN_MAC to the ssh name of a Mac with Xcode}"
ssh "$mac" "mkdir -p ~/$remote/build"
rsync -az --delete --exclude '.build/' --exclude 'build/' --exclude '*.xcodeproj/' --exclude 'Screenshots/' --exclude '.swiftpm/' \
  "$here/" "$mac:$remote/"
scp -q "$script" "$mac:$remote/shots.jsonl"
for f in ${ACORN_SHOT_FILES:-}; do scp -q "$(dirname "$script")/$f" "$mac:$remote/"; done
# Settings (theme, light or dark) belong to the name of the program: with one
# name per folder, the runs of several agents do not change each other's look.
tool="MacShots-$(basename "$remote")"
keep=""; [ -n "${ACORN_KEEP:-}" ] && keep="../build/unsent"
url="${ACORN_DEV_URL:?Set ACORN_DEV_URL to the address of the test server, without a port}:7777"; token="acorn-build/uicheck.token"
if [ -n "${ACORN_TEST_PORT:-}" ]; then
  url="${ACORN_DEV_URL:?Set ACORN_DEV_URL to the address of the test server, without a port}:$ACORN_TEST_PORT"; token="$remote/test.token"
  scp -q "$HOME/.acorn-test/srv-$ACORN_TEST_PORT/token" "$mac:$token"
fi
ssh "$mac" "cd ~/$remote/AcornKit && rm -rf ~/$remote/shots-out && { swift build --product MacShots >../build/macshots.log 2>&1 || { grep -E 'error' ../build/macshots.log | sort -u | head -20; echo 'BUILD FAILED'; exit 1; }; } && ln -f .build/debug/MacShots .build/debug/$tool && \
  ACORN_FLAT=${ACORN_FLAT:-} ACORN_URL=$url ACORN_TOKEN=\$(cat ~/$token) ACORN_UNSENT=$keep perl -e 'alarm(shift); exec @ARGV' ${ACORN_SHOT_LIMIT:-600} .build/debug/$tool ../shots.jsonl ~/$remote/shots-out"
mkdir -p "$out"
rsync -az "$mac:$remote/shots-out/" "$out/"
