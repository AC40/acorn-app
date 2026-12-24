#!/usr/bin/env bash
# Builds the Mac app and the iPhone app of a release from the committed HEAD,
# on the Mac, and copies them here. tools/release.sh calls it.
#
#   apple/Tools/release-apps.sh 0.2.0 dist/0.2.0
#
#   Acorn-iOS.ipa   the iPhone app, not signed: whoever installs it signs it
#   Acorn-mac.dmg   the Mac app, for people (it has the iPhone app inside)
#   Acorn-mac.zip   the same app, for the app's own update and install-mac-app.sh
#
# The Mac app is signed with the Apple Development certificate, and not
# notarized (that needs a paid Apple account): see docs/MAC.md for how to open
# it. With ACORN_SIGN_IDENTITY="Developer ID Application: …" and
# ACORN_NOTARY_PROFILE (xcrun notarytool store-credentials) it is notarized
# too, and opens without a question.
#
# Env: ACORN_MAC (ssh name of a Mac with Xcode), ACORN_TELEMETRY_APP and
# ACORN_TELEMETRY_NAMESPACE (for the anonymous numbers; without them the apps
# have none).
set -euo pipefail
# shellcheck source=/dev/null
[ ! -f "$(dirname "$0")/../../tools/dev.env" ] || . "$(dirname "$0")/../../tools/dev.env"
[ -n "${ACORN_MAC_SLOT:-}" ] || exec "$(dirname "$0")/mac-slot.sh" "$0" "$@"
version="${1:?version}"; out="$(cd "${2:?folder}" && pwd)"
here="$(cd "$(dirname "$0")/.." && pwd)"
repo="$(git -C "$here" rev-parse --show-toplevel)"
mac="${ACORN_MAC:?Set ACORN_MAC to the ssh name of a Mac with Xcode}"; dir="acorn-build/apps-release"
number="$(git -C "$repo" rev-list --count HEAD)"
sign="${ACORN_SIGN_IDENTITY:-Apple Development}"; notary="${ACORN_NOTARY_PROFILE:-}"

echo "Building the apps of Acorn $version ($number) from $(git -C "$repo" rev-parse --short HEAD)"
ssh "$mac" "rm -rf ~/$dir.src && mkdir -p ~/$dir.src ~/$dir"
git -C "$repo" archive HEAD apple LICENSE THIRD-PARTY.txt | ssh "$mac" "tar -x -C ~/$dir.src"
ssh "$mac" "rsync -a --delete --exclude build/ ~/$dir.src/apple/ ~/$dir/ && cp ~/$dir.src/LICENSE ~/$dir.src/THIRD-PARTY.txt ~/$dir/ && rm -rf ~/$dir.src && rm -rf ~/$dir/out && mkdir -p ~/$dir/out ~/$dir/build"
ssh "$mac" "cat > ~/$dir/release.sh" <<EOF
#!/bin/zsh
set -e
cd ~/$dir
export PATH=/opt/homebrew/bin:\$PATH ACORN_IOS_EXTENSIONS=YES
xcodegen generate --quiet
common=(-project Acorn.xcodeproj -configuration Release -derivedDataPath build/dd MARKETING_VERSION=$version CURRENT_PROJECT_VERSION=$number
  ACORN_TELEMETRY_APP=${ACORN_TELEMETRY_APP:-} ACORN_TELEMETRY_NAMESPACE=${ACORN_TELEMETRY_NAMESPACE:-})
# Without the names for the debugger the programs have half the size; the build
# folder keeps them (dSYM) for crash reports.
slim() { for b in \$1/Contents/MacOS/*(N) \$1/Contents/PlugIns/*.appex/Contents/MacOS/*(N) \$1/Acorn(N) \$1/PlugIns/*.appex/*(N.x); do strip -STx \$b 2>/dev/null; done }
say() { grep -E "error:|BUILD (SUCCEEDED|FAILED)" || true }

xcodebuild \$common -scheme Acorn-iOS -destination generic/platform=iOS CODE_SIGNING_ALLOWED=NO build 2>&1 | tee build/ios.log | say
ios=build/dd/Build/Products/Release-iphoneos/Acorn.app
[ -d \$ios/PlugIns ] || { echo "The iPhone app has no share sheet."; exit 1 }
rm -rf out/ipa && mkdir -p out/ipa/Payload && ditto \$ios out/ipa/Payload/Acorn.app
slim out/ipa/Payload/Acorn.app
(cd out/ipa && ditto -c -k --norsrc --keepParent Payload ../Acorn-iOS.ipa) && rm -rf out/ipa

xcodebuild \$common -scheme Acorn-macOS -destination generic/platform=macOS CODE_SIGN_INJECT_BASE_ENTITLEMENTS=NO build 2>&1 | tee build/mac.log | say
rm -rf out/dmg && mkdir -p out/dmg
app=out/dmg/Acorn.app
ditto build/dd/Build/Products/Release/Acorn.app \$app
slim \$app
cp out/Acorn-iOS.ipa LICENSE THIRD-PARTY.txt \$app/Contents/Resources/
# The iPhone app went in, so the outer signature is made again. A time stamp
# keeps it valid after the certificate ends.
opts=(--force --sign "$sign" --timestamp --options runtime --preserve-metadata=entitlements,identifier)
if [ "$sign" != "Apple Development" ]; then
  find \$app/Contents/Frameworks -maxdepth 1 -mindepth 1 -exec codesign \$opts {} \\;
fi
for x in \$app/Contents/PlugIns/*.appex \$app; do codesign \$opts \$x; done
codesign --verify --deep --strict \$app
for x in \$app/Contents/PlugIns/*.appex \$app; do
  # Rights that need a profile would keep the app from starting on other Macs.
  codesign -d --entitlements - --xml \$x 2>/dev/null | grep -qE "get-task-allow|keychain-access-groups|application-identifier" && { echo "\$x has a right it must not have."; exit 1 }
done
[ "\$(plutil -extract CFBundleShortVersionString raw \$app/Contents/Info.plist)" = "$version" ]
lipo -archs \$app/Contents/MacOS/Acorn
if [ -n "$notary" ]; then
  ditto -c -k --keepParent \$app out/n.zip && xcrun notarytool submit out/n.zip --keychain-profile "$notary" --wait && xcrun stapler staple \$app; rm -f out/n.zip
fi
ditto -c -k --keepParent \$app out/Acorn-mac.zip
ln -s /Applications out/dmg/Applications
[ -n "$notary" ] || cp Tools/dmg/*.txt out/dmg/
hdiutil create -quiet -volname "Acorn $version" -srcfolder out/dmg -format UDZO -ov out/Acorn-mac.dmg
rm -rf out/dmg
ls -la out
echo RELEASE-OK
EOF
ssh "$mac" "cd ~/$dir && Tools/gui-run.sh 'zsh ~/$dir/release.sh'" | tee /dev/stderr | grep -q RELEASE-OK
scp -q "$mac:$dir/out/*" "$out/"
