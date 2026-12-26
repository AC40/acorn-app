#!/usr/bin/env bash
# Times the 24 most common actions (AcornKit/Tools/ActionBench) on the Mac or
# in an iPhone simulator. Nothing shows on the user's screen.
#
#   apple/Tools/action-bench.sh mac
#   apple/Tools/action-bench.sh phone <simulator-udid>    builds and installs it (then open app.acorn.bench)
#   apple/Tools/action-bench.sh read <simulator-udid>     prints what the run wrote
#
# Env: ACORN_REMOTE_DIR; for mac also BENCH_ROUNDS, BENCH_ONLY, BENCH_LATENCY_MS.
set -euo pipefail
here="$(cd "$(dirname "$0")" && pwd)"
case "${1:-}" in
mac)
  "$here/remote.sh" "cd AcornKit && swift build -c release --disable-keychain --product ActionBench 2>&1 | grep -E 'error|Compiling|Build' | tail -30 && \
    BENCH_ROUNDS=${BENCH_ROUNDS:-} BENCH_ONLY='${BENCH_ONLY:-}' BENCH_LATENCY_MS=${BENCH_LATENCY_MS:-} .build/release/ActionBench" ;;
phone)
  udid="${2:?the id of a simulator}"
  "$here/remote.sh" "set -e; cd AcornKit
    sdk=\$(xcrun --sdk iphonesimulator --show-sdk-path)
    swift build -c release --disable-keychain --scratch-path .build/phone --triple arm64-apple-ios26.0-simulator --sdk \"\$sdk\" --product ActionBench 2>&1 | grep -E 'error|Build' | tail -30
    bin=\$(ls -d .build/phone/arm64-apple-ios*/release | head -1); out=.build/phone/ActionBench.app
    rm -rf \"\$out\"; mkdir -p \"\$out\"; cp \"\$bin/ActionBench\" \"\$out/\"; cp -R \"\$bin\"/*.bundle \"\$out/\"
    printf '%s' '<?xml version=\"1.0\" encoding=\"UTF-8\"?><!DOCTYPE plist PUBLIC \"-//Apple//DTD PLIST 1.0//EN\" \"http://www.apple.com/DTDs/PropertyList-1.0.dtd\"><plist version=\"1.0\"><dict><key>CFBundleIdentifier</key><string>app.acorn.bench</string><key>CFBundleName</key><string>ActionBench</string><key>CFBundleExecutable</key><string>ActionBench</string><key>CFBundlePackageType</key><string>APPL</string><key>CFBundleVersion</key><string>1</string><key>CFBundleShortVersionString</key><string>1</string><key>MinimumOSVersion</key><string>26.0</string><key>UIDeviceFamily</key><array><integer>1</integer></array><key>UILaunchScreen</key><dict/><key>UIApplicationSceneManifest</key><dict><key>UIApplicationSupportsMultipleScenes</key><false/></dict></dict></plist>' > \"\$out/Info.plist\"
    codesign -s - --force \"\$out\" && xcrun simctl install $udid \"\$out\" && echo INSTALLED" ;;
read)
  # shellcheck source=/dev/null
  [ ! -f "$here/../../tools/dev.env" ] || . "$here/../../tools/dev.env"
  ssh "${ACORN_MAC:?}" "cat \"\$(xcrun simctl get_app_container ${2:?} app.acorn.bench data)/Documents/bench.txt\"" ;;
*) sed -n '2,12p' "$0"; exit 2 ;;
esac
