# shellcheck shell=bash
# What the scripts that use a Mac share. They source it; it is no command.
# It gives them $here (apple/), $repo and $mac.
#
# Env: ACORN_MAC (ssh name of a Mac with Xcode), ACORN_MAC_MIN_FREE_GB.
here="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
repo="$(dirname "$here")"
# shellcheck source=/dev/null
[ ! -f "$repo/tools/dev.env" ] || . "$repo/tools/dev.env"
mac="${ACORN_MAC:?Set ACORN_MAC to the ssh name of a Mac with Xcode}"

# These two start the calling script again, behind the others that wait. Call
# them first, with "$@", and the lock before the slot: waiting takes no slot.

# install-mac.sh and install-iphone.sh share a folder on the Mac: one at a time.
take_install_lock() {
  if [ -z "${ACORN_INSTALL_LOCK:-}" ] && command -v flock >/dev/null; then
    export ACORN_INSTALL_LOCK=1
    exec flock --close "${XDG_RUNTIME_DIR:-/tmp}/acorn-install.lock" "$0" "$@"
  fi
}
take_slot() { [ -n "${ACORN_MAC_SLOT:-}" ] || exec "$here/Tools/mac-slot.sh" "$0" "$@"; }

# need_space <GB>: a full disk breaks builds halfway with confusing errors.
need_space() {
  local free need="${ACORN_MAC_MIN_FREE_GB:-$1}"
  free="$(ssh "$mac" "df -g ~ | awk 'NR==2 {print \$4}'")"
  [ "${free:-0}" -ge "$need" ] || {
    echo "The Mac has only ${free:-0} GB free, and this needs $need. Delete build/ and .build/ in your own folder in ~/acorn-build, or wait for other builds." >&2
    exit 1
  }
}

# send_head <folder on the Mac> [files of the repository…]: the committed apple/
# and those files. The release notes go into the apps ("What's New"). What was built there before stays.
send_head() {
  local to="$1"; shift
  ssh "$mac" "rm -rf ~/$to.src && mkdir -p ~/$to.src ~/$to"
  git -C "$repo" archive HEAD apple docs/releases "$@" | ssh "$mac" "tar -x -C ~/$to.src"
  ssh "$mac" "cd ~/$to.src && mv docs/releases apple/Apps/Shared/ReleaseNotes && rmdir docs && rsync -a --delete --exclude build/ apple/ ~/$to/ && rm -rf apple && rsync -a ./ ~/$to/ && rm -rf ~/$to.src"
}

# share_packages take|give <folder on the Mac> <package folder in it>…: the
# unpacked libraries (LiveKit, 2.4 GB) take their space once, not once in each
# build folder. See share-packages.py. A build goes on without it.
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

# send_tree <folder on the Mac>: apple/ as it is in the checkout.
send_tree() {
  ssh "$mac" "mkdir -p ~/$1/build"
  rsync -az --delete --exclude '.build/' --exclude 'build/' --exclude 'DerivedData/' --exclude '*.xcodeproj/' \
    --exclude 'Screenshots/' --exclude '.swiftpm/' "$here/" "$mac:$1/"
  rsync -az "$repo/docs/releases/" "$mac:$1/Apps/Shared/ReleaseNotes/"
}
