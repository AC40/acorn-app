# shellcheck shell=bash
here="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
repo="$(dirname "$here")"
# shellcheck source=/dev/null
[ ! -f "$repo/tools/dev.env" ] || . "$repo/tools/dev.env"
mac="${ACORN_MAC:?Set ACORN_MAC to the ssh name of a Mac with Xcode}"

take_install_lock() {
  if [ -z "${ACORN_INSTALL_LOCK:-}" ] && command -v flock >/dev/null; then
    export ACORN_INSTALL_LOCK=1
    exec flock --close "${XDG_RUNTIME_DIR:-/tmp}/acorn-install.lock" "$0" "$@"
  fi
}
take_slot() { [ -n "${ACORN_MAC_SLOT:-}" ] || exec "$here/Tools/mac-slot.sh" "$0" "$@"; }
take_install_lock_then_slot() { take_install_lock "$@"; take_slot "$@"; }

need_space() {
  local free need="${ACORN_MAC_MIN_FREE_GB:-$1}"
  free="$(ssh "$mac" "df -g ~ | awk 'NR==2 {print \$4}'")"
  [ "${free:-0}" -ge "$need" ] || {
    echo "The Mac has only ${free:-0} GB free, and this needs $need. Delete build/ and .build/ in your own folder in ~/acorn-build, or wait for other builds." >&2
    exit 1
  }
}

send_head() {
  local to="$1"; shift
  ssh "$mac" "rm -rf ~/$to.src && mkdir -p ~/$to.src ~/$to"
  git -C "$repo" archive HEAD apple docs/releases "$@" | ssh "$mac" "tar -x -C ~/$to.src"
  ssh "$mac" "cd ~/$to.src && mv docs/releases apple/Apps/Shared/ReleaseNotes && rmdir docs && rsync -a --delete --exclude build/ apple/ ~/$to/ && rm -rf apple && rsync -a ./ ~/$to/ && rm -rf ~/$to.src"
}

share_packages() {
  local what="$1" dir="$2"; shift 2
  ssh "$mac" "cd ~/$dir && Tools/share-packages.py $what $*" || true
}

# drop_old_modules <products folder on the Mac>: a module that is a framework now
# may still lie there as it was built before. The compiler finds that one
# first, and then new code in it "has no member".
drop_old_modules() {
  # shellcheck disable=SC2016 # the Mac's shell reads $f and $m
  ssh "$mac" "cd ~/$1/PackageFrameworks 2>/dev/null || exit 0; "'for f in *.framework; do m="../${f%.framework}"; rm -rf "$m.swiftmodule" "$m.o"; done'
}

send_tree() {
  ssh "$mac" "mkdir -p ~/$1/build"
  rsync -az --delete --exclude '.build/' --exclude 'build/' --exclude 'DerivedData/' --exclude '*.xcodeproj/' \
    --exclude 'Screenshots/' --exclude '.swiftpm/' "$here/" "$mac:$1/"
  rsync -az "$repo/docs/releases/" "$mac:$1/Apps/Shared/ReleaseNotes/"
}
