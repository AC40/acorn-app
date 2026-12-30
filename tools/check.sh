#!/usr/bin/env bash
# All checks of the code, at the same time. GitHub runs the same script
# (deploy/github/workflows/checks.yml).
#
#   tools/check.sh                everything; the Swift tests only on a Mac, the
#                                 tests of the scripts only on Linux
#   tools/check.sh lint secrets   only these: go, scripts, lint, secrets, swift
#
#   go       the tests of the server
#   scripts  the tests of the installer, of hosting.sh and public-copy.sh, and of
#            the relay for feedback (it needs Node.js)
#   lint     golangci-lint, gofmt, ruff, shellcheck, actionlint, and that
#            every text of the apps has its translations (apple/Tools/texts.py)
#            and that nobody added a comment to the code (tools/comments.py)
#   secrets  gitleaks: keys and passwords in the files of the repository
#   swift    build and tests of AcornKit and AcornModules
#
# The programs for lint and secrets are downloaded once, in fixed versions with
# checksums (tools/check-tools.txt), to ~/.cache/acorn-checks. To run "swift"
# from Linux: apple/Tools/remote.sh 'cd AcornKit && swift test --disable-keychain'
set -euo pipefail
cd "$(dirname "$0")/.."
tmp="$(mktemp -d)"; trap 'rm -rf "$tmp"' EXIT
bin="${XDG_CACHE_HOME:-$HOME/.cache}/acorn-checks"
system="$(uname -s | tr '[:upper:]' '[:lower:]')-$(uname -m | sed 's/x86_64/amd64/; s/aarch64/arm64/')"

tool() { # tool <name>: prints its path, after a download when it is not there
  local url sum file dir
  read -r url sum < <(awk -v n="$1" -v s="$system" '$1 == n && $2 == s { print $3, $4 }' tools/check-tools.txt) || { echo "There is no $1 for $system in tools/check-tools.txt." >&2; return 1; }
  file="$bin/$1-${sum:0:12}"
  if [ ! -x "$file" ]; then
    dir="$(mktemp -d "$tmp/tool.XXXXXX")"; mkdir -p "$bin"
    curl -fsSL --retry 3 "$url" -o "$dir/archive" || return 1
    [ "$( (sha256sum "$dir/archive" 2>/dev/null || shasum -a 256 "$dir/archive") | cut -d' ' -f1)" = "$sum" ] || { echo "The download of $1 has a wrong checksum." >&2; return 1; }
    mkdir "$dir/out"; tar -xzf "$dir/archive" -C "$dir/out" || return 1
    cp "$(find "$dir/out" -type f -name "$1" | head -n 1)" "$file.$$" && mv "$file.$$" "$file" || return 1
  fi
  echo "$file"
}

go_tests() { (cd server && go test ./...); }
installer() { tools/install_test.sh; }
hosting() { tools/scripts_test.sh; }
relay() { (cd feedback && node --test); }
golangci() { local t; t="$(tool golangci-lint)" && (cd server && "$t" run --timeout 10m ./...); }
format() { local bad; bad="$(gofmt -l server)" && [ -z "$bad" ] || { echo "Run gofmt -w on:"; echo "$bad"; return 1; }; }
python() { local t; t="$(tool ruff)" && "$t" check --output-format concise .; }
texts() { python3 apple/Tools/texts.py; }
comments() { python3 tools/comments.py; }
shell() { # zsh scripts are out: shellcheck cannot read them
  local t files; t="$(tool shellcheck)" || return 1
  files="$(git ls-files '*.sh' | while read -r f; do head -n 1 "$f" | grep -E '^#!.*[ /](ba)?sh' >/dev/null && echo "$f"; done)"
  echo "$files" | tr '\n' '\0' | xargs -0 "$t" --severity=warning -x -P SCRIPTDIR
}
workflows() { local t s; t="$(tool actionlint)" && s="$(tool shellcheck)" && git ls-files -z '*/workflows/*.yml' | xargs -0 "$t" -shellcheck "$s" -pyflakes=; }
secrets() { # only what is in the repository: other files here can hold real keys
  local t; t="$(tool gitleaks)" || return 1
  mkdir "$tmp/files"; git ls-files -z | while IFS= read -r -d '' f; do [ ! -f "$f" ] || printf '%s\0' "$f"; done | xargs -0 tar -cf - | tar -xf - -C "$tmp/files"
  (cd "$tmp/files" && "$t" dir . --no-banner --redact --verbose)
}
swift_tests() { # the small Macs of GitHub: all at once, tests of the screen wait for each other until they time out
  local one=(); [ -z "${CI:-}" ] || one=(--no-parallel)
  local failed=0
  (cd apple/AcornKit && swift build --target AcornUI && swift test --disable-keychain ${one[@]+"${one[@]}"}) || failed=1
  (cd apple/AcornModules && swift test --disable-keychain ${one[@]+"${one[@]}"}) || failed=1
  return $failed
}

parts=()
[ $# -gt 0 ] || { set -- go lint secrets; if [ "$(uname -s)" = Darwin ]; then set -- "$@" swift; else set -- "$@" scripts; fi; }
for p in "$@"; do
  case "$p" in
    go) parts+=(go_tests) ;;
    scripts) parts+=(installer hosting relay) ;;
    lint) parts+=(golangci format python texts comments shell workflows) ;;
    secrets) parts+=(secrets) ;;
    swift) parts+=(swift_tests) ;;
    *) sed -n '2,/^set /p' "$0" | sed '$d; s/^# \{0,1\}//' >&2; exit 2 ;;
  esac
done
pids=()
for p in "${parts[@]}"; do ("$p") > "$tmp/$p.log" 2>&1 & pids+=($!); done
bad=0
names() { grep -E -A 3 '^ *--- FAIL|^panic: |^FAIL	|^✘ Test .* recorded an issue' "$1" | grep -v ' INFO ' | head -n 60 | sed 's/^/  ! /' || true; }
skipped() {
  { grep -oE 'Test .+ skipped(\.|: ".*)$' "$1" || true; } | awk '
    { why = $0; sub(/^.* skipped(: )?/, "", why); name = $0; sub(/ skipped.*/, "", name); sub(/^Test /, "", name)
      if (why == ".") why = "no reason given"; n++; count[why]++; names[why] = names[why] " " name }
    END { print "  " (n + 0) " tests skipped"; for (why in count) print "  " count[why] " × " why ":" names[why] }'
}
for i in "${!parts[@]}"; do
  if wait "${pids[$i]}"; then echo "✓ ${parts[$i]}"; else bad=1; echo "✗ ${parts[$i]}"; names "$tmp/${parts[$i]}.log"; grep -vE '^(ok  |\?   |[◇✔➜] )' "$tmp/${parts[$i]}.log" | tail -n 200 | sed 's/^/    /'; fi
  [ "${parts[$i]}" != swift_tests ] || skipped "$tmp/swift_tests.log"
done
exit $bad
