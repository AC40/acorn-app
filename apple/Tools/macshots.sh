#!/usr/bin/env bash
set -euo pipefail
# shellcheck source=lib.sh
. "$(dirname "$0")/lib.sh"
take_slot "$@"
script="$1"; out="$2"
remote="${ACORN_REMOTE_DIR:-acorn-build/apps-shots}"
need_space 3
send_tree "$remote"
scp -q "$script" "$mac:$remote/shots.jsonl"
for f in ${ACORN_SHOT_FILES:-}; do scp -q "$(dirname "$script")/$f" "$mac:$remote/"; done
tool="MacShots-$(basename "$remote")"
keep=""; [ -n "${ACORN_KEEP:-}" ] && keep="../build/unsent"
url="${ACORN_DEV_URL:?Set ACORN_DEV_URL to the address of the test server, without a port}:${ACORN_TEST_PORT:-7777}"; token="acorn-build/uicheck.token"
if [ -n "${ACORN_TEST_PORT:-}" ]; then
  token="$remote/test.token"
  scp -q "$HOME/.acorn-test/srv-$ACORN_TEST_PORT/token" "$mac:$token"
fi
ssh "$mac" "cd ~/$remote/AcornKit && rm -rf ~/$remote/shots-out && { swift build --product MacShots >../build/macshots.log 2>&1 || { grep -E 'error' ../build/macshots.log | sort -u | head -20; echo 'BUILD FAILED'; exit 1; }; } && ln -f .build/debug/MacShots .build/debug/$tool && \
  find .build/debug/ -maxdepth 1 -name '*.lproj' -exec rm -rf {} + && { [ -z '${ACORN_LANG:-}' ] || xcrun xcstringstool compile ../Apps/Texts/Localizable.xcstrings --output-directory .build/debug; } && \
  ACORN_URL=$url ACORN_TOKEN=\$(cat ~/$token) ACORN_UNSENT=$keep perl -e 'alarm(shift); exec @ARGV' ${ACORN_SHOT_LIMIT:-600} .build/debug/$tool ../shots.jsonl ~/$remote/shots-out ${ACORN_LANG:+-AppleLanguages '(${ACORN_LANG:-})'}" && code=0 || code=$?
mkdir -p "$out"
[ "$code" = 0 ] || ssh "$mac" "test -d $remote/shots-out" || exit "$code"
rsync -az "$mac:$remote/shots-out/" "$out/"
exit "$code"
