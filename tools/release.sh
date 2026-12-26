#!/usr/bin/env bash
# Makes the files of a release in dist/<version>/.
#
#   tools/release.sh server 0.2.0     the server for four systems, the installer
#   tools/release.sh apps 0.2.0       the Mac app and the iPhone app (built on the Mac)
#   tools/release.sh sums 0.2.0       VERSION, SHA256SUMS and its signatures; run it last
#   tools/release.sh publish 0.2.0    puts them on GitHub as a new release
#   tools/release.sh key              the public key; makes a key pair when there is none
#
# A version such as 0.4.5-nightly.1234 is a nightly version. It gets a release
# of its own, which GitHub does not call the latest, and the release "nightly"
# names it: who turned on "Nightly versions" in Acorn finds it there. "Nightly"
# is only the name; publish one when there is something to try.
#
# The private key is in ~/.config/acorn-release/signing.key (or ACORN_SIGNING_KEY).
# Programs take a release only when a key they know signed it, so keep a copy.
# For a new key: add its public half to the lists in internal/release/signature.go,
# deploy/install.sh, deploy/install-mac-app.sh and AcornKit's Release.swift, make
# one release with the old key, and use the new one from the next release on.
#
# Everything is built from the committed HEAD. ACORN_REPO (default AC40/acorn-app)
# is where publish puts the release. That repository must be public, or nobody
# can download from it.
set -euo pipefail
what="${1:?server|apps|sums|publish|key}"
root="$(cd "$(dirname "$0")/.." && pwd)"
sign() { (cd "$root/server" && go run ./cmd/acorn-sign "$@"); }
[ "$what" != key ] || { sign key; exit; }
version="${2:?version, for example 0.2.0}"
[[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+(-nightly\.[0-9]{1,9})?$ ]] || { echo "The version must look like 0.2.0 or 0.2.1-nightly.1234." >&2; exit 2; }
nightly=""; [[ "$version" != *-nightly.* ]] || nightly=1
out="$root/dist/$version"; mkdir -p "$out"
repo="${ACORN_REPO:-AC40/acorn-app}"
case "$what" in
  server)
    tmp="$(mktemp -d)"; trap 'rm -rf "$tmp"' EXIT
    git -C "$root" archive HEAD server deploy LICENSE THIRD-PARTY.txt | tar -x -C "$tmp"
    (cd "$tmp/server" && go vet -tags e2e ./e2e/) # no other check compiles them
    pids=()
    for t in linux-amd64 linux-arm64 darwin-arm64 darwin-amd64; do
      (cd "$tmp/server" && CGO_ENABLED=0 GOOS="${t%-*}" GOARCH="${t#*-}" go build -trimpath -ldflags "-s -w -X acorn/internal/api.Version=$version" -o "$out/acorn-$t" ./cmd/acorn) & pids+=($!)
    done
    for p in "${pids[@]}"; do wait "$p"; done
    # Compressed they have a third of the size. The plain ones stay: servers
    # up to 0.3.0 update themselves with them.
    for t in linux-amd64 linux-arm64 darwin-arm64 darwin-amd64; do gzip -9nkf "$out/acorn-$t"; done
    cp "$tmp"/{deploy/install.sh,deploy/install-mac-app.sh,LICENSE,THIRD-PARTY.txt} "$out/"
    ;;
  apps)
    [ -n "$nightly" ] || [ -f "$root/docs/releases/$version.md" ] || { echo "Write docs/releases/$version.md first: the apps show it as What's New." >&2; exit 1; }
    exec "$root/apple/Tools/release-apps.sh" "$version" "$out" ;;
  sums)
    cd "$out"; echo "$version" > VERSION
    rm -f SHA256SUMS*; sha256sum -- * > SHA256SUMS
    cat SHA256SUMS
    sign sign "$out"
    ;;
  publish)
    cd "$out"; sha256sum -c --quiet SHA256SUMS; sign check "$out"
    grep -q ' VERSION$' SHA256SUMS && [ "$(cat VERSION)" = "$version" ] || { echo "Run tools/release.sh sums $version again." >&2; exit 1; }
    for f in install.sh install-mac-app.sh acorn-linux-amd64 acorn-linux-arm64 acorn-darwin-arm64 acorn-darwin-amd64 acorn-{linux,darwin}-{amd64,arm64}.gz Acorn-mac.dmg Acorn-mac.zip Acorn-iOS.ipa LICENSE THIRD-PARTY.txt; do
      [ -f "$f" ] || { echo "$f is missing in $out." >&2; exit 1; }
    done
    if [ -z "$nightly" ]; then
      notes="$root/docs/releases/$version.md"; [ -f "$notes" ] || { echo "Write $notes first." >&2; exit 1; }
      gh release create "v$version" -R "$repo" --title "Acorn $version" --notes-file "$notes" -- *
      exit
    fi
    notes="$(mktemp)"; trap 'rm -f "$notes"' EXIT
    {
      echo "A nightly version: new things before the next release. It is less tested than a release, so expect faults."
      echo
      echo "To get nightly versions, turn on **Settings › Server & Devices › Nightly versions**. The server and its apps then offer them."
      # What is new since the last release, when somebody wrote it down.
      [ ! -f "$root/docs/releases/next.md" ] || { echo; cat "$root/docs/releases/next.md"; }
    } > "$notes"
    gh release create "v$version" -R "$repo" --prerelease --latest=false --title "Acorn $version" --notes-file "$notes" -- *
    # The files are there now, so the name of the newest one can change. A look
    # between two of these files finds a wrong checksum and tries again later.
    gh release view nightly -R "$repo" >/dev/null 2>&1 ||
      gh release create nightly -R "$repo" --prerelease --latest=false --title "The newest nightly version" --notes "Acorn reads here which nightly version is the newest. The files are in the release of that version."
    gh release upload nightly -R "$repo" --clobber VERSION SHA256SUMS SHA256SUMS.sig SHA256SUMS.sshsig
    ;;
  *) echo "unknown: $what" >&2; exit 2 ;;
esac
