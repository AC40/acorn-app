#!/bin/zsh
set -u
cd "$(dirname "$0")/../AcornKit"
complete=0
case "${1:-}" in --complete) complete=1 ;; "") ;; *) echo "usage: test.sh [--complete]" >&2; exit 2 ;; esac
jobs="${ACORN_TEST_JOBS:-4}"
pictures='(Snapshots|Pictures)/'
alone=(AcceptedPictures AccessibilityChecks ActionEditorTests NewBotSheetTests OlderServerPictures ScrollBarsThatAlwaysShow)
needs_a_live_server='Suite "System features, live"|Test (aSharedFileReachesTheBotAndIsRead|askGivesTheAnswer|theWidgetsGetTheRealThing)\(\)'
needs_a_german_program='Suite "Pictures in German"|Test (germanAndEnglishWordsFindASetting|germanScreens|germanQuickMessage)\(\)'
export ACORN_SNAPSHOT_DIR="${ACORN_SNAPSHOT_DIR:-/tmp/acorn-snapshots}"
logs="$(mktemp -d)"; trap 'rm -rf "$logs"' EXIT

swift build --build-tests 2>&1 | tail -3
[ "${pipestatus[1]}" = 0 ] || exit 1
swift test list --skip-build 2>/dev/null > "$logs/list" || exit 1
all=$(grep -c . "$logs/list")
failed=0
if (( complete )); then
  swift test list --package-path ../AcornModules --disable-keychain 2>/dev/null > "$logs/list-modules" || { echo "AcornModules does not build"; exit 1; }
  all=$((all + $(grep -c . "$logs/list-modules")))
  swift test --package-path ../AcornModules --skip-build --disable-keychain > "$logs/modules.log" 2>&1 || failed=1
fi

names=("${(@f)$(grep -E "$pictures" "$logs/list" | grep -vE "(${(j:|:)alone})/" | sed -e 's/^[^.]*\.//' -e 's/(.*//')}")
swift test --skip-build --ignore-lock --skip "$pictures" --skip "\.(${(j:|:)alone})(/|\$)" > "$logs/0.log" 2>&1 & pids=($!)
for name in $alone; do
  TZ=Europe/Berlin ACORN_ALONE=1 swift test --skip-build --ignore-lock --filter "$name/" > "$logs/$name.log" 2>&1 & pids+=($!)
done
for i in {1..$jobs}; do
  mine=()
  for ((n = i; n <= $#names; n += jobs)); do mine+=("${names[n]}"); done
  (( $#mine )) || continue
  swift test --skip-build --ignore-lock --filter "\.(${(j:|:)mine})\(" > "$logs/$i.log" 2>&1 & pids+=($!)
done
for p in $pids; do wait $p || failed=1; done

ran=0
for log in "$logs"/*.log; do
  for n in $(sed -nE 's/^.*Test run with ([0-9]+) tests? .*(passed|failed) after .*$/\1/p' "$log"); do ran=$((ran + n)); done
  (( $(grep -cE 'Test run started\.$' "$log") <= $(grep -cE 'Test run with [0-9]+ tests? .*(passed|failed) after ' "$log") )) || echo "A test run broke off before its end: ${log:t:r}"
  awk '/recorded an issue|(Test|Suite) .* failed after|Fatal error/ { print; words = /Issue recorded$/; next } words { print; words = 0 }' "$log"
  sed -n '/^Pictures: not compared/,/^Look at/p' "$log"
done
skips="$(cat "$logs"/*.log | grep -oE '(Test|Suite) .+ skipped(\.|: ".*)$' | sort -u)"
apart="$(grep -E "^($needs_a_live_server|$needs_a_german_program) skipped" <<<"$skips")"
skipped="$(grep -vE "^($needs_a_live_server|$needs_a_german_program) skipped" <<<"$skips" | grep .)"
[ -z "$apart" ] || { echo "Not part of this run, they need a live server or a German program:"; sed 's/^/  /' <<<"$apart"; }
[ -z "$skipped" ] || { echo "Skipped:"; sed 's/^/  /' <<<"$skipped"; }
if (( complete )); then
  [ -z "$skipped" ] || { echo "A complete run may not skip a test."; failed=1; }
  ! grep -q '^Pictures: not compared' "$logs"/*.log || { echo "A complete run has to compare the accepted pictures."; failed=1; }
fi
echo "$ran of $all tests ran or were skipped"
[ "$failed" = 0 ] && [ "$ran" -ge "$all" ] && echo "All passed" || { echo "FAILED"; exit 1; }
