#!/usr/bin/env bash
# Tests deploy/install.sh on Linux in a home folder of its own. "systemctl",
# "loginctl", "sudo", "sleep" and "curl" are stand-ins: no real service is touched.
set -euo pipefail
[ "$(uname -s)" = Linux ] && [ "$(id -u)" != 0 ] || { echo "Run this on Linux, not as root."; exit 1; }
root="$(cd "$(dirname "$0")/.." && pwd)"
top="$(mktemp -d)"
trap 'rm -rf "$top"' EXIT
case "$(uname -m)" in x86_64|amd64) arch=amd64 ;; *) arch=arm64 ;; esac
mkdir -p "$top/rel" "$top/stubs" "$top/home"
(cd "$root/server" && CGO_ENABLED=0 go build -o "$top/rel/acorn-linux-$arch" ./cmd/acorn)
(cd "$top/rel" && "./acorn-linux-$arch" version | sed 's/^acorn //' > VERSION)
# Signed with a key of its own.
sign() { (cd "$root/server" && ACORN_SIGNING_KEY="$top/signing.key" go run ./cmd/acorn-sign "$@"); }
key=$(sign key | tail -1)
pack() { (cd "$top/rel" && gzip -1nkf "acorn-linux-$arch" && sha256sum acorn-* VERSION > SHA256SUMS); sign sign "$top/rel" >/dev/null; }
pack

cp "$root/deploy/install.sh" "$top/" # away from the checkout, like a download

cat > "$top/stubs/systemctl" <<S
#!/usr/bin/env bash
echo "\$*" >> "$top/calls"
# The first start is that of the new version, which changes the database.
if [ -e "$top/dead" ] && [ "\$(grep -c restart "$top/calls")" = 1 ] && [ "\$*" = "--user restart acorn.service" ]; then echo changed > "$top/my 100% data/acorn.db"; fi
[ ! -e "$top/unreachable" ]
S
printf '#!/usr/bin/env bash\nexit 0\n' > "$top/stubs/loginctl"
printf '#!/usr/bin/env bash\nexit 1\n' > "$top/stubs/sudo"
printf '#!/usr/bin/env bash\n[ -e "%s/dead" ] || exec /bin/sleep "$@"\n' "$top" > "$top/stubs/sleep" # no waiting for a dead server
cat > "$top/stubs/curl" <<'S'
#!/usr/bin/env bash
case "$*" in *file://*) exec /usr/bin/curl "$@" ;; */api/info*) [ ! -e "$(dirname "$0")/../dead" ]; exit ;; *) echo "no internet in this test: $*" >&2; exit 1 ;; esac
S
chmod +x "$top"/stubs/*

install() { # VAR=value... [-- options]
  local vars=(); while [ $# -gt 0 ] && [ "$1" != -- ]; do vars+=("$1"); shift; done; [ $# = 0 ] || shift
  env -i HOME="$top/home" PATH="$top/stubs:$PATH" USER="$(id -un)" ${vars[@]+"${vars[@]}"} bash "$top/install.sh" "$@" > "$top/out" 2>&1 </dev/null
}
bad() { echo "✗ $*"; cat "$top/out"; exit 1; }
unit="$top/home/.config/systemd/user/acorn.service"; env="$top/home/.config/acorn/env"
acorn="$top/home/.local/bin/acorn"; data="$top/my 100% data"; rel="ACORN_RELEASE_URL=file://$top/rel"

! install "$rel" "ACORN_DATA=$data" ACORN_SANDBOX=off || bad "it took a release that somebody else signed"
grep -q "signature of this release is wrong" "$top/out" && [ ! -e "$top/home/.local/bin/acorn" ] || bad "it did not say why, or installed it"
echo "✓ refuses a release with a wrong signature"

mv "$top/rel/acorn-linux-$arch.gz" "$top/gz"; head -c 600M /dev/zero | gzip -1 > "$top/rel/acorn-linux-$arch.gz"
! install "$rel" "ACORN_RELEASE_KEY=$key" "ACORN_DATA=$data" ACORN_SANDBOX=off || bad "it took a program that fills the disk"
grep -q "Could not download Acorn" "$top/out" && [ ! -e "$acorn" ] || bad "it unpacked all of it, or installed it"
mv "$top/gz" "$top/rel/acorn-linux-$arch.gz"
echo "✓ stops a program that would fill the disk"

install "$rel" "ACORN_RELEASE_KEY=$key" "ACORN_DATA=$data" ACORN_SANDBOX=off ACORN_NAME=Test || bad "the first installation"
grep -qF "serve --data \"${data//%/%%}\"" "$unit" || bad "the unit does not name the data folder"
[ -f "$data/server.json" ] || bad "no data in the named folder"
[ ! -e "$top/home/.acorn" ] || bad "it also made the usual data folder"
echo "✓ a data folder with a space and a percent sign"

cp "$unit" "$top/unit"; cp "$env" "$top/env"
install || bad "the update"
cmp -s "$unit" "$top/unit" || bad "the unit changed"
[ ! -e "$top/home/.acorn" ] || bad "the update went to the usual data folder"
grep -qx ACORN_SANDBOX=off "$env" && grep -qxF "$rel" "$env" && grep -qxF "ACORN_RELEASE_KEY=$key" "$env" || bad "the update lost settings"
echo "✓ an update without variables keeps folder, sandbox and source"

auto() { python3 -c 'import sqlite3,sys; r=sqlite3.connect(sys.argv[1]).execute("select value from settings where key=\"update:auto\"").fetchone(); print(r[0] if r else "-")' "$data/acorn.db"; }
[ "$(auto)" = - ] || bad "nobody chose anything about updates"
# A timer from before the app had a switch: the choice goes to the server, the timer goes.
units="$(dirname "$unit")"; mkdir -p "$units/timers.target.wants"
echo "ExecStart=$acorn update --data x" > "$units/acorn-update.service"; echo x > "$units/acorn-update.timer"
ln -s "$units/acorn-update.timer" "$units/timers.target.wants/acorn-update.timer"
install || bad "the update of a server with the old timer"
[ "$(auto)" = 1 ] && [ ! -e "$units/acorn-update.timer" ] && [ ! -e "$units/acorn-update.service" ] || bad "the choice of nightly updates was lost: $(auto)"
grep -q "disable -q --now acorn-update.timer" "$top/calls" || bad "the old timer still runs"
rm -f "$units/timers.target.wants/acorn-update.timer"
install ACORN_AUTO_UPDATE=0 && [ "$(auto)" = 0 ] || bad "ACORN_AUTO_UPDATE=0"
install && [ "$(auto)" = 0 ] || bad "an update changed the choice"
echo "✓ nightly updates: the old timer becomes the switch, and the choice stays"

# A unit from an older installer, or changed by hand: no quotes, more options.
mv "$data" "$top/plain"; sed -i "s|--data .*|--data $top/plain --addr :7999|" "$unit"
install || bad "the update of an older unit"
grep -qF "serve --data \"$top/plain\"" "$unit" || bad "it took the options for a part of the folder"
mv "$top/plain" "$data"; cp "$top/unit" "$unit"
echo "✓ a unit with more options"

before=$(sha256sum "$acorn"); touch "$top/unreachable"
! install || bad "it went on without the service"
grep -q "nothing was changed" "$top/out" && [ "$before" = "$(sha256sum "$acorn")" ] || bad "the program changed"
rm "$top/unreachable"
echo "✓ stops before it changes a service that it cannot reach"

new="$top/rel/acorn-linux-$arch"; cp "$new" "$top/good"
printf x >> "$new"; pack; touch "$top/dead"; : > "$top/calls"
[ -f "$data/acorn.db" ] || bad "there is no database to put back"
! install || bad "a version that does not answer counts as installed"
rm "$top/dead"
grep -q "does not answer" "$top/out" && grep -q "version from before is running again" "$top/out" || bad "it does not say what happened"
[ "$before" = "$(sha256sum "$acorn")" ] || bad "the program from before is not back"
[ "$(head -c 15 "$data/acorn.db")" = "SQLite format 3" ] && "$acorn" pair --data "$data" >/dev/null || bad "the database from before is not back"
[ "$(tail -1 "$top/calls")" = "--user restart acorn.service" ] || bad "the service was not started again"
cp "$top/good" "$new"; pack
echo "✓ a version that does not answer: the program and the database from before are back"

"$acorn" setup --data "$data" --no-pair-code --domain a.example > "$top/out" 2>&1 && grep -q a.example "$data/server.json" || bad "the test could not set a domain"
install || bad "the update of a server with a domain"
grep -q a.example "$data/server.json" || bad "the update lost the domain"
install ACORN_DOMAIN=off || bad "ACORN_DOMAIN=off as a normal user"
! grep -q a.example "$data/server.json" || bad "the domain is still there"
echo "✓ an update keeps the domain, and ACORN_DOMAIN=off takes it away"

install -- --uninstall || bad "the removal"
grep -qF "still in $data." "$top/out" && [ -f "$data/server.json" ] || bad "it names another data folder"
[ ! -e "$unit" ] || bad "the unit is still there"
echo "✓ the removal names the right folder"
