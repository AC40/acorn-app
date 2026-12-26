#!/bin/zsh
# All Swift tests of AcornKit, on a Mac, several at a time:
#
#   apple/Tools/test.sh              build, then every test
#   ACORN_TEST_JOBS=8 apple/Tools/test.sh
#   ACORN_REMOTE_DIR=acorn-build/apps-mine apple/Tools/remote.sh Tools/test.sh
#
# The pictures are drawn one after another in one program, because they share
# its settings, and each one waits until its view rests. So they get some
# programs of their own; the rest runs in one more. Their suites have names that
# end in Snapshots or Pictures, and `swift test` alone leaves them out: they are
# drawn into ACORN_SNAPSHOT_DIR (here: /tmp/acorn-snapshots). The numbers at the
# end are compared with the list of all tests.
#
# The accepted pictures (see pictures.sh) and the checks of accessibility change
# the theme and the text size, so each gets a program where nothing else runs.
set -u
cd "$(dirname "$0")/../AcornKit"
jobs="${ACORN_TEST_JOBS:-4}"
pictures='(Snapshots|Pictures)/'
alone=(AcceptedPictures AccessibilityChecks)
export ACORN_SNAPSHOT_DIR="${ACORN_SNAPSHOT_DIR:-/tmp/acorn-snapshots}"
logs="$(mktemp -d)"; trap 'rm -rf "$logs"' EXIT

swift build --build-tests 2>&1 | tail -3
[ "${pipestatus[1]}" = 0 ] || exit 1
swift test list --skip-build 2>/dev/null > "$logs/list" || exit 1
all=$(grep -c . "$logs/list")

names=("${(@f)$(grep -E "$pictures" "$logs/list" | grep -vE "(${(j:|:)alone})/" | sed -e 's/^[^.]*\.//' -e 's/(.*//')}")
swift test --skip-build --ignore-lock --skip "$pictures" --skip "(${(j:|:)alone})/" > "$logs/0.log" 2>&1 & pids=($!)
for name in $alone; do
  TZ=Europe/Berlin ACORN_ALONE=1 swift test --skip-build --ignore-lock --filter "$name/" > "$logs/$name.log" 2>&1 & pids+=($!)
done
for i in {1..$jobs}; do
  mine=()
  for ((n = i; n <= $#names; n += jobs)); do mine+=("${names[n]}"); done
  (( $#mine )) || continue
  swift test --skip-build --ignore-lock --filter "\.(${(j:|:)mine})\(" > "$logs/$i.log" 2>&1 & pids+=($!)
done
failed=0
for p in $pids; do wait $p || failed=1; done

ran=0
for log in "$logs"/*.log; do
  n=$(grep -oE "Test run with [0-9]+ test" "$log" | grep -oE "[0-9]+" | head -1); ran=$((ran + ${n:-0}))
  # The words of `Issue.record` stand on the line after.
  awk '/recorded an issue|(Test|Suite) .* failed after|Fatal error/ { print; words = /Issue recorded$/; next } words { print; words = 0 }' "$log"
  sed -n '/^Pictures: not compared/,/^Look at/p' "$log"
done
echo "$ran of $all tests ran"
[ "$failed" = 0 ] && [ "$ran" -ge "$all" ] && echo "All passed" || { echo "FAILED"; exit 1; }
