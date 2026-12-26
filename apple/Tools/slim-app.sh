#!/bin/bash
# Takes out of a built Acorn.app what no running app needs. Runs on the Mac.
#
#   Tools/slim-app.sh <Acorn.app>          the Mac app or the iPhone app
#   Tools/slim-app.sh <Acorn.app> arm64    also only for this kind of chip
#   Tools/slim-app.sh --sign <identity> <Acorn.app> [codesign options…]
#
# Out go the names for the debugger (the build folder keeps them as dSYM, for
# crash reports), the files that only a compiler reads, and the copies of the
# resources that Xcode puts next to the one in AcornCore. This breaks the
# signature, so sign afterwards with --sign: it keeps every entitlement and
# signs from the inside out.
#
# It stops when a module is in two programs of the app: each copy has its own
# state, and the app crashes when they meet.
set -euo pipefail
parts() { find "$1" \( -name '*.framework' -o -name '*.appex' \) -type d -prune "${@:2}"; }

if [ "$1" = --sign ]; then
  identity="$2"; app="$3"; shift 3
  # Apple's server for time stamps (--timestamp) sometimes leaves most requests
  # without an answer for a while, so: many tries, and all frameworks at once.
  sign() {
    local said
    for _ in {1..12}; do
      said="$(codesign --force --sign "$identity" --preserve-metadata=identifier,entitlements,flags,runtime "$@" 2>&1)" && return
      [[ "$said" == *timestamp* ]] || break
      sleep 1
    done
    echo "$said" >&2
    return 1
  }
  for kind in framework appex; do
    jobs=()
    while IFS= read -r part; do sign "$@" "$part" & jobs+=($!); done < <(parts "$app" -name "*.$kind")
    for job in ${jobs[@]+"${jobs[@]}"}; do wait "$job"; done
  done
  sign "$@" "$app"
  codesign --verify --deep --strict "$app"
  exit
fi

app="$1"; chip="${2:-}"; seen="$(mktemp)"
trap 'rm -f "$seen"' EXIT
while IFS= read -r file; do
  [[ "$(file -b "$file")" == Mach-O* ]] || continue
  if [ -n "$chip" ] && [ "$(lipo -archs "$file")" != "$chip" ]; then lipo "$file" -thin "$chip" -output "$file"; fi
  # The types that this program defines; those of C ($sSo, $sSC) may be in many.
  nm -j -U "$file" 2>/dev/null | grep -E '^_\$s.*Mn$' | grep -vE '^_\$sS[oC]' | sort -u >> "$seen" || true
  # Only a warning that the signature is now broken is expected here.
  strip -STx "$file" 2> >(grep -v "will invalidate the code signature" >&2 || true)
done < <(find "$app" -type f \( -perm -u+x -o -path '*.framework/*' \) ! -name '*.js' ! -name '*.png')
twice="$(sort "$seen" | uniq -d)"
[ -z "$twice" ] || { echo "$(wc -l <<<"$twice") types are in $app more than once, so it would crash. Look at Core in project.yml. The first ones:" >&2; head -n 5 <<<"$twice" >&2; exit 1; }
while IFS= read -r framework; do
  rm -rf "$framework/Modules" "$framework/Versions/A/Modules" "$framework/Headers" "$framework/Versions/A/Headers"
done < <(parts "$app" -name '*.framework')
# Bundle.module finds the one in AcornCore from the app and from the extensions.
resources=AcornKit_AcornUI.bundle
shared="$(find "$app" -type d -path "*/AcornCore.framework/*" -name "$resources")"
[ -n "$shared" ] || { echo "AcornCore has no $resources in $app." >&2; exit 1; }
find "$app" -type d -name "$resources" ! -path "*/AcornCore.framework/*" -prune -exec rm -rf {} +
