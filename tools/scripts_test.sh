#!/usr/bin/env bash
set -euo pipefail
root="$(cd "$(dirname "$0")/.." && pwd)"
top="$(mktemp -d)"; trap 'rm -rf "$top"' EXIT
bad=0
check() { local name="$1"; shift; if "$@" >/dev/null 2>&1; then echo "ok   $name"; else echo "FAIL $name"; bad=1; fi; }
same() { [ "$1" = "$2" ]; }
export HOME="$top/home" GIT_CONFIG_NOSYSTEM=1; mkdir -p "$HOME" "$top/stubs" "$top/work"

cat > "$top/stubs/hcloud" <<'S'
#!/usr/bin/env bash
case "$2" in ip) echo "$3" ;; list) printf 'acorn-ann\nacorn-sam\n' ;; esac
S
cat > "$top/stubs/ssh" <<'S'
#!/usr/bin/env bash
case "$*" in *acorn-ann*) exit 1 ;; *"acorn backup"*) echo /var/lib/acorn/data/backups/x.acornbackup ;; esac
S
printf '#!/usr/bin/env bash\necho secret > "${!#}/x.acornbackup"\n' > "$top/stubs/scp"
chmod +x "$top/stubs/"*
hosting() { (cd "$top/work" && PATH="$top/stubs:$PATH" "$root/tools/hosting.sh" "$@"); }
file="$(hosting backup sam)"
check "a backup is not in the current folder" same "$(ls -A "$top/work")" ""
check "backup prints where the file is" test -s "$file"
check "only the owner can open the backups" same "$(stat -c %a "$HOME/acorn-hosting/backups")" 700
code=0; out="$(hosting update --all 2>&1)" || code=$?
check "an update that failed for one server fails" same "$code" 1
check "the other servers are updated all the same" grep -q "== sam" <<<"$out"

code="$top/code"; mkdir -p "$code/tools"; git -C "$code" init -q
cp "$root/tools/comments.py" "$code/tools/"; echo "an old one" > "$code/tools/comments-allowed.txt"
printf 'package a\n\n// an old one\nvar a = 1\n\n// the first\n// goes on\nvar b = 2\n\nvar c = 3 // the second\n' > "$code/a.go"
git -C "$code" add .
comments() { (cd "$code" && python3 tools/comments.py "$@"); }
refused() { ! comments "$@"; }
listed() { cat "$code/tools/comments-allowed.txt"; }
check "a new comment is refused" refused
check "a new comment in the next commit is refused" refused --staged
check "comments cannot be allowed all at once" refused --allow
check "a comment needs a reason" refused --allow a.go:6 " "
check "a line without a comment cannot be allowed" refused --allow a.go:4 "the library wants this"
check "nothing of that changed the list" same "$(listed)" "an old one"
check "one comment is allowed by any of its lines" comments --allow a.go:7 "the library wants this"
check "the list keeps the reason" same "$(listed)" "$(printf 'an old one\nthe first goes on\tthe library wants this')"
check "the other new comment is still refused" same "$(comments | grep -c '^a.go:')" 1
comments --allow a.go:10 "the server sends it so" >/dev/null
check "with both allowed the check passes" comments
check "the next commit needs the list too" refused --staged
git -C "$code" add .
check "with the list the next commit passes" comments --staged
printf 'package a\n' > "$code/a.go"; comments --tidy
check "tidying takes out what is gone" same "$(listed)" ""

skips="$top/skips"; mkdir -p "$skips/tools" "$skips/apple/AcornKit" "$skips/apple/AcornModules" "$skips/stubs"
cp "$root/tools/check.sh" "$skips/tools/"
cat > "$skips/stubs/swift" <<'S'
#!/usr/bin/env bash
[ "$1" = test ] || exit 0
echo "$PWD" | sed 's/.*Acorn/ran Acorn/' >> "$SWIFT_RUNS"
echo '➜ Suite "Pictures" skipped: "Set a folder"'
echo '➜ Test one() skipped: "Set a folder"'
echo '➜ Test two(_:) skipped.'
[[ "$PWD" != *AcornKit ]] || exit "${KIT_CODE:-0}"
S
chmod +x "$skips/stubs/swift"
swift_check() { (cd "$skips" && PATH="$skips/stubs:$PATH" SWIFT_RUNS="$skips/runs" tools/check.sh swift); }
out="$(swift_check)"
check "the Swift check says how many tests were skipped" grep -qx "  4 tests skipped" <<<"$out"
check "and which, with the reason" grep -qx "  2 × \"Set a folder\": one() one()" <<<"$out"
rm "$skips/runs"; code=0; KIT_CODE=1 swift_check >/dev/null || code=$?
check "AcornModules is tested when AcornKit failed, and the check fails" same "$code $(tr '\n' ' ' < "$skips/runs")" "1 ran AcornKit ran AcornModules "

counts="$top/counts"; mkdir -p "$counts/Tools" "$counts/AcornKit" "$counts/stubs"
cp "$root/apple/Tools/test.sh" "$counts/Tools/"
cat > "$counts/stubs/swift" <<'S'
#!/usr/bin/env bash
[ "$1" = test ] || exit 0
if [ "$2" = list ]; then printf 'K.Words/%s()\n' one two three four five; exit; fi
echo '◇ Test run started.'
if [[ "$*" == *--skip\ * ]]; then cat "$SWIFT_LOG"; exit "${SWIFT_CODE:-0}"; fi
echo '✔ Test run with 0 tests in 0 suites passed after 0.001 seconds.'
S
chmod +x "$counts/stubs/swift"
counting() { # counting <exit code of swift> <lines of its log…>
  printf '%s\n' "${@:2}" > "$counts/log"; code=0
  out="$(PATH="$counts/stubs:$PATH" SWIFT_LOG="$counts/log" SWIFT_CODE="$1" "$counts/Tools/test.sh" 2>&1)" || code=$?
}
says() { [ "$code" = "$1" ] && grep -qxF "$2" <<<"$out" && [ "$(tail -n 1 <<<"$out")" = "$3" ]; }
five='✔ Test run with 5 tests in 2 suites passed after 1.5 seconds.'
two='✔ Test run with 2 tests in 1 suite passed after 1.5 seconds.'
three='✔ Test run with 3 tests in 1 suite passed after 0.5 seconds.'
begin='◇ Test run started.'
broke='A test run broke off before its end: 0'
counting 0 "$five"
check "one end of a run counts" says 0 "5 of 5 tests ran or were skipped" "All passed"
counting 0 "$two" "$begin" 'Test run with 9 tests' "$three"
check "several ends of runs in one log count together" says 0 "5 of 5 tests ran or were skipped" "All passed"
check "and no run broke off" test "${out/broke off/}" = "$out"
counting 1 "$two" "$begin" '✘ Test run with 3 tests in 1 suite failed after 0.5 seconds with 1 issue.'
check "a failed run counts its tests and fails" says 1 "5 of 5 tests ran or were skipped" FAILED
for swift_code in 0 1; do
  counting $swift_code "$two" "$begin" '◇ Test three() started.'
  check "a run that broke off fails, also when swift ends with $swift_code" says 1 "2 of 5 tests ran or were skipped" FAILED
  check "and it says so" grep -qxF "$broke" <<<"$out"
done

if [ -e "$root/tools/ship.sh" ]; then # not part of the public copy
  ship="$top/ship"; repo="$ship/acorn"; copy="$ship/public"
  mkdir -p "$repo/tools" "$repo/apple/Tools" "$repo/apple/AcornKit" "$repo/apple/AcornModules" "$repo/docs/releases" "$ship/stubs"
  cp "$root/tools/ship.sh" "$repo/tools/"; cp "$root/apple/Tools/test.sh" "$repo/apple/Tools/"
  echo '    MARKETING_VERSION: "1.2.3"' > "$repo/apple/project.yml"
  echo words | tee "$repo/docs/PRIVACY.md" "$repo/docs/releases/1.2.3.md" "$repo/apple/AcornKit/file" "$repo/apple/AcornModules/file" >/dev/null
  echo dist > "$repo/.gitignore"
  cat > "$repo/tools/dev.env" <<S
export ACORN_MAC=mac.test ACORN_PUBLIC_CLONE="$copy" ACORN_GITHUB_USER=test
S
  cat > "$repo/tools/public-copy.sh" <<'S'
#!/usr/bin/env bash
cd "$1" && echo new >> file && git add file && git -c user.name=t -c user.email=t@example.com commit -qm new
S
  printf '#!/usr/bin/env bash\necho "$1" >> "%s/log"\n' "$ship" > "$repo/tools/release.sh"
  cat > "$repo/apple/Tools/remote.sh" <<S
#!/usr/bin/env bash
echo "swift tests of \$(git rev-parse HEAD)" >> "$ship/log"
cd "\$(dirname "\$0")/.." && bash -c "\$*"
S
  cat > "$ship/stubs/gh" <<'S'
#!/usr/bin/env bash
[[ "$*" != *"view v"* ]]
S
  cat > "$ship/stubs/swift" <<'S'
#!/usr/bin/env bash
[ "$1" = test ] || exit 0
modules=; [[ "$*" != *AcornModules* ]] || modules=1
if [ "$2" = list ]; then
  if [ -n "$modules" ]; then echo 'M.Sound/five()'; else printf '%s\n' 'K.Words/one()' 'U.SomePictures/two()' 'U.AcceptedPictures/three()' 'U.AccessibilityChecks/four()' 'U.ActionEditorTests/six()' 'U.NewBotSheetTests/nine()' 'U.OlderServerPictures/seven()' 'U.ScrollBarsThatAlwaysShow/eight()'; fi
  exit
fi
skips=(); for a in "$@"; do [ "${last:-}" != --skip ] || skips+=("$a"); last="$a"; done
if [ ${#skips[@]} -gt 0 ]; then # Swift Testing looks for the pattern in the name of the suite, too
  left=1; for s in "${skips[@]}"; do [[ ! U.AccessibilityChecks =~ $s ]] || left=; done
  [ -z "$left" ] || echo '➜ Suite "Accessibility checks" skipped: "Needs a program of its own"'
fi
case "$SWIFT_SAYS" in
  skip) [[ "$*" != *--skip\ * ]] || echo '➜ Test one() skipped: "GitHub has no key window"' ;;
  apart) [[ "$*" != *--skip\ * ]] || { echo '➜ Suite "System features, live" skipped.'; echo '➜ Test askGivesTheAnswer() skipped.'; } ;;
  uncompared) [[ "$*" != *AcceptedPictures/* ]] || printf 'Pictures: not compared, because\nLook at the app\n' ;;
  fail) [[ "$*" != *--skip\ * ]] || { echo '✘ Test one() recorded an issue at A.swift:1:1: Expectation failed'; bad=1; } ;;
  module) [ -z "$modules" ] || bad=1 ;;
  crash) [[ "$*" != *--skip\ * ]] || exit 0 ;;
esac
echo "✔ Test run with 1 test in 1 suite passed after 0.001 seconds."
exit "${bad:-0}"
S
  chmod +x "$repo/tools/"*.sh "$repo/apple/Tools/"*.sh "$ship/stubs/"*
  git -C "$repo" init -q -b main; git -C "$repo" add .; git -C "$repo" -c user.name=t -c user.email=t@example.com commit -qm one
  git init -q --bare -b main "$ship/origin"; git clone -q "$ship/origin" "$copy" 2>/dev/null
  mkdir "$copy/tools"; printf '#!/usr/bin/env bash\n' > "$copy/tools/check.sh"; chmod +x "$copy/tools/check.sh"; echo old > "$copy/file"
  git -C "$copy" checkout -q -B main; git -C "$copy" add .; git -C "$copy" -c user.name=t -c user.email=t@example.com commit -qm old; git -C "$copy" push -q origin main
  public() { git -C "$ship/origin" rev-parse main; }
  shipping() {
    : > "$ship/log"; code=0; before="$(public)"
    out="$(cd "$repo" && PATH="$ship/stubs:$top/stubs:$PATH" SWIFT_SAYS="$1" tools/ship.sh "${@:2}" 2>&1)" || code=$?
  }
  stopped() { [ "$code" != 0 ] && [ "$(public)" = "$before" ] && [ "$(cat "$ship/log")" = "swift tests of $(git -C "$repo" rev-parse main)" ]; }
  for what in nightly release; do
    for says in fail skip uncompared module crash; do
      shipping "$says" "$what"
      check "$what: nothing is built or public after Swift tests that say: $says" stopped
    done
    shipping pass "$what"
    check "$what: with all Swift tests passed it is public" same "$code $(tail -n +2 "$ship/log" | tr '\n' ' ')" "0 server apps sums publish "
    check "$what: and the public code is pushed" test "$(public)" != "$before"
  done
  shipping skip nightly
  check "it names the skipped test and its reason" grep -q 'Test one() skipped: "GitHub has no key window"' <<<"$out"
  shipping apart nightly
  check "a test that needs a live server is named and does not stop it" same "$code $(grep -c 'askGivesTheAnswer' <<<"$out")" "0 1"
  shipping skip nightly --build
  check "a build without publishing needs the tests too" stopped
  shipping pass nightly --no-tests
  check "there is no option to leave them out" same "$code $(cat "$ship/log")" "2 "
fi

if [ -e "$root/tools/public-copy.sh" ]; then # not part of the public copy itself
  copy() { ACORN_PRIVATE_WORDS="${words:-}" "$root/tools/public-copy.sh" "$1"; }
  mkdir "$top/other"; git -C "$top/other" init -q; echo work > "$top/other/file"
  code=0; copy "$top/other" 2>/dev/null || code=$?
  check "a repository that is no copy is refused" same "$code" 1
  check "and nothing in it is deleted" test -s "$top/other/file"
  copy "$top/copy" >/dev/null
  check "a copy is made" test -s "$top/copy/README.md"
  check "it can be made again" copy "$top/copy"
  echo edit >> "$top/copy/README.md"
  code=0; copy "$top/copy" 2>/dev/null || code=$?
  check "changes in a copy that are not committed are kept" same "$code-$(tail -1 "$top/copy/README.md")" 1-edit
  git -C "$top/copy" -c user.name=t -c user.email=t@example.com commit -qam old
  code=0; words='Acorn' copy "$top/copy" >/dev/null 2>&1 || code=$?
  check "a private word stops it before the copy changes" same "$code-$(tail -1 "$top/copy/README.md")" 1-edit
fi
exit $bad
