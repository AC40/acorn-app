#!/usr/bin/env bash
# Tests the scripts that build and install on a Mac, on Linux and without a Mac:
# "ssh" runs its command in a folder here, and Apple's programs are stand-ins.
# What runs "on the Mac" comes from the committed HEAD, as it does for real.
set -euo pipefail
command -v zsh >/dev/null && command -v rsync >/dev/null || { echo "This needs zsh and rsync."; exit 1; }
tools="$(cd "$(dirname "$0")" && pwd)"
top="$(mktemp -d)"; mac="$top/mac"; stubs="$top/stubs"
trap 'rm -rf "$top"' EXIT
mkdir -p "$stubs" "$mac/Applications" "$top/out" "$top/run"

stub() { { echo '#!/usr/bin/env bash'; echo "top='$top' mac='$mac' stubs='$stubs'"; cat; } > "$stubs/$1"; chmod +x "$stubs/$1"; }
stub ssh <<'S'
shift; command="$*"; cd "$mac"
echo "$command" >> "$top/commands"
HOME="$mac" PATH="$stubs:$PATH" exec zsh -c "${command//\/Applications/$mac/Applications}"
S
stub scp <<'S'
[ "$1" != -q ] || shift
args=(); for a in "$@"; do [[ "$a" != *:* ]] || a="$mac/${a#*:}"; args+=($a); done
exec cp "${args[@]}"
S
# -c (clone) is there only on a Mac.
stub cp <<'S'
[ "$1" != -cRp ] || { shift; set -- -Rp "$@"; }
exec /bin/cp "$@"
S
stub launchctl <<'S'
case "$1" in
  bootstrap)
    script="$(sed -n 's/.*<array><string>\(.*\)<\/string><\/array>.*/\1/p' "$3")"
    sed -i "s|^export PATH=|&$stubs:|" "$script"
    setsid zsh "$script" >/dev/null 2>&1 </dev/null & echo $! > "$top/job" ;;
  bootout) kill -- "-$(cat "$top/job")" 2>/dev/null ;;
esac
S
stub xcodebuild <<'S'
version= number= scheme= dd=
while [ $# -gt 0 ]; do case "$1" in
  MARKETING_VERSION=*) version="${1#*=}" ;; CURRENT_PROJECT_VERSION=*) number="${1#*=}" ;;
  -scheme) scheme="$2"; shift ;; -derivedDataPath) dd="$2"; shift ;; esac; shift; done
[ "$scheme" != "$(cat "$top/broken" 2>/dev/null)" ] || { echo "File.swift:1:1: error: it does not compile"; echo "** BUILD FAILED **"; exit 65; }
case "$scheme" in Acorn-iOS) app="$dd/Build/Products/Release-iphoneos/Acorn.app"; info="$app/Info.plist" ;;
  *) app="$dd/Build/Products/Release/Acorn.app"; info="$app/Contents/Info.plist"; mkdir -p "$app/Contents/Resources" "$app/Contents/PlugIns/Share.appex" ;; esac
mkdir -p "$app/PlugIns" "$app/Frameworks/AcornCore.framework/AcornKit_AcornUI.bundle" "$(dirname "$info")"
printf 'CFBundleShortVersionString=%s\nCFBundleVersion=%s\n' "$version" "$number" > "$info"
echo "** BUILD SUCCEEDED **"
S
stub ditto <<'S'
[ ! -e "$top/disk-full" ] || { mkdir -p "${@: -1}"; echo "ditto: No space left on device" >&2; exit 1; }
if [ "$1" = -c ]; then tar -cf "${@: -1}" "${@: -2:1}"; else mkdir -p "$2" && cp -R "$1/." "$2"; fi
S
stub plutil <<'S'
sed -n "s/^$2=//p" "$4"
S
stub pgrep <<'S'
[ -e "$top/running" ]
S
stub osascript <<'S'
rm -f "$top/running"
S
stub open <<'S'
[ -d "${@: -1}" ] && touch "$top/running"
S
stub df <<'S'
echo "Filesystem 1G-blocks Used Available"; echo "/dev/disk1 460 400 ${ACORN_TEST_FREE:-40}"
S
stub hdiutil <<'S'
touch "${@: -1}"
S
stub uname <<'S'
echo arm64
S
stub codesign <<'S'
[ "$1" != -d ] || cat "$top/rights" 2>/dev/null || true
S
for name in xcodegen lipo strip pkill pluginkit xcrun; do stub "$name" <<<'exit 0'; done

run() { # run <script> [args…]
  local script="$1"; shift
  env -u ACORN_MAC_SLOT -u ACORN_INSTALL_LOCK -u ACORN_ALL_CHIPS XDG_RUNTIME_DIR="$top/run" PATH="$stubs:$PATH" ACORN_MAC=mac.test \
    timeout 60 "$tools/$script" "$@" > "$top/log" 2>&1
}
bad() { echo "✗ $*"; cat "$top/log"; exit 1; }

run release-apps.sh 0.8.0 "$top/out" || bad "a release"
[ -f "$top/out/Acorn-iOS.ipa" ] && [ -f "$top/out/Acorn-mac.zip" ] && [ -f "$top/out/Acorn-mac.dmg" ] || bad "a file of the release is missing"
tar -xOf "$top/out/Acorn-iOS.ipa" Payload/Acorn.app/Info.plist | grep -x CFBundleShortVersionString=0.8.0 >/dev/null || bad "the iPhone app has another version"
echo "✓ a release has both apps"
for broken in Acorn-iOS Acorn-macOS; do
  echo "$broken" > "$top/broken"
  ! run release-apps.sh 0.9.0 "$top/out" || bad "0.9.0 was released though $broken did not compile"
  grep -q "it does not compile" "$top/log" || bad "it does not say why it stopped"
done
rm "$top/broken"
echo "✓ no release when one of the apps does not compile"
echo "<key>keychain-access-groups</key>" > "$top/rights"
! run release-apps.sh 0.9.0 "$top/out" || bad "an app with a right that needs a profile was released"
grep -q "a right it must not have" "$top/log" || bad "it does not name the right"
rm "$top/rights"
echo "✓ no release with a right that keeps the app from starting"

app="$mac/Applications/Acorn.app"
run install-mac.sh || bad "the installation"
[ -f "$app/Contents/Info.plist" ] && [ ! -e "$top/running" ] || bad "the app is not installed, or was opened"
echo old > "$app/mark"; touch "$top/running"
run install-mac.sh || bad "the update"
[ ! -e "$app/mark" ] && [ -e "$mac/acorn-build/Acorn-previous.app/mark" ] && [ -e "$top/running" ] || bad "the app was not replaced, kept and opened again"
echo "✓ an update keeps the old app aside and opens the new one"
echo old > "$app/mark"
# The disk is full only when the finished app goes to its place.
sed -i 's|^\[ ! -e|[[ "${@: -1}" != */Applications/* ]] \|\| &|' "$stubs/ditto"; touch "$top/disk-full"
! run install-mac.sh || bad "a failed copy counts as installed"
[ -e "$app/mark" ] && [ -e "$top/running" ] || bad "a failed copy took the app away"
[ "$(ls -A "$mac/Applications")" = Acorn.app ] || bad "a failed copy left files"
rm "$top/disk-full"
echo "✓ a failed copy leaves the old app in place"

on_mac() { "$stubs/ssh" mac.test "zsh '$tools/gui-run.sh' $*" > "$top/log" 2>&1; }
started() { # waits until the job of $waiter runs
  until [ -n "$(find "$mac/acorn-build/gui-run" -name '*.pid' -size +0)" ]; do sleep 0.1; kill -0 $waiter 2>/dev/null || bad "it ended early"; done
}
code=0; on_mac "'echo hello; exit 7'" || code=$?
[ $code = 7 ] && grep -qx hello "$top/log" || bad "the output or the exit code is lost"
on_mac "'sleep 40'" & waiter=$!
started
kill -9 -- "-$(cat "$top/job")"
code=0; wait $waiter || code=$?
[ $code != 0 ] && grep -q "was ended from outside" "$top/log" || bad "a killed job counts as done"
on_mac "'sleep 40'" & waiter=$!
started
pkill -TERM -P $waiter -f gui-run.sh || kill -TERM $waiter
code=0; wait $waiter || code=$?
[ $code != 0 ] && ! kill -0 "$(cat "$top/job")" 2>/dev/null || bad "the job goes on after its caller was stopped"
[ -z "$(ls -A "$mac/acorn-build/gui-run")" ] || bad "files are left behind"
echo "✓ gui-run ends with its job, and the job with gui-run"

! ACORN_TEST_FREE=1 run remote.sh "touch built" || bad "it builds on a full disk"
grep -q "only 1 GB free" "$top/log" || bad "it does not say how much is free"
echo "✓ no build on a full disk"

# "swift" for this test: it unpacks a library into the folder it builds in, if there is none.
stub swift <<'S'
library="$PWD/.build/artifacts/webrtc/WebRTC/WebRTC.xcframework"
[ ! -e "$library" ] || { echo "library is there"; exit 0; }
mkdir -p "$library"; echo "${1:-1}" > "$library/Info.plist"; echo "library unpacked"
printf '{"version": 7, "object": {"artifacts": [{"targetName": "WebRTC", "path": "%s", "source": {"checksum": "%s"}}], "dependencies": [{"path": "%s"}]}}' \
  "$library" "${1:-1}" "$PWD" > .build/workspace-state.json
S
shared="$mac/acorn-build/packages"
library=artifacts/webrtc/WebRTC/WebRTC.xcframework/Info.plist
in_folder() { local dir="$1"; shift; ACORN_REMOTE_DIR="acorn-build/$dir" run remote.sh "$@"; }
in_folder one "cd AcornKit && swift" || bad "the first build"
grep -qx "library unpacked" "$top/log" && [ -f "$shared/$library" ] || bad "its library is not shared"
rm -r "$mac/acorn-build/one"
in_folder two "cd AcornKit && swift; : -derivedDataPath build/dd-sim" || bad "the second build"
grep -qx "library is there" "$top/log" || bad "it unpacks the library again"
[ -f "$mac/acorn-build/two/build/dd-sim/SourcePackages/$library" ] || bad "Xcode's folder has no library"
! grep -rq "acorn-build/one\|acorn-build/packages\|\.new-" "$mac/acorn-build/two" --include=workspace-state.json || bad "it names a folder that can go away"
code=0; in_folder two "exit 7" || code=$?
[ $code = 7 ] || bad "the exit code of the command is lost"
in_folder two "cd AcornKit && rm -r .build && swift 2" || bad "a build with a newer library"
[ "$(cat "$shared/$library")" = 2 ] || bad "the newer library is not shared"
rm "$shared/$library"
in_folder three "cd AcornKit && swift 2" || bad "a build when the shared library is broken"
grep -qx "library unpacked" "$top/log" && [ "$(cat "$shared/$library")" = 2 ] || bad "a broken shared library is not replaced"
[ -z "$(find "$mac/acorn-build" -name '.packages-*' -o -name '.new-*')" ] || bad "files are left behind"
echo "✓ build folders share their libraries, and each stays whole when another goes"

# "swift" builds a tool that writes down what it was started with.
stub swift <<'S'
mkdir -p .build/debug && printf '#!/bin/sh\nprintf "%%s\\n" "$@" > "%s/args"\nmkdir -p "$2"\n' "$top" > .build/debug/MacShots && chmod +x .build/debug/MacShots
S
mkdir -p "$mac/acorn-build"; echo token > "$mac/acorn-build/uicheck.token"; echo '{"wait":1}' > "$top/shots.jsonl"
export ACORN_DEV_URL=http://server.test
run macshots.sh "$top/shots.jsonl" "$top/pictures" || bad "the pictures"
[ "$(wc -l < "$top/args")" = 2 ] || bad "MacShots gets more than its script and its folder"
ACORN_LANG=de run macshots.sh "$top/shots.jsonl" "$top/pictures" || bad "the German pictures"
[ "$(tail -n +3 "$top/args")" = "$(printf -- '-AppleLanguages\n(de)')" ] || bad "MacShots does not hear of the language"
echo "✓ MacShots gets its script, its folder and the language"
