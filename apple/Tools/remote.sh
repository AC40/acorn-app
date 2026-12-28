#!/usr/bin/env bash
set -euo pipefail
# shellcheck source=lib.sh
. "$(dirname "$0")/lib.sh"
take_slot "$@"
branch="$(git -C "$here" rev-parse --abbrev-ref HEAD | tr '/' '-')"
remote="${ACORN_REMOTE_DIR:-acorn-build/apps-$branch}"
need_space 5
send_tree "$remote"
ssh "$mac" "export PATH=/opt/homebrew/bin:\$PATH; export ACORN_IOS_EXTENSIONS=${ACORN_IOS_EXTENSIONS:-YES}; cd ~/$remote && xcodegen generate --quiet"
if [ $# -gt 0 ]; then
  packages=(AcornKit/.build AcornModules/.build)
  while read -r _ dir; do packages+=("$dir/SourcePackages"); done \
    < <(grep -oE -e '-derivedDataPath +[A-Za-z0-9_./-]+' <<<"$*" | sort -u)
  share_packages take "$remote" "${packages[@]}"
  code=0
  ssh "$mac" "export PATH=/opt/homebrew/bin:\$PATH; cd ~/$remote && $*" || code=$?
  share_packages give "$remote" "${packages[@]}"
  exit "$code"
fi
