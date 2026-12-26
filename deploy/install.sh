#!/usr/bin/env bash
# Installs or updates the Acorn server on Linux or macOS.
#
#   curl -fsSL https://github.com/AC40/acorn-app/releases/latest/download/install.sh | bash
#
# As a normal user it installs Acorn for that user. As root it installs Acorn
# for the whole machine, with a user of its own ("acorn"); use that on a rented
# server. Run it again to update or to change a setting. It keeps the rest.
#
#   … | bash -s -- --uninstall      removes the program and keeps the data
#
# Settings (environment variables, put them before "bash"):
#   ACORN_NAME="My Acorn"    name of the server in the apps
#   ACORN_DOMAIN=a.example   https for this name (root only). The name must
#                            point to this machine. "auto" takes a free name
#                            made from the public address (sslip.io). A server
#                            that is directly on the internet does that by
#                            itself; "off" stops it
#   ACORN_PORT=7777          port, without a domain
#   ACORN_PUBLIC_URL=URL     address of the server when a proxy is before it
#   ACORN_AUTO_UPDATE=1      install new versions at night (0 turns it off; the
#                            app has a switch for it, too)
#   ACORN_LINK_FOR=72h       at the end, print a link that pairs one device
#   ACORN_DATA=/path         data folder
#   ACORN_SANDBOX=off        let bots run without the sandbox (not advised)
#   ACORN_HOSTED=1           you run this server for somebody else
#   ACORN_NO_SERVICE=1       install the program only
#   ACORN_RELEASE_URL=URL    take the files from another place
#   ACORN_RELEASE_KEY=KEY    the public key of who signs the releases there, when
#                            it is not the maker of Acorn ("none": not signed)
[ -n "${BASH_VERSION:-}" ] || { echo "Run this with bash: … | bash" >&2; exit 1; }
set -euo pipefail
main() {
umask 022
bold() { printf '\n\033[1m%s\033[0m\n' "$*"; }
info() { printf '  %s\n' "$*"; }
ok()   { printf '  \033[32m✓\033[0m %s\n' "$*"; }
warn() { printf '  \033[33m!\033[0m %s\n' "$*"; }
SAID=0
fail() { SAID=1; printf '\n  \033[31m✗ %s\033[0m\n' "$1" >&2; [ -z "${2:-}" ] || printf '    %s\n' "$2" >&2; exit 1; }

: "${HOME:=$(cd ~ 2>/dev/null && pwd || echo /root)}"; export HOME # cloud-init starts it without one
OS=$(uname -s | tr '[:upper:]' '[:lower:]')
case "$(uname -m)" in
  x86_64|amd64) ARCH=amd64; NODE_ARCH=x64; UV_ARCH=x86_64 ;;
  aarch64|arm64) ARCH=arm64; NODE_ARCH=arm64; UV_ARCH=aarch64 ;;
  *) fail "Acorn does not run on this processor ($(uname -m))." "It needs a 64-bit Intel, AMD or ARM machine." ;;
esac
case "$OS" in linux|darwin) ;; *) fail "Acorn does not run on $OS." "It needs Linux or macOS. On Windows, use WSL 2." ;; esac
OFFICIAL=https://github.com/AC40/acorn-app/releases/latest/download

SYSTEM=0
[ "$(id -u)" != 0 ] || SYSTEM=1
[ "$SYSTEM$OS" != 1darwin ] || fail "Do not use sudo on a Mac." "Run the command as your own user."
if [ $SYSTEM = 1 ]; then
  BIN=/usr/local/bin/acorn; LIB=/opt/acorn; HOME_DIR=/var/lib/acorn
  DATA=$HOME_DIR/data; ENV_FILE=/etc/acorn.env; UNITS=/etc/systemd/system
  SC() { systemctl "$@"; }
  # HOME of the bots' user, and a folder it may be in.
  as_acorn() { (cd / && runuser -u acorn -- env HOME=$HOME_DIR "$@"); }
else
  BIN=$HOME/.local/bin/acorn; LIB=$HOME/.local/share/acorn; HOME_DIR=$HOME
  DATA=$HOME/.acorn; ENV_FILE=$HOME/.config/acorn/env; UNITS=$HOME/.config/systemd/user
  SC() { systemctl --user "$@"; }
  as_acorn() { "$@"; }
  # A shell from "su" or cron does not say where the services of the user are.
  if [ "$OS" = linux ] && [ -z "${XDG_RUNTIME_DIR:-}" ] && [ -d "/run/user/$(id -u)" ]; then
    XDG_RUNTIME_DIR=/run/user/$(id -u); export XDG_RUNTIME_DIR
  fi
fi
PLIST=$HOME/Library/LaunchAgents/app.acorn.server.plist
# What an earlier run was told still holds, unless this one says something else.
saved() { sed -n "s/^$1=//p" "$ENV_FILE" 2>/dev/null | tail -1 || true; }
saved_data() {
  if [ "$OS" = darwin ]; then
    sed -n 's/.*<string>--data<\/string><string>\([^<]*\)<\/string>.*/\1/p' "$PLIST" 2>/dev/null | sed 's/&lt;/</g; s/&amp;/\&/g' || true
  else sed -n 's/^ExecStart=.* serve --data //p' "$UNITS/acorn.service" 2>/dev/null | sed 's/^"\([^"]*\)".*/\1/; t p; s/ .*//; :p
      s/%%/%/g' || true; fi
}
if [ -n "${ACORN_DATA:-}" ]; then DATA=$ACORN_DATA
else before=$(saved_data); DATA=${before:-$DATA}; fi
[ -n "${ACORN_SANDBOX+x}" ] || ACORN_SANDBOX=$(saved ACORN_SANDBOX)
RELEASES=${ACORN_RELEASE_URL-$(saved ACORN_RELEASE_URL)}
RELEASES=${RELEASES:-$OFFICIAL}
RELEASES=${RELEASES%/}
[ -n "${ACORN_RELEASE_KEY+x}" ] || ACORN_RELEASE_KEY=$(saved ACORN_RELEASE_KEY)
SUDO() { if [ $SYSTEM = 1 ]; then "$@"; else sudo "$@"; fi; }
# sudo can ask for a password when there is a terminal, also under "curl | bash".
on_tailnet() {
  local t; t=$(command -v tailscale || echo /Applications/Tailscale.app/Contents/MacOS/Tailscale)
  [ -x "$t" ] && "$t" ip -4 >/dev/null 2>&1
}
can_sudo() { [ $SYSTEM = 1 ] || { command -v sudo >/dev/null && { sudo -n true 2>/dev/null || { [ -r /dev/tty ] && [ -t 1 ]; }; }; }; }

if [ "${1:-}" = "--uninstall" ]; then
  bold "Removing Acorn"
  if [ "$OS" = darwin ]; then
    [ ! -f "$PLIST" ] || launchctl bootout "gui/$(id -u)/app.acorn.server" 2>/dev/null || true
    rm -f "$PLIST"
  elif [ -f "$UNITS/acorn.service" ]; then
    [ ! -f "$UNITS/acorn-update.timer" ] || SC disable -q --now acorn-update.timer || true
    SC disable -q --now acorn.service || warn "The service could not be stopped."
    if [ $SYSTEM = 1 ] && own=$(id -u acorn 2>/dev/null); then
      loginctl disable-linger acorn 2>/dev/null || true
      rm -f "$UNITS/user@$own.service.d/acorn.conf"; rmdir "$UNITS/user@$own.service.d" 2>/dev/null || true
    fi
    rm -f "$UNITS/acorn.service" "$UNITS/acorn-update.service" "$UNITS/acorn-update.timer"
    SC daemon-reload 2>/dev/null || true
  fi
  rm -f "$BIN" "$BIN.previous" "$ENV_FILE"
  rm -rf "$LIB"
  [ $SYSTEM = 0 ] || rm -f /etc/sysctl.d/60-acorn.conf
  ok "Acorn is removed."
  info "Your bots and chats are still in $DATA. Delete that folder when you do not need them."
  exit 0
fi
[ $# = 0 ] || fail "Unknown option: $1"
[ -z "${ACORN_DOMAIN:-}" ] || [ "$ACORN_DOMAIN" = off ] || [ $SYSTEM = 1 ] || fail "A server with a domain needs root." "Run the command as root, or put \"sudo\" before \"bash\"."

# The old server has to stop before the new program takes its place.
if [ "$OS" = linux ] && [ -f "$UNITS/acorn.service" ] && [ "${ACORN_NO_SERVICE:-}" != 1 ] && ! SC show-environment >/dev/null 2>&1; then
  fail "The service of Acorn cannot be reached from this shell, so nothing was changed." \
    "Log in to this machine as $(id -un) (not with \"su\"), then run this again."
fi

TMP=$(mktemp -d); STOPPED=0
finish() { # when an update breaks off, the old program runs again
  local rc=$?
  [ $rc = 0 ] || [ $SAID = 1 ] || printf '\n  \033[31m✗ The installer stopped because of an error.\033[0m\n    Run it again. If it stops at the same place, report the lines above.\n' >&2
  if [ $rc != 0 ] && [ $STOPPED = 1 ]; then
    if [ "$OS" = darwin ]; then launchctl bootout "gui/$(id -u)/app.acorn.server" 2>/dev/null || true; else SC stop acorn.service || true; fi
    [ ! -f "$BIN.previous" ] || mv -f "$BIN.previous" "$BIN"
    # The new version may have changed the database, and the old one cannot read it then.
    "$TMP/acorn" database back --data "$DATA" || warn "The database from before could not go back. Go back to the backup: acorn restore"
    if [ "$OS" = darwin ]; then launchctl bootstrap "gui/$(id -u)" "$PLIST" 2>/dev/null || true; else SC restart acorn.service || true; fi
    warn "The version from before is running again."
  fi
  rm -rf "$TMP"
}
trap finish EXIT
get() { curl -fsSL --max-filesize 536870912 --retry 3 --connect-timeout 20 "$1" -o "$2"; }
# >>> release (the same lines are in install.sh and install-mac-app.sh; a test compares them)
# The public keys that sign releases, with spaces between them.
KEYS="O8KqWtTdfbPvlsO2VOd2oFW9FP56+AJmfh3C1iwGeHg="
sha() { if command -v sha256sum >/dev/null; then sha256sum "$1"; else shasum -a 256 "$1"; fi | cut -d' ' -f1; }
sum_of() { awk -v n="$2" '$2 == n || $2 == "*" n { print $1; exit }' "$1"; }
older() { awk -v a="$1" -v b="$2" 'BEGIN { split(a, x, /[.-]/); split(b, y, /[.-]/); for (i = 1; i <= 3; i++) if (x[i]+0 != y[i]+0) exit (x[i]+0 > y[i]+0); exit 1 }'; }
# OpenSSL 3 can check the signature, and OpenSSH from 8.1 on. The openssl of a Mac cannot.
verifier() {
  case "$(openssl pkeyutl -help 2>&1 </dev/null)" in *rawin*) echo openssl; return ;; esac
  case "$(ssh-keygen '-?' 2>&1 </dev/null)" in *"-Y verify"*) echo ssh ;; *) return 1 ;; esac
}
# signed <file> <keys>: one of the keys made <file>.sig and <file>.sshsig
signed() {
  local key with; with=$(verifier) || return 1
  for key in $2; do
    if [ "$with" = openssl ]; then
      printf -- '-----BEGIN PUBLIC KEY-----\nMCowBQYDK2VwAyEA%s\n-----END PUBLIC KEY-----\n' "$key" > "$1.key"
      openssl pkeyutl -verify -pubin -inkey "$1.key" -rawin -in "$1" -sigfile "$1.sig" >/dev/null 2>&1 && return 0
    else
      printf 'acorn ssh-ed25519 %s\n' "$({ printf '\000\000\000\013ssh-ed25519\000\000\000\040'; printf %s "$key" | base64 -d; } | base64 | tr -d '\n')" > "$1.key"
      ssh-keygen -Y verify -f "$1.key" -I acorn -n acorn-release -s "$1.sshsig" < "$1" >/dev/null 2>&1 && return 0
    fi
  done
  return 1
}
# release <address> <folder> <installed version>: puts the checked files "sums" and "version" into the folder
release() {
  local keys=${ACORN_RELEASE_KEY:-$KEYS} f rc
  [ "$1" != "$OFFICIAL" ] || keys=$KEYS
  for f in SHA256SUMS:sums VERSION:version; do
    curl -fsSL --retry 3 --connect-timeout 20 "$1/${f%:*}" -o "$2/${f#*:}" || fail "Could not download Acorn from $1" "Check the internet connection of this machine."
  done
  if [ "$keys" != none ]; then
    verifier >/dev/null || fail "Nothing on this machine can check the signature of Acorn." "Install OpenSSL 3, or OpenSSH 8.1 or newer, then run this again."
    for f in sig sshsig; do
      rc=0; curl -fsSL --retry 3 --connect-timeout 20 "$1/SHA256SUMS.$f" -o "$2/sums.$f" || rc=$?
      [ $rc != 22 ] || fail "This release is not signed, so it was not installed." "Report this if it comes from the page of Acorn. For releases of your own, set ACORN_RELEASE_KEY (docs/SELF-HOSTING.md)."
      [ $rc = 0 ] || fail "Could not download Acorn from $1" "Check the internet connection of this machine."
    done
    signed "$2/sums" "$keys" || fail "The signature of this release is wrong, so it was not installed." "Somebody may have changed it. Try again later, and report it if this stays."
  fi
  [ "$(sha "$2/version")" = "$(sum_of "$2/sums" VERSION)" ] || fail "The version of this release does not belong to its files." "Try again later."
  ! older "$(cat "$2/version")" "${3:-0}" || fail "This release ($(cat "$2/version")) is older than what is installed ($3), so nothing was changed." "To go back on purpose, remove Acorn first. Your data stays."
}
# <<< release
# check <file> <list of checksums> <name in the list>
check() {
  local want; want=$(sum_of "$2" "$3")
  [ -n "$want" ] && [ "$(sha "$1")" = "$want" ] || fail "The download of $3 is damaged." "Run the installer again."
}

bold "1. What Acorn needs"
packages() {
  if command -v apt-get >/dev/null; then
    SUDO env DEBIAN_FRONTEND=noninteractive NEEDRESTART_SUSPEND=1 apt-get update -qq >/dev/null && SUDO env DEBIAN_FRONTEND=noninteractive NEEDRESTART_SUSPEND=1 apt-get install -y -qq "$@" >/dev/null
  elif command -v dnf >/dev/null; then SUDO dnf install -y -q "$@" >/dev/null
  elif command -v pacman >/dev/null; then SUDO pacman -Sy --noconfirm --needed "$@" >/dev/null
  elif command -v zypper >/dev/null; then SUDO zypper -q install -y "$@" >/dev/null
  else return 1; fi
}
if [ "$OS" = linux ]; then
  need=()
  command -v bwrap >/dev/null || need+=(bubblewrap)
  command -v git >/dev/null || need+=(git)
  command -v xz >/dev/null || { if command -v apt-get >/dev/null; then need+=(xz-utils); else need+=(xz); fi; }
  if [ ${#need[@]} -gt 0 ]; then
    info "Installing ${need[*]}…"
    { can_sudo && packages "${need[@]}"; } || fail "Could not install ${need[*]}." "Install them with your package manager, then run this again."
  fi
fi
command -v git >/dev/null && ok "git" || warn "git is missing. Bots work better with it."

# Node.js runs the agents (Claude, Codex, …) and many connections.
if node -e 'process.exit(process.versions.node.split(".")[0] >= 22 ? 0 : 1)' 2>/dev/null && command -v npx >/dev/null; then
  NODE_BIN=$(dirname "$(command -v node)")
  if [ $SYSTEM = 1 ]; then case "$(readlink -f "$NODE_BIN/node")" in /root/*|/home/*) NODE_BIN="" ;; esac; fi
fi
if [ -z "${NODE_BIN:-}" ]; then
  NODE_BIN=$LIB/node/bin
  if ! "$NODE_BIN/node" -v >/dev/null 2>&1; then
    info "Downloading Node.js…"
    [ "$OS" = darwin ] && ext=tar.gz || ext=tar.xz
    get https://nodejs.org/dist/latest-v24.x/SHASUMS256.txt "$TMP/node.sums"
    name=$(awk '{print $2}' "$TMP/node.sums" | grep -E "^node-v[0-9.]+-$OS-$NODE_ARCH\.$ext$" | head -1)
    [ -n "$name" ] || fail "nodejs.org has no Node.js for this machine."
    get "https://nodejs.org/dist/latest-v24.x/$name" "$TMP/$name"
    check "$TMP/$name" "$TMP/node.sums" "$name"
    rm -rf "$LIB/node"; mkdir -p "$LIB/node"
    tar -xf "$TMP/$name" -C "$LIB/node" --strip-components 1 --no-same-owner
  fi
fi
ok "Node.js $("$NODE_BIN/node" -v)"

# uv runs connections that are written in Python.
if ! command -v uvx >/dev/null && [ ! -x "$LIB/bin/uvx" ]; then
  [ "$OS" = darwin ] && name=uv-$UV_ARCH-apple-darwin.tar.gz || name=uv-$UV_ARCH-unknown-linux-gnu.tar.gz
  uv=https://github.com/astral-sh/uv/releases/latest/download
  if get "$uv/$name" "$TMP/$name" && get "$uv/$name.sha256" "$TMP/uv.sums"; then
    check "$TMP/$name" "$TMP/uv.sums" "$name"
    mkdir -p "$LIB/bin"; tar -xf "$TMP/$name" -C "$LIB/bin" --strip-components 1 --no-same-owner
    ok "uv"
  else warn "uv could not be downloaded. Connections written in Python will not start."; fi
fi

if [ $SYSTEM = 1 ] && ! id acorn >/dev/null 2>&1; then
  useradd --system --home-dir $HOME_DIR --create-home --shell /usr/sbin/nologin acorn
  ok "The user \"acorn\", for the server and the bots"
fi

# The sandbox keeps bots out of the system, the secrets and each other's files.
if [ "$OS" = linux ] && [ "${ACORN_SANDBOX:-}" != off ]; then
  works() { as_acorn bwrap --ro-bind / / --dev /dev --unshare-pid --proc /proc --tmpfs /tmp true >/dev/null 2>&1; }
  if ! works && [ -d /etc/apparmor.d ] && [ "$(cat /proc/sys/kernel/apparmor_restrict_unprivileged_userns 2>/dev/null)" = 1 ] && can_sudo; then
    # Ubuntu 24.04 and newer stop bubblewrap unless a profile allows it.
    cat > "$TMP/bwrap" <<'EOF'
# Added by Acorn: lets bubblewrap make user namespaces, like the profiles
# that Ubuntu ships for flatpak and Chrome.
abi <abi/4.0>,
include <tunables/global>

profile bwrap /usr/bin/bwrap flags=(unconfined) {
  userns,

  include if exists <local/bwrap>
}
EOF
    SUDO install -m 644 "$TMP/bwrap" /etc/apparmor.d/bwrap && SUDO apparmor_parser -r /etc/apparmor.d/bwrap || true
  fi
  works || fail "The sandbox for bots (bubblewrap) does not work on this machine." \
    "Usually the machine forbids user namespaces. To go on without a sandbox, set ACORN_SANDBOX=off. Bots can then read all of Acorn's data."
  ok "The sandbox for bots"
elif [ "$OS" = darwin ] && [ "${ACORN_SANDBOX:-}" != off ]; then
  if sandbox-exec -p '(version 1)(allow default)' /usr/bin/true 2>/dev/null; then ok "The sandbox for bots (Seatbelt, part of macOS)"
  else warn "The sandbox of macOS does not work here. Bots can read all of Acorn's data. Run this in Terminal, not inside another sandbox."; fi
fi

bold "2. The program"
SELF=${BASH_SOURCE[0]:-}
SRC=""
[ -z "$SELF" ] || SRC=$(cd "$(dirname "$SELF")/../server" 2>/dev/null && pwd || true)
if [ -z "${ACORN_RELEASE_URL:-}" ] && [ -f "$SRC/go.mod" ] && command -v go >/dev/null; then
  info "Building from this checkout…"
  (cd "$SRC" && CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o "$TMP/acorn" ./cmd/acorn)
else
  info "Downloading…"
  verifier >/dev/null || [ "$OS" = darwin ] || { can_sudo && packages openssl; } || true
  now=$("$BIN" version 2>/dev/null || true)
  release "$RELEASES" "$TMP" "${now#acorn }"
  # The compressed program is a third of the size; a release before 0.4.0 has only the plain one.
  # What comes is checked only when it is here, so it may not fill the disk
  # before. "head" ends early when there is more, and then gzip fails.
  program() {
    local most=$((512 << 20))
    if grep -q " \*\{0,1\}acorn-$OS-$ARCH\.gz\$" "$TMP/sums"; then get "$RELEASES/acorn-$OS-$ARCH.gz" "$TMP/acorn.gz" && gzip -dc "$TMP/acorn.gz" | head -c $most > "$TMP/acorn"
    else get "$RELEASES/acorn-$OS-$ARCH" "$TMP/acorn"; fi
  }
  program || fail "Could not download Acorn from $RELEASES" "Check the internet connection of this machine."
  check "$TMP/acorn" "$TMP/sums" "acorn-$OS-$ARCH"
fi
chmod 755 "$TMP/acorn"
VERSION=$("$TMP/acorn" version) || fail "The program does not run on this machine."
[ ! -f "$TMP/version" ] || [ "$VERSION" = "acorn $(cat "$TMP/version")" ] || fail "The program is $VERSION, but the release is $(cat "$TMP/version")."
mkdir -p "$(dirname "$BIN")"
if [ -f "$BIN" ] && [ -f "$DATA/acorn.db" ]; then
  # An update: the old program makes a backup, and the server stops before the
  # new one touches the database. When the old one is broken, the new one does it.
  with=$BIN; "$BIN" version >/dev/null 2>&1 && "$BIN" where --data "$DATA" >/dev/null 2>&1 || with=$TMP/acorn
  chmod 755 "$TMP"
  "$with" backup --data "$DATA" >"$TMP/backup.log" 2>&1 || { cat "$TMP/backup.log" >&2; fail "The backup before the update failed, so nothing was changed."; }
  ok "A backup of what is there"
  rm -f "$BIN.previous" # one of an earlier update must not go back
  if [ "${ACORN_NO_SERVICE:-}" = 1 ]; then :
  elif [ "$OS" = darwin ] && [ -f "$PLIST" ]; then STOPPED=1; launchctl bootout "gui/$(id -u)/app.acorn.server" 2>/dev/null || true
  elif [ "$OS" = linux ] && [ -f "$UNITS/acorn.service" ]; then STOPPED=1; SC stop acorn.service || true; fi
  [ $STOPPED = 0 ] || "$TMP/acorn" database save --data "$DATA" || fail "The database could not be saved, so nothing was changed."
fi
[ ! -f "$BIN" ] || cp -p "$BIN" "$BIN.previous"
cp "$TMP/acorn" "$BIN.new"; chmod 755 "$BIN.new"; mv "$BIN.new" "$BIN"
ok "$VERSION in $BIN"

bold "3. Setup"
# A server that is directly on the internet must not talk without https.
if [ -z "${ACORN_DOMAIN:-}${ACORN_PUBLIC_URL:-}" ] && [ $SYSTEM = 1 ] && [ ! -f "$DATA/server.json" ] && ! on_tailnet; then
  own=$(ip -4 route get 192.0.2.1 2>/dev/null | sed -n 's/.* src \([0-9.]*\).*/\1/p' || true)
  if [ -n "$own" ] && ! [[ $own =~ ^(10\.|127\.|169\.254\.|192\.168\.|172\.(1[6-9]|2[0-9]|3[01])\.|100\.(6[4-9]|[7-9][0-9]|1[01][0-9]|12[0-7])\.) ]]; then
    if ss -Hltn 2>/dev/null | awk '{print $4}' | grep -E ':(80|443)$' >/dev/null; then
      warn "This machine is on the internet, but another program uses port 80 or 443, so Acorn has no https. Put Acorn behind that program and set ACORN_PUBLIC_URL."
    else ACORN_DOMAIN=auto; fi
  fi
fi
NO_DOMAIN=0
[ "${ACORN_DOMAIN:-}" != off ] || { ACORN_DOMAIN=""; NO_DOMAIN=1; }
if [ "${ACORN_DOMAIN:-}" = auto ]; then
  ip=$(curl -4 -fsS --max-time 15 https://checkip.amazonaws.com | tr -d '[:space:]' || true)
  [[ ${ip:-} =~ ^[0-9.]+$ ]] || fail "Could not find the public address of this machine." "Set ACORN_DOMAIN to a name that points to it."
  ACORN_DOMAIN=${ip//./-}.sslip.io
fi
if [ -n "${ACORN_DOMAIN:-}" ]; then
  # Port 443 without root, and without rights that would break the sandbox.
  echo 'net.ipv4.ip_unprivileged_port_start = 80' > /etc/sysctl.d/60-acorn.conf
  sysctl -q -p /etc/sysctl.d/60-acorn.conf || fail "This machine does not let Acorn use the ports 80 and 443."
  if command -v ufw >/dev/null && ufw status | grep '^Status: active' >/dev/null; then
    for p in 80/tcp 443/tcp 7881/tcp 7882/udp; do ufw allow "$p" >/dev/null; done
    ok "Firewall: the ports 80, 443, 7881 and 7882 are open"
  fi
fi
[ $SYSTEM = 0 ] || install -d -o acorn -g acorn -m 700 "$DATA"
args=(setup --data "$DATA" --no-pair-code)
[ -z "${ACORN_NAME:-}" ] || args+=(--name "$ACORN_NAME")
[ -z "${ACORN_DOMAIN:-}" ] || args+=(--domain "$ACORN_DOMAIN")
[ $NO_DOMAIN = 0 ] || args+=(--domain=)
[ -z "${ACORN_PUBLIC_URL:-}" ] || args+=(--url "$ACORN_PUBLIC_URL")
[ -z "${ACORN_PORT:-}" ] || args+=(--addr ":$ACORN_PORT")
env -u ACORN_DOMAIN -u ACORN_PUBLIC_URL "$BIN" "${args[@]}" </dev/null >"$TMP/setup.log" 2>&1 || { cat "$TMP/setup.log" >&2; SAID=1; exit 1; }
ok "Data folder $DATA"

# Settings that the service needs. One that is not named now stays as it is.
mkdir -p "$(dirname "$ENV_FILE")"; touch "$ENV_FILE"; chmod 600 "$ENV_FILE"
keep() { # keep NAME [value]: without a value the line goes
  { grep -v "^$1=" "$ENV_FILE" || true; [ -z "${2:-}" ] || printf '%s=%s\n' "$1" "$2"; } > "$TMP/env"; cat "$TMP/env" > "$ENV_FILE"
}
path=$(dirname "$BIN"):$NODE_BIN:$LIB/bin
if [ $SYSTEM = 0 ]; then for t in uvx claude codex; do p=$(command -v $t 2>/dev/null) && path=$path:$(dirname "$p"); done; fi
[ "$OS" = linux ] || path=$path:/opt/homebrew/bin
keep PATH "$(printf %s "$path:/usr/local/bin:/usr/bin:/bin" | awk -v RS=: '!seen[$0]++ {printf "%s%s", s, $0; s=":"}')"
for v in ACORN_ACME_URL SSL_CERT_FILE ACORN_SANDBOX ACORN_SANDBOX_HOME ACORN_SANDBOX_HOME_ALLOW ACORN_SANDBOX_DOCKER ACORN_HOSTED ACORN_RELEASE_URL ACORN_RELEASE_KEY ACORN_VOICE ACORN_VOICE_PORT; do
  [ -z "${!v+x}" ] || keep $v "${!v}"
done
# On a machine of its own the server must not start when the sandbox is broken.
[ "$SYSTEM$OS" != 1linux ] || grep -q '^ACORN_SANDBOX=' "$ENV_FILE" || keep ACORN_SANDBOX bwrap

if [ "${ACORN_NO_SERVICE:-}" = 1 ]; then
  bold "Done"
  info "Start Acorn with: acorn serve --data \"$DATA\""
  exit 0
fi

bold "4. The service"
if [ "$OS" = darwin ]; then
  mkdir -p "$(dirname "$PLIST")" "$DATA/logs"
  xml() { printf %s "$1" | sed 's/&/\&amp;/g; s/</\&lt;/g'; }
  {
    echo '<?xml version="1.0" encoding="UTF-8"?><!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">'
    echo '<plist version="1.0"><dict><key>Label</key><string>app.acorn.server</string>'
    echo "<key>ProgramArguments</key><array><string>$(xml "$BIN")</string><string>serve</string><string>--data</string><string>$(xml "$DATA")</string></array>"
    echo '<key>RunAtLoad</key><true/><key>KeepAlive</key><true/><key>EnvironmentVariables</key><dict>'
    while IFS='=' read -r k v; do [ -z "$k" ] || echo "<key>$k</key><string>$(xml "$v")</string>"; done < "$ENV_FILE"
    echo "</dict><key>StandardOutPath</key><string>$(xml "$DATA")/logs/acorn.log</string><key>StandardErrorPath</key><string>$(xml "$DATA")/logs/acorn.log</string></dict></plist>"
  } > "$PLIST"
  launchctl bootout "gui/$(id -u)/app.acorn.server" 2>/dev/null || true
  for _ in 1 2 3 4 5 6 7 8 9 10; do launchctl bootstrap "gui/$(id -u)" "$PLIST" 2>/dev/null && break; sleep 1; done
  LOGS="$DATA/logs/acorn.log"
elif command -v systemctl >/dev/null && SC show-environment >/dev/null 2>&1; then
  mkdir -p "$UNITS"
  unit_data=${DATA//%/%%} # a "%" means something in a unit
  # The systemd of the user "acorn" holds the limits of each bot. Its programs
  # get the same rule for the network as the service. Without it the server
  # watches the programs itself.
  own=""
  if [ $SYSTEM = 1 ] && own=$(id -u acorn) && mkdir -p "$UNITS/user@$own.service.d" &&
    printf '# Added by Acorn: the bots run in here.\n[Service]\nIPAddressDeny=169.254.169.254\n' > "$UNITS/user@$own.service.d/acorn.conf" &&
    SC daemon-reload && loginctl enable-linger acorn 2>/dev/null && SC restart "user@$own.service" 2>/dev/null; then ok "Limits for bots"
  else own=""; fi
  {
    printf '[Unit]\nDescription=Acorn bot server\nAfter=network-online.target%s\nWants=network-online.target%s\n\n[Service]\n' "${own:+ user@$own.service}" "${own:+ user@$own.service}"
    [ -z "$own" ] || printf 'Environment=XDG_RUNTIME_DIR=/run/user/%s\n' "$own"
    [ $SYSTEM = 0 ] || printf 'User=acorn\nGroup=acorn\nEnvironment=HOME=%s\n# The cloud keeps passwords of the machine at this address. Bots must not ask for them.\nIPAddressDeny=169.254.169.254\n' $HOME_DIR
    printf 'EnvironmentFile=%s\nExecStart=%s serve --data "%s"\nWorkingDirectory=%s\nRestart=always\nRestartSec=3\n# Calls stay smooth while other programs use the processor.\nCPUWeight=1000\n\n[Install]\nWantedBy=%s\n' \
      "$ENV_FILE" "$BIN" "$unit_data" "$unit_data" "$([ $SYSTEM = 1 ] && echo multi-user.target || echo default.target)"
  } > "$UNITS/acorn.service"
  # The server decides when to update. The one of a user does it, too. The one
  # for the whole machine may not change its program: a timer of root does that,
  # and does nothing until the server says so.
  timer=$UNITS/timers.target.wants/acorn-update.timer
  if [ -e "$timer" ] || [ -L "$timer" ]; then
    # From before the app had a switch: the timer was there for those who wanted it.
    grep -q -e --nightly "$UNITS/acorn-update.service" 2>/dev/null || : "${ACORN_AUTO_UPDATE:=1}"
  fi
  if [ $SYSTEM = 1 ]; then
    printf '[Unit]\nDescription=Update Acorn\n\n[Service]\nType=oneshot\nEnvironmentFile=%s\nExecStart=%s update --nightly --data "%s"\n' "$ENV_FILE" "$BIN" "$unit_data" > "$UNITS/acorn-update.service"
    printf '[Unit]\nDescription=Update Acorn at night, when the server wants it\n\n[Timer]\nOnCalendar=*-*-* 04:01\nRandomizedDelaySec=45min\n\n[Install]\nWantedBy=timers.target\n' > "$UNITS/acorn-update.timer"
  elif [ -f "$UNITS/acorn-update.timer" ]; then
    SC disable -q --now acorn-update.timer 2>/dev/null || true
    rm -f "$UNITS/acorn-update.service" "$UNITS/acorn-update.timer"
  fi
  SC daemon-reload
  SC enable -q acorn.service
  SC restart acorn.service
  [ $SYSTEM = 0 ] || SC enable -q --now acorn-update.timer
  if [ $SYSTEM = 0 ]; then
    loginctl enable-linger "$(id -un)" 2>/dev/null || { can_sudo && sudo loginctl enable-linger "$(id -un)"; } || \
      warn "Run this once, or Acorn stops when you log out: sudo loginctl enable-linger $(id -un)"
    LOGS="journalctl --user -u acorn -f"
  else LOGS="journalctl -u acorn -f"; fi
else
  warn "This system has no systemd. Start Acorn yourself: acorn serve --data \"$DATA\""
  exit 0
fi
port=$(sed -n 's/.*"addr": *"[^"]*:\([0-9]*\)".*/\1/p' <("$BIN" where --data "$DATA" 2>/dev/null) | head -1)
up=0; tries=60; [ $STOPPED = 0 ] || tries=360 # a big change of the database takes a while
for _ in $(seq $tries); do curl -fsS --max-time 2 "http://127.0.0.1:${port:-7777}/api/info" >/dev/null 2>&1 && { up=1; break; }; sleep 0.5; done
[ $up = 1 ] || fail "Acorn does not answer." "Look at its log: $LOGS"
[ $STOPPED = 0 ] || "$BIN" database forget --data "$DATA" || true; STOPPED=0
ok "Acorn runs, and starts with the machine (log: $LOGS)"
case "${ACORN_AUTO_UPDATE:-}" in
  1) "$BIN" update --auto on --data "$DATA" >/dev/null && ok "Updates by itself at night" ;;
  0) "$BIN" update --auto off --data "$DATA" >/dev/null && ok "No updates by itself" ;;
esac
domain=$(sed -n 's/.*"domain": *"\([^"]*\)".*/\1/p' "$DATA/server.json" 2>/dev/null || true)
if [ -n "$domain" ]; then
  info "Getting a certificate for $domain…"
  up=0
  for _ in $(seq 15); do curl -fsS --max-time 2 --resolve "$domain:443:127.0.0.1" "https://$domain/api/info" >/dev/null 2>&1 && { up=1; break; }; sleep 1; done
  if [ $up = 1 ]; then ok "https://$domain"
  else
    warn "There is no certificate yet, so the apps cannot connect. Two things can be the reason:"
    info "  - A firewall of your cloud provider blocks this machine. Open the ports 80 and 443 (TCP) in its"
    info "    web console; for calls also 7881 (TCP) and 7882 (UDP)."
    info "  - The name $domain does not point to this machine."
    info "  Then run: sudo systemctl restart acorn"
  fi
fi

bold "5. Connect the app"
if [ -n "${ACORN_LINK_FOR:-}" ]; then
  link=$("$BIN" pair --data "$DATA" --link "$ACORN_LINK_FOR")
  info "Open this link on the Mac or iPhone with Acorn. It works once, for $ACORN_LINK_FOR:"
  printf '\n%s\n\n' "$link"
else
  "$BIN" pair --data "$DATA"
fi
case ":$PATH:" in *":$(dirname "$BIN"):"*) ;; *) info "To use the command \"acorn\" in this shell: export PATH=\"$(dirname "$BIN"):\$PATH\"" ;; esac
if [ -z "${ACORN_DOMAIN:-}${ACORN_PUBLIC_URL:-}" ] && ! on_tailnet && ! "$BIN" where --data "$DATA" 2>/dev/null | grep https >/dev/null; then
  warn "Only your home network reaches this address. For your phone on the road, install Tailscale on both (https://tailscale.com)."
fi
}
# The whole script is read before it starts, also when the download breaks off.
main "$@"
