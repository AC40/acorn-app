#!/usr/bin/env bash
# Makes the files of a release in dist/<version>/.
#
#   tools/release.sh server 0.2.0     the server for four systems, the installer
#   tools/release.sh apps 0.2.0       the Mac app and the iPhone app (built on the Mac)
#   tools/release.sh sums 0.2.0       VERSION and SHA256SUMS; run it last
#   tools/release.sh publish 0.2.0    puts them on GitHub as a new release
#
# Everything is built from the committed HEAD. ACORN_REPO (default AC40/acorn-app)
# is where publish puts the release. That repository must be public, or nobody
# can download from it.
set -euo pipefail
what="${1:?server|apps|sums|publish}"; version="${2:?version, for example 0.2.0}"
[[ "$version" =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || { echo "The version must look like 0.2.0." >&2; exit 2; }
root="$(cd "$(dirname "$0")/.." && pwd)"
out="$root/dist/$version"; mkdir -p "$out"
repo="${ACORN_REPO:-AC40/acorn-app}"
case "$what" in
  server)
    tmp="$(mktemp -d)"; trap 'rm -rf "$tmp"' EXIT
    git -C "$root" archive HEAD server deploy | tar -x -C "$tmp"
    pids=()
    for t in linux-amd64 linux-arm64 darwin-arm64 darwin-amd64; do
      (cd "$tmp/server" && CGO_ENABLED=0 GOOS="${t%-*}" GOARCH="${t#*-}" go build -trimpath -ldflags "-s -w -X acorn/internal/api.Version=$version" -o "$out/acorn-$t" ./cmd/acorn) & pids+=($!)
    done
    for p in "${pids[@]}"; do wait "$p"; done
    cp "$tmp"/deploy/{install.sh,install-mac-app.sh} "$root/LICENSE" "$root/THIRD-PARTY.txt" "$out/"
    ;;
  apps) exec "$root/apple/Tools/release-apps.sh" "$version" "$out" ;;
  sums)
    cd "$out"; echo "$version" > VERSION
    rm -f SHA256SUMS; sha256sum -- * > SHA256SUMS
    cat SHA256SUMS
    ;;
  publish)
    cd "$out"; sha256sum -c --quiet SHA256SUMS
    for f in install.sh install-mac-app.sh acorn-linux-amd64 acorn-linux-arm64 acorn-darwin-arm64 acorn-darwin-amd64 Acorn-mac.dmg Acorn-mac.zip Acorn-iOS.ipa LICENSE THIRD-PARTY.txt; do
      [ -f "$f" ] || { echo "$f is missing in $out." >&2; exit 1; }
    done
    notes="$root/docs/releases/$version.md"; [ -f "$notes" ] || { echo "Write $notes first." >&2; exit 1; }
    gh release create "v$version" -R "$repo" --title "Acorn $version" --notes-file "$notes" -- *
    ;;
  *) echo "unknown: $what" >&2; exit 2 ;;
esac
