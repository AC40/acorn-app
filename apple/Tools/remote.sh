#!/usr/bin/env bash
# Sync apple/ to the Mac and run a command there.
#
#   apple/Tools/remote.sh 'xcodebuild ...'
#
# Env: ACORN_MAC (ssh name of a Mac with Xcode), ACORN_REMOTE_DIR (default ~/acorn-build/apps-<branch>),
# ACORN_IOS_EXTENSIONS (default YES: the iPhone's share sheet and widgets, see project.yml).
set -euo pipefail
# shellcheck source=lib.sh
. "$(dirname "$0")/lib.sh"
take_slot "$@"
branch="$(git -C "$here" rev-parse --abbrev-ref HEAD | tr '/' '-')"
remote="${ACORN_REMOTE_DIR:-acorn-build/apps-$branch}"
need_space 5
send_tree "$remote"
# The sync deletes files XcodeGen generates (Info.plist, entitlements), so regenerate.
ssh "$mac" "export PATH=/opt/homebrew/bin:\$PATH; export ACORN_IOS_EXTENSIONS=${ACORN_IOS_EXTENSIONS:-YES}; cd ~/$remote && xcodegen generate --quiet"
if [ $# -gt 0 ]; then
  # Where this command builds: Swift's folders, and those that it names for Xcode.
  packages=(AcornKit/.build AcornModules/.build)
  while read -r _ dir; do packages+=("$dir/SourcePackages"); done \
    < <(grep -oE -e '-derivedDataPath +[A-Za-z0-9_./-]+' <<<"$*" | sort -u)
  share_packages take "$remote" "${packages[@]}"
  code=0
  ssh "$mac" "export PATH=/opt/homebrew/bin:\$PATH; cd ~/$remote && $*" || code=$?
  share_packages give "$remote" "${packages[@]}"
  exit "$code"
fi
